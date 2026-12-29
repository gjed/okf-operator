package controller

import (
	"context"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

// overBudget is page b, dropped over the given limit; 0 is an entry without one.
func overBudget(limit int32) v1alpha1.DroppedPage {
	return v1alpha1.DroppedPage{Path: "b", Reason: "over_budget", MaxTokensPerPage: limit}
}

// raisedFixture is a KnowledgeBase with a limit of 24000 and a Source whose
// scheduled reconcile is a week away, with page b dropped over 16000.
func raisedFixture(t *testing.T, p Pipeline, now time.Time, every *metav1.Duration) *SourceReconciler {
	t.Helper()
	kb := knowledgeBase("kb", "acme/kb")
	kb.Spec.Limits = &v1alpha1.Limits{MaxTokensPerPage: 24000}
	src := newSource("api", "acme/api", "kb", now)
	src.Spec.ReconcileInterval = every
	src.Status.DroppedPages = []v1alpha1.DroppedPage{overBudget(16000)}
	r, _, _ := newReconciler(newClient(t, kb, src), p, now)
	return r
}

func TestRaisedLimitMakesAReconcileDue(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for name, tt := range map[string]struct {
		limits *v1alpha1.Limits
		page   v1alpha1.DroppedPage
		want   string
	}{
		"raised":            {&v1alpha1.Limits{MaxTokensPerPage: 24000}, overBudget(16000), v1alpha1.ModeReconcile},
		"unchanged":         {&v1alpha1.Limits{MaxTokensPerPage: 24000}, overBudget(24000), v1alpha1.ModePlan},
		"lowered":           {&v1alpha1.Limits{MaxTokensPerPage: 8000}, overBudget(16000), v1alpha1.ModePlan},
		"raised to default": {nil, overBudget(8000), v1alpha1.ModeReconcile},
		"unchanged default": {nil, overBudget(DefaultMaxTokensPerPage), v1alpha1.ModePlan},
		"no recorded limit": {&v1alpha1.Limits{MaxTokensPerPage: 24000}, overBudget(0), v1alpha1.ModePlan},
		"another reason":    {&v1alpha1.Limits{MaxTokensPerPage: 24000}, v1alpha1.DroppedPage{Path: "b", Reason: "over_page_limit"}, v1alpha1.ModePlan},
	} {
		for schedule, every := range map[string]*metav1.Duration{"weekly": nil, "disabled": {}} {
			t.Run(name+"/"+schedule, func(t *testing.T) {
				kb := knowledgeBase("kb", "acme/kb")
				kb.Spec.Limits = tt.limits
				src := newSource("api", "acme/api", "kb", now)
				src.Spec.ReconcileInterval = every
				src.Status.DroppedPages = []v1alpha1.DroppedPage{tt.page}
				p := newBatchPipeline(batch("", ""))
				r, _, _ := newReconciler(newClient(t, kb, src), p, now)

				if m, after := runAt(t, r, &p.fakePipeline, now); m != tt.want || after != DefaultRequeueInterval {
					t.Fatalf("run = %s, requeue %v, want %s", m, after, tt.want)
				}
				st := getSource(t, r, "api").Status
				if tt.want == v1alpha1.ModePlan {
					if !slices.Equal(st.DroppedPages, []v1alpha1.DroppedPage{tt.page}) {
						t.Fatalf("droppedPages = %+v", st.DroppedPages)
					}
					return
				}
				if len(st.DroppedPages) != 0 || st.LastReconcileTime == nil || !st.LastReconcileTime.Time.Equal(now) {
					t.Fatalf("status = %+v", st)
				}
				if m, after := runAt(t, r, &p.fakePipeline, now.Add(time.Hour)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
					t.Fatalf("run after it = %s, requeue %v", m, after)
				}
			})
		}
	}
}

// A plan run or a repair that drops the page again keeps the limit it was first
// dropped over, so raising the limit still starts a reconcile. Only that
// reconcile's own result replaces the limit.
func TestRaisedLimitAfterThePageIsDroppedAgain(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	invalid := v1alpha1.DroppedPage{Path: "b", Reason: "validation_failed"}
	for name, tt := range map[string]struct {
		limit  int32 // during the plan run
		again  Outcome
		reason string
		retry  v1alpha1.DroppedPage // the reconcile's own drop
	}{
		"plan drops it for another reason": {16000, Outcome{Dropped: []v1alpha1.DroppedPage{invalid}}, "validation_failed", overBudget(24000)},
		"repair leaves it out":             {16000, Outcome{RepairDropped: []v1alpha1.DroppedPage{{Path: "b", Reason: "over_page_limit"}}}, "over_page_limit", invalid},
		"plan drops it over the new limit": {24000, Outcome{Dropped: []v1alpha1.DroppedPage{overBudget(24000)}}, "over_budget", overBudget(24000)},
		"repair and plan drop it":          {24000, Outcome{RepairDropped: []v1alpha1.DroppedPage{overBudget(24000)}, Dropped: []v1alpha1.DroppedPage{invalid}}, "validation_failed", invalid},
	} {
		for schedule, every := range map[string]*metav1.Duration{"weekly": nil, "disabled": {}} {
			t.Run(name+"/"+schedule, func(t *testing.T) {
				p := &fakePipeline{run: func(_ context.Context, job Job) (Outcome, error) {
					if job.Mode == v1alpha1.ModePlan {
						return tt.again, nil
					}
					return Outcome{Examined: &PageRange{}, Dropped: []v1alpha1.DroppedPage{tt.retry}}, nil
				}}
				r := raisedFixture(t, p, now, every)
				src := getSource(t, r, "api")
				src.Status.LastReconcileAttemptTime = new(metav1.NewTime(now)) // so the next run is a plan
				if err := r.Client.Status().Update(context.Background(), src); err != nil {
					t.Fatal(err)
				}

				setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: tt.limit})
				if m, _ := runAt(t, r, p, now.Add(time.Minute)); m != v1alpha1.ModePlan {
					t.Fatalf("first run = %s, want plan", m)
				}
				want := []v1alpha1.DroppedPage{{Path: "b", Reason: tt.reason, MaxTokensPerPage: 16000}}
				if got := getSource(t, r, "api").Status.DroppedPages; !slices.Equal(got, want) {
					t.Fatalf("droppedPages = %+v, want %+v", got, want)
				}

				setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 24000})
				if m, _ := runAt(t, r, p, now.Add(batchInterval)); m != v1alpha1.ModeReconcile {
					t.Fatalf("run after the limit was raised = %s, want reconcile", m)
				}
				if got := getSource(t, r, "api").Status.DroppedPages; !slices.Equal(got, []v1alpha1.DroppedPage{tt.retry}) {
					t.Fatalf("droppedPages after the reconcile = %+v, want %+v", got, tt.retry)
				}
				if m, after := runAt(t, r, p, now.Add(time.Hour)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
					t.Fatalf("run after it = %s, requeue %v, want plan", m, after)
				}
			})
		}
	}
}

