# Registry Backends Specification Delta

## ADDED Requirements

### Requirement: SQLite stores source declarations

A SQLite registry SHALL store each source declaration with its tenant and space, and
SHALL itself refuse a declaration in a space that does not exist, a second source of
the same name in one space, a source in the default tenant's `tailnet` space, and
the deletion of a space that still declares a source. Settings SHALL be stored only
after the same validation `source add` applies.

#### Scenario: An out-of-band source in the tailnet space

- **GIVEN** a SQLite registry
- **WHEN** another program inserts a source into the default tenant's `tailnet` space
- **THEN** the database rejects the insert

#### Scenario: Sources survive a restart

- **WHEN** `source add prod use1 --tenant acme --type aws-vpc --set region=us-east-1`
  runs on a SQLite registry and `source list --tenant acme` runs in a new process
- **THEN** it lists `use1` with type `aws-vpc` and setting `region` `us-east-1`

## MODIFIED Requirements

### Requirement: Upgrading a database keeps its reservations and history

Upgrading a SQLite database written by an earlier schema version SHALL keep every
reservation, tenant, space, mapping, and event, with their order and values. The
upgraded history SHALL remain append-only.

#### Scenario: A version 1 database

- **GIVEN** a database written by schema version 1 with reservations and events
- **WHEN** `registry history` runs on it
- **THEN** it returns the events it returned before the upgrade, and the database
  refuses an update or delete of any of them

#### Scenario: A version 2 database

- **GIVEN** a database written by schema version 2 with tenants, spaces, mappings,
  and events
- **WHEN** `space list` and `registry history` run on it
- **THEN** they return what they returned before the upgrade, no space declares a
  source, and the database refuses an update or delete of any event
