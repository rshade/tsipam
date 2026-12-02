# Local Web UI Delta

## Purpose

Lets a person view and edit one registry tailnet in a browser on their own
machine, without a server deployment, and without giving other web pages or other
users of that machine the same power.

## ADDED Requirements

### Requirement: `tsipam ui` serves the web UI in the foreground

`tsipam ui` SHALL serve the web UI, with editing enabled, until interrupted,
terminated, or its terminal closes, then finish writes in progress and exit 0. It
SHALL run only when run explicitly, serve the web pages and no API, and leave no
process, PID file, or lock behind.

#### Scenario: Interrupt

- **WHEN** a running `tsipam ui` is interrupted
- **THEN** it exits 0, its port is closed, and no registry lock file remains

#### Scenario: A client that never finishes

- **WHEN** any local client leaves a request unfinished, or a response unread,
  and `tsipam ui` is interrupted
- **THEN** it still exits 0

#### Scenario: A log reader that leaves

- **WHEN** nothing reads the command's stderr any more and it is terminated
- **THEN** it exits 0 and leaves nothing behind

#### Scenario: No API on the listener

- **WHEN** a client holding the run's secret requests
  `/tailnet/local/ipam/site-ids`
- **THEN** the response is 404

### Requirement: Listen on loopback only

The command SHALL listen on `127.0.0.1` and `::1`, on a free port by default.
`--listen` SHALL accept only `127.0.0.1` or `[::1]` with a port. Any other value,
including a host name, an unspecified address, or another loopback address, SHALL
exit 2 before anything listens.

#### Scenario: Every interface

- **WHEN** `tsipam ui --listen 0.0.0.0:8080` runs
- **THEN** it exits 2 with `validation_error` and opens no listener

#### Scenario: Another loopback address

- **WHEN** `tsipam ui --listen 127.0.0.2:0` runs
- **THEN** it exits 2 with `validation_error` and opens no listener

### Requirement: Hold the port on both loopback addresses

The command SHALL listen on the same port of both `127.0.0.1` and `::1`,
whichever `--listen` names. When the port cannot be taken on both, it SHALL use
another free port if none was given, and otherwise exit 2. On a host without the
address that was not named, it SHALL listen on the named one.

#### Scenario: Both addresses

- **WHEN** `tsipam ui --listen [::1]:0` runs
- **THEN** it serves the same port on `::1` and on `127.0.0.1`

#### Scenario: Another program holds the other address

- **WHEN** another program listens on `[::1]:8080` and
  `tsipam ui --listen 127.0.0.1:8080` runs
- **THEN** it exits 2 with empty stdout and leaves nothing listening

### Requirement: Print the address once

Once listening, the command SHALL write one result to stdout holding the address
to open, as human text or the JSON envelope. That address SHALL name a host under
`localhost` made for the run, which cannot be guessed and is not derived from the
secret. Neither the secret nor that host name SHALL appear anywhere else: not in
logs, traces, audit lines, or error objects.

#### Scenario: A new address for each run

- **WHEN** `tsipam ui` runs twice
- **THEN** the two addresses differ in host name and secret

#### Scenario: JSON mode

- **WHEN** `tsipam ui --format json` starts
- **THEN** stdout holds one envelope with the URL, and stderr holds no URL

#### Scenario: A sanitized address still works

- **WHEN** `tsipam ui --sanitize strict` starts and the printed address is opened
- **THEN** the address is printed unredacted and the pages open

#### Scenario: Strict mode

- **WHEN** `tsipam ui --strict` runs
- **THEN** the address is on stdout while the command is still serving

#### Scenario: The port is taken

- **WHEN** the requested port is in use
- **THEN** the command exits 2 with empty stdout

### Requirement: Every request needs the run's secret

Each run SHALL generate a new unguessable secret. Opening the printed address
SHALL store it in a cookie that scripts cannot read and that browsers do not send
from other sites, then redirect to an address without it. Every other request
without the secret SHALL get a 403 page with no registry data.

#### Scenario: Another user of the machine

- **WHEN** a client that never saw the printed address requests `/`
- **THEN** the response is 403 and names no registry, tenant, or reservation

#### Scenario: Another port on the machine

- **WHEN** a browser holding the run's cookie opens a page that another program
  serves on `127.0.0.1` or `localhost`
- **THEN** that program receives no cookie of the run

#### Scenario: An old run's cookie

- **WHEN** a browser holding an earlier run's cookie opens the new run's pages
- **THEN** the response is 403

### Requirement: Reject unexpected Host headers

A request whose `Host` header is not the run's host name with the listening port,
or the name alone on port 80, SHALL be refused with 403 before the secret is
considered.

#### Scenario: DNS rebinding

- **WHEN** a request arrives on the loopback port with `Host: attacker.example`
- **THEN** it is refused with 403

#### Scenario: A name other programs share

- **WHEN** a request with the right secret arrives with `Host: 127.0.0.1:<port>`
  or `Host: localhost:<port>`
- **THEN** it is refused with 403 and sets no cookie

### Requirement: One registry, selected as other commands select it

The command SHALL take `--registry`, `--registry-dir`, and `--tailnet` with the
rules of the other registry commands and SHALL show only that tailnet. When that
registry does not exist, it SHALL exit 2 as a list command does and create
nothing.

#### Scenario: Selected tailnet

- **WHEN** `tsipam ui --registry-dir plans --tailnet staging` runs
- **THEN** the pages show the `staging` registry in `plans` and no other

#### Scenario: Absent registry

- **WHEN** the selected registry does not exist
- **THEN** the command exits 2 with empty stdout and creates no file

### Requirement: Act with the caller's authority and environment

Writes SHALL have the authority of the user who ran the command and SHALL record
no actor in history. Allocation SHALL use that environment's Tailscale and source
credentials, read when the allocation is submitted. Starting the command and
viewing pages SHALL need none.

#### Scenario: No credentials

- **WHEN** `tsipam ui` starts with no Tailscale or provider credentials
- **THEN** it serves pages and accepts reservations

#### Scenario: History of a local edit

- **WHEN** a person releases a reservation in a SQLite registry from the UI
- **THEN** the event has no actor

### Requirement: Live views are reported as unavailable

`tsipam ui` runs no scheduled comparison. Its drift page and free-block figures
SHALL say that no figure is available and SHALL NOT show zero.

#### Scenario: Drift page

- **WHEN** a person opens the drift page
- **THEN** it says no comparison is configured and shows no drift count

### Requirement: Rehearsal and sanitization apply to the whole run

With `--dry-run`, every submission SHALL be rehearsed and write nothing, and each
page SHALL say so. Reading the registry SHALL behave as the list commands do, so
an older SQLite database is upgraded. With sanitization active, from `--sanitize` or
`TAILSCALE_SANITIZE`, the command SHALL serve sanitized read-only pages. The
command SHALL publish the `mutate` side-effect class and need no `--yes` to start.

#### Scenario: Rehearsing a session

- **WHEN** a person reserves through `tsipam ui --dry-run`
- **THEN** the result says what would happen and the registry is unchanged

#### Scenario: An older database

- **GIVEN** a SQLite registry whose schema is older than this `tsipam` knows
- **WHEN** `tsipam ui --dry-run` starts
- **THEN** the database is upgraded, as `site-id list --dry-run` upgrades it

#### Scenario: Sanitized session

- **WHEN** `tsipam ui --sanitize identity` runs
- **THEN** pages show placeholders and offer no editing
