# Web UI Editing Delta

## Purpose

Lets a person change a registry from the web UI, with the same rules as the
command line, without scripts, and without one page overwriting what another
caller just changed.

## ADDED Requirements

### Requirement: Editing is offered only when the host enables it

Pages SHALL show edit controls and accept writes only when the program serving
them enables editing. Otherwise they SHALL have no form that writes, and SHALL
answer every method other than `GET` and `HEAD` with 405.

#### Scenario: A read-only host

- **WHEN** pages are served with editing disabled and a client sends `POST` to an
  edit address
- **THEN** the response is 405 and the registry is unchanged

#### Scenario: An editing host

- **WHEN** pages are served with editing enabled
- **THEN** reservation and space pages link to the forms that change what they
  show

### Requirement: A sanitized UI does not edit

When the pages replace identities, at level `identity` or `strict`, they SHALL
offer no editing, whatever the host enables, and SHALL say that editing is off
because values are hidden.

#### Scenario: Sanitized

- **GIVEN** the pages are sanitized at `identity`
- **WHEN** a client sends a valid write request
- **THEN** the response is 405 and the registry is unchanged

### Requirement: Every CLI registry write has a form

The UI SHALL offer reserving, updating, and releasing site IDs, subnet pools,
Service addresses, tenants, and spaces; the same for UDP ports; allocating a
subnet; mapping and unmapping a site ID; and adding and removing a source. Each
form SHALL take the inputs the matching command takes, tenant and space included.

#### Scenario: Reserving a pool in a space

- **WHEN** a person submits the subnet reserve form with CIDR, site, tenant, space,
  usage, and ticket
- **THEN** the registry holds what `subnet reserve` with those values would store

#### Scenario: Declaring a source

- **WHEN** a person adds an `aws-vpc` source with its settings
- **THEN** `source list` shows it, and no provider is contacted

#### Scenario: Mapping by via prefix

- **WHEN** a person submits the mapping form with a 4via6 via prefix
- **THEN** the mapping is the one `space map` makes from that prefix

### Requirement: Forms apply the registry's own rules

A write from a page SHALL go through the same API method, validation, and
collision, overlap, allocation, and dependency rules as the matching command. The
UI SHALL add no rule that accepts what the command refuses.

#### Scenario: A collision

- **WHEN** a person reserves a site ID held by another site
- **THEN** nothing is written and the page reports a collision

### Requirement: Removals and reassignments are confirmed with a preview

A release, unmap, source removal, or reassignment SHALL first show a confirmation
page built from a rehearsal: what is stored now, what would change, and whether
the registry would refuse it. Only submitting that page SHALL write. Opening or
reloading it SHALL write nothing.

#### Scenario: Confirming a release

- **WHEN** a person asks to release a reservation and then submits the
  confirmation page
- **THEN** the reservation is removed only after the second submission

#### Scenario: A refusal is shown before confirming

- **WHEN** a person asks to release a site ID that a space maps
- **THEN** the page reports that the registry would refuse it and offers no confirm
  button

### Requirement: Stale forms are refused

A form that updates or removes an entry SHALL act only if the entry is still as
the page showed it. Otherwise nothing SHALL be written, and the page SHALL say the
entry changed and show its current state, or say that it is gone. A removal whose
entry is already gone SHALL instead report that nothing changed.

#### Scenario: Changed in another window

- **GIVEN** a person has an update form open and the command line changes that
  reservation
- **WHEN** the person submits the form
- **THEN** nothing is written and the page shows the new stored values

#### Scenario: Updating after a removal

- **GIVEN** a person has an update form open and the command line releases that
  reservation
- **WHEN** the person submits the form
- **THEN** nothing is written and the page says the entry is gone

#### Scenario: Removed in another window

- **GIVEN** a person has forms open for a reservation and the command line
  releases it
- **WHEN** the person submits the release form
- **THEN** the page reports that nothing changed

### Requirement: A submitted allocation happens once

Submitting the same allocation form more than once SHALL reserve at most one
block, whether the second submission comes from a double click, a resend, or the
back button.

#### Scenario: A double submission

- **WHEN** one rendered allocation form is submitted twice
- **THEN** the registry gains exactly one pool

### Requirement: Allocation reads live state as the command does

An allocation from the UI SHALL exclude the same live routes and source prefixes
that `subnet allocate` excludes for that space. When a required read fails or its
credentials are missing, nothing SHALL be written and the page SHALL say which
kind of read failed. No `GET` page SHALL read the tailnet or a source.

#### Scenario: Missing credentials

- **WHEN** a person allocates in the `tailnet` space and the host has no Tailscale
  credentials
- **THEN** nothing is written and the page says the credentials are missing

#### Scenario: A space that needs no live read

- **WHEN** a person allocates in a space with no mapping and no source
- **THEN** the allocation succeeds without credentials

### Requirement: A completed write redirects to a result

A successful write SHALL answer with a redirect to a `GET` page that states what
happened, including that nothing changed. Reloading that page SHALL NOT repeat
the write.

#### Scenario: Reload after reserving

- **WHEN** a person reserves a port and reloads the page shown afterwards
- **THEN** no second write happens

### Requirement: Refusals keep the form and hide internal text

A refused write SHALL show the form again with the submitted values and a fixed
message for the kind of refusal: collision, invalid input, exhausted pool, changed
entry, no access, missing credentials, or failed live read. Any other failure
SHALL show one general message. No page SHALL include error text from the
registry, the API, or a provider.

#### Scenario: Invalid input

- **WHEN** a person submits a CIDR with host bits set
- **THEN** the form returns with the value kept, an invalid-input message, and
  nothing written

#### Scenario: A refusal does not disclose

- **WHEN** a write is refused for lack of access, once for a tenant that exists and
  once for one that does not
- **THEN** both responses are the same page

### Requirement: Writes are accepted only from the UI's own pages

A request that writes SHALL be refused when a browser marks it as coming from
another origin, including another port on the same machine. Writes SHALL use
`POST` with form encoding and a bounded body. `GET` and `HEAD` SHALL never change
the registry.

#### Scenario: A cross-site form

- **WHEN** a page on another origin posts a release form
- **THEN** the response is 403 and the registry is unchanged

#### Scenario: An oversized body

- **WHEN** a client posts a body over the limit
- **THEN** it is refused and nothing is written

### Requirement: Editing pages work without scripts

Edit and confirmation pages SHALL work with JavaScript disabled and SHALL carry
the security headers of the read pages. Every control SHALL have a text label, and
every outcome SHALL be stated in words.

#### Scenario: Headers on a refusal

- **WHEN** any edit response is fetched, a refusal included
- **THEN** it forbids scripts, framing, and caching
