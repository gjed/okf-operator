# Tasks

## 1. Optional reviewer temperature

- [x] 1.1 Add an optional `Temperature` to the model client and `--review-temperature` / `OKF_REVIEW_TEMPERATURE` to `review`; verify with `go test ./internal/model ./internal/cli` covering unset sending no `temperature`, flag, environment, the flag winning, and a negative or non-numeric value exiting 2

## 2. Docs and archive

- [x] 2.1 Document the flag in `README.md`; verify the markdown lint passes
- [x] 2.2 Validate and archive the change; verify with `openspec validate --all --strict`
