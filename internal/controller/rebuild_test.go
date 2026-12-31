package controller

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
	"github.com/gjed/okf-operator/internal/propose"
)

const (
	emptyBox  = "- [ ] <!-- okf:rebase -->If you want to rebase/regenerate this PR, check this box"
	tickedBox = "- [x] <!-- okf:rebase -->If you want to rebase/regenerate this PR, check this box"
)

func prBody(fake *githubtest.Fake, n int) string {
	for _, p := range fake.PullRequests("acme/kb") {
		if p.Number == n {
			return p.Body
		}
	}
	return ""
}

// tickBox puts a ticked box above the body of PR n.
func tickBox(fake *githubtest.Fake, n int) {
	fake.SetPullBody("acme/kb", n, tickedBox+"\n\n"+prBody(fake, n))
}

func patchPR(n int) string { return "PATCH /repos/acme/kb/pulls/" + strconv.Itoa(n) }

// The box is in the PRs the controller opens, and in open ones it adds to.
func TestRunnerRebuildBoxIsInEveryPR(t *testing.T) {
	for name, open := range map[string]bool{"new PR": false, "open PR": true} {
		t.Run(name, func(t *testing.T) {
			f := newMovedRun(t)
			if open {
				f.openBotPR("clean")
			}
			_, st := f.run(t)
			if st.LastPR == nil {
				t.Fatalf("status = %+v", st)
			}
			head, _, ok := strings.Cut(prBody(f.fake, st.LastPR.Number), "<!-- okf:range ")
			if !ok || strings.Count(head, emptyBox) != 1 {
				t.Errorf("text before the first range = %q", head)
			}
		})
	}
}

// One tick rebuilds every page of a plan PR once, over two runs. The new head
// is reviewed and approved like a repaired one.
func TestRunnerRebuildsAPlanPR(t *testing.T) {
	// The PR is behind: a rebuild takes the place of update-branch.
	f := newRereview(t, "behind", "clean", 2)
	f.fake.SetFile("acme/kb", "main", "product/news.md", "---\ntype: concept\n---\n# News\n")
	f.fake.SetFile("acme/kb", botBranch, "notes/todo.md", "pushed by hand\n")
	f.fake.SetFile("acme/kb", botBranch, rrExtra, provPage(f.head, "Edited by hand."))
	old, def := f.fake.Ref("acme/kb", botBranch), f.fake.Ref("acme/kb", "main")
	approveOldHead(f.fake, f.n, old)
	tickBox(f.fake, f.n)

	f.run(t)
	head := f.fake.Ref("acme/kb", botBranch)
	if !slices.Equal(f.fake.Parents("acme/kb", head), []string{def, old}) || len(f.fake.UpdateBranches()) != 0 {
		t.Fatalf("parents = %v, update-branch calls = %v", f.fake.Parents("acme/kb", head), f.fake.UpdateBranches())
	}
	files := f.fake.Files("acme/kb", head)
	for _, p := range []string{runPagePath, rrExtra} {
		if !strings.Contains(files[p], "Package a.") || !strings.Contains(files[p], "source_sha: "+f.head) {
			t.Errorf("%s = %q", p, files[p])
		}
	}
	if _, ok := files["notes/todo.md"]; ok || files["product/news.md"] == "" {
		t.Errorf("files = %v", files)
	}
	if got := reviewStates(f.fake, f.n); got[1] != "DISMISSED" || got[2] != "APPROVED" {
		t.Errorf("review states = %v", got)
	}
	f.approvedHead(t)
	if f.model.calls != 4 {
		t.Fatalf("model calls = %d, want 2 writes and 2 reviews", f.model.calls)
	}
	body := prBody(f.fake, f.n)
	if propose.RebuildRequested(body) || strings.Count(body, "### Rebuild\n") != 1 || !strings.Contains(body, "- `notes/todo.md`\n") {
		t.Errorf("body:\n%s", body)
	}
	if c := cursorOf(f.fake); c != f.head+"\n" {
		t.Errorf("cursor = %q", c)
	}

	f.run(t)
	if f.model.calls != 4 || f.fake.Ref("acme/kb", botBranch) != head || prBody(f.fake, f.n) != body || len(f.posted()) != 1 {
		t.Errorf("the second run rebuilt again: model calls %d, body:\n%s", f.model.calls, prBody(f.fake, f.n))
	}
}

