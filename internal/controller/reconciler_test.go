package controller

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github"
	"github.com/gjed/okf-operator/internal/plan"
)

// fakePipeline records jobs and answers with run.
type fakePipeline struct {
	mu   sync.Mutex
	jobs []Job
	run  func(ctx context.Context, job Job) (Outcome, error)
}

func (f *fakePipeline) Run(ctx context.Context, job Job) (Outcome, error) {
	f.mu.Lock()
	f.jobs = append(f.jobs, job)
	f.mu.Unlock()
	if f.run == nil {
		return Outcome{Cursor: strings.Repeat("c", 40), AtHead: true}, nil
	}
	return f.run(ctx, job)
}

func (f *fakePipeline) modes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, j := range f.jobs {
		out = append(out, j.Mode)
	}
	return out
}

func request(name string) ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: name}}
}

func getSource(t *testing.T, r *SourceReconciler, name string) *v1alpha1.Source {
	t.Helper()
	s := &v1alpha1.Source{}
	if err := r.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSuccessfulRunStatusAndRequeue(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	src := newSource("api", "acme/api", "kb", now.Add(-time.Hour))
	src.Spec.RequeueInterval = &metav1.Duration{Duration: 10 * time.Minute}
	p := &fakePipeline{run: func(context.Context, Job) (Outcome, error) {
		return Outcome{Cursor: strings.Repeat("b", 40), AtHead: true, Proposed: true,
			PR: &v1alpha1.PullRequest{Number: 12, URL: "https://github.com/acme/kb/pull/12"}}, nil
	}}
	r, rec, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), src), p, now)
	res, err := r.Reconcile(context.Background(), request("api"))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != 10*time.Minute {
		t.Fatalf("RequeueAfter = %v, want the requeue interval", res.RequeueAfter)
	}
	if got := p.modes(); len(got) != 1 || got[0] != v1alpha1.ModePlan {
		t.Fatalf("modes = %v", got)
	}
	st := getSource(t, r, "api").Status
	cond := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReady)
	if cond == nil || cond.Status != metav1.ConditionTrue || st.LastPR == nil || st.LastPR.Number != 12 ||
		st.LastCursor != strings.Repeat("b", 40) || st.LastError != "" || st.LastRunMode != v1alpha1.ModePlan || st.ObservedGeneration != 1 {
		t.Fatalf("status = %+v", st)
	}
	if ev := <-rec.Events; !strings.Contains(ev, "Normal RunSucceeded") || !strings.Contains(ev, "PR #12") {
		t.Fatalf("event = %q", ev)
	}
}

func TestFailedRunSetsErrorCondition(t *testing.T) {
	now := time.Now()
	p := &fakePipeline{run: func(context.Context, Job) (Outcome, error) {
		return Outcome{}, &RunError{Stage: StageWrite, Msg: "model endpoint returned 500"}
	}}
	src := newSource("api", "acme/api", "kb", now)
	src.Status.LastCursor = strings.Repeat("a", 40)
	r, rec, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), src), p, now)
	before := counter(t, metricRunFailures, attribute.String(attrStage, StageWrite))
	res, err := r.Reconcile(context.Background(), request("api"))
	if err != nil || res.RequeueAfter != DefaultRequeueInterval {
		t.Fatalf("res %+v, err %v", res, err)
	}
	st := getSource(t, r, "api").Status
	cond := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReady)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != "WriteFailed" ||
		st.LastError != "write: model endpoint returned 500" || st.LastCursor != strings.Repeat("a", 40) {
		t.Fatalf("status = %+v", st)
	}
	if ev := <-rec.Events; !strings.Contains(ev, "Warning RunFailed") || !strings.Contains(ev, "model endpoint returned 500") {
		t.Fatalf("event = %q", ev)
	}
	if after := counter(t, metricRunFailures, attribute.String(attrStage, StageWrite)); after != before+1 {
		t.Fatalf("failures{write} = %d, want %d", after, before+1)
	}
}

func TestMissingKnowledgeBase(t *testing.T) {
	now := time.Now()
	p := &fakePipeline{}
	r, _, _ := newReconciler(newClient(t, newSource("api", "acme/api", "nope", now)), p, now)
	if _, err := r.Reconcile(context.Background(), request("api")); err != nil {
		t.Fatal(err)
	}
	cond := apimeta.FindStatusCondition(getSource(t, r, "api").Status.Conditions, v1alpha1.ConditionReady)
	if cond == nil || cond.Reason != "KnowledgeBaseNotFound" || len(p.modes()) != 0 {
		t.Fatalf("condition = %+v, runs %v", cond, p.modes())
	}
}

