# Error Envelope Delta

## MODIFIED Requirements

### Requirement: Only a verdict leaves a result on stdout

A failed command SHALL write nothing to stdout, except that `check` and
`check-policy` SHALL write their complete report before failing on drift, and
`ui`, which writes its address once it is listening, SHALL keep that result when
it fails afterwards.

#### Scenario: A collision leaves stdout empty

- **WHEN** a reserve is refused as a collision
- **THEN** stdout is empty and the command exits 1

#### Scenario: Drift keeps its report

- **WHEN** `check` finds drift
- **THEN** the report is on stdout, the error object is on stderr, and the
  command exits 1

#### Scenario: The UI fails after starting

- **WHEN** `tsipam ui` has written its address and its listener then fails
- **THEN** stdout holds that one result, the error object is on stderr, and the
  command exits 2

#### Scenario: The UI fails before listening

- **WHEN** `tsipam ui` cannot listen
- **THEN** stdout is empty and the command exits 2
