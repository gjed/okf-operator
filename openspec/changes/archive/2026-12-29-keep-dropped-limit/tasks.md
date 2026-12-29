# Tasks

## 1. Keep the limit

- [x] 1.1 Keep the lowest recorded limit when an entry is replaced, and compare it whatever the reason; verify with `go test ./internal/controller/ -run Raised`
- [x] 1.2 Update the field description and run `make generate`; verify with `git diff --exit-code` after a second `make generate`
- [x] 1.3 Update `docs/controller.md`; verify with `pre-commit run --all-files`
