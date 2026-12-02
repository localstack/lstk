## ADDED Requirements

### Requirement: Endpoint for helper clients

When `lstk aws` resolves an emulator endpoint, the system SHALL set `AWS_ENDPOINT_URL` to it and `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=false` in the `aws` subprocess environment, replacing user values, so helper clients that never receive `--endpoint-url` (e.g. in `s3 cp --source-region`) reach the emulator too. When no endpoint is resolved (e.g. `--help`) these variables are left unchanged.

#### Scenario: Helper clients get the emulator endpoint

- **WHEN** the user runs `lstk aws lambda-web deploy` against an emulator, with `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=true` in the environment
- **THEN** the `aws` subprocess environment contains `AWS_ENDPOINT_URL` set to the emulator endpoint and `AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=false`

#### Scenario: A services section in the profile does not win

- **WHEN** the active profile has a `services` section setting an S3 `endpoint_url` and the user runs `lstk aws s3 cp s3://a/b s3://c/d --source-region us-west-2` against an emulator
- **THEN** the helper client for the source bucket reaches the emulator, because the AWS CLI ranks `AWS_ENDPOINT_URL` above the config file

### Requirement: Service-specific endpoint variables are removed

When `lstk aws` resolves an emulator endpoint, the system SHALL remove from the `aws` subprocess environment every variable whose name starts with `AWS_ENDPOINT_URL_` (e.g. `AWS_ENDPOINT_URL_S3`), matching case-insensitively, because the AWS CLI ranks these above `AWS_ENDPOINT_URL`. When no endpoint is resolved they are left unchanged.

#### Scenario: A service-specific endpoint variable is removed

- **WHEN** the environment sets `AWS_ENDPOINT_URL_S3=http://s3.example.test:4566` and the user runs `lstk aws s3 cp s3://a/b s3://c/d --source-region us-west-2` against an emulator
- **THEN** the `aws` subprocess does not receive `AWS_ENDPOINT_URL_S3`, and the helper client for the source bucket reaches the emulator

#### Scenario: The localstack profile path behaves the same

- **WHEN** a `localstack` AWS profile is configured and the environment sets `AWS_ENDPOINT_URL_CLOUDFORMATION`
- **THEN** the `aws` subprocess does not receive it

#### Scenario: Help changes nothing

- **WHEN** the environment sets `AWS_ENDPOINT_URL_S3` and the user runs `lstk aws --help`
- **THEN** the `aws` subprocess receives `AWS_ENDPOINT_URL_S3` unchanged
