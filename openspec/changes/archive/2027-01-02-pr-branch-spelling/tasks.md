# Tasks

## 1. Implementation

- [x] 1.1 Test that a run finds, repairs and records as declined a bot PR whose branch is spelled as in the routing map and not as in the `Source` (`go test ./internal/controller`)
- [x] 1.2 Load the routing map at the start of a run and use its spelling of the repo (`go test ./internal/controller`)
- [x] 1.3 Test that a run whose routing map does not parse only dismisses approvals of superseded heads (`go test ./internal/controller`)
- [x] 1.4 Update the order of the steps in `docs/controller.md` (`pre-commit run --all-files`)
