# Tasks

## 1. write

- [x] 1.1 Drop an over-budget page with `over_budget` and log it; verify with `go test ./internal/write/`

## 2. Controller

- [x] 2.1 Add `spec.limits` and pass it to `write` and `review`; verify with `make generate` and `go test ./internal/controller/`
- [x] 2.2 Add `status.droppedPages` and name the drops in the event; verify with `go test ./internal/controller/`

## 3. Docs

- [x] 3.1 Update `README.md` and `docs/`; verify with `pre-commit run --all-files`
