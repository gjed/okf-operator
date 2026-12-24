# Proposal

## Why

A conflicting bot PR whose source range is unknown or over a limit fails every run at the stage `repair` until a human resolves or closes it ([issue 88](https://github.com/gjed/okf-operator/issues/88)). Reconcile batches and pages that change nothing make such PRs ordinary. This is a fix to the released controller.

## What Changes

- A repair whose range cannot be used regenerates the conflicting pages from their own provenance at the end commit of the PR's last range.
- A repair over the page limit regenerates the first `maxPages` pages and records the rest in `status.droppedPages` as `over_page_limit`.
- A dirty PR without a conflicting page needs no range.
- A PR repaired from provenance goes to a human.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `knowledge-proposal`: how a conflicting PR is regenerated and when the repair refuses.
- `controller`: status, review and approval after a repair.

## Impact

`internal/propose`, `internal/reconcile`, `internal/controller`, the `DroppedPage.Reason` description in the CRD, `docs/state.md` and `docs/controller.md`. No new dependency or permission.
