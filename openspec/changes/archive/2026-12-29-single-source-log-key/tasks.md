# Tasks

## 1. Implementation

- [x] 1.1 Remove `source` from the log lines of the stage packages and bind it in the CLI commands (`make build`, `go test ./internal/plan`)
- [x] 1.2 Test that no log line of a `plan` run with a review, a reconcile run and a bot PR repair has a key twice (`go test ./internal/controller`)
- [x] 1.3 Test that the stage lines of `plan`, `reconcile`, `write`, `propose` and `review` have `source` once (`go test ./internal/cli`)
