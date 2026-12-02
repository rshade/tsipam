# Registry format

This is the format of the default `file://` backend. See
[Registry backends](registry-backends.md) for the SQLite one and how to choose.

The registry is one HuJSON file per tailnet routing key, named
`<tailnet>.ipam.hujson` in `--registry-dir` (default `.`). The key resolves
from `--tailnet`, then `TAILSCALE_TAILNET`, then `local`. It may be an alias
such as `production` rather than the live tailnet name.

## Shape

```hujson
{
  // 4via6 site IDs
  "siteIDs": {
    "1": "hq-vpc",
    "2": {
      "site": "branch-office",
      "owner": "platform-team",
      "ticket": "OPS-1234",
      "reservedAt": "2026-01-15T09:00:00Z",
    },
  },

  // Subnet CIDR pools
  "subnetPools": {
    "10.20.0.0/16": "hq-vpc",
    "2001:db8:20::/48": "branch-office",
  },

  // Per-service IPv4 host reservations
  "serviceAddresses": {
    "100.100.100.8": "svc:dashboard",
  },

  // Per-device UDP listen ports, grouped by site
  "udpPorts": {
    "branch-office": {
      "41642": "branch-fw01",
    },
  },

  // Tenants, their address spaces, and the site IDs that reach each site
  "tenants": {
    "acme": {
      "owner": "netops",
      "addressSpaces": {
        "corp": {
          "sites": {"3": "Boston", "4": "Chicago"},
          "subnetPools": {
            "10.1.0.0/16": "Boston",
            "10.2.0.0/16": {"site": "Chicago", "usage": "external"},
          },
        },
      },
    },
  },
}
```

All five top-level maps are optional; `{}` is a valid, empty registry. Unknown
top-level keys are preserved untouched so the format can grow. A key that is
a near-miss spelling of a known one (`siteids`) or duplicated is rejected.

## Entry shapes

Site-ID, subnet-pool, and service-address entries are either a bare string
naming the target, or an object carrying the target under `site` (site IDs,
subnet pools) or `service` (service addresses) plus any of `owner`,
`description`, `ticket`, and `reservedAt`. `reserve` writes the bare form
unless a metadata flag is given, and the two forms coexist in one map.

UDP-port leaves are always bare device strings.

A subnet pool may also carry `usage`. `external` means that no tailnet route may
use the pool. A pool without `usage` is routed.

> Upgrade every writer before you use `usage`. A `tsipam` that does not know the
> field drops it when it rewrites that pool, and the pool becomes drift in `check`.
> It still blocks overlaps.

## Tenants and address spaces

`subnetPools` at the top level is the address space `tailnet` of the tenant
`default`. Every other space sits under `tenants`, and those of the default tenant
under `tenants.default`.

| Level | Members |
| --- | --- |
| Tenant | `addressSpaces`, and any of `owner`, `description`, `ticket`, and `reservedAt` |
| Space | `sites`, `subnetPools`, `sources`, and the same metadata |
| `sites` | Site ID to the site its routes serve |
| `subnetPools` | As at the top level; overlaps count only inside one space |
| `sources` | Source name to `{"type": ..., "settings": {...}}`, a read-only live source |

A name is 1 to 63 ASCII letters, digits, `.`, `_`, or `-`, starting with a letter or
digit. Two names in one place may not differ only in case. `tailnet` is reserved as
a space name.

A source name follows the space-name grammar and is unique within its space. Its
`type` names a plugin, such as `aws-vpc`, and `settings` holds string values that
the plugin's settings allow; no credential is ever stored. A declaration that
`source add` would refuse makes its tenant invalid for every command that reads
it, and the error never holds a setting value:

```hujson
"prod": {
  "sources": {
    "use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}},
  },
},
```

A site ID may be mapped once in the file. Mapping one twice makes every tenant that
maps it invalid.

A `tsipam` that does not know `tenants` ignores the map and preserves it. Unknown
members of a tenant or space are preserved too.

`reservedAt` is RFC 3339 in UTC. It is stamped automatically the first time
`owner`, `description`, or `ticket` is set on an entry that has none, and
`--reserved-at` overrides it.

## Keys and validation

