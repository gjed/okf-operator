# Tasks

## 1. Implementation

- [x] 1.1 Use the union of `source_paths` and `routed_paths` for deletion candidates and renames in `internal/reconcile`
- [x] 1.2 Test both cases of the issue, the listed paths, pages without `routed_paths` and a path only `source_paths` holds (`go test ./internal/reconcile`)
- [x] 1.3 Update `docs/reconcile.md`, `docs/write.md`, `README.md` and the comment on `DeletionCandidate` (`pre-commit run --all-files`)
- [x] 1.4 Limit the deletion candidates in the PR body, with a test (`go test ./internal/propose`)
