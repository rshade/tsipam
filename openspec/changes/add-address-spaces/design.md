# Design: Address spaces beyond the tailnet

## Context

See `proposal.md` for motivation. What shapes the approach:

- A pool is keyed by CIDR alone: in the HuJSON map, in `registry.Store`
  (`SubnetPools`, `PutSubnetPool`), and in the SQLite primary key
  `(tailnet_id, cidr)`. One registry cannot hold a CIDR twice.
- `add-sqlite-store` merged first (#56). A `Store` now has three implementations,
  and `sqlitestore` records one audit event per `Put*` and effective `Delete*`,
  with `CHECK` constraints that list every kind and action.
- A registry key (`--tailnet`) is the only isolation today: one file per key, and
  `tailnet_id` on every SQLite table. Site IDs, Service addresses, and UDP ports are
  scarce per tailnet, so tenants that share a tailnet share them.
- `planner.compareSubnetPools` reports every pool without a route as
  `reserved_but_unadvertised`, and `policycheck.Compare` reports every
  unreferenced pool as drift. Verified: one on-prem pool makes `check-policy`
  exit 1.
- `routeInventory` decodes only the site ID of a via route. `tsacl` v0.1.0 has
  no exported decoder for the embedded IPv4 prefix.
- Site names are free-form labels that decide collisions. They are not
  identifiers, and `siteIDs` values use the same labels.
- Verified against the working build: rewriting an entry drops fields that this
  version does not know (`usage` on a pool, `space` on a site ID), while an
  unknown top-level map survives byte for byte.

The lines between the tools, set by the owner on 2026-11-25:

| Tool | Role |
| --- | --- |
| `tsacl` | ACL tool: authors and checks policy |
| `tsacl/pkg/policycore` | Typed policy library |
| `tsacl/pkg/ipcalc` | Calculator library, no state |
| `tsipam` | Calculates and stores; the only one that does both |

### What a policy can and cannot tell us

No large 4via6 policy was available locally (the largest fixture has two via
prefixes), so a synthetic one was read: 24 sites drawing on 3 ranges, 108 via
prefixes of which 48 are distinct, in `autoApprovers`, `ipsets`, and `grants`.

- The site ID is hexadecimal. All 24 read differently in decimal, and several
  hex spellings are plausible decimals: `14` is 20, `31` is 49.
- The policy holds no site name, so only a separate record can supply one.
- One `/16` appears at 21 sites, so the IPv4 range identifies nothing.
- `check-policy` reads only `ipsets` and `hosts`, so 19 of the 48 distinct
  prefixes are invisible to it.

These are properties of the encoding and of current code. The counts describe
the sample, not real tailnets.

## Goals / Non-Goals

**Goals:**

- One implementation of overlap, allocation, and comparison rules, with the
  space as a parameter.
- Byte-identical behavior for registries that use none of this.
- Several tenants in one registry, and several sites in one space, from the start:
  both decide stored keys.
- A model that `add-live-sources` can extend without another format change.

**Non-Goals:**

- Reading any network other than the tailnet (`add-live-sources`).
- Importing existing sites from a policy or live state. The later change must
  read the whole policy, and copying live state into the registry still needs
  its own decision under `CONTEXT.md`.
- Widening `check-policy` beyond `ipsets`.
- Writing to any network, DNS, or policy.
- Spaces for Service addresses and UDP ports. Both are tailnet concepts.
- Renaming `--tailnet`, `{tailnet}` paths, or `<tailnet>.ipam.hujson`. They are
  contracts and already accept an alias.
- Nested spaces or tenants, or address translation between spaces.
- Access control between tenants. `add-serve-tsnet` owns it (D13).
- Tenant ownership of pools in the `tailnet` space, or of site IDs, Service
  addresses, and UDP ports.
- A `--tenant` filter on `plan`, `check`, `check-policy`, or `registry history`. Rows
  and events name their tenant. Additive later.
- A `--space` filter on `registry history`. `--key` finds a pool in every space,
  and each event names its space. Additive later.
- A `calc via` command. `tailscale debug via` converts both ways, and `space map`
  and `subnet list` cover the registry's needs.

## Decisions

### D1. A tenant holds spaces, and a space is a named container

`tenants` is a new top-level map. A registry is still one tailnet, and several
tenants may share it. `subnetPools` keeps its meaning and place as the space
`tailnet` of the tenant `default`, so no registry needs migrating.

```hujson
"tenants": {
  "acme": {
    "owner": "netops",
    "addressSpaces": {
      "corp": {
        "sites": {"3": "Boston", "4": "Chicago"},
        "subnetPools": {"10.1.0.0/16": "Boston", "10.2.0.0/16": "Chicago"},
      },
    },
  },
  "globex": {
    "addressSpaces": {
      "corp": {
        "sites": {"9": "Boston"},
        "subnetPools": {"10.1.0.0/16": "Boston"},
      },
    },
  },
},
```

A space is identified by tenant and name, so two tenants may both have `corp`.
Spaces of the default tenant sit under `tenants.default`, so there is one place to
look.

Only the default tenant has a `tailnet` space. Direct subnet routes share one route
table, so equal CIDRs of two tenants cannot both be routed there. A named tenant's
command therefore requires `--space`, and `tailnet` is a reserved space name in
every tenant.

*Alternative:* a tenant is a registry key, as today. It does not separate tenants
that share a tailnet, which is what 4via6 makes possible.

*Alternative:* a tenant above registry keys. It needs an index across files and
reads across registries, which no command does.

*Alternative:* a tenant field on each space. Names would still collide, because the
map key would be the name alone.

### D2. A space maps site IDs, each bound to a site

`sites` inside a space binds each site ID to the site label its routes serve. An ID
reaches only the pools with that label, so a route of Chicago's ID that carries a
Boston pool is drift. A space has any number of IDs, and two IDs may bind one site.
An ID belongs to one space, because site IDs are scarce per tailnet, not per tenant.

The bound label is stored, not read from `siteIDs`, because that label is
tailnet-wide (`acme-boston`) and pool labels are the tenant's own (`Boston`).
`space map` uses the reserved label unless `--site` is given.

The mapping sits in the space rather than on the site-ID entry, because an older
binary that re-reserves a site ID would drop the field.

The cost is a cross-map reference. `space map` requires the ID to be reserved.
`site-id release` refuses an ID that a readable tenant maps, and a tenant that
cannot be read does not block it. A dangling mapping can then arise only from a hand
edit or a malformed tenant, and `plan` and `check` fail closed on it. SQLite has no
foreign key from a mapping to its site ID for the same reason.

### D3. `usage` is on the pool; reachability is derived

Whether the tailnet should carry a pool depends on its space, its site, and its
`usage`. Only `usage: "external"` is stored. An enum, rather than a boolean, leaves
room for values such as a migration hold.

An older binary that rewrites an external pool in `subnetPools` drops `usage`. The
result is drift in `check`, not silent loss of protection: the pool still blocks
overlaps.

| Space | Family | `routed` | `external` |
| --- | --- | --- | --- |
| default | both | compared with routes | `external` or `conflict` |
| named, site mapped | IPv4 | compared with that site's via routes | `external` or `conflict` |
| named, site not mapped | IPv4 | `external` | `external` or `conflict` |
| named | IPv6 | `external` | `external` |

A conflict ignores the site: within one space the addresses are one plane, so any
mapped ID that carries an external pool is wrong. A space with no mapping has no
routes, so it has no conflicts.

### D4. The store takes a space reference

```go
type SpaceRef struct{ Tenant, Name string } // zero value: the default space

SubnetPools(SpaceRef) (map[string]PoolEntry, error)
PutSubnetPool(ref SpaceRef, cidr string, entry PoolEntry) error
DeleteSubnetPool(ref SpaceRef, cidr string) (bool, error)
Tenants() ([]string, error)
Tenant(name string) (TenantEntry, bool, error)
PutTenant(name string, metadata ReservationMetadata) error
DeleteTenant(name string) (bool, error)
PutAddressSpace(ref SpaceRef, metadata ReservationMetadata) error
DeleteAddressSpace(ref SpaceRef) (bool, error)
PutSiteMapping(ref SpaceRef, id, site string) error
DeleteSiteMapping(ref SpaceRef, id string) (bool, error)
```

`TenantEntry` holds metadata and spaces; `SpaceEntry` holds metadata, site mappings,
and pools, because a mapping is listed with the pool count of its site. `PoolEntry`
embeds `Entry` and adds `Usage`. Metadata and mappings are written separately, so
each mutation is one changed thing and one history event.

**Validation is per tenant.** `Tenants()` fails only when the map itself cannot be
read: not an object, or duplicate, near-miss, or invalid names. `Tenant(name)`
returns that tenant's own error, so one tenant's bad edit does not stop another's
commands. A site ID mapped by two tenants makes both invalid. Commands that need
every tenant (`plan`, `check`, `check-policy`, `space map`) fail on any of them.
`TxOptions.Require` keeps naming top-level maps, and `MapTenants` there means all
of them.

`MapSubnetPools` still means the default space only, which keeps a malformed
`tenants` from blocking default-space commands.

A store refuses to delete a tenant or space that is not empty. The `Ledger` refuses
first, with the dependents named; the store's refusal keeps a missed check from
removing pools without their audit events. Reading pools of an absent space returns
none; putting one there is an error, as is mapping a site ID that another space maps.

### D5. Decoding belongs to `addrspace`, attribution to `tsipam`

`tsacl/pkg/policycore/addrspace` gains two pure functions (rshade/tsacl#87):

```go
MapVia(siteID uint32, v4 netip.Prefix) (netip.Prefix, bool)
UnmapVia(prefix netip.Prefix) (siteID uint32, v4 netip.Prefix, ok bool)
```

`UnmapVia` accepts what `addrspace.SiteID` accepts. `tsipam` adds the stateful half,
`internal/addrplan`: given the tenants, it attributes a via prefix to a tenant, space,
and site, and formats the label. `planner`, `policycheck`, and `Ledger` all use it, so
the rule exists once.

*Alternative:* put the codec in `ipcalc`, since it is arithmetic. The `ipcalc` spec
excludes Tailscale-specific concepts, while `addrspace` is policy-agnostic, owns the
via range and `SiteID`, and is tested against Tailscale's own encoder.

*Alternative:* decode locally until the release. `CONTEXT.md` forbids
reimplementing address logic, so the release comes first (task 1.2).

### D6. Labels are output, never keys

`4via6:<id>:<site>:<cidr>` is derived when rendering, for example
`4via6:3:Boston:10.1.0.0/16`. A site label may hold `:`, but the label still parses:
the ID is the second field and the IPv4 CIDR, which has no `:`, is the last. The ID
is always decimal. The tenant is not in the label, because an ID is unique in the
tailnet.

In JSON, pools and rows carry `tenant` and `space`, and where 4via6 applies a
`mappings` array of `{label, site_id, site, cidr, route}`, one per mapped ID, ordered
by ID. Under sanitization the label is rebuilt from already-sanitized parts, so it
lines up with the other fields.

### D7. Comparison order and attribution

1. Decode each live route. If its site ID is mapped, attribute it to that tenant,
   space, and site.
2. Compare the default space with all routes as today, except that an attributed
   route never becomes `unreserved_but_live` there. It may still match an IPv6
   pool someone reserved for the via prefix, so adopting a mapping never turns a
   matched row into drift.
3. For each named space, compare each mapped site's IPv4 routed pools with that
   site's decoded prefixes, using the same function.
4. Apply the external rules per space.

Every tenant is compared, because a shared tailnet has one set of routes. Rows order
by kind, tenant (default first), space (default first), then address.

Default routes never conflict with external space: an exit node advertises
`0.0.0.0/0` without claiming the ranges inside it. Any other broader route does
conflict, because it does attract that traffic.

### D8. Allocation in a space

`Ledger.AllocateSubnetPool` takes the space reference. Inside the transaction it
reads the space, and then:

- default: uses `live_taken` as now;
- at least one mapping: decodes `live_taken` and keeps the prefixes of every ID the
  space maps, whatever the site, because the space is one plane;
- no mapping: ignores `live_taken`.

The CLI must decide whether to read devices before the call, so it lists spaces
first. A space can be mapped in between. The payload therefore gains a `live_read`
boolean, because an empty `live_taken` is indistinguishable from an omitted one on
the wire. The ledger refuses a mapped space when `live_read` is false.
`add-serve-tsnet` moves this read to the server and can drop the flag there.

### D9. API and errors

`tenant` and `space` are optional attributes on the four subnet methods (query for
`GET` and `DELETE`, body for `POST`). New methods: `list_tenants`, `reserve_tenant`,
`release_tenant` under `/tailnet/{tailnet}/ipam/tenants`, and `list_spaces`,
`reserve_space`, `release_space`, `map_space`, `unmap_space` under
`/tailnet/{tailnet}/ipam/spaces`, with an optional `tenant`.

| Condition | goa error | Exit | `error_code` |
| --- | --- | --- | --- |
| Unknown tenant or space, bad name or usage, unreserved site ID, named tenant without a space | `invalid_input` | 2 | `validation_error` |
| Case variant, ID already mapped elsewhere or to another site | `collision` (409) | 1 | `registry_collision` |
| Tenant, space, or site ID in use | `collision` (409) | 1 | `registry_collision` |

`adopt-ax-go-runtime` fixes the codes that exit 1, so a key in use reuses the
collision code instead of adding one. The message names the dependents, which is
what distinguishes the remedy. `release_site_id` gains the `collision` error.

### D10. Where the scope is stated

`CONTEXT.md` is the authority. Its identity section says tsipam plans a network's
address space, Tailscale first, for one or more tenants and sites. The hard no
becomes "never writes to a network it plans", the tool table above is added, and the
verification questions follow. `ROADMAP.md` gains, in the owner's order: cloud VPCs,
DNS and DHCP, routers and firewalls, IPAM systems. Parked: importing existing sites,
and plugins with writes. "On-prem CIDR planning" leaves Parked, because this change
is its first slice.

### D11. SQLite keeps tenants and spaces in their own tables

Migration `0002` adds four tables and leaves `subnet_pools` as the default space,
which mirrors D1:

- `tenants (tailnet_id, name, metadata)`, with a `CHECK` on the name grammar and a
  unique index on `name COLLATE NOCASE`.
- `address_spaces (tailnet_id, tenant, name, metadata)`, the same within a tenant, and
  a `CHECK` on the reserved name.
- `space_sites (tailnet_id, site_id, tenant, space, site)`, keyed by
  `(tailnet_id, site_id)`, which is what makes an ID map once in a tailnet.
- `space_pools (tailnet_id, tenant, space, cidr, range columns, site, usage, metadata)`,
  keyed by its first four columns, with the two overlap triggers of `subnet_pools`
  narrowed to one tenant and space.

Each child refers to its parent by a foreign key that does not cascade, for the same
reason. `subnet_pools` gains a nullable
`usage` column by `ALTER TABLE`. `MapSubnetPools` therefore reads exactly one table,
so an invalid row elsewhere cannot block the default space, and no pool row is copied.

Other programs may write with foreign keys off, so reads also treat an orphan row, a
non-canonical name, and an unknown usage as an invalid tenant. An orphan counts
against the tenant it names.

*Alternative:* `tenant` and `space` columns in `subnet_pools`. One table and one set
of triggers, but it rebuilds the table, and an invalid row in any space would sit in
the map that default-space commands read.

*Alternative:* edit `0001_init.sql`, because no release has shipped it. A database
built from `main` would then pass the version check with the wrong schema.

An older `tsipam` refuses an upgraded database, so D2's and D3's older-writer risks
exist only for HuJSON.

### D12. History records tenants and spaces

SQLite cannot alter a `CHECK`, so `0002` also rebuilds `events`: create, copy with
ids, drop, rename. Dropping the table drops its indexes and the three append-only
triggers, so the migration recreates them. Ids are kept, and `AUTOINCREMENT` continues
after the highest. Verified on a prototype: three events kept ids 1 to 3, and the next
event was 4.

- New kinds: `tenant` and `address_space`, keyed by name with an empty target, and
  `site_mapping`, keyed by site ID with the bound site as its target.
- `ActionMap` and `ActionUnmap` join the actions, for site mappings.
- `Event` gains `Tenant` and `Space`, set on every event inside a named space, and
  `EventValue` gains `Usage`, set only for `external`.
- In JSON these are absent when empty. Human output appends `tenant=<name>` and
  `space=<name>` columns only to events that have them, so existing lines keep their
  bytes.
- `Identities` gains `Tenants` and `Spaces`, from both stores, so error text can be
  swept.

### D13. What tenancy is, and is not, here

A tenant separates names, pools, mappings, and failures. It is not access control: a
local caller who can open the registry can read every tenant. `add-serve-tsnet` adds
a `Tenants` scope to its grants (task 6.2), and until then no server exists.

A refusal may name a tenant or space of another tenant: a collision over a site ID or
a name, or the release of a mapped site ID. That is right for a local operator and a
leak for a tenant-scoped caller, so `add-serve-tsnet` withholds it. Site names stay
visible there, as that change decided, because reserving already implies reading.
A caller scoped to only some tenants is denied a read that covers the whole registry,
because a filtered comparison could look clean while another tenant drifts.

An advertised default route is still drift when no pool contains it, as it was before
this change. It only never conflicts with external space.

Site IDs, Service addresses, UDP ports, and the `tailnet` space stay tailnet-wide.
They are scarce per tailnet, so a tenant cannot own a private copy.

## Risks / Trade-offs

- [The label resembles a Tailscale identifier but is tsipam's own] → Document it as
  tsipam notation, and always print the real via route beside it.
- [An old binary edits a new registry] → It ignores `tenants` and keeps its bytes.
  D3 limits the rest to visible drift. `docs/reference/registry-format.md` says to
  upgrade every writer before using `usage`.
- [A policy pastes `:14:` and the operator maps `14`] → `space map` takes the prefix,
  echoes the decimal ID, and requires it to be reserved.
- [A pool's site label and the bound label differ by a typo] → The pool is then
  `external` and the route is `unreserved_but_live`, so `check` fails. `space list`
  shows each mapped site's pool count.
- [Four planned changes assume one tenant and space] → Sequence this first, and
  revise them (task 6.2) before anyone applies them.
- [The `events` rebuild loses history or its append-only triggers] → One transaction;
  tests compare every event before and after, and repeat the append-only integrity
  tests on an upgraded database.
- [The SQLite upgrade is one-way] → The first command that is not a dry run upgrades.
  The how-to says to upgrade every writer and copy the database first.
- [A larger schema lengthens the window of a dry-run read] → Accepted. SQLite parses the
  schema while a rehearsal reads the file: 0.37 ms before, 0.48 ms after. Under `-race`
  with heavy load in one process, `TestImageIsConsistentUnderWriters` can now time out;
  CI does not use `-race`. Shortening the window is tracked in rshade/tsipam#63.
- [Attribution relies on the registry being right] → A match still means only that
  presence agrees. Labels do not prove which physical site a router serves, as
  today.

## Migration Plan

1. Release `tsacl` with the codec.
2. Archive `add-sqlite-store`, and merge this before `add-registry-export-import`.
3. A HuJSON registry needs no migration. Upgrade all writers before using tenants,
   spaces, or `usage`. A SQLite database upgrades itself to version 2 on first use.
4. Rollback of a HuJSON registry: an older binary keeps `tenants` intact and ignores
   it, so mapped via routes return to IPv6 rows and external pools become drift.
   Rollback of a SQLite registry: restore the copy made before the upgrade.
