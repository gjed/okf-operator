package github

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	gogithub "github.com/google/go-github/v94/github"
)

const requestTimeout = 30 * time.Second

// Clients hands out a GitHub client authorised for one repository owner.
type Clients interface {
	ClientFor(ctx context.Context, owner string) (*gogithub.Client, error)
}

// Access is what a command needs: the owner/name repositories it reads or
// writes and the permissions its installation tokens carry.
type Access struct {
	Repos       []string
	Permissions gogithub.InstallationPermissions

	// installation is set by ListInstallation only: an Access that names no
	// repos must fail rather than get a token for all of them.
	installation bool
}

// ListInstallation is the access InstallationRepos needs: read-only metadata
// of every repository the App is installed on, and nothing else.
func ListInstallation() Access { return Access{installation: true} }

// ReadContents is the access `plan` needs: read-only contents and metadata.
func ReadContents(repos ...string) Access {
	return Access{
		Repos: repos,
		Permissions: gogithub.InstallationPermissions{
			Contents: new("read"),
			Metadata: new("read"),
		},
	}
}

// Provider implements Clients for a token or a GitHub App.
type Provider struct {
	cfg     Config
	access  Access
	secrets *Secrets
	logger  *slog.Logger
	key     *rsa.PrivateKey
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]*gogithub.Client
}

// NewProvider validates cfg and registers its secrets. In App mode it reads
// and parses the private key; no token is minted until ClientFor is called.
func NewProvider(cfg Config, access Access, secrets *Secrets, logger *slog.Logger) (*Provider, error) {
	p := &Provider{
		cfg:     cfg,
		access:  access,
		secrets: secrets,
		logger:  logger,
		now:     time.Now,
		cache:   map[string]*gogithub.Client{},
	}
	if cfg.App == nil {
		secrets.Add(cfg.Token)
		return p, nil
	}
	pem, where := cfg.App.Key, "of App "+strconv.FormatInt(cfg.App.ID, 10)
	if pem == nil {
		var err error
		if pem, err = os.ReadFile(cfg.App.KeyFile); err != nil {
			return nil, fmt.Errorf("GitHub App private key: %w", err)
		}
		where = cfg.App.KeyFile
	}
	secrets.Add(string(pem))
	key, err := jwt.ParseRSAPrivateKeyFromPEM(pem)
	if err != nil {
		// The parser error never carries key material, but keep it out anyway.
		return nil, fmt.Errorf("GitHub App private key %s: not a valid RSA PEM key", where)
	}
	p.key = key
	return p, nil
}

// ClientFor returns a client for owner. In App mode it mints one installation
// token per owner, narrowed to the owner's repositories in Access, and caches
// it in memory for the life of the Provider.
func (p *Provider) ClientFor(ctx context.Context, owner string) (*gogithub.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := strings.ToLower(owner)
	if c, ok := p.cache[key]; ok {
		return c, nil
	}
	token := p.cfg.Token
	if p.cfg.App != nil {
		var err error
		if token, err = p.mint(ctx, owner); err != nil {
			return nil, err
		}
	}
	c, err := p.client(token)
	if err != nil {
		return nil, err
	}
	p.cache[key] = c
	return c, nil
}

func (p *Provider) client(token string) (*gogithub.Client, error) {
	return gogithub.NewClient(
		gogithub.WithTimeout(requestTimeout),
		gogithub.WithAuthToken(token),
		gogithub.WithURLs(&p.cfg.APIURL, nil),
	)
}

