package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

// Defaults for unset Source intervals. The CRD applies the same defaults.
const (
	DefaultRequeueInterval   = time.Hour
	DefaultReconcileInterval = 7 * 24 * time.Hour
	// DefaultBusyRequeue is how soon a Source whose knowledge repo is busy is retried.
	DefaultBusyRequeue = 15 * time.Second
	// maxReconcileBackoff caps the wait before a failed reconcile is retried.
	maxReconcileBackoff = 24 * time.Hour
	// minRetryDelay is the requeue delay for a retry that is already due.
	minRetryDelay = time.Second
	// reasonReconcileRequired is the Ready reason of a plan run that only a
	// reconcile run can get past.
	reasonReconcileRequired = "ReconcileRequired"
)

// SourceReconciler runs Sources. Runs of Sources that share a knowledge repo
// never overlap: each run holds a lock keyed by the knowledge repo, and a
// Source whose knowledge repo is busy is requeued.
type SourceReconciler struct {
	Client      client.Client
	Pipeline    Pipeline
	Recorder    events.EventRecorder
	Tracker     *Tracker
	Logger      *slog.Logger
	Now         func() time.Time
	BusyRequeue time.Duration

	locks keyedLock
}

// keyedLock is a set of non-blocking locks, one per key.
type keyedLock struct {
	mu   sync.Mutex
	held map[string]bool
}

func (l *keyedLock) tryLock(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held == nil {
		l.held = map[string]bool{}
	}
	if l.held[key] {
		return false
	}
	l.held[key] = true
	return true
}

func (l *keyedLock) unlock(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, key)
}

func duration(d *metav1.Duration, def time.Duration) time.Duration {
	if d == nil {
		return def
	}
	return d.Duration
}

// reconcileBase is the time the next reconcile run is counted from.
func reconcileBase(s *v1alpha1.Source) time.Time {
	if s.Status.LastReconcileTime != nil {
		return s.Status.LastReconcileTime.Time
	}
	return s.CreationTimestamp.Time
}

func requeueInterval(s *v1alpha1.Source) time.Duration {
	if d := duration(s.Spec.RequeueInterval, DefaultRequeueInterval); d > 0 {
		return d
	}
	return DefaultRequeueInterval
}

// reconcileFailed reports whether the last reconcile run failed.
func reconcileFailed(s *v1alpha1.Source) bool {
	return apimeta.IsStatusConditionFalse(s.Status.Conditions, v1alpha1.ConditionReconciled)
}

// retryAt is when the failed reconcile that was due at due may run again. It
// waits as long as the reconcile was overdue when the last attempt finished, so
// the wait roughly doubles each time, between the requeue interval and
// maxReconcileBackoff.
func retryAt(s *v1alpha1.Source, due time.Time) time.Time {
	if s.Status.LastReconcileAttemptTime == nil {
		return due
	}
	at := s.Status.LastReconcileAttemptTime.Time
	return at.Add(min(max(at.Sub(due), requeueInterval(s)), maxReconcileBackoff))
}

// recoveryAt is when the reconcile that the last plan run asked for may run,
// and false when it asked for none. The reconcile is due since Ready turned
// False, which does not move while runs keep failing: it runs at once unless
// one was attempted since, and then backs off like a scheduled one.
func recoveryAt(s *v1alpha1.Source) (time.Time, bool) {
	ready := apimeta.FindStatusCondition(s.Status.Conditions, v1alpha1.ConditionReady)
	if ready == nil || ready.Reason != reasonReconcileRequired {
		return time.Time{}, false
	}
	since := ready.LastTransitionTime.Time
	if at := s.Status.LastReconcileAttemptTime; at != nil && at.Time.Before(since) {
		return since, true
	}
	return retryAt(s, since), true
}

