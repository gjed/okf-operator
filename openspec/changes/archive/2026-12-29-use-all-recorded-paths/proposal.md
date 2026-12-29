# Proposal

## Why

`write` stamps `source_paths` with the paths of one update, but `reconcile` reads it as every path the page is built from. After an update from one file, a page can be reported as a deletion candidate while its other sources still exist, and renaming one of those gives the reason `stale` instead of `rename` ([#97](https://github.com/gjed/okf-operator/issues/97)).

This is a fix to the released `reconcile` command, outside the phases of the plan.

## What Changes

- `reconcile` looks for deletion candidates and renames in the union of `source_paths` and `routed_paths`.
- A deletion candidate lists that union under its existing key `source_paths`.
- The bot PR body lists at most 20 source paths per deletion candidate and at most 32 KiB of candidates, and counts the rest.
- The provenance spec says that `source_paths` covers the page's last update.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `reconcile`: which pages are deletion candidates, the paths a candidate lists, and when the reason is `rename`.
- `provenance`: what `source_paths` holds.
- `knowledge-proposal`: how much of the deletion candidates the PR body lists.

## Impact

`internal/reconcile`, `internal/propose`, `docs/reconcile.md`, `docs/write.md` and `README.md`. The keys of the plan do not change. The bot PR body can list more paths for a deletion candidate.
