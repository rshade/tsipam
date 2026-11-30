# Schema Specification Delta

## ADDED Requirements

### Requirement: Schema catalogs address spaces

`tsipam -schema` SHALL list `tenant`, `tenant list`, `tenant reserve`,
`tenant release`, `space`, `space list`, `space reserve`, `space release`,
`space map`, and `space unmap`, each leaf with `registry`, `registry-dir`, and
`tailnet`, and each `space` leaf with `tenant`. It SHALL list `tenant` and `space` on
the four `subnet` leaves, `calc next-free`, and `calc aggregate`, `usage` on
`subnet reserve` and `subnet allocate`, and `site` on `space map`.

#### Scenario: Space commands are discoverable

- **WHEN** the schema document is inspected
- **THEN** it lists the ten tenant and space entries, and `subnet reserve` lists
  `tenant`, `space`, and `usage`

### Requirement: Schema explains refusals and external space

The catalog's exit-code text SHALL say that releasing a tenant, space, or site ID in
use exits 1, and the help of `plan`, `check`, and `check-policy` SHALL say that
external pools are not drift.

#### Scenario: Refusals are documented

- **WHEN** the schema's `exit_codes` are read
- **THEN** the description of 1 covers a tenant, space, or site ID in use
