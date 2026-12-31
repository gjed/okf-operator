# knowledge-proposal Specification

## Purpose

Defines the `propose` subcommand: given a plan, its write report and the knowledge checkout `write` changed, it verifies the input contract, commits the changed pages to one bot branch per source through the GitHub REST API, opens or updates the bot PR, and only then advances the source cursor.

## Requirements

### Requirement: Propose inputs

`propose` SHALL require `--plan <file>`, `--report <file|->` (`-` for stdin), `--knowledge-dir`, `--knowledge-repo` and `--knowledge-base <sha>` (the commit the checkout is at), and accept the GitHub App flags. A missing flag or a `--knowledge-base` that is not a full commit SHA SHALL exit 2. A plan that `write` rejects, a report whose `version` is not `3`, or a report with unknown keys SHALL exit 1, and the version error SHALL say to re-run `write`.

#### Scenario: Missing knowledge base

- **WHEN** `propose` runs without `--knowledge-base`
- **THEN** it exits 2 and the usage names the missing flag

#### Scenario: Report from stdin

- **WHEN** the user runs `okf-operator write --plan plan.json --knowledge-dir kb | okf-operator propose --plan plan.json --report - ...`
- **THEN** `propose` reads the report from stdin

#### Scenario: Report from an older write

- **WHEN** the report has `version: 1` or `version: 2`
- **THEN** `propose` exits 1 with an error naming the version, and makes no GitHub call

#### Scenario: Report with a newer version

- **WHEN** the report has `version: 4`
- **THEN** `propose` exits 1 with an error naming the version, and makes no GitHub call

### Requirement: Plan and report must agree

`propose` SHALL exit 1 before any GitHub call when the plan and the report differ in `source`, `bundle`, `from` or `to`, when the set of report page paths differs from the set of plan page paths, when a report page has a `result` other than `changed`, `created`, `restamped`, `unchanged` or `dropped`, or when a page is `restamped` and the plan is not a version 2 plan.

#### Scenario: Report from another range

- **WHEN** the report's `to` differs from the plan's `to`
- **THEN** `propose` exits 1 with an error naming the field, and makes no GitHub call

#### Scenario: Report lists a page outside the plan

- **WHEN** the report lists a path that is not a plan page path
- **THEN** `propose` exits 1 and makes no GitHub write

#### Scenario: Unknown result

- **WHEN** a report page has `result: "maybe"`
- **THEN** `propose` exits 1 naming the page and the result, and makes no GitHub call

#### Scenario: Restamped page of a version 1 plan

- **WHEN** the plan is version 1 and a report page is `restamped`
- **THEN** `propose` exits 1 naming the page, and makes no GitHub write

### Requirement: Input contract is verified, not trusted

Before any GitHub write for a plan that is not initial, `propose` SHALL compare every file under `--knowledge-dir`, except the top-level `.git`, with the recursive tree of `--knowledge-base`. Pages the report marks `changed` or `restamped` SHALL differ from the base, and pages it marks `created` SHALL follow "Created pages are new files". Every other path SHALL be present on both sides and byte-identical. A truncated tree or any other difference SHALL exit 1 naming the offending paths.

#### Scenario: Unreported file modified

- **WHEN** a file under `--knowledge-dir` differs from the base tree and the report does not mark it `changed` or `restamped`
- **THEN** `propose` exits 1 naming the file, and makes no GitHub write

#### Scenario: Unreported new file

- **WHEN** a file under `--knowledge-dir` is absent from the base tree and the report does not mark it `created`
- **THEN** `propose` exits 1 naming the file, and makes no GitHub write

#### Scenario: Changed page identical to base

- **WHEN** the report marks a page `changed` or `restamped` but its file equals the base tree's blob
- **THEN** `propose` exits 1 naming the page, and makes no GitHub write

### Requirement: Only changed pages are committed

`propose` SHALL commit only the pages the report marks `changed`, `restamped` or `created`, with their content read from `--knowledge-dir`, in one commit. A created page SHALL be added to the tree as a regular file with mode `100644`.

#### Scenario: Unchanged and dropped pages not committed

- **WHEN** the report has one `changed`, one `unchanged` and one `dropped` page
- **THEN** the commit touches only the changed page

#### Scenario: Created page committed

