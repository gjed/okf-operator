# Proposal

## Why

Every source repo needs a hand-written `Source`, so onboarding a few dozen repos takes a lot of near-identical YAML. With the default routes of the previous change in place, the controller can find the repos itself. This is the second and last step of issue #96 and extends the controller of the v0.1 release.

## What Changes

- `KnowledgeBase` takes an optional `spec.discovery`: an owner, topics and custom property values. The controller lists the repos the writer App is installed on and creates a `Source` for each one that matches and that the routing map covers.
- A created `Source` whose repo no longer matches is deleted. Pages, cursor and an open bot PR stay. A failed or incomplete listing changes nothing.
- A hand-written `Source` for the same repo and `KnowledgeBase` wins.
- At most 5 created `Source`s are onboarding at a time, until their first PR is merged or closed.
- The first reconcile of a created `Source` is due at once. Hand-written ones keep their schedule.
- `KnowledgeBase` gets a status with the result of the last discovery.
- The chart value `discovery.enabled`, off by default, grants `create` and `delete` on `sources`. `knowledgebases/status` is always writable.
- The CRDs change, so they have to be applied by hand on an upgrade.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: "Custom resources", "Level-triggered runs", "Failed reconcile backoff" and "Secrets never leak" change; the requirements for discovery, created `Source`s, the onboarding limit and discovery telemetry are new.
- `github-access`: "Short-lived installation tokens" and "Controller credentials from Secrets" change; the complete installation listing is new.
- `helm-chart`: "Least-privilege RBAC" and "Chart CI" change; the optional discovery permission is new.

## Impact

`api/v1alpha1`, `internal/controller`, `internal/github`, the CRDs, the chart, its workflow and the docs. The CLI, the plan format and the routing map do not change. The writer App needs no new permission.
