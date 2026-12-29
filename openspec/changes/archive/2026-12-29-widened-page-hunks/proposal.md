# Proposal

## Why

A `widened` page is sent every source file whole: the ones new to it and the ones that changed since its `source_sha`. A small change to a large file the page already covers can push it over `maxTokensPerPage`, and every later reconcile then drops it again (issue #93). This is a fix to `reconcile` and `write` of the v0.1 release.

## What Changes

- `reconcile` plans a `widened` page that also has changed files with evidence `hunks` from its `source_sha`, and lists the files to send whole in a new, optional `whole_paths` of the plan entry. A `widened` page without changed files keeps evidence `files` and its plan bytes.
- `write` sends the `whole_paths` whole and the patches of the other source paths. On such a page, a file whose patch is missing goes whole instead of dropping the page, and so does a file that is smaller than its patch.
- `write` refuses `whole_paths` that do not fit the page. A `write` older than the key refuses the plan.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `reconcile`: "Reconcile page entries" and "Widened routes".
- `page-write`: "Diff hunks per page", "Reconcile plan validation", "Whole-file evidence" and "Whole files are never partial".

## Impact

`internal/plan`, `internal/reconcile`, `internal/write`, `prompts/page.md`, `README.md`, `docs/reconcile.md` and `docs/write.md`. The plan stays at version 2. The repair of a conflicting bot PR plans its pages with the same code, so it changes too. `gate` and `review` refuse version 2 plans and do not change.
