package plan

import (
	"log/slog"
	"reflect"
	"testing"

	"github.com/gjed/okf-operator/internal/routing"
)

// A repo without its own entry is planned from the default.
func TestBuildDefaultRoutes(t *testing.T) {
	rm, err := routing.Parse([]byte(`version: 1
default:
  bundle: repos
  exclude: ["docs/audits/**"]
  routes:
    - page: repos/{repo}.md
      type: Repository
      paths: ["README.md", "docs/**"]
`))
	if err != nil {
		t.Fatal(err)
	}
	changes := []ChangedPath{
		{Path: "README.md", Status: "modified"},
		{Path: "docs/audits/old.md", Status: "added"},
		{Path: "main.go", Status: "modified"},
	}
	for _, tt := range []struct {
		state string
		pages fakePages
	}{
		{StateCreate, fakePages{}},
		{StateUpdate, fakePages{"repos/web.md": true}},
	} {
		t.Run(tt.state, func(t *testing.T) {
			got, err := Build(t.Context(), "Acme/Web", "", Deps{
				Routing: rm,
				Cursor:  fakeCursor{sha: cursorSHA, found: true},
				Differ:  &fakeDiffer{changes: changes},
				Pages:   tt.pages,
				Logger:  slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			want := &Plan{
				Version: 1, Source: "Acme/Web", Bundle: "repos", From: cursorSHA, To: headSHA,
				ChangedPaths: changes,
				Pages:        []Page{{Path: "repos/web.md", State: tt.state, Type: "Repository", SourcePaths: []string{"README.md"}}},
				Unrouted:     []string{"main.go"},
				Excluded:     []string{"docs/audits/old.md"},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}
