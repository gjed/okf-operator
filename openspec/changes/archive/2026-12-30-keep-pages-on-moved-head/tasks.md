# Tasks

## 1. Keep the pages

- [x] 1.1 Compare the trees of the checkout commit and the target in `propose.Run` and commit on the target; verify with `go test ./internal/propose/ -run 'TestRunKeeps|TestRunRefuses|TestRunNothingToCommit|TestRunVerifies'`
- [x] 1.2 Keep the cursor when the PR is no longer open or the fast-forward is refused; verify with `go test ./internal/propose/ -run 'TestRunPRMergedBeforeEdit|TestRunRefusedFastForward'`
- [x] 1.3 Gate nothing after a kept run that pushed nothing; verify with `go test ./internal/controller/ -run TestRunnerGatesNothing`

## 2. Retry soon

- [x] 2.1 Mark the failure on `RunError` and back off from 30 seconds; verify with `go test ./internal/controller/ -run 'AfterTheHeadMoved'`

## 3. Integration

- [x] 3.1 Replay the issue with whole runs: an unrelated merge, the source's own PR, the same page and `.kb/`; verify with `go test ./internal/controller/ -run 'TestRunnerKeepsPages|TestRunnerRetriesSoon'`
- [x] 3.2 Update `README.md`, `docs/controller.md` and `docs/state.md`; verify with `pre-commit run --all-files`
