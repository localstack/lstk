## Why

`lstk aws` adds `--endpoint-url` for LocalStack, but options the caller passes can still send a call to real AWS, signed with real credentials (DEVX-1345):

- `lstk aws sqs list-queues --endpoint-url https://sqs.us-east-1.amazonaws.com`: the caller's `--endpoint-url` overrides lstk's.
- `lstk aws sqs list-queues --profile prod`: signs with the `prod` profile's credentials, and runs its `credential_process`, SSO refresh or STS AssumeRole against real AWS.

The AWS CLI accepts any unambiguous prefix of an option name, so `--endp`, `--e=…`, `--pro` and `--p=…` do the same. Both forms are allowed today on purpose: `external-endpoint` forwards a post-command `--endpoint-url` untouched, and `aws-proxy` lets a user's `--profile` win.

## What Changes

- Before starting the AWS CLI, `lstk aws` refuses:
  - an `--endpoint-url` whose host is an AWS partition domain or a subdomain of one (`amazonaws.com`, `amazonaws.com.cn`, `api.aws`, `amazonaws.eu`, and the isolated partitions);
  - a `--profile` other than `localstack`, the profile `lstk setup aws` writes.
- Any `--` prefix of either name counts, in `--opt value` and `--opt=value` forms, anywhere in the arguments, including on the help path.
- The refusal is lstk's own error, exit code 1. For an endpoint it suggests dropping the option or `lstk --endpoint-url <url> aws …`; for a profile it suggests `--account` or `lstk setup aws`.
- An `--endpoint-url` that is an IP address without a port is refused too: a bare IP could be an AWS address, and an emulator always has a port.
- A value without a scheme, such as `s3.amazonaws.com`, is left to the AWS CLI, which rejects it before sending anything.
- An `--endpoint-url` pointing anywhere else (another hostname, an IP address with a port) is still forwarded unchanged, because people run LocalStack under their own hostnames.
- `lstk aws --help` mentions the rule.

## Non-goals

- A hard guarantee that no request leaves for AWS. This is a guardrail against the documented paths; see `design.md` for why a local proxy is left to a follow-up.
- `~/.aws/cli/alias` entries that carry `--endpoint-url`: lstk doesn't see the expanded command.
- `az`, `terraform`, `cdk` and `sam`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `aws-proxy`: new requirement "Options that reach real AWS are refused"; "Selecting the localstack AWS profile" now refuses a user-supplied `--profile` instead of letting it win.
- `external-endpoint`: a post-command `--endpoint-url` on `aws` still passes through, except when its host is an AWS domain.

## Impact

- `internal/awscli/realaws.go`: `FindRealAWSOption` and the AWS domain list.
- `cmd/aws.go`: the check before the help short-circuit, the error, and one line of help text.
- Tests: `internal/awscli/realaws_test.go`, `test/integration/aws_real_aws_guard_test.go`.
- Release: a breaking change for anyone using `lstk aws --profile …`, or pointing `lstk aws` at real AWS. Both contradict what `lstk aws` is for. No docs change: `lstk aws --help` states the rule.
