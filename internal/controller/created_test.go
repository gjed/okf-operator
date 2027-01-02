package controller

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

// created marks s as created by discovery for kb.
func created(s *v1alpha1.Source, kb *v1alpha1.KnowledgeBase) *v1alpha1.Source {
	s.OwnerReferences = []metav1.OwnerReference{{APIVersion: "okf.dev/v1alpha1", Kind: "KnowledgeBase", Name: kb.Name, UID: kb.UID}}
	return s
}

func TestCreatedSourceReconcilesFirst(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for name, tc := range map[string]struct {
		every *metav1.Duration
		owner types.UID // UID in the owner reference, "" for a hand-written Source
		want  []string
	}{
		"created":                   {nil, "kb-uid", []string{v1alpha1.ModeReconcile, v1alpha1.ModePlan}},
		"created, schedule off":     {&metav1.Duration{}, "kb-uid", []string{v1alpha1.ModeReconcile, v1alpha1.ModePlan}},
		"hand-written":              {nil, "", []string{v1alpha1.ModePlan, v1alpha1.ModePlan}},
		"owned by another resource": {nil, "other-uid", []string{v1alpha1.ModePlan, v1alpha1.ModePlan}},
	} {
		t.Run(name, func(t *testing.T) {
			kb := knowledgeBase("kb", "acme/kb")
			kb.UID = "kb-uid"
			src := newSource("api", "acme/api", "kb", now)
			src.Spec.ReconcileInterval = tc.every
			if tc.owner != "" {
				created(src, kb).OwnerReferences[0].UID = tc.owner
			}
			p := &fakePipeline{}
			r, _, _ := newReconciler(newClient(t, kb, src), p, now)
			runAt(t, r, p, now)
			runAt(t, r, p, now.Add(time.Minute))
			if got := p.modes(); !slices.Equal(got, tc.want) {
				t.Fatalf("modes = %v, want %v", got, tc.want)
			}
		})
	}
}

// A failed first reconcile backs off like a scheduled one, also without a
// schedule, and a plan run goes first.
func TestCreatedSourceFirstReconcileBacksOff(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for _, every := range []*metav1.Duration{nil, {}} {
		kb := knowledgeBase("kb", "acme/kb")
		kb.UID = "kb-uid"
		src := created(newSource("api", "acme/api", "kb", now), kb)
		src.Spec.ReconcileInterval = every
		fail := true
		p := failingReconcile(&fail)
		r, _, _ := newReconciler(newClient(t, kb, src), p, now)

		at := now
		var waits []time.Duration
		last := now
		for range 200 {
			m, after := runAt(t, r, p, at)
			if m == v1alpha1.ModeReconcile {
				if at.After(now) {
					waits = append(waits, at.Sub(last).Round(time.Hour))
				}
				last = at
				if len(waits) == 5 {
					break
				}
			}
			at = at.Add(after)
		}
		h := time.Hour
		if want := []time.Duration{h, h, 2 * h, 4 * h, 8 * h}; !slices.Equal(waits, want) {
			t.Errorf("interval %v: waits = %v, want %v", every, waits, want)
		}
		if n := strings.Count(strings.Join(p.modes(), " "), "reconcile reconcile"); n != 0 {
			t.Errorf("interval %v: %d reconciles without a plan run between them: %v", every, n, p.modes())
		}

		// Once it succeeds, the schedule of the spec applies.
		fail = false
		at = last.Add(25 * time.Hour)
		for range 2 {
			runAt(t, r, p, at)
			at = at.Add(time.Minute)
		}
		if m, _ := runAt(t, r, p, at.Add(time.Hour)); m != v1alpha1.ModePlan {
			t.Errorf("interval %v: %s after the first reconcile succeeded, want plan", every, m)
		}
		if getSource(t, r, "api").Status.LastReconcileTime == nil {
			t.Errorf("interval %v: the first reconcile never succeeded", every)
		}
	}
}

// Every run keeps the time discovery recorded, also a failed one.
func TestRunKeepsOnboardedTime(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	src := newSource("api", "acme/api", "kb", now)
	src.Status.OnboardedTime = new(metav1.NewTime(now.Add(-time.Hour)))
	p := &fakePipeline{}
	r, _, _ := newReconciler(newClient(t, knowledgeBase("kb", "acme/kb"), src), p, now)
	for _, err := range []error{nil, errors.New("down")} {
		p.run = func(context.Context, Job) (Outcome, error) { return Outcome{}, err }
		runAt(t, r, p, now)
		if got := getSource(t, r, "api").Status.OnboardedTime; got == nil || !got.Time.Equal(now.Add(-time.Hour)) {
			t.Fatalf("onboardedTime = %v after a run with error %v", got, err)
		}
	}
}

// The first run of a created Source is a reconcile without a cursor: no plan
// run has set one. It writes the page, opens a PR and sets the cursor.
func TestRunnerFirstReconcileWithoutCursor(t *testing.T) {
	fake, head, _, r, _, runLogs := newRunFixture(t, newModel(t, pageReply), 0)
	fake.SetFile("acme/kb", "kb-state", "cursors/acme/other", runCursor+"\n")
	fake.DeleteFile("acme/kb", "kb-state", "cursors/acme/api")
	fake.DeleteFile("acme/kb", "main", runPagePath)
	fake.SetFile("acme/kb", "main", ".kb/templates/concept.md", "---\ntype: concept\n---\n\n# Title\n")
	fake.SetFile("acme/kb", "main", ".kb/routing.yaml", strings.Replace(runRouting, "      - page: product/api.md\n", "      - page: product/api.md\n        type: concept\n", 1))

	kb := &v1alpha1.KnowledgeBase{}
	if err := r.Client.Get(context.Background(), keyOf("kb"), kb); err != nil {
		t.Fatal(err)
	}
	kb.UID = "kb-uid"
	if err := r.Client.Update(context.Background(), kb); err != nil {
		t.Fatal(err)
	}
	if err := r.Client.Update(context.Background(), created(getSource(t, r, "api"), kb)); err != nil {
		t.Fatal(err)
	}
	st := runSource(t, r)
	if st.LastError != "" || st.LastRunMode != v1alpha1.ModeReconcile || st.LastPR == nil || st.LastReconcileTime == nil {
		t.Fatalf("status = %+v\nlogs:\n%s", st, runLogs.String())
	}
	if c := cursorOf(fake); c != head+"\n" {
		t.Errorf("cursor = %q, want the source head", c)
	}
	if got := fake.Files("acme/kb", "okf/acme/api")[runPagePath]; !strings.Contains(got, "Package a.") {
		t.Errorf("bot branch page = %q", got)
	}
}
