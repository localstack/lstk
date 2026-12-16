# cdk-proxy Specification

## Purpose

Provide an `lstk cdk` command that proxies the AWS CDK CLI against a running LocalStack AWS emulator, injecting the resolved LocalStack endpoints into the `cdk` subprocess environment so the CDK targets LocalStack directly without requiring `cdklocal`/`aws-cdk-local`.

## Requirements
### Requirement: CDK CLI proxy command
The system SHALL provide an `lstk cdk` command that forwards all of its arguments to the real AWS CDK CLI (`cdk`) and, before invoking it, configures the subprocess environment to target the running LocalStack instance.

#### Scenario: Pass through CDK arguments
- **WHEN** the user runs `lstk cdk deploy MyStack --require-approval never`
- **THEN** lstk invokes the `cdk` binary with `deploy MyStack --require-approval never` intact and propagates its exit code

#### Scenario: Inject LocalStack endpoint into the CDK environment
- **WHEN** lstk runs a CDK command
- **THEN** the `cdk` subprocess receives `AWS_ENDPOINT_URL` set to the resolved LocalStack endpoint and `AWS_ENDPOINT_URL_S3` set to the corresponding S3 endpoint (with an `s3.` host prefix when the host is virtual-host-capable)

#### Scenario: Honor an explicit endpoint override via AWS_ENDPOINT_URL
- **WHEN** `AWS_ENDPOINT_URL` is already set in the environment and neither `--endpoint-url` nor `LSTK_ENDPOINT_URL` is set
- **THEN** lstk uses that value instead of the auto-resolved endpoint
- **AND** lstk does not perform Docker container discovery, instead verifying the given endpoint is reachable and is an AWS LocalStack emulator via HTTP probing

#### Scenario: --endpoint-url and LSTK_ENDPOINT_URL take precedence over AWS_ENDPOINT_URL
- **WHEN** `AWS_ENDPOINT_URL` is set together with the global `--endpoint-url` flag or `LSTK_ENDPOINT_URL`
- **THEN** the higher-precedence source's value is used for the endpoint, and `AWS_ENDPOINT_URL` has no effect

### Requirement: Direct cdk invocation with no cdklocal dependency
The system SHALL invoke the real `cdk` binary directly and SHALL NOT require or invoke `cdklocal`/`aws-cdk-local`. The binary name SHALL be configurable via `LSTK_CDK_CMD`, defaulting to `cdk`.

#### Scenario: Resolve the cdk binary from PATH
- **WHEN** `lstk cdk` runs and `cdk` is on `PATH`
- **THEN** lstk locates and executes it

#### Scenario: Override the binary name
- **WHEN** `LSTK_CDK_CMD` is set to an alternative binary name
- **THEN** lstk invokes that binary instead of `cdk`

#### Scenario: Missing CDK binary
- **WHEN** the configured CDK binary is not found on `PATH`
- **THEN** lstk emits an actionable error directing the user to install the AWS CDK CLI and does not attempt to run anything

### Requirement: Minimum CDK version
The system SHALL require AWS CDK CLI version 2.177.0 or newer, because lstk points CDK at LocalStack purely through environment variables (`AWS_ENDPOINT_URL`/`AWS_ENDPOINT_URL_S3`), which older CDK versions do not honor.

#### Scenario: CDK version is too old
- **WHEN** the resolved `cdk` binary reports a version older than 2.177.0
- **THEN** lstk fails with an actionable error explaining the minimum version, and does not run the command (so it cannot silently target real AWS)

### Requirement: Mock credentials and AWS environment isolation
The system SHALL provide LocalStack-compatible mock credentials to the `cdk` subprocess and SHALL strip ambient AWS configuration that could redirect CDK to real AWS. lstk SHALL NOT require, read, or inject the LocalStack auth token for CDK-to-LocalStack API calls; the auth token only activates the emulator container.

CDK always operates against the default LocalStack account `000000000000`; lstk SHALL set a fixed mock `AWS_ACCESS_KEY_ID=test` and SHALL NOT derive the account from a flag or from the ambient `AWS_ACCESS_KEY_ID`.

#### Scenario: Provide mock credentials and region
- **WHEN** lstk runs a CDK command
- **THEN** the subprocess environment contains `AWS_ACCESS_KEY_ID=test`, `AWS_SECRET_ACCESS_KEY=test`, and the resolved region in `AWS_REGION`/`AWS_DEFAULT_REGION`

#### Scenario: Strip ambient AWS configuration
- **WHEN** the user's environment contains `AWS_PROFILE`, `AWS_DEFAULT_PROFILE`, `AWS_SESSION_TOKEN`, or real `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY` values
- **THEN** lstk removes or overrides them in the subprocess environment so CDK cannot resolve credentials or a profile that point at real AWS

