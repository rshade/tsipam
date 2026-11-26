# Server Metrics Delta

## Purpose

Expose registry contents, pool capacity, and scheduled drift health from
`tsipam serve` as Prometheus metrics, so teams can graph usage and alert on
drift or pool exhaustion.

## ADDED Requirements

### Requirement: Serve metrics on the service listener behind read access

`tsipam serve` SHALL serve Prometheus text exposition at `/metrics` on the
same tailnet listener as the API. A request SHALL succeed only when the
caller holds the `read` action for every registry alias and tenant; a caller
with no grant or only a scoped one SHALL get 403 with no metric data. The
endpoint SHALL accept only `GET` and `HEAD`.

#### Scenario: A granted scraper reads metrics

- **WHEN** a node tagged `tag:prometheus` that holds the `read` capability
  requests `https://tsipam.example.ts.net/metrics`
- **THEN** the response is Prometheus text exposition

#### Scenario: An ungranted peer is refused

- **WHEN** a tailnet peer without the `read` capability requests `/metrics`
- **THEN** the response is 403 and contains no metric samples

#### Scenario: A scoped reader cannot scrape

- **WHEN** a caller whose `read` grant covers only alias `staging` requests
  `/metrics`
- **THEN** the response is 403, because one scrape covers every alias

#### Scenario: A tenant-scoped reader cannot scrape

- **WHEN** a caller whose `read` grant covers only tenant `acme` requests
  `/metrics`
- **THEN** the response is 403, because one scrape covers every tenant

### Requirement: Report drift health per target

For each drift target, the server SHALL export: drift rows by `tenant`, `space`,
`kind`, and `state` from the latest complete report, with `tenant` and `space`
empty on rows that are tailnet-wide, the report's drift count, the
completion time of the last run and of the last successful run, whether the
last run succeeded, and the last run's duration. Before the first run
completes, it SHALL export the run-health series but no drift-row series.

#### Scenario: Drift rows follow the latest report

- **WHEN** the latest report has two `reserved_but_unadvertised` subnet pools
  in the default space and one in space `corp` of tenant `acme`
- **THEN** `tsipam_drift_rows{tenant="default",space="tailnet",kind="subnet_pool",state="reserved_but_unadvertised"}`
  is 2, and `tsipam_drift_rows{tenant="acme",space="corp",kind="subnet_pool",state="reserved_but_unadvertised"}`
  is 1, for that target

#### Scenario: A failed run is visible without hiding the last report

- **WHEN** the latest run failed after an earlier successful run
- **THEN** `tsipam_drift_last_run_success` is 0, the last-success timestamp
  still holds the earlier run's time, and the drift rows still reflect the
  earlier report

### Requirement: Report reservation counts and free site IDs

The server SHALL export, per registry tailnet, the reservation count for
each kind, with `tenant` set to the tenant of the entry for `subnet_pool`,
`tenant`, `address_space`, and `site_mapping`, and empty for `site_id`,
`service_address`, and `udp_port`, which are tailnet-wide. It SHALL also export
the number of unreserved 4via6 site IDs in 0–65535. These values SHALL reflect
the registry at scrape time.

#### Scenario: Counts follow a new reservation without a restart

- **WHEN** a site ID is reserved and `/metrics` is scraped afterwards
- **THEN** `tsipam_reservations{tenant="",kind="site_id"}` has increased by one
  and `tsipam_site_ids_free` has decreased by one

#### Scenario: A tenant's pools count under the tenant

- **WHEN** tenant `acme` reserves one pool in space `corp`
- **THEN** `tsipam_reservations{tenant="acme",kind="subnet_pool"}` has increased
  by one and no other tenant's count changes

### Requirement: Report root-pool utilization

For every root pool (a reserved subnet pool not contained in another
reservation of its space), the server SHALL export the fraction of its addresses
covered by contained reservations of that space, labelled with its tenant and
space.

#### Scenario: Equal CIDRs in two spaces

- **WHEN** spaces `corp` of `acme` and `corp` of `globex` each hold
  `10.1.0.0/16` for site `Boston`
- **THEN** the scrape succeeds with one utilization series for each, differing
  in `tenant`

#### Scenario: Nested reservations raise utilization

- **WHEN** `10.20.0.0/16` is a root pool with `10.20.0.0/17` reserved inside
  it for the same site
- **THEN** `tsipam_pool_utilization_ratio` for that pool is 0.5

### Requirement: Report free blocks from the latest run

For aliases with a completed drift run, the server SHALL export each root pool's
free aligned blocks per configured block size, counting the reservations inside
the pool and that run's live routes as taken, as `subnet allocate` does in the
pool's space: every route in the default space, and in a named space the via
routes to its mapped site IDs. The pool's own reservation SHALL NOT count, so the
figure is what `subnet allocate` would find in the pool if the pool were not
itself reserved.

#### Scenario: Free blocks match what allocation would see

- **WHEN** block size `/24` is configured, `10.20.0.0/22` is a root pool with
  `10.20.1.0/24` reserved inside it, and the last run saw a route to
  `10.20.2.0/24`
- **THEN** `tsipam_pool_free_blocks{size="24"}` for that pool is 2, the number of
  `/24` blocks `subnet allocate 10.20.0.0/22 --size 24` finds in a registry
  holding only the inner reservation

#### Scenario: The same CIDR in two spaces is two series

- **WHEN** `10.1.0.0/16` is a root pool in `corp` of `acme` and in `corp` of
  `globex`
- **THEN** each pool exports its own utilization under its own `tenant` label

#### Scenario: Without live data there is no free-block series

- **WHEN** an alias is not a drift target
- **THEN** its root pools export utilization but no free-block series, so a
  registry-only count is never presented as allocatable space

#### Scenario: A pool too small for a size reports nothing for it

- **WHEN** a root pool is a `/26` and block size `/24` is configured
- **THEN** no free-block series is exported for that pool at size 24

### Requirement: Identity labels follow server sanitization

Metric labels that carry identities (tailnet alias, tenant, space, pool CIDR,
site name) SHALL hold real values when server sanitization is off. When it is
`identity` or `strict`, those labels SHALL hold keyed placeholders. If
sanitization is on but no sanitize key is set, per-pool series SHALL be
omitted and the server SHALL log a warning once at startup.

#### Scenario: Sanitized labels are stable across restarts

- **WHEN** the server runs with `TAILSCALE_SANITIZE=identity` and a fixed
  `TAILSCALE_SANITIZE_KEY`, and restarts
- **THEN** each pool's label value is the same placeholder before and after
  the restart, and no real CIDR appears in the exposition

#### Scenario: No key means no per-pool series

- **WHEN** the server runs with `TAILSCALE_SANITIZE=identity` and no key
- **THEN** the exposition contains no `tsipam_pool_*` series and stderr has
  one warning naming `TAILSCALE_SANITIZE_KEY`
