# Plan overlapping sites

Use this guide when one tailnet carries address space that the tailnet does not
own alone, or when more than one network needs the same ranges. It shows how
to record several sites in one network, two networks that reuse one range,
several tenants on one tailnet, and on-prem space that stays off the tailnet.

Use the [first address plan](../tutorials/first-address-plan.md) tutorial first
if you have not used `tsipam` before. This guide assumes a single tailnet with
the default space.

## The records

Four kinds of record take part:

- A tenant owns spaces. Name one with `tenant reserve`. The default tenant
  holds the `tailnet` space, which is the set of pools routed on the tailnet.
- A space is one network. Its pools may use ranges that another space also uses.
- A site ID is a 4via6 site ID. It is scarce per tailnet, so tenants share one
  range of IDs.
- A map binds one site ID to one site label in one space. An ID maps once in
  the whole registry, and it maps to one space only.

A site ID has two labels. The label on `site-id reserve` (for example
`acme-boston`) belongs to the tailnet. The site label on a pool (for example
`Boston`) belongs to the tenant. `space map --site` binds the ID to a pool label.
An ID reaches only the pools with the label it is bound to.

## Before you begin

Steps 1 to 6 need no Tailscale credentials. They use a new empty directory and
the default registry, `local.ipam.hujson`:

```bash
mkdir ipam-overlap && cd ipam-overlap
unset TAILSCALE_TAILNET
export AGENT_MODE=human
```

Piped output is JSON by default. `AGENT_MODE=human` makes it text, so the
examples below read as text.

## 1. Plan one network with several sites

Create the tenant and reserve the site IDs. Each site ID gets a tailnet label:

```bash
tsipam tenant reserve acme --owner netops
tsipam site-id reserve 3 acme-boston
tsipam site-id reserve 4 acme-chicago
tsipam site-id reserve 20 acme-chicago-2
```

Reserve a space for the network, and map each ID to the site it serves. Pass
`--site` so the map uses the tenant's label, not the tailnet label:

```bash
tsipam space reserve corp --tenant acme
tsipam space map corp 3 --tenant acme --site Boston
tsipam space map corp 4 --tenant acme --site Chicago
```

Reserve one pool for each site. A pool carries routes only when a site ID
mapped to the same label is advertised:

```bash
tsipam subnet reserve 10.1.0.0/16 Boston --tenant acme --space corp
tsipam subnet reserve 10.2.0.0/16 Chicago --tenant acme --space corp
```

Both `--tenant` and `--space` are needed. A named tenant without `--space`
exits 2.

List the spaces, then the pools of one space:

```bash
tsipam space list --tenant acme
tsipam subnet list --tenant acme --space corp
```

`space list` shows each space with its pool count and its mapped IDs. Each
pool in `subnet list` carries a label and a via route for every mapped ID of
its site. The label has the form `4via6:<site-id>:<site>:<cidr>`:

```text
10.1.0.0/16    Boston     4via6:3:Boston:10.1.0.0/16 via=fd7a:115c:a1e0:b1a:0:3:a01:0/112
```

The label is tsipam's own notation. The registry never stores it. The via route
is the IPv6 prefix that a router advertises and that a policy writes. The site
ID is decimal in the label. The route holds the same ID in hexadecimal, in its
sixth group.

## 2. Reuse one range in a second space

Two networks can use `10.1.0.0/16` if they are separate spaces. A site ID
belongs to one space, so the second network needs its own site ID:

```bash
tsipam site-id reserve 5 acme-denver
tsipam space reserve lab --tenant acme
tsipam space map lab 5 --tenant acme --site Denver
tsipam subnet reserve 10.1.0.0/16 Denver --tenant acme --space lab
tsipam subnet list --tenant acme --space lab
```

`10.1.0.0/16` now appears in `corp` and in `lab`. Each one is compared only with
the routes of its own mapped sites.

## 3. Share a tailnet between tenants

A second tenant can use the same space name. Its site IDs still come from the
same pool, so it must take IDs that no tenant uses:

```bash
tsipam tenant reserve globex --owner platform
tsipam site-id reserve 9 globex-boston
tsipam space reserve corp --tenant globex
tsipam space map corp 9 --tenant globex --site Boston
tsipam subnet reserve 10.1.0.0/16 Boston --tenant globex --space corp
```

Now `corp` exists in both `acme` and `globex`, and both hold `10.1.0.0/16`.
Each `corp` is a separate space.

