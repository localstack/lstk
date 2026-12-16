# extension-runtime-context Specification

## Purpose

Define the versioned contract by which lstk passes runtime context — resolved emulator endpoint and type, config directory, auth token, and resolved global-flag state — to an extension process, so extensions can talk to the emulator and the LocalStack platform and honor lstk's global flags without re-implementing discovery, config resolution, or auth.

## Requirements

### Requirement: Versioned JSON context contract

lstk SHALL pass runtime context to an extension through exactly two environment variables: `LSTK_EXT_API_VERSION`, set to the integer version of the contract it implements, and `LSTK_EXT_CONTEXT`, a single JSON object carrying the resolved context (config directory, auth token, resolved global-flag state, and running emulators). The version is kept as a flat scalar — outside the JSON payload — so an extension can read it before parsing the object.

The two concerns of detecting *additive* fields and guarding against *breaking* changes are handled separately:

- `LSTK_EXT_API_VERSION` SHALL be incremented **only** when a field is removed or repurposed (a breaking change). Adding a field SHALL NOT increment it. An extension uses the version to refuse a contract generation it does not understand (a version higher than it was built for).
- Additive fields SHALL be detected by an extension through their **presence in the JSON object**, not through the version number — since the version does not change when a field is added, it cannot signal a new field's availability.
- Any field added after version 1 SHALL be distinguishable when absent (omitted, null, or otherwise not a zero value indistinguishable from "not provided"), so an extension running against an older lstk that omits the field can tell it apart from a newer lstk that provides it.

lstk SHALL NOT require the extension to parse lstk's own config files.

#### Scenario: API version is advertised

- **WHEN** lstk invokes any extension
- **THEN** the extension's environment includes `LSTK_EXT_API_VERSION` set to the current contract version

#### Scenario: Context is a single JSON object

- **WHEN** lstk invokes any extension
- **THEN** the extension's environment includes `LSTK_EXT_CONTEXT` containing a JSON object the extension can decode to obtain the config directory, auth token (when present), non-interactive state, and the list of running emulators, without reading lstk's TOML config

#### Scenario: A newly added field is detected by presence, not version

- **WHEN** a later lstk adds a new optional field to `LSTK_EXT_CONTEXT` without incrementing `LSTK_EXT_API_VERSION`
- **THEN** an extension determines the field's availability by checking for its presence in the decoded object
- **AND** an older lstk that omits the field is distinguishable from a newer lstk that provides it

### Requirement: lstk owns the LSTK_EXT_ namespace conveyed to the extension

lstk SHALL strip any inherited `LSTK_EXT_*` variables from the environment it passes to an extension before adding its own, so every `LSTK_EXT_*` variable an extension observes originates from the current lstk invocation rather than the user's shell or a parent process. This holds even though `LSTK_EXT_API_VERSION` and `LSTK_EXT_CONTEXT` are always set (and would override an inherited value anyway): the guarantee extends to `LSTK_EXT_*` names lstk does not set.

#### Scenario: Stray inherited contract variables do not reach the extension

- **WHEN** the environment already contains an `LSTK_EXT_*` variable (e.g. a user-exported `LSTK_EXT_CONTEXT` or a leftover from a nested invocation)
- **THEN** the extension does not observe that inherited value; it sees only the `LSTK_EXT_*` variables lstk resolved for this invocation

### Requirement: Running emulators are provided as a JSON array

The `LSTK_EXT_CONTEXT` object SHALL include an `emulators` array, with one entry per LocalStack emulator currently running, so an extension can work against every running emulator rather than a single one. Each entry SHALL carry the emulator `type` (e.g. `aws`, `snowflake`, `azure`), the `endpoint` (a full URL resolved with the same discovery and host resolution used by built-in commands), and the `port`. When no emulator is running, `emulators` SHALL be an empty array (`[]`), not omitted, so an extension always decodes a list. A container started as Azure SHALL also get an `aws` entry on the same port, since current images run both; lstk does not check the image.

The `endpoint` SHALL be the URL at which that emulator type is served, built from the resolved `host:port`:

- `aws`: `http://<host>:<port>`
- `snowflake`: `http://snowflake.<host>:<port>`, the same URL lstk prints as the Snowflake endpoint after starting the emulator
- `azure`: `https://azure.<host>:<port>`, the same URL `lstk az` and `lstk setup azure` target

When the resolved host is an IP address (for example because the `localhost.localstack.cloud` DNS check failed, or `LOCALSTACK_HOST` names an IP), lstk SHALL NOT add a subdomain, since a subdomain of an IP address is not a valid host. The `endpoint` SHALL then be `<scheme>://<host>:<port>`, keeping the type's scheme. The extension is still executed.

