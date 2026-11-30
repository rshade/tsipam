# Server UI Delta

## Purpose

Give tailnet members a read-only web view of the shared registry served by
`tsipam serve`, covering tenants, spaces, sites, reservations, pool usage,
drift, and history, without any client tooling.

## ADDED Requirements

### Requirement: Read-only pages behind the read capability

`tsipam serve` SHALL serve HTML pages at `/` and below on the API's tailnet
listener. Each page SHALL require the `read` action for the alias it shows. A
refused caller SHALL get a 403 page with no registry data. Pages SHALL accept
only `GET` and `HEAD`.

#### Scenario: A member with read access opens the overview

- **WHEN** a user holding the `read` capability opens
  `https://tsipam.example.ts.net/`
- **THEN** the page lists each registry tailnet with its tenants, reservation
  counts, and drift status

#### Scenario: A reader of one alias sees only that alias

- **WHEN** a user whose `read` grant covers only alias `staging` opens `/`
- **THEN** only `staging` is listed, and opening another alias's page
  returns 403

#### Scenario: A tenant-scoped reader sees only its tenant's rows

- **WHEN** a user whose `read` grant covers only tenant `acme` opens the
  reservations page
- **THEN** only `acme`'s reservations are listed, and the pages name no other
  tenant

#### Scenario: A write method is refused

- **WHEN** a client that sends no `Origin` header sends `POST` to a UI page
- **THEN** the response is 405 and the registry is unchanged

### Requirement: Pages show what the API would return

A page SHALL show a caller exactly the tenants, spaces, and reservations that
the list methods return to that caller. It SHALL NOT hide a row that the caller
can list, or show one that the caller cannot.

#### Scenario: A tenant-scoped reader

- **WHEN** a caller whose `read` grant covers only tenant `acme` opens the
  reservations page of an alias that also holds `globex`
- **THEN** no row, count, filter choice, or link names `globex` or its
  spaces, sites, or pools

#### Scenario: A site scope does not narrow read

- **WHEN** a caller holds `{"actions": ["allocate"], "sites": ["preview-*"]}`
  and opens the reservations page
- **THEN** it shows pools of every site, as `subnet list` does for that caller

### Requirement: A refusal does not disclose what exists

For a caller whose `read` grant does not cover it, the response for an alias,
tenant, or space that exists SHALL be identical to the response for one that
does not.

#### Scenario: A guessed tenant

- **WHEN** a caller limited to tenant `acme` requests the spaces page with
  `?tenant=globex` and with `?tenant=no-such-tenant`
- **THEN** both responses are the same 403 page

### Requirement: Opening a page has no side effects

Serving a page SHALL NOT change the registry and SHALL NOT call the Tailscale
API. A page opened from a link on another site SHALL be authorized and served
like any other.

#### Scenario: A shared link opens

- **WHEN** a reader follows a link to a filtered reservations page from a chat
  message or another site
- **THEN** the page is served with that filter applied

#### Scenario: No live read

- **WHEN** every page of an alias is opened
- **THEN** the server makes no Tailscale API request

### Requirement: Show tenants, spaces, and sites

A spaces page per registry tailnet SHALL list each tenant, its spaces, and each
space's sites with their mapped site IDs and pool counts, in the order of
`tenant list` and `space list`. The `tailnet` space SHALL be shown first, under
tenant `default`. Each entry SHALL link to its reservations and pools.

#### Scenario: Two tenants with equal names

- **WHEN** `acme` and `globex` each have a space `corp` with a site `Boston`,
  and a reader of both opens the spaces page
- **THEN** each `corp` and each `Boston` is shown under its own tenant, and the
  links lead to different filtered pages

#### Scenario: A registry without tenants

- **WHEN** a registry holds no named tenant and no named space
- **THEN** pages show no tenant or space columns or filters

### Requirement: An unreadable registry part is not shown as empty

When the tenants cannot be listed, pages SHALL say so and SHALL show the default
tenant, which needs no listing. When one space's pools or one tailnet-wide kind
cannot be read, pages SHALL mark that part unreadable and SHALL show the rest. A
page SHALL NOT show an unreadable part's counts or usage as zero, and SHALL NOT
show the error text, which can name another tenant.

#### Scenario: A bad hand edit

- **WHEN** a pool of `acme` is invalid, so `tenant list` fails, and a reader of
  every tenant opens the spaces page
- **THEN** the page says the tenants could not be listed, shows the `tailnet`
  space of `default`, and names neither `acme` nor `globex`

### Requirement: Search reservations across all kinds

A reservations page per registry tailnet SHALL list site IDs, subnet pools,
service addresses, and UDP ports. It SHALL filter by kind, tenant, space, site
or service, owner, and ticket, and by free text matching the key or label.
Filters SHALL be URL query parameters, so a filtered view can be bookmarked and
shared. Rows SHALL use the ordering of the matching `list` command, after
ordering by tenant and space with the defaults first.

#### Scenario: Filter by owner

- **WHEN** a reader opens the reservations page with `?owner=platform-team`
- **THEN** only reservations whose owner is `platform-team` are shown, in
  list-command order

#### Scenario: Search finds an address inside a pool

- **WHEN** a reader searches for `10.20.5.0`
- **THEN** every subnet pool containing that address is shown, in every space
  the reader may read, and each row names its tenant and space

#### Scenario: A site name shared by two tenants

- **WHEN** `acme` and `globex` both have a site `Boston` and a reader of both
  filters by `?site=Boston` and then by `?site=Boston&tenant=acme`
