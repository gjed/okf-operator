# Tasks

## 1. write

- [x] 1.1 Add `whole_paths` to the plan entry and refuse a list that does not fit the page; verify with `go test -run TestDecodeReconcilePlan ./internal/write/`
- [x] 1.2 Send whole files and patches in one prompt, with the fallback for a missing patch; verify with `go test -run TestRunReconcileMixed ./internal/write/`

## 2. reconcile

- [x] 2.1 Plan changed files of a `widened` page as hunks and log it; verify with `go test -run TestWidened ./internal/reconcile/`

## 3. Docs

- [x] 3.1 Update `README.md`, `docs/reconcile.md` and `docs/write.md`; verify with `pre-commit run --all-files`
