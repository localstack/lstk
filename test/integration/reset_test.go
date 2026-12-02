package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockResetServer returns a test server that records POST /_localstack/state/reset calls and replies with status.
func mockResetServer(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_localstack/state/reset" && r.Method == http.MethodPost {
			calls.Add(1)
			w.WriteHeader(status)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// mockUnlicensedEmulator mimics an AWS emulator whose license lacks the paid
// platform plugins: their /_localstack routes are never registered, so the
// emulator answers them with its generic JSON 404.
func mockUnlicensedEmulator(t *testing.T) *httptest.Server {
	t.Helper()
	health := awsHealthHandler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_localstack/health" {
			health.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message": "Not Found"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func unlicensedEmulatorEnv(t *testing.T) env.Environ {
	t.Helper()
	return append(env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.DisableEvents, "1"), unreachableDockerHost)
}

// TestResetFeatureUnavailable reproduces DEVX-1335: on a plan without state
// reset, `lstk reset` printed the raw `status 404: {"message": "Not Found"}`.
func TestResetFeatureUnavailable(t *testing.T) {
	t.Parallel()
	srv := mockUnlicensedEmulator(t)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), unlicensedEmulatorEnv(t),
		"--endpoint-url", srv.URL, "--non-interactive", "reset", "--force",
	)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "Reset is not available on your LocalStack plan")
	assert.Contains(t, stdout, "https://www.localstack.cloud/pricing")
	assert.NotContains(t, stdout+stderr, "status 404")
	assert.NotContains(t, stdout+stderr, "Not Found")
}

func TestResetJSONFeatureUnavailable(t *testing.T) {
	t.Parallel()
	srv := mockUnlicensedEmulator(t)

	stdout, _, err := runLstk(t, testContext(t), t.TempDir(), unlicensedEmulatorEnv(t),
		"--endpoint-url", srv.URL, "reset", "--force", "--json",
	)
	requireExitCode(t, 1, err)

	envelope := decodeEnvelope(t, stdout)
	assert.Equal(t, "error", envelope.Status)
	require.NotNil(t, envelope.Error)
	assert.Equal(t, "LICENSE_NOT_COVERED", envelope.Error.Code)
	assert.Equal(t, "AUTH", envelope.Error.Category)
}

func TestResetSucceedsWithForce(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	startTestContainer(t, ctx)
	srv, calls := mockResetServer(t, http.StatusOK)

	stdout, stderr, err := runLstk(t, ctx, t.TempDir(),
		env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.LocalStackHost, lsHost(srv)),
		"--non-interactive", "reset", "--force",
	)
	require.NoError(t, err, "lstk reset failed: %s", stderr)
	assert.Contains(t, stdout, "Emulator state reset")
	assert.Equal(t, int32(1), calls.Load(), "reset endpoint should be called exactly once")
}

func TestResetFailsWithoutForceInNonInteractive(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	// Container required: the --force check runs after container discovery,
	// so without a running emulator the test would fail at "not running" first.
	startTestContainer(t, ctx)
	srv, calls := mockResetServer(t, http.StatusOK)

	_, stderr, err := runLstk(t, ctx, t.TempDir(),
		env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.LocalStackHost, lsHost(srv)),
		"--non-interactive", "reset",
	)
	requireExitCode(t, 1, err)
	assert.Contains(t, stderr, "--force")
	assert.Equal(t, int32(0), calls.Load(), "reset endpoint should not be called when confirmation is required")
}

func TestResetLocalStackNotRunning(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	// Intentionally no startTestContainer: the emulator is not running.

	stdout, _, err := runLstk(t, ctx, t.TempDir(), testEnvWithHome(t.TempDir(), ""),
		"--non-interactive", "reset", "--force",
	)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "not running")
}

func TestResetReturnsErrorOnAPIFailure(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	startTestContainer(t, ctx)
	srv, _ := mockResetServer(t, http.StatusInternalServerError)

	_, stderr, err := runLstk(t, ctx, t.TempDir(),
		env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.LocalStackHost, lsHost(srv)),
		"--non-interactive", "reset", "--force",
	)
	requireExitCode(t, 1, err)
	assert.NotEmpty(t, stderr)
}

