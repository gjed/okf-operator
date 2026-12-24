# Design

## Context

`propose.Repair` needs the PR's whole range for `plan.Build`. `reconcile.Build` plans pages from their provenance and needs only an end commit.

## Decisions

- `reconcile.Deps.Only` restricts the plan before any page is read or compared, so an unrelated page can neither fail a repair nor cost a call.
- The end commit is the end of the PR's last range marker, passed to `reconcile.Build` through a fixed cursor, so the real cursor is not read.
- The page limit is applied by the controller to the plan of either path, so both behave alike.
- A head regenerated from provenance has no plan, so it is never gated from a remembered one.

## Risks

- A page left over the limit stays at its old `source_sha` until the next reconcile; `status.droppedPages` lists it.
