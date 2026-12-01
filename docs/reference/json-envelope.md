# JSON envelope

A successful command in JSON mode writes one minified JSON line to stdout;
diagnostics stay on stderr. Field names and meanings are a compatibility
surface, and `schema_version` changes before any breaking change to them.

## Choosing the format

The first of these that is set decides:

1. `--format human` or `--format json`
2. `AGENT_MODE`: `1`, `true`, `yes`, `on`, `json`, `agent`, or `machine` for
   JSON; `0`, `false`, `no`, `off`, `human`, or `text` for human text
3. Where stdout goes: human text on a terminal, JSON anywhere else

A script that reads human output from a pipe or `$(...)` therefore needs
`--format human`, or `AGENT_MODE=human` for the whole script.

## The document

The examples on this page are spread out for reading.

```json
{
  "data": {
    "schema_version": "2",
    "tool": "tsipam",
    "command": "subnet reserve",
    "status": "ok",
    "message": "reserved subnet CIDR 10.20.0.0/24 for \"hq-vpc\"",
    "tailnet": "production",
    "changed": true,
    "cidr": "10.20.0.0/24",
    "site": "hq-vpc"
  },
  "meta": {
    "trace_id": "0af7651916cd43dd8448eb211c80319c",
    "span_id": "b7ad6b7169203331",
    "idempotency_key": "00000000-0000-4000-8000-000000000000"
  }
}
```

`data` holds the command's result. `meta` holds the run:

| `meta` field | Contents |
| --- | --- |
| `trace_id`, `span_id` | The run's W3C trace and span IDs. `TRACEPARENT`, when valid, supplies the trace ID. |
| `idempotency_key` | The `--idempotency-key` value, or a fresh key. It is echoed, never stored. |
| `dry_run` | `true` for a `--dry-run` rehearsal; absent otherwise. |

The three `meta` IDs differ on every run. `data.reserved_at` also does on the
commands that can stamp it: `subnet allocate`, and `site-id`, `subnet`,
`service`, `tenant`, and `space` `reserve`. `tsipam __schema` lists these per command as
`non_deterministic_fields`; mask them to compare two runs.

## Common fields of `data`

| Field | Values |
| --- | --- |
| `schema_version` | `"2"` |
| `tool` | `"tsipam"` |
| `command` | The subcommand path, for example `"site-id list"` or `"check-policy"` |
| `status` | `"ok"`; `"no_changes"` for a reserve or release that changed nothing; `"drift"` for a check that found drift |
| `message` | Human summary of the result |
| `tailnet` | The registry alias for registry commands, the live tailnet for `devices list` |
| `tenant`, `space` | The named tenant and space a result is about. Absent for the default tenant and its `tailnet` space, so an existing command's output does not change. |

Failures write one error object to stderr and nothing to stdout, except that
`check` and `check-policy` write their report before failing on drift, and `ui`
writes its address once it is listening, so a later failure leaves that result
there; see [Exit codes](exit-codes.md).

`-schema`, `__schema`, `--version`, `--help`, and `completion` keep their own
output forms and are never wrapped.

## Payload by command

Every field below is inside `data`.

| Command | Field | Contents |
| --- | --- | --- |
| `ui` | `url` | the address that opens the pages, written once the listener is up; it holds the run's secret and is not sanitized |
| `site-id reserve`, `site-id release` | `changed`, `id`, `site` | `changed` is a boolean; reserve also echoes `owner`, `description`, `ticket`, `reserved_at` when present |
| `subnet reserve`, `subnet release` | `changed`, `cidr`, `site` | plus metadata fields on reserve |
| `subnet allocate` | `changed`, `cidr`, `site` | plus metadata fields; `changed` is `false` on a `--ticket` replay; an exhausted pool exits 2 with no document |
| `service reserve`, `service release` | `changed`, `address`, `service` | plus metadata fields on reserve |
| `port reserve`, `port release` | `changed`, `port`, `site`, `device` | `port` is a decimal string; release omits `device` |
| `site-id list` | `site_ids` | array of `{id, site, owner?, description?, ticket?, reserved_at?}` |
| `tenant reserve`, `tenant release` | `changed`, `tenant` | `tenant` is the name; reserve also echoes the metadata fields |
| `tenant list` | `tenants` | array of `{name, space_count, …metadata}`; the default tenant is always first |
| `space reserve`, `space release` | `changed`, `space`, `tenant` | `tenant` is absent for the default tenant; reserve also echoes the metadata fields |
| `space list` | `spaces` | array of `{tenant?, name, pool_count, mappings, …metadata}`; `mappings` is always an array of `{site_id, site, pool_count}`, empty when nothing is mapped |
| `space map`, `space unmap` | `changed`, `id`, `site`, `space`, `tenant` | `id` is the decimal site ID, whatever form was passed; `site` is the site the ID is bound to, on `map` only |
| `subnet list` | `subnet_pools` | array of `{cidr, site, usage?, mappings?, …metadata}`; `usage` is present only when `external`, `mappings` only for a pool whose site a space maps |
| `service list` | `service_addresses` | array of `{address, service, …metadata}` |
| `port list` | `udp_ports` | array of `{site, port, device}` |
| `devices list` | `devices` | array of `{name, addresses, advertised_routes, enabled_routes, tags, user, os, hostname, authorized, ephemeral}` |
| `calc info` | `block_info` | `{prefix, network, broadcast?, first_usable, last_usable, usable_hosts}` |
| `calc split` | `subnets` | array of CIDR strings |
| `calc aggregate` | `supernets` | array of CIDR strings, IPv4 before IPv6 |
| `calc next-free` | `free_blocks` | array of CIDR strings; an exhausted pool exits 2 with no document. `tenant` and `space` are present when named. |
| `calc aggregate --from-registry` | `supernets` | as above; `tenant` and `space` are present when named |
| `plan`, `check` | `comparison` | see below |
| `check-policy` | `policy_comparison` | see below |
| `registry history` | `events` | see below |
| `registry export` | `document`, `counts` | `document` is the registry document as one string, absent with `--output`, which writes it to the file instead; `counts` holds `site_ids`, `tenants`, `address_spaces`, `site_mappings`, `sources`, `subnet_pools`, `service_addresses`, and `udp_ports` |
| `registry import` | `changed`, `import` | see below |
| `source list` | `sources` | each with `tenant` (named tenants only), `space`, `name`, `type`, and `settings`; `[]` when none |
| `source add`, `source remove` | `source` | the declaration; `remove` carries `tenant`, `space`, and `name` only |

