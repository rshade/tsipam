# Registry Update Delta

## Purpose

Lets people and agents correct an existing reservation, its metadata or what it
is assigned to, without releasing it, and lets API callers refuse to act on
state that changed since they read it.

## ADDED Requirements

### Requirement: Update commands change existing reservations

`site-id update <id>`, `subnet update <cidr>`, `service update <address>`,
`port update <site> <port>`, `tenant update <name>`, and `space update <name>`
SHALL change the stored entry that the key names. They SHALL select it as the
matching `release` command does, `--tenant` and `--space` included, and SHALL
NOT change its key.

#### Scenario: Changing an owner

- **GIVEN** site ID 1 is reserved for `hq` with owner `alice`
- **WHEN** `site-id update 1 --owner bob` runs
- **THEN** it exits 0 with `changed=true`, and the ID stays reserved for `hq`
  with owner `bob`

#### Scenario: A pool in a space

- **GIVEN** `10.0.0.0/24` is reserved in space `corp` of `acme` and in the
  default space
- **WHEN** `subnet update 10.0.0.0/24 --tenant acme --space corp --owner bob` runs
- **THEN** only the pool in `corp` changes

### Requirement: Update never creates

An update of a key that is not reserved SHALL exit 2 with `validation_error` and
write nothing. In a registry that does not exist, it SHALL fail as the matching
`release` does and create nothing. An API update that carries a precondition and
names a key that is not reserved SHALL fail with `stale` instead. `tenant update`
and `space update` SHALL refuse the implicit `default` tenant and its `tailnet`
space as invalid input.

#### Scenario: An absent reservation

- **WHEN** `service update 100.100.100.9 --owner bob` runs and the address is not
  reserved
- **THEN** it exits 2 with `validation_error` and the registry bytes are
  unchanged

#### Scenario: An absent registry

- **WHEN** `site-id update 1 --owner bob` runs where no registry exists
- **THEN** it exits 2 with `registry_failed`, as `site-id release` does there,
  and creates no file

### Requirement: Metadata is set and cleared explicitly

Update SHALL set each supplied `--owner`, `--description`, `--ticket`, or
`--reserved-at`, clear each field named by a repeatable `--clear`, and keep every
other field. `--clear` SHALL accept `owner`, `description`, `ticket`, and
`reserved_at`. UDP ports have no metadata, so `port update` SHALL have none of
these flags. `subnet update` SHALL have no `--ticket` and SHALL refuse
`--clear ticket` (see "A pool keeps its site and ticket").

#### Scenario: Clearing a field

- **GIVEN** a Service address reserved with owner `alice` and ticket `T-1`
- **WHEN** it is updated with `--clear ticket`
- **THEN** it keeps owner `alice` and has no ticket field in any output

#### Scenario: Setting and clearing one field

- **WHEN** an update passes `--owner bob --clear owner`
- **THEN** it exits 2 with `validation_error` and writes nothing

#### Scenario: Nothing to change

- **WHEN** `site-id update 1` runs with no change flag
- **THEN** it exits 2 with `validation_error` and writes nothing

#### Scenario: A blank value

- **WHEN** an update passes `--owner ""` and no other change
- **THEN** it exits 2 with `validation_error`, and the owner is unchanged

### Requirement: Update keeps the reservation time rule

An update that sets owner, description, or ticket on an entry with no
`reserved_at` SHALL stamp the current UTC time, unless it supplies
`--reserved-at` or clears `reserved_at`. Update SHALL NOT overwrite or remove a
stored `reserved_at` unless asked to by one of those two flags.

#### Scenario: First metadata

- **GIVEN** a site ID reserved with no metadata
- **WHEN** it is updated with `--owner bob`
- **THEN** it has a non-empty `reserved_at`

#### Scenario: Clearing everything else

- **GIVEN** a reservation with owner and `reserved_at`
- **WHEN** it is updated with `--clear owner`
- **THEN** `reserved_at` is unchanged

### Requirement: Reservations can be reassigned

`--new-site` on `site-id update`, `--new-service` on `service update`, and
`--new-device` on `port update` SHALL change what the key is assigned to,
validating the value as `reserve` does. A value equal to the stored one SHALL
change nothing. A UDP port's site is part of its key and SHALL NOT change.

#### Scenario: Moving a Service address

- **GIVEN** `100.100.100.8` is reserved for `svc:old`
- **WHEN** `service update 100.100.100.8 --new-service svc:new --yes` runs
- **THEN** the address is reserved for `svc:new` and keeps its metadata

#### Scenario: A reserve still collides

- **WHEN** `service reserve 100.100.100.8 svc:other` runs on that address
- **THEN** it is refused with `registry_collision`, as before

### Requirement: A pool keeps its site and ticket

`subnet update` SHALL have no `--new-site` and no `--ticket` flag, and SHALL
refuse `--clear ticket` with `validation_error`. The `update_subnet_pool` method
SHALL carry neither, SHALL refuse `ticket` in its clear list with
`invalid_input`, and SHALL still return the stored entry. `--usage` SHALL change
usage as a repeat `reserve` does.

#### Scenario: Moving a pool

- **GIVEN** `10.0.1.0/24` is reserved for `hq` with ticket `T-1`
- **WHEN** `subnet update 10.0.1.0/24 --new-site lab --yes` runs
- **THEN** it exits 2 with `validation_error` for the unknown flag, and the pool
  is still reserved for `hq` with ticket `T-1`

#### Scenario: Changing a pool's ticket