- **WHEN** the report has one `created` page
- **THEN** the commit's tree has that new path as a `100644` blob with the checkout's content

#### Scenario: Restamped page committed

- **WHEN** a version 2 plan's report has one `changed` and one `restamped` page
- **THEN** the one commit touches both pages, with the checkout's content

### Requirement: One bot PR per source

The bot branch for source `owner/name` SHALL be `okf/owner/name` in the knowledge repo, with at most one open PR from it into the default branch. When that PR is open, the new commit SHALL fast-forward the branch. Otherwise the branch SHALL be created or reset to a new commit on the default branch head and a PR SHALL be opened. All writes SHALL use the REST API; `propose` SHALL NOT need a git binary.

#### Scenario: New PR opened

- **WHEN** no bot PR is open for `acme/api` and the report has a changed page
- **THEN** branch `okf/acme/api` points at a new commit whose parent is the default branch head, one PR from it is open, and the result action is `opened`

#### Scenario: Existing bot PR updated

- **WHEN** a bot PR from `okf/acme/api` is open and `--knowledge-base` is its head
- **THEN** the branch fast-forwards to one new commit, no second PR is opened, the PR body gains a section for the new range, and the result action is `updated`

### Requirement: Checkout at the expected head

For a plan that is not initial, the parent of the new commit SHALL be the target: the open bot PR's head, or the default branch head when no bot PR is open. When `--knowledge-base` is not the target, `propose` SHALL compare the trees of the two commits. It SHALL go on when every page of the plan, whatever its state and result, and every path under `.kb/` has the same entry (mode and blob) in both trees or is absent from both. Otherwise it SHALL exit 1 before any GitHub write, naming the branch and head to check out. The rule SHALL be the same whatever moved the target, and SHALL also apply to a report with nothing to commit, before the cursor moves. The checkout SHALL be verified against the tree of `--knowledge-base` in every case.

#### Scenario: Checkout behind the bot branch

- **WHEN** a bot PR that changed a page of the plan is open and `--knowledge-base` is the default branch head
- **THEN** `propose` exits 1 naming `okf/acme/api` and its head, and makes no GitHub write

#### Scenario: Unrelated merge

- **WHEN** no bot PR is open and the default branch moved off `--knowledge-base` by a change to a page outside the plan
- **THEN** the new commit's parent is the new default branch head, its tree holds that change, and the cursor holds `to`

#### Scenario: Page of the plan changed

- **WHEN** the default branch moved and a page of the plan was changed, removed or, for a page the plan creates, added, also when the report marks the page `unchanged`
- **THEN** `propose` exits 1 naming the default branch and its head, makes no GitHub write and the cursor holds `from`

#### Scenario: Configuration changed

- **WHEN** the target has a file under `.kb/` changed, added or removed
- **THEN** `propose` exits 1 and makes no GitHub write

#### Scenario: Own bot PR merged

- **WHEN** `--knowledge-base` is the head of the source's bot PR, that PR was merged and the default branch has the same pages of the plan and the same `.kb/`
- **THEN** the pages are committed on the default branch head and a new PR is opened

#### Scenario: Head of the open PR moved

- **WHEN** the open bot PR's head moved off `--knowledge-base` by a change to a page outside the plan
- **THEN** the branch fast-forwards to a commit on the new head and the PR is updated

### Requirement: PR body

The PR body section for a run SHALL link every merged source PR that introduced a commit in `from..to`, and SHALL list the pages changed, created, unchanged and dropped, each dropped page with its reason. When the range has more commits than the compare API lists, the section SHALL say so. Each section SHALL start with a marker line naming the range. In the controller, a new body SHALL hold the rebuild box and every later update SHALL add it to a body without one, before the length is checked. The `propose` command SHALL NOT write the box. The body SHALL be read with CRLF line endings as with LF. When appending a section would exceed the GitHub body limit, the oldest sections SHALL be removed and replaced with a note.

#### Scenario: Two source PRs in the range

- **WHEN** the range holds commits from merged source PRs 12 and 15
- **THEN** the section links both PRs and lists every report page with its result

#### Scenario: CRLF line endings

- **WHEN** the body of a conflicting PR was saved with CRLF line endings
- **THEN** the PR is repaired over the same range as with LF

#### Scenario: Box in an old PR

- **WHEN** the controller updates an open PR whose body has no rebuild box
- **THEN** the new body has it, empty, before the first range marker

