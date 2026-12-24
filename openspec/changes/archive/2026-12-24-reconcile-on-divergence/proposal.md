# Proposal

## Why

`plan` fails with "reconcile required" when the cursor diverged from the source history or the range cannot be listed in full, and the controller only repeats it until the scheduled reconcile is due: up to a week, and never with `reconcileInterval: 0s` (issue #76). The pages of that source are frozen meanwhile, although the error names the fix. This is a fix to the controller of the v0.1 release.

## What Changes

- A `plan` run that fails at the `plan` stage because the cursor diverged or the range is incomplete is followed by a `reconcile` run, without waiting for `reconcileInterval` or `requeueInterval`. A source HEAD behind the cursor does not count.
- `Ready` carries the reason `ReconcileRequired` instead of `PlanFailed` for such a failure.
- A failing recovery reconcile backs off like a failed scheduled one, counted from when `Ready` turned `False`.
- `reconcileInterval: 0s` disables scheduled reconciles and their retries, not this recovery.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: "Custom resources", "Source status", "Level-triggered runs", "Run order" and "Failed reconcile backoff".

## Impact

`internal/controller`, `docs/controller.md` and `docs/state.md`. The only API change is the description of `reconcileInterval`; no field changes.
