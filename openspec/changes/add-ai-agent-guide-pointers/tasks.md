## 1. AI agent guide

- [x] 1.1 Integration tests: device-flow success shows the block, failure does not; non-interactive start shows the `• AI agents:` line (all failed before 1.2/1.3).
- [x] 1.2 Emit the guide block after `Login successful.` (`internal/auth`).
- [x] 1.3 Add the `• AI agents:` line to `emitPostStartPointers` (`internal/container`).
- [x] 1.4 Integration tests: already-logged-in login (interactive, stored token, and non-interactive) shows the block; non-interactive login without a token names `LOCALSTACK_AUTH_TOKEN` and agents.md (all failed before 1.5).
- [x] 1.5 Show the guide on the already-logged-in path and add next steps to the non-interactive login error (`cmd/login.go`).
- [x] 1.6 Integration tests: non-interactive start without a token names agents.md; `start --json` has `data.agentsGuide`; status shows the `• AI agents:` line; only root help carries the URL (all failed before 1.7).
- [x] 1.7 Add next steps to the missing-token start error, `agentsGuide` to the start envelope, the line to the status summary, and the root help footer and `Long`; update affected snapshots and `docs/structured-output.md`.
- [x] 1.8 Replace the root help footer with a `Learn more:` section (docs + agents guide); test first, update help snapshots.
- [x] 1.9 Add Homebrew cask caveats (validated with `goreleaser check` 2.20.3) and the README section.

## 2. Review fixes

- [x] 2.1 Print the guide block from `lstk login` only, not from the login inside `lstk start` (unit test first in `internal/auth`).
- [x] 2.2 Remove the `• AI agents:` line from the `lstk status` summary (status snapshots restored first).
- [x] 2.3 Print the `• AI agents:` start line in non-interactive runs only (unit tests first; the Docker integration test also checks an interactive start leaves it out).
- [x] 2.4 Add an interactive-only AI agents tip to the rotating tips (unit test first in `internal/container/tips`).
- [x] 2.5 Give the login error a runnable `export LOCALSTACK_AUTH_TOKEN=<token>` step, and the start error only the agents guide step, in non-interactive runs only (tests first).
- [x] 2.6 Remove `data.agentsGuide` from `lstk start --json` (unit test pinning the data keys first).
- [x] 2.7 Remove the Homebrew cask caveats, which `brew upgrade` shows on every upgrade.
- [x] 2.8 Update `docs/structured-output.md` and the `json-output-schema` design: `login` now has non-interactive behavior.
- [x] 2.9 With `LOCALSTACK_AUTH_TOKEN` set, `lstk login` says it uses that token instead of "You're already logged in" (integration tests first).
- [x] 2.10 Remove the root help footer from the proposal's "not taken" list; the `Learn more:` section is that footer.
- [x] 2.11 Add tests: non-interactive login with only a stored token, and bare `lstk --non-interactive` without a token names agents.md.
