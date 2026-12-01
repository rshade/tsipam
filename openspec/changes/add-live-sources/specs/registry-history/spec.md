# Registry History Specification Delta

## MODIFIED Requirements

### Requirement: Event content

Each event SHALL carry its time (RFC 3339, UTC), the tailnet key, an action
(`reserve`, `allocate`, `release`, `import`, `map`, or `unmap`), the kind
(`site_id`, `subnet_pool`, `service_address`, `udp_port`, `tenant`,
`address_space`, `site_mapping`, or `source`), the canonical key (plus the site for
UDP ports), the stored value before and after the change, and an actor. The key of a
tenant or space SHALL be its name, with an empty target. The key of a site mapping
SHALL be its site ID, with the bound site as target. The key of a source SHALL be its
name, with its type as target and its settings in the value; `source add` SHALL record
`reserve` and `source remove` SHALL record `release`. An event inside a named space
SHALL also carry the space, an event inside a named tenant the tenant, and the value
of an external pool its usage; these fields SHALL be absent otherwise.

#### Scenario: Metadata amendment shows before and after

- **GIVEN** subnet pool `10.20.0.0/24` reserved for `hq-vpc` with ticket
  `OPS-1`
- **WHEN** `tsipam subnet reserve 10.20.0.0/24 hq-vpc --ticket OPS-2` runs
- **THEN** the new event's before value has ticket `OPS-1` and its after
  value has ticket `OPS-2`

#### Scenario: Release keeps the released value

- **WHEN** `tsipam service release 100.100.100.8` removes a reservation for
  `svc:dashboard`
- **THEN** the `release` event's before value names `svc:dashboard` and its
  after value is empty

#### Scenario: A mapping

- **WHEN** `space map corp 3 --site Boston` and then `space unmap corp 3 --yes`
  change a SQLite registry
- **THEN** history holds a `map` event of kind `site_mapping` with key `3` and after
  target `Boston`, and an `unmap` event whose before target is `Boston` and whose
  after value is empty

#### Scenario: Equal CIDRs for two tenants

- **WHEN** `10.0.0.0/24` is reserved in `corp` of `acme` and of `globex`
- **THEN** `registry history --key 10.0.0.0/24` returns both events, each with its
  tenant and space

#### Scenario: A usage change

- **WHEN** a routed pool is reserved again with `--usage external`
- **THEN** the event's after value has usage `external`, and its before value has
  no usage

#### Scenario: A source

- **WHEN** `source add prod use1 --tenant acme --type aws-vpc --set region=us-east-1`
  and then `source remove prod use1 --tenant acme --yes` change a SQLite registry
- **THEN** history holds a `reserve` event of kind `source` with key `use1`, tenant
  `acme`, space `prod`, after target `aws-vpc` and after setting `region`
  `us-east-1`, and a `release` event whose before value holds the same type and
  setting and whose after value is empty

### Requirement: Space history is filtered and sanitized

`registry history --kind` SHALL accept the new kinds, `source` included. When
sanitization is active, history output SHALL redact tenant and space names under the
same rules as `tenant list` and `space list`, and source names and setting values
under the same rules as `source list`; source types and setting names SHALL remain
visible. An event without a tenant or space SHALL keep its human output.

#### Scenario: Names are redacted

- **GIVEN** `TAILSCALE_SANITIZE=identity` and events for space `corp` of `acme`
- **WHEN** `registry history --kind address_space --format json` runs
- **THEN** stdout holds those events and contains neither `corp` nor `acme`

#### Scenario: Source settings are redacted

- **GIVEN** `TAILSCALE_SANITIZE=identity` and a `reserve` event for source `use1` with
  setting `region` `us-east-1`
- **WHEN** `registry history --kind source --format json` runs
- **THEN** stdout holds `aws-vpc` and `region`, and contains neither `use1` nor
  `us-east-1`
