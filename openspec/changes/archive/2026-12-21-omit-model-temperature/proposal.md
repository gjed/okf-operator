# Proposal

## Why

The model client always sends `"temperature": 0` ([#59](https://github.com/gjed/okf-operator/issues/59)). The Anthropic OpenAI-compatible endpoint (`https://api.anthropic.com/v1/`) answers HTTP 400 for any temperature below 1 on Claude 4.7 and later, including `claude-haiku-5-5`, so every `write` and `review` call fails against it. The operator is meant to run on Claude Haiku 5.5 in the homelab cluster ([gjed/homelab-flux#7](https://github.com/gjed/homelab-flux/issues/7)).

## What Changes

- The model client omits `temperature` from the request body, so each endpoint uses its own default. No flag, environment variable or `KnowledgeBase` field is added.
- The `model-client` requirement for the request body no longer lists `temperature: 0`.
- A reply cut off at the token limit already fails the attempt with "the reply was cut off at the token limit" in `write` and counts as unparseable in `review`, so a `finish_reason: length` caused by thinking tokens is not mistaken for a complete page. No change there.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `model-client`: requests no longer carry `temperature`.

## Impact

- `internal/model` and its test.
- No change to `api/`, `deploy/`, the CLI or the controller.
- Output is no longer pinned to temperature 0 on endpoints whose default is higher. The writer already validates and retries every reply, and the reviewer is advisory behind deterministic gates, so this is accepted.
