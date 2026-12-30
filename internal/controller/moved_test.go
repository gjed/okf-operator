package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/write"
)

const botBranch = "okf/acme/api"

// movedRun is a plan run of one page during which the knowledge repo moves.
type movedRun struct {
	fake  *githubtest.Fake
	model *modelStub
	r     *SourceReconciler
	head  string // source HEAD
	// during runs once, while the model writes the page.
	during func()
	reply  string
}

func newMovedRun(t *testing.T) *movedRun {
	t.Helper()
	f := &movedRun{reply: runNewPage}
	f.model = newModel(t, func(*http.Request) (int, string) {
		if during := f.during; during != nil {
			f.during = nil
			during()
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"role": "assistant", "content": f.reply}, "finish_reason": "stop",
		}}})
		return http.StatusOK, string(b)
	})
	f.fake, f.head, _, f.r, _, _ = newRunFixture(t, f.model, 0)
	f.fake.SetCommit("acme/api", f.head)
	f.fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", runBase+"\n")
	f.fake.SetFile("acme/kb", "main", ".kb/policy.yaml", rrPolicy)
	// Once a page is written, serve the newest PR to the gate, in a state
	// that fails it, so no run goes on to a review.
	f.fake.SetHook(func(req *http.Request) {
		prs := f.fake.PullRequests("acme/kb")
		f.model.mu.Lock()
		written := f.model.calls > 0
		f.model.mu.Unlock()
		if !written || len(prs) == 0 {
			return
		}
		n := prs[len(prs)-1].Number
		if req.Method != http.MethodGet || !strings.HasPrefix(req.URL.Path, "/repos/acme/kb/pulls/"+strconv.Itoa(n)) {
			return
		}
		f.fake.SetRepo("acme/kb", "main", f.fake.Ref("acme/kb", "main"))
		f.fake.SetPull("acme/kb", n, githubtest.Pull{Head: f.fake.Ref("acme/kb", botBranch), BaseRef: "main", MergeStates: []string{"dirty"}})
		f.fake.SetPullFiles("acme/kb", n, []githubtest.PullFile{{Filename: runPagePath, Status: "modified", Additions: 3, Deletions: 2}})
	})
	return f
}

// openBotPR adds an open bot PR that changed the page, in the given state.
func (f *movedRun) openBotPR(state string) int {
	f.fake.Branch("acme/kb", "main", botBranch)
	f.fake.SetFile("acme/kb", botBranch, runPagePath, botPage)
	return f.fake.AddPullRequest("acme/kb", githubtest.PullRequest{
		Title: "t", Body: "intro\n", Head: botBranch, Base: "main", State: "open", MergeStates: []string{state},
	})
}

// mergeBotPR squashes the PR of openBotPR into main.
func (f *movedRun) mergeBotPR(n int) {
	f.fake.SetFile("acme/kb", "main", runPagePath, botPage)
	f.fake.SetPullState("acme/kb", n, "closed", time.Now().UTC().Format(time.RFC3339))
}

func (f *movedRun) run(t *testing.T) (time.Duration, v1alpha1.SourceStatus) {
	t.Helper()
	res, err := f.r.Reconcile(context.Background(), request("api"))
	if err != nil {
		t.Fatal(err)
	}
	return res.RequeueAfter, getSource(t, f.r, "api").Status
}

// proposed fails unless the last run succeeded and its page is in an open PR
// on top of the default branch.
func (f *movedRun) proposed(t *testing.T, st v1alpha1.SourceStatus) {
	t.Helper()
	prs := f.fake.PullRequests("acme/kb")
	if !apimeta.IsStatusConditionTrue(st.Conditions, v1alpha1.ConditionReady) || len(prs) == 0 ||
		prs[len(prs)-1].State != "open" || st.LastPR == nil || st.LastPR.Number != prs[len(prs)-1].Number {
		t.Fatalf("status = %+v, pulls = %+v", st, prs)
	}
	if c := cursorOf(f.fake); c != f.head+"\n" || st.LastCursor != f.head {
		t.Errorf("cursor = %q, status %q, want the source head", c, st.LastCursor)
	}
	bot := f.fake.Ref("acme/kb", botBranch)
	if got := f.fake.Files("acme/kb", bot)[runPagePath]; !strings.Contains(got, "Package a.") {
		t.Errorf("page in the PR = %q", got)
	}
	if p := f.fake.Parents("acme/kb", bot); !slices.Equal(p, []string{f.fake.Ref("acme/kb", "main")}) {
		t.Errorf("parents = %v, want the default branch head", p)
	}
}

