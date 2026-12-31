# Controller

## MODIFIED Requirements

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

A run SHALL repair the open bot PR, if any, then materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, load the routing map from the default branch, and call in order `plan.Build` (or `reconcile.Build` while a reconcile's progress is recorded, or when one is due by schedule, because `Ready` has reason `ReconcileRequired` or because of a raised token limit), `write.Run` and `propose.Run`. A raised token limit SHALL make a reconcile due, whatever the reconcile interval, `0s` included, while a dropped page, whatever its reason, has a recorded limit lower than the current `limits.maxTokensPerPage`, default included. An entry without a recorded limit SHALL NOT make one due. A reconcile SHALL plan at most `maxPages` `update` and `create` pages a run. One that leaves pages SHALL record its commit and position, and the next run SHALL continue at that commit after that position.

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
