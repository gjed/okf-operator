# Proposal

## Why

The controller repairs a bot PR only when GitHub reports it as `behind` or `dirty`. Nobody can ask for a rebuild after a change under `.kb/`, after a page came out wrong or to drop commits pushed to the bot branch (issue #98). Closing the PR records its ranges as declined, and the pages then wait for the next reconcile, a week by default. This extends the bot PR repair of the v0.1 release.

## What Changes

- The description of a bot PR the controller writes holds a checkbox. Ticking it rebuilds every page of the PR on the default branch head and drops everything else the branch changed.
- The webhook receiver queues the `Source` of a bot PR whose box a person ticked. Without that event the next run finds the box.
- The box is unticked before the first model call, so one tick causes one rebuild. A failed rebuild writes its reason in the description.
- The new head is reviewed like a repaired one, unless a page keeps the version of the old head: such a PR goes to a person.
- A caller of `reconcile` in the controller can have current pages planned as well.
- A description with CRLF line endings no longer hides the PR's source range (issue #107).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: "Webhook receiver", "Enqueued events", "Run order", "Bot PR repair", "Repaired head is reviewed and approved again" and "Other heads are not reviewed again".
- `knowledge-proposal`: "PR body", "Regeneration refusals" and "Repair telemetry", plus the new "Rebuild box", "Rebuild on request", "Rebuild commit", "Rebuild note", "Pages of a rebuild", "Pages a rebuild does not write" and "Failed rebuild".
- `reconcile`: "Current pages are left out".

## Impact

`internal/propose`, `internal/reconcile`, `internal/controller`, the docs and the dashboard. The CLI, its PR bodies, the CRDs, the App permissions and the webhook events do not change. `okf.propose.repair` gains the value `rebuild`.
