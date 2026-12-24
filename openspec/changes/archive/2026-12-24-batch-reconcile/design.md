# Design

## Context

`reconcile` planned every stale page and `write` refused more than `maxPages` of them.

## Decisions

- Batches keep a position (last path handled), not only provenance: a dropped page keeps its `source_sha` and would be selected by every batch.
- Every batch runs at the first batch's commit, so the last one can move the cursor to it. Commits merged meanwhile are picked up by a `plan` run queued one second after the last batch.
- The limit lives in `reconcile.Deps`; the CLI sets none.
- Batch spacing is a constant of 5 minutes, at most 12 batches an hour per `Source`; a `spec.limits` field is the upgrade path.
- A partial batch looked at the paths from its start to its last planned page, so it replaces only those dropped entries.
- Any failed batch drops the progress: the retry at HEAD skips finished pages by provenance.

## Risks

- [The bot PR collects reconcile sections and cannot be repaired when it conflicts] -> issue 88, documented.
- [An older CRD prunes the progress] -> batches restart at the first page with no spacing; the cursor is not moved by a partial batch. Documented: apply the CRDs.
- [Deletion candidates are listed by the first batch only, and not in the PR if it changes no page] -> they are logged, and the next scheduled reconcile lists them again.