func TestRunnerKeepsPagesWhenTheKnowledgeRepoMoves(t *testing.T) {
	t.Run("unrelated merge", func(t *testing.T) {
		f := newMovedRun(t)
		f.during = func() { f.fake.SetFile("acme/kb", "main", "product/news.md", "# News\n") }
		_, st := f.run(t)
		f.proposed(t, st)
		if f.model.calls != 1 {
			t.Errorf("model calls = %d, want 1", f.model.calls)
		}
		if f.fake.Files("acme/kb", botBranch)["product/news.md"] != "# News\n" {
			t.Error("the other merge is not in the PR's branch")
		}
	})
	t.Run("own bot PR merged", func(t *testing.T) {
		f := newMovedRun(t)
		n := f.openBotPR("clean")
		f.during = func() { f.mergeBotPR(n) }
		_, st := f.run(t)
		f.proposed(t, st)
		if f.model.calls != 1 || st.LastPR.Number == n {
			t.Errorf("model calls = %d, PR #%d: want 1 and a new PR", f.model.calls, st.LastPR.Number)
		}
	})
}

// A merge of the same page or a change under .kb/ fails the run, and the next
// one, soon after, writes the page again on the new head.
func TestRunnerRetriesSoonWhenThePagesCannotBeKept(t *testing.T) {
	for name, file := range map[string][2]string{
		"same page": {runPagePath, humanPage},
		".kb":       {".kb/profile.md", "Write short sentences.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMovedRun(t)
			f.during = func() { f.fake.SetFile("acme/kb", "main", file[0], file[1]) }
			after, st := f.run(t)
			cond := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReady)
			if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != "ProposeFailed" || after != 30*time.Second {
				t.Fatalf("status = %+v, requeue after %v", st, after)
			}
			if cursorOf(f.fake) != runBase+"\n" || len(f.fake.PullRequests("acme/kb")) != 0 || f.fake.Ref("acme/kb", botBranch) != "" {
				t.Fatalf("the failed run wrote: cursor %q, pulls %+v", cursorOf(f.fake), f.fake.PullRequests("acme/kb"))
			}

			after, st = f.run(t)
			f.proposed(t, st)
			if f.model.calls != 2 || after != DefaultRequeueInterval {
				t.Errorf("model calls = %d, requeue after %v", f.model.calls, after)
			}
			if got := f.model.bodies[1]; name == "same page" && !strings.Contains(got, "Edited by a human.") {
				t.Errorf("the second run did not start from the merged page: %s", got)
			}
		})
	}
}