func TestWeeklyReconcileRunsReconcileNotPlan(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	p := &fakePipeline{}
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour))), p, now)
	if _, err := r.Reconcile(context.Background(), request("api")); err != nil {
		t.Fatal(err)
	}
	st := getSource(t, r, "api").Status
	if st.LastReconcileTime == nil || !st.LastReconcileTime.Time.Equal(now) || st.LastRunMode != v1alpha1.ModeReconcile {
		t.Fatalf("status = %+v", st)
	}
	res, err := r.Reconcile(context.Background(), request("api"))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.modes(); len(got) != 2 || got[0] != v1alpha1.ModeReconcile || got[1] != v1alpha1.ModePlan {
		t.Fatalf("modes = %v, want reconcile then plan", got)
	}
	if res.RequeueAfter != DefaultRequeueInterval {
		t.Fatalf("RequeueAfter = %v", res.RequeueAfter)
	}

	// The requeue shortens to the next reconcile when it is due sooner.
	r.Now = func() time.Time { return now.Add(7*24*time.Hour - 5*time.Minute) }
	if res, _ = r.Reconcile(context.Background(), request("api")); res.RequeueAfter != 5*time.Minute {
		t.Fatalf("RequeueAfter = %v, want 5m", res.RequeueAfter)
	}
}

// failingReconcile fails every reconcile run while *fail is set.
func failingReconcile(fail *bool) *fakePipeline {
	return &fakePipeline{run: func(_ context.Context, job Job) (Outcome, error) {
		if *fail && job.Mode == v1alpha1.ModeReconcile {
			return Outcome{}, &RunError{Stage: StageReconcile, Msg: "x"}
		}
		return Outcome{}, nil
	}}
}

// runAt runs Source api at the given time and returns the mode and requeue.
func runAt(t *testing.T, r *SourceReconciler, p *fakePipeline, at time.Time) (string, time.Duration) {
	t.Helper()
	r.Now = func() time.Time { return at }
	res, err := r.Reconcile(context.Background(), request("api"))
	if err != nil {
		t.Fatal(err)
	}
	modes := p.modes()
	return modes[len(modes)-1], res.RequeueAfter
}

func TestFailedReconcileIsFollowedByPlan(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	if m, after := runAt(t, r, p, now); m != v1alpha1.ModeReconcile || after != DefaultRequeueInterval {
		t.Fatalf("first run = %s, requeue %v", m, after)
	}
	if m, _ := runAt(t, r, p, now); m != v1alpha1.ModePlan {
		t.Fatalf("run after a failed reconcile = %s, want plan", m)
	}
}

func TestFailedReconcileBackoff(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	at := now
	for _, hours := range []time.Duration{1, 1, 2, 4, 8, 16, 24, 24} {
		wait := hours * time.Hour
		if m, _ := runAt(t, r, p, at); m != v1alpha1.ModeReconcile {
			t.Fatalf("run at +%v = %s, want reconcile", at.Sub(now), m)
		}
		if m, after := runAt(t, r, p, at.Add(wait-time.Minute)); m != v1alpha1.ModePlan || after != time.Minute {
			t.Fatalf("wait %v: run a minute early = %s, requeue %v", wait, m, after)
		}
		if m, _ := runAt(t, r, p, at.Add(wait-time.Second)); m != v1alpha1.ModePlan {
			t.Fatalf("wait %v: run a second early = %s", wait, m)
		}
		at = at.Add(wait)
	}
}

// A retry that is due before any plan ran still lets plan go first.
func TestDueRetryRunsPlanFirst(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, p, now)
	later := now.Add(48 * time.Hour) // as after a restart
	if m, after := runAt(t, r, p, later); m != v1alpha1.ModePlan || after != time.Second {
		t.Fatalf("first run = %s, requeue %v, want plan, 1s", m, after)
	}
	if m, _ := runAt(t, r, p, later.Add(time.Second)); m != v1alpha1.ModeReconcile {
		t.Fatalf("second run = %s, want reconcile", m)
	}
}

