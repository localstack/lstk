package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/localstack/lstk/internal/snap"
	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unreachableDockerHost points DOCKER_HOST at a closed TCP port (valid on
// every OS, unlike a unix socket path), so any code path that actually tries
// to talk to Docker fails immediately and loudly — a clean way to prove a
// command took the --endpoint-url path without touching Docker at all,
// without needing a real Docker daemon to be unavailable in the test
// environment.
const unreachableDockerHost = "DOCKER_HOST=tcp://localhost:1"

// awsHealthHandler answers /_localstack/health like a real AWS-flavored
// LocalStack emulator (see the community image payload recorded in design.md's
// research for add-endpoint-url-flag). It also answers /_localstack/resources
// with an empty listing, since a real emulator serves that endpoint and
// `status` treats a failure to fetch resources as fatal — on either the Docker
// or the --endpoint-url path. Shared by awsHealthServer and awsHealthTLSServer
// so the http and https mocks cannot drift apart.
func awsHealthHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_localstack/health":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version":  "3.0.2",
				"edition":  "community",
				"services": map[string]string{"s3": "available", "sqs": "available"},
			})
		case "/_localstack/resources":
			w.Header().Set("Content-Type", "application/x-ndjson")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

// awsHealthServer starts an httptest.Server serving awsHealthHandler.
func awsHealthServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(awsHealthHandler())
}

func writeFakeAWSEcho(t *testing.T) string {
	t.Helper()
	return writeFakeTool(t, "aws", fakeToolConfig{
		Shift:  2,
		Stdout: []string{"ENDPOINT:{arg2}", "ARGS:{args}"},
	})
}

// TestAWSCommandEndpointURLNoDockerRequired proves --endpoint-url (placed
// before the subcommand) lets `lstk aws` skip Docker discovery entirely: with
// DOCKER_HOST pointed at a nonexistent socket, the command must still succeed
// by talking directly to the mock LocalStack server.
func TestAWSCommandEndpointURLNoDockerRequired(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	defer srv.Close()

	fakeDir := writeFakeAWSEcho(t)
	e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", srv.URL, "aws", "s3", "ls")
	require.NoError(t, err, "stderr: %s", stderr)
	snap.Match(t, sanitizeOutput(stdout))
}

// TestAWSCommandEndpointURLAfterSubcommandPassesThrough proves the aws-CLI
// collision fix: --endpoint-url placed AFTER "aws" is the AWS CLI's own
// native flag and must reach the wrapped binary untouched rather than being
// intercepted by lstk. A pre-command --endpoint-url (a distinct mock server)
// is also given, so lstk's own resolution — and thus its Docker bypass —
// succeeds independently of whatever's running locally; the post-command
// occurrence is asserted to show up verbatim in the args forwarded to the
// wrapped binary, not consumed by lstk.
func TestAWSCommandEndpointURLAfterSubcommandPassesThrough(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	defer srv.Close()

	fakeDir := writeFakeAWSEcho(t)
	e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
		"--endpoint-url", srv.URL, "aws", "--endpoint-url", "http://127.0.0.1:9", "s3", "ls")
	require.NoError(t, err, "stderr: %s", stderr)
	// The snapshot pins both facts: lstk's own resolution used the pre-command
	// mock (ENDPOINT line — proven by succeeding at all with DOCKER_HOST
	// broken), and the user's own post-command --endpoint-url reached the
	// wrapped aws binary untouched, appearing in its forwarded args.
	snap.Match(t, sanitizeOutput(stdout))
}

// TestLogsRejectsExplicitEndpointURL proves logs (a Docker-lifecycle command
// with no remote equivalent) rejects an explicit --endpoint-url outright,
// before ever touching Docker.
func TestLogsRejectsExplicitEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	// The rejection is rendered as an ErrorEvent through the plain sink
	// (stdout), with a silent error returned so the top-level handler doesn't
	// print a second copy to stderr.
	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "logs", "--endpoint-url", "http://localhost:4566")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

// TestVolumePathRejectsExplicitEndpointURL mirrors the logs case for the
// other Docker-lifecycle/filesystem commands.
func TestVolumePathRejectsExplicitEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir())

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "volume", "path", "--endpoint-url", "http://localhost:4566")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

// TestStartRejectsExplicitEndpointURL proves `start` (previously missing from
// the exclusion list entirely) rejects an explicit --endpoint-url before ever
// touching Docker, exactly like logs/stop/restart/volume.
func TestStartRejectsExplicitEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "start", "--endpoint-url", "http://localhost:4566")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

