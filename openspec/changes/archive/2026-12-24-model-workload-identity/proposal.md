# Proposal: model-workload-identity

## Why

The controller authenticates to a model endpoint with a long-lived API key read from a Secret. The Claude API also takes short-lived tokens through Workload Identity Federation, where a Kubernetes ServiceAccount token is exchanged for an access token and there is no key to store, rotate or leak ([issue 71](https://github.com/gjed/okf-operator/issues/71)).

## What Changes

- `KnowledgeBase` models take an optional `federation` block (rule, organization, service account, workspace, audience), mutually exclusive with `apiKeySecretRef` and only with a `baseURL` on `https://api.anthropic.com`.
- The controller requests a token of its own ServiceAccount from the TokenRequest API, exchanges it at `https://api.anthropic.com/v1/oauth/token`, caches the access token and uses it as the model bearer token.
- The chart gets `workloadIdentity.enabled`, off by default: a Role for `create` on the controller's own `serviceaccounts/token` and the environment variables that name the ServiceAccount.
- The CLI keeps key authentication only.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `model-client`: the bearer token may be a federated access token, asked for before every request, and is never logged.
- `controller`: the `federation` block, the exchange, its failures and the secrets that must not leak.
- `helm-chart`: the `workloadIdentity.enabled` value, the Role and the environment.

## Impact

`api/v1alpha1`, the CRDs, `internal/controller`, `internal/model`, a new `internal/wif`, the chart and `docs/controller.md`. No new dependency. Helm does not upgrade CRDs, so they must be applied by hand.