// A failed reconcile that a longer interval makes not due must not spin.
func TestRaisedIntervalAfterFailedReconcile(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, p, now)
	src := getSource(t, r, "api")
	src.Spec.ReconcileInterval = &metav1.Duration{Duration: 720 * time.Hour}
	if err := r.Client.Update(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if m, after := runAt(t, r, p, now.Add(2*time.Hour)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
		t.Fatalf("run = %s, requeue %v, want plan at the requeue interval", m, after)
	}
}

// An old CRD drops the attempt time: no backoff, but no spinning either.
func TestFailedReconcileWithoutAttemptTime(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, p, now)
	src := getSource(t, r, "api")
	src.Status.LastReconcileAttemptTime = nil
	if err := r.Client.Status().Update(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if m, after := runAt(t, r, p, now.Add(time.Hour)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
		t.Fatalf("run = %s, requeue %v, want plan at the requeue interval", m, after)
	}
}

// A due retry must not spin while the KnowledgeBase is missing.
func TestDueRetryWithoutKnowledgeBase(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	kb := knowledgeBase("kb", "acme/kb")
	r, _, _ := newReconciler(newClient(t, kb, newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, p, now)
	if err := r.Client.Delete(context.Background(), kb); err != nil {
		t.Fatal(err)
	}
	if _, after := runAt(t, r, p, now.Add(48*time.Hour)); after != DefaultRequeueInterval {
		t.Fatalf("requeue = %v, want the requeue interval", after)
	}
}

func TestReconcileFailureStaysInStatus(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, p, now)
	runAt(t, r, p, now.Add(time.Minute))
	runAt(t, r, p, now.Add(2*time.Minute))
	st := getSource(t, r, "api").Status
	cond := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReconciled)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != "ReconcileFailed" || cond.Message != "reconcile: x" {
		t.Fatalf("Reconciled = %+v", cond)
	}
	if !apimeta.IsStatusConditionTrue(st.Conditions, v1alpha1.ConditionReady) || st.LastError != "" ||
		st.LastReconcileTime != nil || st.LastReconcileAttemptTime == nil || !st.LastReconcileAttemptTime.Time.Equal(now) {
		t.Fatalf("status = %+v", st)
	}

	fail = false
	retried := now.Add(time.Hour)
	if m, _ := runAt(t, r, p, retried); m != v1alpha1.ModeReconcile {
		t.Fatalf("retry = %s", m)
	}
	st = getSource(t, r, "api").Status
	if !apimeta.IsStatusConditionTrue(st.Conditions, v1alpha1.ConditionReconciled) ||
		st.LastReconcileTime == nil || !st.LastReconcileTime.Time.Equal(retried) {
		t.Fatalf("status after success = %+v", st)
	}
}

func TestReconcileIntervalZeroDisables(t *testing.T) {
	now := time.Now()
	src := newSource("api", "acme/api", "kb", now.Add(-30*24*time.Hour))
	src.Spec.ReconcileInterval = &metav1.Duration{}
	p := &fakePipeline{}
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), src), p, now)
	if _, err := r.Reconcile(context.Background(), request("api")); err != nil {
		t.Fatal(err)
	}
	if got := p.modes(); len(got) != 1 || got[0] != v1alpha1.ModePlan {
		t.Fatalf("modes = %v", got)
	}

	// Nor is a failed reconcile retried.
	cur := getSource(t, r, "api")
	cur.Status.LastReconcileAttemptTime = &metav1.Time{Time: now.Add(-48 * time.Hour)}
	apimeta.SetStatusCondition(&cur.Status.Conditions, metav1.Condition{
		Type: v1alpha1.ConditionReconciled, Status: metav1.ConditionFalse, Reason: "ReconcileFailed",
	})
	if err := r.Client.Status().Update(context.Background(), cur); err != nil {
		t.Fatal(err)
	}
	if m, after := runAt(t, r, p, now); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
		t.Fatalf("run = %s, requeue %v", m, after)
	}
}

