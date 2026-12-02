# Design: Registry export and import

## Context

See `proposal.md` for motivation and `specs/registry-transfer/spec.md` for
the behavior. This change assumes `refactor-registry-store`,
`add-sqlite-store`, `add-address-spaces`, and `add-live-sources` have landed:

- `registry.Store` runs `View` and `Update` transactions. `Update` is
  serialized per tailnet, atomic when `fn` fails, and gives read-your-writes.
- `registry.Ledger` owns every rule: normalizers, collision and cross-site
  overlap checks, metadata merge, and list ordering.
- `hujsonstore` owns the file format: the loader's validation rules, raw
  spellings, `RawEntries` for the sanitizer, and comment-preserving writes
  through `hujsonedit`.
- `add-sqlite-store` provides `sqlitestore`, the `--registry` resolver and
  `internal/registry/backend`, the `registry` command group, and
  `TxOptions.Action`/`Now`, from which `sqlitestore` records audit events.
- Every registry command calls the goa service through `internal/loopback`.
  `check-policy` shows the pattern for local input: the CLI reads the file,
  rejects invalid UTF-8, and sends the contents in the payload.
- The CLI pre-registers sanitizer sweep values from the selected registry's
  `registry.IdentitySource`.
- `add-live-sources` gives each named space a `sources` map of declarations
  (a plugin type and its settings), written through `Tx.PutSource`, validated
  against the compiled-in plugin descriptors, and recorded as `MapSources`
  events of kind `source`. The goa design already has `SourceRecord`.

## Goals / Non-Goals

**Goals:**

- The service API is format-agnostic: it exchanges structured
  reservations, so a future UI, Pulumi provider, or `--server` client can
  import and export without speaking HuJSON.
- One rule implementation decides import actions, for both `--plan` and a
  real import.
- Exported bytes depend only on the set of reservations, never on which
  store holds them or how the source file was spelled.

**Non-Goals:**

- `--replace` or any import mode that deletes reservations.
- Transferring through a remote server (`--server`, owned by
  `add-serve-tsnet`).
- Transferring several tailnets in one document. A document is one tailnet,
  matching the file format.
- Detecting sanitizer placeholders in an import source.

## Decisions

### HuJSON stays at the CLI edge; the service speaks reservations

Two new goa methods:

- `export_registry(tailnet)` returns `RegistryContents`: arrays of the
  existing `SiteIDReservation`, `ServiceAddressReservation`, and
  `UDPPortReservation` types, and of the new `TenantReservation`,
  `AddressSpaceReservation`, and `SiteMappingReservation` types, and of the
  existing `SourceRecord`, in list order. `SubnetPoolReservation` gains `tenant`, `space`, and `usage`, which
  are absent for the default space and for `routed`. `GET
  /tailnet/{tailnet}/ipam/export`.
- `import_registry(tailnet, contents, merge, plan)` returns `ImportReport`.
  `POST /tailnet/{tailnet}/ipam/import`. Errors: `invalid_input` (400) and a
  new `import_refused` (409).

The CLI renders the export document from `RegistryContents` and parses the
import source into `RegistryContents` with `hujsonstore`.

*Alternative considered:* send the HuJSON text in the payload, as
`check-policy` does. Rejected because it would make every future backend
and client depend on the file format, and the service would have to
re-implement reporting of dropped content that only matters to a HuJSON
source.

### Rendering reuses the file store's writer

`hujsonstore.RenderDocument(contents)` replays the contents through the file
store's own transaction writes (`PutSiteID`, `PutTenant`, `PutSource`, and the
rest), starting from `{}\n`, in the order an import plans them. Entries without
metadata use the bare string form, and empty maps are never created.
Default-space pools go to the top-level `subnetPools`. Named spaces go under
`tenants`: tenant, then its `addressSpaces`, then each space's `sources`,
`sites`, and `subnetPools`, the order an import writes them. A source
declaration is the object `{"type": ..., "settings": {...}}`, as `PutSource`
writes it. The output is therefore byte for byte the file an import of the same
contents into an empty file registry writes, in the file store's own layout. The
render then validates every map as the loader does, so it never returns a
document that does not load.

`Ledger.Export` reads every map, refuses a space that maps an unreserved site ID
(as `plan` and `check` do, since no import could accept it), and spells site
names canonically: the file loader keeps a site of a site ID or pool as written,
but the SQLite loader refuses one that is not canonical, and an import stores
the canonical form. The default tenant without metadata is never a record of its
own: a backend creates it with its first space, and may keep it empty after its
last one is released, so export and import leave it implicit.

A tenant with neither metadata nor spaces is written as `{}`. The loader accepts
that form (`PutTenant` in `hujsonstore` writes it, and `loadTenant` reads it), so
the tenant survives a round trip.

A task verifies that `hujson` appends added object members in insertion
order. If it does not, rendering builds the `hujson.Value` tree directly and
formats it once.

### Parsing the source reports what it drops

