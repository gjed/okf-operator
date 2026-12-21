# Spec Delta

## MODIFIED Requirements

### Requirement: OpenAI-compatible endpoint

The model client SHALL call `POST <base-url>/chat/completions` with the configured model name, a system and a user message and `max_tokens`. It SHALL NOT send `temperature`. The base URL SHALL come from `--model-base-url` or `OKF_MODEL_BASE_URL` and the model name from `--model` or `OKF_MODEL`; both are required for `write`. The API key SHALL come only from `OKF_MODEL_API_KEY`; when set it is sent as `Authorization: Bearer`, when unset no `Authorization` header is sent.

#### Scenario: Local endpoint without a key

- **WHEN** `write` runs with `OKF_MODEL_BASE_URL=http://localhost:11434/v1`, `OKF_MODEL=m1` and no API key
- **THEN** requests go to `http://localhost:11434/v1/chat/completions` with no `Authorization` header

#### Scenario: No temperature in the request

- **WHEN** the client sends any request, including to endpoints that reject low temperatures (Claude 4.7 and later)
- **THEN** the JSON body has no `temperature` key

#### Scenario: Missing model configuration

- **WHEN** `write` runs without a model base URL
- **THEN** it exits 2 and the error names `--model-base-url` and `OKF_MODEL_BASE_URL`