// The following tests prove the corrected behavior from design.md's Decision
// 5: an *ambient* LSTK_ENDPOINT_URL/AWS_ENDPOINT_URL (no explicit flag) is now
// rejected too, not silently ignored — for every Docker-lifecycle/filesystem
// command, including the newly-added `start`. None of these touch Docker (a
// broken DOCKER_HOST proves it), matching the requirement that rejection
// never depends on checking local emulator state first.

func TestLogsRejectsAmbientEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With("LSTK_ENDPOINT_URL", "http://localhost:4566")
	e = append(e, unreachableDockerHost)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "logs")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

func TestStopRejectsAmbientEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With("LSTK_ENDPOINT_URL", "http://localhost:4566")
	e = append(e, unreachableDockerHost)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "stop")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

func TestRestartRejectsAmbientEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With("AWS_ENDPOINT_URL", "http://localhost:4566")
	e = append(e, unreachableDockerHost)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "restart")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

func TestVolumePathRejectsAmbientEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With("LSTK_ENDPOINT_URL", "http://localhost:4566")

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "volume", "path")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

func TestVolumeClearRejectsAmbientEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With("LSTK_ENDPOINT_URL", "http://localhost:4566")

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "volume", "clear")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

func TestStartRejectsAmbientEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With("LSTK_ENDPOINT_URL", "http://localhost:4566")
	e = append(e, unreachableDockerHost)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "start")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

// TestSnapshotShowIgnoresEndpointURL proves `snapshot show` silently ignores
// --endpoint-url (it only ever talks to the LocalStack platform API, which is
// account-scoped rather than emulator-scoped) rather than rejecting it: with
// the platform API pointed at an unreachable address, the command still
// attempts — and fails on — that platform call, not on flag validation.
func TestSnapshotShowIgnoresEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With(env.APIEndpoint, "http://127.0.0.1:1")

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "snapshot", "show", "pod:my-baseline", "--endpoint-url", "http://localhost:4566")
	require.Error(t, err)
	assert.NotContains(t, stdout, "does not support --endpoint-url")
	assert.NotContains(t, stderr, "does not support --endpoint-url")
}

// TestSnapshotListBareIgnoresEndpointURL mirrors the show case for `snapshot
// list` with no s3:// argument.
func TestSnapshotListBareIgnoresEndpointURL(t *testing.T) {
	t.Parallel()
	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).With(env.APIEndpoint, "http://127.0.0.1:1")

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "snapshot", "list", "--endpoint-url", "http://localhost:4566")
	require.Error(t, err)
	assert.NotContains(t, stdout, "does not support --endpoint-url")
	assert.NotContains(t, stderr, "does not support --endpoint-url")
}

// TestStatusEndpointURLRendersReducedOutput proves `status` skips Docker
// entirely for an externally-managed endpoint and renders reachability +
// detected type + version, without container/uptime fields.
func TestStatusEndpointURLRendersReducedOutput(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	defer srv.Close()

	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", srv.URL, "status")
	require.NoError(t, err, "stderr: %s", stderr)
	// The snapshot pins the reduced remote-status card: running headline and
	// endpoint only — no Container/Uptime lines, which need local Docker.
	snap.Match(t, sanitizeOutput(stdout))
}