`hujsonstore.ParseSourceDocument(bytes)` applies the full loader. Every top-level
map is optional, `tenants` included, and each map that is present is validated,
with each tenant checked by the loader's own rules. It returns `RegistryContents`
plus a `Dropped` value:

- `Comments`: whether any comment appears in the parsed tree's whitespace
  segments.
- `RawKeys`: each `{kind, raw, canonical}` where the on-file key differs
  from its canonical form, read from the loader's raw-key maps, including
  tenant, space, and mapping keys.
- `UnknownKeys`: top-level member names other than the five known keys,
  `siteIDs`, `subnetPools`, `tenants`, `serviceAddresses`, and `udpPorts`.

The CLI decides the `unknown_keys` refusal before calling the service, so
no source with unknown keys ever reaches a store without `--drop-unknown`.
In `--plan` mode it still calls the service to compute the entry actions,
then sets `refusal` to `unknown_keys`.

### One planning function, run inside the transaction

`registry.planImport(current Snapshot, source RegistryContents, merge bool)
(ImportReport, error)` is pure. It walks source entries in this order: site
IDs, tenants, address spaces, sources, site mappings, subnet pools, service
addresses, UDP ports, each in list order. Containers come before their
contents: a space after its tenant, a source after its space, a mapping after
its site ID and space, and a pool after its space. Each entry is classified against the current state plus the entries
already accepted earlier in the walk, so a pool sees the space accepted just
before it. The checks are the ones `reserve` uses, scoped to the entry's tenant
and space: collision, and `validateSubnetPoolOverlap` for pools. That catches a
source pool overlapping a target pool held by another site, even though the
source itself validated.

Classification also refuses these as `conflict`, which the reserve commands
already refuse:

- a tenant or space name that differs from a held name only in case;
- a site ID mapped to another space or site, in the target or earlier in the
  walk;
- a mapping whose site ID is not reserved by the time it is reached;
- a source name already declared in its space with another type or other
  settings, or differing from a declared name only in case.

A source has no metadata, so it is never `update`: it is `add` when absent and
`unchanged` when its type and settings are equal, as `source add` treats an
exact repeat. Its type and settings are checked with `ValidateSource`, so a
declaration that names a plugin type this binary lacks never reaches a store.

`Ledger.PlanImport` runs it in a `View`. A missing registry is treated as
empty rather than as `ErrNotFound`.

`Ledger.Import` runs it in an `Update` with `CreateIfMissing`, every present map
validated (`MapTenants` included), `Action` `import`, and `Now` from the
ledger's clock. If the report has any refusal, the ledger returns
`*registry.ImportRefusedError` before any `Put`. Otherwise it applies `add` and
`update` entries with `Put*`. A commit failure is wrapped as
`importing registry: ...`.

`sqlitestore` records one event per `Put*`, so a changed entry of any kind gets
exactly one `import` event, and an `unchanged` entry, a plan, or a refusal gets
none. An imported site mapping records `import`; `map` and `unmap` stay with
`space map` and `space unmap`. An imported source records one `import` event
of kind `source`.

Because the real import re-plans inside its own transaction, a plan is
advisory: a reservation made between `--plan` and the import can still
change the outcome. This is the same caveat `plan`/`check` already document
for live state.

### Metadata is copied, not stamped

Import checks each source entry's metadata with
`ValidateStoredReservationMetadata`, as the loaders check what they read: it
rejects control characters and a `reservedAt` that is not RFC 3339, but trims
nothing and rewrites no timestamp, so the entry is stored as given. Import does
not call `resolveReservationEntry`, so no `reservedAt` is auto-stamped. This
holds for tenants and spaces too. For an
`update` in merge mode the existing `mergeMetadataInto` applies: supplied
fields overwrite, absent ones keep their stored value, matching the metadata
spec. A pool's `usage` is copied the same way, and an external pool keeps
`usage` `external` through a merge.

### Exit-code mapping

- An applied import that is refused arrives as goa error `import_refused`.
  `classify` in `cmd/tsipam/errors.go` gives it the new code `import_refused`,
  which joins the verdict codes that exit 1. Stdout stays empty, and the error
  object carries the refusal reason in its message and `refusal` and
  `conflict_count` in its `context`.
- `--plan` gets a normal result. When `refusal` is set, the CLI emits the
  report, then returns a typed error with the same code, as `check-policy`
  does for drift. A refused plan therefore leaves a result on stdout.
- Source read, UTF-8, and validation failures, and a missing or invalid
  target registry on export, exit 2.

### Export output handling

- Human mode without `--output` writes the rendered document as the result.
- JSON mode wraps it in the envelope with `document` and `counts`. `counts`
  adds `tenants`, `address_spaces`, `site_mappings`, and `sources` to the four
  existing keys.
- A pipe or a redirect selects JSON, so a shell that wants the bare document
  passes `--format human`, or `--output` for a file. The examples and the
  `export | import -` scenario say so.
