# MCP Server Delta

## MODIFIED Requirements

### Requirement: Every leaf command except check is a tool

The tool list SHALL hold one tool per leaf command, named by its path with
hyphens, except `check`, whose report `plan` returns, and `ui`, which opens a
network listener. It SHALL NOT hold the root, a command group, `__schema`,
`mcp-server`, `help`, or `completion`. `__schema --as=mcp` SHALL list the same
tools.

#### Scenario: The tool set is pinned

- **WHEN** a client sends `tools/list`
- **THEN** the result is exactly the pinned tool set, including
  `tsipam-site-id-release`, `tsipam-site-id-update`, `tsipam-calc-split`,
  `tsipam-plan`, and `tsipam-check-policy`, and not `tsipam-check`, `tsipam-ui`,
  or `tsipam`

#### Scenario: The static and live lists agree

- **WHEN** `__schema --as=mcp` and `tools/list` are compared
- **THEN** they name the same tools

#### Scenario: A new command must be decided

- **WHEN** a leaf command is added without updating the pinned tool set
- **THEN** the test suite fails

### Requirement: Approval is per call

A `release` tool call, and an `update` tool call that reassigns, SHALL proceed
only when that call passes `yes: true`, or passes `dry-run: true`, which writes
nothing even beside `yes: true`. The server SHALL NOT supply approval and SHALL
NOT prompt.

#### Scenario: Release without approval

- **WHEN** a client calls `tsipam-site-id-release` with `id` and no `yes`
- **THEN** the call fails with `confirmation_required` and the registry bytes
  are unchanged

#### Scenario: Approval does not carry over

- **WHEN** one call passes `yes: true` and the next release call omits it
- **THEN** the second call fails with `confirmation_required`

#### Scenario: Reassignment without approval

- **WHEN** a client calls `tsipam-service-update` with `new-service` and no `yes`
- **THEN** the call fails with `confirmation_required` and the registry bytes are
  unchanged
