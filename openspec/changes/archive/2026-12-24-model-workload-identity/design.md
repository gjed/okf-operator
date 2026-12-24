# Design: model-workload-identity

## Context

Every stage runs in the controller process, so one ServiceAccount, the controller's, is the workload identity. Sources run in parallel and a run can outlive an access token.

## Goals / Non-Goals

**Goals:** no stored model credential for the Claude API; unchanged behaviour for every `KnowledgeBase` without a `federation` block.

**Non-Goals:** federation in the CLI (`ANTHROPIC_IDENTITY_TOKEN_FILE`), other providers, one identity per namespace.

## Decisions

- **TokenRequest, not a projected volume.** The audience is per block, and Anthropic refuses a replayed `jti`, so every exchange needs a new token. controller-runtime's client creates the subresource; no new dependency.
- **The endpoint and the model host are fixed.** Anyone who can write a `KnowledgeBase` could otherwise have a token sent to their own server. The host is checked in CEL and again in the controller, which also covers an older CRD.
- **A cache per federation block, locked by a channel.** Parallel runs share one exchange and a waiting run still obeys its context. A token is refreshed 2 minutes before it expires, or at half its lifetime when that is shorter, so a 60 s token does not cause an exchange per request. When the refresh fails, the old token is served until 30 s before it expires; a token the model refuses with 401 or 403 is dropped.
- **The model client asks for the token before each request**, instead of holding one for the run.
- **Off by default in the chart.** The IDs are not secret, so the permission to mint tokens lets any `KnowledgeBase` author use every rule that trusts the ServiceAccount.

## Risks / Trade-offs

- [The identity is not limited to a namespace] → off by default, documented in `values.yaml` and the docs.
- [Cache entries of edited blocks stay until a restart] → a few small strings; marked `SIMPLIFIED` in the code.
- [No exchange with the real endpoint is tested] → the request follows the published reference; the authentication history of the Claude Console names any refusal.
