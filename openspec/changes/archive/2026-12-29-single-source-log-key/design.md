# Design

## Context

`slog` writes the attributes bound to a logger and those of the record one after the other and does not remove duplicate keys. The controller binds `source`, `knowledge_repo` and `mode` to the logger of a run. The CLI binds nothing, so the stages add `source` themselves, on some lines only.

## Goals / Non-Goals

**Goals:** `source` is written in one place per entry point, and every stage line has it.

**Non-Goals:** `gate` and `approve`, which log no `source`. The lines of the controller outside a run, whose `source` is the `namespace/name` of the `Source` object.

## Decisions

- Bind the key in the CLI commands instead of dropping it from the controller's logger. The other way round, every stage line without `source` would have to add it, and a new line could forget it.
- `plan` and `reconcile` bind the value of `--source`. `write`, `propose` and `review` bind the `source` of the plan, once it is decoded. Nothing is logged before that.
- Bind on the logger that already redacts, so every line is still redacted.
- No handler that removes duplicate keys: it would hide the next duplicate instead of preventing it. A test over the log of whole runs finds it.

## Risks / Trade-offs

- `plan` and `reconcile` log the spelling given in `--source`, not the one in the routing map. They differ at most in case, and the controller already logs the spelling of its `Source`.
