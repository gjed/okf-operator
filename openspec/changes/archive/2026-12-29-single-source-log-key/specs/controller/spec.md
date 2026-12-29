# Spec Delta

## MODIFIED Requirements

### Requirement: Controller telemetry

The controller SHALL emit `okf.controller.events.received`, `okf.controller.events.dropped` (by reason), `okf.controller.runs.queued`, `okf.controller.run.duration`, `okf.controller.run.failures` (by stage), `okf.controller.merge_to_pr`, `okf.controller.prs.approved` and `okf.controller.cursor.staleness`, and SHALL wrap each run in a `controller run` span. A log line of a run SHALL NOT have the same key twice in one object.

#### Scenario: Failed stage counted

- **WHEN** a run fails in `propose`
- **THEN** `okf.controller.run.failures` is incremented with stage `propose` and the `controller run` span has error status

#### Scenario: Stage line in a run

- **WHEN** a reconcile run logs `page planned` with `--log-format json`
- **THEN** the line has `source`, `knowledge_repo` and `mode` once each