// A reconcile PR is rebuilt at the end of its last range, also a page that is
// current there, and goes to a person.
func TestRunnerRebuildsAReconcilePR(t *testing.T) {
	fake, m, r, head, n := botPRFixture(t, "", "clean")
	current := strings.Replace(provPage(head, "Current."), "updated_at:", "routed_paths: [src/a.go]\nupdated_at:", 1)
	fake.SetFile("acme/kb", "main", runPagePath, current)
	fake.SetPullBody("acme/kb", n, tickedBox+"\n\n<!-- okf:range "+runBase+".."+head+" -->\n### reconcile acme/api at `x`\n")
	old, def := fake.Ref("acme/kb", botBranch), fake.Ref("acme/kb", "main")

	st := runSource(t, r)
	if st.LastError != "" || len(st.DroppedPages) != 0 {
		t.Fatalf("status = %+v", st)
	}
	bot := fake.Ref("acme/kb", botBranch)
	files := fake.Files("acme/kb", bot)
	if !slices.Equal(fake.Parents("acme/kb", bot), []string{def, old}) || !strings.Contains(files[runPagePath], "Package a.") {
		t.Fatalf("parents = %v, page = %q", fake.Parents("acme/kb", bot), files[runPagePath])
	}
	// It is no route target: a repair refuses it, a rebuild drops it.
	if _, ok := files["product/other.md"]; ok {
		t.Error("the unrouted page is still in the PR")
	}
	// The current page is sent with its whole source file.
	if m.calls != 1 || !strings.Contains(m.bodies[0], "Current.") || !strings.Contains(m.bodies[0], "package a") {
		t.Fatalf("model calls = %d, bodies %v", m.calls, m.bodies)
	}
	for _, req := range fake.Requests() {
		if strings.HasSuffix(req, "/files") || strings.HasPrefix(req, "POST ") && strings.HasSuffix(req, "/reviews") {
			t.Errorf("a reconcile PR reached the gate or the review: %s", req)
		}
	}
	body := prBody(fake, n)
	if propose.RebuildRequested(body) || !strings.Contains(body, "from their provenance at `"+head[:7]+"`") || !strings.Contains(body, "- `product/other.md`\n") {
		t.Errorf("body:\n%s", body)
	}
	if st = runSource(t, r); st.LastError != "" || m.calls != 1 || fake.Ref("acme/kb", botBranch) != bot || cursorOf(fake) != head+"\n" {
		t.Errorf("second run: status = %+v, model calls %d", st, m.calls)
	}
}

// The routing map of the default branch decides what the PR holds now.
func TestRunnerRebuildFollowsTheRoutingMap(t *testing.T) {
	fake, m, r, _, n := botPRFixture(t, "", "clean")
	fake.SetFile("acme/kb", "main", ".kb/routing.yaml", strings.Replace(runRouting, runPagePath, rrExtra, 1))
	fake.SetFile("acme/kb", "main", rrExtra, provPage(runBase, "Extra, old."))
	tickBox(fake, n)

	if st := runSource(t, r); m.calls != 1 || strings.HasPrefix(st.LastError, "repair: ") {
		t.Fatalf("status = %+v, model calls %d", st, m.calls)
	}
	files := fake.Files("acme/kb", botBranch)
	if files[runPagePath] != runOldPage || !strings.Contains(files[rrExtra], "Package a.") {
		t.Errorf("files = %v", files)
	}
}

