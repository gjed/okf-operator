# Design

## Context

`plan`, `reconcile` and `gate` all get a repo's entry from one lookup on the parsed map and stop when it returns nothing. `gate` compares the bundle of the plan with the one from that lookup.

## Goals / Non-Goals

**Goals:** the three callers work with the default without a change of their own; a default can never write outside its bundle or to a file that is not a concept page.

**Non-Goals:** finding repos; merging the default with an explicit entry; several defaults, for example one per owner.

## Decisions

- **The default is in the routing map, not on a cluster resource.** `gate` reads the map at the PR's base commit and the CLI has no cluster, so both see the same routes as the controller.
- **The lookup fills in the default.** It returns a new entry each time, so one repo's pages never show up in another's and the parsed map stays as it was read.
- **An own type without `repo`.** Strict decoding then refuses `repo` under `default` by itself. The rules both kinds of entry follow are checked by one function.
- **Lower case in pages.** GitHub ignores case in names, so two spellings of one repo must not give two pages. The entry keeps the spelling it was asked for, because cursors are stored under it.
- **Version 1 stays.** A new version would break every existing map. Older builds already refuse unknown keys, so they fail with a clear error instead of ignoring the default.
- **A type is required.** Without one a missing page is never created, and nobody creates pages by hand for repos they did not list.
- **A placeholder fills a whole path segment.** Next to other text, `web` and `web-api` could share a page and overwrite each other's content in turn. Repo and owner names hold no `/`, so a whole segment keeps them apart. The rule also refuses single pages that would be safe, such as `repos/kb-{repo}.md`; `repos/kb/{repo}.md` does the same.
- **A repo the default cannot cover is treated as unknown.** It is only known when the repo is looked up, so it cannot fail loading. If one page of several is not usable, the repo is not covered at all: a partial default would be hard to notice.

## Risks / Trade-offs

- [Two repos of the same name and different owners write to one page] → documented; `{owner}` in the page separates them.
- [Two routes that put `{owner}` and `{repo}` in different places, such as `repos/{repo}/api.md` and `repos/{owner}/{repo}.md`, can still give two repos one page] → documented; pages that start with the same segments avoid it.
- [Adding a default starts pages for `Source`s that had no entry] → documented; it is the purpose of the key.
- [A page that is reserved for every repo, such as `repos/{repo}/index.md`, loads and covers nothing] → documented; the log says `source not onboarded`.

## Migration Plan

Upgrade the controller, and the CLI where it is used, then add `default`. To go back, remove `default` before downgrading. Pages it created stay.
