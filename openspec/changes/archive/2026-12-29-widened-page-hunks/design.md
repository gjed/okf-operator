# Design

## Context

A version 2 plan entry has one evidence for all source paths of its page, and `write` builds a prompt from patches or from whole files. `selectPage` already knows which routed paths are new to a `widened` page and which only changed. `DecodePlan` refuses unknown keys and unknown evidence.

## Goals / Non-Goals

**Goals:** a `widened` page costs the size of its new files plus, for each changed one, its patch or its content, whichever is smaller; no page that is written today is dropped because a patch is missing or large.

**Non-Goals:** `backfill` and `stale` pages, version 1 plans, and `gate` and `review`, which leave every reconcile PR to a human.

## Decisions

- The entry keeps evidence `hunks` with its `base` and gains `whole_paths`, the source paths that go whole. The rules for `hunks` and `base` then apply as they are. A third evidence kind would need the same list as well, so it would only add a name.
- A page whose source paths are all new keeps evidence `files`, so there is one form per case and `whole_paths` covering every source path is refused.
- A new path goes whole even when it changed since `source_sha`: the page never saw the content the patch starts from.
- On a page with `whole_paths` a missing patch makes the file go whole, as it does today. An empty patch counts as missing there: the compare API reports an added binary file with no patch and 0 changes, which would otherwise reach the model as an empty diff and be recorded as covered. Pages without `whole_paths` keep `patch_unavailable`.
- On a page with `whole_paths` a changed file whose patch is larger than the file goes whole. A rewritten file has a patch of about twice its size, which would drop a page that fits with whole files.
- `write` makes the compare calls first, then reads all source files of the pages with whole files in one `Files` call. It needs the size of a changed file to compare it with its patch, and it read these files before this change too.
- `prompts/page.md` tells the model to check the page against all of a whole file, but only when a prompt holds both kinds. Without it, the rule in `prompts/system.md` to change only what the source changes require could make the model skip a file that is not a diff. `prompts/system.md` stays as it is, because it is part of every other page's prompt and token estimate.

## Risks / Trade-offs

- [An older `write` or `propose` cannot read a plan with `whole_paths`] → it fails on the unknown key before any model call; use one version for all steps.
- [`write` makes a compare call for a `widened` page, which it did not before] → one per distinct base, shared with the `stale` pages of that base.
- [The note in `prompts/page.md` adds about 60 tokens to a prompt with both kinds] → a page within that distance of the limit can go over it when its patches save less than the note costs; accepted, because the note keeps the model from skipping a new file.
