# Authorization Specification Delta

## Purpose

Decide who may read and change which reservations on a tsipam server, using
tailnet identity and tailnet policy grants instead of a separate login or
token system.

## ADDED Requirements

### Requirement: Identify callers by tailnet identity

The server SHALL identify the caller of each request from the connection's
tailnet source address, as a user (login name) or a tagged node (node name
and tags), using a lookup scoped to the server's Service. It SHALL resolve
identity and capabilities again for every request and SHALL NOT reuse a
previous request's result. It SHALL NOT trust identity carried in HTTP
request headers or bodies. A request whose caller cannot be resolved SHALL
be denied.

#### Scenario: A tagged CI node is identified

- **WHEN** a node tagged `tag:ci` with no user calls the server
- **THEN** the server identifies the caller as that node and its tags

#### Scenario: A spoofed header is ignored

- **WHEN** a request carries a `Tailscale-User-Login` header naming a
  different user
- **THEN** authorization uses the connection's resolved identity, not the
  header

#### Scenario: A revoked grant applies on the next request

- **WHEN** a caller holding `{"actions": ["reserve"]}` keeps one HTTP
  connection open, the grant is removed from the tailnet policy, and the
  caller sends another reserve on the same connection after the policy
  change reaches the server's node
- **THEN** that reserve is denied and nothing is written

### Requirement: Capability grants authorize actions

The server SHALL authorize from the values of the peer capability named by
`--capability` (default `github.com/rshade/tsipam/cap/ipam`) granted to the
caller for the Service. Each value is an object with `actions` (required:
`read`, `reserve`, `release`, `allocate`, `admin`) and optional `tailnets`,
`tenants`, `sites`, and `services` glob lists. Values are combined as a union.

#### Scenario: A grant to the Service is honored

- **WHEN** the only app grant naming the capability has
  `dst: ["svc:tsipam"]` and value `{"actions": ["read"]}`, and its source
  runs `subnet list`
- **THEN** the list succeeds

#### Scenario: A grant allows listing

- **WHEN** the policy grants `autogroup:member` the capability value
  `{"actions": ["read"]}` on `svc:tsipam` and a member runs `subnet list`
- **THEN** the list succeeds

#### Scenario: Two grants combine

- **WHEN** a caller holds `{"actions": ["read"]}` from one grant and
  `{"actions": ["reserve"], "sites": ["lab-*"]}` from another
- **THEN** the caller may list everything and reserve for site `lab-east`

### Requirement: Deny by default

A request SHALL be denied unless at least one capability value grants its
action and matches every scope that applies to it. `admin` SHALL grant
every action. A value that does not parse SHALL grant nothing, SHALL NOT
prevent the caller's other values from granting, and SHALL be logged with
the capability name but without the caller's identity.

#### Scenario: No grant means no access

- **WHEN** a caller with no tsipam capability runs `site-id list`
- **THEN** the client exits 2 with empty stdout and stderr reports that
  access was denied

#### Scenario: A malformed value grants nothing

- **WHEN** a caller's only value is `{"actions": "read"}` (a string, not a
  list)
- **THEN** every request from that caller is denied

#### Scenario: A malformed value does not cancel a valid one

- **WHEN** a caller holds `{"actions": "read"}` from one grant and
  `{"actions": ["read"]}` from another, and runs `subnet list`
- **THEN** the list succeeds

### Requirement: Method actions and scopes

Each method SHALL require one action: lists, history, identity values, live
routes, `plan`, `check`, and `check-policy` need `read`; reserves need
`reserve`; releases need `release`; allocations need `allocate`. `tailnets`
SHALL match the registry alias. `sites` SHALL match the site a site-ID,
subnet-pool, or UDP-port change affects; `services` SHALL match the
service a service-address change affects.

#### Scenario: Site scope limits reserves

- **WHEN** a caller holds `{"actions": ["reserve"], "sites": ["preview-*"]}`
  and runs `subnet reserve 10.50.0.0/24 hq`
- **THEN** the request is denied and nothing is written

#### Scenario: Alias scope limits every action

- **WHEN** a caller holds `{"actions": ["read"], "tailnets": ["staging"]}`
  and lists with `--tailnet production`
- **THEN** the request is denied

### Requirement: Tenant and space methods have actions

Tenant and space lists SHALL need `read`. Tenant and space reserves, and site
mappings, SHALL need `reserve`. Tenant and space releases, and unmappings, SHALL
need `release`.

#### Scenario: A space map needs reserve

- **WHEN** a caller holds `{"actions": ["read"], "tenants": ["acme"]}` and runs
  `space map corp 3 --tenant acme`
