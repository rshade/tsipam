# Registry Transfer Delta

## Purpose

Moves reservations between registries: export renders the selected
tailnet's reservations as one canonical HuJSON document, and import applies
such a document to the selected registry atomically under the same rules as
the reserve commands.

## ADDED Requirements

### Requirement: Export renders a canonical registry document

`tsipam registry export` SHALL render the selected tailnet's reservations as
one HuJSON document in the registry format: canonical keys, entries in the
order the list commands sort them, the bare string form for entries without
metadata, empty maps omitted, and `{}` for a registry with no reservations.
Comments and raw key spellings from a file registry SHALL NOT appear.

#### Scenario: Export of a hand-edited file is canonical

- **WHEN** a registry file holds site ID key `"01"` for `hq-vpc` under a
  comment, and an operator runs `tsipam registry export`
- **THEN** stdout is a document whose `siteIDs` map holds `"1": "hq-vpc"`
  with no comment, and the command exits 0

#### Scenario: Empty registry exports as an empty object

- **WHEN** the selected registry exists and holds no reservations
- **THEN** export writes the document `{}` followed by a newline

### Requirement: Export places tenants under their own map

Subnet pools of the default space SHALL appear under `subnetPools`. Tenants, their
spaces, site mappings, the pools of named spaces, and each space's source
declarations SHALL appear under `tenants`, and a pool's `usage` SHALL appear when
it is `external`. A source declaration SHALL appear under its space's `sources`
with its type and settings.

#### Scenario: Named spaces export under their tenant

- **WHEN** tenant `acme` holds space `corp` with site ID `3` mapped to `Boston`
  and pool `10.1.0.0/16` for `Boston` with usage `external`, and an operator
  runs `tsipam registry export`
- **THEN** the document holds those under `tenants.acme`, the pool carries
  usage `external`, and the default `subnetPools` map does not hold the pool

#### Scenario: Source declarations export under their space

- **WHEN** space `corp` of tenant `acme` declares source `use1` of type
  `aws-vpc` with setting `region` `us-east-1`, and an operator runs `tsipam
  registry export`
- **THEN** the document holds `use1` under `tenants.acme`'s space `corp` in its
  `sources` map, with type `aws-vpc` and that setting

### Requirement: Export is deterministic and round-trips

Exporting the same set of reservations SHALL always produce identical bytes,
whichever store holds them. Importing an exported document into an empty
registry and exporting again SHALL reproduce the first export byte for byte.

#### Scenario: Round trip through an empty registry

- **WHEN** registry A is exported, the document is imported into an empty
  registry B, and registry B is exported
- **THEN** both exported documents are byte-identical

#### Scenario: Round trip between backends

- **WHEN** a HuJSON registry is exported, the document is imported into an
  empty `sqlite://` registry, and that registry is exported
- **THEN** both exported documents are byte-identical

### Requirement: Export destination and output format

Without `--output`, export SHALL write the document itself to stdout in human
mode, and in JSON mode an envelope whose `document` field holds the document
text. With `--output <file>`, export SHALL write the document to
that file atomically with mode `0600` and print only a summary result. With
`--dry-run` it SHALL write no file and report the file it would write.

#### Scenario: JSON export embeds the document

- **WHEN** an operator runs `tsipam registry export --format json`
- **THEN** stdout is one envelope with `command` `"registry export"`,
  `status` `"ok"`, a `document` string, and a `counts` object with
  `site_ids`, `tenants`, `address_spaces`, `site_mappings`, `sources`,
  `subnet_pools`, `service_addresses`, and `udp_ports`

#### Scenario: Export to a file

- **WHEN** an operator runs `tsipam registry export --output snapshot.hujson`
- **THEN** `snapshot.hujson` holds the document with mode `0600`, stdout holds
  only the summary result, and no partially written file is ever visible

### Requirement: Export never replaces a registry file

An `--output` that resolves to a file the selected registry keeps SHALL be
refused with exit 2, writing nothing: beside a file registry, the registry file of
any tailnet or its lock; for SQLite, the database or its sidecar files.

#### Scenario: Export cannot replace its own registry

- **WHEN** an operator runs `tsipam registry export --output` naming the
  selected file registry, or another tailnet's registry file beside it, by any
  spelling of its path
- **THEN** the command exits 2 with `error_code` `validation_error`, and every
  registry file is unchanged