Empty lists are always `[]`, never `null`. Optional metadata fields are
omitted rather than emitted as empty strings.

`block_info.usable_hosts` is a decimal **string**, never a JSON number, so
IPv6 counts survive parsers that store numbers as doubles. Use
`jq -r '.data.block_info.usable_hosts | tonumber'` where a number is required.

## `data.comparison`

```json
{
  "live_tailnet": "example.ts.net",
  "drift_count": 1,
  "entries": [
    {
      "kind": "subnet_pool",
      "state": "reserved_but_unadvertised",
      "key": "10.20.0.0/16",
      "expected": "branch-office",
      "observed": [],
      "routes": []
    }
  ],
  "excluded": ["udp_port"]
}
```

- `kind`: `site_id`, `subnet_pool`, or `service_address`.
- `state`: `matched`, `reserved_but_unadvertised`, `unreserved_but_live`,
  `conflict`, or `external`.
- `key`: the site ID, CIDR, or address.
- `expected`: the registry's label; omitted for `unreserved_but_live`.
- `observed`: device or service identities providing evidence, sorted and
  deduplicated.
- `routes`: the advertised routes behind the evidence.
- `tenant`, `space`: present on a row in a named tenant or space; absent otherwise.
- `mappings`: present when a 4via6 route is part of the evidence, including a
  conflict. Each entry is a
  4via6 label, such as `4via6:3:Boston:10.0.0.0/24`, with its site ID, site,
  CIDR, and route.
- `origin`: `sources` on a row compared with a space's live sources; absent on a
  row compared with the tailnet. The `observed` values of such a row are
  `<source>/<resource>`, such as `use1/vpc-0a1b2c3d`, and its `routes` are `[]`.
- `drift_count`: rows whose state is neither `matched` nor `external`.
- `excluded`: what was not compared, sorted: always `udp_port`, which the API
  cannot observe, and with `--only`, `tailnet` or `sources:<space>` (a space of a
  named tenant as `sources:<tenant>/<space>`) for each origin left out.

`external` is a pool planned off the tailnet that no live route overlaps, or one
that no mapped site ID reaches. It is not drift. A pool with usage `external` that a live route overlaps is
`conflict`.

Entries sort by kind, then tenant and space (the default first, then by name),
then numeric ID or network address and prefix length, then origin (the tailnet
first, then sources).

## `data.policy_comparison`

```json
{
  "drift_count": 1,
  "authored": [
    { "ipset": "ipset:hq", "cidr": "10.20.0.0/25", "state": "matched", "pools": ["10.20.0.0/24"] },
    { "ipset": "ipset:lab", "cidr": "172.16.0.0/12", "state": "authored_but_unreserved", "pools": [] }
  ],
  "reserved": [
    { "cidr": "10.20.0.0/24", "site": "hq-vpc", "state": "matched", "ipsets": ["ipset:hq"] }
  ]
}
```

- `authored` rows carry `ipset`, `cidr`, `state` (`matched` or
  `authored_but_unreserved`), and the containing `pools`.
- `reserved` rows carry `cidr`, `site`, `state` (`matched` or
  `reserved_but_unreferenced`), and the referencing `ipsets`.
- `drift_count` counts unmatched rows across both arrays.
- A pool that no authored CIDR can reach, including a pool of an `external` usage,
  has state `external` and adds nothing to `drift_count`.