- **THEN** the request is denied and the registry is unchanged

### Requirement: Source methods have actions

`source list` and the reading of a space's sources (by `plan`, `check`,
`subnet allocate`, or `calc next-free`) SHALL need `read`. `source add` and
`source remove` SHALL need `admin`, because a declaration chooses which account
and region the server reads with its own credentials.

#### Scenario: Declaring a source needs admin

- **WHEN** a caller holds `{"actions": ["reserve", "release"], "tenants": ["acme"]}`
  and runs `source add prod use1 --tenant acme --type aws-vpc --set region=us-east-1`
- **THEN** the request is denied and the registry is unchanged

#### Scenario: A reader lists sources

- **WHEN** a caller holds `{"actions": ["read"], "tenants": ["acme"]}` and runs
  `source list --tenant acme`
- **THEN** it lists `acme`'s sources

### Requirement: Tenant scope limits named tenants

`tenants` SHALL match the tenant that a request names, with `default` for the
default tenant. It SHALL apply to every method that names a tenant or a space, and
to every whole-registry read, which needs the scope of each tenant it reads.

#### Scenario: Tenant scope limits reads

- **WHEN** a caller holds `{"actions": ["read"], "tenants": ["acme"]}` and runs
  `space list --tenant globex`
- **THEN** the request is denied before the registry is read

#### Scenario: A tenant list shows only permitted tenants

- **WHEN** a caller holds `{"actions": ["read"], "tenants": ["acme"]}` and runs
  `tenant list`
- **THEN** the result holds `acme` alone, with no other tenant and no count of them

#### Scenario: The default tenant needs its own name

- **WHEN** a caller holds `{"actions": ["read"], "tenants": ["acme"]}` and runs
  `subnet list` without `--tenant`
- **THEN** the request is denied, because the default tenant is `default`

#### Scenario: A whole-registry read needs every tenant

- **WHEN** a caller holds `{"actions": ["read"], "tenants": ["acme"]}` and runs
  `plan` against a registry that also holds `globex`
- **THEN** the request is denied and no comparison is returned

### Requirement: Releases are authorized against the stored reservation

A release SHALL be authorized against the site or service of the
reservation as stored at the moment it is removed, checked inside the same
transaction as the removal. Releasing a key that is not reserved SHALL need
only the `release` action and the matching alias scope.

#### Scenario: A scoped caller cannot release another site's pool

- **WHEN** `10.20.0.0/16` is reserved for `hq` and a caller holding
  `{"actions": ["release"], "sites": ["lab-*"]}` releases it
- **THEN** the request is denied and the reservation remains

### Requirement: Mutating actions imply read

`reserve`, `release`, and `allocate` SHALL each also grant `read` within the
same `tailnets` and `tenants` scopes, because their collision, replay, and no-op
results already reveal stored reservations. `sites` and `services` scopes SHALL NOT
narrow that implied `read`.

#### Scenario: An allocate-only CI caller can list

- **WHEN** a caller holds only `{"actions": ["allocate"], "sites": ["preview-*"]}`
  and runs `subnet list`
- **THEN** the list succeeds and includes pools of every site

#### Scenario: An implied read stops at its tenant

- **WHEN** a caller holds only `{"actions": ["allocate"], "tenants": ["acme"]}` and
  runs `subnet list --tenant globex --space corp`
- **THEN** the request is denied and no pool of `globex` is returned

### Requirement: Denied requests change nothing and reveal nothing

A denied request SHALL return the API error `forbidden` and SHALL NOT
modify the registry. A caller holding no action on the registry alias, or no
`tenants` match for the tenant the request names, SHALL be denied before the
registry is read, so the response is the same whether or not the requested key,
tenant, or space exists. The message SHALL name only the missing action and the
scope kind, not the caller or the stored reservation.

#### Scenario: Denial does not disclose state

- **WHEN** a caller with no tsipam action on alias `production` releases a
  site ID there
- **THEN** the error is identical whether or not that site ID is reserved

#### Scenario: Denial does not disclose a tenant

- **WHEN** a caller scoped only to `globex` runs `space reserve corp --tenant acme`
  and `acme` does not exist, and again when it does
- **THEN** both errors are identical

### Requirement: Collisions withhold other tenants' names

A refusal or collision that names a tenant or space SHALL withhold those names from
a caller without a `tenants` match for that tenant. The response SHALL keep its
error code and SHALL name neither the tenant nor the space.

#### Scenario: A space map collision does not name another tenant

- **WHEN** tenant `acme` maps site ID `3`, and a caller scoped only to `globex`
  maps site ID `3` in its own space `corp`
- **THEN** the request fails with the collision code, and the message names neither
  `acme` nor `corp`