// Two Sources of one knowledge repo, reconciled at once, never run at the
// same time; a Source of another knowledge repo is not held up.
func TestRunsSerialisedPerKnowledgeRepo(t *testing.T) {
	now := time.Now()
	release := make(chan struct{})
	started := make(chan string, 3)
	var mu sync.Mutex
	running := map[string]int{}
	maxRunning := map[string]int{}
	p := &fakePipeline{run: func(_ context.Context, job Job) (Outcome, error) {
		repo := strings.ToLower(job.KnowledgeBase.Spec.Repository)
		mu.Lock()
		running[repo]++
		maxRunning[repo] = max(maxRunning[repo], running[repo])
		mu.Unlock()
		started <- job.Source.Name
		if job.Source.Name == "api" {
			<-release
		}
		mu.Lock()
		running[repo]--
		mu.Unlock()
		return Outcome{}, nil
	}}
	c := newClient(t,
		knowledgeBase("kb", "acme/kb"), knowledgeBase("kb-alias", "ACME/KB"), knowledgeBase("other", "acme/other"),
		newSource("api", "acme/api", "kb", now), newSource("web", "acme/web", "kb-alias", now), newSource("lib", "acme/lib", "other", now))
	r, _, _ := newReconciler(c, p, now)
	r.BusyRequeue = time.Second

	done := make(chan ctrl.Result, 1)
	go func() {
		res, err := r.Reconcile(context.Background(), request("api"))
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	if got := <-started; got != "api" {
		t.Fatalf("first run = %s", got)
	}
	res, err := r.Reconcile(context.Background(), request("web"))
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != time.Second {
		t.Fatalf("busy Source RequeueAfter = %v, want the busy requeue", res.RequeueAfter)
	}
	if _, err := r.Reconcile(context.Background(), request("lib")); err != nil {
		t.Fatal(err)
	}
	if got := <-started; got != "lib" {
		t.Fatalf("second run = %s, want lib while api runs", got)
	}
	close(release)
	<-done
	if _, err := r.Reconcile(context.Background(), request("web")); err != nil {
		t.Fatal(err)
	}
	if got := <-started; got != "web" {
		t.Fatalf("third run = %s", got)
	}
	if maxRunning["acme/kb"] != 1 {
		t.Fatalf("max concurrent runs on acme/kb = %d, want 1", maxRunning["acme/kb"])
	}
}

func TestLeaderCheck(t *testing.T) {
	elected := make(chan struct{})
	check := leaderCheck(elected)
	if check(nil) == nil {
		t.Fatal("Ready before the Lease is held")
	}
	close(elected)
	if err := check(nil); err != nil {
		t.Fatal(err)
	}
}

// staleness collects the cursor staleness gauge, keyed by source repo.
func staleness(t *testing.T) map[string]float64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := metrics.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			g, ok := m.Data.(metricdata.Gauge[float64])
			if m.Name != metricStaleness || !ok {
				continue
			}
			for _, dp := range g.DataPoints {
				repo, _ := dp.Attributes.Value(attrSource)
				got[repo.AsString()] = dp.Value
			}
		}
	}
	return got
}

func TestDeletedSourceLeavesStalenessGauge(t *testing.T) {
	now := time.Now()
	gone, kept := newSource("gone", "acme/gone-repo", "kb", now), newSource("kept", "acme/kept-repo", "kb", now)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), gone, kept), &fakePipeline{}, now)
	for _, name := range []string{"gone", "kept"} {
		if _, err := r.Reconcile(context.Background(), request(name)); err != nil {
			t.Fatal(err)
		}
	}
	r.Tracker.Merged(ns+"/gone", now)
	before := staleness(t)
	if _, ok := before["acme/gone-repo"]; !ok {
		t.Fatalf("staleness before delete = %v, want a series for acme/gone-repo", before)
	}
	if _, ok := before["acme/kept-repo"]; !ok {
		t.Fatalf("staleness before delete = %v, want a series for acme/kept-repo", before)
	}

	if err := r.Client.Delete(context.Background(), gone); err != nil {
		t.Fatal(err)
	}
	if res, err := r.Reconcile(context.Background(), request("gone")); err != nil || res.RequeueAfter != 0 {
		t.Fatalf("Reconcile of a deleted Source = %+v, %v", res, err)
	}
	after := staleness(t)
	if _, ok := after["acme/gone-repo"]; ok {
		t.Fatalf("staleness after delete = %v, still reports the deleted Source", after)
	}
	if _, ok := after["acme/kept-repo"]; !ok {
		t.Fatalf("staleness after delete = %v, lost the other Source", after)
	}
	if _, ok := r.Tracker.proposed(ns + "/gone"); ok {
		t.Fatal("pending merge of the deleted Source was kept")
	}
}

