package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	apimeta "k8s.io/apimachinery/pkg/api/meta"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
)

// batchFixture is newRunFixture with one routed page per name, all stale since
// runBase where the cursor is, and maxPages 2. Pages named in big are over the
// default token budget, so write drops them on every run.
type batchFixture struct {
	t       *testing.T
	fake    *githubtest.Fake
	r       *SourceReconciler
	runLogs *syncBuffer
	head    string
	now     time.Time
}

func newBatchFixture(t *testing.T, created time.Duration, pages []string, big ...string) *batchFixture {
	t.Helper()
	fake, _, _, r, _, runLogs := newRunFixture(t, newModel(t, pageReply), created)
	routes := "version: 1\nsources:\n  - repo: acme/api\n    bundle: product\n    routes:\n"
	var files []map[string]any
	for _, name := range pages {
		src := name + "/a.go"
		fake.SetFile("acme/api", "main", src, "package a\n")
		routes += fmt.Sprintf("      - page: product/%s.md\n        paths: [\"%s/**\"]\n", name, name)
		files = append(files, map[string]any{"filename": src, "status": "modified", "changes": 2, "patch": "@@ -1 +1 @@\n-package old\n+package a\n"})
		page := strings.Replace(runOldPage, "src/a.go", src, 1)
		if slices.Contains(big, name) {
			page += strings.Repeat("A long line of the page.\n", 2500)
		}
		fake.SetFile("acme/kb", "main", "product/"+name+".md", page)
	}
	// Small pages sorting first are the style references, so a large page never
	// counts against another page's budget.
	for _, p := range []string{"product/0a.md", "product/0b.md"} {
		fake.SetFile("acme/kb", "main", p, "---\ntype: concept\n---\n# Reference\n")
	}
	head := fake.Ref("acme/api", "main")
	fake.SetRepo("acme/api", "main", head)
	b, err := json.Marshal(map[string]any{"status": "ahead", "files": files})
	if err != nil {
		t.Fatal(err)
	}
	fake.SetCompare("acme/api", runBase, head, b)
	fake.SetFile("acme/kb", "main", ".kb/routing.yaml", routes)
	fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", runBase+"\n")
	setLimits(t, r, v1alpha1.Limits{MaxPages: 2})
	return &batchFixture{t: t, fake: fake, r: r, runLogs: runLogs, head: head, now: time.Now().Truncate(time.Second)}
}

// run runs the Source five minutes after the previous run.
func (f *batchFixture) run() v1alpha1.SourceStatus {
	f.t.Helper()
	f.now = f.now.Add(5 * time.Minute)
	at := f.now
	f.r.Now = func() time.Time { return at }
	return runSource(f.t, f.r)
}

// finish runs the Source until the cursor moves and checks every run before:
// it succeeded and left the cursor alone.
func (f *batchFixture) finish() (runs int) {
	f.t.Helper()
	for runs = 1; runs <= 10; runs++ {
		st := f.run()
		if st.LastError != "" || st.LastRunMode != v1alpha1.ModeReconcile {
			f.t.Fatalf("run %d: status = %+v\n%s", runs, st, f.runLogs.String())
		}
		if cursorOf(f.fake) != runBase+"\n" {
			return runs
		}
		if st.LastReconcileTime != nil {
			f.t.Fatalf("run %d: a partial batch set lastReconcileTime", runs)
		}
	}
	f.t.Fatalf("the cursor never moved\n%s", f.runLogs.String())
	return 0
}

func (f *batchFixture) wantUpdated(pages ...string) {
	f.t.Helper()
	got := f.fake.Files("acme/kb", "okf/acme/api")
	for _, name := range pages {
		if !strings.Contains(got["product/"+name+".md"], "Package a.") {
			f.t.Errorf("page %s was not updated: %.200q", name, got["product/"+name+".md"])
		}
	}
}