// A head with a page of the old one goes to a person: somebody may have
// edited that page.
func TestRunnerRebuildDoesNotReviewKeptPages(t *testing.T) {
	f := newRereview(t, "clean", "clean", 1)
	setLimits(t, f.r, v1alpha1.Limits{MaxPages: 1})
	f.remember(f.old)
	approveOldHead(f.fake, f.n, f.old)
	tickBox(f.fake, f.n)

	f.run(t)
	files := f.fake.Files("acme/kb", botBranch)
	if !strings.Contains(files[runPagePath], "Package a.") || !strings.Contains(files[rrExtra], "Extra, new.") {
		t.Fatalf("files = %v", files)
	}
	if got := reviewStates(f.fake, f.n); got[1] != "DISMISSED" || got[2] != "APPROVED" {
		t.Errorf("review states = %v", got)
	}
	// The kept page is not stale.
	if st := getSource(t, f.r, "api").Status; len(st.DroppedPages) != 0 {
		t.Errorf("droppedPages = %+v", st.DroppedPages)
	}
	if f.r.Pipeline.(*Runner).gated.get(rrKey, f.old) != nil {
		t.Error("the plan of the old head is still remembered")
	}
	f.run(t)
	if len(f.posted()) != 0 || f.gated() || f.model.calls != 1 {
		t.Errorf("reviews %+v, gated %v, model calls %d: want one write only", f.posted(), f.gated(), f.model.calls)
	}
}

// A page over the limit that conflicts keeps the default branch's version, so
// it is stale and recorded.
func TestRunnerRebuildRecordsStalePages(t *testing.T) {
	f := newRereview(t, "dirty", "clean", 1)
	setLimits(t, f.r, v1alpha1.Limits{MaxPages: 1})
	f.fake.SetFile("acme/kb", "main", rrExtra, provPage(runBase, "Extra, by a human."))
	tickBox(f.fake, f.n)

	f.run(t)
	if got := f.fake.Files("acme/kb", botBranch)[rrExtra]; !strings.Contains(got, "Extra, by a human.") {
		t.Errorf("page = %q", got)
	}
	if st := getSource(t, f.r, "api").Status; !slices.Equal(st.DroppedPages, []v1alpha1.DroppedPage{{Path: rrExtra, Reason: propose.LeftOverLimit}}) {
		t.Errorf("droppedPages = %+v", st.DroppedPages)
	}
}

// A failing rebuild takes the tick with it, says why in the PR and is not
// repeated.
func TestRunnerFailedRebuildIsNotRepeated(t *testing.T) {
	fake, _, r, head, n := botPRFixture(t, "", "clean")
	m := newModel(t, func(r *http.Request) (int, string) {
		return http.StatusUnauthorized, `{"error":"bad key ` + r.Header.Get("Authorization") + `"}`
	})
	kb := &v1alpha1.KnowledgeBase{}
	if err := r.Client.Get(t.Context(), keyOf("kb"), kb); err != nil {
		t.Fatal(err)
	}
	kb.Spec.Writer.Model.BaseURL = m.URL + "/v1"
	if err := r.Client.Update(t.Context(), kb); err != nil {
		t.Fatal(err)
	}
	old := fake.Ref("acme/kb", botBranch)
	tickBox(fake, n)

	st := runSource(t, r)
	body := prBody(fake, n)
	if !strings.HasPrefix(st.LastError, "repair: ") || m.calls == 0 {
		t.Fatalf("status = %+v, model calls %d", st, m.calls)
	}
	if propose.RebuildRequested(body) || !strings.Contains(body, "### Rebuild failed\n") || !strings.Contains(body, "REDACTED") || strings.Contains(body, writerKey) {
		t.Errorf("body:\n%s", body)
	}
	calls := m.calls
	if st = runSource(t, r); st.LastError != "" || m.calls != calls {
		t.Errorf("second run: status = %+v, model calls %d, want %d", st, m.calls, calls)
	}
	if fake.Ref("acme/kb", botBranch) != old || cursorOf(fake) != head+"\n" {
		t.Error("a failed rebuild moved the branch or the cursor")
	}
}