// divergedPipeline fails every plan run with *planErr, flagged as the Runner
// flags it, and every reconcile run while *fail is set.
func divergedPipeline(planErr *error, fail *bool) *fakePipeline {
	rn := &run{secrets: &github.Secrets{}}
	return &fakePipeline{run: func(_ context.Context, job Job) (Outcome, error) {
		switch {
		case job.Mode == v1alpha1.ModePlan && *planErr != nil:
			return Outcome{}, rn.fail(StagePlan, *planErr)
		case job.Mode == v1alpha1.ModeReconcile && *fail:
			return Outcome{}, rn.fail(StageWrite, fmt.Errorf("too many pages"))
		}
		*planErr = nil // a successful reconcile re-anchored the cursor
		return Outcome{}, nil
	}}
}

// divergedSource is a fresh Source, whose scheduled reconcile is a week away.
func divergedSource(now time.Time) *v1alpha1.Source {
	return newSource("api", "acme/api", "kb", now)
}

func TestPlanThatRequiresReconcileIsFollowedByIt(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for name, err := range map[string]error{
		"diverged":   fmt.Errorf("a...b is diverged: %w", plan.ErrDiverged),
		"incomplete": fmt.Errorf("a...b lists 300 files: %w", plan.ErrIncomplete),
	} {
		t.Run(name, func(t *testing.T) {
			planErr, fail := err, false
			p := divergedPipeline(&planErr, &fail)
			r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), divergedSource(now)), p, now)
			if m, after := runAt(t, r, p, now); m != v1alpha1.ModePlan || after != minRetryDelay {
				t.Fatalf("first run = %s, requeue %v, want plan, %v", m, after, minRetryDelay)
			}
			cond := apimeta.FindStatusCondition(getSource(t, r, "api").Status.Conditions, v1alpha1.ConditionReady)
			if cond == nil || cond.Reason != reasonReconcileRequired || !cond.LastTransitionTime.Time.Equal(now) {
				t.Fatalf("Ready = %+v", cond)
			}
			at := now.Add(minRetryDelay)
			if m, _ := runAt(t, r, p, at); m != v1alpha1.ModeReconcile {
				t.Fatalf("second run = %s, want reconcile", m)
			}
			if st := getSource(t, r, "api").Status; st.LastReconcileTime == nil || !st.LastReconcileTime.Time.Equal(at) {
				t.Fatalf("status = %+v", st)
			}
			if m, after := runAt(t, r, p, at); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
				t.Fatalf("run after recovery = %s, requeue %v", m, after)
			}
		})
	}
}

func TestOtherPlanFailuresDoNotReconcile(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for name, err := range map[string]error{
		"behind": fmt.Errorf("a...b is behind: %w (%w)", plan.ErrDiverged, plan.ErrBehind),
		"other":  fmt.Errorf("502 Bad Gateway"),
	} {
		t.Run(name, func(t *testing.T) {
			planErr, fail := err, false
			p := divergedPipeline(&planErr, &fail)
			r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), divergedSource(now)), p, now)
			if m, after := runAt(t, r, p, now); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
				t.Fatalf("first run = %s, requeue %v", m, after)
			}
			if m, _ := runAt(t, r, p, now.Add(time.Hour)); m != v1alpha1.ModePlan {
				t.Fatalf("second run = %s, want plan", m)
			}
		})
	}
}

// A failing recovery backs off like a failing scheduled reconcile, also with
// the schedule disabled and across restarts, and a webhook meanwhile plans.
func TestRecoveryBackoff(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for name, every := range map[string]*metav1.Duration{"weekly": nil, "disabled": {}} {
		t.Run(name, func(t *testing.T) {
			planErr, fail := error(plan.ErrDiverged), true
			p := divergedPipeline(&planErr, &fail)
			src := divergedSource(now)
			src.Spec.ReconcileInterval = every
			c := newClient(t, knowledgeBase("kb", "acme/kb"), src)
			r, _, _ := newReconciler(c, p, now)
			runAt(t, r, p, now)
			at := now
			// The waits reach the cap and stay there past the weekly due time.
			for _, hours := range []time.Duration{1, 1, 2, 4, 8, 16, 24, 24, 24, 24, 24, 24, 24, 24} {
				wait := hours * time.Hour
				if m, after := runAt(t, r, p, at); m != v1alpha1.ModeReconcile || after != DefaultRequeueInterval {
					t.Fatalf("run at +%v = %s, requeue %v, want reconcile", at.Sub(now), m, after)
				}
				r, _, _ = newReconciler(c, p, now) // a restart
				if m, after := runAt(t, r, p, at.Add(wait-time.Minute)); m != v1alpha1.ModePlan || after != time.Minute {
					t.Fatalf("wait %v: run a minute early = %s, requeue %v", wait, m, after)
				}
				if m, _ := runAt(t, r, p, at.Add(wait-time.Second)); m != v1alpha1.ModePlan {
					t.Fatalf("wait %v: run a second early = %s", wait, m)
				}
				at = at.Add(wait)
			}
		})
	}
}