// TestStatusEndpointURLShowsResources proves the resources bug fix: `status`
// against an externally-managed endpoint reports deployed resources for an
// AWS-typed target exactly as it does for a Docker-managed one — deployed
// resources are an ordinary emulator API call (/_localstack/resources), not
// Docker-derived, so there was no reason the initial cut of this change
// omitted them entirely.
func TestStatusEndpointURLShowsResources(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_localstack/health":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version":  "3.0.2",
				"services": map[string]string{"s3": "available", "sqs": "available"},
			})
		case "/_localstack/resources":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"AWS::S3::Bucket": [{"region_name": "us-east-1", "account_id": "000000000000", "id": "my-test-bucket"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", srv.URL, "status", "--resources")
	require.NoError(t, err, "stderr: %s", stderr)
	snap.Match(t, sanitizeOutput(stdout))
}

// TestStatusEndpointURLInteractiveRendersTUI proves `status` against an
// externally-managed endpoint renders through the same Bubble Tea TUI as the
// Docker-managed path when attached to a terminal. It used to hardcode the
// plain sink regardless of interactive mode, so `--endpoint-url status` came
// out unstyled and without the blank lines the TUI puts around the resource
// summary — visibly different output for the same command.
func TestStatusEndpointURLInteractiveRendersTUI(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_localstack/health":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version":  "3.0.2",
				"services": map[string]string{"s3": "available"},
			})
		case "/_localstack/resources":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"AWS::S3::Bucket": [{"region_name": "us-east-1", "account_id": "000000000000", "id": "my-test-bucket"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	e := append(env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.DisableEvents, "1"), unreachableDockerHost)
	p := startLstkInPTY(t, testContext(t), e, "--endpoint-url", srv.URL, "status", "--resources")
	_, err := p.wait()
	require.NoError(t, err)

	lines := ptyLines(p.out.String())
	summary := -1
	for i, line := range lines {
		if strings.Contains(line, "resources ·") {
			summary = i
			break
		}
	}
	require.NotEqual(t, -1, summary, "resource summary should be rendered, got:\n%s", strings.Join(lines, "\n"))
	require.Greater(t, summary, 0)
	assert.Empty(t, lines[summary-1], "TUI puts a blank line before the resource summary")
	assert.Empty(t, lines[summary+1], "TUI puts a blank line after the resource summary")

	joined := strings.Join(lines, "\n")
	assert.Contains(t, joined, "my-test-bucket")
	assert.NotContains(t, joined, "Container:")
	assert.NotContains(t, joined, "Uptime:")
}

// TestStatusUnreachableEndpointURLFailsClosed proves an endpoint that
// doesn't look like a genuine LocalStack instance is rejected with a clear
// error rather than silently proceeding.
func TestStatusUnreachableEndpointURLFailsClosed(t *testing.T) {
	t.Parallel()
	notLocalStack := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer notLocalStack.Close()

	e := env.With(env.DisableEvents, "1").WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	_, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", notLocalStack.URL, "status")
	require.Error(t, err)
	// The snapshot pins the full error, including that it never suggests
	// `lstk start` — the target is an emulator lstk did not start.
	snap.Match(t, sanitizeOutput(stderr))
}

// TestCDKAWSEndpointURLBypassesDockerCheck proves the BREAKING change:
// AWS_ENDPOINT_URL alone (no --endpoint-url/LSTK_ENDPOINT_URL) now skips
// Docker discovery entirely for an AWS-contacting cdk subcommand, where
// previously it only relabeled the value while Docker discovery still ran.
func TestCDKAWSEndpointURLBypassesDockerCheck(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	defer srv.Close()

	fakeDir := writeFakeCDK(t, "2.1140.0")
	e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir()).
		With("AWS_ENDPOINT_URL", srv.URL)
	e = append(e, unreachableDockerHost)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "cdk", "deploy", "MyStack")
	require.NoError(t, err, "stderr: %s", stderr)
	snap.Match(t, sanitizeOutput(stdout))
}

// TestCDKAWSEndpointURLWrongTypeFails proves the type-detection gate: an
// endpoint detected as non-AWS is rejected with an AWS-specific error for an
// AWS-only proxy command like cdk.
func TestCDKAWSEndpointURLWrongTypeFails(t *testing.T) {
	t.Parallel()
	azureLike := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_localstack/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"services": map[string]string{}})
		case "/_localstack/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "3.0.2"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer azureLike.Close()

	fakeDir := writeFakeCDK(t, "2.1140.0")
	e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
	e = append(e, unreachableDockerHost)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", azureLike.URL, "cdk", "deploy", "MyStack")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stdout))
}

