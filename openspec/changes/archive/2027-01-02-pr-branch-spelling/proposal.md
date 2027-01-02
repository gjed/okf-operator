# Proposal

## Why

`propose` names the bot branch after the source repo as the routing map spells it, and the controller looks for the open bot PR under the spelling of the `Source`. GitHub repo names ignore case, branch names do not. With `Acme/API` in the `Source` and `acme/api` in the map, a run does not see its own open bot PR: it builds on the default branch and, when the PR changed a page of the run, fails at `propose` every time until someone merges or closes the PR. It also never repairs or rebuilds that PR, and never records it as declined.

This is a fix to the released controller, outside the phases of the plan.

## What Changes

- A run loads the routing map first and uses the map's spelling of the repo from then on.
- A run whose routing map does not load fails before it records declined ranges or repairs the bot PR. It still dismisses approvals of superseded heads.
- Branch names and the paths on `kb-state` stay as they are.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `controller`: the routing map is loaded at the start of a run, and the bot branch, the cursor and the declined file share its spelling of the repo.

## Impact

`internal/controller/runner.go` and the order of the steps in `docs/controller.md`.
