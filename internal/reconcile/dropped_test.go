package reconcile

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gjed/okf-operator/internal/github"
	"github.com/gjed/okf-operator/internal/model"
	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/write"
)

const droppedRouting = "version: 1\nsources:\n  - repo: acme/api\n    bundle: product\n    routes:\n" +
	"      - page: product/p.md\n        paths: [\"src/a.go\", \"src/b.go\"]\n"

// rewriteModel answers every prompt with a new page body and records the prompts.
type rewriteModel struct {
	mu      sync.Mutex
	prompts []string
}

func (m *rewriteModel) Complete(_ context.Context, r model.Request) (model.Reply, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prompts = append(m.prompts, r.User)
	body := strings.Repeat("More. ", len(m.prompts))
	return model.Reply{Text: "---\ntype: concept\nsource_repo: x\n---\n# Page\n\n" + body + "\n", FinishReason: "stop"}, nil
}

// A page whose change was dropped, and that a later run updated from another
// file, is planned by reconcile with the whole dropped file, also when that
// file changed again in between.
func TestDroppedChangeSurvivesALaterUpdate(t *testing.T) {
	for _, again := range []string{"", "plan", "reconcile"} {
		t.Run("changed again: "+again, func(t *testing.T) {
			f := newFixture(t, droppedRouting, "src/a.go", "src/b.go")
			f.page("product/p.md", recorded(baseB, []string{"src/a.go", "src/b.go"}, "src/a.go", "src/b.go"))
			compare := func(base, head string, files ...map[string]any) {
				t.Helper()
				body, err := json.Marshal(map[string]any{"status": "ahead", "files": append([]map[string]any{}, files...)})
				if err != nil {
					t.Fatal(err)
				}
				f.fake.SetCompare(testSource, base, head, body)
			}
			patched := func(path string) map[string]any {
				return map[string]any{"filename": path, "status": "modified", "changes": 2, "patch": "@@ -1 +1 @@\n-old\n+new\n"}
			}
			prov, err := github.NewProvider(github.Config{APIURL: f.fake.APIURL(), Token: "ghp_test0123456789"},
				github.ReadContents(testSource, testKB), &github.Secrets{}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			llm := &rewriteModel{}
			differ := plan.GitHubDiffer{Clients: prov}
			run := func(p *plan.Plan, want string) {
				t.Helper()
				rep, err := write.Run(t.Context(), p, write.Deps{
					Source: differ, Model: llm, Validator: write.BaseValidator{}, KnowledgeDir: f.dir,
					ModelName: "m1", ToolVersion: "1.0.0", MaxPages: 10, MaxTokensPerPage: 16000,
					Now: func() time.Time { return time.Unix(0, 0) }, Logger: slog.New(slog.DiscardHandler),
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(rep.Pages) != 1 || rep.Pages[0].Result != want {
					t.Fatalf("pages = %+v, want %s", rep.Pages, want)
				}
			}
			version1 := func(from, to, path string) *plan.Plan {
				return &plan.Plan{
					Version: plan.Version, Source: testSource, Bundle: "product", From: from, To: to,
					ChangedPaths: []plan.ChangedPath{{Path: path, Status: "modified"}},
					Pages:        []plan.Page{{Path: "product/p.md", State: plan.StateUpdate, Type: "concept", SourcePaths: []string{path}}},
				}
			}

			// S0..S1: the compare omits the patch of src/a.go, so write drops the page.
			compare(baseB, baseC, map[string]any{"filename": "src/a.go", "status": "modified", "changes": 2})
			run(version1(baseB, baseC, "src/a.go"), write.ResultDropped)
			// S1..S2: src/b.go changes and the page is updated.
			s2 := f.head
			if again != "" {
				s2 = baseD
			}
			compare(baseC, s2, patched("src/b.go"))
			run(version1(baseC, s2, "src/b.go"), write.ResultChanged)
			// S2..head: src/a.go changes again.
			switch again {
			case "plan":
				compare(baseD, f.head, patched("src/a.go"))
				run(version1(baseD, f.head, "src/a.go"), write.ResultChanged)
			case "reconcile":
				compare(baseD, f.head, patched("src/a.go"))
			}

			f.cursor(f.head)
			p, err := f.build(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Reconcile.Pages) != 1 || p.Reconcile.Pages[0].Reason != plan.ReasonWidened || p.Reconcile.Pages[0].Evidence != plan.EvidenceFiles {
				t.Fatalf("entries = %+v, want the page widened", p.Reconcile.Pages)
			}
			run(p, write.ResultChanged)
			if last := llm.prompts[len(llm.prompts)-1]; !strings.Contains(last, "content of src/a.go") {
				t.Errorf("prompt lacks the whole src/a.go:\n%s", last)
			}
			if second, err := f.build(t.Context()); err != nil || len(second.Pages) != 0 {
				t.Errorf("second reconcile = %+v, %v, want nothing", second, err)
			}
		})
	}
}

// The CLI hands the plan over as JSON, so an entry whose every routed path
// waits for a later run must keep its empty set: an omitted one makes write
// carry the page's set forward with the files of the hunks.
func TestEmptyRoutedPathsSurviveThePlanJSON(t *testing.T) {
	f := newFixture(t, "version: 1\nsources:\n  - repo: acme/api\n    bundle: product\n    routes:\n"+
		"      - page: product/p.md\n        paths: [\"src/a.go\", \"src/c.go\"]\n", "src/a.go")
	f.cursor(f.head)
	f.page("product/p.md", recorded(baseB, []string{"src/c.go"}, "src/c.go"))
	f.compare(baseB, "ahead",
		map[string]any{"filename": "src/a.go", "status": "modified", "changes": 2, "patch": "@@ -1 +1 @@\n-old\n+new\n"},
		map[string]any{"filename": "src/c.go", "status": "removed", "changes": 1, "patch": "@@ -1 +0,0 @@\n-old\n"})
	built, err := f.build(t.Context())
	if err != nil {
		t.Fatal(err)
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
	if _, err := write.Run(t.Context(), p, write.Deps{
		Source: plan.GitHubDiffer{Clients: prov}, Model: &rewriteModel{}, Validator: write.BaseValidator{}, KnowledgeDir: f.dir,
		ModelName: "m1", ToolVersion: "1.0.0", MaxPages: 10, MaxTokensPerPage: 16000,
		Now: func() time.Time { return time.Unix(0, 0) }, Logger: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatal(err)
	}
	next, err := f.build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Reconcile.Pages) != 1 || next.Reconcile.Pages[0].Reason != plan.ReasonWidened {
		t.Fatalf("next entries = %+v, want the page widened", next.Reconcile.Pages)
	}
}