// The display name already ends in "Emulator", so the message must not add
// another one.
func TestEndpointURLWrongTypeErrorNamesEmulatorOnce(t *testing.T) {
	t.Parallel()
	snowflake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_localstack/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version":  "1.0.0",
			"services": map[string]string{"snowflake": "running"},
		})
	}))
	t.Cleanup(snowflake.Close)
	aws := awsHealthServer(t)
	t.Cleanup(aws.Close)

	tests := []struct {
		name     string
		endpoint string
		args     []string
		want     string
	}{
		{"reset", snowflake.URL, []string{"reset", "--force"}, "reset is only supported for the AWS emulator, but the endpoint at %s is a LocalStack Snowflake Emulator"},
		{"inspect", snowflake.URL, []string{"inspect", "enable"}, "App Inspector is only available for the AWS emulator, but the endpoint at %s is a LocalStack Snowflake Emulator"},
		{"aws", snowflake.URL, []string{"aws", "s3", "ls"}, "lstk aws requires the AWS emulator, but the endpoint at %s is a LocalStack Snowflake Emulator"},
		{"terraform", snowflake.URL, []string{"terraform", "plan"}, "lstk terraform requires the AWS emulator, but the endpoint at %s is a LocalStack Snowflake Emulator"},
		{"sam", snowflake.URL, []string{"sam", "deploy"}, "lstk sam requires the AWS emulator, but the endpoint at %s is a LocalStack Snowflake Emulator"},
		{"az", aws.URL, []string{"--config", azureConfigWithSetupMarker(t), "az", "group", "list"}, "lstk az requires the Azure emulator, but the endpoint at %s is a LocalStack AWS Emulator"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeDir := t.TempDir()
			installFakeTool(t, fakeDir, "aws", fakeToolConfig{Stdout: []string{"ARGS:{args}"}})
			installFakeTool(t, fakeDir, "terraform", fakeToolConfig{Stdout: []string{"ARGS:{args}"}})
			installFakeTool(t, fakeDir, "sam", fakeToolConfig{
				Cases:  []fakeToolCase{{Args: []string{"--version"}, Stdout: []string{"SAM CLI, version 1.140.0"}}},
				Stdout: []string{"ARGS:{args}"},
			})
			installFakeTool(t, fakeDir, "az", fakeToolConfig{Stdout: []string{"ARGS:{args}"}})

			e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
			e = append(e, unreachableDockerHost)

			args := append([]string{"--endpoint-url", tc.endpoint, "--non-interactive"}, tc.args...)
			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, args...)
			require.Error(t, err)
			assert.Regexp(t, "(?m)^Error: "+regexp.QuoteMeta(fmt.Sprintf(tc.want, tc.endpoint))+"$", stdout+"\n"+stderr)
		})
	}
}

func TestAWSCommandExportsEndpointURLToChild(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	t.Cleanup(srv.Close)

	fakeDir := writeFakeTool(t, "aws", fakeToolConfig{
		Shift: 2,
		Stdout: []string{
			"ENDPOINT:{arg2}",
			"AWS_ENDPOINT_URL={env:AWS_ENDPOINT_URL-<unset>}",
			"AWS_IGNORE_CONFIGURED_ENDPOINT_URLS={env:AWS_IGNORE_CONFIGURED_ENDPOINT_URLS-<unset>}",
			"AWS_ENDPOINT_URL_S3={env:AWS_ENDPOINT_URL_S3-<unset>}",
			"AWS_ENDPOINT_URL_CLOUDFORMATION={env:AWS_ENDPOINT_URL_CLOUDFORMATION-<unset>}",
		},
	})

	for _, withProfile := range []bool{false, true} {
		t.Run(fmt.Sprintf("profile=%v", withProfile), func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if withProfile {
				writeAWSProfile(t, home)
			}
			e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(home).
				With("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "true").
				With("AWS_ENDPOINT_URL_S3", "http://s3.example.test:4566").
				With("AWS_ENDPOINT_URL_CLOUDFORMATION", "http://cloudformation.example.test:4566")
			e = append(e, unreachableDockerHost)

			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
				"--endpoint-url", srv.URL, "aws", "lambda-web", "deploy")
			require.NoError(t, err, "stderr: %s", stderr)
			assert.Contains(t, stdout, "ENDPOINT:"+srv.URL)
			assert.Contains(t, stdout, "AWS_ENDPOINT_URL="+srv.URL)
			assert.Contains(t, stdout, "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=false")
			// The aws CLI ranks a service-specific endpoint above AWS_ENDPOINT_URL (DEVX-1347).
			assert.Contains(t, stdout, "AWS_ENDPOINT_URL_S3=<unset>")
			assert.Contains(t, stdout, "AWS_ENDPOINT_URL_CLOUDFORMATION=<unset>")
		})
	}
}

