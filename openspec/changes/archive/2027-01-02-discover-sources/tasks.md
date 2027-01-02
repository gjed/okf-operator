# Tasks

## 1. GitHub access

- [x] 1.1 Mint an installation-wide token with `metadata: read` only, on explicit request, for an organization or a user; verify with `go test ./internal/github/ -run Installation`
- [x] 1.2 List the repos of an installation and refuse an incomplete listing; verify with `go test ./internal/github/ -run InstallationRepos`

## 2. API

- [x] 2.1 Add `spec.discovery`, the `KnowledgeBase` status and `onboardedTime`, and regenerate; verify with `make generate` and `go test ./internal/controller/ -run TestDiscoveryAgainstAPIServer` under envtest

## 3. Controller

- [x] 3.1 Make the first reconcile of a created `Source` due at once; verify with `go test ./internal/controller/ -run 'Created|Reconcile'`
- [x] 3.2 Create and delete `Source`s from the listing, keep hand-written ones, report in the status; verify with `go test ./internal/controller/ -run TestDiscovery`
- [x] 3.3 Limit the onboarding `Source`s to 5; verify with `go test ./internal/controller/ -run TestDiscoveryLimit`
- [x] 3.4 Register the reconciler; verify with `go test ./internal/controller/ -run TestManager` under envtest
- [x] 3.5 Keep secrets out of status, events, logs and spans; verify with `go test ./internal/controller/ -run TestDiscoverySecretsNeverLeak`

## 4. Chart

- [x] 4.1 Add `discovery.enabled` and the `knowledgebases/status` rule, and check both renders in CI; verify with `helm lint --strict deploy/chart` and `helm template`

## 5. Docs

- [x] 5.1 Describe discovery, its status, its token and its limits, and add the sample block; verify with `pre-commit run --all-files`

## Workflow follow-up

- Archive the change in the same pull request.
