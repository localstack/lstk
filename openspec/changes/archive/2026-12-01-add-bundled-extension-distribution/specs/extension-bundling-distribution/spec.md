# extension-bundling-distribution Specification

## Purpose

Automate shipping LocalStack's own bundled extensions (for example `lstk doctor`) so they are available immediately after a standard install, carry their help descriptions, and stay version-matched with the `lstk` binary across updates. This builds on the bundled-directory *resolution* delivered by the `extension-bundling` capability (which lets lstk run a bundled extension that is present); here we cover how bundled extensions get *there*, how they are updated, and how existing installs keep updating across the transition.

## ADDED Requirements

### Requirement: Bundled extensions are available after a standard install

A set of extensions MAY be designated as bundled and SHALL be installed alongside `lstk` by the same single installation command across supported distribution channels (binary archive, Homebrew cask, npm), placed in the bundled-extensions directory — the directory of the symlink-resolved lstk executable — and resolvable immediately as `lstk <name>`. The bundled extensions SHALL ship as one multi-call binary, `bundled-extensions` (`.exe` on Windows), together with the descriptions file `lstk-extensions.toml` that lists the commands it provides; lstk runs the binary with `argv[0]` set to `lstk-<name>`, so the binary knows which extension to be. The set is resolvable with no separate install step and no `PATH` change by the user. Concretely per channel: siblings of `lstk` at the binary-archive root; the Caskroom staged directory for Homebrew (the cask stages the whole archive; bundled extensions are not symlinked into `bin`); the platform-specific package directory (`@localstack/lstk_<goos>_<goarch>`) for npm, where the launcher-executed binary lives. The closed-source bundled binaries SHALL be built privately and pulled into the release build context without exposing source in the public repository.

#### Scenario: Bundled extension available immediately

- **WHEN** a user installs lstk via the standard installation command for any supported channel and the bundle provides `deploy`
- **THEN** `lstk deploy` runs the bundled extension with no extra install step

#### Scenario: Bundled extension found without PATH changes

- **WHEN** a user extracts the binary archive and places only `lstk` on `PATH`
- **THEN** `lstk deploy` still runs the bundled extension, because lstk finds `bundled-extensions` and `lstk-extensions.toml` in the directory alongside its executable

#### Scenario: npm install places the set where the real binary lives

- **WHEN** a user runs `npm install -g @localstack/lstk`
- **THEN** `bundled-extensions` and the descriptions file are present in the platform package directory containing the Go binary the launcher executes
- **AND** the wrapper package, its `bin` entry, and the launcher behavior are unchanged

#### Scenario: Bundled extension runs on macOS without a Gatekeeper block

- **WHEN** a user installs via the Homebrew cask on macOS and runs a bundled extension for the first time
- **THEN** the extension executes without a Gatekeeper/quarantine prompt, because the cask's post-install hook de-quarantines the whole staged directory, not only the `lstk` binary

### Requirement: Bundled extensions update as one set with lstk

Updating lstk SHALL replace the lstk executable, the `bundled-extensions` binary, and the descriptions file as one version-matched set on every install method. On Homebrew and npm this is inherited from whole-package replacement by the package manager. On the self-managed binary channel, `internal/update` SHALL stage every member of the new set next to its destination and rename each into place (the lstk binary last), guaranteeing that: no partially-written file is ever visible under a final name; a failure before commit leaves the installation untouched; and an interrupted commit is fully repaired by re-running `lstk update`. The binary channel is additive-only: it SHALL NOT delete a standalone `lstk-*` file beside lstk (ownership of such files cannot be established; see design), and it SHALL install only the members of the set, never other files at the archive root.

#### Scenario: Bundled extensions updated with lstk

- **WHEN** lstk is updated to a new version that ships a newer bundle
- **THEN** `bundled-extensions` and the descriptions file are replaced with the matching version as part of the same update on every install method

#### Scenario: Interrupted binary-channel update is safe and recoverable

- **WHEN** a binary-channel update is interrupted at any point
- **THEN** every file visible under a final name is complete (never truncated or partially written)
- **AND** re-running `lstk update` completes the replacement of the whole set

#### Scenario: Renamed or dropped extension

- **WHEN** lstk is updated to a version whose bundle renames or drops a command
- **THEN** the replaced descriptions file no longer lists the old name, so on every install method `lstk <old-name>` is no longer dispatched to the bundle and the name disappears from help
- **AND** on the binary channel a standalone `lstk-<old-name>` file the user placed beside lstk is left untouched (additive-only)

### Requirement: Existing installs keep updating across the transition

Introducing bundled-extension distribution SHALL NOT break `lstk update` for any existing install, in either direction. The update entry points per install method (`brew upgrade` for Homebrew, `npm install -g` for npm, archive download-verify-replace for binary) are unchanged. The conventions in-the-field updaters depend on SHALL be preserved: the archive name template and `checksums.txt` manifest, the lstk binary's name and archive-root location, the npm package names / wrapper `bin` / launcher contract, and the cask name, tap, and `binary "lstk"` stanza.

Bundled extensions are payload rather than a precondition in one sense only: **an archive that carries none is a valid archive**. A release shipping no bundled extensions — a pre-bundling release, or a rollback to one — SHALL update successfully as a set of size one. When an archive does carry bundled extensions they are **not optional**: the update SHALL install the complete set or fail, and a partial set SHALL NOT be reported as a successful update.

#### Scenario: Pre-bundling lstk updates into the first bundling release (binary)