#### Scenario: A registry file name elsewhere is an ordinary file

- **WHEN** `--output` names `production.ipam.hujson` in a directory that holds no
  selected registry
- **THEN** export writes the document there and exits 0

### Requirement: Export requires a complete, valid registry

Export SHALL fail with exit 2 and empty stdout when the selected registry is
missing, unreadable, or when any of its maps fails validation, including any
tenant that is invalid. It SHALL never emit a partial document.

#### Scenario: Malformed map blocks export

- **WHEN** the registry's `udpPorts` map is malformed and an operator runs
  `tsipam registry export`
- **THEN** the command exits 2, stdout is empty, and stderr names the problem

#### Scenario: One malformed tenant blocks export

- **WHEN** a pool of tenant `acme` is invalid and an operator runs
  `tsipam registry export`
- **THEN** the command exits 2 with empty stdout, although `subnet list --tenant
  globex --space corp` on the same registry still exits 0

### Requirement: Import validates the whole source document first

`tsipam registry import <file>` SHALL read the source from a file, or from
stdin when the argument is `-`, and SHALL validate it with every rule the
registry loader applies. Every top-level map SHALL be optional, and each map
that is present SHALL be validated, including each tenant. A source that is not
valid UTF-8 or fails validation SHALL exit 2 with nothing written.

#### Scenario: Invalid source is rejected before any write

- **WHEN** the source document holds subnet pool `10.0.0.1/24` (host bits
  set)
- **THEN** import exits 2, stdout is empty, and the target registry is
  unchanged

#### Scenario: Import from stdin

- **WHEN** an operator runs `tsipam registry export --tailnet a --format human
  | tsipam registry import - --tailnet b` and registry `b` is empty
- **THEN** registry `b` holds the same reservations as registry `a`

### Requirement: Import requires an empty target unless merging

Without `--merge`, import SHALL refuse with exit 1, writing nothing, when the
target registry holds any reservation, including a tenant, a space, a site
mapping, or a pool of a named space. A missing target registry or one with
no reservations SHALL count as empty, and import SHALL create it when it is
missing.

#### Scenario: A tenant counts as a reservation

- **WHEN** the target holds only tenant `acme` and an operator runs
  `tsipam registry import snapshot.hujson` without `--merge`
- **THEN** the command exits 1, stdout is empty, and the target is unchanged

#### Scenario: Non-empty target is refused

- **WHEN** the target registry holds site ID `1` and an operator runs
  `tsipam registry import snapshot.hujson` without `--merge`
- **THEN** the command exits 1, stdout is empty, stderr suggests `--merge`,
  and the target is unchanged

#### Scenario: Missing target is created

- **WHEN** no registry exists for the selected tailnet and a valid document
  is imported
- **THEN** the registry is created holding the document's reservations

### Requirement: Merge adds and never deletes

With `--merge`, each source entry SHALL be `add` when its key is absent,
`unchanged` when key, target, and metadata already match, `update` when key
and target match but metadata differs, and `conflict` when the reserve rules
would refuse it. Metadata updates SHALL follow the reserve merge rules. Import
SHALL never remove an existing reservation.

#### Scenario: Merge adds a new pool beside existing ones

- **WHEN** the target holds `10.0.0.0/24` for `hq-vpc` and the source holds
  `10.0.0.0/24` for `hq-vpc` and `10.1.0.0/24` for `branch-office`
- **THEN** import with `--merge` reports one `unchanged` and one `add`,
  exits 0, and the target holds both pools

#### Scenario: A pool overlapping another site's pool in its space is a conflict

- **WHEN** a `--merge` source holds pool `10.1.0.0/16` for `Boston` and pool
  `10.1.2.0/24` for `Chicago`, both in space `corp` of tenant `acme`
- **THEN** import exits 1 and the report marks one entry `conflict`

#### Scenario: Existing reservations absent from the source survive

- **WHEN** the target holds site ID `9` and the source does not mention it
- **THEN** after a successful `--merge` import, site ID `9` is still reserved

### Requirement: Import refuses name case variants and mapped site IDs

With `--merge`, a tenant or space name that differs from a held name only in case
SHALL be a `conflict`, and so SHALL a site ID mapped to another space or site, in
the target or earlier in the source.

#### Scenario: A case variant of a tenant is a conflict

- **WHEN** the target holds tenant `acme` and a `--merge` source holds tenant
  `Acme`
