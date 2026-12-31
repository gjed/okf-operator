# Design

## Context

`propose.Repair` rebuilds the conflicting pages of a `dirty` PR on the default branch head D and pushes one commit with the parents D and H, the PR's head. A rebuild needs the same steps for all pages, a different tree and a trigger that people control.

## Goals / Non-Goals

**Goals:** one tick causes one rebuild, whatever fails; a rebuild is a repair of all pages, not a second pipeline; text from the source repo or the model endpoint can never tick the box.

**Non-Goals:** a box in the PRs of the `propose` command, which nothing would read; a shorter wait between two batches of a reconcile; a change to a repair nobody asked for.

## Decisions

- **The marker identifies the box, and only above the first range marker.** People may change the text. The sections below hold paths of the source repo.
- **Untick first.** Unticking after the rebuild would call the model again after every crash or restart. A tick that is lost costs a second click.
- **Read the description again before the last edit.** The model needs minutes, and an edit replaces the whole description. A tick found then stays for the next run.
- **D's tree plus the rebuilt pages.** Keeping the bot-only changes, as a repair does, would keep the manual edits that the rebuild is asked to replace.
- **A page over the limit or dropped by `write` keeps H's version.** A reconcile PR can hold more than `maxPages` pages, and later batches do not come back to finished ones, so D's version would silently undo them. A person may have edited such a page, so no plan describes the head and nothing is approved.
- **Current pages are planned on request only.** `reconcile` skips them to save tokens. The option works together with `Only`, so a scheduled reconcile cannot use it by accident.
- **A path that is not a routed page is dropped, not refused.** A repair refuses it because it can not merge it. A rebuild replaces it on purpose and names it.
- **The webhook checks the branch, not the author.** The run finds the bot PR by its branch as well. A tick on any other PR starts a run that finds nothing to rebuild.
- **The reason of a failure is one inline code span**, redacted, on one line and without comment openers, so that it forms no marker, checkbox, mention or link.

## Risks / Trade-offs

- [Anyone who may edit the description can spend up to `maxPages` pages and one review per tick] → documented; GitHub limits it to people with write access and the PR's author, which is the App.
- [A tick set while a conflict repair writes is overwritten by the repair's note] → that repair stays as it is; tick again.
- [A tick between two batches waits up to 5 minutes] → documented.
