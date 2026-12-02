## Context

`lstk aws` runs the AWS CLI with `--endpoint-url <emulator>` and LocalStack credentials in the environment. Two caller options undo that:

- A caller's own `--endpoint-url` overrides lstk's. `external-endpoint` forwards it on purpose, so plain `aws --endpoint-url` habits keep working.
- A caller's `--profile` replaces lstk's credentials (`aws-proxy` specifies that it wins). A real profile can then run `credential_process`, refresh SSO tokens or call STS AssumeRole, all against real AWS.

The MCP server (DEVX-1330) blocks both itself before calling `lstk aws`. Doing it in lstk covers every caller.

Measured with AWS CLI 2.42.3: the CLI's global options win over a command's own when abbreviated. `--e`, `--en` and `--e=…` resolve to `--endpoint-url` before or after the operation, and `--p`/`--pro` resolve to `--profile` even in `s3api list-objects-v2`, which has its own `--prefix`. Only `--pre` reaches `--prefix`.

## Goals / Non-Goals

**Goals:**

- Refuse the documented ways a caller's options send an `lstk aws` call to real AWS, with an error that says why and what to do instead.
- Keep `--endpoint-url` working for LocalStack under any hostname.

**Non-Goals:**

- A hard guarantee (see "Proxy considered" below).
- Aliases in `~/.aws/cli/alias`; `az`, `terraform`, `cdk`, `sam`.

## Decisions

### A guardrail, not a guarantee

The ideal is that no request from `lstk aws` can reach AWS. Only a network-level control gets close to that, and even it leaves gaps (see below). Refusing the known options covers the cases the ticket found, with a clear message, at little cost. The rest is left to a follow-up.

### Refuse `--endpoint-url` only when it points at AWS

Allowing only the endpoint lstk resolved would break callers who run LocalStack under another hostname. So the rule is a denylist: a host equal to, or a subdomain of, an AWS partition DNS suffix is refused, and anything else passes through. The suffixes come from botocore's partition data and are kept as a fixed list in `internal/awscli`, so the check doesn't depend on which CLI is installed. An IP address is allowed only with an explicit port: a bare IP could be an AWS address, while an emulator is always reached on a port such as 4566. Values the CLI rejects itself are left to it rather than duplicated in lstk: a value without a scheme (`s3.amazonaws.com`, `52.94.0.1`), and an empty or missing one. Measured with AWS CLI 2.42.3, each fails before any request (`Bad value for --endpoint-url "…": scheme is missing` or `Invalid endpoint: …`); `TestAWSCommandSchemelessEndpointIsRejectedByTheCLI` runs the real CLI to keep that true.

**Alternative considered: refuse every post-command `--endpoint-url`.** Rejected: it breaks scripts that pass the emulator's own address redundantly, and LocalStack under other hostnames.

### Refuse every `--profile` except `localstack`

lstk can't tell whether a profile only holds LocalStack credentials without parsing the user's config and credential sources, which is fragile. Account selection already has `--account`, and profile settings have the `localstack` profile (`lstk setup aws`). Ambient `AWS_PROFILE` is unchanged: lstk's own credentials outrank it on the no-profile path, and on the profile path lstk sets `AWS_PROFILE=localstack`.

`--profile localstack` is allowed, matched exactly because profile names are case-sensitive. People used to `aws --profile localstack` would otherwise hit the error for the one profile lstk itself writes. It adds no trust lstk doesn't already extend: lstk selects that profile automatically through `AWS_PROFILE` without checking its contents, and its `endpoint_url` is outranked by lstk's `--endpoint-url` and `AWS_ENDPOINT_URL`. Naming it on the command line does drop the environment credential provider, so `--account` has no effect alongside it, as plain `aws --profile` would behave.

What lstk does not check is whether the `localstack` profile has been edited to hold a real credential source (`credential_process`, `role_arn`, `sso_*`). That applies equally to the automatic `AWS_PROFILE` path, and is left to DEVX-1471.

### Match every `--` prefix, anywhere, both forms

`strings.HasPrefix("endpoint-url", name)` and `strings.HasPrefix("profile", name)` match exactly what the measured CLI resolves. The check scans every argument, because global options may come before or after the operation. A false positive would need a command option that is itself a prefix of `profile` or `endpoint-url`, which the CLI would already resolve to the global option.

### Check before the help short-circuit

Help never contacts AWS, but one rule with no exceptions is easier to state and test. The check also runs before endpoint resolution, so a refusal needs neither Docker nor a running emulator.

### lstk's own error, not the tool's

The refusal is an `ErrorEvent` and a silent error with exit code 1, not marked with `proc.MarkUserToolExit`: lstk refused, the tool never ran.

### Proxy considered, left to a follow-up

A local proxy (`HTTPS_PROXY`/`HTTP_PROXY` pointing at lstk) was measured as an alternative or a backstop:

| Path to real AWS | Deny proxy, emulator in `NO_PROXY` | Every request through the proxy |
|---|---|---|
| `--endpoint-url https://sqs…amazonaws.com` (any prefix) | blocked | blocked |
| `--profile` with `role_arn` (STS) | blocked | blocked |
| MRAP ARN (S3 rewrites the URL) | **direct connection**: botocore picks a proxy per client from its configured endpoint, not per request | blocked |
| `credential_process` | runs anyway | runs anyway |
| `--endpoint-url` inside `~/.aws/cli/alias` | blocked | blocked |
| Error shown | `Failed to connect to proxy URL: "http://127.0.0.1:…"` | same |

The deny-only variant is small but misses URL rewrites (MRAP is handled by `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS` since #616). The variant that catches everything has to forward all emulator traffic, including HTTPS tunnels to ephemeral instances and streaming responses. Both override a user's corporate `HTTPS_PROXY`, which enterprise setups rely on to reach `*.localstack.cloud`. That trade-off gets its own ticket.

## Risks / Trade-offs

- **Breaking for `--profile` users.** Anyone running `lstk aws --profile …` today gets an error. The message points at `--account` and `lstk setup aws`.
- **A new AWS domain.** A partition added later isn't refused until the list is updated.
- **Gaps that remain:** aliases, a `--cli-input-json` that sets neither option (it can't), and anything outside the CLI's arguments. The MCP server keeps its private HOME for those.

## Migration Plan

Nothing to migrate. Rollback is reverting the commit.

## Open Questions

None. Follow-ups: the proxy backstop ticket, and aligning the MCP server's argument check with lstk's (it keeps its private HOME).
