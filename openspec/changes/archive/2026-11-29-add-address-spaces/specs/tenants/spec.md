# Tenants Specification Delta

## Purpose

Lets several tenants share one registry, and so one tailnet, with their own
address spaces, names, and failures.

## ADDED Requirements

### Requirement: The default tenant is implicit

Every registry SHALL have a tenant named `default`, which holds the `tailnet`
space. Omitting `--tenant` and passing `--tenant default` SHALL be equivalent. The
default tenant SHALL NOT be reserved or released.

#### Scenario: Naming the default tenant changes nothing

- **WHEN** `subnet list` and `subnet list --tenant default` run on one registry
- **THEN** both write the same stdout and exit 0

#### Scenario: The default tenant cannot be reserved

- **WHEN** `tenant reserve default` or `tenant reserve Default` runs
- **THEN** it exits 2 and no registry is created or changed

### Requirement: Tenant names follow the space-name grammar

A tenant name SHALL follow the grammar of space names. Two tenants whose names
differ only in case SHALL NOT coexist.

#### Scenario: A case variant is refused

- **WHEN** `acme` exists and `tenant reserve Acme` runs
- **THEN** it exits 1 as a collision and the registry is unchanged

### Requirement: Tenants are reserved, listed, and released

`tenant reserve <name>` SHALL create the registry when absent and add the tenant,
with the metadata flags and repeat rules of `space reserve`. `tenant list` SHALL
return the default tenant first, then the others by name, with the space count and
metadata of each. `tenant release <name>` SHALL remove a tenant that has no space
and SHALL refuse one that has, with exit 1. Releasing an absent tenant in an
existing registry SHALL succeed with `changed=false`.

#### Scenario: A repeat changes nothing

- **WHEN** `acme` exists and `tenant reserve acme` runs
- **THEN** it reports `changed=false` and the registry is unchanged

#### Scenario: A tenant in use is kept

- **WHEN** `acme` has a space and `tenant release acme --yes` runs
- **THEN** it exits 1, stderr names the reason, and the registry is unchanged

#### Scenario: The default tenant is listed

- **WHEN** a registry holds no tenant and `tenant list --format json` runs
- **THEN** `tenants` holds one entry named `default` and the command exits 0

### Requirement: Tenants have separate spaces

A space SHALL be identified by its tenant and its name. Names, pools, and
mappings in one tenant SHALL NOT conflict with those of another, except that a
site ID SHALL be mapped at most once in a registry.

#### Scenario: Equal space names

- **WHEN** `acme` and `globex` each reserve space `corp` with `10.1.0.0/16`
- **THEN** both succeed, and `subnet list --tenant acme --space corp` shows only
  the pool of `acme`

#### Scenario: A site ID is tailnet-wide

- **WHEN** `acme` maps site ID 3 and `space map corp 3 --tenant globex` runs
- **THEN** it exits 1 as a collision naming `acme`, and the registry is unchanged

### Requirement: A named tenant requires a space

Only the default tenant SHALL have the `tailnet` space. A command given a named
tenant SHALL exit 2 when `--space` is omitted or is `tailnet`.

#### Scenario: No space given

- **WHEN** `subnet reserve 10.1.0.0/16 Boston --tenant acme` runs
- **THEN** it exits 2, stderr names `--space`, and the registry is unchanged

### Requirement: An unknown tenant is an error

Every command given an unknown tenant, except `tenant reserve` and `tenant
release`, SHALL exit 2 with empty stdout and leave the registry unchanged.

#### Scenario: A typo creates nothing

- **WHEN** `space reserve corp --tenant acmee` runs
- **THEN** it exits 2, stderr names the tenant, and `tenant list` is unchanged

### Requirement: A malformed tenant stays isolated

An invalid entry inside one tenant SHALL NOT block commands that use only other
tenants or other maps. Commands that use the tenant, or every tenant, SHALL exit 2
without a partial result.

#### Scenario: Another tenant still works

- **WHEN** a pool of `acme` is invalid and `subnet list --tenant globex --space corp`
  and `subnet list` run
- **THEN** both exit 0

#### Scenario: A comparison fails closed

- **WHEN** a pool of `acme` is invalid and `check` runs
- **THEN** it exits 2 with empty stdout

### Requirement: Tenant results name the tenant

JSON results for a named tenant SHALL carry its name, and results for the default
tenant SHALL NOT carry the field. Identity and strict sanitization SHALL replace
tenant names in stdout and stderr.

#### Scenario: A sanitized tenant

- **WHEN** `space list --tenant acme --sanitize identity` runs
- **THEN** neither stdout nor stderr contains `acme`

### Requirement: Tenant commands follow mutation safety

`tenant reserve` and `tenant release` SHALL honor `--dry-run`, and `tenant release`
SHALL require approval. `__schema` SHALL publish `mutate` for reserve, `delete` for
release, and `read-only` for list.

#### Scenario: An unapproved release

- **WHEN** `tenant release acme --format json` runs without `--yes`
- **THEN** it exits 2 with `error_code` `confirmation_required` and the registry is
  unchanged
