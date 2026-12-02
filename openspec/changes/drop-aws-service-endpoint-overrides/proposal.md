## Why

Some AWS CLI commands create extra "helper" clients that never receive `--endpoint-url`: `s3 cp … --source-region`, `cloudformation package`/`deploy`, `configservice subscribe`, `lambda-web deploy`. #580 made `lstk aws` set `AWS_ENDPOINT_URL` and `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=false` so those clients reach the emulator too. But the AWS CLI ranks a service-specific `AWS_ENDPOINT_URL_<SERVICE>` (e.g. `AWS_ENDPOINT_URL_S3`) above `AWS_ENDPOINT_URL`, so with one of those in the user's shell a helper client still goes to that endpoint, typically real AWS (DEVX-1347).

## What Changes

- When `lstk aws` points the CLI at an emulator, it removes every `AWS_ENDPOINT_URL_<SERVICE>` variable from the CLI's environment. The match ignores case, since Windows environment variable names do.
- `lstk aws --help`, which resolves no endpoint, still passes the environment through unchanged.

The ticket listed two further cases. Measured against AWS CLI 2.42.3, neither needs a change:

- `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=true` and `ignore_configured_endpoint_urls = true` are already overridden by the `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=false` #580 sets.
- A `services` section in the active profile ranks below `AWS_ENDPOINT_URL`, so helper clients already reach the emulator. No warning or docs are needed.

## Non-goals

- Building the CLI's environment from an allow-list or a private `HOME`, as the MCP server does. lstk deliberately keeps the user's profile (region, output, s3 addressing style).
- The same stripping for `lstk terraform`, `cdk` and `sam`, which configure endpoints through their own mechanisms.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `aws-proxy`: new requirements "Endpoint for helper clients" (what #580 added, previously unspecified) and "Service-specific endpoint variables are removed".

## Impact

- `internal/awscli/exec.go`: `setEndpoint` drops `AWS_ENDPOINT_URL_*` before setting `AWS_ENDPOINT_URL`.
- `internal/awscli/exec_test.go`: unit coverage for case-insensitive matching and the help path.
- `test/integration/endpoint_url_test.go`: `TestAWSCommandExportsEndpointURLToChild` asserts the variables don't reach the CLI, with and without the `localstack` profile.
- Release: a user who set `AWS_ENDPOINT_URL_<SERVICE>` deliberately can no longer use it through `lstk aws` while an emulator is targeted. That is the intent: `lstk aws` targets the emulator. No docs change.
