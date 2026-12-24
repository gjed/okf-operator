# Proposal

## Why

When `write` drops a page, the cursor still passes the range. A later `plan` run that updates the page stamps `source_sha` at its own end and keeps the dropped file in `routed_paths`, so `reconcile` finds the page current and the dropped change is never shown to the model ([#83](https://github.com/gjed/okf-operator/issues/83)).

## What Changes

- A version 1 `write` leaves out of `routed_paths` the files that changed between the page's `source_sha` and the plan's `from`. It costs one compare call per distinct older `source_sha`.
- A file that `routed_paths` does not list enters it through a patch only when the patch holds the whole file: the file was added, or renamed from a listed file.
- `reconcile` plans a page with a changed file that `routed_paths` does not list as `widened`, with whole files, instead of `stale` with hunks.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `page-write`: which `routed_paths` a version 1 run stamps.
- `reconcile`: which pages are planned as `widened`.
- `provenance`: what `routed_paths` promises.

## Impact

`internal/write`, `internal/reconcile`, `internal/plan`, `docs/write.md`, `docs/reconcile.md`. The plan and report JSON and the prompts do not change.
