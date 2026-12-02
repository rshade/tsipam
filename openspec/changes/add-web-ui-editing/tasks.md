# Tasks: Edit the registry from the web UI

Section 3 goes first (owner, 2026-11-30). `add-address-spaces` and
`add-live-sources` are archived, so the other sections can start. Each section
can merge on its own. Every section ends with
`mise run test ::: lint ::: cross` passing.

## 1. Update rules and preconditions

- [ ] 1.1 Add the entry fingerprint to `internal/registry` for every kind (kind,
      scope, key, assignment, usage, settings, metadata); verify table tests show
      equal entries match, each single-field change differs, and settings order
      does not matter
- [ ] 1.2 Add `Ledger.UpdateSiteID`, `UpdateSubnetPool`,
      `UpdateServiceAddress`, `UpdateUDPPort`, `UpdateTenant`, and
      `UpdateSpace`: absent key refused, set and clear fields, the `reserved_at`
      rule, no put when unchanged, `ActionReserve`; verify `storetest` cases for
      each `registry-update` metadata scenario pass against every store with
      `-race`, including that a cleared field is gone from the stored entry and,
      for tenants and spaces, that their contents are unchanged
- [ ] 1.3 Add the reassignment rules: mapped site ID refused, pool usage
      changes, pool site and ticket kept, default tenant and space refused;
      verify `storetest` cases for the mapped-ID, pool-keeps-site-and-ticket, and
      same-value scenarios, and that a SQLite history event holds the before and
      after targets
- [ ] 1.4 Accept an optional fingerprint on every update, release, unmap, and
      source removal, compared inside the write transaction; verify `storetest`
      cases for a mismatch (nothing written), a match, an absent key on removal
      (`changed=false`) and on update (`stale`), and that existing release tests
      pass unchanged
- [ ] 1.5 Document updates and preconditions in
      `docs/reference/registry-format.md`, including that a rewritten entry drops
      comments inside it, as a repeat reserve does; verify the documented
      behavior with a HuJSON golden test and `mise run lint-md`

## 2. Update API and commands

- [ ] 2.1 Add the six `update_*` methods, optional `if_match` on update and
      removal payloads, and the `stale` error to `design/`, run `mise run gen`,
      and implement them in `ipamsvc`; verify service and loopback tests cover
      each method, `dry_run`, `stale`, and every error name, and that
      `mise run gen-check` passes
- [ ] 2.2 Add the six `update` commands with `leafContracts` rows (`mutate`),
      `bindInputs`, `--new-site` (site IDs only), `--new-service`, `--new-device`, `--usage`,
      metadata flags and `--clear` (`subnet update` gets no `--ticket` and refuses
      `--clear ticket`), with `stamps: true` on every update row but
      `port update`, and `update` pinned as `mutate` in
      `TestCapabilityClassesArePublished`; verify command tests for every
      `registry-update` scenario at the CLI, a dry-run case and an input case per
      command, the published run-varying fields, and that blank and
      set-plus-clear inputs exit 2 before storage
- [ ] 2.3 Require approval when a reassignment flag is present, reusing the
      release prompt, and add fixes for the new refusals to `errors.go`; verify
      tests for `--yes`, `--dry-run`, a terminal prompt, and
      `confirmation_required` without a terminal, and that metadata updates never
      ask
- [ ] 2.4 Cover sanitization and add the update tools to `pinnedTools`; verify
      redaction tests for output and errors of each command, the MCP
      reassignment-without-`yes` case, and the regenerated schema goldens after
      inspecting every changed fixture
- [ ] 2.5 Fingerprint what the list methods return and use it as `if_match`;
      verify that for every kind, the default and a named tenant included, on
      both backends, an update and then a release both succeed through the
      loopback, or take the fallback in design.md D3 and record it
- [ ] 2.6 Document the commands in `README.md`, `docs/reference/exit-codes.md`,
      and `docs/reference/json-envelope.md`, including that moving a pool is
      release and reserve, after which a retry of the original
      `subnet allocate --ticket` for the old site finds no match, with smoke cases for the README
      examples; verify `mise run smoke ::: lint-md`

## 3. `tsipam ui`, read-only

- [ ] 3.1 Amend `CONTEXT.md` (identity text, the daemon hard no and its
      conditions, interaction model, Verification question 1), `AGENTS.md`, and
      `ROADMAP.md`; verify each names `serve` and `ui` as the only listeners and
      `mise run lint-md` passes