| Map | Key | Canonical form | Refused |
| --- | --- | --- | --- |
| `siteIDs` | site ID | decimal `0`–`65535`; `"01"` and `"1"` are the same key | duplicates after canonicalization; empty or `null` targets |
| `subnetPools` | CIDR | network address with prefix length; IPv4 or IPv6 | host bits set; overlap with a pool held by a different site; duplicates |
| `serviceAddresses` | IPv4 host | bare address; `/32` input is accepted and stripped | wider prefixes; IPv6; duplicates |
| `udpPorts` | site, then port | decimal `1024`–`65535` under a site label | duplicates within a site; non-string device |

Leading-zero site IDs are always decimal, never octal: `"017"` is 17.

Service targets are canonicalized with one `svc:` prefix; `dashboard` and
`svc:dashboard` are the same identity.

The same port may appear under different sites: uniqueness is scoped to the
site, which models one firewall boundary.

Validation is scoped per map. A malformed `udpPorts` object blocks port
commands but not site-ID, subnet, or service commands, and vice versa. Inside
`tenants` it is scoped per tenant: an invalid pool of one tenant does not block
another. Names that cannot be told apart block every tenant. A release inside a
named space never repairs a malformed map.

## Writes

Every reserve and release rewrites the whole file through
`github.com/rshade/tsacl/pkg/policycore/hujsonedit`: tab indentation, trailing
commas on expanded objects.
Comments are preserved, except that a comment directly above a released entry
is removed with that entry, which is standard HuJSON behavior. A registry made
only of bare-string entries round-trips byte for byte.

## Updating an entry

An update changes an entry that is already reserved, and never creates one. It
sets owner, description, ticket, or `reservedAt`, clears any of them, and keeps
every other field. A site ID can move to another site, a Service address to
another service, and a UDP port to another device. An update that gives an
entry its first owner, description, or ticket also stamps `reservedAt` with the
current UTC time, unless it supplies or clears one; it never overwrites or
removes a stored `reservedAt` otherwise.

- A site ID that a space maps keeps its site until the mapping is removed. Its
  metadata can still change.
- A subnet pool keeps its site and its ticket, because `subnet allocate --ticket`
  finds a pool by both. Its owner, description, `reservedAt`, and `usage` can
  change. To move a pool, release it and reserve it again; a retry of the
  original `subnet allocate --ticket` for the old site then reserves a second
  block, and a new `subnet reserve` keeps a ticket only when it is given one.
- A tenant and a space update their metadata only, never what they contain. The
  implicit `default` tenant and the `tailnet` space cannot be updated.

An update rewrites the entry it names, as a repeat `reserve` that adds metadata
does. A comment inside that entry is dropped, and a comment above its key stays.
An entry left with no metadata returns to a bare string. An update that changes
nothing writes nothing, and in a SQLite registry an update that changes an
entry is recorded as one `reserve` event with its values before and after.

The service API also lets a caller refuse to write over a change it has not
seen. An update, release, unmap, or source removal can carry the fingerprint of
the entry the caller read, and a write whose stored entry has a different
fingerprint fails with `stale` and changes nothing. The commands send none. The
fingerprint is a digest of the entry's kind, scope, key, assignment, usage,
source settings, and metadata, and is checked in the write's own transaction.

Writes take a lock file beside the registry for their duration, so two
concurrent reserves against one file serialize rather than clobber each other.

Reserve creates the file when it is absent. List, release, `plan`, `check`,
`check-policy`, `calc aggregate --from-registry`, and `calc next-free` require
it to exist.

## Exporting

`tsipam registry export` writes a registry's reservations as a document in this
format, from any backend. It is canonical, not a copy of the file: canonical
keys, entries in the order the list commands sort them, site names without
surrounding whitespace, bare strings for entries without metadata, no comments,
and no empty maps. The same reservations always export to the same bytes, and
the document is exactly the file `registry import` writes into an empty file
registry. See
[Export and import a registry](../how-to/export-and-import-a-registry.md).

## Version control

Commit the registry next to the policy file it describes. The file is
deterministic for a given set of reservations, so diffs read as a list of
allocation changes, and `check-policy` in CI keeps the two files honest with
each other.
