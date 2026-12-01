# Plan Check Specification

## Purpose

Compare declared address-space allocations with live control-plane inventory
so operators can inspect drift and gate deployments without changing state.

## Requirements

### Requirement: Compare a complete registry and live inventory read-only

`plan` and `check` SHALL accept no positional arguments and SHALL share
`--registry-dir` (default `.`) and `--tailnet` registry selection. Registry
selection SHALL resolve from the flag, then `TAILSCALE_TAILNET`, then `local`.
The live tailnet SHALL always come from `TAILSCALE_TAILNET`, with
the same API-key/OAuth authentication as `devices list`; both SHALL be required
unless `--only` leaves the tailnet out. Both commands SHALL
read site IDs, tenants with their address spaces and site mappings, subnet pools,
and service-address reservations from one validated registry snapshot and, unless
`--only` leaves the tailnet out, collect
all device advertised routes and Services before reporting results. They SHALL NOT modify the registry or
control plane or any source. UDP-port reservations SHALL be excluded because their live
listen-port setting is unavailable, and the output SHALL disclose this.

#### Scenario: A storage alias selects the registry independently

- **WHEN** `plan --tailnet production` runs with `TAILSCALE_TAILNET=example.com`
- **THEN** it compares `production.ipam.hujson` with live `example.com`
- **AND** the result identifies both sources and leaves registry bytes unchanged

#### Scenario: Missing data cannot produce a partial clean report

- **WHEN** the registry is missing, one compared map or one tenant is invalid, a
  selected live collection fails, or a live route/address is malformed
- **THEN** both commands exit 2 with empty stdout and a visible stderr error
- **AND** an empty Services list is valid, but a missing list is not

#### Scenario: The tailnet is required by default

- **WHEN** `check` runs without `TAILSCALE_TAILNET` and without `--only`
- **THEN** it exits 2, whether or not any space declares a source

### Requirement: Classify site IDs by advertised 4via6 presence

Site-ID entries SHALL compare canonical numeric IDs with the IDs decoded from
advertised 4via6 routes. A reserved live ID SHALL be `matched`, a reserved
absent ID SHALL be `reserved_but_unadvertised`, and a live unreserved ID SHALL
be `unreserved_but_live`. Multiple advertisers SHALL be grouped as evidence,
not reported as a live collision. A malformed 4via6 route SHALL fail collection
validation. Site labels SHALL remain registry metadata, not asserted device
or physical-site identities.

#### Scenario: Numeric ID presence does not require matching device names

- **WHEN** ID 7 is reserved for `hq`, and `router.example.com` advertises
  `fd7a:115c:a1e0:b1a:0:7:a00::/120`
- **THEN** ID 7 is matched with that router and route as evidence

### Requirement: Compare subnet pools using full route containment

An IPv4 or IPv6 pool SHALL be `matched` when it contains at least one entire
advertised route, including an exact match. A pool with no contained live
route SHALL be `reserved_but_unadvertised`. A live route contained in no
reserved pool SHALL be `unreserved_but_live`, including a route that extends
outside a smaller reservation. Comparison SHALL remain within each address
family, normalize IPv4-mapped routes consistently with calc, and compare
4via6 routes as their advertised IPv6 prefixes without implicitly mapping
them to an IPv4 pool. A 4via6 route whose site ID a space maps SHALL instead
be attributed to that space: it MAY match a default-space IPv6 pool that
contains it, and SHALL NOT be `unreserved_but_live` in the default space. A
pool with usage `external` SHALL follow the external-pool requirement. Site
labels SHALL NOT be matched against device names.
Repeated routes from multiple routers SHALL be grouped deterministically.

#### Scenario: A child route uses its reserved pool

- **WHEN** `10.0.0.0/16` is reserved and a router advertises `10.0.1.0/24`
- **THEN** the pool is matched and that route is not unreserved

#### Scenario: A broader advertisement is not covered by a smaller pool

- **WHEN** only `10.0.1.0/24` is reserved and a router advertises `10.0.0.0/16`
- **THEN** the pool is reserved-but-unadvertised and the route is unreserved-but-live

#### Scenario: An unmapped site ID keeps today's behavior

- **WHEN** no space maps site ID 7 and a router advertises a via route for it
  that no IPv6 pool contains
- **THEN** the via route is one `unreserved_but_live` row keyed by its IPv6
  prefix

### Requirement: Compare service addresses with their service identities

Service-address reservations SHALL compare canonical IPv4 address and
`svc:<name>` pairs with the Services API. The same pair SHALL be `matched`;
a reserved address not live SHALL be `reserved_but_unadvertised`; a live IPv4
address not reserved SHALL be `unreserved_but_live`. An address assigned to a
different service, including multiple live owners, SHALL be `conflict` with
the expected and observed owners. IPv6 service addresses SHALL be excluded
because the registry supports only per-service IPv4 addresses.

