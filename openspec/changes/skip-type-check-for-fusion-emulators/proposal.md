# Proposal

## Why

LocalStack "Fusion" images run the AWS, Azure and other emulators in one container. lstk still treats every emulator as a single product, which breaks Fusion in two visible ways:

- When lstk targets a Fusion emulator through `--endpoint-url` / `LSTK_ENDPOINT_URL` / `AWS_ENDPOINT_URL`, it probes `/_localstack/health`, sees AWS service keys, classifies the endpoint as AWS, and `lstk az` then refuses with "lstk az requires the Azure emulator, but the endpoint at … is a LocalStack AWS Emulator", even though the emulator serves Azure.
- Status, start and stop name one product. `lstk status` says "LocalStack AWS Emulator is running" for a Fusion emulator started with `--type azure` (through an endpoint URL), or "LocalStack Azure Emulator" for one that also serves AWS (through local Docker). Both mislead.

## What Changes

- The endpoint probe recognizes a Fusion emulator when its health `services` list both `s3` and `Microsoft.Resources`. The version is not used: the Snowflake image reports the same 2026.12 version as Fusion.
- For a Fusion endpoint, the AWS and Azure command requirements (`az` needs Azure; `aws`, `terraform`/`tf`, `cdk`, `sam`, `reset`, `inspect` need AWS) are skipped instead of compared against one classified type.
- A Fusion emulator is named "LocalStack Emulator", with no product, in human-readable status, start and stop output, on both the endpoint path and the local Docker path. Locally, lstk recognizes Fusion from `RUNTIME_COMPONENTS=fusion` in the running container's environment.
- Internally a Fusion endpoint keeps the AWS type for what needs a single type (the status version and resource client, snapshot emulator selection). Machine-readable `type` fields are unchanged.
- Emulators that are not Fusion go through the existing probe and naming unchanged, including the Snowflake image and the wrong-type errors.

### Out of scope

The AWS-only commands on the local Docker path (`reset`, `inspect`, snapshot auto-load) still pick their container from the config `type`, so they refuse a Fusion container started with `--type azure`. That is a separate change.

## Capabilities

### New Capabilities

- `emulator-display-name`: how lstk names a locally running emulator in human-readable status, start and stop output, including the product-neutral name for a Fusion emulator.

### Modified Capabilities

- `external-endpoint`: emulator type detection gains Fusion recognition from the health services, a Fusion endpoint is named "LocalStack Emulator", and AWS/Azure command type requirements are waived for it.

## Impact

- `internal/config`: a product-neutral display name alongside `EmulatorType.DisplayName`.
- `internal/endpoint/target.go`: `probeType` / `Target` gain Fusion detection, a "serves type" check and a display name.
- `cmd/az.go`, `cmd/aws.go`, `cmd/terraform.go`, `cdk.go`, `sam.go`, `reset.go`, `inspect.go`: switch from `target.Type != X` to the serves check.
- `internal/container/status.go`, `start.go`, `stop.go`, `emulator_type.go`: name the emulator from the running container (via `runtime.ContainerEnv`) instead of the config type alone.
- Tests: `internal/endpoint/target_test.go`, `internal/container` unit tests, `test/integration/endpoint_url_test.go`, and status/start/stop integration tests.
- Local Docker discovery (`container.ResolveRunningServing`) is not changed: it already sends AWS and Azure requests to a container started as either type.
