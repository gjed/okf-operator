# Design

## Context

`propose` commits onto the open bot PR's head, or onto the default branch head when no PR is open. The pages were written in a checkout of an earlier commit. The lock per knowledge repo keeps two runs apart, not a run and a merge.

## Goals / Non-Goals

**Goals:** no model call is repeated for a merge that does not concern the run; the cursor never passes pages that do not reach the default branch; one rule for every cause.

**Non-Goals:** merging a page both sides changed; a quick retry of a bot PR repair that loses a race; a change to the reconcile schedule.

## Decisions

- **Compare trees, not histories.** The entries of the plan's pages and of `.kb/` in the two trees say whether the run read the same input. This needs no compare API call, and it covers a squash merge of the source's own PR, where the histories diverge.
- **Every page of the plan counts, whatever its result.** `unchanged` and `dropped` were decided on the old page too, and the cursor moves past them.
- **Reference pages do not count.** `write` shows the model a few pages of the same type as examples of style. Comparing them would refuse runs over merges that do not make the page wrong.
- **The checkout is verified against its own commit.** Only the parent of the new commit changes, so a tampered checkout is still found.
- **One recognisable error**, `propose.ErrHeadMoved`, for a refused comparison, a PR that is no longer open and a refused fast-forward. In all three the next run starts from a new head.
- **State from the answer to the PR update.** GitHub returns the PR with its state when the body is updated, so no extra read is needed. If the merge lands after that answer, it includes the commit, which is already on the branch.
- **A failed reconcile stays a failed reconcile.** The quick next run is a `plan` and the reconcile waits for its own backoff. A reconcile can send up to `maxPages` pages to the model, and its spacing bounds that bill.
- **The count is in memory.** A restart runs every `Source` at once anyway, so a status field would add nothing.

## Risks / Trade-offs

- [A 422 for a fast-forward can have another cause, such as branch protection] → the run fails with GitHub's message as before, and the retries back off to the usual interval.
- [A commit stays on the branch of a merged PR] → the next run resets that branch, as it does for any leftover one.
