# Proposal

## Why

Every source repo needs its own entry in `.kb/routing.yaml`, also when all of them follow the same pattern. Without an entry a repo gets an empty plan, so finding repos automatically (issue #96) would change nothing. This is the first step of that issue: a default entry for repos that have none. It extends the routing map of the v0.1 release.

## What Changes

- The routing map takes an optional top-level key `default`, with the keys of a source entry except `repo`. It covers every source repo without an entry of its own.
- `{repo}` and `{owner}` in a default page are replaced with the repo's name and owner in lower case. Each fills a whole path segment.
- An entry in `sources` replaces the default completely.
- A repo whose default page would not be a concept page, such as `index.md`, is not covered.
- The map stays at version 1. A build without this change refuses the new key, so it is upgraded first. A map without `default` behaves as before.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `routing`: the new "Default entry", "Default entry validation", "Placeholders fill a whole path segment" and "Repos the default does not cover".
- `change-plan`: "Source not in routing map".
- `reconcile`: "One onboarded source per run".

## Impact

`internal/routing`, `docs/routing.md` and `examples/routing.yaml`. The callers of the lookup, the CRDs, the CLI flags and the plan format do not change. Finding repos and creating `Source`s is a later change.