- **THEN** the first shows rows of both tenants, each naming its tenant, and the
  second shows only rows of `acme`

### Requirement: Mapped and external pools are identified

A pool row SHALL show the pool's usage, and for a pool with 4via6 mappings SHALL
show each label and via route that `subnet list` reports for it.

#### Scenario: A mapped pool

- **WHEN** site ID 3 is bound to `Boston` in `corp`, which holds `10.0.0.0/24`
  for `Boston`
- **THEN** that row shows `4via6:3:Boston:10.0.0.0/24` and
  `fd7a:115c:a1e0:b1a:0:3:a00:0/120`

#### Scenario: An external pool

- **WHEN** a pool is reserved with `--usage external`
- **THEN** its row says `external` in text

### Requirement: Show pool usage

A pools page SHALL show, per tenant and space, each root pool with a usage bar,
the same utilization and free-block figures `/metrics` exports, and the
reservations nested inside it. Root pools, nesting, and usage SHALL be decided
within one space. Each figure SHALL also be shown as text.

#### Scenario: Usage bar matches the metric

- **WHEN** `tsipam_pool_utilization_ratio` for a pool is 0.5
- **THEN** that pool's bar and text on the pools page show 50%

#### Scenario: Equal CIDRs are not merged

- **WHEN** two spaces each hold `10.1.0.0/16`, and only one has a reservation
  nested in it
- **THEN** the page shows two pools with different usage

#### Scenario: Unknown free space is not zero

- **WHEN** an alias is not a drift target, so no free-block figure exists
- **THEN** the page says the free blocks are unknown and does not show 0

### Requirement: Show the latest drift report

A drift page SHALL show the latest scheduled report with its run status, and
each row's tenant, space, and mappings when present. A failed last run SHALL be
marked stale. `external` rows SHALL be shown apart from drift. The page SHALL
require `read` of every tenant of the alias, because the comparison covers the
whole tailnet.

#### Scenario: A failed run is marked stale

- **WHEN** the last run failed after an earlier successful run
- **THEN** the drift page shows the earlier report under a notice naming
  the failed run's time and its failure message

#### Scenario: A tenant-scoped reader is refused

- **WHEN** a caller whose `read` grant covers only tenant `acme` opens the drift
  page
- **THEN** the response is 403 and no link to the page is shown to that caller

### Requirement: Show registry history

A history page SHALL list registry change events newest first, with paging and
the same fields as `registry history`, including tenant and space. It SHALL
require `read` of every tenant of the alias.

#### Scenario: History pages through events

- **WHEN** a tailnet has more events than one page holds
- **THEN** the history page shows the newest page first and links to older
  pages

#### Scenario: An event inside a space

- **WHEN** a pool is reserved in space `corp` of tenant `acme`
- **THEN** its event row names `acme` and `corp`

### Requirement: Pages work without scripts or external assets

Pages SHALL be fully usable with JavaScript disabled, SHALL load no third-party
assets, and SHALL send a Content-Security-Policy that forbids scripts and inline
styles and allows styles only from the server itself. They SHALL forbid framing,
content-type sniffing, and caching. The server SHALL NOT list static
directories.

#### Scenario: Security headers are present

- **WHEN** any UI page is fetched, including a 403 page
- **THEN** the response carries a Content-Security-Policy with
  `script-src 'none'`, a header that forbids framing,
  `X-Content-Type-Options: nosniff`, and `Cache-Control: no-store`

#### Scenario: Pages obey their own policy

- **WHEN** a rendered page is parsed
- **THEN** it contains no `style` attribute, `<style>` or `<script>` element, or
  event-handler attribute

#### Scenario: A static directory is requested

- **WHEN** a reader requests `/static/`
- **THEN** the response is 404

### Requirement: Pages are readable on any screen and without color

Every state SHALL be shown as text as well as color. At a width of 320 CSS
pixels, only a table's own container SHALL scroll sideways, not the page. Pages
SHALL follow the visitor's light or dark preference with contrast that meets
WCAG 2.2 AA.

#### Scenario: A state without color

- **WHEN** a page shows a conflict, a stale run, an unreadable tenant, or an
  external pool
- **THEN** the state is a word in the page text

### Requirement: Rendered identities follow server sanitization

UI pages SHALL show real values when server sanitization is off. When it is
`identity` or `strict`, they SHALL replace the same identity values the CLI
replaces at that level, including tenant and space names, and SHALL keep visible
what the CLI keeps visible. Replacement SHALL cover titles, links, and form
values as well as text.

#### Scenario: Sanitized UI hides CIDRs but keeps tickets

- **WHEN** the server runs with `TAILSCALE_SANITIZE=identity`
- **THEN** pool CIDRs, site, tenant, and space names, and owners appear as
  placeholders while tickets, descriptions, and numeric site IDs remain visible

#### Scenario: Links carry no real names

- **WHEN** the server runs with `TAILSCALE_SANITIZE=identity` and a page links
  to the pools of tenant `acme`
- **THEN** neither the page nor the link's URL contains `acme`, and following
  the link shows those pools

### Requirement: Sanitized filters match what is shown

When server sanitization is on, path values, filters, and search SHALL match the
values as rendered, so that a filter cannot confirm a guess of a hidden value.

#### Scenario: A guessed owner matches nothing

- **WHEN** the server runs with `TAILSCALE_SANITIZE=identity` and a reader
  filters by the real name of an existing owner
- **THEN** the page shows no rows, as it does for a name that does not exist

#### Scenario: A placeholder matches

- **WHEN** the reader filters by an owner placeholder shown on the page
- **THEN** that owner's reservations are shown
