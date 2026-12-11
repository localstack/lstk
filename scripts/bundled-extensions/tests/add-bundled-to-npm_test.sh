#!/usr/bin/env bash
# Tests for scripts/add-bundled-to-npm.sh — the release step that copies the
# bundled extensions and their licence documents into each npm PLATFORM
# package, registers them in that package's `files` allowlist and relabels the
# package's licence. Fixtures mirror goreleaser-npm-publisher's dist/npm
# layout: platform dirs named lstk-<node-os>-<node-cpu> with a package.json
# carrying the publisher's "files" and "license", plus the lstk wrapper dir.
set -euo pipefail

SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/bundled-extensions/tests/lib.sh
. "${SUITE_DIR}/lib.sh"

ADD="${SUITE_DIR}/../add-bundled-to-npm.sh"
# The publisher slugifies its output directory names (lstk-darwin-arm-64-v-8-0)
# while the package.json inside carries the authoritative Go-style name
# (@localstack/lstk_darwin_arm64). Fixtures reproduce both, because parsing the
# directory name is exactly the bug these tests exist to prevent.
NPM_DIRS="lstk-darwin-arm-64-v-8-0 lstk-darwin-amd-64-v-1 lstk-linux-arm-64-v-8-0 lstk-linux-amd-64-v-1 lstk-windows-arm-64-v-8-0 lstk-windows-amd-64-v-1"
dir_to_goplatform() {
  case "$1" in
    lstk-darwin-arm-64*) echo darwin_arm64 ;;
    lstk-darwin-amd-64*) echo darwin_amd64 ;;
    lstk-linux-arm-64*) echo linux_arm64 ;;
    lstk-linux-amd-64*) echo linux_amd64 ;;
    lstk-windows-arm-64*) echo windows_arm64 ;;
    lstk-windows-amd-64*) echo windows_amd64 ;;
  esac
}
GO_PLATFORMS="darwin_arm64 darwin_amd64 linux_arm64 linux_amd64 windows_arm64 windows_amd64"

# Fresh workspace with a full staged bundle and a full dist/npm tree.
# Sets WORK, BUNDLED, NPM.
setup_workspace() {
  WORK="$(mktemp -d)"
  BUNDLED="${WORK}/bundled"
  NPM="${WORK}/dist/npm"
  local platform
  for platform in ${GO_PLATFORMS}; do
    mkdir -p "${BUNDLED}/${platform}"
    case "${platform}" in
      windows_*) echo "bin ${platform}" > "${BUNDLED}/${platform}/bundled-extensions.exe" ;;
      *) echo "bin ${platform}" > "${BUNDLED}/${platform}/bundled-extensions" ;;
    esac
    chmod 0755 "${BUNDLED}/${platform}"/bundled-extensions*
  done
  echo 'doctor = "Check the local setup"' > "${BUNDLED}/lstk-extensions.toml"
  echo 'fake bundle notices' > "${BUNDLED}/bundled-extensions.THIRD_PARTY_NOTICES.txt"
  echo 'fake bundle terms' > "${BUNDLED}/bundled-extensions.LICENSE.txt"

  local d goplat bin
  for d in ${NPM_DIRS}; do
    goplat="$(dir_to_goplatform "${d}")"
    mkdir -p "${NPM}/${d}"
    bin="lstk"
    case "${goplat}" in windows_*) bin="lstk.exe" ;; esac
    echo "lstk binary" > "${NPM}/${d}/${bin}"
    echo "apache" > "${NPM}/${d}/LICENSE"
    printf '{\n  "name": "@localstack/lstk_%s",\n  "version": "0.1.0",\n  "bin": {\n    "lstk_%s": "%s"\n  },\n  "files": [\n    "LICENSE"\n  ],\n  "license": "Apache-2.0"\n}\n' \
      "${goplat}" "${goplat}" "${bin}" > "${NPM}/${d}/package.json"
  done
  mkdir -p "${NPM}/lstk"
  echo "launcher" > "${NPM}/lstk/index.js"
  printf '{\n  "name": "@localstack/lstk",\n  "version": "0.1.0",\n  "bin": {\n    "lstk": "index.js"\n  },\n  "files": [],\n  "license": "Apache-2.0"\n}\n' > "${NPM}/lstk/package.json"
}

license_field() {
  node -e 'const p=JSON.parse(require("fs").readFileSync(process.argv[1]));console.log(p.license||"")' "$1"
}

files_field() {
  node -e 'const p=JSON.parse(require("fs").readFileSync(process.argv[1]));console.log((p.files||[]).join(" "))' "$1"
}

echo "== add-bundled-to-npm.sh =="

begin_test "copies the matching platform binary and the toml into every platform package"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
assert_file_exists "${NPM}/lstk-darwin-arm-64-v-8-0/bundled-extensions"
assert_file_contains "${NPM}/lstk-darwin-arm-64-v-8-0/bundled-extensions" "darwin_arm64"
assert_file_exists "${NPM}/lstk-linux-amd-64-v-1/bundled-extensions"
assert_file_contains "${NPM}/lstk-linux-amd-64-v-1/bundled-extensions" "linux_amd64"
assert_file_exists "${NPM}/lstk-windows-amd-64-v-1/bundled-extensions.exe"
assert_file_contains "${NPM}/lstk-windows-amd-64-v-1/bundled-extensions.exe" "windows_amd64"
assert_file_exists "${NPM}/lstk-windows-arm-64-v-8-0/bundled-extensions.exe"
assert_file_contains "${NPM}/lstk-windows-arm-64-v-8-0/bundled-extensions.exe" "windows_arm64"
assert_file_exists "${NPM}/lstk-darwin-amd-64-v-1/lstk-extensions.toml"

