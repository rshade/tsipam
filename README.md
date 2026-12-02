# tsipam

Allocate and plan a network's address space, Tailscale first: 4via6 site IDs,
subnet CIDR pools for sites, per-service `/32` reservations for Tailscale
Services, and per-device UDP listen ports. Tenants and named address spaces plan
on-prem and cloud ranges beside them, including ranges that several sites or
tenants reuse. It is read-only toward every network it plans and writes only
its own registry.

> **Module** `github.com/rshade/tsipam`. Conforms to the AX
> conventions in [`docs/reference/ax-conventions.md`](docs/reference/ax-conventions.md):
> command results are written to **stdout**, as human text on a terminal and
> as one JSON document otherwise (`--format` or `AGENT_MODE` selects either);
> structured logs and a JSON error object go to **stderr**. Task-oriented guides, reference pages, and a tutorial live
> under [`docs/`](./docs/README.md).

`tsipam` complements, and does not duplicate, two existing tools: `tail-acl`'s
`ipset`/`autoApprovers` are authoring-only (they label or edit ACL policy text,
with no allocation or conflict detection), and `tailnet-audit`'s
`subnet-route-overlap` and `4via6-site-id-collision` checks
own collision detection in what is already live. `tsipam` reserves address
space before it is advertised and compares those reservations with live use.

## Contents

