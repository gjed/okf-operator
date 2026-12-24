package wif

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

// toServer sends every request to the test server at host, keeping the path.
type toServer struct {
	t    *testing.T
	host string
}

func (s toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	if got := r.URL.String(); got != tokenURL {
		s.t.Errorf("request to %s, want %s", got, tokenURL)
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = "http", s.host
	return http.DefaultTransport.RoundTrip(r)
}

type fake struct {
	*Cache
	mu         sync.Mutex
	bodies     []map[string]string
	audiences  []string
	secrets    []string
	assertions atomic.Int32
	now        time.Time
}

// newFake is a Cache whose exchange endpoint is reply, given the number of the
// exchange from 1.
func newFake(t *testing.T, reply func(w http.ResponseWriter, n int)) *fake {
	t.Helper()
	f := &fake{now: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/oauth/token" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request = %s %s %q", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("body: %v", err)
		}
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		n := len(f.bodies)
		f.mu.Unlock()
		reply(w, n)
	}))
	t.Cleanup(srv.Close)
	f.Cache = &Cache{
		HTTP: &http.Client{Transport: toServer{t, strings.TrimPrefix(srv.URL, "http://")}},
		Now:  func() time.Time { return f.now },
		Assertion: func(_ context.Context, audience string) (string, error) {
			f.mu.Lock()
			f.audiences = append(f.audiences, audience)
			f.mu.Unlock()
			return "assertion-jwt-" + strconv.Itoa(int(f.assertions.Add(1))), nil
		},
	}
	return f
}

func (f *fake) secret(v string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.secrets = append(f.secrets, v)
}

func lasting(seconds int) func(http.ResponseWriter, int) {
	return func(w http.ResponseWriter, n int) {
		_, _ = io.WriteString(w, `{"access_token":"access-token-`+strconv.Itoa(n)+`","token_type":"Bearer","expires_in":`+strconv.Itoa(seconds)+`}`)
	}
}

var block = v1alpha1.Federation{RuleID: "fdrl_x", OrganizationID: "org"}

func token(t *testing.T, f *fake, b v1alpha1.Federation) string {
	t.Helper()
	got, err := f.Token(context.Background(), b, f.secret)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestExchangeRequest(t *testing.T) {
	f := newFake(t, lasting(3600))
	token(t, f, block)
	all := v1alpha1.Federation{RuleID: "fdrl_x", OrganizationID: "org", ServiceAccountID: "svac_x", WorkspaceID: "wrkspc_x", Audience: "urn:other"}
	token(t, f, all)

	want := map[string]string{"grant_type": grantType, "assertion": "assertion-jwt-1", "federation_rule_id": "fdrl_x", "organization_id": "org"}
	if got := f.bodies[0]; !mapsEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	want["assertion"], want["service_account_id"], want["workspace_id"] = "assertion-jwt-2", "svac_x", "wrkspc_x"
	if got := f.bodies[1]; !mapsEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	if want := []string{v1alpha1.DefaultAudience, "urn:other"}; !slices.Equal(f.audiences, want) {
		t.Errorf("audiences = %v, want %v", f.audiences, want)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

func TestTokenIsCachedAndRefreshed(t *testing.T) {
	for name, tc := range map[string]struct{ lifetime, kept int }{
		"refreshed 2 minutes early": {3600, 3480},
		"short lifetime":            {60, 30},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, lasting(tc.lifetime))
			start := f.now
			first := token(t, f, block)
			f.now = start.Add(time.Duration(tc.kept)*time.Second - time.Second)
			if got := token(t, f, block); got != first || len(f.bodies) != 1 {
				t.Fatalf("token %s after %d exchanges, want the cached %s", got, len(f.bodies), first)
			}
			// The cached token is registered again for the caller that gets it.
			if want := []string{"assertion-jwt-1", first, first}; !slices.Equal(f.secrets, want) {
				t.Errorf("secrets = %v, want %v", f.secrets, want)
			}
			f.now = start.Add(time.Duration(tc.kept) * time.Second)
			if got := token(t, f, block); got == first || len(f.bodies) != 2 {
				t.Fatalf("token %s after %d exchanges, want a new one", got, len(f.bodies))
			}
			if f.bodies[0]["assertion"] == f.bodies[1]["assertion"] {
				t.Error("the same ServiceAccount token was exchanged twice")
			}
		})
	}
}

