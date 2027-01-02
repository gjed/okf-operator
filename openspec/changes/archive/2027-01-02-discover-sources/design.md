# Design

## Context

Each installation token covers the repos of one run, and `mint` refuses an access without repos. The controller only reads its CRDs, apart from `sources/status`. A new `Source` sets its cursor and gets its first pages one `reconcileInterval` after its creation.

## Goals / Non-Goals

**Goals:** a failure never removes a `Source`; a reviewer is not flooded with first PRs; nothing changes for a `KnowledgeBase` without `spec.discovery`.

**Non-Goals:** reacting to GitHub webhooks for topic changes; changing `Source`s after their creation; following a renamed repo; a configurable limit; a metric.

## Decisions

- **A field of `KnowledgeBase` that creates `Source`s**, not a resource of its own or runs without `Source`s. Status, metrics and webhooks of a `Source` then work as they are.
- **A second reconciler, one run at a time.** It reads `Source`s uncached, because a run right after another must see what the first one created.
- **Read everything, then change.** Credentials, `Source`s, listing, routing map and open PRs come first. A failure in any of them ends the run before the first change. A change that fails ends the run too; the next one, 5 minutes later, starts from what is there.
- **The listing must add up.** It is complete only if every page was read and the distinct repos equal `total_count`. An answer without `total_count` is a failure, or an empty body would delete every created `Source`.
- **Whole-installation access is a separate constructor.** The field that asks for it is not exported, and `mint` sets the permissions itself, so no caller can widen that token or get it by leaving out the repos.
- **An owner reference marks a created `Source`.** Kubernetes then removes it with the `KnowledgeBase`, and removing the reference is a plain way to take the object over. A label would need its own cleanup. `controller` and `blockOwnerDeletion` stay unset, because the latter can need a permission on finalizers.
- **A created `Source` stays only under the name discovery gives it.** One that was edited to another repo or `KnowledgeBase`, or copied, is deleted and the right one created, so no repo gets two.
- **The name ends in a hash of the `KnowledgeBase` name and the repo.** The readable part is cut and loses dots, so it can't be unique.
- **The place is held until the first PR is closed**, not until the first reconcile. The flood to avoid is the one on reviewers. `status.onboardedTime` records the end once, so later update PRs take no place.
- **Open PRs are matched by head and base repo ID.** A fork can use the same branch name, and the full name changes when the knowledge repo is renamed.
- **A forbidden change names the chart value and keeps the API server's text.** A quota or an admission webhook answers 403 too.

## Risks / Trade-offs

- [Any admin of a repo the App is installed on can set a topic and so send its content to the model and into the knowledge repo] → documented; custom properties can be limited to organization owners.
- [A first reconcile that keeps failing holds its place] → on purpose: with the model endpoint down, all repos would otherwise open their PRs together later. The status names the repos.
- [A first PR merged and an update PR opened between two runs keep the place taken] → accepted; it is free once that PR is closed too.
- [A repo added and one removed while the pages are read can hide a third one with the numbers still adding up] → accepted; its `Source` comes back with the next run, and pages and cursor were never touched.
- [Removing `spec.discovery` deletes the created `Source`s] → documented; removing the owner reference first keeps one.

## Migration Plan

Apply the CRDs, upgrade with `discovery.enabled=true`, then add `spec.discovery`. An older `KnowledgeBase` CRD drops the block silently. To go back, remove `spec.discovery` and wait until the created `Source`s are gone, then downgrade.