#### Scenario: Single emulator provided when one is running

- **WHEN** an AWS emulator is running and lstk invokes an extension
- **THEN** `LSTK_EXT_CONTEXT.emulators` contains one entry with `type` `aws` and `endpoint` set to the resolved emulator URL

#### Scenario: Multiple emulators provided when several are running

- **WHEN** an AWS emulator and a Snowflake emulator are both running and lstk invokes an extension
- **THEN** `LSTK_EXT_CONTEXT.emulators` contains an entry for each, distinguished by `type`

#### Scenario: Empty array when no emulator running

- **WHEN** no emulator is running and lstk invokes an extension
- **THEN** `LSTK_EXT_CONTEXT.emulators` is an empty array
- **AND** the extension is still executed

#### Scenario: AWS endpoint has no subdomain

- **WHEN** an AWS emulator is running on host port 4566, the resolved host is `localhost.localstack.cloud`, and lstk invokes an extension
- **THEN** the `aws` entry's `endpoint` is `http://localhost.localstack.cloud:4566`

#### Scenario: Snowflake endpoint carries the snowflake subdomain

- **WHEN** a Snowflake emulator is running on host port 4566, the resolved host is `localhost.localstack.cloud`, and lstk invokes an extension
- **THEN** the `snowflake` entry's `endpoint` is `http://snowflake.localhost.localstack.cloud:4566`

#### Scenario: Azure endpoint carries the azure subdomain and https

- **WHEN** an Azure emulator is running on host port 4566, the resolved host is `localhost.localstack.cloud`, and lstk invokes an extension
- **THEN** the `azure` entry's `endpoint` is `https://azure.localhost.localstack.cloud:4566`

#### Scenario: No subdomain is added to an IP host

- **WHEN** a Snowflake or Azure emulator is running on host port 4566, the resolved host is `127.0.0.1`, and lstk invokes an extension
- **THEN** the `snowflake` entry's `endpoint` is `http://127.0.0.1:4566`
- **AND** the `azure` entry's `endpoint` is `https://127.0.0.1:4566`
- **AND** the extension is still executed

### Requirement: Auth token and config directory are provided

When the user is authenticated, lstk SHALL include the resolved auth token as the `authToken` field of `LSTK_EXT_CONTEXT` so the extension can call the emulator and the LocalStack platform on the user's behalf. lstk SHALL include the resolved lstk config directory as the `configDir` field. When no auth token is available, lstk SHALL omit the `authToken` field rather than setting an empty value.

#### Scenario: Auth token passed when available

- **WHEN** the user has a resolved auth token and invokes an extension
- **THEN** `LSTK_EXT_CONTEXT.authToken` is set to that token

#### Scenario: Auth token omitted when unauthenticated

- **WHEN** no auth token can be resolved and lstk invokes an extension
- **THEN** `LSTK_EXT_CONTEXT` has no `authToken` field
- **AND** the extension is still executed

#### Scenario: Config directory always provided

- **WHEN** lstk invokes any extension
- **THEN** `LSTK_EXT_CONTEXT.configDir` is set to the resolved lstk config directory

### Requirement: Resolved global flags are conveyed

lstk SHALL parse its own global flags (for example `--non-interactive`) when they appear before the extension command name, resolve them, and convey the resulting state to the extension as fields of `LSTK_EXT_CONTEXT` rather than forwarding the flags on the extension's command line. In particular, lstk SHALL set the `nonInteractive` field to true when the session is non-interactive (the user passed `--non-interactive` or the standard output is not a TTY). Each lstk global flag that affects runtime behavior SHALL be conveyed as a field of the context object; adding a new field is an additive change under `LSTK_EXT_API_VERSION`. lstk SHALL NOT include its global flags in the arguments forwarded to the extension.

#### Scenario: Non-interactive flag conveyed via context

- **WHEN** a user runs `lstk --non-interactive hello --foo` and `lstk-hello` is resolvable
- **THEN** `LSTK_EXT_CONTEXT.nonInteractive` is true
- **AND** the extension is invoked with only `--foo` (the `--non-interactive` global flag is not forwarded on its command line)

#### Scenario: Non-interactive inferred from a non-TTY

- **WHEN** lstk invokes an extension and standard output is not a terminal
- **THEN** `LSTK_EXT_CONTEXT.nonInteractive` is true even if `--non-interactive` was not passed

### Requirement: Host environment is preserved

lstk SHALL pass the user's existing environment through to the extension and only add or override the `LSTK_EXT_` variables defined by this contract, so extensions inherit the user's `PATH`, locale, and tool configuration.

