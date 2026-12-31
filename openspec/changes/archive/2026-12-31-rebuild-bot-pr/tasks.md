# Tasks

## 1. Description

- [x] 1.1 Convert CRLF where the PR is read; verify with `go test ./internal/propose/ -run TestRepairReadsACRLFBody`
- [x] 1.2 Write, keep, read and untick the box; verify with `go test ./internal/propose/ -run 'TestBox|TestRunBox'`

## 2. Rebuild

- [x] 2.1 Plan current pages on request; verify with `go test ./internal/reconcile/ -run TestOnly`
- [x] 2.2 Rebuild all pages through `propose.Repair`; verify with `go test ./internal/propose/ -run TestRebuild`
- [x] 2.3 Rebuild in the run when the box is ticked; verify with `go test ./internal/controller/ -run TestRunnerRebuild`
- [x] 2.4 Queue the `Source` of a ticked PR; verify with `go test ./internal/controller/ -run TestWebhook`

## 3. Integration

- [x] 3.1 One tick causes one rebuild over two whole runs; verify with `go test ./internal/controller/ -run TestRunnerRebuildsAPlanPR`
- [x] 3.2 Update the docs and the dashboard; verify with `pre-commit run --all-files`
