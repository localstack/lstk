## 1. Research

- [x] 1.1 Measure how AWS CLI 2.42.3 resolves abbreviated `--endpoint-url`/`--profile`, before and after the operation.
- [x] 1.2 Measure a deny proxy (with and without `NO_PROXY` for the emulator) against an AWS endpoint, an STS-backed profile, `credential_process` and an MRAP ARN (see `design.md`).

## 2. Failing tests first (red)

- [x] 2.1 Add `TestAWSCommandRefusesRealAWSEndpointAndProfile`: AWS endpoints (prefixes, `=` form, China and dual-stack domains, upper case) and profiles (prefixes, `=` form, help path) exit 1 without starting the CLI. Confirmed failing on all 11 cases.
- [x] 2.2 Add `TestAWSCommandAllowsNonAWSEndpoints`: localhost, another hostname, an IP with a port, lookalike hosts, and `--prefix` reach the CLI unchanged. Inputs the CLI rejects itself (empty or missing values, `--profiles`, `-p`, values without a scheme) have no cases of their own.
- [x] 2.3 Add `TestAWSCommandSchemelessEndpointIsRejectedByTheCLI`: with the real AWS CLI, `s3.amazonaws.com`, `sqs.us-east-1.amazonaws.com:443` and `52.94.0.1` are rejected by the CLI, and no request reaches the emulator or a recording proxy standing in for AWS. Confirmed failing while lstk refused them itself.

## 3. Implementation (green)

- [x] 3.1 `awscli.FindRealAWSOption` and the AWS domain list (`internal/awscli/realaws.go`).
- [x] 3.2 Call it in `cmd/aws.go` before the help short-circuit; render the refusal with actions; mention the rule in `lstk aws --help`.
- [x] 3.3 Run the tests from group 2 and confirm they pass.

## 4. Unit coverage

- [x] 4.1 `TestFindRealAWSOption`: the `localstack` profile (exact name, either form, followed by another profile), partition domains, trailing dot, single-letter prefix, first refusal wins, bare `--` (which the CLI accepts), IPs with and without a port (v4 and v6), lookalikes.

## 5. Verify

- [x] 5.1 Full `make test` and the `aws`/endpoint integration tests. Failures that also fail on `main` (Docker-backed `TestAWSCommandFailsWhenEmulatorNotRunning`, `TestAWSCommandWorksWithExternalContainer`, and `TestStart_SecondLicenseRejectionAfterReloginRendersErrorEvent`) are unrelated.
- [ ] 5.2 `make lint` (golangci-lint 2.14.0, not installed locally; CI runs it).
