# Design

## Context

`internal/webui` renders six pages from templates in `internal/webui/templates`.
The reservations page already filters by `kind`, `tenant`, `space`, `site`,
`service`, `owner`, `ticket`, and a search `q`, and every filter compares with
the value the page shows, so a sanitized page filters on replacements
(`filter.go`). The spaces page already links each space to its reservations and
usage through the `link` helper (`pages.go`), which builds an address from
escaped parts. The pages serve two hosts: `tsipam ui` (local, one registry, no
grants) and `tsipam serve` (many registries, grants that can hide a kind or a
page: `Section.Hidden` and `Nav.Whole`). See proposal.md for motivation.

Observed: the reservations, pools, history, and drift pages print tenant, space,
site, service, owner, ticket, and address as plain text. The history page has no
filter. A filter matches a pool by site, but a service address has no site, and
a UDP port has no owner or ticket, so a link's filter reaches only the kinds that
carry its field.

## Goals / Non-Goals

**Goals:**

- A reader follows any name or key a page prints to the page that lists it.
- A link cannot show more than the page it sits on: same registry, same grant,
  same sanitization.

**Non-Goals:**

- A detail page per reservation. The owner's wording was "links to the objects on
  other pages", which this change reads as links between the lists that exist.
  A detail page is a separate change if wanted.
- A filter on the history page, or on the pool usage page beyond tenant and
  space.
- Links from live-tailnet data (drift's observed routes, host names, and service names), from
  site mappings' labels and via prefixes, or to the CLI.

## Decisions

### D1. Links are filtered list addresses, built from displayed values

Each link is `link(base, page, pairs...)`, the helper the spaces page already
uses, called from one shared template, `ref`, per kind of name. The kind comes
from the row, not the column: the drift page's Registry cell is a site for a
pool and a service name for a Service address, and a history event's target is
a site, a service, a device, or a source type by the event's kind. Values come from
the row as rendered, never from the registry's raw fields. The one addition is
the labels for an unnamed tenant and space: the reservations page shows them as
`default` and `tailnet`, the history and drift rows leave them blank, and an
empty filter value is a wildcard, so a pool-key link fills in a blank scope
field with its label before it is built, as does a tenant or space anchor, whose
tenant is `default` when the cell is blank and whose space name is the Space cell,
or the key of an address-space event. Without it a link from the tailnet space's
pool would match the same CIDR in every space. Only those two carry a scope: any
on a site, service, owner, ticket, or Service address link would make the filter
refuse the kinds that belong to no space. so a sanitized page
links to replacements and the page it opens filters on the same replacements.
No new route exists, so authorization, the Host check, and the grants that guard
each page apply unchanged.

*Alternative:* a route per object (`/ui/{tailnet}/sites/{site}`). It would add
pages, grant checks, and a second place where sanitization must hold. It stays a
later option.

### D2. Exact `cidr` and `address` filters, each for its own kind

The search box matches by substring and by containment, so linking a CIDR to
`q=10.0.1.0/24` would also list pools that contain it, and `q=10.0.0.1` would
list every pool holding the address. `cidr` compares a pool's whole CIDR and
`address` a Service address, and each makes the other kinds refuse the row, as
`service` already does for sites: site IDs and UDP ports reject both, pools
reject `address`, Service addresses reject `cidr`. They join the filter bar so
an active one can be seen and cleared, and sanitized pages compare with what
they show, as the other filters do.

A pool link also carries the tenant and space when the registry has a named
tenant or space, because `reservations` lists the pools of every space and the
same CIDR can be reserved in several. The existing `tenant` and `space` filters
select it.

### D3. Tenants and spaces link to the spaces page, with anchors

The spaces page is where a tenant and space are described, and it already links
on to their reservations and usage. A link to it has no query: `ref` adds the
fragment itself, because `link` writes a query only, and the page's `tenant`
query narrows the page to one tenant and refuses an unlisted one with a 403. An anchor is `tenant:<name>` or
`space:<tenant>:<name>`, so equal space names in two tenants stay apart. Names
use letters, digits, `.`, `_`, and `-` (`scopeName` in `internal/registry`), so
`:` cannot appear in one and two different pairs never give the same anchor. A
tenant or space the page does not list gets the address without a fragment.

### D4. A link follows the page's own visibility rules

A template shows a link only when `Section.Hidden` is false for the target's kind
and, for drift and history, `Nav.Whole` is set: the rules that already hide a
count or a nav entry. Links stay inside `Nav.Base`, so none can name another
registry.

### D5. History and drift link a key by its kind, and only while it exists

A history event's kind chooses the key's link: a subnet pool by CIDR, a Service
address by address, a tenant or address space by anchor. Site IDs, UDP ports,
site mappings, and sources have no destination, so their keys stay text. An
event with no after-state (the cell the page fills with "none") removed the key,
so a linkable key becomes text there. A reserve whose after-state is present but
holds no fields, as a tenant with no metadata is, did not. Other events link the
key, and a later event may have removed it since; the page it opens then reports
no match, as any empty filter does. A drift row's key links by its kind in the
same way: a site ID's key stays text.

### D6. Presentation

A link is underlined, keeps the page's text, and takes the focus ring the nav
links have. The pages stay free of script and inline style, which the page-policy
test checks.

## Risks / Trade-offs

- [Pages get larger: the history page can hold hundreds of rows with several
  links each] → Links add attribute text only, and the history page is already
  capped to its newest events.
- [A reader can mistake a filter link for an object page] → The filter bar shows
  every active filter with a Clear link, so the result is labeled as a filter.
- [Dead ends] → D5 covers removed keys; a filter that matches nothing says so.
- [Equal names across tenants] → The tenant and space anchors include the tenant,
  and the reservations filters for them already take both.
- [Merge overlap with `add-web-ui-editing`, which puts forms in the same cells]
  → Both go through `ref`; the second change adds to it.

## Migration Plan

Additive. Addresses of existing pages and filters stay valid; bookmarks and
shared links keep working. Rollback is a revert.

## Open Questions

None.
