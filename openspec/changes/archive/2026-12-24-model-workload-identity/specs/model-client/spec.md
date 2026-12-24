# model-client spec delta

## MODIFIED Requirements

### Requirement: OpenAI-compatible endpoint

The model client SHALL call `POST <base-url>/chat/completions` with the configured model name, a system and a user message and `max_tokens`. It SHALL NOT send `temperature`. In the CLI the base URL SHALL come from `--model-base-url` or `OKF_MODEL_BASE_URL` and the model name from `--model` or `OKF_MODEL`; both are required for `write`. In the CLI the API key SHALL come only from `OKF_MODEL_API_KEY`. The controller takes them from the `KnowledgeBase`. An API key, or in the controller a federated access token, is sent as `Authorization: Bearer`; with neither, no `Authorization` header is sent. A federated access token SHALL be asked for before every request.

#### Scenario: Local endpoint without a key

- **WHEN** `write` runs with `OKF_MODEL_BASE_URL=http://localhost:11434/v1`, `OKF_MODEL=m1` and no API key
- **THEN** requests go to `http://localhost:11434/v1/chat/completions` with no `Authorization` header

#### Scenario: No temperature in the request

- **WHEN** the client sends any request, including to endpoints that reject low temperatures (Claude 4.7 and later)
- **THEN** the JSON body has no `temperature` key

#### Scenario: Missing model configuration

- **WHEN** `write` runs without a model base URL
- **THEN** it exits 2 and the error names `--model-base-url` and `OKF_MODEL_BASE_URL`

#### Scenario: Token refreshed during a run

- **WHEN** the access token of a federated model is replaced between two requests of one run
- **THEN** the second request carries the new token

### Requirement: Model API key never logged

The model API keys (`OKF_MODEL_API_KEY`, `OKF_REVIEW_MODEL_API_KEY` and those of a `KnowledgeBase`) and federated access tokens SHALL never appear in logs, span attributes, error messages, the write report or the review result, at any log level, including when the endpoint returns an error that echoes the request.

#### Scenario: Endpoint error echoes the key

- **WHEN** the model endpoint replies 401 with a body containing the API key, with `--log-level debug`
- **THEN** stderr, the recorded spans and stdout contain no occurrence of the key

#### Scenario: Reviewer endpoint echoes the key

- **WHEN** `review` runs in App mode with `--log-level debug` and the reviewer endpoint replies 401 with a body containing the reviewer key
- **THEN** stderr, the recorded spans and stdout contain no occurrence of the reviewer key or of any GitHub token

#### Scenario: Reviewer reply quotes the key

- **WHEN** the reviewer endpoint replies 200 with an unsupported sentence containing the reviewer key
- **THEN** the review result shows the sentence with the key replaced by `[REDACTED]`

#### Scenario: Endpoint error echoes an access token

- **WHEN** the model endpoint replies 401 with a body containing the access token
- **THEN** the error holds `[REDACTED]` in its place