#### Scenario: Sections dropped

- **WHEN** the oldest sections are removed from a long body
- **THEN** the rebuild box stays

### Requirement: Cursor advances last

`propose` SHALL advance the source cursor from `from` to `to` only after the branch update and the PR open or update succeed. A failed branch update or PR call SHALL exit 1 with the cursor unchanged, and so SHALL a PR that GitHub returns as no longer open when its body is updated: the commit may have missed the merge. `propose` SHALL then put that PR's earlier body back, so the range is not recorded as declined, and a failure to do so SHALL only be logged. An initial version 1 plan SHALL write only the cursor and SHALL open no PR. A run whose report has no `changed`, `created` or `restamped` page SHALL make no commit and open or update no PR, and SHALL advance the cursor, unless its plan has pages left. A version 1 plan with `from` equal to `to` SHALL change nothing.

#### Scenario: Push fails

- **WHEN** the bot branch ref update fails
- **THEN** `propose` exits 1, no PR is opened and the cursor still holds `from`

#### Scenario: PR merged before its update

- **WHEN** the bot PR is open when `propose` looks for it and merged before its body is updated
- **THEN** `propose` exits 1, the cursor still holds `from`, and the next run on the default branch resets the bot branch and opens a new PR

#### Scenario: PR closed without merging before its update

- **WHEN** the bot PR is open when `propose` looks for it and closed without merging before its body is updated
- **THEN** `propose` exits 1, the cursor still holds `from`, and the PR's body has no marker for the range of this run

#### Scenario: Branch moved before the push

- **WHEN** GitHub refuses the fast-forward of the bot branch with 422
- **THEN** `propose` exits 1 and the cursor still holds `from`

#### Scenario: Initial plan

- **WHEN** a version 1 plan has `initial: true`
- **THEN** `propose` writes the cursor with `to`, opens no PR and makes no knowledge commit, and the result action is `none`

#### Scenario: Initial plan while a bot PR is open

- **WHEN** a version 1 plan has `initial: true`, a bot PR for the source is open and `--knowledge-base` is not its head
- **THEN** `propose` writes the cursor and reads neither the knowledge branches nor the checkout

#### Scenario: Nothing changed

- **WHEN** every report page is `unchanged` or `dropped`
- **THEN** no PR is opened or updated and the cursor holds `to`

#### Scenario: Only a restamped page

- **WHEN** a version 2 plan's report has one `restamped` page and every other page `unchanged`
- **THEN** a commit is made, the bot PR is opened or updated, and the cursor holds `to` only after that succeeded

#### Scenario: Partial plan with nothing changed

- **WHEN** a plan with `pages_left` has no `changed`, `created` or `restamped` page
- **THEN** the cursor is checked and not written

### Requirement: Propose result

On success, `propose` SHALL print one JSON document to stdout with `version: 1`, `source`, `bundle`, `from`, `to`, `action` (`opened`, `updated` or `none`), `pr` (number and URL, null when `action` is `none` and no bot PR is open), `commit` (empty when nothing was committed) and `cursor_advanced`.

#### Scenario: Opened PR in the result

- **WHEN** a run opens PR 7
- **THEN** stdout has `action: "opened"`, `pr.number: 7`, the PR URL and `cursor_advanced: true`

### Requirement: Propose telemetry

Each `propose` run SHALL annotate the dispatcher's `propose` span with the source repo, bundle, action, PR number and whether the cursor advanced, and SHALL record the counters `okf.propose.prs.opened`, `okf.propose.prs.updated` and `okf.propose.cursor.advances`, labelled by source repo and bundle. No token, page content or PR body SHALL become an attribute.

#### Scenario: Span and counters

- **WHEN** a run opens a PR with in-memory exporters installed
- **THEN** the `propose` span carries the action and PR number, `okf.propose.prs.opened` and `okf.propose.cursor.advances` are 1 and `okf.propose.prs.updated` is 0

### Requirement: Created pages are new files

Each page the report marks `created` SHALL be a regular file under `--knowledge-dir`, not a symlink, and SHALL be absent from the `--knowledge-base` tree. Otherwise `propose` SHALL exit 1 naming the page before any GitHub write.

#### Scenario: Created page already in the base

