# controller Specification

## Purpose

Defines `okf-operator controller`: the Kubernetes operator that runs the pipeline for `KnowledgeBase` and `Source` resources, woken by GitHub webhooks and a periodic requeue.

## Requirements

### Requirement: Controller subcommand

`okf-operator controller` SHALL run a controller-runtime manager that reconciles `Source` objects of group `okf.dev`, version `v1alpha1`. It SHALL serve health probes and the webhook receiver, and SHALL use leader election unless `--leader-elect=false` is passed. It SHALL never shell out to run a pipeline stage.

#### Scenario: Subcommand registered

- **WHEN** the user runs `okf-operator help`
- **THEN** `controller` is listed with a one-line description

#### Scenario: Bad flag

- **WHEN** the user runs `okf-operator controller --frobnicate`
- **THEN** the error and the controller flags go to stderr and the process exits 2

### Requirement: Custom resources

`KnowledgeBase` SHALL name the knowledge repo, the writer and review App Secrets, the writer and reviewer model endpoints and names, optional model API key Secrets or federation blocks and the webhook Secret. It MAY set `limits.maxPages` (default 10) and `limits.maxTokensPerPage` (default 16000), both at least 1: `write` SHALL get both and `review` the token limit. The controller SHALL apply the defaults itself to an object without them. `Source` SHALL name the source repo, a `KnowledgeBase` in its namespace, a requeue interval (default `1h`) and a reconcile interval (default `168h`, `0s` disables the schedule, not a reconcile that `plan` requires nor the first one of a `Source` that discovery created). Secrets SHALL be referenced by name only. `KnowledgeBase` MAY set `discovery`, see "Discovery settings", and SHALL have a status subresource.

A model's `federation` block SHALL require `ruleID` and `organizationID`, MAY set `serviceAccountID` and `workspaceID`, and has an `audience` of at least one character, by default `https://api.anthropic.com`, which the controller SHALL also apply to an object stored without it. The CRD SHALL reject a model that sets both `federation` and `apiKeySecretRef`, and a `federation` block with a `baseURL` whose scheme and host are not `https` and `api.anthropic.com`.

#### Scenario: Defaults

- **WHEN** a `Source` is created without intervals
- **THEN** it is requeued hourly and reconciled weekly

#### Scenario: Default limits

- **WHEN** a `KnowledgeBase` has no `limits`
- **THEN** `write` runs with 10 pages and 16000 tokens per page, and `review` with 16000 tokens per page

#### Scenario: Limits set

- **WHEN** a `KnowledgeBase` sets `limits.maxTokensPerPage: 24000`
- **THEN** `write` and `review` run with 24000 tokens per page

#### Scenario: Foreign host with federation

- **WHEN** a `KnowledgeBase` sets `federation` and the `baseURL` `https://api.anthropic.com.example.org/v1`
- **THEN** the API server rejects it

#### Scenario: Both credentials

- **WHEN** a model sets `apiKeySecretRef` and `federation`
- **THEN** the API server rejects it

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time, the last reconcile attempt time, the progress of a reconcile that runs in batches and the dropped pages. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. A `plan` run that fails at the `plan` stage because only a reconcile can continue (the cursor diverged, or the range is incomplete; not a source HEAD behind the cursor), or at `write` because it has more `update` and `create` pages than `maxPages`, SHALL give `Ready` the reason `ReconcileRequired`. `Ready`'s transition time SHALL come from the controller clock. The controller SHALL never read the cursor from status.

The dropped pages SHALL be a list of page path and drop reason, keyed by path, of every reason. An entry with the reason `over_budget` SHALL also hold the token limit the page was over, whether `write` or a bot PR regeneration dropped it, and SHALL keep it while no run replaces the entry. An entry that a `plan` run or a regeneration replaces, whatever the new reason, SHALL keep the lowest limit recorded for the page; only the result of a reconcile that looked at the page SHALL replace that limit. A run SHALL record its drops once `propose` succeeded, even when a later stage fails, and SHALL leave the list as it is otherwise. A reconcile run or batch whose `propose` succeeded SHALL replace, with its drops, the entries of the pages in the part of the path order it looked at; a `plan` run SHALL only add and update entries. The drops of a bot PR regeneration, and the pages it left out over the page limit with the reason `over_page_limit`, SHALL be added once the repair pushed, unless a reconcile of the same run looks at their page. The run's event SHALL name the pages the run dropped. Drops alone SHALL NOT make `Ready` `False`.

#### Scenario: Successful run status

- **WHEN** a run of a `Source` succeeds and `propose` opened PR 12
- **THEN** its `Ready` condition is `True`, `lastPR.number` is 12, `lastCursor` is the commit `propose` moved the cursor to, and `lastError` is empty

#### Scenario: Failed run status

- **WHEN** a run fails in `write`
- **THEN** `Ready` is `False` with reason `WriteFailed`, `lastError` holds the redacted error, a Warning event is recorded, and the cursor on `kb-state` is unchanged

#### Scenario: Failed reconcile stays visible

- **WHEN** a reconcile run fails in `reconcile` and the following `plan` run succeeds
- **THEN** `Ready` is `True`, `Reconciled` is still `False` with reason `ReconcileFailed` and the error, `lastReconcileAttemptTime` is when the reconcile run finished and `lastReconcileTime` is unchanged

#### Scenario: Reconcile recovers

- **WHEN** a later reconcile run succeeds
- **THEN** `Reconciled` is `True` and `lastReconcileTime` is updated

#### Scenario: Plan requires a reconcile

- **WHEN** a `plan` run fails at `plan` because the cursor diverged or the range is incomplete
- **THEN** `Ready` is `False` with reason `ReconcileRequired` and the redacted error

#### Scenario: HEAD behind the cursor

- **WHEN** a `plan` run fails because the source HEAD is behind the cursor
- **THEN** `Ready` is `False` with reason `PlanFailed` and no reconcile run follows from it

#### Scenario: Diverged range in a repair

