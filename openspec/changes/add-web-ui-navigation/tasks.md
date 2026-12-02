# Tasks: Link the web UI's pages to each other

Each section ends with `mise run test ::: lint ::: cross` passing.

## 1. Exact filters and anchors

- [ ] 1.1 Add `cidr` and `address` to `Filter`: `cidr` matches a pool's whole
      CIDR and `address` a Service address, each excluding the other kinds
      (`siteID`, `port`, `pool`, and `service`), and both show in the filter bar
      and in `Any`; verify tests that `cidr` lists one pool and not a contained
      or overlapping one, a site ID, or a UDP port, that `address` lists the
      Service address and not a pool that contains it, that search is
      unchanged, that a sanitized page filters on what it shows, and that the
      existing filter tests pass
- [ ] 1.2 Anchor each tenant and space on the spaces page as `tenant:<name>` and
      `space:<tenant>:<name>`; verify a test that equal space names in two
      tenants have distinct anchors, that every anchor is unique on the page, and
      that an href to a tenant or space is the spaces page with a fragment and no
      query

## 2. The link template

- [ ] 2.1 Add a shared `ref` template and one `link` call per kind of name (tenant,
      space, site, service, owner, ticket, pool key with its tenant and space,
      Service address), chosen by the row's kind and built from rendered values
      only, with underline and focus styling in the stylesheet; verify a
      test that each kind's link address matches the filter the reservations
      page honors, and that the page-policy test (no script, no inline style)
      passes
- [ ] 2.2 Use `ref` on the reservations page for every name in its pool, site ID,
      Service address, and UDP port tables, leaving site ID numbers, ports, and
      devices as text; verify handler tests for the links of each table, that a
      device is not linked, and that equal CIDRs in two spaces, and in the tailnet
      space and a named one, link to their own rows

## 3. The other pages

- [ ] 3.1 Link the pool usage page (root and nested CIDRs, sites, owners, tenant,
      space) and the spaces page (mapped sites, and the owner and ticket of each
      tenant and space, leaving site IDs as text); leave
      the 4via6 label and via prefix as text on the reservations and drift
      pages; verify handler tests for each, including a pool's CIDR and site
      linked beside its text label and via prefix, and that existing links
      there are unchanged
- [ ] 3.2 Link the history and drift pages by the row's kind: pool and Service
      address keys, tenant and space anchors, and sites, services, owners, and
      tickets in targets, leaving site ID, UDP port, site mapping, and source
      keys, devices, and the Live column (routes, host names, service names) as
      text, and the key of a removing event (no after-state) as text; fill in
      `default` and `tailnet` for a blank tenant or space on a pool-key link, and
      `default` for a blank tenant on a space anchor, whose space is the Space
      cell or an address-space event's key, and give every other link its one
      field; verify tests for a pool, a
      Service address, a site ID, a UDP port, a tenant, and a source event, a
      release event, a tenant reserved with no metadata, an address-space event
      under `default` and under a named tenant, a drift row of each kind, that a
      followed site link and Service address link still list their kind, and
      that a tenant or space the spaces page no longer lists links without a
      fragment and still answers 200
- [ ] 3.3 Link the overview's counts to their kinds and its tenants; verify tests
      for each count and for a registry whose kind the grant hides

## 4. Rules and docs

- [ ] 4.1 Show a link only for a kind or page the reader's grant covers, and keep
      every link inside the registry's base address; verify server tests for a
      grant without site IDs, a grant without the whole registry, and a reader
      of one of two registries
- [ ] 4.2 Verify sanitization and reachability together: a test follows every link
      on every page to two pages deep, locally and on a server, with and without
      `TAILSCALE_SANITIZE`, expecting 200 each time, no address outside the
      registry, and no real name in any link
- [ ] 4.3 Describe the links and the two filters in
      `docs/how-to/use-the-web-ui.md`, and check the pages at 320 CSS pixels, in
      light and dark, and by keyboard; verify with browser screenshots recorded in
      the pull request and `mise run lint-md`

## Workflow follow-up

- Archive the change after it merges.
