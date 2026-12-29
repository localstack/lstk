## ADDED Requirements

### Requirement: Enumerated, stable error codes
Every `error.code` value emitted in a JSON envelope SHALL be one of a fixed, documented set of `SCREAMING_SNAKE_CASE` string constants. lstk SHALL NOT emit a free-text or ad hoc string as `error.code`; a code not yet covering some failure mode SHALL fall back to `INTERNAL_ERROR` rather than inventing an undocumented one at the call site. The full set, as of this change:

| Code | Meaning | Retryable | Category |
|---|---|---|---|
| `RUNTIME_UNAVAILABLE` | The container runtime (`internal/runtime.Runtime` — Docker today; Podman, Rancher Desktop, Finch, or Kubernetes are architecturally anticipated but not yet implemented) is unreachable or unhealthy | Yes | `RUNTIME` |
| `IMAGE_PULL_FAILED` | Pulling the emulator image failed and no usable local image exists | Yes | `RUNTIME` |
| `EMULATOR_NOT_RUNNING` | The targeted emulator is not currently running | No | `EMULATOR` |
| `EMULATOR_ALREADY_RUNNING` | An emulator is already running where the command expected it not to be | No | `EMULATOR` |
| `EMULATOR_WRONG_TYPE` | The command requires a specific emulator type but a different one is configured/running | No | `EMULATOR` |
| `EMULATOR_NOT_CONFIGURED` | No container of the requested type exists in the resolved config | No | `EMULATOR` |
| `EMULATOR_START_FAILED` | The emulator failed to reach a healthy state after starting | Yes | `EMULATOR` |
| `AUTH_REQUIRED` | The operation needs a LocalStack auth token and none is available | No | `AUTH` |
| `AUTH_LOGIN_FAILED` | An authentication flow failed | Yes | `AUTH` |
| `CREDENTIALS_MISSING` | Required third-party credentials (e.g. AWS credentials for an S3 remote) could not be resolved | No | `AUTH` |
| `LICENSE_INVALID` | The platform rejected the configured license/token | No | `AUTH` |
| `LICENSE_UNSUPPORTED_TAG` | The configured image tag is not covered by the license | No | `AUTH` |
| `LICENSE_NOT_COVERED` | The token is valid but the plan does not include the requested emulator | No | `AUTH` |
| `SNAPSHOT_NOT_FOUND` | The referenced snapshot does not exist | No | `RESOURCE` |
| `SNAPSHOT_INVALID_REF` | The snapshot reference could not be parsed | No | `RESOURCE` |
| `SNAPSHOT_REMOTE_ERROR` | A platform or S3 remote call failed | Yes | `RESOURCE` |
| `SNAPSHOT_BUCKET_NOT_FOUND` | The pre-flight S3 bucket-existence check failed | No | `RESOURCE` |
| `CONFIG_INVALID` | The config file failed to parse or validate | No | `CONFIG` |
| `CONFIG_NOT_FOUND` | An explicit config path does not exist | No | `CONFIG` |
| `INTEGRATION_NOT_SET_UP` | A required one-time setup step (e.g. `lstk setup azure`) has not been run | No | `CONFIG` |
| `DEPENDENCY_MISSING` | A required external CLI (e.g. `az`) is not on `PATH` | No | `RUNTIME` |
| `DNS_RESOLUTION_REQUIRED` | A required hostname pattern does not resolve | No | `RUNTIME` |
| `PORT_CONFLICT` | A port lstk needs is already bound by something else | No | `RUNTIME` |
| `CONFIRMATION_REQUIRED` | A destructive action needs `--force` outside an interactive terminal | No | `USAGE` |
| `VALIDATION_ERROR` | A semantically invalid combination of flags/arguments was given | No | `USAGE` |
| `USAGE_ERROR` | Cobra-level flag or argument parsing failed | No | `USAGE` |
| `NOT_JSON_CAPABLE` | The requested command has not been annotated as JSON-capable | No | `USAGE` |
| `NETWORK_ERROR` | An unclassified network/transport failure occurred | Yes | `RUNTIME` |
| `UPDATE_EXTERNALLY_MANAGED` | `lstk update` refused to replace a binary it does not own (added by the `add-update-check-config` change) | No | `RUNTIME` |
| `CANCELLED` | The operation was interrupted (e.g. context cancellation via Ctrl+C) | Yes | `INTERNAL` |
| `INTERNAL_ERROR` | Unclassified or unexpected failure; the universal fallback | No | `INTERNAL` |
| `IAC_FILE_NOT_FOUND` | A required infrastructure-as-code file or directory does not exist or cannot be read (e.g. the workspace `lstk deploy detect --dir` was pointed at) | No | `IAC` |
| `IAC_NO_TOOL_DETECTED` | No IaC tool could be resolved for the workspace: nothing matched, and no `--tool` was given | No | `IAC` |
| `IAC_TOOL_AMBIGUOUS` | More than one IaC tool matched the workspace and no choice could be made (no `--tool`, and nobody to prompt) | No | `IAC` |
| `IAC_DEPLOY_FAILED` | A delegated deployment command (e.g. `terraform apply`) exited non-zero; the tool's own status is reported in `error.details` | No | `IAC` |
| `IAC_DEPLOY_IN_PROGRESS` | Another `lstk deploy` is already deploying the same directory; retry once it has finished | Yes | `IAC` |

