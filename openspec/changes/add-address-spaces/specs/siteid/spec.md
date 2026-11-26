# Site ID Specification Delta

## ADDED Requirements

### Requirement: A mapped site ID cannot be released

`site-id release <id>` SHALL be refused with exit 1 when a space of any tenant maps
the ID, and SHALL leave the registry unchanged. A malformed tenant SHALL NOT block
the release of an ID it does not map. An ID that a malformed tenant still maps, as
far as its `sites` can be read, SHALL be refused, so that no mapping is left
without its reservation.

#### Scenario: A mapped ID is kept

- **WHEN** `acme` maps site ID 3 in `corp` and `site-id release 3 --yes` runs
- **THEN** it exits 1, stderr names the tenant and space, and the registry is
  unchanged

#### Scenario: An unmapped ID is released

- **WHEN** `space unmap corp 3 --tenant acme --yes` and then
  `site-id release 3 --yes` run
- **THEN** the release reports `changed=true`

#### Scenario: A malformed tenant does not block

- **WHEN** `tenants` is malformed, no readable mapping names site ID 3, and
  `site-id release 3 --yes` runs
- **THEN** the reservation is removed and the command exits 0

#### Scenario: A malformed tenant keeps what it maps

- **WHEN** `acme` is invalid because of a pool, its space `corp` still maps site
  ID 3, and `site-id release 3 --yes` runs
- **THEN** it exits 1, stderr names `acme` and `corp`, and the registry is
  unchanged