- **WHEN** the report marks a page `created` but the base tree has that path
- **THEN** `propose` exits 1 naming the page, and makes no GitHub write

#### Scenario: Created page is a symlink

- **WHEN** the report marks a page `created` and that path under `--knowledge-dir` is a symlink
- **THEN** `propose` exits 1 naming the page, and makes no GitHub write

### Requirement: Reconcile plans take the PR flow

A version 2 plan SHALL take the checkout checks, the commit and the PR open or update even when it is initial or its `from` equals `to`. Afterwards `propose` SHALL create the cursor with `to` when the plan is initial, move it from `from` to `to` when they differ, and leave it when they are equal, with the same compare-and-swap and only after the PR succeeded. A plan with `pages_left` SHALL instead check the cursor and leave it as it is, whether it is missing, behind or diverged. It SHALL NOT list source PRs for a version 2 plan.

#### Scenario: Backfill opens a PR before creating the cursor

- **WHEN** an initial version 2 plan's report has a `created` page
- **THEN** the bot PR is opened first and the cursor is created with `to` after it

#### Scenario: Diverged cursor re-anchored

- **WHEN** a version 2 plan's `from` is a diverged cursor and its report has a `changed` page
- **THEN** the cursor holds `to` only after the bot PR is opened or updated, and still holds `from` when the PR call fails

#### Scenario: Partial plan

- **WHEN** a plan with `pages_left` and a diverged cursor has a `changed` page
- **THEN** the bot PR is opened or updated and the cursor still holds `from`

### Requirement: Reconcile PR body section

The PR body section of a version 2 plan SHALL start with the range marker line, name the reconciled commit and the cursor state, list every page with its result, its reconcile reason and its drop reason, and list the deletion candidates, within "Deletion candidate limits", each with its `source_sha` and `source_paths`, stating that they were not deleted. For a plan with pages left it SHALL say where the cursor stays and how many pages are left, not that the cursor moved. The range marker line SHALL keep its format. `propose` SHALL log each deletion candidate at warn level and SHALL NOT commit, delete or move it.

#### Scenario: Reconcile section with a deletion candidate

- **WHEN** a version 2 plan with one changed page and one deletion candidate is proposed
- **THEN** the section lists the page with its reason and the candidate's path and source paths, and the candidate's file is not part of the commit

#### Scenario: Partial section

- **WHEN** a plan with 3 pages left is proposed
- **THEN** the section says the cursor stays at `from` and that 3 pages are left

### Requirement: Deletion candidate limits

The PR body section of a version 2 plan SHALL list at most 20 source paths per deletion candidate and at most 32,768 bytes of candidates, in the order of the plan. It SHALL say how many paths and how many candidates it leaves out.

#### Scenario: Candidate with many paths

- **WHEN** a deletion candidate has 1,500 `source_paths`
- **THEN** the section lists the first 20 and says that 1,480 more exist

#### Scenario: Many candidates

- **WHEN** the lines of 100 deletion candidates are longer than 32,768 bytes
- **THEN** the section lists the first ones that fit and says how many more there are

### Requirement: Re-stamped pages are listed apart

The PR body section of a version 2 plan SHALL list each page whose result is `restamped` apart from the other pages, under "Provenance refreshed, content unchanged", with its reconcile reason, and SHALL NOT list it with the other pages' results.

#### Scenario: Reconcile section with a restamped page

- **WHEN** a version 2 plan with one changed page and one restamped page is proposed
- **THEN** the changed page is listed under the pages and the restamped page under "Provenance refreshed, content unchanged", with its reconcile reason

### Requirement: Bot PR merge state

The controller SHALL read the `mergeable_state` of the open bot PR through `GET /repos/{owner}/{repo}/pulls/{n}` at the start of a run, before the knowledge checkout is made. While GitHub answers `unknown` the read SHALL be retried at most four more times with a doubling delay starting at 500 ms, and a state that is still `unknown` SHALL be treated as unknown: the run SHALL carry on as if no state had been read. Only `behind` and `dirty` SHALL trigger a repair. No git binary SHALL be used.

#### Scenario: State resolves after retries

- **WHEN** the first two reads of the PR answer `unknown` and the third answers `behind`
- **THEN** the run treats the PR as `behind`

#### Scenario: State never resolves

- **WHEN** every read answers `unknown`
- **THEN** the run makes five reads, repairs nothing and carries on on the PR's head