// A divergence after an earlier failed reconcile is recovered as soon as
// batchInterval allows, without its backoff.
func TestRecoveryIgnoresAttemptsBeforeTheFailure(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	planErr, fail := error(nil), true
	p := divergedPipeline(&planErr, &fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, p, now)
	runAt(t, r, p, now.Add(time.Minute)) // plan succeeds: Ready is True
	planErr = plan.ErrDiverged
	if _, after := runAt(t, r, p, now.Add(2*time.Minute)); after != batchInterval-2*time.Minute {
		t.Fatalf("requeue = %v, want %v", after, batchInterval-2*time.Minute)
	}
	if m, _ := runAt(t, r, p, now.Add(batchInterval)); m != v1alpha1.ModeReconcile {
		t.Fatalf("run = %s, want reconcile", m)
	}
}

// A pending recovery must not spin while the KnowledgeBase is missing.
func TestRecoveryWithoutKnowledgeBase(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	planErr, fail := error(plan.ErrDiverged), false
	p := divergedPipeline(&planErr, &fail)
	kb := knowledgeBase("kb", "acme/kb")
	r, _, _ := newReconciler(newClient(t, kb, divergedSource(now)), p, now)
	runAt(t, r, p, now)
	if err := r.Client.Delete(context.Background(), kb); err != nil {
		t.Fatal(err)
	}
	if _, after := runAt(t, r, p, now.Add(time.Second)); after != DefaultRequeueInterval {
		t.Fatalf("requeue = %v, want the requeue interval", after)
	}
}

// An old CRD drops the attempt time: a failing recovery alternates with plan
// at the requeue interval instead of every second.
func TestRecoveryWithoutAttemptTime(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	planErr, fail := error(plan.ErrDiverged), true
	p := divergedPipeline(&planErr, &fail)
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), divergedSource(now)), p, now)
	drop := func() {
		t.Helper()
		src := getSource(t, r, "api")
		src.Status.LastReconcileAttemptTime = nil
		if err := r.Client.Status().Update(context.Background(), src); err != nil {
			t.Fatal(err)
		}
	}
	runAt(t, r, p, now)
	runAt(t, r, p, now.Add(time.Second))
	drop()
	if m, after := runAt(t, r, p, now.Add(time.Hour)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
		t.Fatalf("run = %s, requeue %v, want plan at the requeue interval", m, after)
	}
}

// batchPipeline answers every reconcile with the next of batches, the pages it
// dropped and whether pages are left; err fails the next run.
type batchPipeline struct {
	fakePipeline
	batches []Outcome
	err     error
}

func newBatchPipeline(batches ...Outcome) *batchPipeline {
	p := &batchPipeline{batches: batches}
	p.run = func(_ context.Context, job Job) (Outcome, error) {
		if err := p.err; err != nil {
			p.err = nil
			return Outcome{}, err
		}
		if job.Mode != v1alpha1.ModeReconcile || len(p.batches) == 0 {
			return Outcome{}, nil
		}
		out := p.batches[0]
		p.batches = p.batches[1:]
		return out, nil
	}
	return p
}

// batch looked at the pages in (after, through] and dropped dropped; through
// "" is the last batch.
func batch(after, through string, dropped ...string) Outcome {
	out := Outcome{Examined: &PageRange{After: after, Through: through}}
	for _, d := range dropped {
		out.Dropped = append(out.Dropped, v1alpha1.DroppedPage{Path: d, Reason: "over_budget"})
	}
	if through != "" {
		out.Progress = &v1alpha1.ReconcileProgress{Repository: "acme/api", KnowledgeRepository: "acme/kb", Commit: strings.Repeat("c", 40), After: through, PagesLeft: 2}
	}
	return out
}

