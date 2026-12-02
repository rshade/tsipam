# Web UI Navigation

## Purpose

Lets a reader of the web pages follow any name or address a page shows to the
other page that lists it, without retyping it into a filter, and without
learning anything a page they are already on would not show.

## ADDED Requirements

### Requirement: Names link to where they are listed

A tenant, space, site, service name, owner, or ticket that a page shows SHALL be
a link. A tenant or space SHALL open the spaces page, with no query, at that
tenant or space. A site, service name, owner, or ticket SHALL open the reservations page filtered
by it. The kind of a name decides its link, so one column of a table or an
event's target links as the kind of that row.

#### Scenario: A site in a pool row

- **GIVEN** the reservations page shows a pool for site `hq`
- **WHEN** the reader follows the link on `hq`
- **THEN** the reservations page opens with the site filter `hq`, showing that
  site's pools, site IDs, and UDP ports

#### Scenario: A target by kind

- **GIVEN** the history shows a reserve of service address `100.100.100.8` for
  `svc:web` and a reserve of UDP port 41641 on device `router1` at site `hq`
- **WHEN** the reader looks at the two targets
- **THEN** `svc:web` links as a service, `hq` links as a site, and `router1` is
  text

### Requirement: Pools and Service addresses link by key

A subnet pool's CIDR SHALL open the reservations page filtered to that CIDR and,
when the registry has a named tenant or space, to the pool's tenant and space,
because the same CIDR can be reserved in several. A Service address SHALL open it
filtered to that address. This SHALL hold wherever the page shows the key of a
pool or Service address: reservations, pool usage, history, and drift.

#### Scenario: Equal CIDRs in two spaces

- **GIVEN** `10.0.0.0/24` is reserved in space `corp` of `acme` and in space
  `lab` of `globex`
- **WHEN** the reader follows the link on the pool in `lab`
- **THEN** the reservations page lists that pool only

#### Scenario: A key in the history

- **GIVEN** the history shows a reserve of `10.0.1.0/24`
- **WHEN** the reader follows the link on the key
- **THEN** the reservations page opens filtered to exactly that CIDR

### Requirement: Unnamed tenants and spaces are named in links

A subnet pool's link that carries a tenant or space SHALL name an unnamed tenant
as `default` and an unnamed space as `tailnet`, as the reservations page labels
them, so a page that leaves them blank still selects one scope and not all. No
other link SHALL carry a tenant or space, because they would hide the site IDs,
Service addresses, and UDP ports, which belong to no space.

#### Scenario: A site link keeps its kinds

- **GIVEN** the history shows a Service address's reserve and a pool's reserve
  with blank tenant and space cells
- **WHEN** the reader follows a site link and a Service address link
- **THEN** neither address holds a tenant or space, and each page lists that
  kind

#### Scenario: The tailnet space

- **GIVEN** `10.0.0.0/24` is reserved in the tailnet space and in space `corp`
  of `acme`, and the history shows the first
- **WHEN** the reader follows the link on its key
- **THEN** the reservations page lists the tailnet space's pool only, and the
  filter bar shows tenant `default` and space `tailnet`

### Requirement: Some names stay text

A name that no filter can select SHALL stay text: a site ID number, a UDP port
and its device, a site mapping's label and via prefix, a live route, host name, or
service name in the drift page's Live column, a source's key and type, and an actor. A history or drift
key of one of those kinds SHALL stay text too.

#### Scenario: A site ID in the history

- **GIVEN** the history shows a reserve of site ID 3 for `hq`
- **WHEN** the page is shown
- **THEN** the key `3` is text and `hq` links as a site

#### Scenario: A live service name

- **GIVEN** a drift row for Service address `100.100.100.8` expects `svc:web` and
  observes `svc:api`
- **WHEN** the page is shown
- **THEN** `svc:web` links as a service and `svc:api` is text

#### Scenario: A mapped route

- **WHEN** a pool row shows its 4via6 label and via prefix
- **THEN** neither is a link, and the pool's own CIDR and site are

#### Scenario: A nested pool's owner

- **WHEN** the pool usage page lists a nested pool with an owner
- **THEN** the owner is a link, as it is on any page

### Requirement: Spaces and tenants are anchored

The spaces page SHALL mark each tenant and each space so that a link can open
the page at it. A link to a tenant or space the page does not list SHALL open
the page without an anchor.

#### Scenario: A space of the default tenant

