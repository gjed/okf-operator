# Design

## Context

`prepare` in `internal/write` renders every first prompt before any model call and already drops pages there. `fetchGaps` and the main loop skip a page whose result is set, and `propose` does not look at drop reasons, so a new reason needs no report version.

## Goals / Non-Goals

**Goals:** an over-budget page costs one stale page; both limits are set on the `KnowledgeBase`; drops stay visible after the bot PR is merged or when there is none.

**Non-Goals:** splitting a run over `maxPages` (issue #75); sending whole files only for the new paths of a `widened` page, which needs two kinds of evidence per page in the version 2 plan.

## Decisions

- One `maxTokensPerPage` for `write` and `review`. The review prompt holds the page before and after plus the hunks, so raising the limit for `write` alone would move the failure to `review`.
- The defaults are applied in Go as well as in the CRD: Helm does not upgrade CRDs.
- `status.droppedPages` is a list keyed by path, covering every drop reason. A successful reconcile replaces it, because it looks at every routed page. A `plan` run only adds and updates: it sees only its range, and a later update of a dropped page leaves the dropped files out of `routed_paths`.
- Drops of a bot PR regeneration are recorded too, once the repair pushed: the page keeps the default branch's version and the cursor is already past the range.
- Drops are recorded only once `propose` succeeded, else the next run plans the same pages again. A later failure still records them.
- The event names at most five pages, because an event note is limited to 1 kB.

## Risks / Trade-offs

- [A dropped page's range is passed by the cursor] → its `source_sha` does not move, so a reconcile plans it again.
- [`reconcileInterval: 0s` never clears the list] → documented.
- [An old CRD prunes `status.droppedPages`] → drops stay in the log, the event and the PR body; apply the CRDs after upgrading.
