# Proposal

## Why

A run fails when the knowledge repo moves while the model writes: `propose` accepts only a checkout of the current head. The finished pages are lost, and the controller waits `requeueInterval`, an hour by default, before it pays for them again (issue #101). It happens most when bot PRs merge automatically. This is a fix to `propose` and the controller of the v0.1 release.

## What Changes

- `propose` commits on the new head when no page of the plan and nothing under `.kb/` changed between the checkout commit and that head, whatever moved it: another merge, the merge of the source's own bot PR, or a push to it.
- Otherwise it fails before any write, as today.
- A bot PR that is merged after `propose` found it open no longer lets the cursor advance past pages that never reach the default branch.
- After a kept run that pushes nothing, the controller gates, reviews and approves nothing.
- After a run that could not keep its pages, the controller tries again after 30 seconds, doubling up to 1 hour.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `knowledge-proposal`: "Checkout at the expected head" and "Cursor advances last".
- `controller`: "Level-triggered runs", "Dismiss stale approvals" and "Repaired head is reviewed and approved again", plus the new "Retry after the knowledge repo moved" and "A run that lost its pages is a failed run".

## Impact

`internal/propose`, `internal/controller`, `README.md`, `docs/controller.md` and `docs/state.md`. The flags, exit codes and result JSON of `propose`, the CRDs and the metrics do not change. A bot PR repair that loses a race still fails and waits as today.