- **GIVEN** the history shows a pool in space `corp` of the default tenant
- **WHEN** the reader follows the link on `corp`
- **THEN** the spaces page opens at `space:default:corp`

#### Scenario: A space event of the default tenant

- **GIVEN** the history shows a reserve of space `corp` in the default tenant,
  with a blank tenant cell
- **WHEN** the reader follows the link on the key
- **THEN** the spaces page opens at `space:default:corp`

#### Scenario: A space in a pool row

- **GIVEN** pool `10.0.0.0/24` is reserved in space `corp` of tenant `acme`
- **WHEN** the reader follows the link on `corp`
- **THEN** the spaces page opens at that space of `acme`, not at a `corp` of
  another tenant

### Requirement: Exact key filters

The reservations page SHALL accept a `cidr` filter that matches one subnet pool
and an `address` filter that matches one Service address, each exactly. An
exact filter SHALL list rows of its own kind only, and SHALL show in the filter
bar with the other filters so a reader can see and clear it. The search box
SHALL keep its meaning.

#### Scenario: One CIDR

- **GIVEN** `10.0.1.0/24` and `10.0.1.0/25` are reserved, with site ID 3 and a
  UDP port
- **WHEN** the reservations page opens with `cidr=10.0.1.0/24`
- **THEN** it lists that pool only, and the filter bar shows the CIDR

#### Scenario: One address

- **GIVEN** pool `100.64.0.0/10` and Service address `100.100.100.8` are reserved
- **WHEN** the reservations page opens with `address=100.100.100.8`
- **THEN** it lists the Service address only, not the pool that contains it

#### Scenario: Search is unchanged

- **WHEN** the reservations page opens with search `10.0.1.0/24`
- **THEN** it lists what it listed before this change, including pools that
  contain or overlap the prefix

### Requirement: Overview counts open their lists

Each count on the overview SHALL link to the reservations page filtered to the
kind it counts, and each tenant it lists SHALL link as any tenant does.

#### Scenario: Counting pools

- **WHEN** the reader follows the subnet pools count of a registry
- **THEN** the reservations page of that registry opens filtered to subnet pools

### Requirement: Links carry only what the page shows

A link's address SHALL be built only from values the page shows. On a sanitized
page it SHALL carry the replacement and never the real name, and the page it
opens SHALL match the rows it names.

#### Scenario: A sanitized site

- **GIVEN** the pages are sanitized and show `site-1` for the real site `hq`
- **WHEN** the reader follows the link on `site-1`
- **THEN** the address holds `site-1` and not `hq`, and the reservations page
  lists the rows shown as `site-1`

### Requirement: A link opens only what the reader may see

A link SHALL be shown only when its target page would show the reader rows of
that kind. A reader whose grant hides a kind or a page SHALL see no link to it,
and a link into another registry SHALL NOT appear.

#### Scenario: A hidden kind

- **GIVEN** a reader whose grant does not cover site IDs
- **WHEN** the overview or any page is shown
- **THEN** no link opens the site ID list, and the count is not shown

#### Scenario: A page the reader lacks

- **GIVEN** a reader with no grant on the whole registry
- **WHEN** a page is shown
- **THEN** it has no link to the drift or history page

### Requirement: Links to removed objects are marked

An event of the history page that removed a key that links by key, or a tenant
or space, SHALL show the key as text. An event removes a key when it has no
after-state, the cell the page fills with "none"; a reserve whose after-state
holds no fields is not a removal. Other events SHALL link it, and
the page it opens SHALL say how many reservations match, including none.

#### Scenario: A released pool

- **GIVEN** an event released `10.0.1.0/24`
- **WHEN** the history page is shown
- **THEN** that event's key is not a link, and an event that reserved it is

#### Scenario: A tenant reserved with no metadata

- **GIVEN** an event reserved tenant `acme` with no owner, ticket, or description
- **WHEN** the history page is shown
- **THEN** the key `acme` is a link

### Requirement: Every link opens

Every link a page renders SHALL lead to a page of the same registry that answers
with status 200, in the local command and the server alike, with and without
sanitization. A link SHALL read as a link without relying on color, SHALL be
reachable and operable with the keyboard, and SHALL need no script.

#### Scenario: Following everything

- **WHEN** a test follows every link on every page, to a depth of two pages
- **THEN** each response is 200, none leaves the registry's own address, and no
  page carries a script or an inline style
