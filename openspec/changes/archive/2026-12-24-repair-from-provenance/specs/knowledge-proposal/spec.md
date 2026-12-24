# knowledge-proposal spec delta

## MODIFIED Requirements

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

The repair SHALL fail the run, with a message naming the PR and the reason and before any write, when pages conflict and the PR body has no range marker, when the end commit of the range needed for a regeneration does not resolve, or when a conflicting path is not a page of the range's plan or, for a regeneration from provenance, not a route target of the source.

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
