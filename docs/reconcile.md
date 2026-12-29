# Reconciling a source

`reconcile` plans every routed page of one source repo against the source tree at one commit, instead of the files changed since the cursor. Use it to:

- backfill a newly onboarded source, whose first `plan` only anchors the cursor;
- recover when `plan` exits 1 because the cursor diverged (force-push, history rewrite) or the range lists 300 or more files;
- refresh pages that fell behind: a source file was renamed, a route now covers files the page never saw, or an earlier run dropped the page.

It calls no model and writes nothing. Its output is a plan of `version: 2`, which `write` and `propose` take like a `plan` output.

## How pages are chosen

`reconcile` lists the source tree at `to` (`--to`, default the source default branch HEAD) with the recursive git trees API and routes every file through `.kb/routing.yaml`. A truncated listing exits 1, because a partial tree would make routed pages look deleted. The compare API is only used to refine a page that is already selected, so the 300-file limit of `plan` does not apply.

The pages considered are the route targets of the source and every `.md` page of the bundle whose provenance `source_repo` is the source.

| Page                                                                         | Planned as                                                                      |
| ---------------------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| Routed files exist, page missing                                             | `create` (route has a `type`) or `missing`, reason `backfill`, evidence `files` |
| Routed files exist, page has no frontmatter, no `source_sha` or another repo | `update`, reason `backfill`, evidence `files`                                   |
| `source_sha` has diverged from `to`                                          | `update`, reason `backfill`, evidence `files`                                   |
| A routed file is not in `routed_paths` and was not added since `source_sha`  | `update`, reason `widened`, evidence `files`, or `hunks` with `whole_paths`     |
| `source_sha` is an ancestor and routed files changed since                   | `update`, reason `stale` (or `rename`), evidence `hunks` from `source_sha`      |
| As above, but the compare lists 300 or more files                            | `update`, reason `stale`, evidence `files`                                      |
| `source_sha` equals `to`, or no routed file changed since, and none is new   | Not planned                                                                     |
| No route matches a file at `to` and no recorded path exists                  | Deletion candidate                                                              |