#### Scenario: Clean PR

- **WHEN** the PR is `clean`
- **THEN** no update-branch call and no regeneration happens

### Requirement: Behind PR is updated

For a PR whose state is `behind`, the controller SHALL call `PUT /repos/{owner}/{repo}/pulls/{n}/update-branch` with `expected_head_sha` set to the head the run read, make no model call for it, wait until the PR's head differs from the old head (bounded as the merge-state read is), and check out and plan on the new head. A 422 answer, or a head that does not move, SHALL fail the run before any other GitHub write.

#### Scenario: Behind PR

- **WHEN** the bot PR is `behind` and the default branch has a commit the branch lacks
- **THEN** one update-branch request carries the old head as `expected_head_sha`, no model call is made for it and the run continues with the new head as the knowledge base

#### Scenario: Head moved

- **WHEN** another push moved the bot branch after the run read its head and update-branch answers 422
- **THEN** the run fails and the cursor is unchanged

### Requirement: Conflicting pages are found from the git trees

For a PR whose state is `dirty`, the controller SHALL read, with the REST git data and compare APIs only, the trees of the default branch head D, the PR head H and their merge base B. A path is changed by a side when its entry (mode and blob, or absence) differs between B and that side's commit. A path SHALL conflict when both sides changed it and its entries at D and H differ.

#### Scenario: Pages changed on both sides

- **WHEN** the bot branch and the default branch both changed `docs/a.md` differently, only the bot branch changed `docs/b.md`, and only the default branch changed `docs/c.md`
- **THEN** exactly `docs/a.md` conflicts

#### Scenario: Same change on both sides

- **WHEN** both sides changed a page to identical content
- **THEN** the page is not a conflict

### Requirement: Conflicting PR is regenerated

When pages conflict, the controller SHALL regenerate them in a checkout of D and SHALL NOT read or write the cursor. The range of the PR is `FROM..TO`, where `FROM` is the start of the first `<!-- okf:range FROM..TO -->` marker of the PR body and `TO` the end of the last. When the range can be used, the controller SHALL run `plan.Build` over it and `write` for only the conflicting pages. The range cannot be used when the body holds a section written by `reconcile`, records omitted ranges, has a range without a start or has ranges that do not chain, or when `plan.Build` reports it incomplete or diverged. The controller SHALL then run `reconcile.Build` at `TO`, restricted to the conflicting pages and with the default branch's routing map, and `write` for that plan, without counting it as a reconcile run. A conflicting route target that is not planned, because D's version is current at `TO`, no routed path of it exists there, or its `source_sha` is ahead of `TO`, SHALL keep D's version. On either path at most `maxPages` `update` and `create` pages, the first in path order, SHALL be given to `write`; the others keep D's version. The page's content at D SHALL be the base the model updates.

#### Scenario: Whole range

- **WHEN** the PR body holds the ranges `A..B` and `B..C` and `docs/a.md` conflicts
- **THEN** `write` runs for `docs/a.md` over `A..C`

#### Scenario: Range cannot be used

- **WHEN** the PR body holds a section written by `reconcile` that ends at `C` and `docs/a.md` conflicts
- **THEN** `docs/a.md` is reconciled at `C` and `write` runs for it only

#### Scenario: Page ahead of the range end

- **WHEN** a conflicting page's `source_sha` on the default branch is ahead of `C`
- **THEN** no model call is made for it and it keeps the default branch's version

#### Scenario: Over the page limit

- **WHEN** 3 pages conflict and `maxPages` is 2
- **THEN** `write` runs for the first 2 in path order and the third keeps the default branch's version

### Requirement: Regeneration commit

The controller SHALL create a commit whose parents are D and H and whose tree is D's tree, with H's entry or deletion for each path only the bot branch changed, and the regenerated content of each conflicting page that `write` reported `changed`, `restamped` or `created`; any other conflicting page keeps D's version. A `dirty` PR with no conflicting page SHALL get the same commit without a model call, whatever its body records. The commit message SHALL name the range only when the pages were regenerated over it.

#### Scenario: Conflicting page regenerated

- **WHEN** only `docs/a.md` conflicts, the bot branch alone changed `docs/b.md` and the default branch alone changed `docs/c.md`
- **THEN** `write` runs for `docs/a.md` only, over the PR's whole range; the new commit has parents D and H; `docs/a.md` holds the regenerated page, `docs/b.md` the bot branch's version and `docs/c.md` the default branch's

