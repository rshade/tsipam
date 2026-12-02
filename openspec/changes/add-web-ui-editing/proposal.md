# Proposal: Edit the registry from the web UI

## Why

The web UI shows the registry but cannot change it, so a person who finds a
wrong owner or a stale pool has to leave the page and compose a command. The
UI is also unreachable today: no command serves it. And no command can correct
a reservation: a repeat `reserve` cannot clear a field or move a reservation to
another site, Service, or device without releasing it first.

## What Changes

The owner decided the following on 2026-11-30.

- **`update` commands.** `site-id`, `subnet`, `service`, `port`, `tenant`, and
  `space` gain `update`. It sets and clears metadata, and for a reservation can
  move it to another site ID, Service, or device. A pool keeps its site and
  ticket. It never changes the key and
  never creates one. Reassigning needs approval, as a release does.
- **Preconditions.** Update and removal API methods accept an optional
  precondition, so a form that shows old state cannot overwrite or remove a
  newer one.
- **Web editing.** The UI gains forms for every registry write the CLI has:
  reserve, allocate, update, release, tenant and space commands, site mappings,
  and live sources. Removals and reassignments show a rehearsed preview and ask
  for confirmation. There is still no JavaScript. A sanitized UI offers no
  editing.
- **`tsipam ui`.** A new foreground command serves the web UI, with editing, on
  a loopback address for one registry tailnet, until it is interrupted. It
  protects itself with a per-run host name and secret, a `Host` check, and
  refusal of cross-origin writes.
- **Boundary change.** `CONTEXT.md` allows `tsipam serve` as the only
  long-running process that listens, and calls the web UI read-only. It gains
  `tsipam ui` as a second, conditioned exception, and drops "read-only".
- **Server mode later.** `tsipam serve` does not exist yet. This change revises
  the `add-serve-tsnet` and `add-server-observability` plans, so that served
  pages edit under the caller's grants. It implements nothing of either.

Not included: `registry import` from the UI (the command does not exist yet),
renaming a tenant, space, or source, changing a source in place, and scheduled
drift in `tsipam ui`.

## Capabilities

### New Capabilities

- `registry-update`: changing an existing reservation's metadata or assignment,
  with approval, rehearsal, history, and preconditions.
- `web-ui-editing`: the forms that change a registry, their confirmation,
  refusals, request protections, and when they are offered.
- `local-web-ui`: `tsipam ui`, its loopback listener, access protection,
  registry selection, and lifecycle.

### Modified Capabilities

- `mcp-server`: `ui` is not a tool, the `update` commands are, and a reassigning
  call needs approval.
- `error-envelope`: a `ui` that fails after printing its address keeps that
  result on stdout. `add-registry-export-import` modifies the same requirement,
  so whichever change is archived second rebases its delta.
- `schema`: the catalog gains the update commands, `ui`, and their flags.

## Impact

- **Order.** `add-address-spaces` (PRs #67, #70) and `add-live-sources` (PRs
  #73, #75), whose records the UI edits, are merged and archived. Needs neither
  `add-serve-tsnet` nor `add-server-observability`, apart from the read-only
  pages already merged (#68).
- **Code.** `internal/registry` and its tests, `internal/ipamsvc`, `design/`
  and `gen/`, `internal/webui`, a new `internal/localui`, and `cmd/tsipam`.
- **API and CLI.** Six `update` methods and commands, `ui`, an optional
  precondition on update and removal methods, and one new goa error.
- **Storage.** No format or schema change. An update is recorded in history as
  a `reserve` event with the values before and after.
- **Security.** This is the first listener a person's browser can reach that
  writes the registry. `tsipam ui` has no caller identity: whoever holds the
  run's secret has the authority of the user who started it.
- **Dependencies.** None added.
- **Docs.** `CONTEXT.md`, `ROADMAP.md`, `AGENTS.md`, `README.md`, the exit-code
  and registry references, and a new how-to for the web UI.