- [ ] 3.2 Add `internal/localui` (server role): loopback-only address parsing,
      both loopback addresses on one port, per-run host name and secret, `Host`
      check, cookie exchange, and graceful shutdown; verify tests for wildcard
      and host-name addresses, a held loopback address, a foreign
      `Host`, no cookie, a wrong and an old-run cookie, the redirect dropping the
      key, and that no log line contains the secret
- [ ] 3.3 Add a loopback-backed `*ipam.Client` and the `ui` wiring in
      `target.go`, with its `commandExceptions` entries; verify
      `boundary_test.go` passes and a test lists reservations through that client
- [ ] 3.4 Add the `ui` command (flags, `leafContracts` row, `mcp.Exclude`,
      registry-exists check, one envelope with the URL kept
      through sanitization, interrupt as success, one tailnet, no drift source,
      sanitize level passed to the pages), read-only for now. `ui` blocks, so
      exempt it by name in `TestEveryWriteHasADryRunCase` with its own interrupted
      dry-run test, and pin it as `mutate` in
      `TestCapabilityClassesArePublished`; verify
      tests for each `local-web-ui` startup, selection, output, and interrupt
      scenario, `--strict` included, a span test (not parallel) showing no secret, a termination-signal
      test leaving no lock file, and that the tool list excludes `tsipam-ui`
- [ ] 3.5 Add `docs/how-to/use-the-web-ui.md` with the security limits from
      design.md, and a smoke case that starts `ui`, fetches the overview with the
      printed address, and interrupts it; verify `mise run smoke ::: lint-md`

## 4. Editor foundation

- [ ] 4.1 Add `Config.Write`, read-only when nil or sanitized, and restructure
      `secure()` to allow `POST` only on edit routes, with cross-origin
      protection and a body limit; verify tests for 405 when disabled or
      sanitized, 403 cross-origin and cross-port, the oversized body, and that
      the existing page tests pass
- [ ] 4.2 Add the form, outcome redirect, and refusal rendering shared by every
      write, mapping goa error names to fixed sentences; verify tests that each
      error name has a sentence, that no response contains the API's error text,
      and that two refusals for existing and missing tenants are identical
- [ ] 4.3 Add the two-step preview and confirmation with `if_match`; verify tests
      that the preview writes nothing, a refused rehearsal offers no confirm
      button, and a changed entry yields
      the stale page with current values, and an update of a removed one says it
      is gone

## 5. Forms

- [ ] 5.1 Reserve, update, and release forms for site IDs, Service addresses, and
      UDP ports; verify handler tests against a real store for each write, each
      collision, and the page-policy test (no script or inline style) over the new
      pages
- [ ] 5.2 Subnet pool reserve, update, and release forms with tenant, space, and
      usage, without site or ticket on the update form; verify handler tests
      including a pool in a named space and that an update cannot move a pool
- [ ] 5.3 Allocation form with the one-time token and `LiveRoutes`, wired from
      the command's `allocationLive`, with the longer response and shutdown
      limits of design.md D6; verify tests for a double and a concurrent
      submission, an unknown token, a retry after a refusal, a space needing no
      live read, missing Tailscale and source credentials, a live read longer
      than 8 seconds still answered with its block, an interrupt during one, and
      that no `GET` reads the tailnet or a source
- [ ] 5.4 Tenant and space reserve, update, and release forms, and site mapping
      map and unmap forms, via prefix included; verify handler tests for each and
      the in-use refusals
- [ ] 5.5 Source add and remove forms, listing sources on the spaces page through
      `API.ListSources`; verify tests that adding contacts no provider and that
      identifying settings stay redacted on a sanitized page
- [ ] 5.6 Enable editing in `tsipam ui`, with the `--dry-run` banner and
      rehearsed submissions; verify command tests for an unattributed history
      event, a rehearsed session leaving the registry unchanged, and a sanitized
      session offering no forms
- [ ] 5.7 Check the forms at 320 CSS pixels, in light and dark, and with the
      keyboard only, and update `docs/how-to/use-the-web-ui.md`; verify with
      browser screenshots recorded in the pull request and `mise run lint-md`

## 6. Pending plans and integration

- [ ] 6.1 Revise `add-serve-tsnet` (update actions, stored- and new-subject guard,
      precondition) and `add-server-observability` (drop the write non-goal and
      the `GET`-only requirement, mount the editor with authorized endpoints);
      verify `openspec validate --all --strict` reports no new failure
- [ ] 6.2 Run an end-to-end session (start `ui` on a temporary SQLite registry,
      reserve, update, reassign, release, then `registry history`) and verify the
      history matches and `mise run test ::: lint ::: cross ::: smoke` passes

## Workflow follow-up

- Archive the change after it merges.
