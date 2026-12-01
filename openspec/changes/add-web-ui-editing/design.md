# Design: Edit the registry from the web UI

## Context

See `proposal.md` for motivation. What constrains the approach:

- `internal/webui` (#68) renders pages through an `API` interface of list
  methods, so a page shows a caller what the API would. `secure()` answers 405
  to every method but `GET` and `HEAD`. Nothing outside its tests calls
  `webui.New`.
- Every write goes through the goa service: the generated client, the generated
  server, then `registry.Ledger`. `internal/loopback` serves that pair on a
  private Unix socket. `cmd/tsipam/boundary_test.go` lets only `target.go` reach
  server packages.
- Reserve is merge-only. `mergeMetadataInto` keeps every omitted field, and
  `checkSubnetPoolConflict` refuses a stored CIDR under another site.
- Approval, rehearsal, and auditing live in the CLI (`writes.go`). The service
  only knows `dry_run`.
- `subnet allocate` collects live routes in the command (`allocationLive`) and
  sends them in the payload. The service reads sources itself.
- `cmd/tsipam/mcp.go` rejects the runtime's MCP command because it would add an
  unauthenticated HTTP transport that can write the registry. A local web UI
  with forms is such a transport unless it authenticates.
- The HuJSON store locks with an `O_EXCL` lock file, and the SQLite store never
  opens its database file outside the driver. Both stay correct when one process
  serves concurrent requests.

## Goals / Non-Goals

**Goals:**

- One rule set: a form can do nothing the matching command would refuse.
- The same editor serves `tsipam ui` now and `tsipam serve` later, differing
  only in what the host injects.
- A web page from elsewhere, and another user of the machine, cannot use the
  local listener.

**Non-Goals:**

- Authentication of individual people in `tsipam ui`, TLS on loopback, or
  listening beyond loopback.
- Mounting the UI in `serve`, WhoIs identity, and grant checks. Those stay in
  their own changes.
- Showing a person which forms their grant allows before they submit.

## Decisions

### D1. A new `update` verb, not a wider `reserve`

Six `update_*` goa methods and `Ledger.Update*` operations. Each takes the key,
optional metadata to set, a list of fields to clear, and, for reservations, an
optional new assignment. Each reads the entry inside one `Update` transaction,
fails if it is absent, applies the changes, checks the rules, and puts only a
changed value.

*Alternatives:* a `--force` or `--clear` on `reserve` would make a collision
refusal depend on a flag, and a repeat reserve in a script could then take
another site's reservation. Release followed by reserve is two transactions: the
key is free in between, and history loses the link.

Rules per kind:

- **Subnet pool.** `validateSubnetPoolOverlap` runs against the space's pools
  with the updated CIDR removed. Nested pools of the old site therefore block a
  move; a person releases or moves them first. There is no subtree move.
- **Site ID.** A move is refused while a space maps the ID, through
  `refuseMappedSiteID`. A mapping holds its own site label, so allowing the move
  would silently leave the reservation and the 4via6 identity naming different
  sites.
- **UDP port.** Only the device changes. The site is half the key.
- **Tenant and space.** Metadata only. Renaming would rewrite every contained
  key.
- **Allocation replay.** `subnet allocate --ticket` matches on site and ticket,
  so a moved or re-ticketed pool replays under its new values. A retry of the
  command that first allocated it no longer matches and reserves a second block
  (see Risks).

### D2. Record updates as `reserve` events

The `events` table has a `CHECK` on `action`. A new `update` action would need
migration 0004, a third rebuild of `events`, and schema version 4, which older
binaries refuse to open. The before and after values already show a
reassignment, and a repeat reserve that amends metadata is recorded as `reserve`
today. `registry history` has no action filter that would make the distinction
useful. So `TxOptions.Action` stays `ActionReserve`, and nothing in storage
changes.

### D3. Preconditions are a fingerprint checked in the transaction

`internal/registry` (a shared package) gets one function that hashes an entry:
kind, scope, key, assignment, usage, settings, and metadata, in a canonical
encoding. `webui` computes it from the record a list method returned and sends it
back as `if_match`. The Ledger recomputes it from the stored entry inside the
write transaction and returns a `stale` goa error on a mismatch. Removals of an
absent key stay the usual no-op; an update of an absent key that carries a
precondition is `stale`.

*Alternatives:* a stored revision column changes both formats. Sending every
expected field separately widens a dozen payloads. Checking in `webui` with a
list call first leaves the gap the check exists to close.

The two sides see the entry differently: a record omits the default tenant and
routed usage, and carries computed mappings and counts. The shared function takes
stored fields only, in their stored form, and a test round-trips every kind
through the real list methods. If that mapping proves fragile, the fallback is
for list methods to return the server's fingerprint as an optional field that
`webui` echoes back. That adds a field to list results but not to CLI output.

The CLI sends no precondition and gains no flag. Its exit-code mapping is
unchanged, because the CLI cannot receive `stale`.

### D4. The editor writes through an injected API

`webui.Config` gains:

- `Write`: an interface of the write methods, satisfied by the generated
  `*ipam.Client`, as `API` is for reads. nil means read-only, which is today's
  behavior.
- `LiveRoutes`: optional. Given a tenant and space, it returns the routes an
  allocation must send and whether a read happened. `tsipam ui` passes the
  command's `allocationLive` logic. `serve` leaves it nil, because its service
  collects them (`add-serve-tsnet`).
- `ListSources` joins `API`, for the source removal pages.
- `Local`: set by `tsipam ui`. Pages that fall short, such as the drift and
  failure pages, then suggest what the person who started the run can do, instead
  of naming grants, server flags, or an operator.

An active `redact.Set` forces read-only inside `webui`, so no host can enable
editing on placeholders. `webui` never imports `Ledger`.

*Alternative:* move `LiveFromServer` here from `add-serve-tsnet`. It would give
`ipamsvc` a second collection path before anything needs it, while injecting the
command's own function reuses code that is already tested.

`cmd/tsipam` builds the `*ipam.Client` from the loopback HTTP client's
endpoints, so a form passes the same encoding and validation as a command. The
loopback therefore lives as long as the UI does.

### D5. Routes and the two-step write

Each write has `GET` and `POST` on one path under `/ui/{tailnet}/edit/`. `secure`
allows `GET` and `HEAD` everywhere, and `POST` only on those routes when editing
is enabled.

- Reserve, allocate, map, source add, and metadata-only updates: one `POST`.
- Release, unmap, source removal, and reassigning updates: the first `POST`
  calls the method with `dry_run` and renders the confirmation; the second, with
  the same values and `if_match`, writes.
- Success: `303` to the matching read page with an outcome code from a fixed
  set. The page maps the code to a sentence. No submitted text is echoed from the
  URL.
- Allocation forms carry a one-time token. The editor keeps a bounded
  in-memory set of the tokens it issued, claims one before calling the method,
  and returns it only when the call wrote nothing. A consumed token redirects to
  the first result. A token the set does not know, after a restart or an
  eviction, is refused with the form to submit again, so the check fails closed.
  Other writes are idempotent by key, so only allocate needs this.

*Alternative:* require a ticket on web allocations and rely on ticket replay.
It changes what the command allows.

Refusals map goa error names to fixed sentences, the rule the read pages already
follow, because registry text can name a tenant the caller may not read. A form
shows the stored entry beside a collision or `stale` refusal by listing it
through `API`, which applies the caller's own read rules. `invalid_input` loses
the field-level reason, so each input carries its format as help text.

`webui` wraps its handler in `http.NewCrossOriginProtection` and limits bodies
with `http.MaxBytesReader` (64 KiB), whatever the host also does.

### D6. `internal/localui` guards the listener

A new server-role package, imported only by `target.go`:

1. Parse `--listen` with `netip.ParseAddrPort`; require `127.0.0.1` or `::1`.
2. Take the port on both addresses and serve both with one server. A browser may
   use either for a name under `localhost`, so a free one would let another
   program receive the first request, secret and all. On 2026-12-01 Chrome, Edge,
   and curl chose `::1` and Firefox `127.0.0.1`. When the second address cannot be
   taken, try another system-picked port (10 tries) or refuse a given one. Serve
   one address only when the error says the host has no other.
3. Generate 32 random bytes for the secret and 16 for the host name,
   `tsipam-<hex>.localhost`.
4. Refuse a `Host` other than that name with the port (the name alone on port
   80). This stops DNS rebinding, which a loopback HTTP listener has no
   certificate to stop, and keeps a session off the names other programs share.
5. `GET /?key=<secret>` sets `tsipam-ui-<port>` (`HttpOnly`, `SameSite=Strict`,
   `Path=/`, no `Domain`, no `Secure` on plain HTTP) and redirects to `/`.
6. Every other request needs that cookie, compared in constant time.
7. Then the `webui` handler.

Browsers keep cookies by host name and not by port, so the name is what keeps the
cookie from other programs. A separate session token would be captured and
replayed just as well, and a secret path prefix would put the secret in every
link and in the browser's history.

The key stays valid for the whole run, so the printed address can be opened
again. Server error logs go to the diagnostics logger without URLs.

The read timeout (5 s) and write timeout (8 s) are both shorter than the
shutdown timeout (10 s). Without that, any local process, with no secret, could
hold a request open and turn an interrupt into a failed run. A write still gets
the 5 seconds it may wait for the registry lock.

An allocation reads Tailscale and the sources for up to 30 seconds before it
writes, which both limits would cut short. Section 5 extends the write deadline of
that one response (`http.ResponseController`) to cover the reads and the lock
wait, and makes the shutdown timeout longer than that, so an interrupt neither
cuts off the answer nor abandons the write. The read timeout still bounds a client
that never finishes sending.

*Alternatives:* no secret with loopback only leaves every local user and process
able to write. A Unix socket cannot be opened by a browser. A one-time key breaks
reopening the tab after closing the browser.

### D7. The command

`ui` has a `leafContracts` row of class `mutate`, no `bindInputs` (no positional
input), and is excluded from MCP with `mcp.Exclude`. It resolves the registry as
other commands do, confirms the registry exists before listening, serves the one
resolved tailnet (so it needs no alias enumeration), and passes no drift source.
It writes its single envelope when the listener is up, then blocks. `--strict`
needs nothing special, because `restoreStdout` already undoes the runtime's
buffering for every command. `sanitizeOutput` rebuilds the envelope field by field, so it must copy the
URL through unchanged (a loopback address and a run secret are no tailnet
identity), and the human message is built after sanitization. `main` only
watches for an interrupt, so `ui` also ends on `SIGTERM` and, on POSIX,
`SIGHUP`; a closed terminal must not kill a write and leave the HuJSON lock
file. It also takes `SIGPIPE`, so a pager or log reader that leaves makes writes
fail instead of killing the run before it removes its socket directory. A
cancelled context is its normal end: it shuts down with a deadline long enough for the
5-second registry lock wait and returns nil, not `canceled`.

`--dry-run` makes the editor send `dry_run` on every call. Reads are not
rehearsed: they go through the store's ordinary read, which upgrades an older
SQLite database, as every list command does under `--dry-run` (owner,
2026-11-30). A read that never upgrades would be new store surface for one
command. `--yes` is accepted
and has no effect, because each removal is confirmed in the page.

### D8. Boundary wording

`CONTEXT.md` names `tsipam ui` as the second long-running listener, with its
conditions: explicit start, foreground, loopback only, secret on every request,
pages only, nothing left behind. Verification question 1 names both exceptions.

## Risks / Trade-offs

- [Anyone who reads the printed address controls the UI for that run] → It goes
  to stdout only, is never logged, dies with the process, and is removed from the
  address bar by the redirect. The how-to warns against sharing it.
- [Browsers keep cookies by host name, not port] → Each run has its own name, so
  no other program's address matches the cookie. Against the earlier `127.0.0.1`
  address, Chromium sent it to a second port on 2026-12-01. The protection holds
  while the name stays secret: it is in the printed address, the browser's
  history, and requests to `ui`, and a client that asks the system resolver sends
  it to a DNS server.
- [Under WSL, Windows forwards a port that a Windows program can hold first] →
  Both addresses are held inside Linux only, so a Windows browser then reaches
  that program, which receives the address, secret included. Reproduced on
  2026-12-01 with NAT networking. Linux cannot prevent it; the how-to says so. A
  system-picked port is harder to hold in advance than a fixed one.
- [Windows sockets are not opened exclusively] → Go sets no
  `SO_EXCLUSIVEADDRUSE`. Whether another program of the same user can then take
  connections is untested.
- [A client may not resolve a name under `localhost`] → Chrome, Edge, and Firefox
  do, including from Windows to a `ui` under WSL. Safari is untested. Go's
  resolver did not in testing, so tests dial the address and send the name.
- [A shell history, terminal log, or CI log keeps the address] → The secret is
  useless after the run ends.
- [Chromium refuses the printed address when it is opened from a link on another
  site: the `SameSite=Strict` cookie is not sent on the redirect that sets it]
  → Observed on 2026-11-30. Pasting the address into the address bar works, and
  the how-to says so. A Go cookie jar does not model `SameSite`, so no test
  covers it.
- [The change is large] → The task sections are ordered to merge one at a time:
  update commands, then the read-only `tsipam ui`, then editing.
- [Fixed refusal sentences are less helpful than CLI errors] → The form shows the
  stored entry and format help. Never showing registry text keeps one rule for
  both hosts.
- [`serve` plans now disagree with this one] → Task section 6 revises them before
  this change is archived.

## Open Questions

- Changing a pool's site or ticket makes a repeat of the original
  `subnet allocate --ticket` reserve a second block. Either `subnet update`
  refuses those two changes, which narrows reassignment for pools, or the
  behavior stays and the command's help and the registry reference say so. The
  owner decides before section 1 starts.

## Migration Plan

Additive. Existing commands, files, and databases are unchanged. Rollback is a
revert; entries an update wrote are ordinary entries.

Order: the read-only `tsipam ui` (task section 3) goes first, by the owner's
decision on 2026-11-30. `add-address-spaces` and `add-live-sources`,
which the other sections need, are archived. `add-serve-tsnet` and
`add-server-observability` come later and must carry these points:

- Every update is authorized against the stored site or service inside the write
  transaction, as a release is. A metadata or usage change needs `reserve` there;
  a reassignment also needs `release` there and `reserve` on the new site or
  service, so the transaction guard must see both. A UDP port's site is part of
  its key, so a device change is authorized against that site.
- `server-ui` drops "`GET` and `HEAD` only" and its non-goal on writes, and
  passes `Write` built over the authorized endpoints.
