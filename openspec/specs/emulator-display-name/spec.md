# emulator-display-name Specification

## Purpose

Defines how lstk names a locally running emulator in human-readable status, start and stop output, so the name matches what the container actually runs rather than only the type it was started as.

## Requirements

### Requirement: A locally running Fusion emulator is named without a product

When lstk names a running emulator container in human-readable output, it SHALL call it "LocalStack Emulator" if the container's environment contains `RUNTIME_COMPONENTS=fusion`, whatever `type` the config or the `--type` flag gave it. The check SHALL read the running container's environment, not the image's, so a tag that has moved since the container started does not change the answer. A container without that entry, or whose environment cannot be read, SHALL keep its per-type name ("LocalStack AWS Emulator", "LocalStack Azure Emulator", "LocalStack Snowflake Emulator").

This applies to:
- the `lstk status` "is running" line;
- the "already running" notice that `lstk start` (and bare `lstk`) shows when the emulator is up;
- the "stopped" message of `lstk stop`;
- the "… is running on port …" errors that `lstk start` shows when another container occupies the port, for the container found there.

Machine-readable output (`--json`) SHALL keep its `type` fields unchanged.

#### Scenario: Status of a Fusion container started as Azure

- **WHEN** a Fusion container started with `lstk start --type azure` is running and the user runs `lstk status` without an endpoint URL
- **THEN** the output reads "LocalStack Emulator is running", followed by the container name, version and uptime, and does not say "Azure" or "AWS"

#### Scenario: Status of a Fusion container started as AWS

- **WHEN** a Fusion container started with the AWS type is running and the user runs `lstk status`
- **THEN** the output reads "LocalStack Emulator is running"

#### Scenario: Status of a container that is not Fusion

- **WHEN** a `localstack-pro:2026.11` container (no `RUNTIME_COMPONENTS=fusion`) started as AWS is running and the user runs `lstk status`
- **THEN** the output reads "LocalStack AWS Emulator is running", as before this change

#### Scenario: Starting when a Fusion emulator is already up

- **WHEN** a Fusion container is running and the user runs `lstk start` with the matching config
- **THEN** the "already running" notice names it "LocalStack Emulator"

#### Scenario: Stopping a Fusion emulator

- **WHEN** a Fusion container is running and the user runs `lstk stop`
- **THEN** the stop message names it "LocalStack Emulator"

#### Scenario: JSON status keeps the configured type

- **WHEN** a Fusion container started with `--type azure` is running and the user runs `lstk status --json`
- **THEN** the emulator's `type` field is `azure`, as before this change
