# Tasks

## 1. Routing map

- [x] 1.1 Parse and validate `default`, sharing the rules with source entries; verify with `go test ./internal/routing/ -run TestParse`
- [x] 1.2 Fill in the default for a repo without an entry; verify with `go test ./internal/routing/ -run 'Default'`
- [x] 1.3 Document the key and add it to the example; verify with `pre-commit run --all-files` and `go test ./internal/routing/ -run TestExample`

## 2. Callers

- [x] 2.1 Plan a repo that only the default covers; verify with `go test ./internal/plan/ ./internal/reconcile/ -run Default`
- [x] 2.2 Accept such a plan in `gate` and refuse another bundle; verify with `go test ./internal/gate/ -run TestLoadPolicy`
