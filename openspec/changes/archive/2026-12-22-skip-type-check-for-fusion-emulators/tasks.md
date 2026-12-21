# Tasks

## 1. Failing end-to-end tests for the endpoint path (red)

- [x] 1.1 In `test/integration/endpoint_url_test.go`, add health-server helpers built from the captured payloads: `fusionHealthServer` (version `2026.12.0`, services including `s3`, `sqs` and `Microsoft.Resources`, `Microsoft.Storage`), a variant that also lists `snowflake`, and `snowflake2026HealthServer` (`{"version":"2026.12.0+cf1805e","edition":"pro","services":{"snowflake":"available"}}`). Verify they compile with `go vet ./...` in `test/integration`.
- [x] 1.2 Add a test running `lstk az group list --endpoint-url <fusion>` with a fake `az` on PATH; assert exit 0, the fake `az` output appears, and no "requires the Azure emulator" text. Run `make test-integration RUN=<name>` and confirm it fails with today's wrong-type error.
- [x] 1.3 Add a table test against the Snowflake-listing Fusion server for `aws s3 ls`, `terraform plan`, `sam deploy`, `reset --force`, `inspect enable`, asserting no wrong-type error (for proxies, the fake tool's `ARGS:` output; for `reset`/`inspect`, that the request reached the mock). Confirm it fails today.
- [x] 1.4 Add status tests against both Fusion servers: `lstk status --endpoint-url <fusion>` prints "LocalStack Emulator is running" and no "AWS"/"Snowflake" in that line; `lstk status --json --endpoint-url <fusion>` reports `type` `aws`. Confirm the text test fails today ("LocalStack AWS Emulator is running" / "LocalStack Snowflake Emulator is running").
- [x] 1.5 Add regression cases that pass before and after: `lstk aws s3 ls` against `snowflake2026HealthServer` fails with "lstk aws requires the AWS emulator, but the endpoint at <url> is a LocalStack Snowflake Emulator"; `lstk az group list` against an AWS server listing `Microsoft.Storage` but not `Microsoft.Resources` fails with the Azure wrong-type error; `lstk status` against that server still prints "LocalStack AWS Emulator is running". `TestEndpointURLWrongTypeErrorNamesEmulatorOnce` must stay green.

## 2. Fusion detection and naming in the endpoint package

- [x] 2.1 Add the Fusion predicate on the health `services`: both `s3` and `Microsoft.Resources` present (exact keys, any value). Give it a short doc comment stating why both keys are required and why the version is not used. Cover in `internal/endpoint/target_test.go`: the Fusion payload, Fusion plus `snowflake`, the Snowflake 2026.12 payload, `s3` alone, `Microsoft.Resources` alone, `s3` with `Microsoft.Storage` only, and a lowercase `microsoft.resources` (not Fusion). Verify with `go test ./internal/endpoint/`.
- [x] 2.2 Add the product-neutral name ("LocalStack Emulator") in `internal/config` next to `EmulatorType.DisplayName`, with a unit test. Verify with `go test ./internal/config/`.
- [x] 2.3 Add `Fusion bool`, `Serves(config.EmulatorType) bool` (`Type == t`, or Fusion and `t` is AWS or Azure) and `DisplayName()` (the product-neutral name when Fusion, else `Type.DisplayName()`) to `Target`. In `probeType`, check the predicate right after the health response decodes and before the `version` branch, returning AWS with `Fusion` set. Unit-test that the Fusion payload yields Type AWS, `Serves` true for AWS and Azure and false for Snowflake, and `DisplayName()` "LocalStack Emulator"; that the Snowflake 2026.12 payload yields Snowflake; and that the existing `3.0.2` and Azure `/_localstack/info` cases are unchanged. Verify with `go test ./internal/endpoint/`.

## 3. Use the endpoint results at the command boundary

- [x] 3.1 Replace `target.Type != config.EmulatorX` with `!target.Serves(config.EmulatorX)` in `cmd/az.go`, `cmd/aws.go`, `cmd/terraform.go`, `cmd/cdk.go`, `cmd/sam.go`, `cmd/reset.go`, `cmd/inspect.go`, keeping each error message unchanged.
- [x] 3.2 In `StatusExternal` (`internal/container/status.go`), name the emulator with `target.DisplayName()`; leave the client choice, resource listing and JSON `type` on `target.Type`. Verify all group 1 tests pass (`make test-integration RUN='Fusion|WrongType|StatusEndpointURL'`).

## 4. Name a local Fusion container

- [x] 4.1 Write the failing tests first. In `internal/container`, unit-test with the mock runtime that `Status`, `emitAlreadyRunning`, `Stop` and the port-conflict errors (`start.go` and `emulator_type.go`) name a container "LocalStack Emulator" when `ContainerEnv` returns `RUNTIME_COMPONENTS=fusion`, keep the per-type name when it does not or when `ContainerEnv` errors, and leave `EmulatorStatusEvent.Type` / `EmulatorStoppedEvent.Type` unchanged. Confirm they fail with `go test ./internal/container/`.
- [x] 4.2 Add an end-to-end test in `test/integration` (Docker-backed, not parallel): run a stand-in image carrying `RUNTIME_COMPONENTS=fusion` and the `--type azure` label as `localstack-azure` (the `TestUnifiedImageStartedAsAzureIsNotMistakenForAWS` pattern, so no auth token or real image is needed), then assert `lstk status` prints "LocalStack Emulator is running", `status --json` keeps `type` `azure`, `lstk start` says "LocalStack Emulator is already running", and `lstk stop` names "LocalStack Emulator". Confirm it fails before 4.3.
- [x] 4.3 Add a helper in `internal/container` that names a running container from `rt.ContainerEnv` (product-neutral name for `RUNTIME_COMPONENTS=fusion`, else the given type's `DisplayName()`, falling back to the latter on error), with a short doc comment on why it reads the container env rather than the image env. Use it at the four call sites. Verify 4.1 and 4.2 pass.

## 5. Documentation and integration checks

- [x] 5.1 Update `CLAUDE.md`: in "Targeting an External Emulator", a Fusion endpoint (health lists `s3` and `Microsoft.Resources`) is named "LocalStack Emulator", handled as AWS internally, and skips the AWS/Azure type requirement; near the `--type` / `--image` paragraph, a local container with `RUNTIME_COMPONENTS=fusion` is named "LocalStack Emulator" in status, start and stop. Verify the wording matches both spec deltas.
- [x] 5.2 Run `make lint`, `make test`, and `openspec validate skip-type-check-for-fusion-emulators --strict`; all pass.