- [Documentation](#documentation)
- [Status](#status)
  - [Shipped](#shipped)
    - [`devices list`](#devices-list)
    - [`plan` and `check`](#plan-and-check)
    - [`check-policy <acl-file>`](#check-policy-acl-file)
    - [`site-id reserve <id> <site-name>`](#site-id-reserve-id-site-name)
    - [`site-id release <id>`](#site-id-release-id)
    - [`site-id list`](#site-id-list)
    - [`subnet reserve <cidr> <site-name>`](#subnet-reserve-cidr-site-name)
    - [`subnet allocate <pool-cidr> --size <n> <site-name>`](#subnet-allocate-pool-cidr---size-n-site-name)
    - [`subnet release <cidr>`](#subnet-release-cidr)
    - [`subnet list`](#subnet-list)
    - [`tenant list`](#tenant-list)
    - [`tenant reserve <tenant-name>`](#tenant-reserve-tenant-name)
    - [`tenant release <tenant-name>`](#tenant-release-tenant-name)
    - [`space list`](#space-list)
    - [`space reserve <space>`](#space-reserve-space)
    - [`space release <space>`](#space-release-space)
    - [`space map <space> <site-id>`](#space-map-space-site-id)
    - [`space unmap <space> <site-id>`](#space-unmap-space-site-id)
    - [`source add <space> <name>`](#source-add-space-name)
    - [`source remove <space> <name>`](#source-remove-space-name)
    - [`source list [space]`](#source-list-space)
    - [`service reserve <address> <service-name>`](#service-reserve-address-service-name)
    - [`service release <address>`](#service-release-address)
    - [`service list`](#service-list)
    - [`port reserve <port> <device> --site <site>`](#port-reserve-port-device---site-site)
    - [`port release <port> --site <site>`](#port-release-port---site-site)
    - [`port list [--site <site>]`](#port-list---site-site)
    - [`calc split`](#calc-split)
    - [`calc aggregate`](#calc-aggregate)
    - [`calc next-free`](#calc-next-free)
    - [`calc info`](#calc-info)
    - [`registry history`](#registry-history)
    - [`registry export`](#registry-export)
    - [`registry import <file>`](#registry-import-file)
    - [`ui`](#ui)
  - [Inputs by position or by flag](#inputs-by-position-or-by-flag)
  - [Preview, approve, and retry](#preview-approve-and-retry)
  - [Registry format](#registry-format)
  - [Machine-readable and diagnostic output](#machine-readable-and-diagnostic-output)
  - [Not yet implemented](#not-yet-implemented)
- [Build](#build)
- [License](#license)

## Documentation

The pages under [`docs/`](./docs/README.md) are organized by the task they
help with; this README stays the command and flag reference.

- Tutorials
  - [Reserve your first address space](docs/tutorials/first-address-plan.md):
    build a registry from nothing, watch it refuse a conflicting reservation,
    and finish with an offline policy check that passes.
- How-to guides
  - [Adopt tsipam for an existing tailnet](./docs/how-to/adopt-existing-tailnet.md):
    record routes, site IDs, and Services that are already live so `check`
    catches later drift.
  - [Gate address space in CI](./docs/how-to/gate-address-space-in-ci.md):
    run `check-policy` on pull requests and a credentialed `check` after
    merge or on a schedule.
  - [Redact output for sharing](./docs/how-to/redact-output-for-sharing.md):
    sanitize a report before it leaves the team.
  - [Run a SQLite registry](./docs/how-to/run-a-sqlite-registry.md): share one
    registry between concurrent writers and keep an audit history.
  - [Use tsipam from an MCP client](./docs/how-to/use-from-an-mcp-client.md):
    serve the commands to an agent as tools, over stdio.
  - [Look at a registry in a browser](./docs/how-to/use-the-web-ui.md): serve
    read-only pages from your own machine.
  - [Smoke-test a release](./docs/how-to/release-smoke.md): exercise a built
    binary and the release archives before merging a release PR.
- Reference
  - [Exit codes and error objects](./docs/reference/exit-codes.md): the three
    exit codes, the JSON error object, and every error code.
  - [Registry backends](./docs/reference/registry-backends.md): choosing
    between HuJSON files and SQLite, and what each guarantees.
  - [Registry format](./docs/reference/registry-format.md): the
    `<tailnet>.ipam.hujson` shape, metadata fields, and validation rules.
  - [JSON envelope](./docs/reference/json-envelope.md): how the output format
    is chosen, the JSON document, and the fields each command adds.
- Explanation
  - [Registry and live state](./docs/explanation/registry-and-live-state.md):
    why the registry exists, what a comparison can and cannot conclude, and
    where sibling tools take over.

## Status

### Shipped

Working commands manage the local address-space registry, perform stateless
CIDR arithmetic, and inspect the live tailnet:

#### `devices list`

Read-only command that lists all devices on the tailnet, including their addresses,
advertised and enabled routes, tags, user, OS, and hostname. Requires the Tailscale API client to be configured:

```bash
export TAILSCALE_TAILNET=myorg
export TAILSCALE_API_KEY=tskey_...
tsipam devices list
```

Or use OAuth credentials:

```bash
export TAILSCALE_TAILNET=myorg
export TAILSCALE_OAUTH_CLIENT_ID=...
export TAILSCALE_OAUTH_CLIENT_SECRET=...
tsipam devices list
```

Human output is tab-separated. The first three columns stay the device name,
addresses, and `routes=` advertised list. Later columns are `enabled=`,
`pending=` (advertised routes that are not enabled), `tags=`, `user=`,
`os=`, `hostname=`, `authorized=`, and `ephemeral=`. `--tag subnet` keeps
only devices carrying `tag:subnet`.

Use `-format json` for the versioned machine contract. Each device object
includes `tags`, `enabled_routes`, `authorized`, `ephemeral`, `user`, `os`,
and `hostname` beside `name`, `addresses`, and `advertised_routes`. Empty
slices are `[]`.

Set `TAILSCALE_SANITIZE=identity` or `strict` when the output must not expose
device names, addresses, routes, users, hostnames, or the tailnet name.
Tags stay visible at `identity` and are redacted at `strict`. OS,
`authorized`, and `ephemeral` stay visible at both levels.

#### `plan` and `check`

Compare the local registry with live advertised routes and Tailscale Services.
Both commands are read-only: they read one registry snapshot and collect devices
and Services through the API without changing either source. Use the credentials
shown under `devices list`, with permission to read both devices and Services.
`TAILSCALE_TAILNET` is required and always selects the live source. `--tailnet`
selects the registry alias, defaulting to `TAILSCALE_TAILNET` when omitted.
See also the [adoption guide](./docs/how-to/adopt-existing-tailnet.md) and
[Registry and live state](./docs/explanation/registry-and-live-state.md).

```bash
export TAILSCALE_TAILNET=myorg
tsipam plan --registry-dir /etc/tsipam --tailnet production
tsipam check --registry-dir /etc/tsipam --tailnet production --format json
```

The commands use these matching rules:

| Allocation | A reservation matches when… |
| --- | --- |
| Site ID | Its numeric ID appears in an advertised 4via6 route. |
| Subnet pool | It contains an entire advertised route of the same address family. |
| Service address | The reserved IPv4 address belongs to the reserved `svc:` identity. |

A `/16` pool can therefore match an advertised `/24`; a `/24` reservation does
not match a broader `/16` route. IPv4-mapped prefixes are normalized to IPv4.
4via6 routes contribute their encoded site ID and their actual IPv6 prefix;
they do not implicitly advertise their embedded IPv4 range. Multiple routers
advertising the same route are grouped as evidence. Site labels are registry
annotations, so a matching numeric ID does not prove physical-site ownership.

Each report row has an allocation `kind`, a `key` (ID, CIDR, or address), and
one of these states:

- `matched`: the reservation has matching live evidence.
- `reserved_but_unadvertised`: the reservation has no matching evidence.
- `unreserved_but_live`: live use has no covering reservation.
- `conflict`: a reserved service address is assigned to a different service,
  or to multiple distinct services. A pool marked `external` that a live route
  overlaps is also a conflict.
- `external`: an `external` pool that no live route overlaps. It is planned
  off the tailnet, so it is not drift.

Named tenants and spaces add rows. A row in a named space carries `space`, and
a row in a named tenant carries `tenant`. A row whose evidence includes a 4via6
route carries `mappings`, the labels of the routes behind it. A 4via6 route whose
site ID a space maps is compared with that space's pools for the bound site.
Two spaces that reuse one range therefore get one row each, and only the space
whose site ID is advertised matches. To list only the rows of named spaces:

```bash
tsipam plan --registry-dir /etc/tsipam --tailnet production --format json \
  | jq '.data.comparison.entries[] | select(.space) | {tenant, space, key, state}'
```

`plan` exits **0** after any complete comparison. `check` emits the same report
and exits **1** when at least one row differs; it exits **0** when all rows match.
Both exit **2**, with diagnostics on stderr and no report on stdout, if the
registry, credentials, either API request, or live allocation data is invalid.
An unavailable Services endpoint is an error even when the registry has no
service reservations. Empty lists from both endpoints are valid observations.
Each API request has a 30-second timeout and honors command cancellation.

Human output is tab-separated with quoted evidence and a final drift count.
JSON adds a `comparison` object to `data` in the versioned envelope (spread out
here; `meta` is shown [below](#machine-readable-and-diagnostic-output)):

```json
{
  "data": {
    "schema_version": "2",
    "tool": "tsipam",
    "command": "check",
    "status": "drift",
    "message": "found 1 allocation drift(s)",
    "tailnet": "production",
    "comparison": {
      "live_tailnet": "myorg",
      "drift_count": 1,
      "entries": [
        {
          "kind": "subnet_pool",
          "state": "reserved_but_unadvertised",
          "key": "10.20.0.0/16",
          "expected": "branch-office",
          "observed": [],
          "routes": []
        }
      ],
      "excluded": ["udp_port"]
    }
  }
}
```

On drift `check` also writes an error object to stderr, with `error_code`
`drift_detected` and the count in `context.drift_count`.

Entries are ordered by kind (site IDs, subnet pools, service addresses), then
tenant and space (the default first, then by name), then numeric ID or network
address and prefix length. Evidence is sorted and
deduplicated. Empty results and evidence remain JSON arrays. `expected` is
omitted for unreserved live entries. `drift_count` counts rows that are neither
`matched` nor `external`; it is not a count of affected devices.

UDP listen ports are explicitly excluded because the API does not expose live
listen-port configuration. Service IPv6 addresses are outside the IPv4 service
registry's scope. Advertised routes, including default routes, participate even
if not approved or currently usable. A match does not establish reachability,
policy approval, or operational health. The two API reads are consecutive
observations, not an atomic control-plane snapshot. Live-only overlap and 4via6
collision analysis remains owned by `tailnet-audit`; these commands compare
registry intent with live evidence.

Use `--sanitize identity` or `strict` to redact registry and live tailnet names,
site labels, device and service identities, addresses, and routes. Numeric site
IDs, states, counts, and exclusions remain visible. A fixed
`TAILSCALE_SANITIZE_KEY` produces stable placeholders scoped to the registry
alias, including for live evidence. API error bodies are omitted from diagnostics;
errors retain the collection operation and HTTP status when available.

A space that declares [sources](#source-add-space-name) is also compared with
them: each such row carries `origin=sources`. Every declared source is read by
default. `--only` limits a run to `tailnet`, or to a space with sources (named by
its name in the default tenant, or as `tenant/space`), and lists what it left out
under `excluded`. Without `tailnet` it needs no Tailscale variable. A value that
names no space with sources exits 2. See
[Check AWS VPCs against the registry](./docs/how-to/check-aws-vpcs.md).

```bash
tsipam check --only acme/prod --registry-dir /etc/tsipam --tailnet production
```

#### `check-policy <acl-file>`

Compares every authored ipset definition in a local HuJSON policy with subnet
pools in the selected registry. It runs offline without API credentials and
leaves both files unchanged.
See also [Gate address space in CI](./docs/how-to/gate-address-space-in-ci.md).

```bash
tsipam check-policy policy.hujson --registry-dir /etc/tsipam --tailnet production
tsipam check-policy policy.hujson --registry-dir /etc/tsipam --tailnet production --format json
```

Each effective authored CIDR needs **one containing reservation**. For example,
an authored `192.0.2.0/25` matches a reserved `192.0.2.0/24`. Two adjacent `/25`
reservations do not jointly satisfy an authored `/24`. A reservation counts as
referenced when it overlaps any effective authored CIDR, including a smaller
subnet inside the pool. A broad authored CIDR can therefore be unreserved while
the smaller pools it overlaps are referenced.

Named spaces take part too, and every tenant's spaces are compared. A 4via6
prefix in a policy is decoded to its site ID. It matches only a pool of the site
that ID is mapped to, in the space that maps it, so the same prefix can match in
one space and not in another. Rows in a named space carry `space`, and rows of a
named tenant carry `tenant`. A pool that no authored prefix can reach, such as an
IPv4 pool whose site no mapped ID reaches, is `external` and adds nothing to the
drift count.

The static resolver supports IPv4/IPv6 addresses, CIDRs, address ranges,
`host:` aliases from the policy's `hosts` object, nested `ipset:` references,
and ordered `add`/`remove` operations. When a set removes members, all its
operations must be explicit. These forms follow the
[Tailscale ipset syntax](https://tailscale.com/docs/features/tailnet-policy-file/ip-sets).
Only addresses remaining after the operations participate. Adjacent authored
additions remain separate, and duplicate effective CIDRs within one ipset are
deduplicated. Host aliases must resolve to a literal address or CIDR.

`autogroup:internet`, dynamic selectors, missing references, cycles, malformed
definitions, and ambiguous duplicate keys produce an error. Expansion is
limited to 128 nested levels and 65,536 materialized prefixes across definitions;
large networks such as IPv6 `/0` do not enumerate hosts. There is no partial
report on incomplete input. All ipset definitions participate even if unused
by ACLs or grants. This command does not validate unrelated policy fields,
assess grant reachability, or compare site IDs, service addresses, or UDP ports.

Both output formats include matched and drifting rows. JSON adds
`policy_comparison` to `data` in the standard envelope:

- `authored`: rows with `ipset`, `cidr`, `state`, and containing `pools`.
  States are `matched` or `authored_but_unreserved`.
- `reserved`: rows with `cidr`, `site`, `state`, and referencing `ipsets`.
  States are `matched` or `reserved_but_unreferenced`.
- `drift_count`: the number of unmatched rows across both directions.

Authored rows sort by ipset name, then network address and prefix length.
Reserved rows sort by network address and prefix length; evidence sorts
lexically. Empty arrays remain arrays. The command exits **0** for consistency,
**1** after reporting drift, or **2** for invalid invocation, unreadable or
incomplete input, or output failure. `--sanitize identity` and `strict` redact
ipset names, CIDRs, site labels, and registry aliases consistently in both
directions; counts and classifications remain visible.

#### `site-id reserve <id> <site-name>`

Reserves a 4via6 site ID in the local registry. Refuses with an error if the ID
is already reserved for a different site. Reserves the same ID and site name
again in a no-op (idempotent). Creates the registry file if it does not exist.

```bash
tsipam site-id reserve 1 hq-vpc
tsipam site-id reserve 2 branch-office
```

Select the registry directory and routing/storage key explicitly when needed:

```bash
tsipam site-id reserve 1 hq-vpc \
  --registry-dir /etc/tsipam \
  --tailnet production
```

`--owner`, `--description`, and `--ticket` attach optional ownership/tracking
metadata to the reservation; `--reserved-at` overrides the RFC 3339 timestamp
that is otherwise auto-stamped (UTC, now) the first time any of the other
three is set on a reservation that does not already carry one:

```bash
tsipam site-id reserve 1 hq-vpc --owner platform-team --ticket OPS-1234 \
  --description "HQ gateway, migrated from the old ACL"
```

Reserving the same id and site again amends only the fields explicitly
passed — a field left out keeps its stored value rather than being cleared —
so a later `--ticket OPS-5678` on its own updates just the ticket, leaving
`--owner` and the original `--reserved-at` untouched. A bare reserve (no
metadata flags at all) stays exactly as idempotent as before, including
against an already-owned reservation. Reserving the same id for a
*different* site is always refused as a collision, regardless of metadata.

#### `site-id release <id>`

Releases a reserved site ID. Errors if the registry file does not exist.
Releases a never-reserved ID as a no-op (not an error). Every `release` needs
[approval](#preview-approve-and-retry).

```bash
tsipam site-id release 1 --yes
tsipam site-id release 2 --yes --registry-dir /etc/tsipam --tailnet production
```

#### `site-id list`

Lists all reserved site IDs in the registry, sorted numerically by ID.
Errors if the registry file does not exist.

```bash
tsipam site-id list
tsipam site-id list --registry-dir /etc/tsipam --tailnet production
```

Human output is tab-separated (site ID, site name), plus a third
tab-separated field — space-separated `key=value` pairs, e.g.
`owner=platform-team ticket=OPS-1234` — appended only for a reservation that
carries metadata; a metadata-free reservation's line is unchanged. `-format
json` emits the same entries in the versioned envelope, with `owner`,
`description`, `ticket`, and `reserved_at` present only when set.

#### `subnet reserve <cidr> <site-name>`

Reserves a canonical IPv4 or IPv6 subnet CIDR pool for a site. Refuses an
exact duplicate or any containing/contained overlap already reserved for a
different site. Adjacent pools do not conflict, and overlaps owned by the same
site are permitted. Repeating the exact CIDR and site is an idempotent no-op.
This checks retained reservations whether or not they are advertised live; it
does not query the Tailscale control plane.

```bash
tsipam subnet reserve 10.20.0.0/16 hq-vpc
tsipam subnet reserve 2001:db8:20::/48 branch-office
```

`subnet reserve` accepts the same `--owner`, `--description`, `--ticket`, and
`--reserved-at` metadata flags as `site-id reserve`, with the same amend and
collision-regardless-of-metadata semantics described above.

CIDRs must already be in `net/netip`'s canonical form. For example,
`10.20.0.1/16` is rejected with a suggestion to use `10.20.0.0/16`, rather
than silently reserving a different network from the one written.

`subnet reserve` also takes `--tenant`, `--space`, and `--usage`, which select a
named space (see `tenant list` and `space reserve` below). Collisions and overlaps
apply only inside one space, so two spaces may hold the same CIDR. `--usage
external` marks a pool that no tailnet route may use, such as on-prem space. An
`external` pool still blocks overlaps and allocation, and `plan` and `check`
report it as `external`, not as drift, unless a live route enters it. The
usage is `routed` by default. A repeat without `--usage` keeps the stored usage.
The second example needs the tenant and space first: see
[`tenant reserve`](#tenant-reserve-tenant-name) and
[`space reserve`](#space-reserve-space).

```bash
tsipam subnet reserve 10.50.0.0/16 plant --usage external \
  --registry-dir /etc/tsipam --tailnet production
tsipam subnet reserve 10.1.0.0/16 Boston --tenant acme --space corp \
  --registry-dir /etc/tsipam --tailnet production
```

#### `subnet allocate <pool-cidr> --size <n> <site-name>`

Reserves the first free `/n` child of `<pool-cidr>` for a site in one
locked registry transaction, so two operators or CI jobs allocating from the
same pool at the same time receive different blocks. It is `calc next-free`
and `subnet reserve` composed correctly: the pick happens inside the same
lock as the write, instead of between two commands. Every subnet-pool
reservation in the registry, regardless of site, and every route advertised
by a live device count as taken, exactly as `calc next-free` counts them, so
the command needs the Tailscale API credentials used by `devices list` and
has no offline mode in the default space.

```bash
tsipam subnet allocate 10.20.0.0/16 --size 24 branch-office \
  --registry-dir /etc/tsipam --tailnet production
tsipam subnet allocate 2001:db8::/32 --size 48 branch-office --ticket NET-412
tsipam subnet allocate 10.20.0.0/16 --size 24 branch-office --format json | jq -r .data.cidr
```

Human output is one message line in the shape `subnet reserve` prints,
naming the reserved CIDR and site (`allocated subnet CIDR 10.20.1.0/24 for
"branch-office"`); `-format json` carries `cidr`, `site`, `changed`, and
any metadata in the versioned envelope. `subnet allocate` accepts the same
`--owner`, `--description`, `--ticket`, and `--reserved-at` flags as `subnet
reserve`.

`--tenant`, `--space`, and `--usage` work as they do for `subnet reserve`. The
pick looks only at the chosen space. The default space and a space with a mapped
site need the Tailscale API read. A space with no mapped site needs no
credentials, so `--space corp` allocates offline when `corp` is unmapped.

`--ticket` is the idempotency key. When a reservation already exists inside
the pool for the same site and ticket, the command reports it with
`changed=false` and exits 0 without writing anything, so a retried CI job
gets its original block back rather than a second one. Without `--ticket`,
every run allocates a fresh block. The pool argument follows `calc
next-free`'s rules rather than `subnet reserve`'s: host bits are masked and
IPv4-mapped prefixes of `/96` or longer are normalized to IPv4, and the
allocated child is always canonical.

If the pool is exhausted, the command exits with code 2, writes nothing to
stdout in either format, and writes `no free /n block in <pool>` to stderr,
matching `calc next-free`.

#### `subnet release <cidr>`

Releases an exact subnet-pool reservation. Errors if the registry file does
not exist; releasing a valid canonical CIDR that is not reserved is a no-op.

```bash
tsipam subnet release 10.20.0.0/16 --yes
```

#### `subnet list`

Lists all subnet-pool reservations sorted by network address. Human output is
tab-separated (CIDR, site name), with the same metadata third field as
`site-id list` when a reservation carries any; `-format json` emits
`subnet_pools` in the versioned envelope, `owner`/`description`/`ticket`/
`reserved_at` included only when set.

```bash
tsipam subnet list
tsipam subnet list --registry-dir /etc/tsipam --tailnet production
```

`--tenant` and `--space` list one named space. Without them the default space
(`tailnet`) is listed. In a space that maps site IDs, each pool whose site is
mapped gets a `4via6:<site-id>:<site>:<cidr>` label and the `via=<route>` that
encodes it, one per mapped ID. The label is derived from the registry and never
stored. A pool with usage `external` shows `usage=external`. In human output
these share one tab-separated column after the site: `usage=external` when set, then each label
followed by its `via=<route>`, then any metadata, all space-separated. JSON
carries the labels in `mappings` and the usage in `usage`.

```bash
tsipam subnet list --tenant acme --space corp \
  --registry-dir /etc/tsipam --tailnet production --format json
```

#### `tenant list`

Lists the tenants of the registry. A tenant is a named owner of address spaces,
so several tenants can share one registry and one tailnet, each with its own
names and failures. The default tenant, `default`, always exists and holds the
`tailnet` space, which every command uses when no `--space` is given. A named
tenant has no `tailnet` space, so its commands need `--space`. Read-only.

```bash
tsipam tenant list --registry-dir /etc/tsipam --tailnet production
tsipam tenant list --registry-dir /etc/tsipam --tailnet production --format json
```

Human output is tab-separated: the name, `spaces=<n>`, then metadata when
present. The default tenant comes first, and the others follow by name. JSON
carries a `tenants` array of `name`, `space_count`, and metadata.

#### `tenant reserve <tenant-name>`

Reserves a tenant, and creates the registry when absent. It takes `--owner`,
`--description`, `--ticket`, and `--reserved-at` with the rules of `site-id
reserve`. Repeating the same reservation changes nothing. Names follow the
space-name rules: 1 to 63 ASCII letters, digits, `.`, `_`, or `-`, starting with
a letter or digit. Case is kept, and two names that differ only in case collide,
so `Acme` cannot follow `acme`. `default` is implicit and cannot be reserved.

```bash
tsipam tenant reserve acme --owner netops --ticket NET-512 \
  --registry-dir /etc/tsipam --tailnet production
tsipam tenant reserve acme --dry-run --registry-dir /etc/tsipam --tailnet production
```

#### `tenant release <tenant-name>`

Releases a tenant that holds no space. A tenant with a space is refused with
exit 1 and the reason on stderr, so release its spaces first. Releasing an absent
tenant is a no-op. Every release needs [approval](#preview-approve-and-retry).

```bash
tsipam tenant release acme --yes --registry-dir /etc/tsipam --tailnet production
```

#### `space list`

Lists the named spaces of one tenant, chosen with `--tenant` (default `default`),
sorted by name. The `tailnet` space is not in the list. Each space shows its pool
count, its site mappings in site-ID order with each site's IPv4 pool count, and
its metadata. JSON carries a `spaces` array, empty when there are none.

```bash
tsipam space list --tenant acme --registry-dir /etc/tsipam --tailnet production
```

Human output is tab-separated: the name, `pools=<n>`, then `maps=` with one
`<id>:<site>(<pools>)` entry per mapping (or `maps=-`), then metadata when
present.

#### `space reserve <space>`

Reserves a named space in the tenant given by `--tenant` (default `default`). In
the default tenant it creates the registry when absent. In a named tenant the
registry must already exist: a missing one fails with `registry_failed` (exit 2),
and nothing is created. It takes the metadata flags of `tenant reserve` and
follows the same name rules. `tailnet` is the default tenant's space and is
never reserved, so `space reserve tailnet` exits 2.

```bash
tsipam space reserve corp --tenant acme --owner netops \
  --registry-dir /etc/tsipam --tailnet production
```

#### `space release <space>`

Releases a space in `--tenant` that holds no pool and maps no site ID. A space in
use is refused with exit 1, and stderr names the reason. Remove its pools and
unmap its site IDs first. Every release needs [approval](#preview-approve-and-retry).

```bash
tsipam space release corp --tenant acme --yes \
  --registry-dir /etc/tsipam --tailnet production
```

#### `space map <space> <site-id>`

Binds a site ID to one site of the space. The site is `--site` when given, and
otherwise the site the ID is reserved for. The ID must already be reserved, or
the command exits 2. The registry must already exist too: `space map` never
creates it, and a missing one fails with `registry_failed` (exit 2). A site ID
belongs to the registry, not to a tenant, so it maps once across every tenant and
space: mapping an ID that is already mapped
elsewhere, or to another site, exits 1. An exact repeat changes nothing.

The ID is decimal, or a 4via6 prefix that encodes one. The policy writes the ID
in hexadecimal, so `:14:` in a prefix is site 20. The result always reports the
decimal ID. Once a site is mapped, its pools get the labels that `subnet list`
shows.

```bash
tsipam site-id reserve 3 acme-boston --registry-dir /etc/tsipam --tailnet production
tsipam space map corp 3 --tenant acme --site Boston \
  --registry-dir /etc/tsipam --tailnet production
tsipam site-id reserve 20 Chicago --registry-dir /etc/tsipam --tailnet production
tsipam space map corp fd7a:115c:a1e0:b1a:0:14:a00:0/120 --tenant acme \
  --registry-dir /etc/tsipam --tailnet production
```

#### `space unmap <space> <site-id>`

Removes one site ID's mapping from a space. The space keeps its pools, its other
mappings, and the site ID's reservation, so `subnet list` is unchanged apart from
its labels. It takes the decimal ID or the 4via6 prefix, as `space map` does.
Unmapping an ID the space does not map is a no-op. Every unmap needs
[approval](#preview-approve-and-retry). `site-id release` refuses an ID while any
space maps it, so unmap first.

```bash
tsipam space unmap corp 3 --tenant acme --yes \
  --registry-dir /etc/tsipam --tailnet production
```

#### `source add <space> <name>`

Declares a read-only live source on a named space of `--tenant`. `--type` names
its plugin, and each `--set key=value` gives a setting; `aws-vpc` requires
`region` and accepts `vpc`, `resource` (`vpc` or `subnet`), and `profile`. It
checks the declaration and contacts nothing: an unknown type or setting, a
repeated or missing one, and a source in the `tailnet` space exit 2, and the error
never echoes a setting value. Credentials are never settings; a source takes them
from its provider's standard environment. An exact repeat changes nothing; the
same name with another type or other settings exits 1. A space with a source
cannot be released.

```bash
tsipam source add prod use1 --tenant acme --type aws-vpc --set region=us-east-1 \
  --registry-dir /etc/tsipam --tailnet production
```

#### `source remove <space> <name>`

Removes a declaration. The space's pools are unchanged, and removing an absent
source is a no-op. Every removal needs [approval](#preview-approve-and-retry).

```bash
tsipam source remove prod use1 --tenant acme --yes \
  --registry-dir /etc/tsipam --tailnet production
```

#### `source list [space]`

Lists declarations by tenant (the default first), then space, then name, with
their type and settings, and reads nothing but the registry. `--tenant` limits it
to one tenant, and the space, given by position or `--space`, to one space. JSON
carries a `sources` array, empty when there are none.

```bash
tsipam source list --tenant acme --registry-dir /etc/tsipam --tailnet production
```

Human output is tab-separated: `<space>` (or `<tenant>/<space>`), the name,
`type=<type>`, and `settings=` with `name=value` pairs in name order.

#### `service reserve <address> <service-name>`

Reserves one IPv4 host address for a Tailscale Service. The address may be a
bare IPv4 host or an exact `/32`; both forms are stored and returned as the
canonical bare address. A wider prefix is rejected rather than silently
truncated, and native IPv6 and IPv4-mapped IPv6 inputs are rejected. The
service may be written as either `dashboard` or `svc:dashboard`; both forms
are stored and returned as exactly `svc:dashboard`.

```bash
tsipam service reserve 100.100.100.8 dashboard
tsipam service reserve 100.100.100.9/32 svc:metrics \
  --owner network-team --ticket NET-237 --format json
```

The same canonical address and service is an idempotent no-op. Reserving an
address already held by a different service is a collision (exit code 1),
while one service may intentionally hold multiple addresses. The command
accepts the same `--owner`, `--description`, `--ticket`, and `--reserved-at`
metadata flags and amend semantics as the other reservation primitives.

This is explicit-address bookkeeping only. There is no parent service pool,
pool-membership validation, next-free allocation, or exhaustion calculation;
declaring and allocating from bounded pools is separate future work. The
command also does not query or create a live Tailscale Service.

#### `service release <address>`

Releases the canonical reservation selected by a bare IPv4 address or exact
`/32`. An absent reservation is a successful no-op; a missing registry file is
an error.

```bash
tsipam service release 100.100.100.8 --yes
tsipam service release 100.100.100.9/32 --yes --format json
```

#### `service list`

Lists service-address reservations in numeric address order. Human output is
tab-separated (bare address, canonical `svc:` identity), with the optional
metadata third field used by the other registry lists. JSON output carries a
`service_addresses` array with `address`, `service`, and any set metadata.

```bash
tsipam service list
tsipam service list --format json
```

#### `port reserve <port> <device> --site <site>`

Reserves an explicit UDP listen port for one device within a site/firewall
boundary. This is intended for deployments where a firewall cannot let
multiple devices share tailscaled's default UDP 41641. Configure the returned
port with `tailscaled --port` or the `PORT` environment variable.

```bash
tsipam port reserve 41642 branch-fw01 --site branch-office
tsipam port reserve 41643 branch-fw02 --site branch-office \
  --registry-dir /etc/tsipam --tailnet production
```

Ports must contain only ASCII decimal digits and fall within 1024-65535.
Leading zeroes are accepted and canonicalized, so `041642` and `41642` select
the same reservation. Device and site labels are trimmed and must remain
non-empty and free of control characters.

Uniqueness is scoped to the site, not the whole tailnet. Reserving the same
site, port, and device again is an idempotent no-op. Reserving that port for a
different device in the same site is a collision (exit code 1), but a device
behind a different firewall may reuse it:

```bash
# Allowed: the sites represent different firewall boundaries.
tsipam port reserve 41642 hq-fw01 --site hq-vpc
```

This command records only explicit reservations. It does not choose the next
free port, inspect tailscaled's live configuration, or require `--site` to
match a site-ID reservation. UDP-port reservations carry no ownership or
tracking metadata.

#### `port release <port> --site <site>`

Releases a reservation from the selected site. Releasing an absent site/port
pair is a successful no-op; a missing registry file is an error.

```bash
tsipam port release 41642 --site branch-office --yes
tsipam port release 41643 --site branch-office --yes --format json
```

#### `port list [--site <site>]`

Lists every UDP-port reservation, sorted by site and then numerically by port.
`--site` filters the result to one firewall boundary. Human output is
tab-separated (`site`, `port`, `device`); JSON output carries a `udp_ports`
array whose entries have those same three fields. An empty result remains an
empty JSON array.

```bash
tsipam port list
tsipam port list --site branch-office
tsipam port list --site branch-office --format json
```

#### `calc split`

Stateless IPv4 and IPv6 CIDR splitting: divides a parent CIDR into equal-sized
child subnets. No registry, network I/O, or Tailscale API credentials required.

```bash
tsipam calc split 10.0.0.0/16 --prefix 24
tsipam calc split fd7a:115c:a1e0::/48 --prefix 64
tsipam calc split 2001:db8::/32 --prefix 64
```

The first command produces 256 subnets of size `/24`. The second divides
Tailscale's ULA `/48` into 65,536 `/64`s, exactly the in-memory materialization
limit. The third requests 4,294,967,296 `/64`s, which exceeds that limit;
instead of enumerating them, `calc split` refuses the request (exit code 1,
like a site-ID collision) and reports the exact count with a suggested
narrower parent or shorter target on stderr:

```bash
tsipam calc split 2001:db8::/32 --prefix 64
# stderr: an error object with "error_code":"split_too_large" and the message
# splitting 2001:db8::/32 into /64 blocks would produce 4294967296 subnets; too
# many to list (max 65536); use a shorter target or narrower parent: ipcalc:
# split would produce too many children to materialize
# exit code: 1
```

The refusal is the same error object in either format. Human output for a
successful split is one CIDR per line; `-format json` emits all subnets in the
versioned envelope.

IPv4-mapped (4-in-6) prefixes with a length of `/96` or longer are converted to
their equivalent plain IPv4 form before splitting, so `--prefix` then specifies
IPv4 bits (0–32). Shorter 4-in-6-like prefixes cannot be exclusively IPv4-mapped
and are treated as native IPv6 (so `--prefix` specifies IPv6 bits, 0–128). For
example, `tsipam calc split '::ffff:10.0.0.0/104' --prefix 20` normalizes to
`10.0.0.0/8` and splits it into `/20` IPv4 subnets.

#### `calc aggregate`

IPv4 and IPv6 CIDR summarization: merges supplied CIDRs into the
smallest set of supernets that covers exactly the same addresses. With
positional CIDRs it is stateless, requiring no registry, network I/O, or
Tailscale API credentials. Duplicate or covered
CIDRs collapse, and adjacent siblings merge recursively; non-adjacent CIDRs
remain separate. Human output is one bare CIDR per line in network-address
order, making it safe to compose in a shell:

```bash
tsipam calc aggregate 10.0.0.0/25 10.0.0.128/25
# 10.0.0.0/24

tsipam calc aggregate fd12:3456:789a:1::/64 fd12:3456:789a:2::/63 fd12:3456:789a::/64
# fd12:3456:789a::/62

tsipam calc aggregate 10.0.0.0/24 10.1.0.0/24 --format json
```

IPv4 and IPv6 CIDRs may be mixed in one invocation. Each family is aggregated
on its own, so a CIDR never merges with, or is covered by, a CIDR of the other
family, and every IPv4 supernet is listed before any IPv6 supernet:

```bash
tsipam calc aggregate 2001:db8::/49 10.0.0.128/25 2001:db8:0:8000::/49 10.0.0.0/25
# 10.0.0.0/24
# 2001:db8::/48
```

JSON output carries the same ordered result in the `supernets` array of the
versioned envelope. IPv4-mapped prefixes of `/96` or longer are normalized to
their plain IPv4 equivalents before aggregation, exactly as `calc split` and
`calc info` do; shorter mapped-looking prefixes cannot be exclusively
IPv4-mapped and are aggregated as native IPv6.

To summarize the subnet pools already reserved in a local registry, use
`--from-registry`:

```bash
tsipam calc aggregate --from-registry \
  --registry-dir /etc/tsipam --tailnet production
tsipam calc aggregate --from-registry \
  --registry-dir /etc/tsipam --tailnet production --format json
```

Registry aggregation supports IPv4-only, IPv6-only, and mixed-family subnet
pools. For example, reservations for `10.0.0.0/25` and `10.0.0.128/25` produce
`10.0.0.0/24`; IPv6 reservations for `2001:db8::/49` and
`2001:db8:0:8000::/49` produce `2001:db8::/48`. If the selected registry
contains all four reservations, human output is:

```text
10.0.0.0/24
2001:db8::/48
```

Each family aggregates independently, with IPv4 supernets first and address
order within each family. JSON carries the same order in `supernets`:
`["10.0.0.0/24", "2001:db8::/48"]` for the mixed example above. Registry
aggregation reads subnet pools through the local API;
it does not modify reservations or collect live routes. The registry
directory defaults to `.`, and the tailnet resolves from `--tailnet`, then
`TAILSCALE_TAILNET`, then `local`, matching the other registry commands.

`--from-registry` cannot be combined with positional CIDRs. Explicit
`--registry-dir` and `--tailnet` flags require registry mode. An existing
registry with no subnet reservations succeeds with empty human output or
`"supernets":[]` in JSON. A missing or invalid registry is an error (exit 2),
with no result on stdout. Registry JSON includes the selected `tailnet`;
registry-derived supernets and the tailnet are redacted when sanitization
is active. Positional aggregation retains its unredacted output.

`--tenant` and `--space` pick the space that `--from-registry` summarizes; the
defaults are `default` and `tailnet`. Either flag without `--from-registry`
exits 2 and names the flag it needs.

```bash
tsipam calc aggregate --from-registry --tenant acme --space corp \
  --registry-dir /etc/tsipam --tailnet production
```

#### `calc next-free`

Finds the first available IPv4 or IPv6 child CIDR of a pool after checking both the
local subnet-pool registry and every route advertised by live tailnet devices.
Unlike the other `calc` commands, this read-only planning command needs the
registry and, for the default space or a space that maps a site ID, the Tailscale
API credentials used by `devices list`; it never writes to the registry. It
searches conflicting CIDR intervals directly, so finding a free child does not
enumerate every possible child of a large pool.

```bash
tsipam calc next-free 10.20.0.0/16 --size 24 \
  --registry-dir /etc/tsipam --tailnet production
tsipam subnet reserve "$(tsipam calc next-free 10.20.0.0/16 --size 24 --format human)" branch-office
tsipam calc next-free 2001:db8::/32 --size 48 --count 3 \
  --registry-dir /etc/tsipam --tailnet production
tsipam subnet reserve "$(tsipam calc next-free 2001:db8::/48 --size 64 --format human)" branch-office
```

One result is exactly one bare CIDR followed by a newline, which makes the
second command safe to compose through shell substitution. `--format human` is
needed there because a substitution is not a terminal. That composition
picks outside the registry lock, so two concurrent callers can be handed the
same suggestion; `subnet allocate` performs the same pick inside the lock
when the block is going to be reserved. Use `--count` (or
`-n`) for the first several suggestions, or `--all` to print every available
child; multiple results are one CIDR per line in address order. JSON output
carries the same suggestions as the `free_blocks` array in the versioned
envelope.

Only overlapping reservations and routes from the pool's address family
exclude candidates; a mixed IPv4/IPv6 registry supports either search.
Target sizes range from the pool's prefix length through `/32` for IPv4 or
`/128` for IPv6, including `/127` and `/128` pools. For large IPv6 pools, use
the default single result or `--count`: `--all` still produces every free
child and can be impractical even though the search skips occupied ranges.

If the pool is exhausted, the command exits with code 2 (output operation failed),
writes nothing to stdout in either format, and writes the exhaustion message to
stderr instead. IPv4-mapped prefixes of
`/96` or longer are normalized to their plain IPv4 equivalent before searching,
so `--size` uses the IPv4 prefix length. Shorter mapped-looking prefixes remain
native IPv6. A reservation or live route written in IPv4-mapped form excludes the
same space from an IPv4 pool. Host bits in pool inputs are masked before
searching.

`--tenant` and `--space` choose the space to search (`default` and `tailnet` by
default). Only that space's pools exclude candidates. The default space, and a
space that maps a site ID, read the live routes. A mapped space reads only the
via routes that carry its mapped IDs. A space with no mapped site reads no live
state, so it needs no API credentials:

```bash
tsipam calc next-free 10.0.0.0/16 --size 24 --tenant acme --space corp \
  --registry-dir /etc/tsipam --tailnet production
```

#### `calc info`

Stateless IPv4 and IPv6 block facts: the network address, usable host range,
and usable-host count for a CIDR — classic ipcalc output. IPv4 results also
include a broadcast address where that concept applies. Like `calc split`, it
needs no registry, network I/O, or Tailscale API credentials. Host bits in the
argument are masked off first, so an address inside a block reports the facts
for its containing block. Human output is one tab-separated `fact` and `value`
pair per line:

```bash
tsipam calc info 192.168.1.0/24
# prefix        192.168.1.0/24
# network       192.168.1.0
# broadcast     192.168.1.255
# first_usable  192.168.1.1
# last_usable   192.168.1.254
# usable_hosts  254
```

`/31` and `/32` blocks report correctly instead of erroring or showing an
inverted range: a `/31` is an RFC 3021 point-to-point link — no broadcast
address, both addresses usable — and a `/32` is a host route whose single
address is the whole range. The broadcast fact is omitted entirely for
those sizes, in both formats, rather than rendered empty:

```bash
tsipam calc info 10.0.0.0/31
# prefix        10.0.0.0/31
# network       10.0.0.0
# first_usable  10.0.0.0
# last_usable   10.0.0.1
# usable_hosts  2
```

IPv6 has no broadcast address, so `broadcast` is omitted entirely in both
formats. Every address in an IPv6 block is usable, including `/127` and
`/128`; for example:

```bash
tsipam calc info 2001:db8:1::42/64
# prefix        2001:db8:1::/64
# network       2001:db8:1::
# first_usable  2001:db8:1::
# last_usable   2001:db8:1:0:ffff:ffff:ffff:ffff
# usable_hosts  18446744073709551616
```

`-format json` carries the facts as a `block_info` object in the versioned
envelope. `usable_hosts` is an exact decimal **string**, not a JSON number.
No scientific or `2^k` notation cutoff is used: even the full IPv6 address
space (`2^128`) is only 39 decimal digits, so every count is precise and
uniformly parseable. Use `jq -r '.data.block_info.usable_hosts | tonumber'` where
a number is required.

IPv4-mapped (4-in-6) prefixes of `/96` or longer are normalized to plain
IPv4 first, exactly as `calc split` does, so
`tsipam calc info '::ffff:10.0.0.0/120'` reports the facts for
`10.0.0.0/24`. Shorter 4-in-6-like prefixes cannot be exclusively IPv4-mapped
and are treated as native IPv6.

#### `registry history`

Lists the audit events of a SQLite registry, newest first. Every reserve,
allocate, and release that changes something records one event with its value
before and after. `--kind`, `--key`, and `--since` filter the events, and
`--limit` caps them (default 100). Human output is tab-separated (time, action,
kind, key, site, before, after, actor), with `-` for a column that has no value;
JSON output carries an `events` array.

```bash
tsipam registry history --registry sqlite://./tsipam.db
tsipam registry history --kind subnet_pool --since 2026-01-01T00:00:00Z \
  --registry sqlite://./tsipam.db --format json
```

A file registry keeps no history here, so the command exits 2 on one: its
history lives in version control.

Tenant, space, and site-mapping changes are events too. `--kind` accepts
`tenant`, `address_space`, and `site_mapping` beside the subnet, service, port,
and site-ID kinds. A mapping event has the `map` or `unmap` action, and its key
is the site ID. An event in a named space or tenant names it, and human output
adds `tenant=` and `space=` after the eight columns.

```bash
tsipam registry history --kind site_mapping --registry sqlite://./tsipam.db
```

#### `registry export`

Writes the registry as one canonical HuJSON document: every reservation, with
tenants, address spaces, site mappings, pool usage, and source declarations,
canonical keys, and no comments. The same reservations always export to the
same bytes, whichever backend holds them, and every map must be valid.
`--output <file>` replaces the file atomically with mode `0600`, and refuses a
file the registry keeps. Without it, human output is the document itself and
JSON output carries it in `document`, beside `counts`. A pipe or a redirect
selects JSON, so pass `--format human` for the bare document:

```bash
tsipam site-id reserve 1 hq-vpc
tsipam registry export --format human
# {"siteIDs": {
#     "1": "hq-vpc"
# }}
```

Under `--sanitize identity` or `strict` the document holds placeholders: it is
for sharing, and cannot restore a registry.

#### `registry import <file>`

Applies a registry document, a file or `-` for stdin, in one transaction: every
entry, or none. Each entry passes its reserve command's rules, and an import never
deletes. Without `--merge` the registry must hold no reservation. With it, an
entry the rules refuse is a conflict, and one conflict refuses the whole import
with exit 1 and `error_code` `import_refused`. `--plan`, like `--dry-run`, reports
every entry as `add`, `unchanged`, `update`, or `conflict` and writes nothing.
Comments and non-canonical keys are reported and not carried over, and a
top-level key this version does not know refuses the import unless
`--drop-unknown` is given. Human output is the outcome, then one tab-separated
line per entry: action, kind, key, target, and any of `site=`, `tenant=`,
`space=`, `existing=`, and `reason=`:

```bash
tsipam registry export --format human > snapshot.hujson
tsipam site-id reserve 2 branch-office --tailnet staging
tsipam registry import snapshot.hujson --merge --tailnet staging
# imported 1 entry (1 added, 0 updated; 0 unchanged)
# add  site_id  1  hq-vpc
```

See [Export and import a registry](./docs/how-to/export-and-import-a-registry.md)
for moving a file registry into SQLite and back.

#### `ui`

Serves one registry tailnet as read-only web pages on this machine, for tenants
and spaces, reservations, pool usage, and history. It prints the address to open,
which holds a secret made for that run, and serves until interrupted or
terminated, or until its terminal closes.

```bash
tsipam ui
tsipam ui --registry-dir /etc/tsipam --tailnet production
tsipam ui --listen 127.0.0.1:8080
```

It listens on the loopback addresses only, under a host name ending in
`.localhost` that your browser resolves to this machine. The pages never read the
tailnet, so no credentials are needed. Whoever has the address can read the
registry, so do not share it. See [Look at a registry in a browser](./docs/how-to/use-the-web-ui.md)
for its limits.

### Inputs by position or by flag

Every required positional argument also has a flag, so a command can be called
with flags alone. The two forms are equivalent:

```bash
tsipam subnet reserve 10.20.0.0/16 hq-vpc
tsipam subnet reserve --cidr 10.20.0.0/16 --site hq-vpc
```

| Commands | Flags |
| --- | --- |
| `site-id reserve`, `site-id release` | `--id`, `--site` (reserve) |
| `subnet reserve`, `subnet release` | `--cidr`, `--site` (reserve) |
| `subnet allocate` | `--pool`, `--site` |
| `tenant reserve`, `tenant release` | `--name` |
| `space reserve`, `space release` | `--space` |
| `space map`, `space unmap` | `--space`, `--site-id` |
| `service reserve`, `service release` | `--address`, `--service` (reserve) |
| `port reserve`, `port release` | `--port`, `--device` (reserve) |
| `calc split`, `calc info` | `--cidr` |
| `calc next-free` | `--pool` |
| `calc aggregate` | `--cidr`, repeated |
| `check-policy` | `--policy-file` |

Give every input by position or every input by flag. Some of each is refused,
and a missing input is reported with its flag, before anything is read or
written.

### Preview, approve, and retry

`--dry-run` on any `reserve`, `release`, `map`, `unmap`, or `subnet allocate` reports what the
command would do and changes nothing. It applies the same validation, collision,
allocation, and ticket rules as a real run, so a collision still exits 1, and it
creates no file, not even a missing registry:

```bash
tsipam site-id reserve 1 hq-vpc --dry-run
# dry run: would reserve site ID 1 for "hq-vpc"
```

A rehearsal takes no lock and holds nothing. A later real run decides again from
the registry it reads, so a rehearsed block may be gone by then. In JSON,
`meta.dry_run` is `true`.

Every `release` command and `space unmap` removes a reservation or a mapping, so
they need approval. That covers the site-ID, subnet, service, port, tenant, and
space releases. Pass `--yes`, or answer the question at a terminal. Without either the command exits
2 with `error_code` `confirmation_required`, and the registry is unchanged:

```bash
tsipam site-id release 1 --yes
# released site ID 1
```

`reserve` and `allocate` never take another holder's key and need no approval.

Repeating a `reserve` or `release` is safe, and `subnet allocate` is when it
carries a `--ticket`. `--idempotency-key` is different: it is echoed in
`meta.idempotency_key` so a caller can match a result to its request, and it is
neither stored nor used to replay anything.

### Registry format

Every registry command also accepts `--registry <url>`, or a URL in
`TSIPAM_REGISTRY`, to use a SQLite database instead of the files described
here. See [Registry backends](./docs/reference/registry-backends.md).

The registry is a comment-preserving HuJSON file named
`<tailnet>.ipam.hujson` under `--registry-dir` (default `.`). The routing/storage
key resolves from `--tailnet`, then `TAILSCALE_TAILNET`, then `local`; it may be
an operator-defined alias rather than the live tailnet name. See also the
[registry format reference](./docs/reference/registry-format.md). The
structure is straightforward:

```hujson
{
  // Site ID allocations
  "siteIDs": {
    "1": "hq-vpc",
    "2": {
      "site": "branch-office",
      "owner": "platform-team",
      "ticket": "OPS-1234",
      "reservedAt": "2026-01-15T09:00:00Z",
    },
  },

  // Subnet CIDR pool reservations
  "subnetPools": {
    "10.20.0.0/16": "hq-vpc",
    "2001:db8:20::/48": "branch-office",
  },

  // Per-service IPv4 host reservations
  "serviceAddresses": {
    "100.100.100.8": "svc:dashboard",
    "100.100.100.9": {
      "service": "svc:metrics",
      "owner": "network-team",
      "ticket": "NET-237",
      "reservedAt": "2026-08-31T12:00:00Z",
    },
  },

  // Per-device UDP listen ports, grouped by firewall boundary
  "udpPorts": {
    "branch-office": {
      "41642": "branch-fw01",
      "41643": "branch-fw02",
    },
    "hq-vpc": {
      // Cross-site reuse is valid.
      "41642": "hq-fw01",
    },
  },
}
```

Every write goes through
`github.com/rshade/tsacl/pkg/policycore/hujsonedit`, which always reformats the
whole file (tab indentation, trailing commas on an expanded object) rather
than preserving the original file's own style. The example above matches that
shape (comment preserved, trailing comma on an expanded block) except for the
indentation character: it is shown here with spaces because this repository's
markdown lint config forbids hard tabs in a fenced code block, but the tool
itself always writes tabs.

An entry in `siteIDs`, `subnetPools`, or `serviceAddresses` is either a bare
string (the reservation target, and the only shape `reserve` writes when no
metadata flags are given) or an object carrying that target plus whatever
optional `owner`, `description`, `ticket`, and `reservedAt` fields were
attached. Site-ID and subnet-pool objects use `site`; service-address objects
use `service`. A registry with only bare-string entries loads and re-saves
byte-for-byte unchanged; the two shapes freely coexist in one map, as `"1"`
and `"2"` do above. UDP-port device leaves are always strings and do not carry
metadata.

Site IDs are canonicalized as decimal integers from 0 to 65535 (Tailscale's
16-bit site-ID field): `"01"` and `"1"` map to the same key. This is a
deliberate, documented difference from `tailscale debug via`'s hex/octal-aware
site-ID parsing: a leading-zero key such as `"017"` is always read as decimal
17 here, never as octal. The registry file is created on first `reserve` if
absent, except that `space reserve` in a named tenant and `space map` need it to
exist. `release` and `list` error if the file does not exist.

Subnet-pool keys must be canonical CIDR prefixes. Registry load validates the
whole `subnetPools` map and refuses malformed or non-canonical keys, duplicate
members, empty site names, and overlaps owned by different sites within one
space. CIDR overlap
semantics come from the shared
`github.com/rshade/tsacl/pkg/policycore/addrspace` primitive used by the
repository's policy and audit tools rather than from a registry-specific
comparison.

Service-address keys are canonicalized from bare IPv4 hosts or exact `/32`
prefixes to bare IPv4 addresses. Registry load rejects wider prefixes, native
or mapped IPv6, duplicate aliases that resolve to the same address, and
invalid service identities. A bare service value is canonicalized with one
`svc:` prefix. Collision checks are exact-address checks only; they do not
cross-reference subnet pools or live service state.

UDP-port keys are canonical decimal ports from 1024 through 65535. The nested
site object scopes uniqueness to one firewall boundary, so identical port
keys may appear under different sites. Registry load rejects duplicate
canonical site or port aliases, invalid labels, and non-string device leaves.
Releasing a site's final port retains the empty site object so comments on the
site itself are not discarded.

Validation failures are isolated to their top-level allocation map: malformed
UDP-port data blocks UDP-port operations without preventing valid site-ID,
subnet-pool, or service-address operations, and a malformed existing map does
not prevent valid UDP-port operations. Every operation still refuses malformed
data in the map it is about to read or change.

A comment attached directly to a released entry (i.e. immediately above it)
is removed along with that entry — this is standard `hujson` behavior, not a
tsipam bug. Comments elsewhere in the file, including ones attached to
other entries, are preserved.

### Tenants and address spaces

`subnetPools` at the top level is the `tailnet` space of the tenant `default`, so
a registry from before tenants needs no change. Every other space sits under a
top-level `tenants` map. Each tenant holds its optional metadata and an
`addressSpaces` map. Each space holds its `sites` (site ID to the site its routes
serve), its `subnetPools`, and optional metadata. The default tenant's named
spaces sit under `tenants.default`.

```hujson
{
  // Site IDs stay tailnet-wide, so one ID maps once in the file
  "siteIDs": {
    "3": "acme-boston",
    "20": "Chicago",
  },

  "tenants": {
    "acme": {
      "owner": "netops",
      "addressSpaces": {
        "corp": {
          "sites": {"3": "Boston"},
          "subnetPools": {
            "10.1.0.0/16": "Boston",
            "10.2.0.0/16": {"site": "Boston", "usage": "external"},
          },
        },
      },
    },
  },
}
```

Tenant and space names follow the space-name grammar: 1 to 63 ASCII letters,
digits, `.`, `_`, or `-`, starting with a letter or digit. Two names in one place
may not differ only in case. `default` is reserved for the tenant, and `tailnet`
for the space. The same CIDR may appear in two spaces, but one site ID may be
mapped only once in the registry. The `sites` map gives the site label that each
mapped ID reaches, and a pool's site must be one of those labels to be reached.

Validation is per tenant. An invalid entry in one tenant stops the commands that
use that tenant, and the commands that read every tenant, such as `plan`, `check`,
and `check-policy`. Other tenants keep working. An older `tsipam` ignores
`tenants` and keeps it as it is. See [Registry format](docs/reference/registry-format.md)
before you use `usage` with older writers.

### Machine-readable and diagnostic output

Results are human text on a terminal and JSON everywhere else. `--format
human|json` decides first, then `AGENT_MODE`, then where stdout goes. A script
that reads human output needs `--format human`, or `AGENT_MODE=human` for the
whole script. See also the [JSON envelope](./docs/reference/json-envelope.md)
and [exit codes](./docs/reference/exit-codes.md) references, and
[Redact output for sharing](./docs/how-to/redact-output-for-sharing.md).

A JSON result is one line. Spread out, it reads:

```json
{
  "data": {
    "schema_version": "2",
    "tool": "tsipam",
    "command": "site-id reserve",
    "status": "ok",
    "message": "reserved site ID 1 for \"hq-vpc\"",
    "tailnet": "local",
    "changed": true,
    "id": "1",
    "site": "hq-vpc"
  },
  "meta": {
    "trace_id": "0af7651916cd43dd8448eb211c80319c",
    "span_id": "b7ad6b7169203331",
    "idempotency_key": "00000000-0000-4000-8000-000000000000"
  }
}
```

`meta` identifies the run; its trace ID continues a valid `TRACEPARENT`. The
fields below are inside `data`.

`site-id list` carries `site_ids`, `subnet list` carries `subnet_pools`,
`service list` carries `service_addresses`, `port list` carries `udp_ports`,
`devices list` carries `devices`, `plan`/`check` carry `comparison`, and
`check-policy` carries `policy_comparison`, `tenant list` carries `tenants`, and
`space list` carries `spaces`.
Reserve/release results carry the
applicable `changed`, `id`, `cidr`, `address`, `site`, `service`, `port`, and
`device` fields, plus `tenant` and `space` when named, `usage` when `external`,
`mappings` when present, `owner`, `description`, `ticket`, and `reserved_at` when
the reservation shape supports and carries that metadata (a reserve echoes
back what was actually written, including any auto-stamped `reserved_at`).
Empty list results remain JSON arrays. Treat field names and meanings as a
compatibility surface; `schema_version` changes before a breaking contract
change.

Run `tsipam -schema` for the machine-readable command, flag, and exit-code
catalog; it alone carries `exit_codes` and `sanitization`. `tsipam __schema`
describes the same commands in the form shared across tools, with each flag's
type and allowed values and each command's side-effect class and run-varying
fields, and `tsipam __schema --as=mcp` lists the tools `tsipam mcp-server`
serves. Neither is wrapped in the result envelope. Run `tsipam --help` for examples and the human-facing
exit-code description. `tsipam --version` includes the embedded VCS revision
and marks a modified working-tree build as dirty. `__schema`, error objects, and
the MCP handshake report the same version.

`-verbose` logs collection, loopback transport, registry loading and creation,
and lock acquisition as JSON lines that carry the run's trace ID. Diagnostics
stay on stderr, so stdout remains parse-clean.

`TRACEPARENT` continues a caller's W3C trace: results, error objects, and log
lines report its trace ID. `AX_OTEL_DEBUG=1` prints the run's spans to stderr,
one for each service call and Tailscale API read. Spans and logs hold no
identities when sanitization is active, spans never hold a URL, and no telemetry
leaves the machine: `OTEL_EXPORTER_OTLP_ENDPOINT` is ignored.

`TAILSCALE_SANITIZE=identity` or `strict` replaces device names, addresses,
routes, tailnet routing keys, site names, service identities, reservation
owners, reserved subnet CIDRs, reserved service addresses, and UDP-port site
and device labels after the real operation has completed. UDP port numbers
remain visible. Tenant and space names are redacted too, except the tenant
`default`. A 4via6 label keeps its `4via6:<site-id>:` prefix and its site ID, and
its site, CIDR, and route are replaced. Collision errors receive the same treatment on stderr,
including identity labels whose quoted representation contains escapes.
`description`, `ticket`, and `reserved_at` are left unredacted: they are
free-form operator text and a timestamp, not tailnet-derived identities the
sanitizer's exact-token replacement can meaningfully sweep. A non-`off`
environment value overrides `--sanitize` and is announced on stderr. `calc
split`, positional `calc aggregate`, and `calc info` output is not sanitized
because those modes perform stateless arithmetic over CLI-supplied CIDRs.
`calc aggregate --from-registry` and `calc next-free` reflect registry or
live-route data, so their derived CIDRs are sanitized when sanitization is
active. Placeholders for registry and inventory output are
scoped to the artifact's routing/storage key (the `--tailnet` alias for
registry commands, or the live tailnet from `TAILSCALE_TAILNET` for `devices`
commands), so passing an explicit `--tailnet` alias to a registry command
intentionally creates a separate pseudonym domain from `devices list` output
for the same real tailnet. Set `TAILSCALE_SANITIZE_KEY` to exactly 64
hexadecimal characters for stable tailnet-scoped placeholders; without it
placeholders are artifact-scoped.

### Not yet implemented

The following commands and features are planned future work:

- Comparing on-prem and cloud ranges with their own networks; only the tailnet
  is read

## Build

```sh
go build -o tsipam ./cmd/tsipam
```

Tool versions and the check tasks live in [`mise.toml`](./mise.toml). See
also [Smoke-test a release](./docs/how-to/release-smoke.md), which exercises
a built binary against the contract this README documents.

Merging the release-please pull request cuts the `vX.Y.Z` tag. The release
workflow then builds with [`.goreleaser.yaml`](./.goreleaser.yaml) and attaches
the archives.

## License

Apache-2.0; see [LICENSE](./LICENSE) and [`NOTICE`](./NOTICE). Release
archives carry a generated `NOTICE` with the third-party dependency inventory.
