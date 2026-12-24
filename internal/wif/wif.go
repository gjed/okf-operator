// Package wif gets Claude API access tokens through Workload Identity
// Federation: it exchanges a Kubernetes ServiceAccount token for a short-lived
// Anthropic access token and caches it.
package wif

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

const (
	// tokenURL is a constant, never derived from a spec: the request body
	// holds the ServiceAccount token.
	tokenURL   = "https://api.anthropic.com/v1/oauth/token"
	historyURL = "https://platform.claude.com/keys/workload-identity?tab=history"
	grantType  = "urn:ietf:params:oauth:grant-type:jwt-bearer"

	exchangeTimeout = 30 * time.Second
	// refreshMargin is how long before expiry a token is replaced, as the
	// Anthropic SDKs do.
	refreshMargin = 2 * time.Minute
	// expiryMargin is how long before expiry a token is no longer served when
	// its replacement could not be exchanged.
	expiryMargin = 30 * time.Second
	maxReplyBody = 64 << 10
	maxErrorBody = 512
)

// Cache exchanges ServiceAccount tokens for access tokens, one cached token per
// federation block. It is safe for concurrent use.
//
// SIMPLIFIED: entries are never evicted, so blocks that were edited away stay
// until a restart. Upgrade path: drop expired entries on insert.
type Cache struct {
	// Assertion returns a new ServiceAccount token for audience. It is called
	// once per exchange, since Anthropic refuses a token it has seen.
	Assertion func(ctx context.Context, audience string) (string, error)
	HTTP      *http.Client     // nil → http.DefaultTransport
	Now       func() time.Time // nil → time.Now

	mu      sync.Mutex
	entries map[v1alpha1.Federation]*entry
}

type entry struct {
	// lock holds one value while a caller reads or replaces the token. A
	// channel, so that a waiting caller can give up with its context.
	lock    chan struct{}
	token   string
	refresh time.Time
	expiry  time.Time
}

// Token returns an access token for f, exchanging when there is none or it is
// about to expire. When that exchange fails, the cached token is returned while
// it has more than expiryMargin left. secret is called with the ServiceAccount
// token and the access token before either is used, so the caller can redact
// them.
func (c *Cache) Token(ctx context.Context, f v1alpha1.Federation, secret func(string)) (string, error) {
	f = withDefaults(f)
	e := c.entry(f)
	select {
	case e.lock <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-e.lock }()

	now := c.now()
	if e.token != "" && now.Before(e.refresh) {
		secret(e.token)
		return e.token, nil
	}
	token, lifetime, err := c.exchange(ctx, f, secret)
	if err != nil {
		last := e.expiry.Add(-expiryMargin)
		if e.token == "" || ctx.Err() != nil || !c.now().Before(last) {
			return "", err
		}
		// No other exchange until then: a failed one is not retried.
		e.refresh = last
		secret(e.token)
		return e.token, nil
	}
	secret(token)
	// A lifetime under twice the margin is used for half of it, so a short
	// one does not cause an exchange for every request.
	e.token, e.refresh, e.expiry = token, now.Add(lifetime-min(refreshMargin, lifetime/2)), now.Add(lifetime)
	return token, nil
}

// Drop forgets the cached token of f if it is token, one the model endpoint
// refused, so the next call exchanges again.
func (c *Cache) Drop(f v1alpha1.Federation, token string) {
	e := c.entry(withDefaults(f))
	// Waits at most for an exchange in progress, which has a timeout.
	e.lock <- struct{}{}
	defer func() { <-e.lock }()
	if e.token == token {
		e.token = ""
	}
}

// withDefaults applies what an object stored without them lacks. An empty
// audience would get a token of the API server itself.
func withDefaults(f v1alpha1.Federation) v1alpha1.Federation {
	if f.Audience == "" {
		f.Audience = v1alpha1.DefaultAudience
	}
	return f
}

func (c *Cache) entry(f v1alpha1.Federation) *entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[v1alpha1.Federation]*entry{}
	}
	e := c.entries[f]
	if e == nil {
		e = &entry{lock: make(chan struct{}, 1)}
		c.entries[f] = e
	}
	return e
}

func (c *Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Cache) exchange(ctx context.Context, f v1alpha1.Federation, secret func(string)) (string, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, exchangeTimeout)
	defer cancel()
	assertion, err := c.Assertion(ctx, f.Audience)
	if err != nil {
		return "", 0, fmt.Errorf("request a ServiceAccount token: %w", err)
	}
	secret(assertion)

	body, err := json.Marshal(struct {
		GrantType        string `json:"grant_type"`
		Assertion        string `json:"assertion"`
		FederationRuleID string `json:"federation_rule_id"`
		OrganizationID   string `json:"organization_id"`
		ServiceAccountID string `json:"service_account_id,omitempty"`
		WorkspaceID      string `json:"workspace_id,omitempty"`
	}{grantType, assertion, f.RuleID, f.OrganizationID, f.ServiceAccountID, f.WorkspaceID})
	if err != nil {
		return "", 0, fmt.Errorf("encode token exchange: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, bytes.NewReader(body))
	if err != nil {
		return "", 0, fmt.Errorf("build token exchange: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	var hc http.Client
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	// A redirect would send the body, and the token in it, elsewhere.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBody))
	if err != nil {
		return "", 0, fmt.Errorf("read token exchange reply: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// Redact before truncating, so a token across the cut is not split.
		text := strings.ReplaceAll(string(raw), assertion, "[REDACTED]")
		if len(text) > maxErrorBody {
			text = text[:maxErrorBody]
		}
		msg := fmt.Sprintf("token exchange returned HTTP %d: %s", resp.StatusCode, text)
		if resp.StatusCode == http.StatusUnauthorized {
			msg += "; the reason is in the authentication history of the Claude Console, " + historyURL
		}
		return "", 0, errors.New(msg)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	// The decode error is dropped: it may quote the reply, which holds a token.
	if json.Unmarshal(raw, &out) != nil || out.AccessToken == "" || out.ExpiresIn <= 0 {
		return "", 0, errors.New("token exchange reply has no access_token with a positive expires_in")
	}
	return out.AccessToken, time.Duration(out.ExpiresIn) * time.Second, nil
}