func TestRunnerReconcilesOverMaxPagesInBatches(t *testing.T) {
	pages := []string{"p1", "p2", "p3", "p4", "p5"}
	f := newBatchFixture(t, 8*24*time.Hour, pages)
	if runs := f.finish(); runs != 3 {
		t.Errorf("runs = %d, want 3", runs)
	}
	if c := cursorOf(f.fake); c != f.head+"\n" {
		t.Errorf("cursor = %q, want %s", c, f.head)
	}
	f.wantUpdated(pages...)
	if st := getSource(t, f.r, "api").Status; st.LastReconcileTime == nil || st.LastCursor != f.head {
		t.Errorf("status = %+v", st)
	}
}

// The first maxPages pages are dropped by every run: the next batch starts
// after them.
func TestRunnerBatchesPassAlwaysDroppedPages(t *testing.T) {
	f := newBatchFixture(t, 8*24*time.Hour, []string{"a1", "a2", "p1", "p2", "p3"}, "a1", "a2")
	f.finish()
	f.wantUpdated("p1", "p2", "p3")
	want := []v1alpha1.DroppedPage{
		{Path: "product/a1.md", Reason: "over_budget", MaxTokensPerPage: DefaultMaxTokensPerPage},
		{Path: "product/a2.md", Reason: "over_budget", MaxTokensPerPage: DefaultMaxTokensPerPage},
	}
	if st := getSource(t, f.r, "api").Status; !slices.Equal(st.DroppedPages, want) {
		t.Errorf("droppedPages = %+v", st.DroppedPages)
	}
}

// The source moves between two batches: every batch runs at the first one's
// commit, and the plan run after the last one picks up the new commit.
func TestRunnerBatchesKeepTheirCommit(t *testing.T) {
	f := newBatchFixture(t, 8*24*time.Hour, []string{"p1", "p2", "p3"})
	if st := f.run(); st.LastError != "" || cursorOf(f.fake) != runBase+"\n" {
		t.Fatalf("first batch: status = %+v\n%s", st, f.runLogs.String())
	}
	f.fake.SetFile("acme/api", "main", "p1/a.go", "package a // v2\n")
	next := f.fake.Ref("acme/api", "main")
	f.fake.SetRepo("acme/api", "main", next)
	f.fake.SetCompare("acme/api", f.head, next, []byte(`{"status":"ahead","files":[
		{"filename":"p1/a.go","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-package a\n+package a // v2\n"}]}`))

	f.finish()
	if c := cursorOf(f.fake); c != f.head+"\n" {
		t.Fatalf("cursor = %q, want the first batch's commit %s", c, f.head)
	}
	f.wantUpdated("p1", "p2", "p3")
	if _, ok := f.r.Tracker.caughtUp[ns+"/api"]; ok {
		t.Error("the last batch ran behind HEAD and reported the cursor caught up")
	}
	st := f.run()
	if st.LastRunMode != v1alpha1.ModePlan || st.LastError != "" || cursorOf(f.fake) != next+"\n" {
		t.Fatalf("plan run: status = %+v, cursor %q\n%s", st, cursorOf(f.fake), f.runLogs.String())
	}
}

// A plan run over maxPages asks for a reconcile, which finishes in batches.
func TestRunnerPlanOverMaxPagesIsContinuedByReconcile(t *testing.T) {
	pages := []string{"p1", "p2", "p3"}
	f := newBatchFixture(t, 0, pages)
	st := f.run()
	cond := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReady)
	if st.LastRunMode != v1alpha1.ModePlan || cond == nil || cond.Reason != reasonReconcileRequired {
		t.Fatalf("plan run: status = %+v", st)
	}
	f.finish()
	if c := cursorOf(f.fake); c != f.head+"\n" {
		t.Errorf("cursor = %q", c)
	}
	f.wantUpdated(pages...)
}