#### Scenario: A 12-digit AWS_ACCESS_KEY_ID does not change the account
- **WHEN** the user's environment contains a 12-digit `AWS_ACCESS_KEY_ID` (an account id)
- **THEN** lstk overrides it with `test` so CDK still operates against the default account `000000000000`

### Requirement: Region selection
The system SHALL accept the lstk-specific `--region` flag in leading position (before the CDK subcommand) and encode it into the subprocess environment, with the same parsing and precedence as `lstk terraform`. The system SHALL NOT accept an `--account` flag for CDK.

#### Scenario: Region precedence
- **WHEN** `--region` is omitted
- **THEN** lstk resolves the region from `AWS_REGION`, falling back to `us-east-1`

#### Scenario: Reject the --account flag
- **WHEN** `--account` is provided to `lstk cdk` in leading position, with any value
- **THEN** lstk fails at the command boundary with an error explaining that `--account` is not supported and that CDK always uses the default LocalStack account `000000000000`, and does not invoke `cdk`

#### Scenario: Flags only in leading position
- **WHEN** `--region` appears after the CDK subcommand (e.g. `lstk cdk deploy --region us-west-2`)
- **THEN** lstk forwards it to `cdk` unchanged rather than consuming it

### Requirement: Emulator gating for AWS-contacting commands
The system SHALL require a running AWS emulator for CDK subcommands that contact AWS APIs and SHALL run a fixed set of offline subcommands without that requirement. A container started as Azure counts as running the AWS emulator, since current images run both; lstk does not check the image.

When a global endpoint URL is resolved (via `--endpoint-url`, `LSTK_ENDPOINT_URL`, or `AWS_ENDPOINT_URL`), AWS-contacting subcommands SHALL skip Docker-based container discovery and instead verify that URL is reachable and is an AWS emulator via HTTP probing.

#### Scenario: AWS-contacting command without a running emulator
- **WHEN** the user runs an AWS-contacting subcommand (e.g. `lstk cdk deploy`) and the AWS emulator is not running
- **THEN** lstk emits an actionable "LocalStack is not running" error (with a command to start it) and does not invoke `cdk`

#### Scenario: A different emulator is running
- **WHEN** an AWS-contacting CDK command is run while a non-AWS emulator (e.g. Snowflake) is running but the AWS emulator is not
- **THEN** lstk fails with an AWS-specific error naming the running emulator rather than a misleading generic "not running" message

#### Scenario: Offline command without a running emulator
- **WHEN** the user runs an offline subcommand (e.g. `lstk cdk synth`, `lstk cdk ls`, `lstk cdk init`)
- **THEN** lstk runs it without requiring a running emulator

#### Scenario: Target an externally-managed emulator via --endpoint-url
- **WHEN** the user runs an AWS-contacting subcommand (e.g. `lstk cdk deploy --endpoint-url http://localhost:4566`) and no local Docker container is running
- **THEN** lstk skips Docker container discovery, probes the given URL to confirm it is reachable and is an AWS LocalStack emulator, and injects it as `AWS_ENDPOINT_URL`/`AWS_ENDPOINT_URL_S3` for the `cdk` subprocess

#### Scenario: Externally-managed endpoint is not AWS
- **WHEN** a global endpoint URL is resolved for an AWS-contacting CDK command and the endpoint is detected as a non-AWS emulator
- **THEN** lstk fails with the same AWS-specific error as the non-AWS-emulator-running scenario, naming the detected type, and does not invoke `cdk`

### Requirement: Streamed passthrough output
The system SHALL stream the CDK subprocess's stdin, stdout, and stderr through unobstructed and SHALL NOT display a spinner or capture CDK output into lifecycle events.

#### Scenario: Unobstructed streaming
- **WHEN** a long-running CDK command (e.g. `lstk cdk deploy`) produces incremental output
- **THEN** lstk streams that output directly to the terminal without a spinner or reformatting, and forwards interactive prompts via stdin

#### Scenario: Propagate failure
- **WHEN** the CDK command exits non-zero
- **THEN** lstk returns a silent error carrying that exit status so the top-level handler does not reprint it

### Requirement: S3 path-style addressing for the CDK subprocess

When the resolved CDK CLI is version 2.1138.0 or newer — the release that introduced `CDK_S3_FORCE_PATH_STYLE` — the system SHALL set `CDK_S3_FORCE_PATH_STYLE=1` in the `cdk` subprocess environment by default, so that CDK's asset publisher and toolkit use path-style S3 addressing against the resolved LocalStack endpoint.

S3 addressing mode and S3 endpoint host form one matched pair, and the system SHALL select the pair that matches the resolved CDK version: path style with the unprefixed base endpoint at 2.1138.0 and above, virtual-host addressing with the `s3.`-prefixed endpoint below it. Applying half of either pair breaks asset publishing. The system SHALL determine the version from the `cdk --version` output it already reads for the minimum-version check, without a second invocation.

