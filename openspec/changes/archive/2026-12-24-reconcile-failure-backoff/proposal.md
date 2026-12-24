# Proposal

## Why

A reconcile run is due whenever `reconcileInterval` has passed since the last successful one. A reconcile that always fails therefore stays due, so every later run is a reconcile and `plan` never runs again: merged source changes stop reaching the knowledge repo (issue #73). This is a fix to the controller of the v0.1 release.

## What Changes

- After a failed reconcile run, the next run of that `Source` is a `plan` run.
- The reconcile is retried after a backoff derived from status: as long as it was overdue when it failed, at least `requeueInterval`, at most 24h.
- `Source` status gains `lastReconcileAttemptTime` and a `Reconciled` condition that stays `False` across `plan` runs until a reconcile succeeds.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: "Source status", "Level-triggered runs" and "Run order".

## Impact

`internal/controller/reconciler.go`, `api/v1alpha1/types.go`, the generated `Source` CRD (Helm installs do not upgrade it) and `docs/controller.md`.