#### Scenario: Human-edited page

- **WHEN** a human edited a page on the default branch after the bot branch was created and the bot branch edited it too
- **THEN** the model receives the human's version of the page as the current page, and the regenerated page carries the new provenance

#### Scenario: Regeneration dropped

- **WHEN** `write` reports a conflicting page `unchanged` or `dropped`
- **THEN** the page keeps the default branch's version in the new commit and the PR body note says so

#### Scenario: Page restamped

- **WHEN** `write` reports a conflicting page `restamped`
- **THEN** the new commit holds the page with its refreshed provenance

#### Scenario: No conflict, unusable range

- **WHEN** a `dirty` PR with no conflicting page holds a section written by `reconcile`
- **THEN** the merge commit is pushed without a model call

### Requirement: Regeneration is published without force

The controller SHALL move the bot branch to the regeneration commit with `force: false`, append a note to the PR body, without a range marker, listing every conflicting page with its result, why a page kept the default branch's version, and whether the pages were regenerated over the range or from their provenance at a commit, and continue the run on the new head, so the PR keeps its number and review history.

#### Scenario: Branch moved during the repair

- **WHEN** the bot branch moved after the repair read its head
- **THEN** moving the branch is refused as not a fast-forward, the run fails and the cursor is unchanged

### Requirement: Regeneration refusals

A repair without a rebuild request SHALL fail the run, with a message naming the PR and the reason and before any write, when pages conflict and the PR body has no range marker, when the end commit of the range needed for a regeneration does not resolve, or when a conflicting path is not a page of the range's plan or, for a regeneration from provenance, not a route target of the source.

#### Scenario: No range marker

- **WHEN** pages conflict and the PR body has no range marker
- **THEN** the run fails, nothing is written and the message names the PR

#### Scenario: End commit gone

- **WHEN** the end commit of the PR's last range no longer resolves
- **THEN** the run fails and nothing is written

#### Scenario: Not a route target

- **WHEN** a conflicting path is an `index.md` the source does not route
- **THEN** the run fails and nothing is written

#### Scenario: Omitted ranges

- **WHEN** the PR body holds a note that earlier ranges were omitted and a range marker
- **THEN** the conflicting pages are regenerated from their provenance at the end of the last range

#### Scenario: Reconcile section

- **WHEN** the PR body holds a section written by `reconcile`
- **THEN** the conflicting pages are regenerated from their provenance at the end of the last range

### Requirement: Repair telemetry

Each update-branch call, each conflict regeneration and each rebuild SHALL add 1 to the counter `okf.propose.prs.repaired`, labelled by source repo and by the attribute `okf.propose.repair` with the value `update_branch`, `regenerate` or `rebuild`. The counters `okf.propose.prs.opened` and `okf.propose.prs.updated` SHALL NOT count a repair.

#### Scenario: Counter on regeneration

- **WHEN** a run regenerates a conflicting PR
- **THEN** `okf.propose.prs.repaired` is 1 with `okf.propose.repair=regenerate`

#### Scenario: Counter on a rebuild

- **WHEN** a run rebuilds a PR, conflicting or not
- **THEN** `okf.propose.prs.repaired` is 1 with `okf.propose.repair=rebuild`

### Requirement: Rebuild box

The rebuild box SHALL be the task list item `- [ ] <!-- okf:rebase -->If you want to rebase/regenerate this PR, check this box`, followed by a statement that a rebuild replaces manual edits on the branch, and SHALL stand before the first range marker. The marker `<!-- okf:rebase -->` identifies it, whatever its text. `[x]` and `[X]` SHALL both count as ticked. A box after the first range marker SHALL be ignored.

#### Scenario: Ticked box

- **WHEN** the box before the first range marker is `[x]` or `[X]`, with LF or CRLF line endings
- **THEN** a rebuild is requested

#### Scenario: Box in a section

- **WHEN** a ticked item with the marker stands only below a range marker
- **THEN** no rebuild is requested

### Requirement: Rebuild on request

A rebuild SHALL first set the box to empty. It SHALL fail without a model call when that edit fails, and SHALL stop without one, as a run whose knowledge repo moved, when the PR is no longer open. It SHALL refuse a body without a range marker and SHALL NOT read or write the cursor.