A site ID that another tenant maps is refused:

```bash
tsipam space map corp 3 --tenant globex --site Boston
echo "exit $?"
```

The refusal exits 1 as a collision. Site IDs are shared because 4via6 has
only 16 bits of site ID per tailnet. A tenant cannot keep a private copy.

A named tenant always needs `--space`:

```bash
tsipam subnet reserve 10.9.0.0/24 Boston --tenant globex
echo "exit $?"
```

This exits 2 as invalid input. Only the default tenant has the `tailnet` space.
A named tenant must name one of its own spaces with `--space`, so the command
refuses to guess which one.

List the tenants:

```bash
tsipam tenant list
```

Tenancy separates names, pools, mappings, and failures. It does not restrict
access. Anyone who can open the registry can read every tenant. See
[What tenancy is not](#what-tenancy-is-not).

## 4. Paste a via prefix from a policy

A policy writes a site ID in hexadecimal. The `14` in
`fd7a:115c:a1e0:b1a:0:14:a02:0/112` is site ID 20. Do not convert it by hand.
Paste the prefix and name the site:

```bash
tsipam space map corp fd7a:115c:a1e0:b1a:0:14:a02:0/112 --tenant acme --site Chicago
tsipam space list --tenant acme
```

`space map` reads the prefix, maps site ID 20, and reports the decimal ID `20`.
The prefix must be 4via6. Any other value, such as `2001:db8::/48`, exits 2.

A bare number is always decimal. `space map corp 14` reads site ID 14, not 20.
In this walkthrough 14 is not reserved, so that command exits 2. Use the prefix
when you copy from a policy.

The policy holds no site name, so it cannot tell you which site `14` is. Only
the registry can. Keep the label with the ID when you record it.

## 5. Mark on-prem space external

Some space is not on the tailnet. Record it with `--usage external`:

```bash
tsipam space reserve plant --tenant acme
tsipam subnet reserve 10.50.0.0/16 Plant --tenant acme --space plant --usage external
tsipam subnet list --tenant acme --space plant
```

An external pool is expected to be off the tailnet. In its space it still
blocks allocation, and an overlapping pool for a different site. It does not
count as drift when no route overlaps it. A space with no mapped site has no
routes, so an external pool in it cannot conflict with a route.

## 6. Check the policy offline

`check-policy` reads only the policy file and the registry. It needs no
credentials. Write a policy whose `ipsets` name every pool that a site uses:

```bash
cat > policy-good.hujson <<'POLICY'
{"ipsets": {
  "ipset:boston": ["fd7a:115c:a1e0:b1a:0:3:a01:0/112"],
  "ipset:chicago": ["fd7a:115c:a1e0:b1a:0:4:a02:0/112", "fd7a:115c:a1e0:b1a:0:14:a02:0/112"],
  "ipset:denver": ["fd7a:115c:a1e0:b1a:0:5:a01:0/112"],
  "ipset:globex-boston": ["fd7a:115c:a1e0:b1a:0:9:a01:0/112"]
}}
POLICY
tsipam check-policy policy-good.hujson
echo "exit $?"
```

Each via prefix names its site ID in hexadecimal. The registry decodes it and
matches it to the pool of the bound site in that space. `check-policy` checks
every tenant. The `plant` pool is external, so it does not need a policy entry.

Now write a policy with a mistake. The `ipset:boston` entry carries site ID 4,
which is Chicago, with Boston's range:

```bash
cat > policy-wrong-site.hujson <<'POLICY'
{"ipsets": {
  "ipset:boston": ["fd7a:115c:a1e0:b1a:0:4:a01:0/120"],
  "ipset:chicago": ["fd7a:115c:a1e0:b1a:0:4:a02:0/112", "fd7a:115c:a1e0:b1a:0:14:a02:0/112"],
  "ipset:denver": ["fd7a:115c:a1e0:b1a:0:5:a01:0/112"],
  "ipset:globex-boston": ["fd7a:115c:a1e0:b1a:0:9:a01:0/112"]
}}
POLICY
tsipam check-policy policy-wrong-site.hujson
echo "exit $?"
```

The check exits 1. The authored row `fd7a:115c:a1e0:b1a:0:4:a01:0/120` (the
`10.1.0.0/24` range in its via form) is `authored_but_unreserved`: site ID 4
reaches only Chicago's pool, and that pool does not contain it. The Boston
pool `10.1.0.0/16` is `reserved_but_unreferenced`, because no ipset now reaches
it through site ID 3. The report names both rows.

## 7. Compare with the tailnet (needs live credentials)

Steps 7 and 8 read the live tailnet. They need read access to devices and
Services. Set `TAILSCALE_TAILNET` and `TAILSCALE_API_KEY`, or the OAuth pair,
as in [Adopt tsipam for an existing tailnet](adopt-existing-tailnet.md). Run
these steps in the same directory as steps 1 to 6.

`--tailnet local` names the registry you made above. `TAILSCALE_TAILNET` names
the live source, and it would otherwise become the registry key:

```bash
tsipam plan --tailnet local
tsipam check --tailnet local
echo "exit $?"
```

`plan` exits 0 after a complete comparison. `check` exits 1 when a row is
drift. Both exit 2 when they cannot finish, and then print no report.

Each row has a state. The states that matter here:

| State | Meaning for this plan |
| --- | --- |
| `matched` | The pool contains an advertised route of its mapped site. |
| `reserved_but_unadvertised` | The pool has no route from its mapped site. |
| `unreserved_but_live` | A route from a mapped site is in no pool of that site. |
| `external` | An external pool that no route overlaps, or a pool whose site has no mapped ID in its space. Not drift. |
| `conflict` | An external pool overlaps a route of a site mapped in its space. Drift. |

Wrong-site drift shows as two rows in one space. If site ID 4 advertises
`10.1.0.0/24`, the row in `corp` is `unreserved_but_live` for `10.1.0.0/24`,
because Chicago holds no pool that contains it. The Boston pool is
`reserved_but_unadvertised`. Fix the mapping or the pool, then run `check` again.

A conflict is an external pool that a route of a site mapped in the same space
overlaps. A default route, such as `0.0.0.0/0` from an exit node, does not
conflict with external space. It still counts as `unreserved_but_live` drift.

A `matched` row does not prove which router serves a site. The label says what
you chose to call the site. The comparison only shows that the registry and the
API agree on the route.

## 8. Undo it

Release in this order. A space refuses to go while it holds a pool or a mapping,
a site ID refuses to go while a tenant maps it, and a tenant refuses to go while
it holds a space:

1. Release the pools of each space.
2. Unmap each site ID. Unmapping keeps the pools and the site ID reservation.
3. Release each space.
4. Release each site ID.
5. Release each tenant.

Release and unmap need `--yes`. Without it they exit 2 with
`confirmation_required`. This is the order the offline steps use. First try a
space that still holds pools, which exits 1:

```bash
tsipam space release corp --tenant acme --yes
echo "exit $?"
```

Then undo `globex`:

```bash
tsipam subnet release 10.1.0.0/16 --tenant globex --space corp --yes
tsipam space unmap corp 9 --tenant globex --yes
tsipam space release corp --tenant globex --yes
tsipam site-id release 9 --yes
tsipam tenant release globex --yes
```

Then undo `acme`:

```bash
tsipam subnet release 10.1.0.0/16 --tenant acme --space corp --yes
tsipam subnet release 10.2.0.0/16 --tenant acme --space corp --yes
tsipam subnet release 10.1.0.0/16 --tenant acme --space lab --yes
tsipam subnet release 10.50.0.0/16 --tenant acme --space plant --yes
tsipam space unmap corp 3 --tenant acme --yes
tsipam space unmap corp 4 --tenant acme --yes
tsipam space unmap corp 20 --tenant acme --yes
tsipam space unmap lab 5 --tenant acme --yes
tsipam space release corp --tenant acme --yes
tsipam space release lab --tenant acme --yes
tsipam space release plant --tenant acme --yes
tsipam site-id release 3 --yes
tsipam site-id release 4 --yes
tsipam site-id release 5 --yes
tsipam site-id release 20 --yes
tsipam tenant release acme --yes
```

The first `space release` exits 1 because `corp` still holds pools. That is the
refusal the order is there to avoid.

## What tenancy is not

A tenant separates names, pools, mappings, and failures. A bad entry in one
tenant does not stop commands for another. It is not access control. Anyone who
can open the registry can read every tenant, and a collision names the tenant
that holds the site ID. Do not share a registry with a party that should not see
another tenant's names.

## Related

- [Adopt tsipam for an existing tailnet](adopt-existing-tailnet.md)
- [Gate address space in CI](gate-address-space-in-ci.md)
- [Registry and live state](../explanation/registry-and-live-state.md)
- [Exit codes](../reference/exit-codes.md)