// S3's endpoint rules send Multi-Region Access Point ARNs to s3-global.amazonaws.com
// even with --endpoint-url set, so lstk aws must make the CLI refuse them (DEVX-1346).
func TestAWSCommandDisablesMultiRegionAccessPoints(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	t.Cleanup(srv.Close)

	fakeDir := writeFakeTool(t, "aws", fakeToolConfig{
		Stdout: []string{"AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS={env:AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS-<unset>}"},
	})

	for _, tc := range []struct {
		name        string
		withProfile bool
	}{{"no profile", false}, {"localstack profile", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if tc.withProfile {
				writeAWSProfile(t, home)
			}
			e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(home).
				With("AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS", "false")
			e = append(e, unreachableDockerHost)

			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
				"--endpoint-url", srv.URL, "aws", "s3api", "list-objects-v2", "--bucket", "arn:aws:s3::123456789012:accesspoint/x.mrap")
			require.NoError(t, err, "stderr: %s", stderr)
			assert.Contains(t, stdout, "AWS_S3_DISABLE_MULTIREGION_ACCESS_POINTS=true")
		})
	}
}

// fusionServices is an abridged copy of the services a Fusion emulator
// (2026.12.0) lists in /_localstack/health: AWS keys, Azure resource
// providers, and services of further emulators.
func fusionServices() map[string]string {
	return map[string]string{
		"s3":                  "available",
		"sqs":                 "available",
		"lambda":              "available",
		"Microsoft.Resources": "available",
		"Microsoft.Storage":   "available",
		"gcp-storage":         "available",
		"stripe-app-emulator": "available",
	}
}

// fakeEmulatorServer answers /_localstack/health with health and
// /_localstack/resources with an empty listing, and records the path of every
// other request (answered with a JSON 404), so a test can tell a command got
// past the endpoint type check by the requests it went on to make.
func fakeEmulatorServer(t *testing.T, health map[string]any) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_localstack/health":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(health)
		case "/_localstack/resources":
			w.Header().Set("Content-Type", "application/x-ndjson")
		default:
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message": "Not Found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

func fusionHealthServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	return fakeEmulatorServer(t, map[string]any{"version": "2026.12.0", "edition": "pro", "services": fusionServices()})
}

// fusionWithSnowflakeHealthServer is a Fusion emulator that also lists
// snowflake, which must not turn it into the Snowflake emulator.
func fusionWithSnowflakeHealthServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	services := fusionServices()
	services["snowflake"] = "available"
	return fakeEmulatorServer(t, map[string]any{"version": "2026.12.0", "edition": "pro", "services": services})
}

// snowflake2026HealthServer is the Snowflake image's real health payload: the
// same 2026.12 version as Fusion, so the version cannot identify Fusion.
func snowflake2026HealthServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv, _ := fakeEmulatorServer(t, map[string]any{
		"version":  "2026.12.0+cf1805e",
		"edition":  "pro",
		"services": map[string]string{"snowflake": "available"},
	})
	return srv
}

// awsWithoutResourcesHealthServer lists an Azure provider but not
// Microsoft.Resources, so it is not Fusion.
func awsWithoutResourcesHealthServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv, _ := fakeEmulatorServer(t, map[string]any{
		"version":  "2026.12.0",
		"services": map[string]string{"s3": "available", "sqs": "available", "Microsoft.Storage": "available"},
	})
	return srv
}

func fakeProxyToolsEnv(t *testing.T) env.Environ {
	t.Helper()
	fakeDir := t.TempDir()
	installFakeTool(t, fakeDir, "aws", fakeToolConfig{Stdout: []string{"ARGS:{args}"}})
	installFakeTool(t, fakeDir, "terraform", fakeToolConfig{
		Cases:  []fakeToolCase{{Args: []string{"providers", "schema"}, Stdout: []string{awsSchemaJSON}}},
		Stdout: []string{"ARGS:{args}"},
	})
	installFakeTool(t, fakeDir, "sam", fakeToolConfig{
		Cases:  []fakeToolCase{{Args: []string{"--version"}, Stdout: []string{"SAM CLI, version 1.140.0"}}},
		Stdout: []string{"ARGS:{args}"},
	})
	installFakeTool(t, fakeDir, "az", fakeToolConfig{Stdout: []string{"ARGS:{args}"}})
	e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
	return append(e, unreachableDockerHost)
}

var wrongTypeErrorRE = regexp.MustCompile(`(?m)(requires the (AWS|Azure) emulator|is only supported for the AWS emulator|is only available for the AWS emulator)`)

func TestAzRunsAgainstFusionEndpoint(t *testing.T) {
	t.Parallel()
	srv, _ := fusionHealthServer(t)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), fakeProxyToolsEnv(t),
		"--endpoint-url", srv.URL, "--config", azureConfigWithSetupMarker(t), "--non-interactive", "az", "group", "list")
	require.NoError(t, err, "stdout: %s\nstderr: %s", stdout, stderr)
	assert.NotRegexp(t, wrongTypeErrorRE, stdout+stderr)
	assert.Contains(t, stdout, "ARGS:group list")
}

