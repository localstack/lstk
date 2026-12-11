# Contributing to lstk

lstk is developed by the LocalStack team. You can read the source, build it, and fork it freely.

The lstk core is licensed under Apache 2.0. Certain bundled first-party extensions, including doctor and deploy, are proprietary and are not licensed under Apache 2.0.

**We do not accept pull requests from outside collaborators.**

**The way to participate is to open a well-formed issue.** A reproducible bug report or a clearly explained feature request gives us the context we need to act.

## Filing an issue

[Open a new issue](https://github.com/localstack/lstk/issues/new) for a bug report or feature request.

For **bug reports**, include enough information for someone else to reproduce the problem without a follow-up.

For **feature requests**, lead with the problem rather than only a proposed implementation.

## Why we don't accept outside pull requests

lstk's architecture and roadmap move quickly, and reviewing outside patches requires context and coordination we cannot currently offer fairly. An issue lets us validate the problem and decide on an approach before anyone spends time implementing it.

## Development Setup

### Prerequisites

- Go 1.21+ (or latest stable)
- Docker (for integration tests)
- Make
- [pre-commit](https://pre-commit.com/#install) (for secret scanning hooks)

### First-time setup

After cloning, install the pre-commit hooks:

```bash
pre-commit install
```

This sets up a local git hook that runs [gitleaks](https://github.com/gitleaks/gitleaks) before each commit to prevent accidentally committing secrets or credentials.

### Building

```bash
make build              # Compiles to bin/lstk
```

### Running Tests

```bash
make test               # Run unit tests (cmd/ and internal/) via gotestsum
make test-integration   # Run integration tests (rebuilds bin/lstk first, requires Docker)
make lint               # Run golangci-lint
```

To run a single integration test:

```bash
make test-integration RUN=TestStartCommandSucceedsWithValidToken
```

## Code Style

- Comments: only for non-obvious "why" decisions
- Error handling: always check returned errors (except in tests)
- No package-level global variables; use constructors and dependency injection
- No direct stdout/stderr printing; use `output.Sink` for user output, `log.Logger` for diagnostics

## Architecture

- `cmd/` — CLI wiring only (Cobra), no business logic
- `internal/` — all business logic:
  - `container/` — emulator container handling
  - `runtime/` — container runtime abstraction (Docker)
  - `auth/` — authentication (env token, keyring, browser login)
  - `config/` — Viper-based TOML config
  - `output/` — event/sink system for CLI/TUI rendering
  - `ui/` — Bubble Tea views
  - `update/` — self-update logic
  - `log/` — internal diagnostic logging

See `CLAUDE.md` for full architecture details.

## Adding Features

### New Commands

Use the skill:
```
/add-command <name>
```

This scaffolds a new CLI subcommand with proper wiring, domain logic, and tests.

### New Output Events

Use the skill:
```
/add-event <EventName>
```

This adds a new typed event to the `output/` event system.

### New UI Components

Use the skill:
```
/add-component <name>
```

This scaffolds a new Bubble Tea TUI component.

## Testing Guidelines

- Prefer integration tests for most behavior
- Unit tests for isolated logic where integration is impractical
- When fixing a bug, always add an integration test that reproduces the scenario

## Pull Requests for Collaborators

These steps are for authorized repository collaborators:

1. Create a feature branch from `main`
2. Run `make lint` and `make test` before submitting
3. Review your own PR first — run `/review-pr <number>`
4. Open a PR against `main`

## Releasing

Fully automated. Full details: [docs/RELEASING.md](docs/RELEASING.md).

- **Version bump:** every PR carries exactly one `semver:` label (`patch`, `minor`, `major`). The highest label since the last tag sets the bump.
- **Schedule:** every Thursday at 10:00 UTC, [`automated-release.yml`](.github/workflows/automated-release.yml) tags the next version if `main` changed since the last `v*.*.*` tag. No changes, no release.
- **Publish:** the tag triggers the `release` job of [`ci.yml`](.github/workflows/ci.yml). GoReleaser publishes the GitHub release, the Homebrew cask and the npm packages.
- **Release now:** run [`Create Release Tag`](.github/workflows/create-release-tag.yml) from GitHub Actions and pick `patch` or `minor`.
- **Failures:** every failed attempt alerts #sig-lstk. See [When a release fails](docs/RELEASING.md#when-a-release-fails).
- **Downstream:** the LocalStack Toolkit for VS Code bundles lstk. It picks up a new release within a day, but ships it only with its own next release.

## Questions?

Check `README.md` for usage docs and `CLAUDE.md` for architecture.