func droppedPaths(s v1alpha1.SourceStatus) string {
	var out []string
	for _, d := range s.DroppedPages {
		out = append(out, d.Path)
	}
	return strings.Join(out, " ")
}

// Batches are spaced, a run before the next one is due does nothing, and only
// the last one completes the reconcile.
func TestReconcileInBatches(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for name, every := range map[string]*metav1.Duration{"weekly": nil, "disabled": {}} {
		t.Run(name, func(t *testing.T) {
			p := newBatchPipeline(batch("", "c", "b"), batch("c", "f", "e"), batch("f", ""))
			src := newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour))
			src.Spec.ReconcileInterval = every
			// Entries of an earlier reconcile: a and d are current now.
			src.Status.DroppedPages = []v1alpha1.DroppedPage{{Path: "a", Reason: "x"}, {Path: "d", Reason: "x"}, {Path: "g", Reason: "x"}}
			src.Status.Conditions = []metav1.Condition{{Type: v1alpha1.ConditionReconciled, Status: metav1.ConditionFalse, Reason: "WriteFailed", LastTransitionTime: metav1.NewTime(now.Add(-time.Hour))}}
			src.Status.LastReconcileAttemptTime = new(metav1.NewTime(now.Add(-48 * time.Hour)))
			c := newClient(t, knowledgeBase("kb", "acme/kb"), src)
			r, _, _ := newReconciler(c, p, now)
			// With the schedule disabled only recorded progress starts a run.
			if every != nil {
				s := getSource(t, r, "api")
				s.Status.ReconcileProgress = &v1alpha1.ReconcileProgress{Repository: "acme/api", KnowledgeRepository: "acme/kb", Commit: strings.Repeat("c", 40)}
				if err := c.Status().Update(context.Background(), s); err != nil {
					t.Fatal(err)
				}
			}

			m, after := runAt(t, r, &p.fakePipeline, now)
			st := getSource(t, r, "api").Status
			ready := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReady)
			if m != v1alpha1.ModeReconcile || after != batchInterval || st.LastReconcileTime != nil || !reconcileFailed(getSource(t, r, "api")) ||
				ready.Status != metav1.ConditionTrue || !strings.Contains(ready.Message, "2 pages left") || droppedPaths(st) != "b d g" {
				t.Fatalf("first batch = %s, requeue %v, status %+v", m, after, st)
			}

			// A webhook, and a restart, before the next batch is due.
			r, _, _ = newReconciler(c, p, now)
			runs := len(p.modes())
			if _, after := runAt(t, r, &p.fakePipeline, now.Add(2*time.Minute)); after != 3*time.Minute || len(p.modes()) != runs {
				t.Fatalf("early run: requeue %v, runs %v", after, p.modes())
			}

			m, after = runAt(t, r, &p.fakePipeline, now.Add(batchInterval))
			if st = getSource(t, r, "api").Status; m != v1alpha1.ModeReconcile || after != batchInterval || droppedPaths(st) != "b e g" {
				t.Fatalf("second batch = %s, requeue %v, status %+v", m, after, st)
			}
			if got := p.jobs[len(p.jobs)-1].Source.Status.ReconcileProgress; got == nil || got.After != "c" {
				t.Fatalf("progress of the job = %+v", got)
			}

			last := now.Add(2 * batchInterval)
			m, after = runAt(t, r, &p.fakePipeline, last)
			st = getSource(t, r, "api").Status
			if m != v1alpha1.ModeReconcile || after != minRetryDelay || st.ReconcileProgress != nil || st.LastReconcileTime == nil ||
				reconcileFailed(getSource(t, r, "api")) || droppedPaths(st) != "b e" {
				t.Fatalf("last batch = %s, requeue %v, status %+v", m, after, st)
			}
			if m, after = runAt(t, r, &p.fakePipeline, last.Add(minRetryDelay)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
				t.Fatalf("run after the batches = %s, requeue %v", m, after)
			}
		})
	}
}