- **WHEN** a user on a pre-bundling lstk runs `lstk update` and the latest release bundles extensions
- **THEN** the update succeeds using the in-the-field updater (which replaces only the lstk binary and ignores the archive's extra members)
- **AND** the install is left with an incomplete set, since that updater predates bundling and cannot be made to fail
- **AND** until the next release's `lstk update` (now the set-wise updater) installs the complete set, lstk points the user at a reinstall: an unknown command and an up-to-date `lstk update` both say the release ships bundled extensions that are not installed, and name the reinstall command for the install method (accepted one-release gap; a same-version repair was considered and dropped as too much machinery in PR #482)

#### Scenario: Release build without its bundle hints at a reinstall

- **WHEN** a release build (goreleaser stamps `version.bundlesExtensions=true`) installed as a plain binary finds neither `bundled-extensions` nor `lstk-extensions.toml` beside the running lstk
- **THEN** `lstk deploy` and `lstk doctor` (the bundled commands at the time of the transition) add to their unknown-command error that the release ships bundled extensions which are not installed in that directory, plus a "Restore extensions:" action pointing at the releases download page
- **AND** any other unknown command, a typo included, reports only the plain unknown-command error
- **AND** an `lstk update` that finds no newer version emits the same text as a warning (a `warnings` entry under `--json`)
- **AND** a dev build, a Homebrew or npm install, or an install with either member present, shows nothing extra

#### Scenario: Pre-bundling lstk updates via Homebrew or npm

- **WHEN** a user on a pre-bundling lstk installed via Homebrew or npm runs `lstk update`
- **THEN** the package manager replaces the whole package and the bundled extensions are present immediately after that single update

#### Scenario: Rollback to an extension-free release

- **WHEN** the new set-wise updater applies an archive that carries no bundled extensions
- **THEN** the update succeeds, replacing only the lstk binary (a set of size one)

#### Scenario: Bundled extensions fail to install

- **WHEN** the set-wise updater applies an archive that carries bundled extensions and any member fails to stage or commit
- **THEN** the update fails with an error naming the member that failed
- **AND** the installation is left on its previous version rather than reporting success with an incomplete set

### Requirement: Bundle provenance is resolved once, recorded, and verified

Each lstk release SHALL ship exactly one extensions bundle, identified by a version file committed to the lstk repository. That file SHALL default to `latest` — the newest published bundle — and SHALL accept an explicit release tag to lock a build to one bundle. The release process SHALL resolve the value to a concrete tag once per build and use that resolved tag for every subsequent step, and SHALL record it in the published release notes so the mapping from an lstk version to an extensions bundle survives independently of build-log retention. It SHALL download the resolved bundle's prebuilt `bundled-extensions` binary for each platform and its descriptions file from the private extensions repository's release assets, SHALL verify every downloaded asset against the bundle's checksum manifest before staging (hard fail on a missing or mismatching manifest), and SHALL fail when the bundle lacks a binary for any lstk target platform not explicitly allow-listed as unsupported. The credential used is read-only and scoped to the private extensions repository.

#### Scenario: Checksum mismatch blocks the release

- **WHEN** a downloaded bundle asset does not match the bundle's checksum manifest
- **THEN** the release fails before any artifact is built

#### Scenario: Missing platform coverage blocks the release

- **WHEN** the resolved bundle has no binary for a supported lstk platform that is not allow-listed as unsupported
- **THEN** the release fails at the pull step with an error naming the missing platform

#### Scenario: Re-running a published release reproduces the same bundle

- **WHEN** the release job is re-run for a tag that has already been published
- **THEN** it builds against the bundle recorded for that release rather than re-resolving `latest`
- **AND** the bundle binaries it publishes are identical to those the original run published

#### Scenario: Bundle identity is recoverable from a released version

- **WHEN** someone needs to know which extensions bundle a given released lstk version shipped
- **THEN** the resolved bundle tag is available from that release's published notes

### Requirement: Hand-authored descriptions file, validated at release time

A static descriptions file that maps each bundled extension's command name to a one-line description SHALL ship with the distribution where lstk reads it (alongside the bundled extensions). The file is hand-authored and owned by LocalStack's private extensions repository — the same source of truth that produces the bundled binaries — and lstk's open-source repository SHALL assume it exists rather than generate it. The file SHALL cover only bundled, LocalStack-controlled extensions; it is not a per-extension manifest authored by third parties. Because the binary is multi-call, the file is also the only record of which commands the bundle provides: lstk dispatches a name to the bundle only when the file lists it. The release process SHALL validate the file against the staged bundle's own command list (`bundled-extensions list`): a command described in the file that the bundle does not provide, or a bundle binary shipped with no commands described, is a release-blocking error; a command the bundle provides but the file omits only warns, and lstk does not expose it. lstk reads this file for dispatch and help rendering (see the extension-framework capability) and never executes an extension to obtain a description.

#### Scenario: Descriptions file ships with the bundled set

- **WHEN** a release's bundle provides `deploy`
- **THEN** the hand-authored descriptions file contains an entry mapping `deploy` to its one-line description
- **AND** that file is shipped where lstk resolves bundled extensions

#### Scenario: Release validation rejects a description with no shipped binary

- **WHEN** the descriptions file describes `deploy` but the staged bundle does not list a `deploy` command
- **THEN** the release-time validation fails, so lstk never ships a command the bundle cannot run

#### Scenario: Descriptions update atomically with the bundled set

- **WHEN** lstk is updated to a version that bundles a renamed or re-described extension
- **THEN** the descriptions file is updated as part of the same update
- **AND** lstk never shows a description that disagrees with the bundled binary
