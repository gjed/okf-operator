# Tasks

## 1. Controller

- [x] 1.1 Flag a `plan` stage failure that needs a reconcile in `RunError`; `go test ./internal/controller/` covers diverged, incomplete, behind and repair
- [x] 1.2 Decide the recovery run and its backoff in `mode`, `next` and `retryAt`; `go test ./internal/controller/` covers growth, cap, webhook, `0s`, restart and no spinning

## 2. Documentation

- [x] 2.1 Describe the recovery in `docs/controller.md` and `docs/state.md`; `pre-commit run --all-files` passes
