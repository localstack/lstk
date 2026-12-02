## 1. Reproduce

- [x] 1.1 With AWS CLI 2.42.3 and two local listeners, run `lstk aws s3 cp s3://a/b s3://c/d --source-region us-west-2` against each setting from DEVX-1347. Only `AWS_ENDPOINT_URL_<SERVICE>` still sends the helper client elsewhere (see `design.md`).

## 2. Failing test first (red)

- [x] 2.1 Extend `TestAWSCommandExportsEndpointURLToChild` to set `AWS_ENDPOINT_URL_S3` and `AWS_ENDPOINT_URL_CLOUDFORMATION` and assert the CLI doesn't receive them, with and without the `localstack` profile. Confirmed failing on both paths.

## 3. Implementation (green)

- [x] 3.1 `setEndpoint` removes every `AWS_ENDPOINT_URL_*` variable, case-insensitively, before setting `AWS_ENDPOINT_URL`.
- [x] 3.2 Run the test from group 2 and confirm it passes.

## 4. Unit coverage

- [x] 4.1 `TestExecEnvDropsServiceSpecificEndpoints`: a lower-case name is removed, a lookalike such as `AWS_ENDPOINT_URLX` is kept, and the help path leaves the environment unchanged.

## 5. Verify

- [x] 5.1 Re-run the reproduction from 1.1 with the built binary: the helper client reaches the emulator.
- [ ] 5.2 `make lint` (golangci-lint 2.14.0, not installed locally; CI runs it).