// mode picks reconcile when one is due, else plan. A plan run that asks for a
// reconcile makes it due whatever the schedule says. A failed reconcile is
// followed by a plan run and retried at retryAt.
func mode(s *v1alpha1.Source, now time.Time) string {
	if at, ok := recoveryAt(s); ok {
		if now.Before(at) {
			return v1alpha1.ModePlan
		}
		return v1alpha1.ModeReconcile
	}
	every := duration(s.Spec.ReconcileInterval, DefaultReconcileInterval)
	due := reconcileBase(s).Add(every)
	if every <= 0 || now.Before(due) {
		return v1alpha1.ModePlan
	}
	if reconcileFailed(s) && (s.Status.LastRunMode == v1alpha1.ModeReconcile || now.Before(retryAt(s, due))) {
		return v1alpha1.ModePlan
	}
	return v1alpha1.ModeReconcile
}

// next is the requeue delay: the requeue interval, or less when the next
// reconcile run, scheduled or asked for by plan, or the retry of a failed one
// is due sooner. A recovery or a retry that is already due gets minRetryDelay.
// After a failed reconcile without a recorded attempt time there is nothing to
// back off from, so that delay would loop.
func next(s *v1alpha1.Source, now time.Time) time.Duration {
	d := requeueInterval(s)
	at, recovery := recoveryAt(s)
	if !recovery {
		every := duration(s.Spec.ReconcileInterval, DefaultReconcileInterval)
		if every <= 0 {
			return d
		}
		at = reconcileBase(s).Add(every)
	}
	until := at.Sub(now)
	switch {
	case reconcileFailed(s) && s.Status.LastReconcileAttemptTime == nil:
	case recovery:
		until = max(until, minRetryDelay)
	case until <= 0 && reconcileFailed(s):
		until = max(retryAt(s, at).Sub(now), minRetryDelay)
	}
	if until > 0 && until < d {
		return until
	}
	return d
}

