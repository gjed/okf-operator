# Proposal

## Why

Log lines that a pipeline stage writes inside the controller have the key `source` twice in the same JSON object, because both the run's logger and the stage add it ([#94](https://github.com/gjed/okf-operator/issues/94)). JSON parsers disagree on duplicate keys: most keep the last value, strict ones reject the line.

This is a fix to the released controller, outside the phases of the plan.

## What Changes

- The stages no longer add `source` to their log lines. Whoever builds the logger adds it, once.
- The controller already does. The commands `plan`, `reconcile`, `write`, `propose` and `review` now do too, so their lines that lacked `source`, such as `page processed` and `page reviewed`, get it.
- Messages, levels and the other keys stay as they are.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `cli`: the stage log lines of the five commands carry `source` once.
- `controller`: no log line of a run has a key twice.

## Impact

`internal/plan`, `internal/reconcile`, `internal/write`, `internal/propose`, `internal/review` and `internal/cli`. In the text format of the CLI, `source` now comes before the other keys of a line.
