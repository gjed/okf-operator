# controller spec delta

## MODIFIED Requirements

### Requirement: Custom resources

`KnowledgeBase` SHALL name the knowledge repo, the writer and review App Secrets, the writer and reviewer model endpoints and names, optional model API key Secrets or federation blocks and the webhook Secret. It MAY set `limits.maxPages` (default 10) and `limits.maxTokensPerPage` (default 16000), both at least 1: `write` SHALL get both and `review` the token limit. The controller SHALL apply the defaults itself to an object without them. `Source` SHALL name the source repo, a `KnowledgeBase` in its namespace, a requeue interval (default `1h`) and a reconcile interval (default `168h`, `0s` disables the schedule, not a reconcile that `plan` requires). Secrets SHALL be referenced by name only.

A model's `federation` block SHALL require `ruleID` and `organizationID`, MAY set `serviceAccountID` and `workspaceID`, and has an `audience` of at least one character, by default `https://api.anthropic.com`, which the controller SHALL also apply to an object stored without it. The CRD SHALL reject a model that sets both `federation` and `apiKeySecretRef`, and a `federation` block with a `baseURL` whose scheme and host are not `https` and `api.anthropic.com`.

#### Scenario: Defaults

- **WHEN** a `Source` is created without intervals
- **THEN** it is requeued hourly and reconciled weekly

#### Scenario: Default limits

- **WHEN** a `KnowledgeBase` has no `limits`
- **THEN** `write` runs with 10 pages and 16000 tokens per page, and `review` with 16000 tokens per page

#### Scenario: Limits set

- **WHEN** a `KnowledgeBase` sets `limits.maxTokensPerPage: 24000`
- **THEN** `write` and `review` run with 24000 tokens per page

#### Scenario: Foreign host with federation

- **WHEN** a `KnowledgeBase` sets `federation` and the `baseURL` `https://api.anthropic.com.example.org/v1`
- **THEN** the API server rejects it

#### Scenario: Both credentials

- **WHEN** a model sets `apiKeySecretRef` and `federation`
- **THEN** the API server rejects it

## ADDED Requirements

### Requirement: Workload identity federation

For a model with a `federation` block the controller SHALL request a new token of its own ServiceAccount from the TokenRequest API for every exchange, with the block's audience and `expirationSeconds` 3600, and SHALL exchange it at the constant `https://api.anthropic.com/v1/oauth/token` with `grant_type` `urn:ietf:params:oauth:grant-type:jwt-bearer`, `assertion`, `federation_rule_id`, `organization_id` and, only when set, `service_account_id` and `workspace_id`. It SHALL NOT follow a redirect or retry, and SHALL bound the reply size and the time. The access token SHALL be cached per federation block and replaced 120 seconds before it expires, or after half of a shorter lifetime; when that exchange fails, the cached token SHALL be used until 30 seconds before it expires, and a token the model endpoint answers with 401 or 403 SHALL NOT be used again. Concurrent runs SHALL share one exchange, and a waiting run SHALL stop when its context ends. The controller SHALL take its namespace and ServiceAccount name from `OKF_POD_NAMESPACE` and `OKF_SERVICE_ACCOUNT`.

The writer's exchange SHALL happen at the `credentials` stage and the reviewer's in `review`. A model SHALL NOT fall back to an API key or to the other model's credential. A run SHALL fail when a model sets both credentials, when its `baseURL` is not on `https://api.anthropic.com`, or when the controller does not know its ServiceAccount, and the last error SHALL name the two variables. The error of a 401 SHALL point to the authentication history of the Claude Console.

#### Scenario: Denied exchange

- **WHEN** the writer's exchange is refused with 401
- **THEN** `Ready` is `False` with the reason `CredentialsFailed`, no model is called and the error points to the authentication history

#### Scenario: Older CRD

- **WHEN** a stored model sets both `federation` and `apiKeySecretRef`
- **THEN** the run fails and neither credential is used

#### Scenario: Controller not set up

- **WHEN** a model has a `federation` block and `OKF_SERVICE_ACCOUNT` is unset
- **THEN** the run fails naming `OKF_POD_NAMESPACE` and `OKF_SERVICE_ACCOUNT`

#### Scenario: Tokens never leak

- **WHEN** the exchange or the model endpoint echoes the request in an error
- **THEN** neither the ServiceAccount token nor the access token appears in logs, events, status or spans, also in a run that uses a cached access token