- **WHEN** the range of a conflicting bot PR diverged
- **THEN** the pages are regenerated from their provenance and the run does not fail for it

#### Scenario: Failed repair

- **WHEN** the regeneration of a conflicting bot PR fails
- **THEN** `Ready` has reason `RepairFailed`, not `ReconcileRequired`

#### Scenario: Dropped page listed

- **WHEN** a run drops one page with `over_budget` and proposes the others
- **THEN** `Ready` is `True`, the cursor advances, and the dropped pages hold that path and reason

#### Scenario: Later plan run

- **WHEN** a later `plan` run does not drop a listed page
- **THEN** the entry stays

#### Scenario: Reconcile clears the list

- **WHEN** a reconcile run succeeds and drops nothing
- **THEN** the dropped pages are empty

#### Scenario: Failed propose

- **WHEN** a run drops a page and fails in `propose`
- **THEN** the dropped pages are unchanged

#### Scenario: Failed gate

- **WHEN** a run drops a page and fails in `gate`
- **THEN** the dropped pages hold it

#### Scenario: Plan over the page limit

- **WHEN** a `plan` run affects more than `maxPages` pages
- **THEN** it fails at `write` with no model call and `Ready` has reason `ReconcileRequired`

#### Scenario: Repair over the page limit

- **WHEN** the regeneration of a conflicting bot PR has more than `maxPages` conflicting pages
- **THEN** the first `maxPages` pages in path order are regenerated and the dropped pages hold the others with the reason `over_page_limit`

#### Scenario: Partial batch

- **WHEN** a reconcile batch succeeds and leaves 3 pages
- **THEN** `Ready` is `True` with a message that names 3 pages left, `Reconciled` and `lastReconcileTime` are unchanged and the progress holds the commit, the last path handled and 3

#### Scenario: Dropped pages over batches

- **WHEN** a later batch succeeds
- **THEN** the entries of pages before or after its part of the path order stay as they were

#### Scenario: Limit recorded

- **WHEN** a `plan` run, a reconcile run or a bot PR regeneration drops a page with `over_budget` under a limit of 16000
- **THEN** its entry holds 16000, also after the limit changes and a run does not touch the page

#### Scenario: Page over the page limit

- **WHEN** a regeneration leaves a page out with `over_page_limit` and its entry has no recorded limit
- **THEN** its entry holds no token limit

#### Scenario: Page dropped again for another reason

- **WHEN** a page dropped over 16000 is dropped again by a `plan` run with `validation_failed`, or left out by a regeneration with `over_page_limit`
- **THEN** its entry holds the new reason and 16000

#### Scenario: Page dropped again over a higher limit

- **WHEN** a page dropped over 16000 is dropped again by a `plan` run over 24000
- **THEN** its entry holds 16000

#### Scenario: Reconcile replaces the limit

- **WHEN** a reconcile that looked at such a page drops it again
- **THEN** its entry holds the reason of that drop and, only for `over_budget`, the current limit

### Requirement: Level-triggered runs

A webhook SHALL only enqueue a `Source`. A `Source` that discovery created SHALL be run like any other, apart from its first reconcile, see "First reconcile of a created Source". While a reconcile's progress is recorded, a run SHALL do nothing but requeue until the next batch is due, and SHALL requeue no later than then. The run after the last of several batches SHALL follow after one second. Every other run SHALL plan from the `kb-state` cursor to the source HEAD, and every reconcile SHALL return a positive requeue no longer than the requeue interval and no longer than the time to the next scheduled reconcile, reconcile retry, recovery reconcile or reconcile that a raised token limit makes due, with a minimum of one second for the last two and for the pending retry of a due reconcile, unless the last reconcile failed and its attempt time is not recorded. A run that failed because the knowledge repo moved SHALL requeue sooner, see "Retry after the knowledge repo moved". A run of a `Source` whose `KnowledgeBase` is missing SHALL requeue after the requeue interval.

#### Scenario: Periodic requeue without webhook

- **WHEN** a `Source` with `requeueInterval: 1m` exists and no webhook arrives
- **THEN** the controller runs it again after about one minute

#### Scenario: Retry already due

- **WHEN** a failed reconcile's retry is due and a run of a `Source` with its `KnowledgeBase` ends without having run it
- **THEN** the requeue delay is one second

#### Scenario: Missing KnowledgeBase

- **WHEN** a failed reconcile's retry is due and the `KnowledgeBase` of the `Source` is missing
- **THEN** the requeue delay is the requeue interval

#### Scenario: Recovery is next

- **WHEN** a run ends with `Ready` reason `ReconcileRequired` and no reconcile was attempted since `Ready` turned `False`, the last one 5 minutes ago or more
- **THEN** the requeue delay is one second

#### Scenario: Missing KnowledgeBase during recovery

- **WHEN** a recovery reconcile is pending and the `KnowledgeBase` of the `Source` is missing
- **THEN** the requeue delay is the requeue interval

#### Scenario: Attempt time dropped during recovery

- **WHEN** a recovery reconcile failed, its attempt time was not stored, and the following `plan` run requires a reconcile again
- **THEN** the requeue delay is the requeue interval

#### Scenario: Webhook between batches

- **WHEN** a webhook or a restart queues a `Source` 2 minutes after a partial batch
- **THEN** nothing runs and the requeue delay is 3 minutes

#### Scenario: Commit merged between batches

- **WHEN** the source HEAD moves while the batches run
- **THEN** the run one second after the last batch is a `plan` that picks the commit up

#### Scenario: Raised limit is noticed

- **WHEN** `limits.maxTokensPerPage` of a `KnowledgeBase` is raised and no webhook arrives
- **THEN** a `Source` with a page dropped over the lower limit runs, as a reconcile, within the requeue interval

### Requirement: Webhook receiver

