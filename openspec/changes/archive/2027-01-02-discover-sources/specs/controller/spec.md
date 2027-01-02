# Spec Delta

## MODIFIED Requirements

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

### Requirement: Secrets never leak

App private keys, App JWTs, installation tokens, webhook secrets and model API keys SHALL NOT appear in logs, Kubernetes events, `Source` or `KnowledgeBase` status or span attributes.

#### Scenario: Error echoing a token

- **WHEN** a GitHub error response quotes the installation token
- **THEN** the token is redacted from the log line, the event, `lastError` and the span

## ADDED Requirements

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