#### Scenario: Existing environment inherited

- **WHEN** the user has `HTTP_PROXY` set and invokes an extension
- **THEN** the extension's environment still contains `HTTP_PROXY`
- **AND** also contains the `LSTK_EXT_API_VERSION` and `LSTK_EXT_CONTEXT` variables

### Requirement: Extension invocations are recorded in product telemetry

lstk SHALL record each invocation of a **resolved** extension as a product-telemetry command event (the same `lstk_command` event stream that built-in commands use, which flows to lstk's analytics pipeline), identifying the extension — for example a command name of the form `ext:<name>` — and carrying the invocation's duration and exit code. This is distinct from the OpenTelemetry tracing span lstk may also open for the invocation; the product-telemetry event is the one that reaches the data warehouse. Recording SHALL respect the same opt-out as all lstk telemetry: when telemetry is disabled, lstk SHALL emit nothing.

lstk SHALL NOT mislabel an extension invocation as a different command (e.g. the bare-root `start` event), and SHALL NOT record an unresolved command (one with no matching extension) as an extension invocation. lstk SHALL NOT inject trace context into the extension process in this change (an extension's own spans nesting under lstk's trace is deferred and would be an additive change).

#### Scenario: Resolved extension invocation is recorded with its identity

- **WHEN** telemetry is enabled and lstk dispatches to a resolved extension `deploy`
- **THEN** lstk records a command event identifying the extension (e.g. `ext:deploy`) with the invocation's duration and exit code
- **AND** the event is not labeled as the `start` command

#### Scenario: Unknown command is not recorded as an extension

- **WHEN** lstk is invoked with a name that resolves to no extension
- **THEN** lstk records no extension command event for it

#### Scenario: Nothing recorded when telemetry disabled

- **WHEN** telemetry is disabled and lstk dispatches to an extension
- **THEN** lstk emits no telemetry for the invocation
- **AND** the extension still runs and its exit code still propagates

### Requirement: The telemetry session id is conveyed for correlation

lstk SHALL include its telemetry session id for the current invocation as the `sessionId` field of `LSTK_EXT_CONTEXT`, so an extension that emits its own product telemetry can join it to the `ext:<name>` command event lstk records for the same invocation (see "Extension invocations are recorded in product telemetry"). The conveyed value SHALL be the same session id carried on the events lstk itself emits for that invocation, so the join is exact rather than inferred from a machine identifier and event timestamps.

When lstk's telemetry is disabled, there is no session to correlate: lstk SHALL omit the `sessionId` field rather than conveying an empty value. An extension therefore cannot distinguish a telemetry-disabled lstk from an lstk released before this field existed — both present as absence. This ambiguity is accepted: both cases mean no correlation is available, and an extension SHALL treat absence as such (for example by generating its own identifier) rather than requiring the field.

This field is additive: `LSTK_EXT_API_VERSION` SHALL NOT be incremented for it, and extensions SHALL detect it by presence, per the "Versioned JSON context contract" requirement. lstk SHALL NOT change the events it emits as part of conveying this value, and SHALL NOT require the extension to emit telemetry at all.

#### Scenario: Session id conveyed and matching lstk's own event

- **WHEN** telemetry is enabled and lstk dispatches to a resolved extension `deploy`
- **THEN** `LSTK_EXT_CONTEXT.sessionId` is set to lstk's session id for that invocation
- **AND** it equals the session id carried on the `ext:deploy` command event lstk records for the same invocation

#### Scenario: Session id omitted when telemetry is disabled

- **WHEN** telemetry is disabled and lstk dispatches to an extension
- **THEN** `LSTK_EXT_CONTEXT` has no `sessionId` field (it is absent, not present with an empty value)
- **AND** the extension still runs and its exit code still propagates

#### Scenario: Adding the field does not change the contract version

- **WHEN** an extension built against contract version 1 is invoked by an lstk that conveys `sessionId`
- **THEN** `LSTK_EXT_API_VERSION` is still `1`
- **AND** the extension runs unmodified, ignoring the field it does not know about

### Requirement: The resolved endpoint URL is conveyed verbatim

lstk SHALL include the endpoint URL it was asked to target for the current invocation as the `endpointUrl` field of `LSTK_EXT_CONTEXT`, resolved with lstk's own source precedence: the `--endpoint-url` flag, then `LSTK_ENDPOINT_URL`, then `AWS_ENDPOINT_URL`. Applying that precedence is the only processing lstk performs: it SHALL convey the winning value verbatim and SHALL NOT validate, normalize, or probe it. A malformed or unreachable value SHALL reach the extension unchanged and SHALL NOT fail the dispatch, so that an extension diagnosing a broken endpoint can observe exactly what the user set.

When no endpoint source is set the invocation targets the default local emulator: lstk SHALL omit the `endpointUrl` field rather than conveying an empty value. This field is independent of `emulators`, which continues to report emulators found by local Docker discovery; lstk SHALL NOT derive one from the other, and SHALL NOT reject the dispatch because an endpoint source is set.

This field is additive: `LSTK_EXT_API_VERSION` SHALL NOT be incremented for it, and extensions SHALL detect it by presence, per the "Versioned JSON context contract" requirement.

#### Scenario: Endpoint URL conveyed from each source, in precedence order

- **WHEN** `lstk --endpoint-url http://localhost:4566 deploy` is invoked
- **THEN** `LSTK_EXT_CONTEXT.endpointUrl` is `http://localhost:4566`
- **AND** the same value is conveyed when it comes from `LSTK_ENDPOINT_URL` or from `AWS_ENDPOINT_URL` instead
- **AND** when more than one source is set, the flag wins over `LSTK_ENDPOINT_URL`, which wins over `AWS_ENDPOINT_URL`

#### Scenario: An unusable value is conveyed unchanged rather than rejected

- **WHEN** the resolved endpoint source holds a value that is malformed, or well-formed but unreachable
- **THEN** `LSTK_EXT_CONTEXT.endpointUrl` holds that value byte for byte, with no normalization applied
- **AND** the extension still runs and its exit code still propagates

#### Scenario: Endpoint URL omitted when no source is set

- **WHEN** no endpoint flag or environment variable is set and lstk dispatches to an extension
- **THEN** `LSTK_EXT_CONTEXT` has no `endpointUrl` field (it is absent, not present with an empty value)
- **AND** `emulators` still reports emulators discovered through local Docker, unaffected

#### Scenario: Adding the field does not change the contract version

- **WHEN** an extension built against contract version 1 is invoked by an lstk that conveys `endpointUrl`
- **THEN** `LSTK_EXT_API_VERSION` is still `1`
- **AND** the extension runs unmodified, ignoring the field it does not know about

### Requirement: The anonymized machine id is conveyed for correlation

lstk SHALL include its anonymized machine identity as the `machineId` field of `LSTK_EXT_CONTEXT`, so an extension that emits its own product telemetry reports the same machine as lstk without re-deriving it. The conveyed value SHALL be the identifier lstk stamps on the events it emits for that invocation — the identity check is normative, not incidental: an independently-derived but equal-looking value does not satisfy this requirement, because the derivation can fall back differently and report one machine as two.

lstk SHALL convey the prepared, anonymized value (the salted hash) and SHALL NOT convey the underlying Docker daemon id, `/etc/machine-id`, or any other raw machine identifier.

When lstk's telemetry is disabled it computes no machine identity: lstk SHALL omit the `machineId` field rather than conveying an empty value. `machineId` and `sessionId` are therefore absent together, never one without the other. As with `sessionId`, an extension cannot distinguish a telemetry-disabled lstk from an lstk released before this field existed, and SHALL treat absence as "no shared identity available" — deriving its own if it needs one — rather than requiring the field.

This field is additive: `LSTK_EXT_API_VERSION` SHALL NOT be incremented for it, and extensions SHALL detect it by presence, per the "Versioned JSON context contract" requirement. lstk SHALL NOT change the events it emits as part of conveying this value, and SHALL NOT require the extension to emit telemetry at all.

#### Scenario: Machine id conveyed and matching lstk's own event

- **WHEN** telemetry is enabled and lstk dispatches to a resolved extension `deploy`
- **THEN** `LSTK_EXT_CONTEXT.machineId` is set to lstk's anonymized machine identity
- **AND** it equals the machine id carried on the `ext:deploy` command event lstk records for the same invocation

#### Scenario: Machine id omitted when telemetry is disabled

- **WHEN** telemetry is disabled and lstk dispatches to an extension
- **THEN** `LSTK_EXT_CONTEXT` has no `machineId` field (it is absent, not present with an empty value)
- **AND** `sessionId` is absent as well, since a disabled client computes neither
- **AND** the extension still runs and its exit code still propagates

#### Scenario: Adding the field does not change the contract version

- **WHEN** an extension built against contract version 1 is invoked by an lstk that conveys `machineId`
- **THEN** `LSTK_EXT_API_VERSION` is still `1`
- **AND** the extension runs unmodified, ignoring the field it does not know about
