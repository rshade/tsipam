# Tasks: Live sources beyond the tailnet

## 1. Declarations

- [x] 1.1 Add source declarations to `registry.SpaceEntry`, the `Store` contract, and
      the in-memory store, with `storetest` cases (round trip, rollback, rehearsal,
      release of a space in use, and two tenants that each declare a source named
      alike); verify the suite passes with `-race`
- [x] 1.2 Add the plugin contract in `internal/sources` (`Plugin`, `Descriptor`,
      `SettingSpec`, `Settings`, `Observation`, `CollectionError`, and
      `Descriptor.Validate`; plain data, no I/O), the `aws-vpc` descriptor in
      `internal/sources/awsvpc/descriptor`, and `internal/sources/catalog/specs`, each
      with the shared role in `boundary_test.go`. Implement the `sources` map in
      `hujsonstore`, under each space of each tenant, validated against `specs`, with
      comment preservation, and register names and setting values with the
      sanitizer. Add the `space_sources` table to `sqlitestore` through migration
      `0003`, which also rebuilds `events` so that its kind check allows `source`;
      verify `Validate` table tests (an unknown, repeated, or missing setting, and
      each kind), that every descriptor survives a JSON round trip, that file tests
      and `error_sanitize_test.go` cases pass, and that SQLite upgrade tests from
      versions 1 and 2 and the out-of-band refusals of the `registry-backends` delta
      pass
- [x] 1.3 Add `Ledger` methods to add, remove, and list sources, taking the tenant
      and space, and extend the space-release refusal; record `reserve` and `release`
      events of kind `source` with the type and settings; verify table tests for
      idempotency, collision, and rehearsal, and `storetest` history cases for both
      events

## 2. Source seam

- [ ] 2.1 Add `internal/sources/collect` (bounded concurrent collection, traced reads)
      and `internal/sources/catalog`, which lists no plugin until 5.2, each with the
      server role in `boundary_test.go`; verify tests with a fake plugin for two
      failures in either order, timeout, cancellation by the caller, and an empty
      result
- [ ] 2.2 Add D7 to `design/` and run `mise run gen`; verify `mise run gen-check`
      passes, and existing methods gain only optional attributes (`tenant` included,
      and `settings` on the history value) and the two D7 errors
- [ ] 2.3 Implement the methods in `ipamsvc` with `CollectSources` built in
      `target.go` from `catalog` and `collect`; verify loopback tests for each method, and that `add_source` with a
      bad setting contacts nothing and echoes no value

## 3. Comparison

- [ ] 3.1 Compare per origin in `planner` per D4; verify golden reports for two
      regions, an unplanned network, an external conflict, a space that is both
      mapped and sourced, a mapped space with two site IDs whose tailnet origin
      uses both, and the same space name in two tenants
- [ ] 3.2 Add `only` selection and `excluded` disclosure; verify no request reaches an
      unselected origin, and `--only acme/prod` runs without Tailscale variables
- [ ] 3.3 Render and sanitize `origin` and source evidence; verify golden output at
      every sanitize level, and existing goldens unchanged

## 4. Allocation

- [ ] 4.1 Read sources in `allocate_subnet_pool` per D5; verify tests that the lock is
      not held during collection, that a changed declaration is refused, and that a
      failed source writes nothing
- [ ] 4.2 Use `list_space_observations` in `calc next-free`; verify it names the block
      that `subnet allocate` then reserves, for v4 and v6

## 5. AWS VPC source

- [ ] 5.1 Record the release binary size, then add `aws-sdk-go-v2` (`config` and
      `service/ec2`) and a Renovate group; verify
      `go list -m github.com/aws/aws-sdk-go-v2/config github.com/aws/aws-sdk-go-v2/service/ec2`
      names both. Nothing imports them yet, so 5.2 and 7.1 hold the checks that see
      only imported code
- [ ] 5.2 Add the `aws-vpc` plugin in `internal/sources/awsvpc` with the two-method
      client interface, returning the descriptor from 1.2, and list it in `catalog`;
      verify table tests for every association state, IPv4 and IPv6,
      `resource=subnet`, the `vpc` filter, pagination, and a failing later page, and a
      catalog test that `catalog` and `catalog/specs` list the same types in the same
      order and that each plugin's `Descriptor()` equals its `specs` entry. This is the first non-test
      import of the SDK, so also verify
      `mise run cross ::: license-check ::: govulncheck ::: tidy-check` passes
- [ ] 5.3 Map failures to `CollectionError`; verify tests over real SDK errors from an
      `httptest` endpoint (401, 403, 503, throttling, timeout, no credentials) that
      the reason is right and no ARN, account ID, or body text appears
- [ ] 5.4 Add a read-only live case for the source, skipped unless
      `TSIPAM_LIVE_AWS=1`; verify it is compiled in CI and never run there

## 6. Commands and documentation

- [ ] 6.1 Add the `source` commands and `--only`: a `leafContracts` row, `bindInputs`
      flags (`--tenant` included), and a `pinnedTools` decision each, and accept
      `--kind source` in `registry history`, showing settings in its output and in
      the web UI's history page; verify the spec scenarios, the `registry-history`
      ones included, in `cmd/tsipam` and `internal/webui` tests, and an updated
      `schema.golden.json` whose diff only adds entries
- [ ] 6.2 Add `docs/how-to/check-aws-vpcs.md` with the two-permission IAM policy, and
      update the registry-format, JSON envelope, exit-code, and redaction pages;
      verify `mise run lint-md` passes and the guide's offline commands run as written
- [ ] 6.3 Update `CONTEXT.md` (sources in the data table and outbound calls) and
      `ROADMAP.md` (remaining sources in order as plugins, out-of-process plugins and
      writes parked); verify
      `mise run lint-md` passes
- [ ] 6.4 Add README examples and smoke cases for `source list` and `--only`; verify
      `mise run smoke` passes

## 7. Integration

- [ ] 7.1 Run `mise run test ::: lint ::: cross ::: smoke`; verify all pass with
      unchanged smoke cases for registries without sources, `mise run notice`
      succeeds, and the release binary size, beside the one from 5.1, is in the PR
      body
- [ ] 7.2 Revise the `add-serve-tsnet` plan for source collection and the `admin` gate
      with `openspec-update-change`, or file an issue if it is already applied; verify
      `openspec validate --changes` passes
