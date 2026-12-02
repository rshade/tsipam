# Tasks: Registry export and import

## 1. Rules: export and import planning in `internal/registry`

- [x] 1.1 Add `RegistryContents` (sorted slices of tenant, address space,
      source declaration, site ID, site mapping, subnet pool with `usage`,
      service address, and UDP port reservations), `ImportAction`, `ImportReport` (mode, planned,
      changed, per-kind counts, entries, refusal), and `ImportRefusedError`
      with reasons `non_empty_target` and `conflict`; verify `go build
      ./internal/registry/` passes
- [x] 1.2 Add `Ledger.Export(ctx, tailnet)`, a `View` that validates every
      present map (`MapTenants` included), returning entries in list order; verify
      `storetest` cases for empty, populated, a populated named space with a
      source declaration, and missing registry (`ErrNotFound`) pass against every store, and that one
      invalid tenant fails the export
- [x] 1.3 Implement the pure `planImport(snapshot, source, merge)` that walks
      site IDs, tenants, spaces, sources, site mappings, pools, service
      addresses, and UDP ports in that order, with
      `add`/`unchanged`/`update`/`conflict`
      classification through the existing collision and
      `validateSubnetPoolOverlap` checks, scoped to each tenant and space,
      against the target state plus earlier accepted entries; verify table
      tests cover each action per kind (a source never `update`), a case
      variant of a tenant, space, or source as `conflict`, a source with
      another type or other settings as `conflict`, a source after its new
      space as `add`, a site ID mapped to another space or site as `conflict`, a
      mapping before its site ID as `conflict`, a pool after its new space as
      `add`, cross-site overlap between a source pool and a target pool, and
      the non-empty target refusal without `--merge` for a tenant alone
- [x] 1.4 Implement `Ledger.PlanImport` (a `View`, where a missing registry
      counts as empty) and `Ledger.Import` (an `Update` with `CreateIfMissing`,
      every present map validated, and `Action` `import`, which refuses before any
      `Put` and applies metadata, checked by `ValidateStoredReservationMetadata`
      and never rewritten, and `usage` through `mergeMetadataInto` without
      auto-stamping); verify `storetest` cases for:
      one conflict among eleven entries writes nothing, merge never deletes,
      the plan writes nothing, a missing `reservedAt` stays missing, an
      external pool keeps its usage, and, for stores with history, one `import`
      event per changed entry of any kind (tenant, space, and source
      included) and none
      for a plan or refusal, run against every store with `-race`

## 2. HuJSON format edge in `internal/registry/hujsonstore`

- [x] 2.1 Confirm that `hujsonedit.PatchAdd` appends object members in
      insertion order, then implement `RenderDocument(contents)` by applying
      ordered adds to `{}\n` (or by building the value tree directly if the
      order check fails); verify golden tests under `testdata/` for an empty
      registry (`{}`), bare and metadata entries, IPv4 and IPv6 pools, external
      pools, nested UDP ports, and a named tenant with a space, a mapping, a
      pool, and a source declaration with and without settings, plus a test that `Load` accepts every rendered golden
