package reconcile

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/gjed/okf-operator/internal/github"
	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/write"
)

// A widened page with a changed file of 50 kB, a 9 kB patch for it and 9 kB of
// new files fits in the default token budget: only the new files go whole.
func TestWidenedPageFitsTheDefaultBudget(t *testing.T) {
	f := newFixture(t, widenedRouting)
	f.fake.SetFile(testSource, "main", "src/changed.go", strings.Repeat("// changed\n", 50_000/11))
	f.fake.SetFile(testSource, "main", "src/new.go", strings.Repeat("// new one\n", 9_000/11))
	f.head = f.fake.Ref(testSource, "main")
	f.fake.SetRepo(testSource, "main", f.head)
	f.cursor(f.head)
	f.page("product/w.md", recorded(baseB, []string{"src/changed.go"}, "src/changed.go"))
	f.compare(baseB, "ahead", map[string]any{
		"filename": "src/changed.go", "status": "modified", "changes": 900,
		"patch": "@@ -1,0 +1,900 @@\n" + strings.Repeat("+// added\n", 9_000/10),
	})

	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	built, err := f.build(t.Context(), func(d *Deps) { d.Logger = log })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "evidence=hunks whole_paths=1") {
		t.Errorf("the log does not show that the page has both kinds of evidence:\n%s", logs.String())
	}
	var buf bytes.Buffer
	if err := plan.Encode(&buf, built); err != nil {
		t.Fatal(err)
	}
	p, err := write.DecodePlan(&buf)
	if err != nil {
		t.Fatal(err)
	}
	prov, err := github.NewProvider(github.Config{APIURL: f.fake.APIURL(), Token: "ghp_test0123456789"},
		github.ReadContents(testSource, testKB), &github.Secrets{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := write.Run(t.Context(), p, write.Deps{
		Source: plan.GitHubDiffer{Clients: prov}, Model: &rewriteModel{}, Validator: write.BaseValidator{}, KnowledgeDir: f.dir,
		ModelName: "m1", ToolVersion: "1.0.0", MaxPages: 10, MaxTokensPerPage: 16000,
		Now: func() time.Time { return time.Unix(0, 0) }, Logger: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pages[0].Result != write.ResultChanged {
		t.Errorf("page = %+v, want changed:\n%s", rep.Pages[0], logs.String())
	}
	if next, err := f.build(t.Context()); err != nil || len(next.Pages) != 0 {
		t.Errorf("next reconcile = %+v, %v, want nothing", next, err)
	}
}
