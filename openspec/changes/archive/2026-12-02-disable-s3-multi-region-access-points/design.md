## Context

A Multi-Region Access Point ARN (`arn:aws:s3::<account>:accesspoint/<alias>.mrap`) has no region, and S3's endpoint rules map it to the global `<alias>.accesspoint.s3-global.amazonaws.com` host, signed with SigV4A. Those rules take precedence over a custom endpoint, so `--endpoint-url` and `AWS_ENDPOINT_URL` are ignored for it.

Measured with AWS CLI 2.42.3, lstk pointed at a local stand-in emulator:

| Command | Request went to |
|---|---|
| `s3api list-objects-v2 --bucket mybucket` | emulator |
| `s3api list-objects-v2 --bucket <mrap-arn>` | `https://x.mrap.accesspoint.s3-global.amazonaws.com/` |
| `s3 ls s3://<mrap-arn>/` | `https://x.mrap.accesspoint.s3-global.amazonaws.com/` |
| either MRAP command with `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true` | nowhere: `Multi-Region Access Point ARNs are disabled.` |

## Goals / Non-Goals

**Goals:**

- No S3 call made through `lstk aws` against an emulator can be sent to AWS because of an MRAP ARN.
- Same behaviour with and without the `localstack` profile, and for helper clients.

**Non-Goals:**

- Supporting MRAP ARNs against the emulator.
- Parsing the wrapped command's arguments to detect MRAP ARNs.

## Decisions

### Disable MRAP ARNs in the CLI instead of detecting them in lstk

`AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true` is read by every S3 client the CLI creates, so it also covers helper clients, `s3` high-level commands, and ARNs that arrive from files or other arguments lstk never sees.

**Alternative considered: reject MRAP ARNs in lstk's own argument handling.** Rejected: it only sees the command line, misses helper clients and inputs like `--cli-input-json`, and would need to track the CLI's argument grammar.

### Set it unconditionally, next to the endpoint variables

It is set together with `AWS_ENDPOINT_URL` and `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS`, and replaces a user value of `false`. That is the moment lstk has an emulator to protect, it applies to both credential paths, and it leaves the help path alone. An environment variable outranks `s3_disable_multiregion_access_points` in the config file, so that needs no handling.

## Risks / Trade-offs

- **A deliberate MRAP call is refused.** Someone who wanted to reach a real MRAP through `lstk aws` can't. That is the purpose of `lstk aws`; plain `aws` still works.
- **The error comes from the CLI.** `Unsupported configuration when using S3 access-points: Invalid configuration: Multi-Region Access Point ARNs are disabled.` doesn't mention lstk or LocalStack. It names the cause, which is enough to understand it.

## Migration Plan

Nothing to migrate. Rollback is reverting the commit.

## Open Questions

None.
