package reconcile

import (
	"reflect"
	"testing"

	"github.com/gjed/okf-operator/internal/plan"
)

// A repo without its own entry gets its page from the default.
func TestDefaultRoutesCreateThePage(t *testing.T) {
	f := newFixture(t, `version: 1
default:
  bundle: repos
  exclude: ["docs/audits/**"]
  routes:
    - page: repos/{repo}.md
      type: Repository
      paths: ["README.md", "docs/**"]
sources: []
`, "README.md", "docs/a.md", "docs/audits/old.md", "main.go")
	p, err := f.build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != testSource || p.Bundle != "repos" {
		t.Errorf("source %q, bundle %q", p.Source, p.Bundle)
	}
	want := []plan.Page{{Path: "repos/api.md", State: plan.StateCreate, Type: "Repository", SourcePaths: []string{"README.md", "docs/a.md"}}}
	if !reflect.DeepEqual(p.Pages, want) {
		t.Errorf("pages = %+v, want %+v", p.Pages, want)
	}
}
