## 1. Reproduce

- [x] 1.1 With AWS CLI 2.42.3 and a local stand-in emulator, run `lstk aws s3api list-objects-v2 --bucket <mrap-arn>` and `lstk aws s3 ls s3://<mrap-arn>/`. Both go to `s3-global.amazonaws.com`; with `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true` both fail locally (see `design.md`).

## 2. Failing test first (red)

- [x] 2.1 Add `TestAWSCommandDisablesMultiRegionAccessPoints`: with a user value of `false`, the CLI must receive `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true`, with and without the `localstack` profile. Confirmed failing on both.

## 3. Implementation (green)

- [x] 3.1 Set `AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true` in `setEndpoint` (`internal/awscli/exec.go`).
- [x] 3.2 Run the test from group 2 and confirm it passes.

## 4. Unit coverage

- [x] 4.1 Extend `TestExecEnvSetsEndpointURL`: the variable is `true` on every credential path and unchanged on the help path.

## 5. Verify

- [x] 5.1 Re-run the reproduction from 1.1 with the built binary: the CLI rejects the ARN without sending a request.
- [ ] 5.2 `make lint` (golangci-lint 2.14.0, not installed locally; CI runs it).