- **THEN** import exits 1 with empty stdout, the report marks the entry
  `conflict`, and the target is unchanged

#### Scenario: A site ID mapped elsewhere is a conflict

- **WHEN** the target maps site ID `3` in tenant `acme` and a `--merge` source
  maps site ID `3` in space `corp` of tenant `globex`
- **THEN** import exits 1, the report marks that entry `conflict`, and the
  target is unchanged

### Requirement: Import carries source declarations

With `--merge`, a source declaration SHALL be `add` when its space does not
declare its name, `unchanged` when its type and settings already match, and
`conflict` when the space declares the name with another type or other
settings, or declares a name that differs from it only in case. A source SHALL
never be `update`. Each declaration SHALL pass the same validation as `source
add`, so a type or setting the plugin descriptors do not know fails the source
with exit 2.

#### Scenario: A source with other settings is a conflict

- **WHEN** the target's space `corp` of tenant `acme` declares source `use1`
  with `region` `us-east-1`, and a `--merge` source declares `use1` there with
  `region` `us-west-2`
- **THEN** import exits 1, the report marks that entry `conflict`, and the
  target is unchanged

#### Scenario: An identical source is unchanged

- **WHEN** a `--merge` source declares a source that the target's space already
  declares with the same type and settings
- **THEN** the report marks it `unchanged` and the import records no event for
  it

### Requirement: Import plans containers before their contents

Import SHALL plan a source in this order: site IDs, tenants, address spaces,
source declarations, site mappings, subnet pools, service addresses, then UDP
ports. A space SHALL be planned after its tenant, a source declaration after its
space, a site mapping after its site ID and space, and a pool after its space,
so each entry is checked against the state that exists when it is applied.

#### Scenario: A new space and its pool import together

- **WHEN** a `--merge` source holds tenant `acme` with space `corp` and pool
  `10.1.0.0/16` in that space, and the target holds none of them
- **THEN** import exits 0, reports one `add` row for each of the three entries,
  and the target holds the pool in `acme` `corp`

#### Scenario: A new space and its source import together

- **WHEN** a `--merge` source holds space `corp` of tenant `acme` declaring
  source `use1`, and the target holds tenant `acme` without that space
- **THEN** import exits 0, reports one `add` row for the space and one for the
  source, and `source list --tenant acme --space corp` shows `use1`

#### Scenario: A mapping to a site ID from the same source

- **WHEN** a `--merge` source holds site ID `3` and maps it in space `corp` of
  tenant `acme`
- **THEN** import exits 0 and the target holds the mapping

### Requirement: Import is atomic

Import SHALL apply every source entry or none. Any `conflict`, including a
subnet pool overlapping a pool held by a different site in its space, SHALL
refuse the whole import with exit 1 and leave the target unchanged. Import SHALL
be serialized with concurrent reserve, release, and allocate commands on the
same registry.

#### Scenario: One conflict refuses every entry

- **WHEN** a `--merge` source holds ten new site IDs and one site ID already
  reserved for a different site
- **THEN** import exits 1, stdout is empty, stderr names the conflicting
  entry and the number of conflicts, and none of the ten IDs is written

### Requirement: Import records audit events

An import into a SQLite registry SHALL record exactly one `import` event per
added or updated entry of any kind, including tenants, spaces, site mappings,
and source declarations, in the same transaction as the change. A plan, a refused import, and
an `unchanged` entry SHALL record none.

#### Scenario: A merge records only what changed

- **WHEN** a `--merge` import into a SQLite registry reports one `unchanged`
  and one `add`
- **THEN** the history gains one `import` event, for the added reservation

#### Scenario: A new tenant and its space record one event each

- **WHEN** a `--merge` import into a SQLite registry adds tenant `acme` with
  space `corp` and no pools
- **THEN** the history gains one `import` event of kind `tenant` and one of kind
  `address_space`, and the events name `acme` and `corp`

#### Scenario: An added source records one event

- **WHEN** a `--merge` import into a SQLite registry adds source `use1` to an
  existing space
- **THEN** the history gains one `import` event of kind `source` that names
  `use1`

### Requirement: Import copies metadata verbatim

Import SHALL store each source entry's `owner`, `description`, `ticket`, and
`reservedAt` as given, after the same validation as the reserve flags, and
SHALL store a pool's `usage` as given. It SHALL NOT stamp `reservedAt` on an
entry that lacks one.