- **GIVEN** `10.0.1.0/24` is reserved for `hq` with ticket `T-1`
- **WHEN** `subnet update 10.0.1.0/24 --ticket T-2` runs
- **THEN** it exits 2 with `validation_error` for the unknown flag, and the
  ticket is still `T-1`

#### Scenario: Clearing a pool's ticket

- **GIVEN** `10.0.1.0/24` is reserved for `hq` with ticket `T-1`
- **WHEN** `subnet update 10.0.1.0/24 --clear ticket` runs
- **THEN** it exits 2 with `validation_error` saying a pool's ticket does not
  change, and the ticket is still `T-1`

#### Scenario: The schema omits them

- **WHEN** `tsipam -schema` runs
- **THEN** `subnet update` lists neither `new-site` nor `ticket`

#### Scenario: The API refuses a ticket clear

- **GIVEN** `10.0.1.0/24` is reserved for `hq` with ticket `T-1`
- **WHEN** `update_subnet_pool` is called with `ticket` in its clear list
- **THEN** it fails with `invalid_input` and the ticket is still `T-1`

#### Scenario: A pool's other metadata

- **GIVEN** `10.0.1.0/24` is reserved for `hq` with ticket `T-1` and usage
  `routed`
- **WHEN** `subnet update 10.0.1.0/24 --owner bob --usage external` runs
- **THEN** the pool has owner `bob` and usage `external`, and keeps site `hq`
  and ticket `T-1`

### Requirement: Moving a pool is documented

The help of `subnet update` and the registry reference SHALL say that a pool's
site changes by release and reserve, and what that costs.

#### Scenario: What the command says about moving

- **WHEN** `subnet update --help` runs
- **THEN** it says that moving a pool is release and reserve, that a retry of
  the original `subnet allocate --ticket` for the old site then finds no match,
  because replay needs the same site, and reserves another block or exits 2 with
  `pool_exhausted` when none is free, that a new `subnet reserve` keeps a ticket only when
  it is given one, and that the release commits first, so an overlapping pool of
  another site blocks the new reserve

#### Scenario: A nested pool blocks the new reserve

- **GIVEN** `10.0.0.0/16` and `10.0.1.0/24` are both reserved for `hq`
- **WHEN** `subnet release 10.0.1.0/24 --yes` and then
  `subnet reserve 10.0.1.0/24 lab` run
- **THEN** the release succeeds and the reserve exits 1 with `registry_collision`

### Requirement: A mapped site ID cannot be reassigned

`site-id update --new-site` SHALL be refused with `registry_collision` while any
space maps the ID, naming the fix as unmapping it first, under the same rules
that block its release. Updating a mapped ID's metadata SHALL be allowed.

#### Scenario: A mapped ID

- **GIVEN** space `corp` maps site ID 3
- **WHEN** `site-id update 3 --new-site lab --yes` runs
- **THEN** it exits 1 with `registry_collision` and the ID is unchanged

### Requirement: Reassignment requires approval

An update that passes `--new-site`, `--new-service`, or `--new-device` SHALL need
the approval that `release` needs: `--yes`, a prompt in human mode at a terminal,
or `--dry-run`. Without it, it SHALL exit 2 with `confirmation_required` and
write nothing. Other updates SHALL NOT ask.

#### Scenario: Unattended reassignment

- **WHEN** `port update hq 41641 --new-device router2 --format json` runs without
  `--yes`
- **THEN** it exits 2 with `confirmation_required` and the registry is unchanged

#### Scenario: Metadata needs no approval

- **WHEN** `tenant update acme --owner bob --format json` runs without `--yes`
- **THEN** it exits 0

### Requirement: Updates behave as other writes do

Every update command SHALL honor `--dry-run` and idempotency keys, redact its
inputs, output, and errors under sanitization, publish the `mutate` side-effect
class, accept each required positional argument by the flag its release command
uses, and behave the same on every backend. Its result SHALL carry `changed` and
the stored entry as the matching `reserve` result does.

#### Scenario: Rehearsal

- **WHEN** `subnet update 10.0.0.0/24 --owner bob --dry-run` runs
- **THEN** it reports the would-be entry with `changed=true` and writes nothing

#### Scenario: Repeating an update

- **WHEN** the same update runs twice
- **THEN** the second exits 0 with `changed=false` and rewrites nothing

### Requirement: An update is recorded as a reserve event

In a SQLite registry an update that changes an entry SHALL record one event with
action `reserve` and the stored values before and after. It SHALL record none when
nothing changes. The registry file format and the SQLite schema version SHALL NOT
change.

#### Scenario: History shows a reassignment

- **WHEN** a Service address moves from `svc:old` to `svc:new`
- **THEN** the newest event has action `reserve`, before target `svc:old`, and
  after target `svc:new`

### Requirement: API preconditions refuse changed state

Every API method that updates, releases, unmaps, or removes SHALL accept an
optional precondition describing the stored entry the caller read. When it is
supplied and the entry differs, the method SHALL fail with a `stale` error and
write nothing, deciding inside the same transaction as the write. Without a
precondition, behavior SHALL be unchanged. Commands SHALL NOT send one.

#### Scenario: Someone else changed it first

- **GIVEN** a caller read site ID 1 with owner `alice`, and the owner then became
  `bob`
- **WHEN** the caller releases it with the precondition it read
- **THEN** the call fails with `stale` and the reservation remains

#### Scenario: Updating a removed entry

- **WHEN** an update with a precondition names an entry that is no longer reserved
- **THEN** it fails with `stale` and nothing is written

#### Scenario: Already removed

- **WHEN** a removal with a precondition names an entry that is already absent
- **THEN** it succeeds with `changed=false`
