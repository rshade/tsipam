# Export and import a registry

`tsipam registry export` writes every reservation of a registry as one HuJSON
document, and `tsipam registry import` applies such a document to a registry in
one transaction. Use them to keep a reviewable snapshot of a registry that is not
a file, to copy reservations to another routing key, or to move a registry
between backends.

The document carries every reservation: site IDs, subnet pools, service
addresses, UDP ports, tenants, their address spaces, site mappings, pool usage,
and source declarations. It is canonical: the same reservations always export to
the same bytes, whichever registry holds them.

## Write a snapshot

```bash
tsipam registry export --tailnet production --output snapshot.hujson
```

`--output` replaces the file atomically and makes it readable by its owner only.
It refuses a file the selected registry keeps, such as `production.ipam.hujson`
beside a file registry. Without `--output`, human mode writes the document to
stdout. A pipe or a redirect selects JSON output, which wraps the document in the
envelope's `document` field, so pass `--format human` to get the bare document:

```bash
tsipam registry export --tailnet production --format human > snapshot.hujson
```

Never redirect into a registry file: the shell empties it before `tsipam` reads
it.

Commit a snapshot to keep `check-policy` in CI honest against a registry that
lives in SQLite. CI reads the snapshot as a file registry, so give it the
registry's file name in a directory of its own:

```bash
mkdir -p snapshots
tsipam registry export --tailnet production --output snapshots/production.ipam.hujson
tsipam check-policy policy.hujson --registry-dir snapshots --tailnet production
```

## Import into an empty registry

```bash
tsipam registry import snapshot.hujson --tailnet staging
```

Without `--merge`, the target registry must hold no reservation; a missing one is
created. Each entry passes the same rules as its reserve command, and either every
entry is written or none is. A refused import exits `1` with `error_code`
`import_refused` and writes nothing.

`-` reads the source from stdin, so one command line can copy a registry to
another routing key:

```bash
tsipam registry export --tailnet production --format human \
  | tsipam registry import - --tailnet lab
```

## Merge into a registry that holds reservations

```bash
tsipam registry import snapshot.hujson --tailnet staging --merge
```

`--merge` adds the entries the registry does not hold, merges the metadata of the
ones it holds for the same target, and leaves everything else alone. An import
never deletes. An entry the reserve rules would refuse, such as a site ID held
for another site, or a pool that overlaps another site's pool in its space, is a
conflict, and one conflict refuses the whole import.

## Check first with a plan

```bash
tsipam registry import snapshot.hujson --tailnet staging --merge --plan
```

`--plan`, like `--dry-run`, reports every entry as `add`, `unchanged`, `update`,
or `conflict`, and writes nothing. A plan of an import that would be refused
prints its report, then exits `1`. A plan is advisory: the import decides again
when it runs, so a reservation made in between can change the outcome.

## What an import does not carry over

The import reports comments and keys spelled other than canonically, such as
`"007"` for site ID `7`, and imports without them. A top-level key this version
of `tsipam` does not know refuses the import, because a newer `tsipam` wrote it;
upgrade, or pass `--drop-unknown` to import without it.

Upgrade every `tsipam` that writes the target before you export tenants or
source declarations: an older one does not know them, and refuses the document.

## Do not back up a sanitized export

With `--sanitize identity` or `strict`, or `TAILSCALE_SANITIZE` set in the
environment, the document holds placeholders instead of site names, CIDRs,
tenants, and other identities. It is for sharing, and cannot restore a registry.
`tsipam` says on stderr when sanitization is active; take backups without it.
