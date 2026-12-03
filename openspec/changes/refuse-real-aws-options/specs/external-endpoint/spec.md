## MODIFIED Requirements

### Requirement: Global endpoint URL flag and precedence

The system SHALL provide a global `--endpoint-url <url>` persistent flag and an `LSTK_ENDPOINT_URL` environment variable that let `aws`, `az`, `terraform`/`tf`, `cdk`, `sam`, `snapshot save`/`load` (including the `lstk save`/`lstk load` aliases), `snapshot remove`, `snapshot list` (when given an `s3://...` argument), `reset`, and `status` target an emulator at an arbitrary URL instead of one discovered via local Docker inspection. The value SHALL include a scheme — `http` or `https` (e.g. `http://host:4566` or `https://host`) — and SHALL be validated as a URL at the command boundary; any other scheme is rejected. The resolved scheme SHALL be preserved unchanged all the way to whatever ultimately makes the request (the wrapped `aws`/`terraform`/`cdk`/`sam` tools, and the emulator API calls behind `snapshot`/`reset`/`status`), never normalized to `http`. Certificate trust for `https` endpoints follows standard TLS verification; there is no option to skip certificate verification.

For `aws`, `az`, `terraform`/`tf`, `cdk`, and `sam` (which forward unrecognized arguments to a wrapped binary and disable lstk's own flag parsing for their args), the `--endpoint-url` flag SHALL be recognized only when it precedes the subcommand name (e.g. `lstk --endpoint-url http://localhost:4566 aws s3 ls`), the same placement rule already applied to `--json` for these five commands. This is required because the `aws` CLI itself has a native `--endpoint-url` flag: placed after the subcommand name (`lstk aws --endpoint-url http://localhost:4566 s3 ls`), it SHALL be forwarded to the wrapped binary unchanged rather than intercepted by lstk, so a user's own `aws --endpoint-url` usage against any LocalStack keeps working under `lstk aws`. The one exception is an `--endpoint-url` whose host is an AWS domain, which `lstk aws` refuses (see the `aws-proxy` capability's "Options that reach real AWS are refused"). The other four (`az`, `terraform`/`tf`, `cdk`, `sam`) have no such collision but get the identical pre-command-only rule for consistency. `snapshot`, `reset`, and `status` have ordinary Cobra flag parsing and accept `--endpoint-url` in the normal position after the command name.

#### Scenario: Flag targets an arbitrary endpoint

- **WHEN** a user runs `lstk --endpoint-url http://localhost:4566 aws s3 ls`
- **THEN** lstk uses `http://localhost:4566` as the emulator endpoint without performing Docker container discovery

#### Scenario: Post-command --endpoint-url on aws passes through untouched

- **WHEN** a user runs `lstk aws --endpoint-url http://localhost:4566 s3 ls`
- **THEN** lstk does not treat `--endpoint-url` as its own flag — it forwards `--endpoint-url http://localhost:4566 s3 ls` to the `aws` binary unchanged, and resolves its own emulator endpoint via existing Docker discovery (or another endpoint source) as if no `--endpoint-url` were given

#### Scenario: Post-command --endpoint-url pointing at AWS is refused

- **WHEN** a user runs `lstk aws sqs list-queues --endpoint-url https://sqs.us-east-1.amazonaws.com`
- **THEN** lstk refuses the command and does not start the `aws` binary

#### Scenario: Environment variable is honored

- **WHEN** `LSTK_ENDPOINT_URL` is set and no `--endpoint-url` flag is passed
- **THEN** lstk resolves the endpoint from the environment variable

#### Scenario: AWS_ENDPOINT_URL is honored as a backup for every in-scope command

- **WHEN** `AWS_ENDPOINT_URL` is set, and neither `--endpoint-url` nor `LSTK_ENDPOINT_URL` is set, and the user runs `lstk aws s3 ls`, `lstk az ...`, `lstk status`, `lstk reset`, or an in-scope `lstk snapshot` form
- **THEN** lstk resolves the endpoint from `AWS_ENDPOINT_URL` without performing Docker container discovery, in every one of those cases

#### Scenario: AWS_ENDPOINT_URL pointing at a non-LocalStack endpoint fails closed

- **WHEN** `AWS_ENDPOINT_URL` is set to a real AWS endpoint or an unrelated service, and neither `--endpoint-url` nor `LSTK_ENDPOINT_URL` is set, and the user runs `lstk status`
- **THEN** the reachability/type probe rejects it with a "doesn't look like a LocalStack emulator" error rather than silently proceeding against it

#### Scenario: Flag takes precedence over environment sources

- **WHEN** `--endpoint-url` is passed and `LSTK_ENDPOINT_URL` and/or `AWS_ENDPOINT_URL` are also set
- **THEN** the flag's value is used

#### Scenario: LSTK_ENDPOINT_URL takes precedence over AWS_ENDPOINT_URL

- **WHEN** both `LSTK_ENDPOINT_URL` and `AWS_ENDPOINT_URL` are set, and no `--endpoint-url` flag is passed
- **THEN** `LSTK_ENDPOINT_URL`'s value is used

#### Scenario: Malformed endpoint URL

- **WHEN** `--endpoint-url` (or `LSTK_ENDPOINT_URL`/`AWS_ENDPOINT_URL`, where applicable) is set to a value that is not a valid absolute URL with a scheme
- **THEN** the command fails immediately with an actionable error and does not attempt any network call

#### Scenario: An unsupported scheme is rejected

- **WHEN** `--endpoint-url` is set to a value with a scheme other than `http` or `https` (e.g. `ftp://host:4566`)
- **THEN** the command fails immediately with an actionable error naming the unsupported scheme and does not attempt any network call

#### Scenario: https endpoint is accepted and used as-is

- **WHEN** a user runs `lstk --endpoint-url https://my-instance.ephemeral-instances.localstack.cloud aws s3 ls`
- **THEN** lstk probes and targets that `https://` URL directly, with no local Docker involvement, and the `aws` binary receives `https://my-instance.ephemeral-instances.localstack.cloud` as its endpoint — not a value rewritten to `http://`

#### Scenario: https endpoint reaches the emulator API layer unchanged

- **WHEN** a user runs `lstk snapshot save --endpoint-url https://my-instance.ephemeral-instances.localstack.cloud my-baseline`
- **THEN** the save request is made against the given `https://` endpoint, not downgraded to `http://`