// Reconcile runs one Source.
func (r *SourceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	src := &v1alpha1.Source{}
	if err := r.Client.Get(ctx, req.NamespacedName, src); err != nil {
		if apierrors.IsNotFound(err) {
			r.Tracker.forget(req.String())
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	now := r.Now()
	kb := &v1alpha1.KnowledgeBase{}
	kbKey := types.NamespacedName{Namespace: src.Namespace, Name: src.Spec.KnowledgeBaseRef.Name}
	if err := r.Client.Get(ctx, kbKey, kb); err != nil {
		if !apierrors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
		runErr := &RunError{Stage: StageKnowledgeBase, Msg: fmt.Sprintf("KnowledgeBase %s not found", kbKey.Name)}
		// Not next: a due retry cannot run without the KnowledgeBase.
		return ctrl.Result{RequeueAfter: requeueInterval(src)}, r.finish(ctx, src, v1alpha1.ModePlan, now, Outcome{}, runErr)
	}

	lockKey := strings.ToLower(kb.Spec.Repository)
	if !r.locks.tryLock(lockKey) {
		busy := r.BusyRequeue
		if busy <= 0 {
			busy = DefaultBusyRequeue
		}
		r.Logger.DebugContext(ctx, "knowledge repo busy, requeued", "source", req.String(), "knowledge_repo", kb.Spec.Repository)
		runQueued(ctx, "busy")
		return ctrl.Result{RequeueAfter: busy}, nil
	}
	defer r.locks.unlock(lockKey)

	m := mode(src, now)
	attrs := []attribute.KeyValue{
		attribute.String(attrSource, src.Spec.Repository),
		attribute.String(attrKB, kb.Spec.Repository),
		attribute.String(attrMode, m),
	}
	ctx, span := otel.Tracer("okf-operator").Start(ctx, "controller run", trace.WithNewRoot())
	span.SetAttributes(attrs...)
	span.SetAttributes(attribute.String("k8s.namespace.name", src.Namespace), attribute.String("okf.controller.source", src.Name))
	start := time.Now()
	out, err := r.Pipeline.Run(ctx, Job{Source: src.DeepCopy(), KnowledgeBase: kb.DeepCopy(), Mode: m})
	elapsed := time.Since(start)
	r.Tracker.SetBots(kbKey.String(), out.BotLogins)

	outcome := "success"
	var runErr *RunError
	if err != nil {
		outcome = "failure"
		if !errors.As(err, &runErr) {
			runErr = &RunError{Stage: "run", Msg: err.Error()}
		}
		span.SetAttributes(attribute.String(attrStage, runErr.Stage))
		span.SetStatus(codes.Error, runErr.Error())
		count(ctx, metricRunFailures, "Source runs that failed, by stage", "{run}",
			attribute.String(attrStage, runErr.Stage), attribute.String(attrMode, m))
	}
	if out.PR != nil {
		span.SetAttributes(attribute.Int("okf.controller.pr", out.PR.Number))
	}
	span.SetAttributes(attribute.String(attrOutcome, outcome), attribute.Bool("okf.controller.approved", out.Approved))
	span.End()
	seconds(ctx, metricRunDuration, "Duration of one Source run", elapsed, attribute.String(attrMode, m), attribute.String(attrOutcome, outcome))
	if out.Approved {
		count(ctx, metricPRsApproved, "Knowledge PRs approved by the review App", "{pr}")
	}
	if out.Proposed {
		if at, ok := r.Tracker.proposed(req.String()); ok {
			seconds(ctx, metricMergeToPR, "Time from a source PR merge to the knowledge PR that carries it", r.Now().Sub(at))
		}
	} else if out.AtHead {
		r.Tracker.proposed(req.String()) // nothing to propose: the merge needed no page
	}
	if out.AtHead {
		r.Tracker.atHead(req.String(), src.Spec.Repository, r.Now())
	}

	var finishErr error
	if runErr != nil {
		finishErr = runErr
	}
	if err := r.finish(ctx, src, m, now, out, finishErr); err != nil {
		return ctrl.Result{}, err
	}
	// Re-read the schedule from the updated status.
	return ctrl.Result{RequeueAfter: next(src, r.Now())}, nil
}

// finish writes the run's status and event. src is updated in place.
func (r *SourceReconciler) finish(ctx context.Context, src *v1alpha1.Source, m string, started time.Time, out Outcome, runErr error) error {
	end := metav1.NewTime(r.Now())
	var re *RunError
	failed := errors.As(runErr, &re)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := &v1alpha1.Source{}
		if err := r.Client.Get(ctx, client.ObjectKeyFromObject(src), cur); err != nil {
			return err
		}
		st := &cur.Status
		st.ObservedGeneration = cur.Generation
		st.LastRunTime = &end
		st.LastRunMode = m
		if out.Cursor != "" {
			st.LastCursor = out.Cursor
		}
		if out.PR != nil {
			pr := *out.PR
			st.LastPR = &pr
		}
		// A reconcile run that got past propose looked at every routed page.
		st.DroppedPages = mergeDropped(st.DroppedPages, m == v1alpha1.ModeReconcile && out.AtHead, out)
		// The transition time comes from r.Now: recoveryAt counts from it.
		cond := metav1.Condition{Type: v1alpha1.ConditionReady, ObservedGeneration: cur.Generation, LastTransitionTime: end}
		if failed {
			st.LastError = re.Error()
			cond.Status = metav1.ConditionFalse
			cond.Reason = reason(re.Stage)
			if re.ReconcileRequired {
				cond.Reason = reasonReconcileRequired
			}
			cond.Message = re.Error()
		} else {
			st.LastError = ""
			cond.Status = metav1.ConditionTrue
			cond.Reason = "RunSucceeded"
			cond.Message = fmt.Sprintf("%s run succeeded", m)
			if m == v1alpha1.ModeReconcile {
				t := metav1.NewTime(started)
				st.LastReconcileTime = &t
			}
		}
		apimeta.SetStatusCondition(&st.Conditions, cond)
		if m == v1alpha1.ModeReconcile {
			st.LastReconcileAttemptTime = &end
			cond.Type = v1alpha1.ConditionReconciled
			apimeta.SetStatusCondition(&st.Conditions, cond)
		}
		if err := r.Client.Status().Update(ctx, cur); err != nil {
			return err
		}
		*src = *cur
		return nil
	})
	if err != nil {
		return err
	}
	if r.Recorder != nil {
		if failed {
			r.Recorder.Eventf(src, nil, corev1.EventTypeWarning, "RunFailed", "Run", "%s",
				eventNote(fmt.Sprintf("%s run failed at %s%s", m, re.Error(), droppedSummary(out))))
		} else {
			r.Recorder.Eventf(src, nil, corev1.EventTypeNormal, "RunSucceeded", "Run", "%s",
				eventNote(fmt.Sprintf("%s run succeeded%s", m, summary(out))))
		}
	}
	if failed {
		r.Logger.ErrorContext(ctx, "run failed", "source", src.Namespace+"/"+src.Name, "mode", m, "stage", re.Stage, "err", re.Msg)
	} else {
		r.Logger.InfoContext(ctx, "run succeeded", "source", src.Namespace+"/"+src.Name, "mode", m, "cursor", out.Cursor, "approved", out.Approved)
	}
	return nil
}

