# Design

## Context

The limit of an entry says which raise is worth a reconcile. A reconcile removes the entries of the pages it looked at before its own drops are added; every other run only adds and replaces entries.

## Goals / Non-Goals

**Goals:** a page dropped over a limit is retried by a reconcile once the limit is raised, whatever `plan` runs and repairs did to it in between.

**Non-Goals:** retrying pages that were only dropped for other reasons.

## Decisions

- **The limit outlives the reason.** The entry shows the latest reason and keeps the limit. Keeping the old reason instead would hide the newer problem.
- **Lowest, not latest.** A `plan` run can drop the page over the raised limit while the reconcile waits for its 5 minutes or its backoff. A reconcile builds another prompt, without the PR context, that may fit, so it stays due.
- **Only a reconcile replaces the limit.** It looked at the page under the current limit, so its own result decides from then on. This needs no new code: it already removes the entries it looked at.

## Risks / Trade-offs

- [A reconcile for a page that still cannot be written] → at most one per raise, because its result replaces the entry.
