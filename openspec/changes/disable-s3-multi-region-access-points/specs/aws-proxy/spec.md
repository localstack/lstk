## ADDED Requirements

### Requirement: Multi-Region Access Point ARNs are refused

When `lstk aws` resolves an emulator endpoint, the system SHALL set `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true` in the `aws` subprocess environment, replacing any user value, because S3's endpoint rules send MRAP ARNs to `s3-global.amazonaws.com` regardless of `--endpoint-url`. When no endpoint is resolved (e.g. `--help`) the variable is left unchanged.

#### Scenario: An MRAP call fails locally

- **WHEN** the user runs `lstk aws s3api list-objects-v2 --bucket arn:aws:s3::123456789012:accesspoint/x.mrap` against an emulator
- **THEN** the `aws` subprocess environment contains `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true`, and the CLI rejects the ARN without sending a request

#### Scenario: A user value is overridden

- **WHEN** the environment sets `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=false` and the user runs an `lstk aws` command against an emulator, with or without a `localstack` profile
- **THEN** the `aws` subprocess receives `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true`

#### Scenario: Help changes nothing

- **WHEN** the environment sets `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=false` and the user runs `lstk aws --help`
- **THEN** the `aws` subprocess receives it unchanged