// A failed batch clears the progress and backs off like any failed reconcile;
// a missing KnowledgeBase is not a failed batch.
func TestFailedBatchClearsProgress(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	p := newBatchPipeline(batch("", "c", "b"))
	kb := knowledgeBase("kb", "acme/kb")
	r, _, _ := newReconciler(newClient(t, kb, newSource("api", "acme/api", "kb", now.Add(-7*24*time.Hour))), p, now)
	runAt(t, r, &p.fakePipeline, now)

	if err := r.Client.Delete(context.Background(), kb); err != nil {
		t.Fatal(err)
	}
	r.Now = func() time.Time { return now.Add(batchInterval) }
	res, err := r.Reconcile(context.Background(), request("api"))
	if st := getSource(t, r, "api").Status; err != nil || res.RequeueAfter != DefaultRequeueInterval || st.ReconcileProgress == nil {
		t.Fatalf("without a KnowledgeBase: %+v, %v, status %+v", res, err, st)
	}
	kb.ResourceVersion = ""
	if err := r.Client.Create(context.Background(), kb); err != nil {
		t.Fatal(err)
	}

	p.err = &RunError{Stage: StageReconcile, Msg: "commit is gone"}
	at := now.Add(2 * batchInterval)
	m, after := runAt(t, r, &p.fakePipeline, at)
	st := getSource(t, r, "api").Status
	if m != v1alpha1.ModeReconcile || after != DefaultRequeueInterval || st.ReconcileProgress != nil || !reconcileFailed(getSource(t, r, "api")) || droppedPaths(st) != "b" {
		t.Fatalf("failed batch = %s, requeue %v, status %+v", m, after, st)
	}
	if m, _ = runAt(t, r, &p.fakePipeline, at.Add(time.Minute)); m != v1alpha1.ModePlan {
		t.Fatalf("run after a failed batch = %s, want plan", m)
	}
}

// Progress of another source or knowledge repo is not continued: the next
// batch starts again at HEAD and the first page.
func TestReconcileRestartsWhenItsReposChange(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for name, change := range map[string]func(*v1alpha1.Source, *v1alpha1.KnowledgeBase){
		"source repo":    func(s *v1alpha1.Source, _ *v1alpha1.KnowledgeBase) { s.Spec.Repository = "acme/fork" },
		"knowledge repo": func(_ *v1alpha1.Source, kb *v1alpha1.KnowledgeBase) { kb.Spec.Repository = "acme/other" },
	} {
		t.Run(name, func(t *testing.T) {
			p := newBatchPipeline(batch("", "c"), batch("", ""))
			kb := knowledgeBase("kb", "acme/kb")
			c := newClient(t, kb, newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour)))
			r, _, _ := newReconciler(c, p, now)
			runAt(t, r, &p.fakePipeline, now)

			src := getSource(t, r, "api")
			change(src, kb)
			if err := c.Update(context.Background(), src); err != nil {
				t.Fatal(err)
			}
			if err := c.Update(context.Background(), kb); err != nil {
				t.Fatal(err)
			}

			m, _ := runAt(t, r, &p.fakePipeline, now.Add(batchInterval))
			if got := p.jobs[len(p.jobs)-1].Source.Status.ReconcileProgress; m != v1alpha1.ModeReconcile || got == nil || got.Commit != "" || got.After != "" {
				t.Fatalf("run = %s, progress of the job = %+v", m, got)
			}
		})
	}
}

// A plan run that asks for a reconcile right after one does not start it
// before the next batch would be due.
func TestRecoveryRightAfterAReconcileIsSpaced(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	p := newBatchPipeline(batch("", ""))
	run := p.run
	p.run = func(ctx context.Context, job Job) (Outcome, error) {
		if job.Mode == v1alpha1.ModePlan {
			return Outcome{}, &RunError{Stage: StageWrite, Msg: "too many pages", ReconcileRequired: true}
		}
		return run(ctx, job)
	}
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour))), p, now)
	runAt(t, r, &p.fakePipeline, now)

	m, after := runAt(t, r, &p.fakePipeline, now.Add(time.Second))
	if m != v1alpha1.ModePlan || after != batchInterval-time.Second {
		t.Fatalf("run after the reconcile = %s, requeue %v", m, after)
	}
	if m, _ = runAt(t, r, &p.fakePipeline, now.Add(2*time.Minute)); m != v1alpha1.ModePlan {
		t.Fatalf("webhook before it is due = %s", m)
	}
	if m, _ = runAt(t, r, &p.fakePipeline, now.Add(batchInterval)); m != v1alpha1.ModeReconcile {
		t.Fatalf("run when due = %s", m)
	}
}
