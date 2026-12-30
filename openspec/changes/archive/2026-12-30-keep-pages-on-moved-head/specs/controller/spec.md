# Controller

## ADDED Requirements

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

## MODIFIED Requirements

### Requirement: Level-triggered runs

A webhook SHALL only enqueue a `Source`. While a reconcile's progress is recorded, a run SHALL do nothing but requeue until the next batch is due, and SHALL requeue no later than then. The run after the last of several batches SHALL follow after one second. Every other run SHALL plan from the `kb-state` cursor to the source HEAD, and every reconcile SHALL return a positive requeue no longer than the requeue interval and no longer than the time to the next scheduled reconcile, reconcile retry, recovery reconcile or reconcile that a raised token limit makes due, with a minimum of one second for the last two and for the pending retry of a due reconcile, unless the last reconcile failed and its attempt time is not recorded. A run that failed because the knowledge repo moved SHALL requeue sooner, see "Retry after the knowledge repo moved". A run of a `Source` whose `KnowledgeBase` is missing SHALL requeue after the requeue interval.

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

### Requirement: Repaired head is reviewed and approved again

When a run's repair moved the bot PR head, by update-branch or by the regeneration commit over the PR's range or without a conflicting page, and `propose` pushes nothing and finds the PR still open at that head, the controller SHALL run the gate, review and approval on the repaired head as it does after a push, with the plan remembered for the head, instead of only gating it again. The review SHALL cover the plan of the PR's whole range. When `propose` pushes new commits the run SHALL review and approve once. A run that regenerated pages from their provenance SHALL NOT gate, review or approve the head, whether or not `propose` pushes, so the PR goes to a human.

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
