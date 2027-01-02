# Design

## Context

`plan.Build` and `reconcile.Build` replace the repo name they are given with the one of its routing map entry, so the plan, the cursor and the branch `propose` pushes have the map's spelling. The CLI commands after them read the name from the plan. In the controller, the lookup of the open PR, the repair, the rebuild and the record of declined PRs run before there is a plan and used `spec.repository`. Discovery already looks the name up in the map.

## Goals / Non-Goals

**Goals:** one spelling per run, taken from the routing map.

**Non-Goals:** branches or cursors left behind when someone changes the spelling in the map itself.

## Decisions

- The run replaces its source name once, right after it loads the map, with the same `routing.Map` lookup that `plan`, `reconcile` and discovery use. Every later step reads that name.
- The map's spelling wins, not the `Source`'s or a lower-case form: existing branches and cursors have it.
- The map is loaded before the declined PRs are recorded, because that step needs the branch name too. The run reads the default branch head once, in the same step.
- A repo covered only by the map's `default` has no spelling in the map and keeps the one of the `Source`.

## Risks / Trade-offs

- With a broken routing map a run used to record declined ranges and update a PR that was behind before it failed. It now does neither until the map is fixed. Nothing is lost, because the next good run does both.
- Approvals of superseded heads cannot wait that long. When the map does not load, the run still looks up the bot PR, dismisses them and then fails. Only the `Source`'s spelling is known then, so a PR under another spelling in the map is not found, as before this change.
