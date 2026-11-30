# Registry Backends Specification Delta

## ADDED Requirements

### Requirement: SQLite enforces tenant and space integrity at the storage layer

The SQLite database SHALL itself refuse a tenant or space name outside the grammar,
the reserved space name, two names in one scope that differ only in case, a site ID
mapped twice in a tailnet, an unknown usage, and a pool that overlaps a same-family
pool held by a different site in the same space. Pools in different spaces or
tenants SHALL NOT conflict.

#### Scenario: An out-of-band overlap inside a space

- **GIVEN** `10.20.0.0/16` reserved for `hq` in space `corp` of `acme` in a SQLite
  registry
- **WHEN** another program inserts `10.20.5.0/24` for `branch` into that space
- **THEN** the database rejects the insert

#### Scenario: The same CIDR for another tenant

- **GIVEN** `10.20.0.0/16` reserved for `hq` in space `corp` of `acme` in a SQLite
  registry
- **WHEN** `subnet reserve 10.20.5.0/24 branch --tenant globex --space corp` runs on it
- **THEN** it succeeds

#### Scenario: An out-of-band second mapping

- **GIVEN** `acme` maps site ID 3 in a SQLite registry
- **WHEN** another program inserts a mapping of site ID 3 for `globex`
- **THEN** the database rejects the insert

### Requirement: Invalid SQLite tenants stay isolated

A stored tenant, space, mapping, or space pool that is invalid, including one whose
parent does not exist, SHALL block the commands that read the tenant it names, and
no others.

#### Scenario: Other tenants still work

- **GIVEN** another program stored an invalid pool for `acme`
- **WHEN** `subnet list`, `space list --tenant globex`, and `space list --tenant acme`
  run
- **THEN** the first two exit 0, and the last exits 2 with empty stdout

### Requirement: Upgrading a database keeps its reservations and history

Upgrading a SQLite database written before tenants and spaces existed SHALL keep
every reservation and event, with their order and values. The upgraded history SHALL
remain append-only.

#### Scenario: A version 1 database

- **GIVEN** a database written by schema version 1 with reservations and events
- **WHEN** `registry history` runs on it
- **THEN** it returns the events it returned before the upgrade, and the database
  refuses an update or delete of any of them