func TestAWSFamilyCommandsRunAgainstFusionEndpointListingSnowflake(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		// wantArgs matches the wrapped tool's echo; empty for commands that call
		// the emulator API themselves, which must instead reach a non-health route.
		wantArgs string
	}{
		{"aws", []string{"aws", "s3", "ls"}, `(?m)^ARGS:.*\bs3 ls$`},
		{"terraform", []string{"terraform", "plan"}, `(?m)^ARGS:plan\b`},
		{"sam", []string{"sam", "deploy"}, `(?m)^ARGS:deploy\b`},
		{"reset", []string{"reset", "--force"}, ""},
		{"inspect", []string{"inspect", "enable"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, requested := fusionWithSnowflakeHealthServer(t)

			args := append([]string{"--endpoint-url", srv.URL, "--non-interactive"}, tc.args...)
			stdout, stderr, _ := runLstk(t, testContext(t), t.TempDir(), fakeProxyToolsEnv(t), args...)
			assert.NotRegexp(t, wrongTypeErrorRE, stdout+stderr)
			if tc.wantArgs != "" {
				assert.Regexp(t, tc.wantArgs, stdout)
			} else {
				assert.NotEmpty(t, requested(), "the command never called the emulator API; stdout: %s", stdout)
			}
		})
	}
}

func TestStatusNamesFusionEndpointWithoutProduct(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		server func(*testing.T) (*httptest.Server, func() []string)
	}{
		{"fusion", fusionHealthServer},
		{"fusion listing snowflake", fusionWithSnowflakeHealthServer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, _ := tc.server(t)
			e := append(env.With(env.DisableEvents, "1").WithHome(t.TempDir()), unreachableDockerHost)

			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", srv.URL, "status")
			require.NoError(t, err, "stderr: %s", stderr)
			assert.Regexp(t, `(?m)^\S+ LocalStack Emulator is running$`, stdout)
			assert.Contains(t, stdout, "Version: 2026.12.0")
		})
	}
}

func TestStatusJSONKeepsAWSTypeForFusionEndpoint(t *testing.T) {
	t.Parallel()
	srv, _ := fusionHealthServer(t)
	e := append(env.With(env.DisableEvents, "1").WithHome(t.TempDir()), unreachableDockerHost)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", srv.URL, "status", "--json")
	require.NoError(t, err, "stderr: %s", stderr)

	var envelope struct {
		Data struct {
			Emulators []struct {
				Type string `json:"type"`
			} `json:"emulators"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &envelope), stdout)
	require.Len(t, envelope.Data.Emulators, 1)
	assert.Equal(t, "aws", envelope.Data.Emulators[0].Type)
}

// Endpoints that are not Fusion keep today's classification and errors.
func TestEndpointTypeChecksStillApplyWithoutFusion(t *testing.T) {
	t.Parallel()
	snowflake := snowflake2026HealthServer(t)
	partialAzure := awsWithoutResourcesHealthServer(t)

	for _, tc := range []struct {
		name     string
		endpoint string
		args     []string
		want     string
	}{
		{"aws against snowflake 2026.12", snowflake.URL, []string{"aws", "s3", "ls"}, "lstk aws requires the AWS emulator, but the endpoint at %s is a LocalStack Snowflake Emulator"},
		{"az without Microsoft.Resources", partialAzure.URL, []string{"--config", azureConfigWithSetupMarker(t), "az", "group", "list"}, "lstk az requires the Azure emulator, but the endpoint at %s is a LocalStack AWS Emulator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{"--endpoint-url", tc.endpoint, "--non-interactive"}, tc.args...)
			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), fakeProxyToolsEnv(t), args...)
			require.Error(t, err)
			assert.Regexp(t, "(?m)^Error: "+regexp.QuoteMeta(fmt.Sprintf(tc.want, tc.endpoint))+"$", stdout+"\n"+stderr)
		})
	}

	t.Run("status without Microsoft.Resources", func(t *testing.T) {
		t.Parallel()
		e := append(env.With(env.DisableEvents, "1").WithHome(t.TempDir()), unreachableDockerHost)
		stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "--endpoint-url", partialAzure.URL, "status")
		require.NoError(t, err, "stderr: %s", stderr)
		assert.Regexp(t, `(?m)^\S+ LocalStack AWS Emulator is running$`, stdout)
	})
}
