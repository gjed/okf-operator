# Design

## Context

A page records its sources in two keys. `source_paths` holds the paths of the last update. `routed_paths` holds the files the page reflects, but leaves out a file whose change was dropped, and is absent on older pages.

## Goals / Non-Goals

**Goals:** a deletion candidate has no recorded source left, and renaming any recorded path gives `rename`.

**Non-Goals:** which pages are planned, their evidence, `base`, `source_paths` and `routed_paths`, and what `write` stamps.

## Decisions

- Use the union, not `routed_paths` alone. A page updated after a dropped change can hold a file only in `source_paths`, and a page without `routed_paths` has nothing else.
- List the union under the candidate's `source_paths` instead of a new key. A person decides from that list whether the page can go, and an older `write` or `propose` rejects a plan with an unknown key.
- Cut the candidates in the PR body, not in the plan. A broadly routed page can record thousands of paths, and GitHub rejects a body over 65,536 characters after the branch was pushed. The log still names every candidate.

## Risks / Trade-offs

- A candidate's `source_paths` in the plan can now differ from the key of the same name in the page. The docs say so.