func summary(out Outcome) string {
	var b strings.Builder
	if out.PR != nil {
		fmt.Fprintf(&b, ", PR #%d", out.PR.Number)
	}
	if out.Cursor != "" {
		fmt.Fprintf(&b, ", cursor %s", out.Cursor)
	}
	if out.Approved {
		b.WriteString(", approved")
	}
	if out.Dismissed > 0 {
		fmt.Fprintf(&b, ", %d approval(s) dismissed", out.Dismissed)
	}
	b.WriteString(droppedSummary(out))
	return b.String()
}

// eventNote cuts s to the 1 kB the API server accepts in an event note, at a
// UTF-8 boundary: client-go does not retry a rejected event.
func eventNote(s string) string {
	if len(s) <= 1024 {
		return s
	}
	return strings.ToValidUTF8(s[:1024], "")
}

// mergeDropped is the dropped pages of a Source after a run: old updated with
// the run's drops, sorted by path. With replace, the run looked at every
// routed page after any repair, so only its own drops remain.
func mergeDropped(old []v1alpha1.DroppedPage, replace bool, out Outcome) []v1alpha1.DroppedPage {
	if replace {
		old, out.RepairDropped = nil, nil
	}
	reasons := map[string]string{}
	for _, d := range slices.Concat(old, out.RepairDropped, out.Dropped) {
		reasons[d.Path] = d.Reason
	}
	var pages []v1alpha1.DroppedPage
	for _, p := range slices.Sorted(maps.Keys(reasons)) {
		pages = append(pages, v1alpha1.DroppedPage{Path: p, Reason: reasons[p]})
	}
	return pages
}

// maxEventPages is how many dropped pages an event names: the API server
// rejects a note over 1 kB.
const maxEventPages = 5

// droppedSummary names the run's dropped pages for its event.
func droppedSummary(out Outcome) string {
	pages := mergeDropped(nil, false, out)
	if len(pages) == 0 {
		return ""
	}
	var names []string
	for _, p := range pages[:min(len(pages), maxEventPages)] {
		names = append(names, fmt.Sprintf("%s (%s)", p.Path, p.Reason))
	}
	if more := len(pages) - len(names); more > 0 {
		names = append(names, fmt.Sprintf("and %d more", more))
	}
	return ", dropped " + strings.Join(names, ", ")
}

// reason turns a stage into a condition reason: write -> WriteFailed.
func reason(stage string) string {
	if stage == "" {
		return "RunFailed"
	}
	if stage == StageKnowledgeBase {
		return "KnowledgeBaseNotFound"
	}
	return strings.ToUpper(stage[:1]) + stage[1:] + "Failed"
}
