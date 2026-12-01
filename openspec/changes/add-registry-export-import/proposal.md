# Proposal: Registry export and import

## Why

A second storage backend (`add-sqlite-store`) and the planned shared server
(`add-serve-tsnet`) need a lossless way to move reservations between stores
and to produce a reviewable HuJSON snapshot from a store that is not a file.
Teams that run `check-policy` offline in CI also need a canonical registry
document they can commit, wherever the reservations actually live.

**Prerequisites:** `refactor-registry-store`, for its `Store` contract (atomic
`Update`, read-your-writes) and `Ledger` rules, `add-sqlite-store`, for
the `registry` command group, the `--registry` selector, and the audit events
an import records, `add-address-spaces`, for tenants, address spaces, site
mappings, and pool usage, and `add-live-sources`, for the source declarations
a named space holds. The document carries all of them.

## What Changes

- Add `tsipam registry export`: writes the selected tailnet's reservations,
  including tenants, their address spaces, site mappings, pool usage, and
  each named space's live-source declarations, as canonical, deterministic HuJSON to stdout or `--output <file>`. The output
  loads with the existing registry loader and round-trips byte for byte.
- Add `tsipam registry import <file|->`: applies a HuJSON registry document
  to the selected registry in one atomic transaction, running the same
  collision, overlap, and normalization rules as `reserve`.
- By default import requires an empty target registry. `--merge` adds to a
  non-empty one and refuses the whole import on any conflict. Import never
  deletes reservations.
- `--plan` reports what import would do (per-entry `add`, `unchanged`,
  `update`, or `conflict`) without writing, and exits 1 when the import
  would be refused.
- Import reports the HuJSON-only content it does not carry over: comments
  and non-canonical key spellings are reported and dropped. Unknown
  top-level keys refuse the import unless `--drop-unknown` is given. Case
  variants of tenant or space names, and site IDs mapped elsewhere, are
  conflicts.
- Both commands use the existing `--registry`, `--registry-dir`, and
  `--tailnet` selection, the JSON envelope, exit codes, and sanitization, and
  go through the goa service like every registry command. The service
  exchanges structured reservations, and the CLI renders and parses HuJSON, so
  the commands work the same against every backend.
- An import into a SQLite registry records one `import` audit event per
  changed entry, of any kind.
- Document moving an existing HuJSON registry into SQLite and back.
- Extend `tsipam -schema` and the reference docs to cover both commands.

## Capabilities

### New Capabilities

- `registry-transfer`: exporting a registry as a canonical HuJSON document
  and importing one atomically into the selected registry.

### Modified Capabilities

- `schema`: the catalog gains `registry export` and `registry import`
  with their flags, and the exit-code descriptions cover import refusals.
- `error-envelope`: `import_refused` joins the verdict codes that exit 1, and a
  refused plan leaves its report on stdout.
- `mutation-safety`, `command-inputs`: `registry import` joins their command
  lists.

## Impact

- **CLI:** `export` and `import` join the `registry` command group in
  `cmd/tsipam`.
- **Service:** two new goa methods, `export_registry` and
  `import_registry`, in `design/`, with `gen/` regenerated.
- **Code:** `registry.Ledger` gains export and atomic bulk-import
  operations. `hujsonstore` gains canonical document rendering and
  source-document parsing that reports dropped content.
- **Docs:** `docs/reference/json-envelope.md`, `exit-codes.md`,
  `registry-format.md`, a how-to for moving a registry between stores, and
  the migration section of `docs/how-to/run-a-sqlite-registry.md`.
- **Smoke:** README examples for export and import, with smoke cases.
- **Dependencies:** none added.
