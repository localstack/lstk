## Context

`lstk terraform` generates `localstack_providers_override.tf` with one `provider "aws"` block per discovered alias. Terraform merges an override file into the matching block **attribute by attribute**: an attribute set in the override replaces the user's, an attribute left out keeps the user's. Until now every override block set `region` to the resolved region (`--region` → `AWS_REGION` → `us-east-1`), so every provider, aliased or not, ended up in one region.

Multi-region configurations depend on the opposite. The common case is CloudFront: ACM certificates and Lambda@Edge functions must live in `us-east-1`, so the stack declares `provider "aws" { alias = "us_east_1"; region = "us-east-1" }` next to a default provider in its home region. Under lstk both collapse to one region, and creating the distribution fails with `InvalidLambdaFunctionAssociation: The function must be in region 'us-east-1'`.

The backend and `terraform_remote_state` overrides already follow the "only when unset" rule (`writeManagedBackendArgs` in `backend.go`). Provider blocks were the exception.

## Goals / Non-Goals

**Goals:**

- A provider block that sets its own region keeps it, as with plain `terraform` plus `AWS_ENDPOINT_URL`.
- A provider block that sets no region still gets the resolved region, so the default no-config case keeps working.
- Credentials, skip flags and the `endpoints {}` block stay forced, because they are what point Terraform at LocalStack.

**Non-Goals:**

- Turning `--region` into an `AWS_REGION` passthrough for the `terraform` subprocess, or reading a region from a shared-config profile.
- Evaluating Terraform expressions.
- Changing backend or remote-state region handling, which already behaves this way.

## Decisions

### Leave `region` out of the override when the user's block sets it

`writeProviderBlock` writes `region` only when it is non-empty, and `generateOverride` blanks it for any alias whose user block sets `region`. Leaving the attribute out is the only way to keep the user's value: an override cannot say "keep the original", it can only stay silent.

**Alternative considered: never write `region`.** Rejected. A provider with no `region` and no `AWS_REGION` in the environment makes the AWS provider fail with "region is required", which would break the zero-config `lstk terraform apply` that works today.

### Any `region` attribute counts, not just string literals

`providerAttrs` reports `hasRegion` whenever the attribute is present, whatever its expression (`"eu-central-1"`, `var.region`, `local.region`). lstk cannot evaluate those statically, and their presence alone shows the user chose a region. `alias`, by contrast, must still be a string literal, because it keys the override block.

### Only root-level blocks suppress the region

An override file merges only with provider blocks in its own module directory, which is the working directory. Discovery still recurses into sub-directories to find aliases (unchanged), but a `region` found only there does not count: the root override block for that alias then merges with no user `region` and would lose the region entirely. So `discoveredProvider.setsRegion` is set only from files whose directory equals the working directory.

### Discovery returns one record per alias

`discoverAWSAliases` (returning `[]string`) becomes `discoverAWSProviders` (returning `[]discoveredProvider`). Order of first appearance is kept so the generated file and its snapshots stay stable. If an alias appears more than once, its `setsRegion` values are OR'ed. Duplicate root-level blocks for one alias are a Terraform error anyway, so this only matters for root plus sub-directory duplicates, where the root-only rule already applies.

## Risks / Trade-offs

- **`--region` against a pinned provider.** Users passed `--region` as a workaround so the override matched the region already in their provider block. That still works, because the block's region and the flag agree, but it is no longer needed. The flag no longer overrides a region the block sets, which matches `AWS_REGION=… terraform`. No setup changes and no docs change are needed.
- **An expression that evaluates to `null`.** `region = var.region` with a `null` default counts as "sets region", so the override leaves it out. The AWS provider then falls back to the ambient `AWS_REGION` or profile, or fails if neither is set. This is plain-Terraform behaviour and unlikely in practice. Making it work would mean evaluating expressions, which is a non-goal.
- **Region set only in a nested local module.** That module's provider block never merges with the root override, so lstk's behaviour for it is unchanged by this change.

## Migration Plan

Nothing to migrate. The next `lstk terraform` run regenerates the override file under the new rule. Rollback is reverting the commit.

## Open Questions

- Should `--region` become an `AWS_REGION` passthrough so it sets the region exactly where plain Terraform would, instead of being encoded into the override? Out of scope here; see Non-Goals in `proposal.md`.