A page the model leaves unchanged is not planned again: `write` re-stamps its provenance to `to` and records its `routed_paths`, so the next `reconcile` finds it current. See [Writing pages](write.md#pages-the-model-leaves-unchanged). The re-stamp is a frontmatter-only change in the bot PR, listed apart under "Provenance refreshed, content unchanged". Like every reconcile PR, it goes to a human.

A cursor or a page `source_sha` that is ahead of `to` exits 1: `reconcile` never moves either back to an older commit, so pass a `--to` at or after the cursor.

A page's recorded paths are its `source_paths` and `routed_paths` together. `source_paths` alone covers only the last update, and `routed_paths` can leave out a file whose change was dropped. A page without `routed_paths` has only its `source_paths`.

Reason `rename` means the compare reports one of the page's recorded paths as the previous name of a renamed file. A route target whose frontmatter is malformed exits 1; other malformed bundle pages are skipped with a log line.

### Widened routes

Provenance `source_paths` holds only the files of the last run, so it cannot tell that a route now covers more files. Provenance `routed_paths` records the source files the page reflects at its `source_sha`. A file routed to the page at `to` is new to it when it is missing from `routed_paths`, unless the patch since `source_sha` holds all of it: it was added, or renamed from a listed file. A page with a new file is planned with reason `widened`, even when its `source_sha` equals `to`. This covers a widened route and a change that a run dropped before a later run updated the page; see [Provenance](write.md#provenance). Its `source_paths` are the new files plus the routed files that changed since `source_sha`; the files it already reflects and that did not change are not sent.

The new files go whole, also when they changed since `source_sha`, because the page never saw the content their patch starts from. The other changed files go as their patch: the entry then has evidence `hunks` with the page's `source_sha` as `base`, and `whole_paths` lists the new files. When the patch of a changed file is missing or larger than the file, `write` sends that file whole too. Without such a changed file the evidence is `files`.

`widened` takes precedence over `stale` and `rename`, except when a file the route covers was removed or renamed away since `source_sha`: only hunks show a deletion, so the page is planned as `stale` or `rename` and its entry's `routed_paths` leave out the new files, which the next run plans as `widened`. A file added since `source_sha` is a change, not a widening, so it gives `stale` with its patch.

Pages written before `routed_paths` existed have none. Their routed set is unknown, so they are never planned as `widened` and are chosen exactly as before. The next `write` of such a page from a reconcile plan records the routed set at `to`. A route widened before that write is therefore not detected; to force a refresh, remove the page's `source_sha` so that `reconcile` backfills it.

## Plan version 2

```json
{
  "version": 2,
  "source": "cli/cli",
  "bundle": "tools",
  "from": "",
  "to": "0536d5e5288458c696ccbeac0e68d87128300069",
  "initial": true,
  "changed_paths": [],
  "pages": [
    { "path": "tools/gh/api.md", "state": "update", "type": "", "source_paths": ["pkg/cmd/api/api.go"] }
  ],
  "unrouted": [],
  "excluded": [],
  "reconcile": {
    "cursor": "missing",
    "pages": [
      { "path": "tools/gh/api.md", "reason": "stale", "evidence": "hunks", "base": "f7fd1d490b7edbccc21e0349ad16f09b6af08637", "routed_paths": ["pkg/cmd/api/api.go", "pkg/cmd/api/http.go"] }
    ],
    "deletion_candidates": [
      { "path": "tools/gh/legacy.md", "source_sha": "3e6aeafb1b796b862389c1abe4deba5e60fa0b01", "source_paths": ["legacy/main.go"] }
    ]
  }
}
```

Every version 1 key keeps its meaning. `from` is the cursor `reconcile` read, empty when there is none, and `initial` is true exactly then. `changed_paths`, `unrouted` and `excluded` are always empty. The `reconcile` object holds:

| Key                   | Meaning                                                                                                                         |
| --------------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `cursor`              | `missing`, `head` (at `to`), `ancestor` (behind `to`) or `diverged` (diverged from `to`)                                        |
| `pages`               | One entry per plan page: `reason` (`backfill`, `stale`, `rename`, `widened`), `evidence`, `base`, `whole_paths`, `routed_paths` |
| `deletion_candidates` | Pages whose sources are gone, with their `source_sha` and, as `source_paths`, all their recorded paths                          |
| `pages_left`          | Only in a partial plan: the pages left to later batches                                                                         |

The [controller](controller.md#batches) limits a plan to `maxPages` `update` and `create` pages and continues after the last one in its next run. Such a partial plan carries `pages_left`, and `propose` leaves the cursor where it is. The `reconcile` command has no limit, so it never prints the key, and a `write` older than the key rejects a plan that carries it.

`routed_paths` lists every source file routed to the page at `to`; `write` stamps it as the page's provenance `routed_paths`. Plans printed before it existed omit it and keep their digest, but a `write` older than this key rejects a plan that carries it.

`evidence: hunks` makes `write` send the compare patches of `base..to` for the page's `source_paths`. `evidence: files` makes it send the whole files at `to` instead; see [Writing pages](write.md#reconcile-plans). Version 2 prompts carry no source PR context.

`whole_paths` is set only on a `widened` page with evidence `hunks`: `write` sends these source paths as whole files at `to`, and the patches of the others, or [the whole file](#widened-routes) where the patch is missing or larger. An entry without the key has one kind of evidence for all its source paths, as in plans printed before it existed. A `write` older than the key rejects a plan that carries it.

`plan` keeps printing version 1. A `write` or `propose` older than `reconcile` rejects version 2 with a version error, and `gate` and `review` reject it on purpose: a reconcile PR always goes to a human.

## Deletion candidates

A deletion candidate is never deleted or moved. It is listed in the `reconcile` output, in the reconcile section of the bot PR body, and in a warning `propose` logs. When no page changed, `propose` opens no PR, so the output and the log are the only places it appears. The PR body lists at most 20 source paths per candidate and at most 32 KiB of candidates, and counts the rest. The log names every candidate, and the plan holds every path. Remove the page or fix its route by hand.

## Running it

Use the same checkout rule as `plan`: the open bot PR's branch for the source, else the default branch, with the default branch's routing map.

```bash
branch=$(gh pr list -R acme/kb --head okf/acme/api --json headRefName --jq '.[0].headRefName // empty')
git -C kb fetch origin && git -C kb checkout --detach "origin/${branch:-main}"
git -C kb show origin/main:.kb/routing.yaml > routing.yaml

okf-operator reconcile --source acme/api --knowledge-repo acme/kb --knowledge-dir ./kb --routing routing.yaml > plan.json
okf-operator write --plan plan.json --knowledge-dir ./kb --max-pages 50 > report.json
okf-operator propose --plan plan.json --report report.json \
  --knowledge-repo acme/kb --knowledge-dir ./kb --knowledge-base "$(git -C kb rev-parse HEAD)"
```

A backfill can plan many pages, and pages with evidence `files` carry whole source files, so raise `--max-pages` and `--max-tokens-per-page` as needed. A run over `--max-pages` exits 1 before any model call. A page over `--max-tokens-per-page` is dropped with `over_budget` and the others are written; see [Budget](write.md#budget).

`propose` then commits the pages, opens or updates the bot PR, and moves the cursor from `from` to `to`; see [Operator state](state.md#re-anchoring). The controller does not need a raised limit: it reconciles [in batches](controller.md#batches).

## Telemetry

`reconcile` annotates the dispatcher's `reconcile` span with `okf.source.repo`, `okf.bundle`, `okf.reconcile.from`, `okf.reconcile.to`, `okf.reconcile.cursor`, `okf.reconcile.re_anchor`, `okf.reconcile.deletion_candidates` and `okf.reconcile.pages.<reason>`. It adds the counters `okf.reconcile.pages` (attribute `okf.reconcile.reason`), `okf.reconcile.deletion_candidates` and `okf.reconcile.re_anchors`, labelled by source repo and bundle. A re-anchor is counted when it is planned, for a reconcile in batches with the last one; `propose` reports whether the cursor moved.