#### Scenario: Missing reservedAt stays missing

- **WHEN** the source holds an entry with `owner` but no `reservedAt`
- **THEN** the imported entry has the same `owner` and no `reservedAt`

#### Scenario: External usage survives import

- **WHEN** the source holds pool `10.50.0.0/16` in space `plant` with usage
  `external`
- **THEN** the imported pool has usage `external`, and `subnet list --space
  plant` shows it

### Requirement: Import plan reports without writing

With `--plan`, import SHALL compute the same per-entry actions as a real
import, print the report, and write nothing. It SHALL exit 0 when the import
would apply and 1 when it would be refused for a non-empty target, a
conflict, or unknown top-level keys.

Rows for tenants, spaces, mappings, and sources SHALL carry the same actions as
pool rows, and each row SHALL name its tenant and space when it is inside a named
tenant.

#### Scenario: Plan lists every conflict

- **WHEN** an operator runs `tsipam registry import snapshot.hujson --merge
  --plan --format json` and two source entries conflict
- **THEN** stdout holds the full report with both entries marked `conflict`,
  the command exits 1 with `error_code` `import_refused`, and the target
  registry is unchanged

### Requirement: Import reports content it does not carry over

Import SHALL report source comments and every non-canonical key spelling with
its canonical form, then proceed without them. Unknown top-level keys SHALL
refuse the import with exit 1, naming them, unless `--drop-unknown` is given,
in which case they SHALL be reported as dropped. The known top-level keys are
`siteIDs`, `subnetPools`, `tenants`, `serviceAddresses`, and `udpPorts`.

#### Scenario: Raw spelling is reported

- **WHEN** the source holds site ID key `"007"`
- **THEN** the report lists raw key `"007"` with canonical key `"7"`, and the
  imported reservation is keyed `7`

#### Scenario: Unknown top-level key needs explicit consent

- **WHEN** the source holds a top-level key `"vlanPools"`
- **THEN** import without `--drop-unknown` exits 1 naming `vlanPools`, and
  with `--drop-unknown` it imports the five known maps and lists
  `vlanPools` as dropped

#### Scenario: A tenants map is known

- **WHEN** the source holds a `tenants` map and no `--drop-unknown`
- **THEN** import does not refuse for unknown keys and reports nothing dropped
  for `tenants`

### Requirement: Import result envelope

Import SHALL emit an envelope with `command` `"registry import"`, `status`
`"ok"` when it wrote, or for a plan would write, and `"no_changes"` otherwise,
and an `import`
object holding `mode` (`empty` or `merge`), `planned`, `changed`, per-kind
action counts, the sorted `entries`, a `dropped` object, and `refusal` when a
plan would be refused.

#### Scenario: Entry rows identify each reservation

- **WHEN** an import result is rendered with `--format json`
- **THEN** each `entries` row carries `kind` (`site_id`, `tenant`,
  `address_space`, `source`, `site_mapping`, `subnet_pool`, `service_address`,
  or `udp_port`), `key`, `target`, and `action`, plus `site` for `udp_port`
  rows, `tenant` and `space` for rows inside a named tenant, `settings` for
  `source` rows, whose `key` is the source name and `target` its type, and
  `existing` for `unchanged`, `update`, and `conflict` rows

#### Scenario: Refused plan names its reason

- **WHEN** `--plan` runs against a non-empty target without `--merge`
- **THEN** the `import` object carries `refusal` `"non_empty_target"`; the
  other values are `"conflict"` and `"unknown_keys"`

### Requirement: Transfer output is sanitized

Under `--sanitize identity` or `strict`, export SHALL redact identities in the
document and import SHALL redact identities in its report, using the same
rules as the list commands. Values from the import source SHALL be redacted
in error messages too, including before validation finishes.

#### Scenario: Sanitized export hides site names

- **WHEN** an operator runs `tsipam registry export --sanitize identity`
- **THEN** site names, owners, CIDRs, service identities, service addresses,
  tenant and space names, source names, identifying source setting values, and
  UDP-port site and device labels in the document are placeholders, and numeric
  site IDs, port numbers, source types, and setting names stay visible

#### Scenario: Sanitized tenants stay distinct

- **WHEN** tenants `acme` and `globex` are exported under `--sanitize identity`
- **THEN** their placeholders differ, so the document still holds two tenants
