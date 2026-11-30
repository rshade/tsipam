# Tasks: Address spaces beyond the tailnet

## 1. Scope and prerequisites

- [x] 1.1 Update `CONTEXT.md`, `ROADMAP.md`, the README introduction, and
      `docs/explanation/registry-and-live-state.md` per D10 and D13, including the
      tool table, the wider read-only rule, and what tenancy is not; verify
      `mise run lint-md` passes and no document still calls on-prem planning out of
      scope
- [x] 1.2 Add `MapVia` and `UnmapVia` to `tsacl` `addrspace` in that repository
      (rshade/tsacl#87), release it, and bump `go.mod`; verify tests there agree with
      `addrspace.SiteID` on every case in its test table, including /64, /95, /96,
      and an ID above 65535, and `mise run tidy-check license-check` pass here

## 2. Registry model and stores

- [x] 2.1 Add name normalization, `SpaceRef`, `PoolEntry`, `TenantEntry`, `SpaceEntry`,
      `MapTenants`, and the D4 `Store` signatures in all three stores, with all callers
      on the default space and named ones refused; verify `go test ./...` passes with
      no golden or fixture change
- [x] 2.2 Add `storetest` cases for both space kinds (round trip, same CIDR in two
      spaces and in two tenants' equally named spaces, several mappings in a space, a
      site ID mapped once across tenants, per-tenant validation, fail-closed delete,
      rollback, rehearsal) and implement them in the in-memory store; verify the
      in-memory store passes with `-race`, and that 2.3 and 2.7 pass the same cases
- [x] 2.3 Implement `tenants` in `hujsonstore`, including near-miss and duplicate
      keys, repeated site IDs, and comment preservation, patching single fields so
      that unknown fields in a tenant or space survive; verify the suite passes, and
      file tests show a malformed map leaves default-space writes working and its own
      bytes unchanged, a malformed tenant leaves another tenant's writes working, and
      an unknown field survives a metadata change, a map, an unmap, and a pool write
- [x] 2.4 Add `usage` to HuJSON pool entries; verify bare-string entries still
      round-trip byte for byte and an unknown usage is refused on read and on write
- [x] 2.5 Extend raw-entry discovery for the sanitizer to tenant and space names and
      the sites, CIDRs, and owners inside them, valid or not, as `Identities.Tenants`,
      `Identities.Spaces`, and the existing fields; verify `error_sanitize_test.go`
      cases over a malformed `tenants` leak nothing
- [x] 2.6 Update `docs/reference/registry-format.md` with the map, `usage`, and the
      warning about older writers, and `docs/reference/registry-backends.md` and the
      SQLite how-to with schema version 2 and the one-way upgrade; verify
      `mise run lint-md` passes
- [x] 2.7 Add migration `0002` per D11 and D12 and implement tenants, spaces, mappings,
      and usage in `sqlitestore`; verify the conformance suite passes with `-race`, a
      populated version 1 database upgrades with every reservation and event equal,
      the append-only and overlap integrity tests pass on that upgraded database, and
      direct inserts of a case-variant name, a second mapping of a site ID, a pool in
      an absent space, and a cross-site overlap are refused
- [x] 2.8 Add the history kinds, actions, `Tenant`, `Space`, and `Usage` per D12 to
      `registry`, `storetest`, the in-memory store, and `sqlitestore`; verify history
      cases for every tenant, space, and mapping mutation, a usage change, and equal
      CIDRs for two tenants, with no event for a no-op, a refusal, or a rehearsal
- [x] 2.9 Add tenant and space names, and the sites, CIDRs, and owners of space pools,
      mappings, and past events, to `sqlitestore.IdentityValues`; verify they are
      returned when the rows are invalid and when rehearsing

## 3. Rules

- [x] 3.1 Add `internal/addrplan` (attribution and labels) with a role in
      `boundary_test.go`; verify table tests cover two sites in one space, two tenants
      with equal names, an unmapped site, IPv6, embedded `/0`, a site label with `:`,
      and an ID whose hex spelling is another reserved ID
- [x] 3.2 Add `Ledger` methods to reserve, release, and list tenants and spaces, to map
      and unmap site IDs, and the site-ID release refusal; verify table tests for every
      row of D9 and for a malformed tenant not blocking `ReleaseSiteID` or another
      tenant
- [x] 3.3 Add the space reference and usage parameters to reserve, allocate, release,
      and list, with D8; verify tests for per-space overlap and ticket replay, external
      space counted as taken, via routes decoded for every mapped ID, a named tenant
      without a space, and refusal of a mapped space without `live_read`
- [x] 3.4 Verify `Ledger.Rehearsal()` matches real outcomes for the six new mutating
      methods, with nothing written

## 4. API and commands

- [x] 4.1 Add D9 to `design/` and run `mise run gen`; verify `mise run gen-check`
      passes and existing methods gain only optional attributes
- [x] 4.2 Implement the methods in `ipamsvc`; verify tests over the loopback for every
      method and error, with the endpoint span tests extended to the new methods
- [x] 4.3 Add the `tenant` and `space` commands: a `leafContracts` row, `bindInputs`
      flags for every positional argument, and a `pinnedTools` decision each; verify
      the spec scenarios in `cmd/tsipam` tests, including a via prefix argument
- [x] 4.4 Add `--tenant`, `--space`, and `--usage` to the subnet commands and
      `--tenant` and `--space` to `calc next-free` and registry aggregation; verify a
      test that no live read occurs for an unmapped space and one does for a mapped
      space
- [x] 4.5 Render `tenant`, `space`, and `mappings` in human and JSON output, sanitized
      per D6; verify golden files for `subnet list`, `space list`, and `tenant list` at
      every sanitize level
- [x] 4.6 Add D12 to `design/history.go` and `registry history`; verify JSON and human
      golden files at every sanitize level, and that a history without tenants or
      spaces keeps its bytes
- [x] 4.7 Update `schema.golden.json`, the JSON envelope and exit-code pages, the
      README command reference, and its smoke cases together; verify
      `mise run smoke` passes and the golden diff only adds entries

## 5. Comparisons

- [x] 5.1 Implement D7 in `planner`, ordering by kind, tenant, space, then address;
      verify golden reports for two tenants and two spaces reusing one range, two sites
      in one space with a route of the wrong site, a via route outside the plan,
      external conflicts, an exit node, a dangling mapping, and an unmapped site ID
      unchanged from today
- [x] 5.2 Apply the external and via rules in `policycheck`; verify a fixture policy
      with 24 sites and 3 reused ranges across two tenants reports no drift against its
      registry, and one deliberately mapped to the hex-as-decimal ID reports drift
- [x] 5.3 Render and sanitize the new row fields; verify golden output for `plan`,
      `check`, and `check-policy`, and that existing goldens are unchanged
- [x] 5.4 Add `docs/how-to/plan-overlapping-sites.md`, covering several sites and
      several tenants, and update the adoption and explanation pages, including that a
      policy stores IDs in hexadecimal; verify every command in the guide runs as
      written against a scratch registry

## 6. Integration

- [x] 6.1 Run `mise run test ::: lint ::: cross ::: smoke`; verify all pass, the
      unchanged smoke cases confirm a registry without tenants or spaces behaves
      as before, and a new smoke case gets equal results from the tenant and
      space commands on both backends
- [x] 6.2 Revise the plans of `add-registry-export-import`, `add-live-sources`,
      `add-serve-tsnet` (including a `Tenants` grant scope, per D13), and
      `add-server-observability` with `openspec-update-change`, skipping any already
      applied and filing an issue for it instead; verify `openspec validate --changes`
      passes