// A repair over maxPages regenerates the first pages and drops the rest,
// which the next reconcile picks up.
func TestRunnerRepairOverMaxPagesDropsTheRest(t *testing.T) {
	section := "<!-- okf:range " + runCursor + ".." + runBase + " -->\n### "
	for name, heading := range map[string]string{"over the range": "acme/api", "from provenance": "reconcile acme/api"} {
		t.Run(name, func(t *testing.T) {
			body := "Knowledge updates.\n\n" + section + heading + "\n\nPages:\n\n- changed: `" + runPagePath + "`\n"
			fake, m, r, _, _ := botPRFixture(t, body, "dirty", "clean")
			// The range ends where the pages were generated: move them behind it.
			end := fake.Ref("acme/api", "main")
			body = strings.ReplaceAll(body, ".."+runBase, ".."+end)
			fake.SetPullBody("acme/kb", 1, body)
			fake.SetCompare("acme/api", runCursor, end, []byte(`{"status":"ahead","files":[
				{"filename":"src/a.go","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-package old\n+package a\n"}]}`))
			fake.SetFile("acme/kb", "main", runPagePath, humanPage)
			// A second conflicting page, over maxPages 1 together with the first.
			fake.SetFile("acme/kb", "main", ".kb/routing.yaml", runRouting+"      - page: product/other.md\n        paths: [\"src/**\"]\n")
			fake.SetFile("acme/kb", "main", "product/other.md", humanPage)
			setLimits(t, r, v1alpha1.Limits{MaxPages: 1})

			st := runSource(t, r)
			want := []v1alpha1.DroppedPage{{Path: "product/other.md", Reason: "over_page_limit"}}
			// Over the range, the repaired head is gated with the plan of the
			// whole range, and the fake serves no PR for the gate.
			gated := heading == "acme/api"
			if strings.HasPrefix(st.LastError, "gate: ") != gated || !gated && st.LastError != "" || !slices.Equal(st.DroppedPages, want) {
				t.Fatalf("status = %+v", st)
			}
			files := fake.Files("acme/kb", "okf/acme/api")
			if !strings.Contains(files[runPagePath], "Package a.") || files["product/other.md"] != humanPage || m.calls != 1 {
				t.Fatalf("model calls %d, files = %v", m.calls, files)
			}
			if body := fake.PullRequests("acme/kb")[0].Body; !strings.Contains(body, "- kept: `product/other.md` (over the page limit") {
				t.Errorf("body = %q", body)
			}

			r.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
			if st = runSource(t, r); st.LastError != "" || st.LastRunMode != v1alpha1.ModeReconcile || len(st.DroppedPages) != 0 {
				t.Fatalf("reconcile run: status = %+v", st)
			}
		})
	}
}

// A conflict between two batches is repaired and the reconcile finishes.
func TestRunnerRepairsBetweenBatches(t *testing.T) {
	f := newBatchFixture(t, 8*24*time.Hour, []string{"p1", "p2", "p3"})
	if st := f.run(); st.LastError != "" || st.ReconcileProgress == nil {
		t.Fatalf("first batch: status = %+v\n%s", st, f.runLogs.String())
	}
	n := f.fake.PullRequests("acme/kb")[0].Number
	human := strings.Replace(runOldPage, "src/a.go", "p1/a.go", 1) + "\nEdited by a human.\n"
	f.fake.SetFile("acme/kb", "main", "product/p1.md", human)
	f.fake.SetMergeStates("acme/kb", n, "dirty", "clean")

	if runs := f.finish(); runs != 1 {
		t.Errorf("runs = %d, want 1", runs)
	}
	if c := cursorOf(f.fake); c != f.head+"\n" {
		t.Errorf("cursor = %q, want %s", c, f.head)
	}
	f.wantUpdated("p1", "p2", "p3")
	if body := f.fake.PullRequests("acme/kb")[0].Body; !strings.Contains(body, "regenerated from their provenance") {
		t.Errorf("body = %q", body)
	}
}

// An older CRD prunes status.reconcileProgress: each batch starts at the first
// page again, where the finished pages are current on the bot branch.
func TestRunnerBatchesWithoutRecordedProgress(t *testing.T) {
	pages := []string{"p1", "p2", "p3"}
	f := newBatchFixture(t, 8*24*time.Hour, pages)
	if st := f.run(); st.LastError != "" || st.ReconcileProgress == nil {
		t.Fatalf("first batch: status = %+v\n%s", st, f.runLogs.String())
	}
	src := getSource(t, f.r, "api")
	src.Status.ReconcileProgress = nil
	if err := f.r.Client.Status().Update(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if runs := f.finish(); runs != 1 {
		t.Errorf("runs = %d, want 1", runs)
	}
	f.wantUpdated(pages...)
}