`POST /webhook` SHALL verify `X-Hub-Signature-256` with HMAC-SHA256 and a constant-time comparison against each `KnowledgeBase` webhook secret, SHALL reject bodies over 5 MiB with 413, and SHALL answer 401 and enqueue nothing when the header is missing or matches no secret. It SHALL drop events from a matching knowledge base's knowledge repo, apart from a rebuild request, and from the writer or review App's bot user. A rebuild request is a `pull_request` `edited` event of an open PR into the default branch, from a branch `okf/<owner>/<name>` of the knowledge repo itself, whose body has the rebuild box ticked, sent by anyone but a bot user of that knowledge base. The body SHALL be read with LF and CRLF line endings.

#### Scenario: Oversized body

- **WHEN** the body is larger than 5 MiB
- **THEN** the response is 413 and nothing is enqueued

#### Scenario: Bad signature

- **WHEN** the signature header is missing or wrong
- **THEN** the response is 401 and nothing is enqueued

#### Scenario: Knowledge repo event

- **WHEN** a signed `push` comes from the knowledge repo itself
- **THEN** nothing is enqueued and `okf.controller.events.dropped` counts reason `knowledge_repo`

#### Scenario: Own bot event

- **WHEN** a signed event's sender is the writer App's bot user
- **THEN** nothing is enqueued and the drop reason is `bot`

#### Scenario: Rebuild request

- **WHEN** a person ticks the rebuild box of the open bot PR `okf/acme/api` and the signed event arrives
- **THEN** it is not dropped

#### Scenario: Branch of a fork

- **WHEN** the same event names a head branch `okf/acme/api` of a fork
- **THEN** nothing is enqueued and the drop reason is `knowledge_repo`

#### Scenario: Own edit after a restart

- **WHEN** the writer App's bot user edits a bot PR body and the controller does not know the bot logins yet
- **THEN** nothing is enqueued, because the App leaves the box empty

### Requirement: Enqueued events

The receiver SHALL enqueue only for `push` to the default branch, `pull_request` closed and merged into the default branch, and a rebuild request. For the first two it SHALL enqueue only the `Source`s whose repository is the event's repository and whose knowledge base's secret matched. For a rebuild request it SHALL enqueue only the `Source`s of the knowledge base the request is for whose repository is the `<owner>/<name>` of the head branch, compared without case, and SHALL NOT record a source merge.

#### Scenario: Signed merge event

- **WHEN** a `pull_request` `closed` event with `merged: true` for `acme/api`, signed with the secret of knowledge base `kb-a`, arrives and `Source`s of `acme/api` exist for `kb-a` and `kb-b`
- **THEN** only the `kb-a` `Source` is enqueued and the response is 202

#### Scenario: Signed rebuild request

- **WHEN** a rebuild request for `okf/acme/api` comes from the knowledge repo of `kb-a`, `Source`s of `acme/api` exist for `kb-a` and `kb-b`, and both share the webhook secret
- **THEN** only the `kb-a` `Source` is enqueued

#### Scenario: Knowledge repo that is a source elsewhere

- **WHEN** the knowledge repo of `kb-a` is a source of `kb-b`, both share the webhook secret, and a PR is merged into it
- **THEN** the `kb-b` `Source` is enqueued as before

### Requirement: Run order

