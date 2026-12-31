# Spec Delta

## MODIFIED Requirements

### Requirement: Source not in routing map

When the source repo has no entry in the routing map and the map's default does not cover it, `plan` SHALL succeed with no pages and SHALL log that the source is not onboarded. A source that only the default covers SHALL be planned like one with an entry.

#### Scenario: Unknown source

- **WHEN** `plan` runs for a repo absent from `routing.yaml`, which has no default
- **THEN** it exits 0, the plan lists no pages, and the log carries `source not onboarded`

#### Scenario: Source covered by the default

- **WHEN** the default routes `README.md` to `repos/{repo}.md` with a type, `acme/web` has no entry, and its range changes `README.md`
- **THEN** the plan has the default's bundle and the page `repos/web.md`, with state `create` if it does not exist
