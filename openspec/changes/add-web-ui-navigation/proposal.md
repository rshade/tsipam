# Proposal: Link the web UI's pages to each other

## Why

The pages show tenants, spaces, sites, service names, owners, tickets, and
addresses as plain text. A reader who sees `hq-vpc` in a pool row has to retype
it into the reservations filter to see everything else for that site. Only the
spaces page links onward (to a tenant and space's reservations and usage), and
the overview links to each registry's pages. The pages read as flat layouts.

## What Changes

- **Cross-links.** Every name a page prints that another page can list becomes
  a link to that page, filtered to it: a tenant or space to the spaces page at
  that tenant or space, a site, service, owner, or ticket to the reservations
  page filtered by it, and a pool's CIDR or a Service address to the
  reservations row for that key. Names no filter can select, such as site IDs,
  UDP ports and devices, and live routes, stay text.
- **Exact filters.** The reservations page gains a `cidr` filter for one pool
  and an `address` filter for one Service address, each listing its own kind
  only. Its search box stays a substring and containment search.
- **Overview counts.** Each count on the overview opens the list it counts.
- **Anchors.** The spaces page marks each tenant and space so a link can land on
  it.
- **No new pages and no new routes.** Pages, filters, and the registry are
  unchanged apart from the two filters. No detail page per reservation is added.

## Capabilities

### New Capabilities

- `web-ui-navigation`: which names the pages link, where each link leads, and
  the rules that keep links from showing a reader more than the page they are on

### Modified Capabilities

None. `server-ui` (in `add-server-observability`) and `local-web-ui` and
`web-ui-editing` (in `add-web-ui-editing`) describe the pages and the server;
this change only adds links to what they render.

## Impact

- Code: `internal/webui` templates, `filter.go`, and `pages.go`; its stylesheet
  for link presentation.
- Docs: `docs/how-to/use-the-web-ui.md` names the links and the two filters.
- No change to the CLI, the API, the registry, `tsipam ui`, or `tsipam serve`.
- Overlap: `add-web-ui-editing` adds forms to the same cells. Both build links
  through the same helper, so whichever lands second adds to a link and does not
  replace it.