- A row in a named space carries `space`, and a row of a named tenant carries
  `tenant`. A row whose match rests on a 4via6 prefix carries `mappings`, as in
  `data.comparison`.

Authored rows sort by ipset name, then network address and prefix length;
reserved rows by network address and prefix length.

## `events`

```json
[
  {
    "at": "2026-03-01T12:00:00Z",
    "action": "reserve",
    "kind": "subnet_pool",
    "key": "10.20.0.0/24",
    "before": { "target": "hq-vpc", "ticket": "OPS-1", "reserved_at": "2026-02-01T09:00:00Z" },
    "after": { "target": "hq-vpc", "ticket": "OPS-2", "reserved_at": "2026-02-01T09:00:00Z" },
    "actor": null
  }
]
```

- `at`: when the change was made, RFC 3339 in UTC.
- `action`: `reserve`, `allocate`, `release`, `import`, `map`, or `unmap`.
- `kind`: `site_id`, `subnet_pool`, `service_address`, `udp_port`, `tenant`,
  `address_space`, `site_mapping`, or `source`.
- `key`: the canonical key. `site` is present for `udp_port` only, whose keys are
  scoped to a site. A tenant or space is keyed by its name, with no target. A
  `site_mapping` is keyed by its site ID, and its target is the bound site. A
  `source` is keyed by its name; its target is its type, and its value carries
  its `settings`. `source add` records `reserve` and `source remove` `release`.
- `before`, `after`: the stored value, or `null` when the key was not reserved.
  `target` is the site, service, device, or bound site; metadata fields are as in
  the lists. A `subnet_pool` value also carries `usage` when it is `external`.
- `space`, `tenant`: present on an event inside a named space or tenant; absent
  otherwise.
- `actor`: the authenticated caller, or `null` for a local command.

A `map` event of a site ID has an empty `before` and the site in `after.target`:

```json
{
  "at": "2026-03-01T12:05:00Z",
  "action": "map",
  "kind": "site_mapping",
  "key": "3",
  "space": "corp",
  "tenant": "acme",
  "before": null,
  "after": { "target": "Boston" },
  "actor": null
}
```

Events are newest first.

## `data.import`

```json
{
  "mode": "merge",
  "planned": false,
  "changed": 1,
  "counts": [
    { "kind": "site_id", "add": 1, "unchanged": 1, "update": 0, "conflict": 0 }
  ],
  "entries": [
    { "kind": "site_id", "key": "1", "target": "hq", "action": "unchanged", "existing": "hq" },
    { "kind": "site_id", "key": "2", "target": "branch", "action": "add" }
  ],
  "dropped": { "comments": true, "raw_keys": [], "unknown_keys": [] }
}
```

- `mode`: `empty` when the registry had to hold no reservation, `merge` with
  `--merge`.
- `planned`: `true` for `--plan` and `--dry-run`, which write nothing. A plan
  reports what the import would do: `status` is `ok` and `changed` is `true`
  when it would write, as every dry run reports.
- `changed`: entries added or updated, or that a plan would add or update.
- `counts`: one row per kind, in the order an import plans them: `site_id`,
  `tenant`, `address_space`, `source`, `site_mapping`, `subnet_pool`,
  `service_address`, `udp_port`.
- `entries`: every source entry in that order. `action` is `add`,
  `unchanged`, `update` (metadata merged), or `conflict`. `site` is present for
  `udp_port` rows, `tenant` and `space` for rows inside a named tenant, and
  `settings` for `source` rows, whose `key` is the source name and `target` its
  type. `existing` is what the registry holds that the entry was compared with,
  and `reason` says why a conflict is one.
- `dropped`: what the source held that the import does not carry over:
  whether it had `comments`, each key spelled other than canonically as
  `{kind, raw, canonical}`, and the top-level `unknown_keys`.
- `refusal`: present when a plan would be refused: `non_empty_target`,
  `conflict`, or `unknown_keys`. The report is on stdout, and the command then
  exits `1` with `error_code` `import_refused`.

## Under sanitization

With `--sanitize identity`, identity-bearing values in the payload are
replaced by placeholders and `tailnet` is redacted. Tenant and space names are
replaced too, except the default tenant's name, which stays `default`. Numeric
site IDs, ports, states, counts, and field names are unchanged, so a consumer
can still parse and classify a redacted document. A 4via6 label keeps its
`4via6:<site-id>:` prefix. See
[Redact output for sharing](../how-to/redact-output-for-sharing.md).

## Migrating from version 1

| Version 1 | Version 2 |
| --- | --- |
| `.cidr`, `.site_ids`, `.comparison`, … | `.data.cidr`, `.data.site_ids`, `.data.comparison`, … |
| Indented over several lines | One minified line |
| Human text unless `--format json` | Human text on a terminal, JSON otherwise |
| `tsipam: <message>` on stderr | One [error object](exit-codes.md) on stderr |