// mint finds the App installation for owner and creates a token limited to
// the owner's repositories and the requested permissions.
func (p *Provider) mint(ctx context.Context, owner string) (string, error) {
	if p.access.installation {
		return p.mintInstallation(ctx, owner)
	}
	var names []string
	for _, r := range p.access.Repos {
		o, n, _ := strings.Cut(r, "/")
		if strings.EqualFold(o, owner) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 {
		return "", fmt.Errorf("no repository of %s in the command's access list", owner)
	}

	appJWT, err := p.appJWT()
	if err != nil {
		return "", err
	}
	app, err := p.client(appJWT)
	if err != nil {
		return "", err
	}
	inst, _, err := app.Apps.GetRepositoryInstallation(ctx, owner, names[0])
	if err != nil {
		return "", fmt.Errorf("find GitHub App installation for %s/%s: %w", owner, names[0], err)
	}
	return p.token(ctx, app, inst.GetID(), owner, names, p.access.Permissions)
}

// mintInstallation creates a token for every repository of owner's
// installation, with read-only metadata whatever the Access says.
func (p *Provider) mintInstallation(ctx context.Context, owner string) (string, error) {
	appJWT, err := p.appJWT()
	if err != nil {
		return "", err
	}
	app, err := p.client(appJWT)
	if err != nil {
		return "", err
	}
	inst, _, err := app.Apps.GetOrganizationInstallation(ctx, owner)
	if IsNotFound(err) {
		inst, _, err = app.Apps.GetUserInstallation(ctx, owner)
	}
	if err != nil {
		return "", fmt.Errorf("find GitHub App installation for %s: %w", owner, err)
	}
	return p.token(ctx, app, inst.GetID(), owner, nil, gogithub.InstallationPermissions{Metadata: new("read")})
}

// token creates an installation token. Without names it covers every
// repository of the installation.
func (p *Provider) token(ctx context.Context, app *gogithub.Client, id int64, owner string, names []string, perms gogithub.InstallationPermissions) (string, error) {
	tok, _, err := app.Apps.CreateInstallationToken(ctx, id, gogithub.CreateInstallationTokenRequest{
		Repositories: names,
		Permissions:  &perms,
	})
	if err != nil {
		return "", fmt.Errorf("create installation token for %s: %w", owner, err)
	}
	p.secrets.Add(tok.GetToken())
	p.logger.DebugContext(ctx, "minted installation token",
		"owner", owner, "installation_id", id, "repositories", names,
		"expires_at", tok.GetExpiresAt().Time)
	return tok.GetToken(), nil
}

// InstallationRepos returns every repository of owner's App installation, with
// topics and custom properties. clients must have the access ListInstallation.
// A listing that may be incomplete is an error: repositories can move between
// pages while they are read.
func InstallationRepos(ctx context.Context, clients Clients, owner string) ([]*gogithub.Repository, error) {
	c, err := clients.ClientFor(ctx, owner)
	if err != nil {
		return nil, err
	}
	var repos []*gogithub.Repository
	seen := map[int64]bool{}
	opts := &gogithub.ListOptions{PerPage: 100}
	for {
		page, resp, err := c.Apps.ListRepos(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("list the repositories of the GitHub App installation for %s: %w", owner, err)
		}
		if page == nil || page.TotalCount == nil {
			return nil, fmt.Errorf("list the repositories of the GitHub App installation for %s: the answer has no total_count", owner)
		}
		for _, r := range page.Repositories {
			if !seen[r.GetID()] {
				seen[r.GetID()] = true
				repos = append(repos, r)
			}
		}
		if resp.NextPage == 0 {
			if len(repos) != *page.TotalCount {
				return nil, fmt.Errorf("list the repositories of the GitHub App installation for %s: got %d of %d", owner, len(repos), *page.TotalCount)
			}
			return repos, nil
		}
		opts.Page = resp.NextPage
	}
}

// AppSlug returns the App's slug from GET /app, signed with the App JWT. Its
// bot user's login is the slug followed by "[bot]". Token mode has no App.
func (p *Provider) AppSlug(ctx context.Context) (string, error) {
	if p.cfg.App == nil {
		return "", errors.New("no GitHub App configured")
	}
	appJWT, err := p.appJWT()
	if err != nil {
		return "", err
	}
	c, err := p.client(appJWT)
	if err != nil {
		return "", err
	}
	app, _, err := c.Apps.Get(ctx, "")
	if err != nil {
		return "", fmt.Errorf("read GitHub App %d: %w", p.cfg.App.ID, err)
	}
	return app.GetSlug(), nil
}

// appJWT signs a 9-minute App JWT, backdated 60s for clock drift.
func (p *Provider) appJWT() (string, error) {
	now := p.now()
	s, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    strconv.FormatInt(p.cfg.App.ID, 10),
		IssuedAt:  jwt.NewNumericDate(now.Add(-60 * time.Second)),
		ExpiresAt: jwt.NewNumericDate(now.Add(9 * time.Minute)),
	}).SignedString(p.key)
	if err != nil {
		return "", fmt.Errorf("sign GitHub App JWT: %w", err)
	}
	p.secrets.Add(s)
	return s, nil
}

// IsNotFound reports whether err is a GitHub 404.
func IsNotFound(err error) bool {
	var e *gogithub.ErrorResponse
	return errors.As(err, &e) && e.Response != nil && e.Response.StatusCode == http.StatusNotFound
}
