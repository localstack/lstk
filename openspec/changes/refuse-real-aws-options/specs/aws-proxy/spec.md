## ADDED Requirements

### Requirement: Options that reach real AWS are refused

Before starting the `aws` subprocess, on every path including help, the system SHALL refuse a `--profile` option other than `--profile localstack`, and an `--endpoint-url` option whose host is an AWS partition domain, a subdomain of one, or an IP address without a port. Any `--` prefix of either name counts, in `--opt value` and `--opt=value` forms, anywhere in the arguments. The refusal is an lstk error with exit code 1 that says `lstk aws` only targets LocalStack.

#### Scenario: An AWS endpoint is refused, abbreviated or not

- **WHEN** the user runs `lstk aws sqs list-queues --endp https://sqs.us-east-1.amazonaws.com` or `lstk aws sqs list-queues --e=https://sqs.us-east-1.amazonaws.com`
- **THEN** lstk exits 1 with an error naming the AWS host, and does not start the `aws` binary

#### Scenario: AWS domains of every partition count

- **WHEN** the `--endpoint-url` host ends in `amazonaws.com`, `amazonaws.com.cn`, `api.aws`, `amazonaws.eu`, `c2s.ic.gov`, `sc2s.sgov.gov`, `cloud.adc-e.uk` or `csp.hci.ic.gov`, in any letter case
- **THEN** lstk refuses the command

#### Scenario: Other endpoints pass through

- **WHEN** the `--endpoint-url` host is not an AWS domain, for example `localhost`, `localstack.internal.example.com`, an IP address with a port such as `http://203.0.113.5:4566`, or `amazonaws.com.example.com`
- **THEN** lstk forwards it to the `aws` binary unchanged

#### Scenario: An IP address without a port is refused

- **WHEN** the user runs `lstk aws s3 ls --endpoint-url https://52.94.0.1`
- **THEN** lstk exits 1 with an error asking for the emulator's port, and does not start the `aws` binary

#### Scenario: A value without a scheme is left to the AWS CLI

- **WHEN** the user runs `lstk aws sqs list-queues --endpoint-url sqs.us-east-1.amazonaws.com`
- **THEN** lstk forwards it, and the AWS CLI rejects it without sending a request to the emulator or to AWS

#### Scenario: A profile is refused, abbreviated or not

- **WHEN** the user runs `lstk aws --pro prod sqs list-queues` or `lstk aws s3api list-objects-v2 --bucket b --p=prod`
- **THEN** lstk exits 1 with an error pointing at `--account` and `lstk setup aws`, and does not start the `aws` binary

#### Scenario: The localstack profile may be named explicitly

- **WHEN** the user runs `lstk aws s3 ls --profile localstack` or `lstk aws --pro=localstack s3 ls`
- **THEN** lstk forwards the command unchanged; any other profile name, including `LocalStack`, is refused

#### Scenario: A command option that only shares letters is not refused

- **WHEN** the user runs `lstk aws s3api list-objects-v2 --bucket b --prefix logs/`
- **THEN** lstk forwards the command unchanged, because `--prefix` is not a prefix of `--profile`

#### Scenario: The help path is checked too

- **WHEN** the user runs `lstk aws --profile prod s3 ls help`
- **THEN** lstk refuses the command

## MODIFIED Requirements

### Requirement: Selecting the localstack AWS profile

When a `localstack` AWS profile is configured, the system SHALL select it by setting `AWS_PROFILE=localstack` in the `aws` subprocess environment, and SHALL NOT pass `--profile` on the command line.

The two forms select the same profile but resolve credentials differently: an explicitly named profile on the command line removes the environment credential provider from the AWS CLI's resolver chain, while the environment form leaves it in place. Selecting the profile through the environment is therefore what allows an account to be expressed *and* the profile's other settings — `region`, `output`, `s3` addressing style, retry configuration, and anything else the user has put there — to continue applying. The profile is never dropped in order to select an account.

Whenever the profile is in use, the system SHALL treat the credential triple as all-or-nothing:

- When an account has been selected, it SHALL set both `AWS_ACCESS_KEY_ID` (to the resolved account) and `AWS_SECRET_ACCESS_KEY`, so the environment supplies a complete credential pair that outranks the profile's.
- When no account has been selected, it SHALL remove `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, and `AWS_SESSION_TOKEN` from the subprocess environment, so the profile is the sole credentials source.

The system SHALL NOT leave a partial pair, because the AWS CLI fails outright on an access key id without a secret once the environment provider is in the chain. Removing the pair when no account is selected is likewise required rather than tidy: it prevents ambient credentials from beating the profile in cases where the command-line form shielded it, including a 12-digit `aws_access_key_id` written directly into the `[localstack]` credentials section, which is a legitimate way to pin an account and which lstk already honors.

An account is selected when either a valid `--account` flag is supplied, or the ambient `AWS_ACCESS_KEY_ID` is itself exactly 12 digits — the documented way to address a specific LocalStack account. An ambient value of any other shape SHALL NOT count as a selection, so a stray real credential in the user's shell does not displace the profile.

While the profile is in use, the system SHALL NOT seed `AWS_DEFAULT_REGION` or any other configuration default into the subprocess environment. Environment variables outrank config-file values, so seeding a default region would override the profile's `region` and reintroduce the silent misdirection this requirement exists to prevent. lstk supplies defaults only when there is no profile to supply them.

The system SHALL continue to advise the user to run `lstk setup aws` when no `localstack` profile exists, based on the profile's presence and not on whether it supplied credentials for the current invocation.

#### Scenario: Profile supplies credentials when no account is selected

- **WHEN** a `localstack` profile exists and the user runs `lstk aws s3 ls` with no `--account` and no ambient `AWS_ACCESS_KEY_ID`
- **THEN** the subprocess environment sets `AWS_PROFILE=localstack` and carries no `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, or `AWS_SESSION_TOKEN`
- **AND** the credentials used are the profile's, as they are today

#### Scenario: Explicit account applies without losing the profile

- **WHEN** a `localstack` profile sets `region = eu-west-1` and the user runs `lstk aws --account 111111111111 s3 ls`
- **THEN** the subprocess environment sets `AWS_PROFILE=localstack`, `AWS_ACCESS_KEY_ID=111111111111`, and a secret, and no `--profile` argument is passed
- **AND** the call reads account `111111111111` in region `eu-west-1` — the account from the environment, the region from the profile

#### Scenario: A 12-digit environment value applies without losing the profile

- **WHEN** a `localstack` profile exists and the user runs `AWS_ACCESS_KEY_ID=111111111111 lstk aws s3 ls`
- **THEN** the subprocess sees `AWS_ACCESS_KEY_ID=111111111111` alongside `AWS_PROFILE=localstack`, and the result is the same as running the identical command with no profile configured except that the profile's other settings still apply

#### Scenario: Non-credential profile settings always apply

- **WHEN** a `localstack` profile sets `output`, `max_attempts`, or an `s3` addressing style, and any `lstk aws` command runs
- **THEN** those settings take effect, whether or not an account was selected

#### Scenario: No default region is seeded over the profile

- **WHEN** a `localstack` profile sets `region = eu-west-1` and an account is selected
- **THEN** lstk does not set `AWS_DEFAULT_REGION` in the subprocess environment, so the profile's region is not overridden

#### Scenario: A partial ambient credential is never forwarded

- **WHEN** a `localstack` profile exists and the environment sets `AWS_ACCESS_KEY_ID` without `AWS_SECRET_ACCESS_KEY`
- **THEN** lstk either supplies both (when the value selects an account) or removes both (when it does not), and the AWS CLI does not fail with a partial-credentials error

#### Scenario: A real key in the environment does not displace the profile

- **WHEN** a `localstack` profile exists and the environment sets `AWS_ACCESS_KEY_ID` to a real-looking key such as `AKIAIOSFODNN7EXAMPLE`
- **THEN** no account is selected, the ambient credentials are removed from the subprocess environment, and the profile supplies credentials
- **AND** the live key value is not sent to the emulator

#### Scenario: An account pinned in the profile itself is honored

- **WHEN** the `[localstack]` credentials section sets `aws_access_key_id = 111111111111` and the user runs `lstk aws s3 ls` with no `--account` and no ambient credentials
- **THEN** the call reads account `111111111111`, because lstk removes the ambient credential variables rather than seeding `test` over the profile

#### Scenario: A user-supplied profile flag wins and disables account selection

- **WHEN** the user runs `lstk aws --account 111111111111 --profile mine s3 ls`
- **THEN** lstk refuses the command and does not start the `aws` binary, because a named profile can sign with real AWS credentials (see "Options that reach real AWS are refused")

#### Scenario: Setup advice tracks the profile, not the credentials source

- **WHEN** no `localstack` profile exists
- **THEN** lstk notes that the user can run `lstk setup aws`, whether or not an account was selected for this invocation
