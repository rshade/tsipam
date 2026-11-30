# Check AWS VPCs against the registry

Use this guide to compare a planned address space with what is in use in one AWS
region. `tsipam` reads the region's VPCs, or their subnets, with two read
permissions, and reports drift in the same states as the tailnet comparison. It
never changes anything in AWS.

Use [plan overlapping sites](plan-overlapping-sites.md) first if you have not
reserved a tenant and a space. Sources belong to a named space; the default
tenant's `tailnet` space declares none.

## Before you begin

Steps 1 and 2 need no credentials. They use a new empty directory and the
default registry, `local.ipam.hujson`:

```bash
mkdir ipam-aws && cd ipam-aws
unset TAILSCALE_TAILNET
export AGENT_MODE=human
```

## 1. Plan the space

Reserve a tenant, a space for the AWS network, and one pool for each region:

```bash
tsipam tenant reserve acme
tsipam space reserve prod --tenant acme
tsipam subnet reserve 10.10.0.0/16 east --tenant acme --space prod
tsipam subnet reserve 10.20.0.0/16 west --tenant acme --space prod
```

## 2. Declare the sources

Declare one source for each region the space covers. `source add` checks the
type and settings and contacts nothing:

```bash
tsipam source add prod use1 --tenant acme --type aws-vpc --set region=us-east-1
tsipam source add prod usw2 --tenant acme --type aws-vpc --set region=us-west-2
tsipam source list --tenant acme
```

The `aws-vpc` type takes these settings:

| Setting | Values | Default |
| --- | --- | --- |
| `region` | An AWS region; required | |
| `vpc` | One VPC ID, to read only that VPC | every VPC in the region |
| `resource` | `vpc` for VPC blocks, `subnet` for subnet blocks | `vpc` |
| `profile` | A shared configuration profile | the standard credential chain |

A credential is never a setting. `source add ... --set secret_access_key=...`
exits 2 and does not echo the value. Declarations are safe to commit.

## 3. Give the credentials two permissions

A source reads with the caller's AWS credentials, from the standard
environment: `AWS_PROFILE`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, SSO,
or instance metadata. These two read permissions are all it needs:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["ec2:DescribeVpcs", "ec2:DescribeSubnets"],
      "Resource": "*"
    }
  ]
}
```

## 4. Check the space

`--only` limits a run to one space, so it needs AWS credentials and no Tailscale
variable:

```bash
tsipam check --only acme/prod
```

Rows from sources carry `origin=sources`, and their evidence is
`<source>/<resource>`, such as `use1/vpc-0a1b2c3d`. A pool that holds a whole
reported block is `matched`; a pool that holds none is
`reserved_but_unadvertised`; a block that no pool holds is
`unreserved_but_live`. A pool with usage `external` that a block overlaps is a
`conflict`.

Without `--only`, `check` reads the tailnet and every declared source, so it
needs both kinds of credentials. A run that leaves an origin out lists it under
`excluded`, so a partial clean result never reads as a complete one.

Default VPCs appear as `unreserved_but_live` the first time: they are in use.
Reserve their blocks, or narrow the source to one VPC with `--set vpc=<id>`.

## 5. Allocate inside a VPC

A VPC block takes its whole range, so to plan pools inside one VPC, read its
subnets instead. `subnet allocate` and `calc next-free` then skip each subnet:

```bash
tsipam source remove prod use1 --tenant acme --yes
tsipam source add prod use1 --tenant acme --type aws-vpc --set region=us-east-1 --set resource=subnet
tsipam subnet allocate 10.10.0.0/16 east --size 24 --tenant acme --space prod
```

`subnet allocate` reads the sources outside the registry lock. It refuses, and
writes nothing, when a source cannot be read or the declarations change during
the read.

## Troubleshooting

| `error_code` | Meaning | Fix |
| --- | --- | --- |
| `credentials_missing` | A source found no usable credentials | Export them, or leave the space out with `--only` |
| `collection_failed` | Access was denied, throttled, timed out, or failed | A denial names the missing `ec2:` permission; retry after a throttle or timeout |
| `validation_error` | A setting or `--only` value is not valid | Run `source list` to see the declarations |

An error names the tenant, space, and source, and never holds an account ID,
ARN, or AWS response text.
