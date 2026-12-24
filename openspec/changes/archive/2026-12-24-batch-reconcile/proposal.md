# Proposal

## Why

A reconcile that selects more than `maxPages` pages fails at `write` and backs off for good (issue 75). A backfill or a recovery of a large source never finishes.

## What Changes

- A controller reconcile over `maxPages` runs in batches of at most that many model pages, at one commit, at least 5 minutes apart.
- The cursor moves only with the last batch.
- A `plan` run over `maxPages` sets `Ready` to `ReconcileRequired`, which starts such a reconcile.
- `Source` status records the progress; partial plans carry `reconcile.pages_left`.

Out of scope: ending a `plan` range at an earlier commit, and repairing a bot PR with reconcile sections (issue 88).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: batches, their status, spacing and failure; `plan` over the page limit.
- `reconcile`: page limit, start position, `pages_left`.
- `knowledge-proposal`: a partial plan leaves the cursor.
- `source-cursor`: a diverged cursor is re-anchored by the last batch.

## Impact

`Source` CRD gains `status.reconcileProgress`; apply the CRDs after upgrading. CLI commands, flags and output are unchanged.
