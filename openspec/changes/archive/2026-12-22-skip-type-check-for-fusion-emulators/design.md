# Design

## Context

`endpoint.Resolve` returns a `Target{URL, Type}`. `Type` comes from `probeType`, which reads `/_localstack/health` and classifies the endpoint by its service keys (see "Probing mechanism" below). Seven call sites then compare `target.Type` with what the command needs: `cmd/az.go` (Azure), and `cmd/aws.go`, `terraform.go`, `cdk.go`, `sam.go`, `reset.go`, `inspect.go` (AWS). A Fusion emulator's health lists AWS services, so it is classified as AWS and `lstk az` rejects it.

The emulator's name in output comes from `EmulatorType.DisplayName()` ("LocalStack <AWS|Azure|Snowflake> Emulator"): from the probed type on the endpoint path (`StatusExternal`), and from the config type on the local Docker path (`Status`, `emitAlreadyRunning`, `Stop`, the port-conflict errors). For a Fusion emulator either one names a single product, which is wrong.

Captured health responses (abridged):

```
Fusion (2026.12.0)       {"version": "2026.12.0", "edition": "pro",
                          "services": {"s3": ..., "sqs": ..., <~120 AWS keys>,
                                       "Microsoft.Resources": ..., <35 Microsoft.* keys>,
                                       <gcp-* and *-app-emulator keys>}}
Snowflake (snowflake-rs) {"version": "2026.12.0+cf1805e", "edition": "pro",
                          "services": {"snowflake": "available"}}
```

Version numbers cannot identify Fusion: both report 2026.12.0. `/_localstack/info` carries no field naming the runtime components either (only version, edition, session and system details), so the service keys are the only signal available over HTTP. A local Fusion container does carry one: its image sets `RUNTIME_COMPONENTS=fusion`, which ends up in the container's environment.