begin_test "copies the bundle's licence documents into every platform package and registers them"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
for d in ${NPM_DIRS}; do
  assert_file_contains "${NPM}/${d}/bundled-extensions.THIRD_PARTY_NOTICES.txt" "fake bundle notices"
  assert_file_contains "${NPM}/${d}/bundled-extensions.LICENSE.txt" "fake bundle terms"
done
LAST_OUTPUT="$(files_field "${NPM}/lstk-linux-amd-64-v-1/package.json")"
assert_output_contains "bundled-extensions.THIRD_PARTY_NOTICES.txt"
assert_output_contains "bundled-extensions.LICENSE.txt"
# The publisher's own entries survive.
assert_output_contains "LICENSE"

begin_test "relabels the platform packages, which hold the proprietary bundle, and not the wrapper"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
LAST_OUTPUT="$(license_field "${NPM}/lstk-darwin-arm-64-v-8-0/package.json")"
assert_output_contains "Apache-2.0 AND LicenseRef-LocalStack-Proprietary"
LAST_OUTPUT="$(license_field "${NPM}/lstk-windows-amd-64-v-1/package.json")"
assert_output_contains "Apache-2.0 AND LicenseRef-LocalStack-Proprietary"
LAST_OUTPUT="$(license_field "${NPM}/lstk/package.json")"
assert_output_contains "Apache-2.0"
assert_output_lacks "Proprietary"

begin_test "fails when the bundle's licence documents are missing"
setup_workspace
rm "${BUNDLED}/bundled-extensions.THIRD_PARTY_NOTICES.txt"
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_fails
assert_output_contains "bundled-extensions.THIRD_PARTY_NOTICES.txt"

begin_test "the copied binary keeps its executable bit"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
assert_executable "${NPM}/lstk-linux-arm-64-v-8-0/bundled-extensions"

begin_test "registers the files in each platform package's files allowlist"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
LAST_OUTPUT="$(files_field "${NPM}/lstk-darwin-arm-64-v-8-0/package.json")"
assert_output_contains "bundled-extensions"
assert_output_contains "lstk-extensions.toml"
LAST_OUTPUT="$(files_field "${NPM}/lstk-windows-amd-64-v-1/package.json")"
assert_output_contains "bundled-extensions.exe"
assert_output_contains "lstk-extensions.toml"

begin_test "npm would actually pack the registered files"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
run_script npm pack --dry-run "${NPM}/lstk-darwin-arm-64-v-8-0"
assert_ok
assert_output_contains "bundled-extensions"
assert_output_contains "lstk-extensions.toml"
assert_output_contains "bundled-extensions.THIRD_PARTY_NOTICES.txt"
assert_output_contains "bundled-extensions.LICENSE.txt"
assert_output_contains " lstk"

begin_test "sets the repository on every package, the wrapper included"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
for d in lstk lstk-darwin-arm-64-v-8-0 lstk-windows-amd-64-v-1; do
  LAST_OUTPUT="$(node -e 'const p=JSON.parse(require("fs").readFileSync(process.argv[1]));console.log(JSON.stringify(p.repository))' "${NPM}/${d}/package.json")"
  assert_output_contains '{"type":"git","url":"git+https://github.com/localstack/lstk.git"}'
done

begin_test "leaves the wrapper package's other fields untouched"
setup_workspace
before="$(node -e 'const p=JSON.parse(require("fs").readFileSync(process.argv[1]));delete p.repository;console.log(JSON.stringify(p))' "${NPM}/lstk/package.json")"
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
assert_file_absent "${NPM}/lstk/bundled-extensions"
assert_file_absent "${NPM}/lstk/lstk-extensions.toml"
after="$(node -e 'const p=JSON.parse(require("fs").readFileSync(process.argv[1]));delete p.repository;console.log(JSON.stringify(p))' "${NPM}/lstk/package.json")"
[ "${after}" = "${before}" ] || fail "wrapper package.json was modified beyond repository"
assert_file_contains "${NPM}/lstk/index.js" "launcher"

begin_test "fails naming the package when its platform has no staged bundle"
setup_workspace
rm -rf "${BUNDLED}/windows_arm64"
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_fails
assert_output_contains "lstk-windows-arm-64-v-8-0"
assert_output_contains "windows_arm64"

begin_test "fails when the toml is missing"
setup_workspace
rm "${BUNDLED}/lstk-extensions.toml"
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_fails
assert_output_contains "lstk-extensions.toml"

begin_test "is idempotent: a second run does not duplicate files entries"
setup_workspace
run_script "${ADD}" "${NPM}" "${BUNDLED}"
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_ok
count="$(files_field "${NPM}/lstk-linux-amd-64-v-1/package.json" | tr ' ' '\n' | grep -c '^bundled-extensions$' || true)"
[ "${count}" -eq 1 ] || fail "expected one bundled-extensions entry, got ${count}"

begin_test "fails when there are no platform packages at all"
setup_workspace
rm -rf "${NPM}"/lstk-*
run_script "${ADD}" "${NPM}" "${BUNDLED}"
assert_fails
assert_output_contains "no platform packages"

begin_test "missing arguments print usage and fail"
run_script "${ADD}"
assert_fails
assert_output_contains "sage"

finish_suite