#### Scenario: The correct address belongs to the wrong service

- **WHEN** `100.100.100.8` is reserved for `svc:dashboard` but the API assigns
  it to `svc:metrics`
- **THEN** one conflict entry identifies the address and both service names

### Requirement: Deterministic report and CI verdict

Both commands SHALL emit the versioned envelope with `comparison` containing
`live_tailnet`, `drift_count`, `entries`, and `excluded` allocation kinds.
Each entry SHALL contain `kind`, `state`, `key`, optional `expected`, and
`observed` and `routes` arrays. Kinds SHALL be `site_id`, `subnet_pool`, and
`service_address`; `excluded` SHALL contain `udp_port`. `observed` SHALL hold
device names for route/site entries and service names for address entries, and
`<source>/<resource>` for entries whose `origin` is `sources`.
Entries SHALL order by kind (site IDs, pools, services), then tenant (default
first, then by name), then space (default first, then by name), then numeric site
ID or network address and prefix length, then origin (tailnet, then sources);
evidence SHALL be sorted and deduplicated.
Every entry that is neither `matched` nor `external` SHALL contribute one to
`drift_count`. An entry in a named space SHALL also contain `space`, an entry in
a named tenant SHALL also contain `tenant`, and one with 4via6 evidence SHALL
contain `mappings`, listing every site ID its space maps; these fields SHALL be
absent otherwise.
Empty arrays SHALL be `[]`. Human output SHALL identify every row and conclude with the
drift count and exclusion. Envelope status SHALL be `ok` or `drift` in both
commands. A completed `plan` SHALL exit 0. `check` SHALL exit 1 on any drift
and 0 otherwise. Collection/usage errors SHALL exit 2. Results SHALL be
written before the check failure is returned. The check failure SHALL be an
error object on stderr with `error_code` `drift_detected` and the drift count
in its `context`.

#### Scenario: Planned but unused allocation blocks check

- **WHEN** a registry reserves ID 8 with no corresponding live route
- **THEN** both commands print that drift, plan exits 0, and check exits 1

#### Scenario: An empty comparison is explicitly clean

- **WHEN** the three registry maps and both live lists are empty
- **THEN** both commands exit 0 with zero drift and an empty entries array
- **AND** UDP-port exclusion remains visible

#### Scenario: The verdict is machine-readable

- **WHEN** `check --format json` finds two drifting rows
- **THEN** stdout holds the report, the error object's `context.drift_count` is
  2, and the command exits 1

#### Scenario: External space does not fail a gate

- **WHEN** the only reservation is an external pool that no route overlaps
- **THEN** one row has state `external`, the drift count is 0, and `check` exits 0

### Requirement: Comparison identities are sanitized

Identity and strict sanitization SHALL redact registry/live tailnets, pool
CIDRs, service addresses, expected site/service names, observed device/service
names, and evidence routes in human and JSON output. Numeric site IDs,
states, kinds, counts, and exclusions SHALL remain visible. Keyed placeholders
SHALL be scoped to the selected registry alias, consistently across repeated
runs. Diagnostics SHALL not expose credentials or unknown API response bodies.

#### Scenario: Sanitized conflict retains its meaning

- **WHEN** a service-address conflict is emitted with identity sanitization
- **THEN** its address and both service names are replaced by placeholders
- **AND** the state remains conflict and check still exits 1

### Requirement: Document authority and observability limits

Documentation SHALL identify tsipam as authoritative for registry-versus-live
allocation drift, and tailnet-audit issues #221/#222 as the separate live-only
route-overlap and site-ID-collision checks. Plan/check SHALL NOT duplicate
those collision findings. A match SHALL mean observed allocation presence,
not route approval, reachability, service health, or physical-site ownership.

#### Scenario: High-availability advertisers are evidence

- **WHEN** two routers advertise a reserved route or site ID
- **THEN** plan/check group both names into the matching entry without
  inventing a router-collision finding

### Requirement: Compare mapped spaces through their site ID

`plan` and `check` SHALL also read the named spaces of every tenant from the same
registry snapshot. For each via route whose site ID is mapped, the embedded IPv4
prefix SHALL be compared with the IPv4 routed pools of the bound site in that space,
by the containment rules of the default space. A contained prefix SHALL match its
pool, and one that no pool of that site contains SHALL be `unreserved_but_live` in
that space, keyed by the IPv4 prefix.

#### Scenario: Two sites reuse one range

- **WHEN** site IDs 3 and 4 are mapped in spaces `east` and `west`, both hold
  `10.0.0.0/24` for the bound site, and only the via route for site ID 3 is advertised
- **THEN** the `east` row is `matched` and the `west` row is
  `reserved_but_unadvertised`

