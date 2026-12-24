# Design

## Context

`run.fail` flattens a stage error into a redacted `RunError.Msg`, so the reconciler cannot tell a failure that only `reconcile` can fix from any other. `mode`, `next` and `retryAt` decide what runs and when, from status only.

## Goals / Non-Goals

**Goals:** recover a diverged or incomplete cursor without a human, with bounded model spend when recovery fails.

**Non-Goals:** making a reconcile of more than 10 pages or of an oversized page succeed (issues #75 and #74); reviewing or approving recovery PRs.

## Decisions

- **A flag on `RunError`, not a wrapped error.** The original error is not redacted and must not reach logs, events, status or spans. Only the `plan` stage sets it: `repair` also plans, but a reconcile goes through the same repair first and would fail there too.
- **`ErrBehind` does not count.** `reconcile.Build` refuses a cursor ahead of HEAD with `ErrRollback`.
- **The next run, not the same one.** Each run keeps one mode in status, metrics and events.
- **The decision is the `Ready` reason `ReconcileRequired`.** It survives a restart without a new status field, so without a CRD upgrade.
- **The backoff counts from `Ready`'s `LastTransitionTime`**, set from the controller clock. It stays put while runs keep failing, so `retryAt` with that time as the due time gives the same growth, floor and cap as a scheduled reconcile. A first recovery, with no attempt since then, runs at once.
- **While `Ready` says `ReconcileRequired`, recovery alone decides**, even when a scheduled reconcile is also due; otherwise the schedule would restart the backoff growth.
- **`reconcileInterval: 0s` does not disable recovery.** It turns off the schedule; recovery is the only way out of a diverged cursor.

## Risks / Trade-offs

- [`Ready` was already `False` for another reason when the divergence appeared] → the recovery wait counts from that earlier time, so it can start longer, up to 24h per wait; a first recovery still runs at once if no reconcile was attempted since.
- [An old CRD drops `lastReconcileAttemptTime`] → a failing recovery alternates with `plan` at `requeueInterval` without growth, as failed scheduled reconciles already do.