// A limit raised right after a reconcile run waits until batches are spaced.
func TestRaisedLimitRightAfterAReconcileIsSpaced(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	first := batch("", "")
	first.Dropped = []v1alpha1.DroppedPage{overBudget(DefaultMaxTokensPerPage)}
	p := newBatchPipeline(first, batch("", ""))
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour))), p, now)
	if m, after := runAt(t, r, &p.fakePipeline, now); m != v1alpha1.ModeReconcile || after != DefaultRequeueInterval {
		t.Fatalf("scheduled run = %s, requeue %v", m, after)
	}

	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 24000})
	if m, after := runAt(t, r, &p.fakePipeline, now.Add(2*time.Minute)); m != v1alpha1.ModePlan || after != 3*time.Minute {
		t.Fatalf("run 2 minutes later = %s, requeue %v, want plan, 3m", m, after)
	}
	if m, _ := runAt(t, r, &p.fakePipeline, now.Add(batchInterval)); m != v1alpha1.ModeReconcile {
		t.Fatalf("run when due = %s, want reconcile", m)
	}
}

// A limit raised between two batches does not disturb them. The page the first
// one dropped makes another reconcile due after the last.
func TestLimitRaisedBetweenBatches(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	first := batch("", "c")
	first.Dropped = []v1alpha1.DroppedPage{overBudget(DefaultMaxTokensPerPage)}
	p := newBatchPipeline(first, batch("c", ""), batch("", ""))
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), newSource("api", "acme/api", "kb", now.Add(-8*24*time.Hour))), p, now)
	runAt(t, r, &p.fakePipeline, now)
	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 24000})

	last := now.Add(batchInterval)
	m, after := runAt(t, r, &p.fakePipeline, last)
	if got := p.jobs[len(p.jobs)-1].Source.Status.ReconcileProgress; m != v1alpha1.ModeReconcile || after != minRetryDelay || got == nil || got.After != "c" {
		t.Fatalf("last batch = %s, requeue %v, progress %+v", m, after, got)
	}
	if m, after = runAt(t, r, &p.fakePipeline, last.Add(minRetryDelay)); m != v1alpha1.ModePlan || after != batchInterval-minRetryDelay {
		t.Fatalf("run after the batches = %s, requeue %v", m, after)
	}
	if m, _ = runAt(t, r, &p.fakePipeline, last.Add(batchInterval)); m != v1alpha1.ModeReconcile {
		t.Fatalf("run when due = %s, want reconcile", m)
	}
	if st := getSource(t, r, "api").Status; len(st.DroppedPages) != 0 {
		t.Fatalf("droppedPages = %+v", st.DroppedPages)
	}
}