#### Scenario: PR closed

- **WHEN** the PR is closed or merged when the box is unticked
- **THEN** no model call is made and the run is retried soon

#### Scenario: Nothing to rebuild from

- **WHEN** the box is ticked in a body without a range marker
- **THEN** the rebuild fails without a model call and the box is empty

### Requirement: Rebuild commit

A rebuild SHALL create a commit whose parents are the default branch head D and the PR's head H, whose tree is D's tree with the rebuilt pages, and move the bot branch to it with `force: false`. Every other change of the bot branch SHALL be dropped, also at a path that is not a routed page.

#### Scenario: Manual edits

- **WHEN** someone edited a page by hand on the bot branch and pushed a file that is not a page, and the PR is rebuilt
- **THEN** the page holds the rebuilt text, the file is gone and the note names it

#### Scenario: Push during the rebuild

- **WHEN** the bot branch moves while the model writes
- **THEN** the fast-forward is refused, the push is kept and the rebuild fails

### Requirement: Rebuild note

After the commit a rebuild SHALL read the body again and append a note, without a range marker, that names each page with what happened to it and each dropped path. It SHALL keep every section and range marker of the body. A list too long for the room left in the body SHALL be cut and the rest counted. When even the shortest note does not fit, the body SHALL stay as it is and the controller SHALL log that.

#### Scenario: Body nearly full

- **WHEN** the body has less room left than the lists of the note need
- **THEN** the lists are cut to that room and the range of the PR stays the same

#### Scenario: Tick during the rebuild

- **WHEN** someone changes the text of the body and ticks the box again while the model writes
- **THEN** both are kept, and the next run rebuilds the PR once more

### Requirement: Pages of a rebuild

When the PR's range can be used, a rebuild SHALL write all pages of `plan.Build` over it, with the default branch's routing map. Otherwise it SHALL reconcile, at the end of the last range, the paths the PR changed against the merge base that are route targets of the source, also those that are current there. A page ahead of that commit SHALL be left out.

#### Scenario: Route added

- **WHEN** a route that matches the PR's range was added to the default branch's routing map after the PR was opened
- **THEN** the rebuilt PR holds that page

#### Scenario: Route removed

- **WHEN** the route of a page of the PR was removed since
- **THEN** the page has D's version and the note names it as dropped from the PR

#### Scenario: Reconcile PR

- **WHEN** the body holds a section written by `reconcile` that ends at `C` and a page of the PR is current at `C` on D
- **THEN** the page is written again from its whole source files at `C`

### Requirement: Pages a rebuild does not write

At most `maxPages` `update` and `create` pages, the first in path order, SHALL be given to `write`. A page over that limit, or that `write` drops, SHALL keep H's version when only the bot branch changed it, and D's version otherwise. Any other page that was not written SHALL have D's version. Only pages left at D's version because they were dropped or over the limit SHALL be reported as dropped. When a page keeps H's version, no plan SHALL be returned for the new head.

#### Scenario: Rebuild over the page limit

- **WHEN** a PR changed 3 pages, none of which conflicts, and `maxPages` is 2
- **THEN** the first 2 are rebuilt, the third keeps H's version and is not reported as dropped

#### Scenario: Conflicting page dropped

- **WHEN** `write` drops a page both branches changed
- **THEN** the page has D's version and is reported as dropped

### Requirement: Failed rebuild

When a rebuild fails after the box was emptied and before its commit is on the branch, the controller SHALL append a note with the reason to the current body and fail the run as a failed repair does. The reason SHALL be redacted, shortened and rendered so that it forms no marker, checkbox, mention or link. The note SHALL NOT remove a section of the body. When it cannot be written or does not fit, that SHALL be logged and the first error returned.

#### Scenario: Model endpoint down

- **WHEN** the model call of a rebuild fails
- **THEN** the box is empty, the body holds the reason, the branch did not move and the next run does not rebuild

#### Scenario: Hostile reason

- **WHEN** the error text holds a range marker, a ticked rebuild box, a mention and a link
- **THEN** the note adds no range and requests no rebuild, and the text is shown as code

#### Scenario: Note fails

- **WHEN** the model call fails and the edit of the body fails too
- **THEN** the run reports the model error