#### Scenario: Two sites in one space

- **WHEN** `corp` binds site ID 3 to `Boston` and 4 to `Chicago`, holds
  `10.1.0.0/16` for `Boston`, and the via route for site ID 4 and `10.1.0.0/24` is
  advertised
- **THEN** one row in `corp` is `unreserved_but_live` with key `10.1.0.0/24`, and the
  `Boston` pool is `reserved_but_unadvertised`

#### Scenario: Two tenants

- **WHEN** `acme` and `globex` each have a space `corp` that holds `10.1.0.0/16`, with
  site IDs 3 and 9, and only the via route for site ID 3 and `10.1.0.0/24` is
  advertised
- **THEN** the row with `tenant` `acme` is `matched` and the row with `tenant`
  `globex` is `reserved_but_unadvertised`

#### Scenario: Evidence names the mapping

- **WHEN** the `10.0.0.0/24` pool of site `Boston` matches a route of site ID 3
- **THEN** `routes` holds `fd7a:115c:a1e0:b1a:0:3:a00:0/120` and `mappings` holds one
  entry labelled `4via6:3:Boston:10.0.0.0/24`

#### Scenario: A via route outside the plan

- **WHEN** site ID 3 is bound to `Boston` in `corp` and a router advertises the via
  route for site ID 3 and `10.7.0.0/24`, which no pool of `Boston` contains
- **THEN** one row in space `corp` is `unreserved_but_live` with key
  `10.7.0.0/24`

### Requirement: Classify pools not expected on the tailnet

A pool with usage `external`, a pool in a space compared with no live state, an IPv4
pool whose site no mapped ID reaches, and an IPv6 pool in a space compared only
through via routes SHALL be `external`, unless the external-pool conflict requirement
applies.

#### Scenario: An on-prem space

- **WHEN** `Plant` is not mapped and holds `10.0.0.0/8`
- **THEN** its row is `external` and contributes no drift

### Requirement: A route into external space is a conflict

A pool with usage `external` that overlaps a live prefix compared with its space
SHALL be `conflict`, with the evidence for that prefix, and the prefix SHALL NOT also
be `unreserved_but_live`. For the tailnet the live prefixes are advertised routes. A
default route (`0.0.0.0/0`, `::/0`, or a via route with an embedded `/0`) SHALL NOT
cause a conflict.

#### Scenario: A router advertises on-prem space

- **WHEN** `10.50.0.0/16` is external and a router advertises `10.50.3.0/24`
- **THEN** one row is `conflict`, the drift count is 1, and `check` exits 1

#### Scenario: A broader route also conflicts

- **WHEN** `10.50.0.0/16` is external and a router advertises `10.0.0.0/8`
- **THEN** the external pool's row is `conflict`

#### Scenario: An exit node is not a conflict

- **WHEN** `10.50.0.0/16` is external and a device advertises `0.0.0.0/0`
- **THEN** the external pool's row is `external`

### Requirement: Read every declared source by default

Without `--only`, `plan` and `check` SHALL read the tailnet and every source that
the registry declares before reporting.

#### Scenario: A source is not optional

- **WHEN** `acme`'s `prod` declares a source, no credentials for it exist, and
  `check` runs
- **THEN** it exits 2 with empty stdout

### Requirement: Limit a comparison to chosen origins

`plan` and `check` SHALL accept a repeatable `--only` naming `tailnet` or a space
that declares sources. A space of the default tenant SHALL be named by its name,
and a space of a named tenant as `tenant/space`. Only the named origins SHALL be
read and reported. `tailnet` SHALL select every row compared with the tailnet,
including those of mapped spaces. Pools compared with no live state SHALL be
reported only without `--only`. Any other value SHALL be a usage error.

#### Scenario: A space without Tailscale credentials

- **WHEN** `check --only acme/prod` runs with AWS credentials and no
  `TAILSCALE_TAILNET`
- **THEN** only the `sources` rows of `acme`'s `prod` are reported, `live_tailnet`
  is empty, and no Tailscale request is made

#### Scenario: A space with no source

- **WHEN** `check --only Plant` runs and `Plant` declares none
- **THEN** it exits 2 as a usage error

### Requirement: Disclose what was left out

When `--only` leaves out the tailnet or a space's sources, `excluded` SHALL name
`tailnet` and `sources:<space>` respectively, in both output formats, beside
`udp_port`. A space of a named tenant SHALL be named `sources:<tenant>/<space>`. A
clean result SHALL NOT be reported without them.

#### Scenario: A partial run says so

- **WHEN** `acme`'s `prod` declares a source and `check --only tailnet` finds no
  drift
- **THEN** it exits 0 and `excluded` holds `sources:acme/prod` and `udp_port`
