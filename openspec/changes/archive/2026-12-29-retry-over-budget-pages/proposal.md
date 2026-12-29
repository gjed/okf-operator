# Proposal

## Why

Raising `spec.limits.maxTokensPerPage` does not retry the pages dropped with `over_budget`: they wait for the next scheduled reconcile, a week by default, and nothing starts one earlier (issue #95). This is a fix to the controller of the v0.1 release.

## What Changes

- An `over_budget` entry of `status.droppedPages` records the token limit the page was over, as `maxTokensPerPage`.
- When the `KnowledgeBase`'s current limit is higher than a recorded one, the next run of the `Source` is a reconcile, whatever `reconcileInterval` says. The periodic requeue notices it, so this takes at most `requeueInterval`.
- That reconcile keeps the 5 minutes between reconcile runs, and a failed one backs off like any other.
- An entry without a recorded limit, from an older release or an older CRD, makes nothing due.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: "Source status", "Level-triggered runs", "Run order", "Failed reconcile backoff" and "Spaced reconcile batches".

## Impact

`internal/controller`, `api/v1alpha1/types.go`, the generated `Source` CRD (Helm does not upgrade it) and `docs/controller.md`. The write report, the CLI and the metrics do not change. A watch on `KnowledgeBase` and an annotation that asks for a reconcile are out of scope.