#### Scenario: Error code is one of the documented constants
- **WHEN** any JSON-capable command emits an `error` object
- **THEN** `error.code` is exactly one of the documented string constants above

#### Scenario: Unmapped failure falls back to INTERNAL_ERROR
- **WHEN** a JSON-capable command hits a failure that has not been mapped to a specific code
- **THEN** `error.code` is `"INTERNAL_ERROR"`, not an invented or free-text value

### Requirement: Error objects carry a human message alongside the code
An `error` object SHALL include a `message` string suitable for human display, in addition to `code`. Scripts SHALL treat `message` as informational only and SHALL branch on `code`, since `message` text is not guaranteed to remain stable across versions.

#### Scenario: Error includes both code and message
- **WHEN** a JSON-capable command fails
- **THEN** the emitted `error` object has both a `code` field (stable) and a `message` field (human-readable, not guaranteed stable)

### Requirement: Error objects declare whether the failure is retryable
Every `error` object SHALL include a `retryable` boolean, a static property of `code` (the same code always carries the same value, per the table above) rather than something computed per failure instance. `retryable: true` SHALL mean the identical invocation might succeed later without any change to arguments or environment (e.g. a transient runtime/network hiccup); `retryable: false` SHALL mean the invocation will keep failing the same way until something about the request, config, or environment changes (e.g. a missing `--force`, an invalid reference, a validation error).

#### Scenario: A transient failure is marked retryable
- **WHEN** a JSON-capable command fails with `error.code: "RUNTIME_UNAVAILABLE"`
- **THEN** the error object has `"retryable": true`

#### Scenario: A failure requiring a different invocation is not marked retryable
- **WHEN** a JSON-capable command fails with `error.code: "VALIDATION_ERROR"` or `"CONFIRMATION_REQUIRED"`
- **THEN** the error object has `"retryable": false`

#### Scenario: retryable is consistent for a given code
- **WHEN** the same `error.code` is emitted by two different commands
- **THEN** both error objects report the same `retryable` value for that code

### Requirement: Error objects declare a coarse category, additive alongside code
Every `error` object SHALL include a `category` string, a static property of `code` (the same code always carries the same category, per the table above) drawn from a fixed, small set: `RUNTIME`, `EMULATOR`, `AUTH`, `RESOURCE`, `CONFIG`, `USAGE`, `INTERNAL`, `IAC`. `category` is additive: it exists so a caller that only wants to distinguish broad kinds of failure can switch on roughly 8 values instead of the full code list, without requiring `code` to change meaning or cardinality — `code` remains the primary, stable identifier for anything more specific, and every existing rule keyed on `code` (the exit-code reservations, `retryable`, every scenario elsewhere in this document) is unaffected by `category`'s presence.

#### Scenario: Category is one of the documented constants
- **WHEN** any JSON-capable command emits an `error` object
- **THEN** `error.category` is exactly one of `RUNTIME`, `EMULATOR`, `AUTH`, `RESOURCE`, `CONFIG`, `USAGE`, `INTERNAL`, or `IAC`

#### Scenario: Category is consistent for a given code
- **WHEN** the same `error.code` is emitted by two different commands
- **THEN** both error objects report the same `category` value for that code

#### Scenario: An unclassified failure's category matches its fallback code
- **WHEN** a JSON-capable command hits a failure that has not been mapped to a specific code (so `error.code` is `"INTERNAL_ERROR"`)
- **THEN** `error.category` is `"INTERNAL"`

### Requirement: Error actions are machine-usable
When an error has a suggested remediation (mirroring the plain-text `ErrorAction` used in interactive/plain rendering today), the JSON error object's `actions` array SHALL contain objects with a stable `id` slug and a literal `command` string, rather than a pre-formatted display line.

#### Scenario: Remediation is structured, not pre-formatted text
- **WHEN** an error such as `EMULATOR_NOT_RUNNING` has a suggested next step
- **THEN** `error.actions` contains at least one object of the form `{"id": "<slug>", "command": "<literal shell command>"}`, not a formatted string like `"==> Start LocalStack: lstk"`
