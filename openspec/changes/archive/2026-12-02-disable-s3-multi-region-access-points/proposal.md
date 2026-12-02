## Why

S3's endpoint rules ignore `--endpoint-url` for Multi-Region Access Point (MRAP) ARNs. So through `lstk aws` this call is sent to `x.mrap.accesspoint.s3-global.amazonaws.com`, not the emulator (DEVX-1346):

```
lstk aws s3api list-objects-v2 --bucket arn:aws:s3::123456789012:accesspoint/x.mrap
```

`s3 ls s3://<mrap-arn>/` does the same. Neither `--endpoint-url` nor `AWS_ENDPOINT_URL` changes it, so a user or agent can reach real AWS through a command that is meant to target LocalStack.

## What Changes

- When `lstk aws` targets an emulator, it sets `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true` in the CLI's environment, replacing any user value. The CLI then rejects an MRAP ARN locally, before sending anything: `Multi-Region Access Point ARNs are disabled.`
- This covers every S3 client the CLI builds, including helper clients and the high-level `s3` commands, with and without the `localstack` profile.
- `lstk aws --help`, which resolves no endpoint, passes the environment through unchanged.

## Non-goals

- Making MRAP ARNs work against the emulator. The CLI's endpoint rules give no way to route them to a custom endpoint.
- A friendlier lstk error. The CLI's message already names the cause, and lstk doesn't parse the wrapped tool's arguments.
- The same guard for `lstk terraform`, `cdk` and `sam`, which configure their SDKs differently.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `aws-proxy`: new requirement "Multi-Region Access Point ARNs are refused".

## Impact

- `internal/awscli/exec.go`: the endpoint setup also sets `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true`.
- `internal/awscli/exec_test.go`: unit coverage for both credential paths and the help path.
- `test/integration/endpoint_url_test.go`: `TestAWSCommandDisablesMultiRegionAccessPoints`, with and without the `localstack` profile.
- Release: an MRAP call through `lstk aws` now fails locally instead of going to AWS. No docs change.