- `--output` writes through a temporary file in the destination directory
  with mode `0600`, then renames it; stdout gets the summary envelope or
  message. Export stays `read-only`, so `--dry-run` writes no file and reports
  the one it would write, and an `--output` that resolves to a file the selected
  registry keeps (`backend.Selector.Owns`: any tailnet's registry file or lock
  beside a file registry, or a SQLite database or its sidecars) is refused:
  replacing one, with a sanitized document above all, would destroy a registry
  behind its lock. A shell redirect cannot be refused, so the how-to names
  snapshots apart from registry files. Over MCP the tool keeps its
  read-only hint, although `output` can still name another file; ax-go cannot
  hide one flag from a tool. A write error keeps its cause but not the OS path,
  which would name the destination directory unredacted.

The `--output` path and the import source path are registered as `kindPath`
sweep values, like `check-policy`'s policy path.

### Sanitization

Export renders the document from sanitized `RegistryContents`. Identity
fields are replaced with placeholders after ordering is fixed, so the order
of entries does not reveal the original values. Tenant and space names are
identities, as D1 and the tenants spec make them, so they are replaced too.
The placeholders for one kind must stay distinct within their scope: two
tenants must not share one, or the document would merge them. Source names
and identifying setting values (`registry.IdentitySettingValues`, decided per
setting, never by value) are identities as `source list` treats them; source
types and setting names stay visible. Import pre-registers the source
document's values through `hujsonstore.IdentitiesFromBytes` (the bytes form of
the file store's `IdentityValues`, sharing its readers with `RawEntries`, whose
`addRawSources` already covers declarations) before validation, so loader errors that echo source values are swept, including
tenant, space, and source names. The import report reuses the list commands'
field kinds.

A sanitized export is intended for sharing, not for restoring. The
existing stderr notice that sanitization is active makes that visible.

### Meeting the runtime contracts

`adopt-ax-go-runtime` landed first, so this change meets its contracts:

- **Side-effect class:** `registry export` is `read-only` and `registry import`
  is `mutate` in `leafContracts`. Import adds and updates, and never removes.
- **Dry run:** `--dry-run` on `import` is the same run as `--plan`, with
  `meta.dry_run` set. A pure plan needs no rehearsing transaction. Both report
  as every tsipam rehearsal does: `status` `ok` and `changed` `true` when the
  import would write, and one message beginning `dry run:`, so their `.data` is
  equal.
- **Inputs:** `import` takes its source by position or by `--source`, through
  `bindInputs`. `-` means stdin either way. In an MCP call there is no stdin, so
  `-` reads nothing and fails as an empty document.
- **MCP:** both commands join the pinned tool set. `import` carries the
  destructive hint.
- **Approval:** none. Import is additive.

## Risks / Trade-offs

- [Risk] An operator with `TAILSCALE_SANITIZE=identity` exported globally
  takes a backup that cannot be restored. → Mitigation: the existing stderr
  notice, plus a warning in the how-to and in `registry export --help`.
- [Risk] Large documents make one large goa payload. → Accepted. A
  registry is bounded by its namespaces and realistically holds hundreds of
  entries. No new size limit is added.
- [Trade-off] Rendering replays one write per entry, and each write reloads the
  document, so a render costs O(n²): about 0.8 s for 1,000 entries and 20 s for
  4,000. An import into a file registry pays the same, because that is how the
  file store writes. → Accepted for registries of hundreds of entries. Batching
  the writes is the follow-up if large registries appear.
- [Risk] A plan and the import that follows can diverge. → Mitigation:
  documented. The real import re-plans inside its own serialized
  transaction, so it never applies stale decisions.
- [Trade-off] Refusing unknown top-level keys adds a flag most users never
  need. It prevents silently losing data written by a newer `tsipam`
  version, which the format explicitly allows.
- [Risk] An older `tsipam` reads a document with `tenants` and treats the key
  as unknown. It refuses the import, or with `--drop-unknown` it drops every
  tenant and space silently. → Mitigation: the refusal names `tenants`, and
  the how-to says to upgrade every writer before exporting from a registry
  that holds tenants.
- [Risk] A document declares a source whose plugin type the importing
  `tsipam` does not compile in. → Accepted: validation fails with exit 2 and
  names the type, so nothing is dropped silently. The how-to's upgrade advice
  covers it.

## Migration Plan

This change is additive: two new commands and two new service methods. It also
gives existing HuJSON registries their way into SQLite, and back:

```bash
tsipam registry export --registry-dir . --output snapshot.hujson
tsipam registry import snapshot.hujson --registry sqlite://./tsipam.db
```

The first import into an older SQLite database upgrades it to the current
schema version, as any write does (D11 of `add-address-spaces`, and
`0003_space_sources.sql`). The how-to says to copy the database first, as the
address-spaces migration does.

No existing output changes, except that the schema catalog and exit-code
description gain entries. Rollback is a revert.

## Open Questions

- Should `registry import` later accept an export envelope (`--format
  json` output) directly as a source? This is deferrable, because it would
  be an additive input form.
