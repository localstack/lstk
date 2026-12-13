BINARY_NAME=lstk
ifeq ($(OS),Windows_NT)
    BINARY_NAME=lstk.exe
endif
BUILD_DIR=bin
export CGO_ENABLED=0

.PHONY: build clean test test-integration test-scripts check-cask lint-cask lint lint-actions govulncheck mock-generate notices check-notices check-tidy otel telemetry-sink

# Always invoke `go build` and let Go's build cache handle incrementality; a
# file target on bin/lstk would be skipped when the binary exists, even with
# stale sources.
build:
	go build -o $(BUILD_DIR)/$(BINARY_NAME) .

clean:
	rm -rf $(BUILD_DIR)

test:
	@JUNIT=""; [ -n "$$CREATE_JUNIT_REPORT" ] && JUNIT="--junitfile test-results.xml"; \
	go run gotest.tools/gotestsum@latest --format testname $$JUNIT -- ./cmd/... ./internal/...

test-integration: build
	@RUN="$(RUN)" ./scripts/test-integration.sh

# Bash suites for the bundled-extension release helper scripts. They only ever run
# on the Linux release runner, so a bash suite is the faithful test here.
test-scripts:
	@./scripts/bundled-extensions/test-scripts.sh

check-cask:
	@./scripts/check-cask.sh

# THIRD_PARTY_NOTICES.txt is a build output: GoReleaser generates it through a
# `before` hook. `notices` writes it by hand; `check-notices` is the CI gate
# that only fails when a dependency's licence is not allowlisted.
notices:
	@./scripts/third-party-notices/generate.sh

check-notices:
	@./scripts/third-party-notices/generate.sh --check

# Fails when either module's go.mod/go.sum is stale. test/integration replaces
# the root module, so a root-only dependency bump can leave it untidy.
check-tidy:
	go mod tidy -diff
	cd test/integration && go mod tidy -diff

lint-cask:
	@./scripts/lint-cask.sh

otel:
	docker compose -f docker-compose.tracing.yaml up -d

# Print lstk telemetry events locally; point LSTK_ANALYTICS_ENDPOINT at it.
telemetry-sink:
	python3 scripts/telemetry-sink.py

mock-generate:
	go generate ./...

lint:
	@EXPECTED=$$(awk '/^golangci-lint/ {print $$2}' .tool-versions); \
	INSTALLED=$$(golangci-lint version --short 2>/dev/null | sed 's/^v//'); \
	[ "$$INSTALLED" = "$$EXPECTED" ] || { echo "golangci-lint $$EXPECTED required (found: $$INSTALLED)"; exit 1; }
	golangci-lint run --tests ./...
	(cd test/integration && golangci-lint run --tests ./...)

# zizmor audit of workflows, actions and dependabot/pre-commit config, at the
# hook's pinned version. Export GH_TOKEN to match CI's online audits.
lint-actions:
	pre-commit run zizmor --all-files

govulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...
	(cd test/integration && go run golang.org/x/vuln/cmd/govulncheck@latest ./...)
