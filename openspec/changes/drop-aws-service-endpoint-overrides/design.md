## Context

`lstk aws` passes `--endpoint-url` to the AWS CLI, which only reaches the command's main client. Helper clients (a second S3 client for `s3 cp --source-region`, the S3 client behind `cloudformation package`/`deploy`, and so on) resolve their endpoint from the environment and config file. #580 covered them by setting `AWS_ENDPOINT_URL` and `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=false` in the CLI's environment (`setEndpoint` in `internal/awscli/exec.go`).

DEVX-1347 listed three settings that might still win over that. Each was measured against AWS CLI 2.42.3 by running `lstk aws s3 cp s3://a/b s3://c/d --source-region us-west-2` with lstk pointed at one local listener and the setting pointed at another, and recording which listener the helper client's request reached:

| Setting | Helper client reached |
|---|---|
| none | emulator |
| `AWS_ENDPOINT_URL_S3=<other>` | **other** |
| `services` section in the profile | emulator |
| `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=true` | emulator |
| `ignore_configured_endpoint_urls = true` | emulator |

A control run with plain `aws` confirmed the `services` section was read: alone it reached the other listener, and adding `AWS_ENDPOINT_URL` moved it to the emulator. So the CLI's order is `--endpoint-url`, then `AWS_ENDPOINT_URL_<SERVICE>`, then `AWS_ENDPOINT_URL`, then the config file. The ticket's note that the `services` section outranks `AWS_ENDPOINT_URL` does not hold.

## Goals / Non-Goals

**Goals:**

- Every client the AWS CLI creates under `lstk aws` reaches the targeted emulator, whatever service-specific endpoint variables the user's shell carries.
- Same behaviour with and without the `localstack` profile.

**Non-Goals:**

- An allow-listed environment or private `HOME` for the CLI (the MCP server's approach). lstk keeps the user's profile on purpose.
- Changing `lstk terraform`, `cdk` or `sam`.

## Decisions

### Remove the variables rather than override them

The fix removes `AWS_ENDPOINT_URL_<SERVICE>` instead of setting each one to the emulator. Overriding would mean listing every service id the CLI knows, a list that grows with each release. With the variables gone, `AWS_ENDPOINT_URL` is the highest-ranked source left, so it covers every service, current and future.

### Do it in `setEndpoint`

The removal sits next to the two variables #580 sets, so it applies exactly when lstk resolved an endpoint, on both credential paths, and never on the help path, which resolves none.

### Match the prefix case-insensitively

Windows environment variable names are case-insensitive, so a user's `aws_endpoint_url_s3` reaches the CLI as `AWS_ENDPOINT_URL_S3`. On Linux and macOS botocore reads the upper-case names only, so removing a lower-case spelling there changes nothing the CLI would have seen.

### No warning for a `services` section

The proposal in the ticket suggested warning about a `services` section, which no environment variable can override. The measurement above shows `AWS_ENDPOINT_URL` already wins over it, so there is nothing to warn about.

## Risks / Trade-offs

- **A deliberate per-service endpoint is ignored.** Someone who set `AWS_ENDPOINT_URL_S3` on purpose no longer gets it through `lstk aws` while an emulator is targeted. That is the point of `lstk aws`, and plain `aws` still honours it.
- **CLI precedence could change.** If a future CLI ranked the `services` section above `AWS_ENDPOINT_URL`, helper clients would again escape. The integration test checks the environment lstk passes, not the CLI's resolution, so it would not catch that. The measurement in Context is the way to re-check.

## Migration Plan

Nothing to migrate. Rollback is reverting the commit.

## Open Questions

None.
