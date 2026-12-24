# Tasks

## 1. Implementation

- [x] 1.1 Add `lastReconcileAttemptTime` and the `Reconciled` condition type, run `make generate`; verify with `make build`
- [x] 1.2 Pick `plan` after a failed reconcile and back off the retry in `mode` and `next`; verify with `go test ./internal/controller/`

## 2. Docs

- [x] 2.1 Update `docs/controller.md`; verify with `pre-commit run --all-files`
