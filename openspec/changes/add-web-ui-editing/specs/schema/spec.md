# Schema Delta

## ADDED Requirements

### Requirement: Schema documents update and web UI commands

The `tsipam -schema` and `tsipam __schema` catalogs SHALL list `site-id update`,
`subnet update`, `service update`, `port update`, `tenant update`, `space update`,
and `ui`, each with its flags and side-effect class `mutate`. The update commands
that take metadata SHALL publish `reserved_at` as a run-varying field. Exit-code
descriptions SHALL stay at three entries.

#### Scenario: The new commands are described

- **WHEN** `tsipam -schema` runs
- **THEN** it lists the seven commands, with `clear`, `new-site`, `new-service`,
  `new-device`, and `listen` on the commands that have them

#### Scenario: A stamped field is published

- **WHEN** the `__schema` entry for `site-id update` is read
- **THEN** its non-deterministic fields include `data.reserved_at`, and the entry
  for `port update` does not
