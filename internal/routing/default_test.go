package routing

import (
	"reflect"
	"strings"
	"testing"
)

const withDefault = `version: 1
default:
  bundle: repos
  exclude: ["docs/audits/**"]
  routes:
    - page: repos/{repo}.md
      type: Repository
      paths: ["README.md", "docs/**"]
sources:
  - repo: acme/api
    bundle: product
    routes:
      - page: product/services/api.md
        paths: ["api/**"]
`

func parse(t *testing.T, yaml string) *Map {
	t.Helper()
	m, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDefaultCoversOtherRepos(t *testing.T) {
	m := parse(t, withDefault)
	want := &Source{
		Repo:    "Acme/Web",
		Bundle:  "repos",
		Exclude: []string{"docs/audits/**"},
		Routes:  []Route{{Page: "repos/web.md", Type: "Repository", Paths: []string{"README.md", "docs/**"}}},
	}
	if got := m.Source("Acme/Web"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if got := m.Source("acme/web"); got == nil || !reflect.DeepEqual(got.Routes, want.Routes) {
		t.Fatalf("another spelling of the repo gives other routes: %+v", got)
	}
}

func TestExplicitEntryReplacesDefault(t *testing.T) {
	want := &Source{
		Repo:   "acme/api",
		Bundle: "product",
		Routes: []Route{{Page: "product/services/api.md", Paths: []string{"api/**"}}},
	}
	if got := parse(t, withDefault).Source("ACME/Api"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestDefaultOwner(t *testing.T) {
	m := parse(t, strings.Replace(withDefault, "repos/{repo}.md", "repos/{owner}/{repo}.md", 1))
	for repo, want := range map[string]string{
		"Acme/Web":  "repos/acme/web.md",
		"Other/Web": "repos/other/web.md",
	} {
		if s := m.Source(repo); s == nil || s.Routes[0].Page != want {
			t.Errorf("%s: got %+v, want page %s", repo, s, want)
		}
	}
}

func TestDefaultDoesNotCover(t *testing.T) {
	tests := []struct{ name, page, repo string }{
		{"index", "repos/{repo}.md", "acme/index"},
		{"index in upper case", "repos/{repo}.md", "acme/INDEX"},
		{"log", "repos/{repo}.md", "acme/log"},
		{"kb directory", "repos/{repo}/readme.md", "acme/.kb"},
		{"dot-dot", "repos/{repo}/readme.md", "acme/.."},
		{"dot", "repos/{repo}/readme.md", "acme/."},
		{"not owner/name", "repos/{repo}.md", "acme"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := parse(t, strings.Replace(withDefault, "repos/{repo}.md", tt.page, 1))
			if s := m.Source(tt.repo); s != nil {
				t.Fatalf("got %+v, want nil", s)
			}
		})
	}
}

// One bad page is enough: the repo is not covered by the other routes either.
func TestDefaultDoesNotCoverPartly(t *testing.T) {
	m := parse(t, strings.Replace(withDefault, "sources:", `    - page: repos/{repo}/api.md
      type: API
      paths: ["api/**"]
sources:`, 1))
	if s := m.Source("acme/web"); s == nil || len(s.Routes) != 2 {
		t.Fatalf("got %+v, want 2 routes", s)
	}
	if s := m.Source("acme/log"); s != nil {
		t.Fatalf("got %+v, want nil", s)
	}
}

func TestDefaultLookupsAreIndependent(t *testing.T) {
	m := parse(t, withDefault)
	a := m.Source("acme/a")
	a.Exclude[0], a.Routes[0].Page, a.Routes[0].Paths[0] = "x", "x", "x"

	want := &Source{
		Repo:    "acme/b",
		Bundle:  "repos",
		Exclude: []string{"docs/audits/**"},
		Routes:  []Route{{Page: "repos/b.md", Type: "Repository", Paths: []string{"README.md", "docs/**"}}},
	}
	if b := m.Source("acme/b"); !reflect.DeepEqual(b, want) {
		t.Fatalf("got  %+v\nwant %+v", b, want)
	}
	if !reflect.DeepEqual(m, parse(t, withDefault)) {
		t.Fatalf("a lookup changed the map: %+v", m.Default)
	}
}

func TestParseDefaultFails(t *testing.T) {
	const page = "repos/{repo}.md"
	replace := func(old, with string) string { return strings.Replace(withDefault, old, with, 1) }
	tests := []struct {
		name string
		yaml string
		want []string
	}{
		{"repo key", replace("  bundle: repos", "  repo: acme/web\n  bundle: repos"), []string{"repo"}},
		{"bad bundle", replace("bundle: repos", "bundle: ../repos"), []string{`default: bundle "../repos" is not a relative directory`}},
		{"placeholder in bundle", strings.NewReplacer("bundle: repos", `bundle: "{repo}"`, page, `"{repo}/readme.md"`).Replace(withDefault),
			[]string{`default: bundle "{repo}" contains a brace`}},
		{"invalid exclude", replace("docs/audits/**", "{a"), []string{`default: invalid exclude glob "{a"`}},
		{"invalid glob", replace("README.md", "[a"), []string{`default routes[0]: invalid glob "[a"`}},
		{"no paths", replace(`["README.md", "docs/**"]`, "[]"), []string{"default routes[0]: no paths"}},
		{"page outside bundle", replace(page, "product/{repo}.md"), []string{`default routes[0]: default target "product/{repo}.md": outside bundle "repos"`}},
		{"path traversal", replace(page, "repos/../{repo}.md"), []string{`".." segment`}},
		{"non-md page", replace(page, "repos/{repo}"), []string{"not a .md page"}},
		{"conflicting types", replace("sources:", "    - page: repos/{repo}.md\n      type: Service\n      paths: [\"x\"]\nsources:"),
			[]string{`default routes[1]: page "repos/{repo}.md" has conflicting types "Repository" and "Service"`}},
		{"no repo placeholder", replace(page, "repos/{owner}.md"), []string{`default routes[0]: page "repos/{owner}.md" does not contain {repo}`}},
		{"unknown placeholder", replace(page, `"repos/{repo}-{name}.md"`), []string{"unknown placeholder", "{repo} and {owner}"}},
		{"placeholder in upper case", replace(page, "repos/{Repo}.md"), []string{"does not contain {repo}", "unknown placeholder"}},
		{"stray brace", replace(page, "repos/{repo}}.md"), []string{"unknown placeholder"}},
		{"nested placeholder", replace(page, "repos/{repo}/{re{repo}po}.md"), []string{"unknown placeholder"}},
		{"overlapping names", replace("sources:", "    - page: repos/{repo}-api.md\n      type: API\n      paths: [\"api/**\"]\nsources:"),
			[]string{`default routes[1]: page "repos/{repo}-api.md" has a placeholder next to other text`}},
		{"text before a placeholder", replace(page, "repos/kb-{repo}/api.md"), []string{"next to other text"}},
		{"owner and repo in one segment", replace(page, "repos/{owner}-{repo}.md"), []string{"next to other text"}},
		{"owner next to text", replace(page, "repos/by-{owner}/{repo}.md"), []string{"next to other text"}},
		{"extension on a directory", replace(page, "repos/{repo}.md/api.md"), []string{"next to other text"}},
		{"no type", replace("      type: Repository\n", ""), []string{"default routes[0]: no type"}},
		{"no routes", "version: 1\ndefault:\n  bundle: repos\n", []string{"default: no routes"}},
		{"every problem at once", strings.NewReplacer("bundle: repos", "bundle: /repos", "      type: Repository\n", "", "acme/api", "acme").Replace(withDefault),
			[]string{`default: bundle "/repos"`, "default routes[0]: no type", `repo "acme" is not owner/name`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil {
				t.Fatal("want error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}