func TestResetTelemetryEmitted(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	startTestContainer(t, ctx)
	srv, _ := mockResetServer(t, http.StatusOK)

	analyticsSrv, events := mockAnalyticsServer(t)
	_, stderr, err := runLstk(t, ctx, t.TempDir(),
		env.Environ(testEnvWithHome(t.TempDir(), "")).
			With(env.LocalStackHost, lsHost(srv)).
			With(env.AnalyticsEndpoint, analyticsSrv.URL),
		"--non-interactive", "reset", "--force",
	)
	require.NoError(t, err, "lstk reset failed: %s", stderr)
	assertCommandTelemetry(t, events, "reset", 0)
}

func TestResetTelemetryOnFailure(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	// No container running → "LocalStack is not running" failure.

	analyticsSrv, events := mockAnalyticsServer(t)
	_, _, err := runLstk(t, ctx, t.TempDir(),
		env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.AnalyticsEndpoint, analyticsSrv.URL),
		"--non-interactive", "reset", "--force",
	)
	requireExitCode(t, 1, err)
	assertCommandTelemetry(t, events, "reset", 1)
}

func TestResetInteractive(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	startTestContainer(t, testContext(t))

	startReset := func(t *testing.T, srv *httptest.Server) *ptyProc {
		t.Helper()
		p := startLstkInPTY(t, testContext(t),
			env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.LocalStackHost, lsHost(srv)), "reset")
		p.waitForOutput("Reset emulator state?", "confirmation prompt should appear")
		return p
	}

	t.Run("confirms with y", func(t *testing.T) {
		srv, calls := mockResetServer(t, http.StatusOK)
		p := startReset(t, srv)
		p.write("y")
		out, err := p.wait()
		require.NoError(t, err)

		assert.Contains(t, out, "Emulator state reset")
		assert.Equal(t, int32(1), calls.Load(), "reset endpoint should be called after confirmation")
	})

	t.Run("cancels with n", func(t *testing.T) {
		srv, calls := mockResetServer(t, http.StatusOK)
		p := startReset(t, srv)
		p.write("n")
		out, err := p.wait()
		require.NoError(t, err)

		assert.Contains(t, out, "Cancelled")
		assert.Equal(t, int32(0), calls.Load(), "reset endpoint must not be called when user cancels")
	})
}

func TestResetJSONSucceeds(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	startTestContainer(t, ctx)
	srv, calls := mockResetServer(t, http.StatusOK)

	stdout, stderr, err := runLstk(t, ctx, t.TempDir(),
		env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.LocalStackHost, lsHost(srv)),
		"reset", "--force", "--json",
	)
	require.NoError(t, err, "lstk reset --json failed: %s", stderr)
	requireExitCode(t, 0, err)
	assert.Equal(t, int32(1), calls.Load(), "reset endpoint should be called exactly once")

	envelope := decodeEnvelope(t, stdout)
	assert.Equal(t, "ok", envelope.Status)
	assert.Equal(t, "reset", envelope.Command)

	var data struct {
		Emulator struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"emulator"`
		Reset bool `json:"reset"`
	}
	require.NoError(t, json.Unmarshal(envelope.Data, &data))
	assert.Equal(t, "aws", data.Emulator.Type)
	assert.True(t, data.Reset)
}

func TestResetJSONRequiresConfirmation(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	// Container required: the --force check runs after container discovery,
	// so without a running emulator the test would hit "not running" first.
	startTestContainer(t, ctx)

	stdout, _, err := runLstk(t, ctx, t.TempDir(), testEnvWithHome(t.TempDir(), ""), "reset", "--json")
	requireExitCode(t, 3, err)

	envelope := decodeEnvelope(t, stdout)
	assert.Equal(t, "error", envelope.Status)
	require.NotNil(t, envelope.Error)
	assert.Equal(t, "CONFIRMATION_REQUIRED", envelope.Error.Code)
	assert.Equal(t, "USAGE", envelope.Error.Category)
	assert.False(t, envelope.Error.Retryable)
}

func TestResetJSONNotConfigured(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	configFile := writeSnowflakeConfig(t, "4566")
	stdout, _, err := runLstk(t, testContext(t), t.TempDir(),
		testEnvWithHome(t.TempDir(), ""), "--config", configFile, "reset", "--force", "--json",
	)
	requireExitCode(t, 1, err)

	envelope := decodeEnvelope(t, stdout)
	assert.Equal(t, "error", envelope.Status)
	require.NotNil(t, envelope.Error)
	assert.Equal(t, "EMULATOR_NOT_CONFIGURED", envelope.Error.Code)
	assert.Equal(t, "EMULATOR", envelope.Error.Category)
}
