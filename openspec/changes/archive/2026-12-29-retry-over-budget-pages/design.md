# Design

## Context

`mode` picks the run mode and `next` the requeue delay, both from `Source` status, the only state that survives a restart. The controller passes the token limit to `write` itself, so it knows the limit of every drop without a change to the write report.

## Goals / Non-Goals

**Goals:** a raised limit is noticed by the periodic requeue; a reconcile that keeps failing never starves `plan`.

**Non-Goals:** waking `Source`s when a `KnowledgeBase` changes; a manual trigger.

## Decisions

- **Limit per entry, not per `Source`.** A `plan` run, a batch or a repair can drop pages under different limits, and an entry a run did not touch keeps its own.
- **No recorded limit makes nothing due.** An older `Source` CRD silently removes the field. If a missing limit counted as lower, such a `Source` would reconcile every `requeueInterval` for good. Entries from before the upgrade therefore wait for the schedule.
- **Due since `Reconciled` turned `False`.** No status field says when the limit was raised. The transition time of the `False` condition is when the first attempt failed, and it stays put while attempts keep failing, so the waits are those of a scheduled reconcile. A new status field for the time was rejected: it is one more thing to reset.
  - If an earlier reconcile had already failed, the raised limit follows that backoff instead of starting at once, and its waits start longer. Recovery has the same property with `Ready`.
- **Before the schedule.** While a raised limit asks for a reconcile, its backoff decides, also once the scheduled time passes. Otherwise the schedule would start the waits again at `requeueInterval`.
- **5 minutes also with a short `requeueInterval`.** The retry of a failed one is never earlier than `batchInterval` after it.
- **Met per page.** Batches replace the entries of their own part of the path order. If a later batch fails after the page was retried, no entry is left that asks for a reconcile, and the rest waits for the schedule.

## Risks / Trade-offs

- [Helm does not upgrade CRDs] Without the new CRD the field is removed and the behaviour is the old one → `docs/controller.md` and the release notes say to apply the CRDs.
- [One reconcile per raise] A page still over the new limit costs a reconcile run that looks at every page → it is recorded with the new limit, so the same limit is never tried twice before the schedule.
