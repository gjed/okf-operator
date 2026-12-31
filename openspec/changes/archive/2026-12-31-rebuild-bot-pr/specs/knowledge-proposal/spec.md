# Knowledge proposal

## MODIFIED Requirements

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

## ADDED Requirements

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
