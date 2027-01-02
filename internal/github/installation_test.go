package github

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gjed/okf-operator/internal/github/githubtest"
)

func installationProvider(t *testing.T, fake *githubtest.Fake, a Access) *Provider {
	t.Helper()
	keyFile, _ := githubtest.WriteKey(t)
	p, err := NewProvider(Config{APIURL: fake.APIURL(), App: &AppConfig{ID: 7, KeyFile: keyFile}}, a, &Secrets{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func installed(n int) []githubtest.InstallationRepo {
	var out []githubtest.InstallationRepo
	for i := range n {
		out = append(out, githubtest.InstallationRepo{
			FullName: fmt.Sprintf("acme/r%d", i), Topics: []string{"okf"}, Properties: map[string]any{"team": "infra"},
		})
	}
	return out
}

func TestInstallationReposOfAnOrganizationAndAUser(t *testing.T) {
	for _, user := range []bool{false, true} {
		fake := githubtest.New(t)
		fake.SetInstallation(githubtest.Installation{Owner: "acme", User: user, Repos: installed(5), PageSize: 2})
		repos, err := InstallationRepos(context.Background(), installationProvider(t, fake, ListInstallation()), "acme")
		if err != nil {
			t.Fatalf("user %v: %v", user, err)
		}
		if len(repos) != 5 || repos[4].GetFullName() != "acme/r4" || repos[4].Topics[0] != "okf" || repos[4].CustomProperties["team"] != "infra" {
			t.Errorf("user %v: repos = %v", user, repos)
		}
		// The token covers the installation and can read metadata only.
		reqs := fake.TokenRequests()
		want := map[string]any{"permissions": map[string]any{"metadata": "read"}}
		if len(reqs) != 1 || !reflect.DeepEqual(reqs[0].Body, want) {
			t.Errorf("user %v: token requests = %+v, want one with %v", user, reqs, want)
		}
	}
}

func TestInstallationReposIncomplete(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*githubtest.Fake, *githubtest.Installation)
		want string
	}{
		"failing second page": {func(_ *githubtest.Fake, in *githubtest.Installation) { in.FailPage = 2 }, "502"},
		"too few":             {func(_ *githubtest.Fake, in *githubtest.Installation) { in.TotalCount = new(6) }, "got 5 of 6"},
		"too many":            {func(_ *githubtest.Fake, in *githubtest.Installation) { in.TotalCount = new(4) }, "got 5 of 4"},
		"repeated repo":       {func(_ *githubtest.Fake, in *githubtest.Installation) { in.Repos[4].ID = 1 }, "got 4 of 5"},
		"not installed":       {func(_ *githubtest.Fake, in *githubtest.Installation) { in.Owner = "other" }, "installation for acme"},
		"failing organization lookup": {func(f *githubtest.Fake, in *githubtest.Installation) {
			in.User = true
			f.FailStatus["/orgs/acme/installation"] = http.StatusForbidden
		}, "403"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := githubtest.New(t)
			in := githubtest.Installation{Owner: "acme", Repos: installed(5), PageSize: 2}
			tc.edit(fake, &in)
			fake.SetInstallation(in)
			repos, err := InstallationRepos(context.Background(), installationProvider(t, fake, ListInstallation()), "acme")
			if err == nil || repos != nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("repos = %v, err = %v, want %q", repos, err, tc.want)
			}
		})
	}
}

// Only ListInstallation gives a token for the whole installation: an access
// that names no repos of the owner still fails.
func TestInstallationAccessIsExplicit(t *testing.T) {
	fake := githubtest.New(t)
	fake.SetInstallation(githubtest.Installation{Owner: "acme", Repos: installed(1)})
	for _, a := range []Access{{}, ReadContents(), ReadContents("other/lib")} {
		if _, err := installationProvider(t, fake, a).ClientFor(context.Background(), "acme"); err == nil {
			t.Errorf("access %+v got a client", a)
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("%d GitHub requests, want none", n)
	}
}
