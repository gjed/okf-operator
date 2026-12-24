# Design

## Context

`routed_paths` is the only per-file state a page carries. `reconcile` already plans a routed file that it does not list as `widened` and sends it whole, so leaving a file out is enough to get it shown again.

## Goals / Non-Goals

**Goals:** a change dropped by `write` stays visible to `reconcile` after any number of later updates.

**Non-Goals:** new state, plan or report keys, prompt changes, over-budget pages ([#74](https://github.com/gjed/okf-operator/issues/74)).

## Decisions

- Leave files out of `routed_paths` instead of sending the hunks of `source_sha..to`. `review` checks pages against the patches of the plan's range and would reject the older facts.
- Pages without `routed_paths` keep their unknown set, so the gap stays open for them. No cheap signal exists: any known set stamped on them would send every routed file again.
- A file removed or renamed away in the skipped range leaves `routed_paths` too. `widened` cannot show a deletion, so the page may keep describing it. A rename still sends the new file whole.
- A page answered `NO_CHANGE` in a version 1 run looks like a dropped one. A later update leaves out its files and the next `reconcile` costs one extra model call.
- A diverged compare, or one with 300 or more files, leaves out every listed file. A page ahead of `from` skipped nothing.
- Version 1 creates keep recording their `source_paths`, even when a dropped create came first: the page does not exist, so nothing tells the two apart without new state.
- Version 2 entries without `routed_paths` keep the old union: they carry no `changed_paths` to tell an added file from a modified one.

## Risks / Trade-offs

- A page untouched for a long time can have 300 or more files in `source_sha..from`. Its next update empties `routed_paths`, and the next `reconcile` sends all its files whole.
- A left-out file over 64 KiB makes `reconcile` drop the page with `file_unavailable` on every run, without a model call. Whole files over `--max-tokens-per-page` fail the run, as for any widened route.
