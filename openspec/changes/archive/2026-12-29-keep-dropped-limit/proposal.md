# Proposal

## Why

Raising `spec.limits.maxTokensPerPage` starts a reconcile for pages dropped over a lower limit, but only while the `over_budget` entry is untouched. A `plan` run or a bot PR repair that drops the same page again replaces the entry and loses its limit, so the page waits for the next scheduled reconcile, or for good with `reconcileInterval: 0s`. This is a fix to the controller of the v0.1 release, a follow-up to issue #95.

## What Changes

- An entry of `status.droppedPages` that a `plan` run or a repair replaces keeps the lowest token limit recorded for the page.
- Any entry with a recorded limit lower than the current one makes a reconcile due, whatever its reason. Pages never dropped with `over_budget` have no limit and still make nothing due.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: "Source status" and "Run order".

## Impact

`internal/controller/reconciler.go`, the description of a field in `api/v1alpha1/types.go` and the generated `Source` CRD, and `docs/controller.md`. No field is added.
