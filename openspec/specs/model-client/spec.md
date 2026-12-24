# model-client Specification

## Purpose

Defines how `okf-operator` calls a language model: one OpenAI-compatible chat completions endpoint, configured at run time, that receives text and returns text and never sees GitHub credentials.

## Requirements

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

### Requirement: Text in, text out

The client SHALL return only the reply text, the finish reason and the token usage. It SHALL NOT execute tools or function calls, and SHALL NOT receive or send GitHub credentials.

#### Scenario: No GitHub token reaches the model endpoint

- **WHEN** `write` runs with `GITHUB_TOKEN` set
- **THEN** no request to the model endpoint carries the token in a header or in the body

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

### Requirement: Separate reviewer model

`review` SHALL use the same client with its own configuration: the base URL from `--review-model-base-url` or `OKF_REVIEW_MODEL_BASE_URL`, the model name from `--review-model` or `OKF_REVIEW_MODEL`, both required, and the API key only from `OKF_REVIEW_MODEL_API_KEY`. `review` SHALL NOT fall back to `OKF_MODEL_BASE_URL`, `OKF_MODEL` or `OKF_MODEL_API_KEY`, and `write` SHALL NOT read the reviewer settings.

#### Scenario: Writer settings only

- **WHEN** `review` runs with `OKF_MODEL_BASE_URL` and `OKF_MODEL` set but no reviewer settings
- **THEN** it exits 2 and the error names `--review-model-base-url` and `OKF_REVIEW_MODEL_BASE_URL`

#### Scenario: Reviewer key sent to the reviewer only

- **WHEN** `review` runs with `OKF_REVIEW_MODEL_API_KEY` and `OKF_MODEL_API_KEY` set to different values
- **THEN** reviewer requests carry `Authorization: Bearer` with the reviewer key and never the writer key

### Requirement: Optional reviewer temperature

`review` SHALL send `temperature` to the reviewer endpoint only when `--review-temperature` or `OKF_REVIEW_TEMPERATURE` is set; the flag wins. The value SHALL be a number of at least 0, otherwise `review` exits 2 naming `--review-temperature`. `write` SHALL NOT send `temperature`.

#### Scenario: Unset

- **WHEN** `review` runs without a reviewer temperature
- **THEN** the request body has no `temperature` key

#### Scenario: Set to zero

- **WHEN** `review` runs with `--review-temperature 0`
- **THEN** the request body has `"temperature": 0`

#### Scenario: Flag over environment

- **WHEN** `OKF_REVIEW_TEMPERATURE=0.5` and `--review-temperature 0.2`
- **THEN** the request body has `"temperature": 0.2`

#### Scenario: Invalid value

- **WHEN** `review` runs with `--review-temperature warm`
- **THEN** it exits 2 and the error names `--review-temperature`