func TestConcurrentCallersMakeOneExchange(t *testing.T) {
	release := make(chan struct{})
	arrived := make(chan struct{}, 2)
	f := newFake(t, func(w http.ResponseWriter, n int) {
		arrived <- struct{}{}
		<-release
		lasting(3600)(w, n)
	})
	var wg sync.WaitGroup
	got := make([]string, 2)
	for i := range got {
		wg.Go(func() { got[i], _ = f.Token(context.Background(), block, f.secret) })
	}
	<-arrived
	// A third caller gives up with its context while the exchange runs.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Token(ctx, block, f.secret); !errors.Is(err, context.Canceled) {
		t.Errorf("waiting caller: %v, want context.Canceled", err)
	}
	close(release)
	wg.Wait()
	if got[0] != "access-token-1" || got[1] != got[0] || len(f.bodies) != 1 {
		t.Fatalf("tokens %v after %d exchanges, want one shared", got, len(f.bodies))
	}
}

func TestExchangeFailures(t *testing.T) {
	echo := func(status int) func(http.ResponseWriter, int) {
		return func(w http.ResponseWriter, n int) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"nope assertion-jwt-`+strconv.Itoa(n)+`"}}`)
		}
	}
	for name, tc := range map[string]struct {
		reply   func(http.ResponseWriter, int)
		want    string
		history bool
	}{
		"denied":    {echo(http.StatusUnauthorized), "HTTP 401", true},
		"malformed": {echo(http.StatusBadRequest), "HTTP 400", false},
		"redirect": {func(w http.ResponseWriter, _ int) {
			w.Header().Set("Location", "https://example.org/v1/oauth/token")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}, "HTTP 307", false},
		"no expiry": {func(w http.ResponseWriter, _ int) { _, _ = io.WriteString(w, `{"access_token":"access-token-1"}`) }, "expires_in", false},
		"not JSON":  {func(w http.ResponseWriter, _ int) { _, _ = io.WriteString(w, `access-token-1`) }, "expires_in", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, tc.reply)
			_, err := f.Token(context.Background(), block, f.secret)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if got := strings.Contains(err.Error(), historyURL); got != tc.history {
				t.Errorf("names the authentication history = %v, want %v: %v", got, tc.history, err)
			}
			if s := err.Error(); strings.Contains(s, "assertion-jwt") || strings.Contains(s, "access-token") {
				t.Errorf("error holds a token: %v", err)
			}
			if len(f.bodies) != 1 {
				t.Errorf("%d exchanges, want no retry and no redirect", len(f.bodies))
			}
		})
	}
}

func TestExchangeCancelled(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	f := newFake(t, func(http.ResponseWriter, int) {
		close(arrived)
		<-release
	})
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-arrived
		cancel()
	}()
	if _, err := f.Token(ctx, block, f.secret); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestFailedRefreshServesTheCachedToken(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, n int) {
		if n == 1 {
			lasting(3600)(w, n)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	})
	start := f.now
	first := token(t, f, block)
	for _, at := range []time.Duration{3480 * time.Second, 3569 * time.Second} {
		f.now = start.Add(at)
		if got := token(t, f, block); got != first {
			t.Fatalf("token at %s = %s, want the cached %s", at, got, first)
		}
	}
	if len(f.bodies) != 2 {
		t.Fatalf("%d exchanges, want the failed one not retried", len(f.bodies))
	}
	f.now = start.Add(3570 * time.Second)
	if _, err := f.Token(context.Background(), block, f.secret); err == nil {
		t.Fatal("want the exchange error when the token is about to expire")
	}
}

func TestDrop(t *testing.T) {
	f := newFake(t, lasting(3600))
	first := token(t, f, block)
	f.Drop(block, "another-token")
	if got := token(t, f, block); got != first {
		t.Fatalf("token = %s after dropping another, want %s", got, first)
	}
	f.Drop(block, first)
	if got := token(t, f, block); got == first || len(f.bodies) != 2 {
		t.Fatalf("token %s after %d exchanges, want a new one", got, len(f.bodies))
	}
}
