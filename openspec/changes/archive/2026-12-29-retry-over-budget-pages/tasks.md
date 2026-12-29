# Tasks

## 1. Record the limit

- [x] 1.1 Add `maxTokensPerPage` to `DroppedPage` and run `make generate`; verify with `make build` and the envtest test that reads the field back from the API server
- [x] 1.2 Set it for `over_budget` drops of `write` and of a bot PR repair, and keep it in entries a run did not touch; verify with `go test ./internal/controller/ -run TestRunner`

## 2. Make a reconcile due

- [x] 2.1 Compare the recorded limits with the current one in `mode` and `next`, spaced and backed off; verify with `go test ./internal/controller/ -run 'Raised'`
- [x] 2.2 Update `docs/controller.md`; verify with `pre-commit run --all-files`

## 3. Integration

- [x] 3.1 Replay the issue (dropped under 16000, limit raised to 24000, page written by the next run); verify with `go test ./internal/controller/ -run TestRunnerRaisedLimitRetriesTheDroppedPage`
