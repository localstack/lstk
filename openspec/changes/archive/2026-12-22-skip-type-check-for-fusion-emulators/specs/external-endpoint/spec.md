# Spec Delta

## MODIFIED Requirements

### Requirement: Emulator type detection for externally-managed endpoints

When an endpoint URL is resolved for a command that needs to know the emulator type (e.g. to enforce an AWS-only requirement, or to render it in `status`), the system SHALL determine the type by probing the endpoint's `/_localstack/health` (falling back to `/_localstack/info` when the health response lacks a `version` field) rather than reading a local config `type`. There SHALL be no manual override flag or config setting for the type — detection is the only mechanism.

When the health response's `services` contain both the `s3` key and the `Microsoft.Resources` key (exact, case-sensitive names), the system SHALL treat the endpoint as a Fusion emulator, which runs both the AWS and the Azure emulator, regardless of the `version` and of any other service keys. A Fusion endpoint SHALL be named "LocalStack Emulator" in human-readable output, and SHALL be handled as the AWS type wherever a single type is needed internally or in machine-readable output. Any other health response SHALL be classified and named exactly as before; the `version` SHALL NOT be used to recognize a Fusion emulator.

#### Scenario: Type detected from health probe

- **WHEN** an endpoint URL is resolved
- **THEN** lstk determines the emulator type by inspecting the endpoint's health/info response before proceeding

#### Scenario: Detection is inconclusive

- **WHEN** the endpoint's health/info response cannot be classified as aws, azure, or snowflake
- **THEN** the command fails with an actionable error stating that the emulator type could not be determined from the endpoint's health response, without suggesting a flag or setting to force a type

#### Scenario: Fusion emulator recognized from its services

- **WHEN** an endpoint's `/_localstack/health` lists both `s3` and `Microsoft.Resources` among its `services`, and a user runs `lstk status --endpoint-url <url>`
- **THEN** the output reads "LocalStack Emulator is running", without "AWS" or "Azure", and still shows the endpoint, the version and (when requested) the AWS resources

#### Scenario: Fusion status in JSON keeps a machine-readable type

- **WHEN** a user runs `lstk status --json --endpoint-url <url>` against a Fusion endpoint
- **THEN** the emulator's `type` field is `aws`, as it would be for an AWS-only endpoint

#### Scenario: Fusion health listing a Snowflake service is not Snowflake

- **WHEN** an endpoint's health lists `s3`, `Microsoft.Resources` and `snowflake` among its `services`, and a user runs `lstk status --endpoint-url <url>`
- **THEN** the output reads "LocalStack Emulator is running", not "LocalStack Snowflake Emulator is running"

#### Scenario: Snowflake image with a current version stays Snowflake

- **WHEN** an endpoint's health is `{"version": "2026.12.0+cf1805e", "edition": "pro", "services": {"snowflake": "available"}}`
- **THEN** lstk classifies it as the LocalStack Snowflake Emulator and does not treat it as a Fusion emulator

#### Scenario: Only one of the two keys is not Fusion

- **WHEN** an endpoint's health lists `s3` but not `Microsoft.Resources` (or other `Microsoft.*` keys without `Microsoft.Resources`), and a user runs `lstk status --endpoint-url <url>`
- **THEN** the output reads "LocalStack AWS Emulator is running", exactly as before this change

## ADDED Requirements

### Requirement: Emulator type requirements are waived for Fusion endpoints

A command that requires the AWS or the Azure emulator from an externally-managed endpoint (`az` requires Azure; `aws`, `terraform`/`tf`, `cdk`, `sam`, `reset`, and `inspect` require AWS) SHALL proceed against a Fusion endpoint without the type check. Against any other endpoint the system SHALL keep failing with the existing wrong-type error when the detected type does not match.

#### Scenario: lstk az runs against a Fusion endpoint

- **WHEN** a user runs `lstk az group list --endpoint-url <url>` and the endpoint's health lists both `s3` and `Microsoft.Resources`
- **THEN** lstk does not emit "lstk az requires the Azure emulator", and runs the Azure CLI against the endpoint

#### Scenario: AWS-only commands run against a Fusion endpoint whose health lists Snowflake

- **WHEN** a user runs `lstk aws s3 ls --endpoint-url <url>` and the endpoint's health lists `s3`, `Microsoft.Resources` and `snowflake`
- **THEN** lstk does not emit a wrong-type error and runs the AWS CLI against the endpoint

#### Scenario: lstk az still rejects an AWS-only endpoint

- **WHEN** a user runs `lstk az group list --endpoint-url <url>` and the endpoint's health lists AWS services but not `Microsoft.Resources`
- **THEN** the command fails with "lstk az requires the Azure emulator, but the endpoint at <url> is a LocalStack AWS Emulator"

#### Scenario: AWS commands still reject the Snowflake image

- **WHEN** a user runs `lstk aws s3 ls --endpoint-url <url>` and the endpoint's health lists only `snowflake`, with version `2026.12.0+cf1805e`
- **THEN** the command fails with "lstk aws requires the AWS emulator, but the endpoint at <url> is a LocalStack Snowflake Emulator"
