# Proposal

## Why

One page over the token budget fails the whole `write` run before any model call, so the cursor stays put and every other page of the source is blocked with it (issue #74). The controller hardcodes both limits, so an operator cannot raise them without a new build. This is a fix to the controller and `write` of the v0.1 release.

## What Changes

- **BREAKING**: `write` drops a page over `--max-tokens-per-page` with reason `over_budget` and processes the rest, and exits 0 where it used to exit 1. More than `--max-pages` pages still fails.
- A `KnowledgeBase` takes an optional `spec.limits` with `maxPages` and `maxTokensPerPage`, for `write` and `review`.
- A `Source` lists the dropped pages and their reasons in `status.droppedPages`, and the run's event names them.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `page-write`: "Hard budget".
- `controller`: "Custom resources" and "Source status".

## Impact

`internal/write`, `internal/controller`, `api/v1alpha1` and the two CRDs, `README.md`, `docs/write.md`, `docs/reconcile.md` and `docs/controller.md`. The write report and plan versions do not change.