// Errors before the untick leave the tick for the next run; so does an untick
// that fails. No model is called for either.
func TestRunnerKeepsTheTickBeforeTheRebuild(t *testing.T) {
	t.Run("routing map", func(t *testing.T) {
		fake, m, r, _, n := botPRFixture(t, "", "clean")
		fake.SetFile("acme/kb", "main", ".kb/routing.yaml", "version: [\n")
		tickBox(fake, n)
		if st := runSource(t, r); !strings.HasPrefix(st.LastError, "routing: ") || m.calls != 0 || !propose.RebuildRequested(prBody(fake, n)) {
			t.Fatalf("status = %+v, model calls %d, body:\n%s", st, m.calls, prBody(fake, n))
		}
	})
	t.Run("untick", func(t *testing.T) {
		fake, m, r, _, n := botPRFixture(t, "", "clean")
		tickBox(fake, n)
		fake.FailStatus[patchPR(n)] = http.StatusBadGateway
		if st := runSource(t, r); !strings.HasPrefix(st.LastError, "repair: ") || m.calls != 0 || !propose.RebuildRequested(prBody(fake, n)) {
			t.Fatalf("status = %+v, model calls %d, body:\n%s", st, m.calls, prBody(fake, n))
		}
		delete(fake.FailStatus, patchPR(n))
		if st := runSource(t, r); strings.HasPrefix(st.LastError, "repair: ") || m.calls != 1 || propose.RebuildRequested(prBody(fake, n)) {
			t.Fatalf("next run: status = %+v, model calls %d", st, m.calls)
		}
	})
}

// rebuildRun is a movedRun with an open bot PR of the whole range, whose box
// is ticked, and the cursor at the source head.
func rebuildRun(t *testing.T) (*movedRun, int) {
	t.Helper()
	f := newMovedRun(t)
	n := f.openBotPR("clean")
	f.fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", f.head+"\n")
	f.fake.SetPullBody("acme/kb", n, tickedBox+"\n\n<!-- okf:range "+runBase+".."+f.head+" -->\n### acme/api\n")
	return f, n
}

func TestRunnerRebuildStopsWhenThePRIsMerged(t *testing.T) {
	f, n := rebuildRun(t)
	f.fake.SetHook(func(r *http.Request) {
		if r.Method+" "+r.URL.Path == patchPR(n) {
			f.mergeBotPR(n)
		}
	})
	after, st := f.run(t)
	if !strings.HasPrefix(st.LastError, "repair: ") || f.model.calls != 0 || after != 30*time.Second {
		t.Fatalf("status = %+v, model calls %d, requeue after %v", st, f.model.calls, after)
	}
}

// A tick set while the model writes is one more rebuild, in the next run.
func TestRunnerRebuildsAgainForATickMadeMeanwhile(t *testing.T) {
	f, n := rebuildRun(t)
	f.during = func() {
		f.fake.SetPullBody("acme/kb", n, strings.Replace(prBody(f.fake, n), emptyBox, tickedBox, 1)+"\nA person was here.\n")
	}
	for i, want := range []struct {
		calls  int
		ticked bool
	}{{1, true}, {2, false}, {2, false}} {
		_, st := f.run(t)
		body := prBody(f.fake, n)
		if st.LastError != "" || f.model.calls != want.calls || propose.RebuildRequested(body) != want.ticked || !strings.Contains(body, "A person was here.") {
			t.Fatalf("run %d: status = %+v, model calls %d, body:\n%s", i+1, st, f.model.calls, body)
		}
		if got := strings.Count(body, "### Rebuild\n"); got != want.calls {
			t.Errorf("run %d: %d rebuild notes, want %d", i+1, got, want.calls)
		}
	}
}
