# Tasks

## 1. Omit temperature

- [x] 1.1 Remove `temperature` from the request in `internal/model/model.go`; verify with `go test ./internal/model/...` asserting the request body has no `temperature` key
- [x] 1.2 Verify `go test ./...` and `golangci-lint run` pass

## 2. Archive

- [x] 2.1 Validate and archive the change; verify with `openspec validate --all --strict`
