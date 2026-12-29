# Spec Delta

## MODIFIED Requirements

### Requirement: Structured logging

Every subcommand SHALL log to stderr. The global `--log-format` flag selects `text` (the default) or `json`, and `--log-level` selects `debug`, `info` (the default), `warn` or `error`. Command results go to stdout, never mixed with logs. Every line that `plan`, `reconcile`, `write`, `propose` or `review` logs about its source SHALL carry the source repository in the key `source`, exactly once.

#### Scenario: JSON logs

- **WHEN** a subcommand runs with `--log-format json`
- **THEN** every stderr line is a JSON object with at least `time`, `level` and `msg`

#### Scenario: Invalid log level

- **WHEN** the user passes `--log-level verbose`
- **THEN** the process reports the allowed values and exits 2

#### Scenario: Source of a stage line

- **WHEN** `write` runs with `--log-format json` on a plan whose `source` is `acme/api` and logs `page processed`
- **THEN** the line has the key `source` once, with the value `acme/api`
