# Proposal

## Why

[#59](https://github.com/gjed/okf-operator/issues/59) stopped the model client from sending `temperature`, because Claude 4.7 and later reject values below 1. On such endpoints `review` now samples at the endpoint default, so a re-run on the same PR head can flip a verdict. The gate requires a passing `review` rule, so on endpoints that do accept `temperature: 0` that determinism is worth keeping (raised in the review of [#70](https://github.com/gjed/okf-operator/pull/70)).

## What Changes

- `review` accepts `--review-temperature` or `OKF_REVIEW_TEMPERATURE`, a number of at least 0. It is sent to the reviewer endpoint only when set; the flag wins over the environment.
- The writer is unchanged and never sends `temperature`.
- The controller path is unchanged: it does not send `temperature` either. A `KnowledgeBase` field for it is not part of this change.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `model-client`: the reviewer may be given an optional temperature.

## Impact

- `internal/model` (optional `Temperature` on the client), `internal/cli/review.go` and tests.
- Docs: `README.md`.
- No change to `api/`, `deploy/`, the gate or the controller.