// A reconcile that a raised limit asked for backs off like a scheduled one, also
// with the schedule disabled, across restarts and past the weekly due time.
func TestRaisedLimitBackoff(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for name, every := range map[string]*metav1.Duration{"weekly": nil, "disabled": {}} {
		t.Run(name, func(t *testing.T) {
			fail := true
			p := failingReconcile(&fail)
			r := raisedFixture(t, p, now, every)
			at := now
			for _, hours := range []time.Duration{1, 1, 2, 4, 8, 16, 24, 24, 24, 24, 24, 24, 24, 24} {
				wait := hours * time.Hour
				if m, after := runAt(t, r, p, at); m != v1alpha1.ModeReconcile || after != DefaultRequeueInterval {
					t.Fatalf("run at +%v = %s, requeue %v, want reconcile", at.Sub(now), m, after)
				}
				r, _, _ = newReconciler(r.Client, p, now) // a restart
				if m, after := runAt(t, r, p, at.Add(wait-time.Minute)); m != v1alpha1.ModePlan || after != time.Minute {
					t.Fatalf("wait %v: run a minute early = %s, requeue %v", wait, m, after)
				}
				if m, _ := runAt(t, r, p, at.Add(wait-time.Second)); m != v1alpha1.ModePlan {
					t.Fatalf("wait %v: run a second early = %s", wait, m)
				}
				if got := getSource(t, r, "api").Status.DroppedPages; !slices.Equal(got, []v1alpha1.DroppedPage{overBudget(16000)}) {
					t.Fatalf("droppedPages = %+v", got)
				}
				at = at.Add(wait)
			}
		})
	}
}

// A retry that is due before any plan ran still lets plan go first.
func TestRaisedLimitDueRetryRunsPlanFirst(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r := raisedFixture(t, p, now, &metav1.Duration{})
	runAt(t, r, p, now)
	later := now.Add(48 * time.Hour)
	if m, after := runAt(t, r, p, later); m != v1alpha1.ModePlan || after != minRetryDelay {
		t.Fatalf("first run = %s, requeue %v, want plan, %v", m, after, minRetryDelay)
	}
	if m, _ := runAt(t, r, p, later.Add(minRetryDelay)); m != v1alpha1.ModeReconcile {
		t.Fatalf("second run = %s, want reconcile", m)
	}
}

// Once a batch retried the page, a later batch that fails is not retried for it.
func TestRaisedLimitIsMetByAnEarlierBatch(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	p := newBatchPipeline(batch("", "c"))
	r := raisedFixture(t, p, now, &metav1.Duration{})
	if m, after := runAt(t, r, &p.fakePipeline, now); m != v1alpha1.ModeReconcile || after != batchInterval {
		t.Fatalf("first batch = %s, requeue %v", m, after)
	}
	p.err = &RunError{Stage: StageReconcile, Msg: "x"}
	if m, _ := runAt(t, r, &p.fakePipeline, now.Add(batchInterval)); m != v1alpha1.ModeReconcile {
		t.Fatalf("second batch = %s", m)
	}
	for _, h := range []time.Duration{1, 24, 48} {
		if m, after := runAt(t, r, &p.fakePipeline, now.Add(h*time.Hour)); m != v1alpha1.ModePlan || after != DefaultRequeueInterval {
			t.Fatalf("run after %dh = %s, requeue %v, want plan", h, m, after)
		}
	}
}

// Nothing spins while the KnowledgeBase is missing.
func TestRaisedLimitWithoutKnowledgeBase(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	fail := true
	p := failingReconcile(&fail)
	r := raisedFixture(t, p, now, nil)
	runAt(t, r, p, now)
	if err := r.Client.Delete(context.Background(), knowledgeBase("kb", "acme/kb")); err != nil {
		t.Fatal(err)
	}
	if _, after := runAt(t, r, p, now.Add(48*time.Hour)); after != DefaultRequeueInterval {
		t.Fatalf("requeue = %v, want the requeue interval", after)
	}
}

// A page dropped again before a reconcile looked at it keeps its lowest limit,
// so the raised one still makes a reconcile due.
func TestRaisedLimitSurvivesALaterDrop(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	at := metav1.NewTime(now.Add(-time.Minute))
	page := func(reason string) []v1alpha1.DroppedPage {
		return []v1alpha1.DroppedPage{{Path: "b", Reason: reason}}
	}
	for name, out := range map[string]Outcome{
		"plan, another reason":   {Dropped: page("validation_failed")},
		"repair, another reason": {RepairDropped: page("over_page_limit")},
		"plan, over new limit":   {Dropped: []v1alpha1.DroppedPage{overBudget(24000)}},
		"plan, no limit":         {Dropped: []v1alpha1.DroppedPage{overBudget(0)}},
	} {
		t.Run(name, func(t *testing.T) {
			src := newSource("api", "acme/api", "kb", now)
			src.Status.LastReconcileAttemptTime = &at // so the first run is a plan
			src.Status.DroppedPages = mergeDropped([]v1alpha1.DroppedPage{overBudget(16000)}, out)
			if got := src.Status.DroppedPages; len(got) != 1 || got[0].MaxTokensPerPage != 16000 {
				t.Fatalf("droppedPages = %+v", got)
			}
			kb := knowledgeBase("kb", "acme/kb")
			kb.Spec.Limits = &v1alpha1.Limits{MaxTokensPerPage: 24000}
			if m := mode(src, kb, now.Add(time.Hour)); m != v1alpha1.ModeReconcile {
				t.Errorf("mode = %s", m)
			}
		})
	}
}