The value SHALL be set irrespective of whether the resolved endpoint host is virtual-host-capable: path style works against LocalStack for every host lstk resolves, so the addressing decision does not depend on the host.

lstk SHALL NOT set `CDK_S3_FORCE_PATH_STYLE` when the caller has explicitly set `AWS_ENDPOINT_URL_S3`, because that override means the caller is directing S3 themselves.

`CDK_S3_FORCE_PATH_STYLE` SHALL be lstk's to set: the system SHALL remove any caller-supplied value from the `cdk` subprocess environment whether or not it goes on to set its own, so the caller cannot force, suppress, or otherwise influence the addressing mode through that variable. `AWS_ENDPOINT_URL_S3` is the only caller-facing lever over it.

On the 2.1138.0-and-newer branch, because addressing is always path style, the S3 endpoint no longer needs a virtual-host host prefix: the system SHALL set `AWS_ENDPOINT_URL_S3` to the resolved base endpoint verbatim, without the `s3.` prefix that `endpoint.S3Addressing` applies to virtual-host-capable hosts. `endpoint.S3Addressing` is unchanged and continues to serve both `lstk terraform` and the pre-2.1138.0 branch.

This requirement does not change the minimum CDK version, which remains 2.177.0.

#### Scenario: Path style is forced by default

- **WHEN** lstk runs a CDK command and the caller has set neither `AWS_ENDPOINT_URL_S3` nor `CDK_S3_FORCE_PATH_STYLE`
- **THEN** the `cdk` subprocess environment contains `CDK_S3_FORCE_PATH_STYLE=1`
- **AND** `AWS_ENDPOINT_URL_S3` equals `AWS_ENDPOINT_URL` — the resolved base endpoint verbatim, with no `s3.` host prefix, for every host including virtual-host-capable ones

#### Scenario: Assets publish against a LocalStack Cloud sandbox instance

- **WHEN** the resolved endpoint is an HTTPS sandbox or ephemeral instance such as `https://ls-<id>.sandbox.localstack.cloud`, whose TLS certificate is a single-label wildcard covering neither `s3.<id>.sandbox…` nor `<bucket>.<id>.sandbox…`
- **THEN** lstk directs S3 at the base host with path style, the TLS handshake succeeds, and an asset-bearing `cdk deploy` publishes and completes
- **AND** lstk does not derive an `s3.`-prefixed S3 endpoint, which would otherwise fail the handshake with `tlsv1 alert internal error` before any S3 request is sent

#### Scenario: Assets publish against a non-loopback endpoint host

- **WHEN** the resolved endpoint host is an ordinary hostname that is neither a loopback literal (`localhost`, `127.*`, `::1`) nor virtual-host-capable — for example `http://localstack:4566` — and the user runs a `cdk deploy` that publishes file assets
- **THEN** the asset uploads address the bucket in the request path rather than as a host prefix, and the deploy succeeds

#### Scenario: Caller-set AWS_ENDPOINT_URL_S3 suppresses the default

- **WHEN** `AWS_ENDPOINT_URL_S3` is set in the caller's environment
- **THEN** lstk does not set `CDK_S3_FORCE_PATH_STYLE` in the subprocess environment
- **AND** the caller's `AWS_ENDPOINT_URL_S3` value is still forwarded to the `cdk` subprocess as it is today

#### Scenario: Caller-set CDK_S3_FORCE_PATH_STYLE is overridden

- **WHEN** `CDK_S3_FORCE_PATH_STYLE` is set to any value in the caller's environment — including `0` and the empty string — and `AWS_ENDPOINT_URL_S3` is not set
- **THEN** the `cdk` subprocess receives `CDK_S3_FORCE_PATH_STYLE=1`, not the caller's value

#### Scenario: Caller-set CDK_S3_FORCE_PATH_STYLE is stripped on the suppressed path

- **WHEN** the caller sets both `AWS_ENDPOINT_URL_S3` and `CDK_S3_FORCE_PATH_STYLE`
- **THEN** `CDK_S3_FORCE_PATH_STYLE` is absent from the `cdk` subprocess environment
- **AND** setting it alongside the endpoint override is therefore not a way to force path style on that path

#### Scenario: CDK older than 2.1138.0 keeps today's behavior

- **WHEN** the resolved `cdk` binary reports a version at or above the 2.177.0 floor but below 2.1138.0, so it does not recognize `CDK_S3_FORCE_PATH_STYLE`
- **THEN** lstk does not set `CDK_S3_FORCE_PATH_STYLE` at all, and derives `AWS_ENDPOINT_URL_S3` with the `s3.` host prefix for virtual-host-capable hosts exactly as it does today
- **AND** an asset-bearing `cdk deploy` against a local emulator continues to succeed, as it did before this change

#### Scenario: The version gate needs no extra subprocess

- **WHEN** lstk runs any CDK command
- **THEN** it invokes `cdk --version` once, and uses that single result for both the minimum-version check and the addressing-pair selection