- [x] 2.2 Implement `ParseSourceDocument(bytes)` with every present map
      validated (each tenant by the loader's rules; absent maps are empty), returning
      `RegistryContents` and `Dropped{Comments, RawKeys, UnknownKeys}`; verify
      tests for comments anywhere, `"007"` to `"7"`, a `/32` service-address
      alias, a padded CIDR, a tenant key in a near-miss spelling, an unknown
      top-level key, `tenants` counted as known, and each loader rejection
      (BOM, near-miss key, duplicate, invalid map, invalid tenant, a source of
      an unknown plugin type)
- [x] 2.3 Add `IdentitiesFromBytes` (shared with `RawEntries`, and covering
      UDP ports and source declarations) for sanitizer pre-registration; verify `RawEntries` tests still
      pass unchanged and a new test covers the bytes form
- [x] 2.4 Add a round-trip property test: for each fixture registry, including
      one with two tenants that share a space name, one with a site mapping,
      and one with source declarations,
      `RenderDocument(Export(file))` → `Import` into an empty memory store →
      render again gives identical bytes, and the same through a SQLite store;
      verify it passes

## 3. Service contract

- [x] 3.1 Add `RegistryContents`, `TenantReservation`,
      `AddressSpaceReservation`, `SiteMappingReservation`, an array of the
      existing `SourceRecord`, the `tenant`,
      `space`, and `usage` fields on `SubnetPoolReservation`, `ImportReport`,
      `export_registry`, and `import_registry` (with `invalid_input` 400 and
      `import_refused` 409) to `design/`, run `mise run gen`, and verify
      `go build ./...` fails only for the two missing `ipamsvc` methods and the
      `gen/` diff touches only the new methods, types, and fields
- [x] 3.2 Implement `ExportRegistry` and `ImportRegistry` in `internal/ipamsvc`
      over the ledger, mapping `ImportRefusedError` to `import_refused` and
      normalization failures to `invalid_input`; verify `ipamsvc` tests for
      both methods, both modes, and both errors pass, and `mise run gen-check`
      is clean

## 4. CLI: `registry export` and `registry import`

- [x] 4.1 Add `export` to the `registry` command group (`--output`, the
      registry flags) rendering text, JSON envelope (`document`, `counts`), or
      a `0600` atomic temp-file-and-rename write. Call the service through
      `target.go`, and give each command file that imports `hujsonstore` its
      own entry in `commandExceptions`, listing only that package. Verify the
      boundary tests pass, and tests in `cmd/tsipam` for each output path, an
      envelope golden with the `tenants`, `address_spaces`, `site_mappings`,
      and `sources` counts, file mode and the absence of a temp file on failure, and exit 2 for
      a missing registry, a malformed map, and an invalid tenant
- [x] 4.2 Add `import <file|->` with `--merge`, `--plan`, and
      `--drop-unknown`: read the source, reject invalid UTF-8, pre-register
      sweep values, parse, apply the unknown-keys refusal, call the service
      through `target.go`, and render the `import` envelope with `dropped` and
      `refusal`, with the same `commandExceptions` rule as 4.1; verify the
      boundary tests pass, and tests for stdin, each refusal reason in apply
      mode (exit 1, empty stdout) and plan mode (exit 1, report on stdout),
      success (exit 0, `status: ok`), an all-unchanged merge (`status:
      no_changes`), and a `tenants` source that is not refused as unknown
- [x] 4.3 Add a CLI test that exports a HuJSON registry, imports it with
      `--registry sqlite://`, exports that, and compares the two documents
      byte for byte; verify it passes
- [x] 4.4 Give `import_refused` its error code in `classify`, with the verdict
      codes that exit 1, and return it after a refused plan's report; verify the
      table test in `errors_test.go` gains both rows and CLI tests assert the
      code, the exit status, and empty stdout on an applied refusal
- [x] 4.5 Wire sanitization: placeholders applied after ordering in the
      rendered export, tenant, space, and source names and identifying
      source setting values as identities, the import
      report's field kinds, and path sweep values; verify
      `error_sanitize_test.go` cases for a sanitized export with two tenants
      whose placeholders differ, a sanitized source declaration (type and
      setting names visible), a sanitized import report, and a loader error
      that echoes a tenant or source value
- [x] 4.6 Update `schema.go`'s exit-code 1 text and sanitization text, then
      regenerate the three schema goldens in `testdata/` with `-update`; verify
      the golden diffs add only the `registry` commands and the two text
      changes, and that the schema delta's scenarios hold
- [x] 4.7 Declare both commands in `leafContracts` (`read-only` and `mutate`),
      take the import source through `bindInputs` as `--source`, make
      `--dry-run` on import the same run as `--plan`, and add both to the pinned
      MCP tool set; verify `import` has a dry-run case and an input case, and
      the leaf-contract, dry-run, input, and tool-set tests pass

## 5. Documentation and smoke

- [ ] 5.1 Document both commands in `docs/reference/json-envelope.md` (the
      `document`/`counts` and `import` payloads), `exit-codes.md`
      (`import_refused` at 1, source failures at 2), and `registry-format.md` (export
      is canonical, not a byte copy); verify `mise run lint-md` passes
- [ ] 5.2 Add `docs/how-to/export-and-import-a-registry.md` (snapshot for CI,
      copy between tailnets, merge, plan, `--format human` in a pipe or
      redirect, and the sanitized-backup warning), link it from
      `docs/README.md`, and replace the no-migration note in
      `docs/how-to/run-a-sqlite-registry.md` with the HuJSON-to-SQLite steps,
      which say to copy the database before the first import upgrades it to
      the current schema version and to upgrade every writer before exporting
      tenants or sources;
      verify `mise run lint-md` passes and every
      command in it runs as written against a temp registry
- [ ] 5.3 Add README examples for export and a merge import with their
      `smoke/` cases in the same commit; verify `mise run smoke` passes

## 6. Integration verification

- [ ] 6.1 Run `mise run test ::: lint ::: cross ::: smoke` and verify all pass
- [ ] 6.2 Verify that no existing golden fixture other than the three schema
      goldens changed (`git diff --stat main -- '*testdata*'`)

## Workflow follow-up

- Commit with `feat:` (new commands; release-please cuts a minor version).
- Archive the change after the PR merges, syncing `registry-transfer` and the
  `schema` delta into `openspec/specs/`.