// A run that keeps nothing to push gates, reviews and approves nothing when
// the head it holds a plan for is gone, repaired by this run or not.
func TestRunnerGatesNothingAfterTheHeadMoved(t *testing.T) {
	for name, tc := range map[string]struct {
		state string
		move  func(f *movedRun, n int)
	}{
		"own bot PR merged":                {"clean", (*movedRun).mergeBotPR},
		"own bot PR merged after a repair": {"behind", (*movedRun).mergeBotPR},
		"head of the bot PR moved": {"clean", func(f *movedRun, _ int) {
			f.fake.SetFile("acme/kb", botBranch, "product/news.md", "# News\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMovedRun(t)
			f.reply = write.NoChange
			n := f.openBotPR(tc.state)
			f.fake.SetFile("acme/kb", "main", "product/other.md", "# Other\n")
			f.r.Pipeline.(*Runner).gated.put("acme/kb acme/api", f.fake.Ref("acme/kb", botBranch), &plan.Plan{Version: plan.Version, Source: "acme/api"})
			f.during = func() { tc.move(f, n) }
			_, st := f.run(t)
			if st.LastError != "" || cursorOf(f.fake) != f.head+"\n" || f.model.calls != 1 {
				t.Fatalf("status = %+v, cursor %q, model calls %d", st, cursorOf(f.fake), f.model.calls)
			}
			if got := len(f.fake.UpdateBranches()); (got == 1) != (tc.state == "behind") {
				t.Fatalf("update-branch calls = %d", got)
			}
			for _, req := range f.fake.Requests() {
				if strings.HasSuffix(req, "/files") || strings.HasPrefix(req, "POST ") && strings.HasSuffix(req, "/reviews") {
					t.Errorf("the run reached the gate or the review: %s", req)
				}
			}
		})
	}
}

func headMoved() error { return &RunError{Stage: StagePropose, Msg: "moved", HeadMoved: true} }

func TestRequeueAfterTheHeadMoved(t *testing.T) {
	now := time.Now()
	setup := func(t *testing.T, requeue time.Duration) (*SourceReconciler, func(error) time.Duration) {
		t.Helper()
		var runErr error
		p := &fakePipeline{run: func(context.Context, Job) (Outcome, error) { return Outcome{}, runErr }}
		src := newSource("api", "acme/api", "kb", now)
		src.Spec.RequeueInterval = &metav1.Duration{Duration: requeue}
		r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), src), p, now)
		return r, func(err error) time.Duration {
			t.Helper()
			runErr = err
			res, err := r.Reconcile(context.Background(), request("api"))
			if err != nil {
				t.Fatal(err)
			}
			return res.RequeueAfter
		}
	}
	expect := func(t *testing.T, run func(error) time.Duration, err error, want ...time.Duration) {
		t.Helper()
		for i, w := range want {
			if got := run(err); got != w {
				t.Fatalf("run %d with error %v: requeue after %v, want %v", i+1, err, got, w)
			}
		}
	}

	t.Run("doubles and resets", func(t *testing.T) {
		_, run := setup(t, 40*time.Minute)
		expect(t, run, headMoved(), 30*time.Second, time.Minute, 2*time.Minute)
		expect(t, run, nil, 40*time.Minute)
		expect(t, run, headMoved(), 30*time.Second, time.Minute)
		expect(t, run, &RunError{Stage: StagePropose, Msg: "GitHub is down"}, 40*time.Minute)
		expect(t, run, headMoved(), 30*time.Second)
	})
	t.Run("never later than the requeue interval", func(t *testing.T) {
		_, run := setup(t, 45*time.Second)
		expect(t, run, headMoved(), 30*time.Second, 45*time.Second, 45*time.Second)
	})
	t.Run("at most an hour", func(t *testing.T) {
		_, run := setup(t, 10*time.Hour)
		for range 7 {
			run(headMoved())
		}
		expect(t, run, headMoved(), time.Hour, time.Hour)
	})
	t.Run("a deleted Source starts over", func(t *testing.T) {
		r, run := setup(t, time.Hour)
		expect(t, run, headMoved(), 30*time.Second, time.Minute)
		if err := r.Client.Delete(context.Background(), getSource(t, r, "api")); err != nil {
			t.Fatal(err)
		}
		run(nil)
		if err := r.Client.Create(context.Background(), newSource("api", "acme/api", "kb", now)); err != nil {
			t.Fatal(err)
		}
		expect(t, run, headMoved(), 30*time.Second)
	})
}

// A reconcile run that fails because the head moved is a failed reconcile:
// the quick next run is a plan, and the reconcile waits for its own backoff.
func TestReconcileRunRetriesAsPlanAfterTheHeadMoved(t *testing.T) {
	now := time.Now()
	p := &fakePipeline{run: func(_ context.Context, job Job) (Outcome, error) {
		if job.Mode == v1alpha1.ModeReconcile {
			return Outcome{}, headMoved()
		}
		return Outcome{}, nil
	}}
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour))), p, now)
	r.Now = func() time.Time { return now }
	for i, want := range []time.Duration{30 * time.Second, DefaultRequeueInterval, DefaultRequeueInterval} {
		res, err := r.Reconcile(context.Background(), request("api"))
		if err != nil || res.RequeueAfter != want {
			t.Fatalf("run %d: requeue after %v, %v, want %v", i+1, res.RequeueAfter, err, want)
		}
		now = now.Add(res.RequeueAfter)
	}
	if got := p.modes(); !slices.Equal(got, []string{v1alpha1.ModeReconcile, v1alpha1.ModePlan, v1alpha1.ModePlan}) {
		t.Fatalf("modes = %v", got)
	}
	if st := getSource(t, r, "api").Status; st.LastReconcileTime != nil || !apimeta.IsStatusConditionFalse(st.Conditions, v1alpha1.ConditionReconciled) {
		t.Fatalf("status = %+v", st)
	}
}
