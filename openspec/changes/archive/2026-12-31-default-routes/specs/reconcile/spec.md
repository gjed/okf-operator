# Spec Delta

## MODIFIED Requirements

### Requirement: One onboarded source per run

`reconcile` SHALL reconcile exactly one source per run. A source that has no entry in the routing map and that the map's default does not cover SHALL exit 1 without a plan.

#### Scenario: Source not onboarded

- **WHEN** `reconcile` runs for a repo absent from the routing map, which has no default
- **THEN** it exits 1 and prints no plan

#### Scenario: Source covered by the default

- **WHEN** the default routes `docs/**` to `repos/{repo}.md` with a type, and `reconcile` runs for `acme/api`, which has no entry, no page and a file under `docs/`
- **THEN** the plan has `repos/api.md` with state `create`