A run SHALL first load the routing map from the default branch. It SHALL then record declined ranges, repair the open bot PR, if any, materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, and call in order `plan.Build` (or `reconcile.Build` while a reconcile's progress is recorded, or when one is due by schedule, because `Ready` has reason `ReconcileRequired` or because of a raised token limit), `write.Run` and `propose.Run`. A raised token limit SHALL make a reconcile due, whatever the reconcile interval, `0s` included, while a dropped page, whatever its reason, has a recorded limit lower than the current `limits.maxTokensPerPage`, default included. An entry without a recorded limit SHALL NOT make one due. A reconcile SHALL plan at most `maxPages` `update` and `create` pages a run. One that leaves pages SHALL record its commit and position, and the next run SHALL continue at that commit after that position.

The bot branch, the cursor and the file of declined ranges SHALL have the source repo's name as its entry in `sources` of the routing map spells it, whatever capitalisation the `Source` has.

#### Scenario: Open bot PR

- **WHEN** a clean bot PR for the source is open
- **THEN** the checkout is its head and `propose` gets that head as the knowledge base

#### Scenario: Behind bot PR

- **WHEN** the bot PR is `behind`
- **THEN** the controller updates the branch, and the checkout and `propose`'s knowledge base are the new head

#### Scenario: Conflicting bot PR

- **WHEN** the bot PR is `dirty`
- **THEN** the controller pushes the two-parent commit that regenerates the conflicting pages, and the checkout and `propose`'s knowledge base are that commit

#### Scenario: Weekly reconcile

- **WHEN** a `Source`'s reconcile interval has passed since its last reconcile
- **THEN** the run calls `reconcile.Build`, not `plan.Build`, records `lastReconcileTime`, and stops after `propose`

#### Scenario: Force-pushed source

- **WHEN** a `plan` run finds the cursor diverged and the `Source` is run again
- **THEN** that run is a reconcile before `reconcileInterval` has passed, the cursor is re-anchored, `lastReconcileTime` is set and the run after it is a `plan`

#### Scenario: Reconcile over the page limit

- **WHEN** 5 pages are stale and `maxPages` is 2
- **THEN** three runs update them all with no manual step, and the cursor moves once, with the last

#### Scenario: Pages always dropped

- **WHEN** the first `maxPages` pages in path order are dropped on every run
- **THEN** the next batch starts after them

#### Scenario: Raised token limit

- **WHEN** a page was dropped with `over_budget` under 16000 and the limit is now 24000
- **THEN** the next run is a reconcile before `reconcileInterval` has passed; it writes the page, removes the entry and sets `lastReconcileTime`

#### Scenario: Raised token limit without a schedule

- **WHEN** the same happens to a `Source` with `reconcileInterval: 0s`
- **THEN** the next run is a reconcile

#### Scenario: Page still over the raised limit

- **WHEN** that reconcile drops the page again
- **THEN** the entry holds the new limit and the page waits for the schedule

#### Scenario: Unchanged or lowered token limit

- **WHEN** the current limit is equal to or lower than the recorded one
- **THEN** the page is not retried before the schedule

#### Scenario: Limit not recorded

- **WHEN** an `over_budget` entry has no limit, because an older release wrote it or an older CRD removed it
- **THEN** it makes no reconcile due

#### Scenario: Raised token limit after another drop

- **WHEN** a page dropped over 16000 was dropped again by a `plan` run or a regeneration, and the limit is now 24000
- **THEN** a reconcile is due, whatever the reason of the last drop

#### Scenario: Never over the token limit

- **WHEN** a page was only ever dropped for reasons other than `over_budget` and the token limit is raised
- **THEN** it makes no reconcile due

#### Scenario: Ticked rebuild box

- **WHEN** the rebuild box of the open bot PR is ticked, whatever its merge state
- **THEN** the controller does not call update-branch, pushes the two-parent commit that rebuilds the PR, and the checkout and `propose`'s knowledge base are that commit

#### Scenario: Source spelled differently from the routing map

- **WHEN** the routing map has an entry for `acme/api`, a bot PR from `okf/acme/api` is open and the `Source` has `spec.repository: Acme/API`
- **THEN** the run finds that PR, repairs it if needed and adds its commit to it

#### Scenario: Declined PR of a Source spelled differently

- **WHEN** that bot PR was closed without merging
- **THEN** the next run records its ranges in `declined/acme/api`

#### Scenario: Routing map does not load

- **WHEN** the routing map of the default branch does not parse and a bot PR is open from the branch named after the `Source`'s spelling of the repo
- **THEN** the run dismisses the review App's approvals of every commit but that PR's head, writes nothing else to GitHub and fails at the stage `routing`

### Requirement: Bot PR repair

A run SHALL rebuild the open bot PR when its rebuild box is ticked, whether or not an event announced it. Otherwise it SHALL read the merge state of the PR before the checkout and repair the PR when it is `behind` (update-branch) or `dirty` (regeneration of the conflicting pages). The repair SHALL use the writer App's knowledge-repo token. It SHALL fail the run, with the stage `checkout` for the merge-state read and update-branch and the stage `repair` for a regeneration or a rebuild, when it cannot complete. A regeneration or a rebuild of more than `maxPages` pages SHALL NOT send more than `maxPages` to the model.

#### Scenario: Update-branch fails

- **WHEN** update-branch answers 422
- **THEN** the run fails at the stage `checkout` and nothing else is written

#### Scenario: Regeneration refused

- **WHEN** the repair refuses a PR whose body records no source range
- **THEN** the run fails at the stage `repair` and the cursor is unchanged

#### Scenario: Box ticked without an event

- **WHEN** no webhook event arrived for a ticked box
- **THEN** the next run of the `Source` rebuilds the PR

#### Scenario: One tick, one rebuild

- **WHEN** the box is ticked once and the `Source` runs twice
- **THEN** the first run rebuilds the PR and the second calls no model and pushes nothing

#### Scenario: Failure before the rebuild

- **WHEN** the routing map of the default branch does not parse
- **THEN** the run fails without a model call and the box stays ticked for the next run

### Requirement: Gate, review and approval

For a version 1 plan whose `propose` opened or updated the PR, a run SHALL call `gate.Evaluate` without a review, and only if that passes `review.Run`, `gate.Evaluate` with the review result, and `approve.Run`.

#### Scenario: Deterministic gate fails

- **WHEN** the gate without review fails
- **THEN** no reviewer model call is made and nothing is approved

### Requirement: Serialised runs per knowledge repository

Runs of `Source`s that share a knowledge repo SHALL never overlap. A `Source` whose knowledge repo is busy SHALL be requeued.

#### Scenario: Two Sources of one knowledge repo

- **WHEN** two `Source`s of the same knowledge repo are reconciled at once
- **THEN** one run finishes before the other starts

### Requirement: Dismiss stale approvals

A run that pushes nothing SHALL gate the bot PR head again, without a review, when that head is the one the controller last pushed, it still holds the plan behind it and the run's repair did not move the head (see "Repaired head is reviewed and approved again"). It SHALL NOT gate, review or approve anything, also not after a repair, when `propose` found the PR's head moved or the PR no longer open: the controller holds no plan for what is there now. When a gate run fails on head H, the controller SHALL dismiss, with the review App, every approving review the review App posted on commit H.

#### Scenario: Gate fails on an approved head

- **WHEN** the review App approved head H, and a later run that repairs nothing and pushes nothing gates H again and the gate fails
- **THEN** that approval is dismissed through `PUT /repos/{owner}/{repo}/pulls/{n}/reviews/{id}/dismissals`, and nothing is reviewed or approved

#### Scenario: Own bot PR merged during the run

- **WHEN** a run that started from the bot PR's head pushes nothing and the PR was merged meanwhile
- **THEN** the run succeeds and nothing is gated, reviewed or approved

#### Scenario: Head moved during the run

- **WHEN** a run pushes nothing and the bot PR's head moved off the commit the run started from
- **THEN** nothing is gated, reviewed or approved

### Requirement: Secrets never leak

App private keys, App JWTs, installation tokens, webhook secrets and model API keys SHALL NOT appear in logs, Kubernetes events, `Source` or `KnowledgeBase` status or span attributes.

#### Scenario: Error echoing a token

- **WHEN** a GitHub error response quotes the installation token
- **THEN** the token is redacted from the log line, the event, `lastError` and the span

### Requirement: Controller telemetry

The controller SHALL emit `okf.controller.events.received`, `okf.controller.events.dropped` (by reason), `okf.controller.runs.queued`, `okf.controller.run.duration`, `okf.controller.run.failures` (by stage), `okf.controller.merge_to_pr`, `okf.controller.prs.approved` and `okf.controller.cursor.staleness`, and SHALL wrap each run in a `controller run` span. A log line of a run SHALL NOT have the same key twice in one object.

#### Scenario: Failed stage counted

- **WHEN** a run fails in `propose`
- **THEN** `okf.controller.run.failures` is incremented with stage `propose` and the `controller run` span has error status

#### Scenario: Stage line in a run

- **WHEN** a reconcile run logs `page planned` with `--log-format json`
- **THEN** the line has `source`, `knowledge_repo` and `mode` once each

### Requirement: Deleted Source telemetry

When a reconcile finds that its `Source` no longer exists, the controller SHALL drop that `Source`'s pending merge time and cursor staleness entry, so `okf.controller.cursor.staleness` stops reporting it, and SHALL leave the entries of other `Source`s unchanged. A read error other than not found SHALL leave the entries unchanged.

#### Scenario: Deleted Source stops reporting staleness

- **WHEN** two `Source`s have reported `okf.controller.cursor.staleness`, one is deleted and the controller reconciles it
- **THEN** the next collection of the gauge has no series for the deleted `Source`'s repo and still has the series of the other `Source`

### Requirement: Deployment manifests

`deploy/` SHALL hold the CRDs, the Helm chart (see the `helm-chart` capability) and the sample resources. `make generate` SHALL regenerate the CRDs and deepcopy code with a pinned `controller-gen`, write the CRDs to both `deploy/crds` and `deploy/chart/crds`, and CI SHALL fail when it leaves a diff.

#### Scenario: Generated files up to date

- **WHEN** `make generate` runs on a clean checkout
- **THEN** `git diff --exit-code` passes

### Requirement: Approvals of superseded heads are dismissed

On every run with an open bot PR, once the PR head is settled (after update-branch or after the regeneration commit) and before the checkout of that head, the controller SHALL dismiss, with the review App, every approving review the review App posted on a commit other than that head. The message SHALL name the commit. Reviews by other users and the review App's approvals of the head SHALL be left alone.

#### Scenario: Behind PR updated

- **WHEN** the review App approved head H and the run updates the branch off H
- **THEN** that approval is dismissed through `PUT /repos/{owner}/{repo}/pulls/{n}/reviews/{id}/dismissals` and a human's approval of H stays

#### Scenario: Conflicting PR regenerated

- **WHEN** the review App approved head H and the run pushes the regeneration commit
- **THEN** that approval is dismissed

#### Scenario: Approval of the current head

- **WHEN** the review App approved the head the run builds on
- **THEN** that approval is not dismissed

### Requirement: Dismissals are not lost

A failed dismissal SHALL fail the run at the stage `dismiss`, and a run that fails after it moved the bot PR head SHALL NOT leave the approvals of the old head in place: the dismissal SHALL come before the checkout of the moved head, and the next run SHALL dismiss what is left.

#### Scenario: A stage after the move fails

- **WHEN** the checkout of the moved head fails after update-branch
- **THEN** the approval of the old head was already dismissed

#### Scenario: Dismissal fails

- **WHEN** the dismissal fails after the head moved, and the next run finds the moved head as the PR head
- **THEN** the next run dismisses the approval of the old head without repairing again

### Requirement: Repaired head is reviewed and approved again

When a run's repair moved the bot PR head, by update-branch, by the regeneration commit over the PR's range or without a conflicting page, or by a rebuild over the PR's range that kept no page of the old head, and `propose` pushes nothing and finds the PR still open at that head, the controller SHALL run the gate, review and approval on the repaired head as it does after a push, with the plan remembered for the head, instead of only gating it again. The review SHALL cover the plan of the PR's whole range. When `propose` pushes new commits the run SHALL review and approve once. A run that regenerated pages from their provenance, or whose rebuild kept a page of the old head, SHALL NOT gate, review or approve the head, whether or not `propose` pushes, so the PR goes to a human. Such a rebuild SHALL also drop the plan remembered for the old head.

#### Scenario: Behind PR updated, nothing new to propose

- **WHEN** the run updates the branch of a bot PR whose plan is remembered and `propose` pushes nothing
- **THEN** every page of the plan is reviewed once, the gate passes with the review and the review App approves the new head

#### Scenario: Conflicting PR regenerated, nothing new to propose

- **WHEN** the run regenerates the conflicting page of a PR whose range covers two pages and `propose` pushes nothing
- **THEN** both pages are reviewed against the plan of the whole range and the review App approves the regeneration commit

#### Scenario: Repaired head fails the gate

- **WHEN** the gate without a review fails on the repaired head and the review App approved that head
- **THEN** that approval is dismissed and no reviewer model call is made

#### Scenario: Repair and new commits

- **WHEN** the run's repair moved the head and `propose` pushes new commits
- **THEN** the pushed head is reviewed and approved once

#### Scenario: Regenerated from provenance

- **WHEN** a run regenerates the conflicting pages from their provenance and a plan is remembered for the old head
- **THEN** the approvals of the old head are dismissed and the new head is neither gated, reviewed nor approved

#### Scenario: Rebuilt over the whole range

- **WHEN** a rebuild writes every page of the PR's range and `propose` pushes nothing
- **THEN** the approvals of the old head are dismissed, the pages are reviewed against the plan of the whole range and the review App approves the new head

#### Scenario: Rebuild that keeps a page

- **WHEN** a rebuild leaves a page at the version of the old head because it is over `maxPages`, and a plan is remembered for the old head
- **THEN** the approvals of the old head are dismissed and the new head is neither gated, reviewed nor approved

### Requirement: Other heads are not reviewed again

A run that moved no head and pushes nothing SHALL only gate the head again, without a review, when the controller holds the plan behind it. A reconcile PR SHALL NOT be reviewed or approved, repaired, rebuilt or not. A repaired head whose plan the controller does not hold, whose pages were regenerated from their provenance, or that holds a page a rebuild kept, SHALL NOT be gated, reviewed or approved.

#### Scenario: No repair and no new commits

- **WHEN** a run repairs nothing, pushes nothing and the plan behind the head is remembered
- **THEN** the head is gated without a review, no review call is made and nothing is approved

#### Scenario: Reconcile PR

- **WHEN** a run updates the branch of a reconcile PR
- **THEN** nothing is gated, reviewed or approved

#### Scenario: Plan lost on restart

- **WHEN** the controller restarted after the PR head was pushed and a run updates its branch
- **THEN** the head is not gated, reviewed or approved

#### Scenario: Rebuilt reconcile PR

- **WHEN** a run rebuilds a reconcile PR
- **THEN** nothing is gated, reviewed or approved

### Requirement: Failed reconcile backoff

After a failed reconcile run, at any stage, the next run of that `Source` SHALL be a `plan` run, and the reconcile SHALL be retried after a backoff derived from status: the time the reconcile was overdue when the attempt finished, at least the requeue interval and at most 24h. A reconcile interval of `0s` SHALL disable these retries too, except those of a reconcile that a raised token limit makes due and of the first reconcile of a `Source` that discovery created.

While `Ready` has reason `ReconcileRequired`, a reconcile SHALL run at once, though not within 5 minutes of the last reconcile run, if none was attempted since `Ready` turned `False`, else after a backoff counted the same way from that time, whatever the reconcile interval, `0s` included. A webhook meanwhile SHALL run `plan`.

A reconcile that a raised token limit makes due SHALL, while `Reconciled` is `False`, be retried after a backoff counted the same way from when `Reconciled` turned `False`, and that backoff SHALL hold past the time of the next scheduled reconcile. A failure that leaves the dropped pages as they were SHALL leave it due.

#### Scenario: Plan follows a failed reconcile

- **WHEN** a due reconcile fails and the `Source` is run again, by webhook or requeue
- **THEN** that run is a `plan` run, even when the retry is already due

#### Scenario: Retry after the backoff

- **WHEN** a reconcile with `requeueInterval: 1h` fails for the first time
- **THEN** runs in the next hour are `plan` runs and the first run after it is a reconcile

#### Scenario: Backoff grows to the cap

- **WHEN** the reconcile keeps failing
- **THEN** the waits are 1h, 1h, 2h, 4h, 8h, 16h and then 24h each

#### Scenario: Recovery keeps failing

- **WHEN** every recovery reconcile fails
- **THEN** each is followed by a `plan` run and the waits between them grow as for a scheduled reconcile, up to 24h

#### Scenario: Reconcile disabled

- **WHEN** a `plan` run of a `Source` with `reconcileInterval: 0s` finds the cursor diverged
- **THEN** a reconcile run follows

#### Scenario: Restart

- **WHEN** the controller restarts while a recovery reconcile is pending
- **THEN** it runs when it would have run without the restart

#### Scenario: Raised token limit keeps failing

- **WHEN** every reconcile that a raised token limit makes due fails before `propose` succeeded, with `requeueInterval: 1h`
- **THEN** each is followed by a `plan` run, the waits are 1h, 1h, 2h, 4h, 8h, 16h and then 24h each, also with `reconcileInterval: 0s`, and the entry stays

#### Scenario: Raised token limit after an earlier failure

- **WHEN** the limit is raised while `Reconciled` is `False`
- **THEN** the reconcile waits for the backoff counted from when `Reconciled` turned `False`

### Requirement: Spaced reconcile batches

Batches of one reconcile SHALL start at least 5 minutes after the previous one finished, and so SHALL a reconcile that a `plan` run or a raised token limit asks for after the last reconcile run. A limit raised between two batches SHALL NOT disturb them. No `plan` run SHALL come between them. A batch that fails SHALL clear the progress and follow the failed reconcile backoff; the retry starts at the source HEAD and the first page. A missing `KnowledgeBase` SHALL NOT clear it. Progress of another source or knowledge repo SHALL NOT be continued. A partial batch SHALL NOT be subject to the backoff of an earlier failure.

#### Scenario: Earlier failure

- **WHEN** `Reconciled` is `False` and a partial batch succeeds
- **THEN** the next batch runs when it is due

#### Scenario: Repos changed between batches

- **WHEN** the source repo or the knowledge repo of a `Source` changes after a partial batch
- **THEN** the next batch starts at the source HEAD and the first page, when it is due

#### Scenario: Reconcile asked for right after the last batch

- **WHEN** the `plan` run one second after the last batch is over `maxPages`
- **THEN** the first batch of the next reconcile starts 5 minutes after that last batch

#### Scenario: Failed batch

- **WHEN** a batch fails, for example because its commit no longer exists
- **THEN** the progress is cleared and the next run is a `plan`

#### Scenario: Status field pruned

- **WHEN** the installed `Source` CRD does not have the progress field
- **THEN** each reconcile run starts at the first page, where pages already pushed are current, and the cursor moves only with a run that leaves no page

#### Scenario: Token limit raised right after a reconcile

- **WHEN** the token limit is raised 2 minutes after a reconcile run dropped a page over it
- **THEN** runs before the 5 minutes are over are `plan` runs, and the first one after is a reconcile

#### Scenario: Token limit raised between batches

- **WHEN** a batch dropped a page and the token limit is raised before the next batch
- **THEN** the batches go on to the last one, and another reconcile starts 5 minutes after it

#### Scenario: Later batch fails after the retry

- **WHEN** a batch retried the page of a raised token limit and a later batch fails
- **THEN** the entry is already replaced, so the raised limit makes no further reconcile due

### Requirement: Workload identity federation

For a model with a `federation` block the controller SHALL request a new token of its own ServiceAccount from the TokenRequest API for every exchange, with the block's audience and `expirationSeconds` 3600, and SHALL exchange it at the constant `https://api.anthropic.com/v1/oauth/token` with `grant_type` `urn:ietf:params:oauth:grant-type:jwt-bearer`, `assertion`, `federation_rule_id`, `organization_id` and, only when set, `service_account_id` and `workspace_id`. It SHALL NOT follow a redirect or retry, and SHALL bound the reply size and the time. The access token SHALL be cached per federation block and replaced 120 seconds before it expires, or after half of a shorter lifetime; when that exchange fails, the cached token SHALL be used until 30 seconds before it expires, and a token the model endpoint answers with 401 or 403 SHALL NOT be used again. Concurrent runs SHALL share one exchange, and a waiting run SHALL stop when its context ends. The controller SHALL take its namespace and ServiceAccount name from `OKF_POD_NAMESPACE` and `OKF_SERVICE_ACCOUNT`.

The writer's exchange SHALL happen at the `credentials` stage and the reviewer's in `review`. A model SHALL NOT fall back to an API key or to the other model's credential. A run SHALL fail when a model sets both credentials, when its `baseURL` is not on `https://api.anthropic.com`, or when the controller does not know its ServiceAccount, and the last error SHALL name the two variables. The error of a 401 SHALL point to the authentication history of the Claude Console.

#### Scenario: Denied exchange

- **WHEN** the writer's exchange is refused with 401
- **THEN** `Ready` is `False` with the reason `CredentialsFailed`, no model is called and the error points to the authentication history

#### Scenario: Older CRD

- **WHEN** a stored model sets both `federation` and `apiKeySecretRef`
- **THEN** the run fails and neither credential is used

#### Scenario: Controller not set up

- **WHEN** a model has a `federation` block and `OKF_SERVICE_ACCOUNT` is unset
- **THEN** the run fails naming `OKF_POD_NAMESPACE` and `OKF_SERVICE_ACCOUNT`

#### Scenario: Tokens never leak

- **WHEN** the exchange or the model endpoint echoes the request in an error
- **THEN** neither the ServiceAccount token nor the access token appears in logs, events, status or spans, also in a run that uses a cached access token

### Requirement: Retry after the knowledge repo moved

When `propose` fails because the knowledge repo moved, the bot PR was no longer open or the fast-forward of the bot branch was refused, the controller SHALL requeue the `Source` after 30 seconds, doubled up to 1 hour for each further run in a row that fails this way, but never later than it would requeue otherwise. A run that ends in any other way and the deletion of the `Source` SHALL reset the wait. A restart MAY reset it.

#### Scenario: Unrelated merge during a run

- **WHEN** a merge that touches neither a page of the plan nor `.kb/` lands on the default branch while the model writes a page
- **THEN** the run succeeds with one model call for that page, and the PR holds the page

#### Scenario: Same page merged during a run

- **WHEN** a merge changes a page of the plan, or a file under `.kb/`, while the model writes
- **THEN** the run fails with reason `ProposeFailed`, the cursor stays, and the next run starts 30 seconds later on the new head

#### Scenario: Repeated failures

- **WHEN** three runs in a row fail this way, the next one succeeds and the one after it fails this way again
- **THEN** the waits after the failed runs are 30 seconds, 1 minute, 2 minutes and 30 seconds

#### Scenario: Short requeue interval

- **WHEN** `requeueInterval` is 45 seconds and a second run in a row fails this way
- **THEN** the requeue delay is 45 seconds

#### Scenario: Other failure

- **WHEN** `propose` fails because GitHub is down
- **THEN** the requeue delay is the one of any failed run

### Requirement: A run that lost its pages is a failed run

The stage, the `Ready` reason `ProposeFailed`, the event and the metrics of a run that failed because the knowledge repo moved SHALL be those of any failed `propose`. A reconcile run that fails this way SHALL count as a failed reconcile, see "Failed reconcile backoff".

#### Scenario: Reconcile run

- **WHEN** a scheduled reconcile run fails this way
- **THEN** the run 30 seconds later is a `plan`, and the reconcile waits for its own backoff

### Requirement: Discovery settings

`spec.discovery` SHALL name an `owner`, and at least one entry in `topics` or `properties`. `interval` SHALL default to `1h`, also for an object stored without it, and SHALL be at least one minute. The CRD SHALL reject any other block and a topic that is not lower case.

#### Scenario: No topic and no property

- **WHEN** a `KnowledgeBase` sets `discovery` with only an `owner`
- **THEN** the API server rejects it

#### Scenario: Short interval

- **WHEN** a `KnowledgeBase` sets `discovery.interval: 30s`
- **THEN** the API server rejects it

#### Scenario: Topic in upper case

- **WHEN** a `KnowledgeBase` sets the topic `OKF`
- **THEN** the API server rejects it

### Requirement: Matching repos

A repo SHALL match when it belongs to `owner`, has all of the topics and all of the property values, is not archived or disabled and is not the knowledge repo of the `KnowledgeBase`. Property names and values SHALL be compared exactly. A property with several values SHALL match when one of them is the wanted value.

#### Scenario: Property with several values

- **WHEN** `properties` wants `team: infra` and a repo's `team` is `[docs, infra]`
- **THEN** the repo matches

#### Scenario: One topic missing

- **WHEN** `topics` is `[okf, docs]` and a repo has only `okf`
- **THEN** the repo does not match

#### Scenario: Archived repo

- **WHEN** an archived repo has all topics and property values
- **THEN** it does not match

### Requirement: Discovery runs

The controller SHALL run discovery for each `KnowledgeBase` with `spec.discovery` at start, when its spec changes and once per interval, one run at a time. After a failed run, or while repos wait for a place, it SHALL run again after 5 minutes if that is sooner. A `KnowledgeBase` that never used discovery SHALL cause no GitHub call and no status write.

#### Scenario: Repo gets the topic

- **WHEN** a repo of the App installation that a route covers gets the wanted topic
- **THEN** a `Source` for it exists within one discovery interval, unless repos wait for a place

#### Scenario: No discovery

- **WHEN** a `KnowledgeBase` has no `spec.discovery` and discovery created no `Source` for it
- **THEN** its status stays empty and GitHub gets no request

### Requirement: Created Sources

Discovery SHALL create one `Source` for each matching repo for which the routing map at the default branch head of the knowledge repo has an entry or a default. It SHALL name the repo as GitHub spells it, leave the intervals to the CRD defaults, and have an owner reference to the `KnowledgeBase` with neither `controller` nor `blockOwnerDeletion`. Discovery SHALL never change the spec of an existing `Source`.

#### Scenario: Created Source

- **WHEN** the repo `acme/web` matches and the routing map has a `default`
- **THEN** a `Source` for `acme/web` with the default intervals and an owner reference to the `KnowledgeBase` exists

#### Scenario: Repo without a route

- **WHEN** a matching repo has no entry and the routing map has no `default`
- **THEN** no `Source` is created and the status lists the repo

#### Scenario: Second run

- **WHEN** discovery runs again and nothing changed on GitHub or in the cluster
- **THEN** no `Source` is created, deleted or changed

### Requirement: Names of created Sources

The name of a created `Source` SHALL be derived from the `KnowledgeBase` name and the repo, be a valid name of at most 63 characters, and end in a hash of both in lower case. When an object that discovery did not create has the name, discovery SHALL name the repo in the `Discovered` message and go on with the others.

#### Scenario: Similar repo names

- **WHEN** `acme/a.b` and `acme/a-b` both match
- **THEN** their `Source`s have different names

#### Scenario: Name is taken

- **WHEN** a hand-written `Source` for another repo has the name
- **THEN** it stays as it is, the message names the repo without a `Source`, and the other matching repos get theirs

### Requirement: Hand-written Source wins

When a `Source` that discovery did not create names the same repo, compared without case, and the same `KnowledgeBase`, discovery SHALL create none for that repo and SHALL delete the one it created. A `Source` whose owner reference was removed SHALL count as hand-written.

#### Scenario: Hand-written Source added later

- **WHEN** a `Source` for a repo with a created `Source` is added by hand
- **THEN** the next discovery run deletes the created one and leaves the other alone

### Requirement: Created Sources that are no longer wanted

Discovery SHALL delete the `Source`s it created whose repo no longer matches, left the App installation or has no route any more, and, once `spec.discovery` is removed, all of them together with the discovery status. It SHALL leave pages, cursor and open bot PRs as they are, and SHALL never delete a `Source` it did not create.

#### Scenario: Topic removed

- **WHEN** a repo loses the topic
- **THEN** its created `Source` is deleted, and the knowledge repo gets no write

#### Scenario: Discovery removed

- **WHEN** `spec.discovery` is removed from a `KnowledgeBase`
- **THEN** the `Source`s it created are deleted, hand-written ones stay, and its discovery status is empty

### Requirement: Failed discovery changes nothing

A run that fails to read the credentials, the repo listing, the routing map or the open PRs SHALL create and delete nothing. Any failed run SHALL set `Discovered` to `False` with a reason and the redacted error, and SHALL record an event.

#### Scenario: Second page fails

- **WHEN** the second page of the listing answers 502
- **THEN** every `Source` stays and `Discovered` is `False`

#### Scenario: Routing map does not parse

- **WHEN** `.kb/routing.yaml` on the default branch is not valid
- **THEN** every `Source` stays and `Discovered` is `False`

#### Scenario: Missing permission

- **WHEN** the API server forbids creating or deleting a `Source`
- **THEN** `Discovered` is `False` and its message names the chart value `discovery.enabled`

### Requirement: KnowledgeBase status

The `KnowledgeBase` status SHALL carry a `Discovered` condition, the time of the last complete discovery, the number of matching repos, the repos that are onboarding, the number of repos that wait for a place, and the matching repos that no route covers. Each list SHALL be cut to a fixed length. A run that failed before its first change SHALL leave everything but the condition as it was.

#### Scenario: Many repos without a route

- **WHEN** 1000 matching repos have no route
- **THEN** the status lists only the first of them and the message says how many there are

#### Scenario: Failed listing

- **WHEN** a listing fails after a successful run
- **THEN** the numbers and the time of the successful run stay

### Requirement: Limit on onboarding Sources

At most 5 created `Source`s SHALL be onboarding at a time. A created `Source` SHALL be onboarding until its first reconcile has succeeded and its bot branch in the knowledge repo has no open PR; discovery SHALL then set `status.onboardedTime` once, and later PRs of that `Source` SHALL take no place. New ones SHALL be created in alphabetical order of the repos, and a place that became free SHALL be used in the same run.

#### Scenario: More matches than places

- **WHEN** 7 new repos match
- **THEN** 5 `Source`s are created, and the status lists 5 repos as onboarding and 2 as waiting

#### Scenario: First PR merged or closed

- **WHEN** the first PR of an onboarding `Source` is merged or closed
- **THEN** the next discovery run creates the `Source` of a waiting repo

#### Scenario: First reconcile without a PR

- **WHEN** the first reconcile of a created `Source` succeeds and opens no PR
- **THEN** its place is free

#### Scenario: First reconcile keeps failing

- **WHEN** the first reconcile of a created `Source` keeps failing
- **THEN** it keeps its place and the status lists its repo as onboarding

#### Scenario: Update PR of an onboarded repo

- **WHEN** a `Source` with `status.onboardedTime` has an open bot PR
- **THEN** it takes no place

#### Scenario: Same branch name in a fork

- **WHEN** a fork has an open PR from a branch named like the bot branch
- **THEN** it takes no place

### Requirement: First reconcile of a created Source

The first reconcile of a `Source` that discovery created SHALL be due from its creation, also with `reconcileInterval: 0s`, and after a failure SHALL back off like a scheduled one. Hand-written `Source`s SHALL keep their schedule.

#### Scenario: First run

- **WHEN** discovery has created a `Source`
- **THEN** its first run is a reconcile

#### Scenario: Hand-written Source

- **WHEN** a hand-written `Source` is created
- **THEN** its first run is a `plan`

#### Scenario: First reconcile fails

- **WHEN** the first reconcile of a created `Source` with `requeueInterval: 1h` fails
- **THEN** the next run is a `plan` and the reconcile is retried after one hour

### Requirement: Discovery telemetry

Each discovery run SHALL be wrapped in a `controller discovery` span with the knowledge repo, the outcome and the numbers of matched, created, deleted and waiting repos. The controller SHALL log one line for each `Source` that discovery creates or deletes.

#### Scenario: Failed discovery

- **WHEN** a discovery run fails
- **THEN** its span has error status and the outcome `failure`