The local Docker path already routes requests correctly: `container.ResolveRunningServing` sends AWS and Azure requests to a container started as either type (#650).

## Goals / Non-Goals

**Goals:**
- One place decides whether an endpoint is Fusion. Call sites ask "does this target serve type X?" instead of comparing types.
- A Fusion emulator is named "LocalStack Emulator" in human-readable status, start and stop output, on both paths.
- Emulators that are not Fusion are classified and named exactly as they are today.

**Non-Goals:**
- Making `reset`, `inspect` and snapshot auto-load work locally against a Fusion container started with a non-AWS type. They select their container from the config type; that is a separate change.
- Changing local Docker discovery, the `emulator-type` label, `knownImages`, or the type-mismatch check on start.
- Changing machine-readable `type` fields in `--json` output or telemetry.
- Using the health `version` to detect Fusion.
- Treating Fusion as serving Snowflake: the Fusion image does not include Snowflake yet.

## Probing mechanism

`probeType` makes at most two requests and decides in this order. Only step 2 is new; steps 1, 3 and 4 are today's probe, unchanged.

```
[1] GET /_localstack/health
   |
   +-- transport error / non-200 / not JSON
   |      --> retry the health probe under the other scheme
   |            reachable   --> SchemeMismatchError ("use <alt URL>")
   |            unreachable --> UnreachableError
   |
   v
[2] services has "s3" AND "Microsoft.Resources"              (NEW)
   |      yes --> Fusion: Type = aws, Fusion = true          (done)
   |      no
   v
[3] health.version != ""
   |      yes --> classify by services:
   |               "snowflake" key           --> snowflake
   |               any AWS signature key     --> aws
   |                 (s3, sqs, sts, iam, lambda, dynamodb,
   |                  cloudformation, ec2, kinesis)
   |               neither                   --> IndeterminateTypeError
   |      no (Azure-only image omits version)
   v
[4] GET /_localstack/info
          error                   --> UnreachableError
          version == ""           --> IndeterminateTypeError
          version != ""           --> azure
```

How the known images come out:

| Endpoint | health `version` | health services | Result | Shown as |
|---|---|---|---|---|
| Fusion (2026.12+) | set | `s3`, `Microsoft.Resources`, ... | step 2 → aws, Fusion | LocalStack Emulator |
| `localstack-pro` ≤ 2026.11 | set | AWS keys, no `Microsoft.Resources` | step 3 → aws | LocalStack AWS Emulator |
| `snowflake` (2026.12.0) | set | `snowflake` only | step 3 → snowflake | LocalStack Snowflake Emulator |
| `localstack-azure` before Fusion | absent | — | step 4 → azure | LocalStack Azure Emulator |

Step 2 runs before the version check, so it does not depend on whether `version` is present. It reuses the health response already fetched, so it adds no request.

## Local Fusion detection

```
running container name
   |
   v
rt.ContainerEnv(name)            (one Docker inspect, no network)
   |
   +-- error           --> not Fusion (keep per-type name)
   +-- has RUNTIME_COMPONENTS=fusion  --> "LocalStack Emulator"
   +-- otherwise       --> config type's DisplayName()
```

## Decisions

**Fusion means both `s3` and `Microsoft.Resources` are in the health `services`.** Each key stands for one product, and neither belongs to the other, so a single-product image cannot list both: `s3` is in every AWS image, and `Microsoft.Resources` is the Azure provider for resource groups and deployments, which every other Azure provider depends on and which `az group …` calls directly. Its presence is therefore also the best evidence that `lstk az` will work. Keys are matched exactly and case-sensitively, as they appear in the captured payload. The value of each key is not checked (any status counts), matching how `classifyByServices` treats keys today. Rejected alternatives:
- *Any key starting with `Microsoft.`*: also tolerates an emulator with only some Azure providers loaded, but then reports Fusion when `az` cannot work, and needs a prefix rule explained in code and spec.
- *A version of 2026.12 or later*: the Snowflake image reports 2026.12.0.
- *An emulator-reported runtime field*: neither health nor info exposes `RUNTIME_COMPONENTS`.

**`Target` gains `Fusion bool` and `Serves(t config.EmulatorType) bool`.** `Serves` returns `Type == t`, or, for a Fusion target, `t` is AWS or Azure. All seven call sites switch to `!target.Serves(X)`. Each error text, which names `target.Type`, stays the same and is now reached only for non-Fusion endpoints. Snowflake is left out of `Serves` for Fusion because the image does not run it; no command requires Snowflake today, so this only matters later.

**The display name is separate from the type.** A Fusion endpoint keeps `Type = aws`, because `status` and snapshot code need one type for the client, the resource listing and the `ContainerConfig` they build, and AWS is the type whose status client lists resources. What is shown is a separate name: `config` gains a product-neutral name ("LocalStack Emulator") next to `EmulatorType.DisplayName()`, and `Target` gains a `DisplayName()` that returns it when `Fusion` is set. `StatusExternal` uses `target.DisplayName()` instead of `target.Type.DisplayName()`. The wrong-type errors keep `target.Type.DisplayName()`: they are never reached for a Fusion target. Alternative: a new `EmulatorFusion` type. Rejected: every `switch` on the type, the clients map and the JSON `type` field would need a case, which is the wider change this proposal leaves for later.

**Locally, Fusion is read from the running container's environment.** `runtime.ContainerEnv` already exists, costs one Docker inspect, and reflects what the container was created from. The image's environment (`ImageEnv`) is not used because tags move: `localstack-azure:latest` was replaced by a Fusion build while a container from the old build could still be running, and the reverse. A failed inspect falls back to the per-type name, since naming is cosmetic and must never fail a command. The check runs at the four call sites that already have the container name (`Status`, `emitAlreadyRunning`, `Stop`, and the port-conflict errors for the found container); a small helper in `internal/container` returns the name, so the rule lives in one place.

## Risks / Trade-offs

- [Fusion gains Snowflake and its health lists `snowflake`] → Still Fusion (step 2 runs before the Snowflake check). `Serves` would need Snowflake added then.
- [Fusion with Azure switched off, so no `Microsoft.Resources`] → Falls through to step 3 and is classified and named as AWS: AWS commands work, and `lstk az` gives the wrong-type error. That is accurate, because Azure cannot serve it.
- [Fusion with AWS S3 switched off] → Falls through to step 3 and is classified as AWS if another AWS signature key remains, so `lstk az` is rejected. Accepted: S3 is a core service, and the rule stays simple.
- [The image stops setting `RUNTIME_COMPONENTS=fusion`, or renames it] → The local name falls back to the per-type one: the same output as today, not an error.
- [Local naming and endpoint naming use different signals] → The two paths see different evidence (container env vs. HTTP). Both name a real Fusion emulator "LocalStack Emulator"; integration tests cover each path separately.
- [Start's type-mismatch error still fires for a Fusion container of the other type] → It now names the found container "LocalStack Emulator", but still refuses. Whether Fusion should satisfy either type on start belongs to the follow-up change.
- [A Fusion image whose license lacks Azure] → `lstk az` reaches the emulator, which returns its own license error (shown since #648) instead of lstk's wrong-type message. That error is more accurate.