#### Scenario: A scoped caller sees the holder in a collision

- **WHEN** tenant `acme` maps site ID `3`, and a caller scoped to `acme` and `globex`
  maps site ID `3` in space `corp` of `globex`
- **THEN** the collision message names `acme`

#### Scenario: A release of a mapped site ID does not name its tenant

- **WHEN** tenant `acme` maps site ID `3` in space `corp`, and a caller scoped only
  to `globex` releases site ID `3`
- **THEN** the request is refused with the in-use code, and the message names neither
  `acme` nor `corp`

#### Scenario: A case variant of a tenant does not name the holder

- **WHEN** tenant `acme` exists, and a caller scoped only to `Acme` runs
  `tenant reserve Acme`
- **THEN** the request fails with the collision code, and the message does not
  name `acme`

#### Scenario: Releasing a tenant in use names only that tenant

- **WHEN** a caller scoped to `acme` runs `tenant release acme --yes` while `acme`
  holds space `corp`
- **THEN** the refusal names `acme` and `corp`, and no other tenant

### Requirement: Other web origins cannot change the registry

The server SHALL refuse with 403 every request whose method is not `GET`,
`HEAD`, or `OPTIONS` and that a browser marks as coming from another origin,
including another host of the same tailnet, whatever its `Content-Type`. It
SHALL refuse before resolving the caller or reading the registry, on every path
it serves. A request with neither a `Sec-Fetch-Site` nor an `Origin` header
SHALL be unaffected. No response SHALL permit another origin to read it.

#### Scenario: A web page cannot reserve for its visitor

- **WHEN** a member holding `{"actions": ["reserve"]}` opens a page on
  another site, and that page sends a reserve request with no
  `Content-Type` to the server
- **THEN** the response is 403, no identity lookup is made, and nothing is
  written

#### Scenario: Another tailnet host is another origin

- **WHEN** a page served by `https://wiki.example.ts.net` sends the same
  request
- **THEN** the response is 403 and nothing is written

#### Scenario: Command-line clients are unaffected

- **WHEN** a granted caller runs
  `subnet reserve 10.20.0.0/16 hq --server https://tsipam.example.ts.net`
- **THEN** the reservation is made

#### Scenario: A browser without fetch metadata is still checked

- **WHEN** a `POST` carries `Origin: https://evil.example.com` and no
  `Sec-Fetch-Site` header
- **THEN** the response is 403 and nothing is written

### Requirement: Safe methods change nothing

A `GET`, `HEAD`, or `OPTIONS` request SHALL NOT change the registry or any
network. A cross-origin `GET` SHALL be authorized like any other `GET`, so a
link to the server can be followed from another site.

#### Scenario: A followed link is authorized normally

- **WHEN** a caller with `read` follows a link on another site to a `GET` path
  of the server
- **THEN** the request is served, and the registry is unchanged

### Requirement: Changes record the caller as actor

Every change a server applies SHALL record the caller in the audit event's
actor: `user:<login>` for users and `node:<node-name>` for tagged nodes.
Actor values SHALL be redacted under sanitization as owner values are.

#### Scenario: A CI allocation names its node

- **WHEN** node `ci-runner-7` tagged `tag:ci` allocates a subnet through
  the server
- **THEN** `registry history` shows the event with actor
  `node:ci-runner-7`

### Requirement: Callers can see their own identity and grants

`tsipam whoami` SHALL report, as a JSON result, what the server resolved for
the calling request: `identified`, `login` (empty for a tagged node),
`node`, `tags`, `capability`, the decoded capability values as `grants`,
and `ignored_values`, the count of values that did not parse. Under
sanitization, `login` and `node` SHALL be redacted as owner values are.

#### Scenario: A caller with no grant sees why

- **WHEN** a member with no tsipam capability runs
  `tsipam whoami --server https://tsipam.example.ts.net`
- **THEN** it exits 0 and reports `identified: true`, the member's login,
  and an empty `grants` list

### Requirement: Whoami is never denied and needs a server

`tsipam whoami` SHALL need no action. It SHALL return `identified: false`
with exit 0 when the caller cannot be resolved, instead of being denied. It
SHALL require `--server` or `TSIPAM_SERVER` and exit 2 without one.

#### Scenario: An unresolved caller is reported, not denied

- **WHEN** the server's identity lookup fails for a `whoami` request
- **THEN** the command exits 0 and reports `identified: false`

#### Scenario: Whoami needs a server

- **WHEN** `tsipam whoami` runs with neither `--server` nor `TSIPAM_SERVER`
- **THEN** it exits 2 with empty stdout and stderr naming `--server`
