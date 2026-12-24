# Design

## Context

`mode` picks the run mode and `next` the requeue delay, both from `Source` status. Status is the only state that survives a restart.

## Goals / Non-Goals

**Goals:** a failing reconcile never starves `plan`; the retry is bounded and survives restarts.

**Non-Goals:** starting a reconcile because `plan` returned `ErrDiverged` or `ErrIncomplete` (issue #76). `mode` stays the one place that decides.

## Decisions

- **Backoff without a counter.** The wait is the time the reconcile was overdue when the failed attempt finished, at least `requeueInterval`, at most 24h. Each retry adds the wait to the overdue time, so it roughly doubles: with 1h, the waits are 1h, 1h, 2h, 4h, 8h, 16h, then 24h each. A counter would be a second status field to reset.
  - A `Source` that is already long overdue at its first failure (controller down for days) waits the 24h cap at once. Accepted.
- **Attempt time is the finish time.** A wait counted from the start of a slow reconcile could be over before the run ends.
- **Plan first.** If the last run was a failed reconcile, the next one is `plan` even when the retry is already due.
- **Due retry delay.** `next` returns at least one second for the pending retry of a due reconcile, so it is never zero or negative. A reconcile that is not due (the interval was raised) or has no recorded attempt time gets no such delay, which would repeat on every run.
- **Missing `KnowledgeBase`.** That run cannot do anything, so it requeues at `requeueInterval`; the one second delay would loop.
- **`Reconciled` condition.** `Ready` and `lastError` are cleared by the next successful `plan`, so a separate condition carries the reconcile failure.

## Risks / Trade-offs

- [Helm does not upgrade CRDs] Without the new CRD the API server drops `lastReconcileAttemptTime`, so the retry has no backoff and `reconcile` and `plan` alternate every `requeueInterval` → the upgrade must apply the CRDs, as `docs/controller.md` says.
