package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createMockAPIServer creates a mock LocalStack API server for testing
func createMockAPIServer(t *testing.T, licenseToken string, confirmed bool) *httptest.Server {
	authReqID := "test-auth-req-id"
	exchangeToken := "test-exchange-token"
	bearerToken := "Bearer test-bearer-token"

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/auth/request":
			// Validate request payload
			var payload map[string]string
			err := json.NewDecoder(r.Body).Decode(&payload)
			require.NoError(t, err, "failed to decode auth request payload")
			assert.Equal(t, "lstk", payload["actor"], "actor should be lstk")
			assert.NotEmpty(t, payload["version"], "version should not be empty")

			w.WriteHeader(http.StatusCreated)
			err = json.NewEncoder(w).Encode(map[string]string{
				"id":             authReqID,
				"code":           "TEST123",
				"exchange_token": exchangeToken,
			})
			require.NoError(t, err)

		case r.Method == "GET" && r.URL.Path == fmt.Sprintf("/v1/auth/request/%s", authReqID):
			w.WriteHeader(http.StatusOK)
			err := json.NewEncoder(w).Encode(map[string]bool{
				"confirmed": confirmed,
			})
			require.NoError(t, err)

		case r.Method == "POST" && r.URL.Path == fmt.Sprintf("/v1/auth/request/%s/exchange", authReqID):
			w.WriteHeader(http.StatusOK)
			err := json.NewEncoder(w).Encode(map[string]string{
				"id":         authReqID,
				"auth_token": bearerToken,
			})
			require.NoError(t, err)

		case r.Method == "GET" && r.URL.Path == "/v1/license/credentials":
			w.WriteHeader(http.StatusOK)
			err := json.NewEncoder(w).Encode(map[string]string{
				"token": licenseToken,
			})
			require.NoError(t, err)

		case r.Method == "POST" && r.URL.Path == "/v1/license/request":
			w.WriteHeader(http.StatusOK)

		default:
			t.Logf("Unhandled request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// installNoopBrowserLauncher sets LSTK_BROWSER_CMD in this process's env, which
// every test env inherits, to a stand-in that exits 0, and returns its dir. It is
// suite-wide because any interactive `start`/`login` without a token reaches the
// device flow, so per-test stubbing kept leaking real browser tabs.
func installNoopBrowserLauncher() (string, error) {
	dir, err := os.MkdirTemp("", "lstk-browser-noop-*")
	if err != nil {
		return "", err
	}
	bin, err := installFakeToolAt(dir, "browser-noop", fakeToolConfig{})
	if err != nil {
		return dir, err
	}
	return dir, os.Setenv(string(env.BrowserCmd), bin)
}

// fakeBrowserOpener redirects the login flow's browser launch to a recorder
// that captures the URL instead of spawning a real browser tab. It returns
// the augmented environment and a reader for the recorded URL. On unix the
// fakes sit on PATH under the provider names github.com/pkg/browser shells
// out to (open on macOS; xdg-open, x-www-browser, www-browser on Linux),
// exercising the real launcher path. On Windows pkg/browser opens URLs via
// the ShellExecute Win32 call — no subprocess, no PATH lookup — so the
// recorder is injected through lstk's test-only LSTK_BROWSER_CMD hook.
func fakeBrowserOpener(t *testing.T, environ env.Environ) (env.Environ, func() string) {
	t.Helper()
	dir := t.TempDir()
	record := filepath.Join(dir, "opened-url")
	if runtime.GOOS == "windows" {
		installFakeTool(t, dir, "browser-opener", fakeToolConfig{RecordFile: record, RecordContent: "{arg1}"})
		environ = environ.With(env.BrowserCmd, filepath.Join(dir, execName("browser-opener")))
	} else {
		for _, name := range []string{"open", "xdg-open", "x-www-browser", "www-browser"} {
			installFakeTool(t, dir, name, fakeToolConfig{RecordFile: record, RecordContent: "{arg1}"})
		}
		// The hook takes precedence over PATH, so TestMain's suite-wide no-op
		// has to go for these fakes to be reached at all.
		environ = environ.Without(env.BrowserCmd).
			With(env.Path, dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return environ, func() string {
		b, _ := os.ReadFile(record)
		return string(b)
	}
}

func TestDeviceFlowSuccess(t *testing.T) {
	cleanup()
	t.Cleanup(cleanup)

	licenseToken := "test-license-token"

	// Create mock API server that returns a synthetic token
	mockServer := createMockAPIServer(t, licenseToken, true)
	defer mockServer.Close()

	analyticsSrv, events := mockAnalyticsServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	environ, openedURL := fakeBrowserOpener(t, env.Without(env.AuthToken).With(env.APIEndpoint, mockServer.URL).With(env.WebAppURL, mockServer.URL).With(env.AnalyticsEndpoint, analyticsSrv.URL))

	p := startLstkInPTY(t, ctx, environ, "login")

	// Wait for the auth completion prompt, then press ENTER.
	p.waitForOutput("Press any key when complete", "auth completion prompt should appear")
	p.write("\r")

	out, err := p.wait()
	require.NoError(t, err, "login should succeed: %s", out)
	requireExitCode(t, 0, err)
	assert.Equal(t, mockServer.URL+"/auth/request/test-auth-req-id?code=TEST123", openedURL(), "login should open the auth URL in a browser")
	assert.Contains(t, out, "Opening browser to login...")
	assert.Contains(t, out, "Browser didn't open? Visit")
	assert.Contains(t, out, "/auth/request/test-auth-req-id?code=TEST123")
	assert.Contains(t, out, "Waiting for authorization")
	assert.Contains(t, out, "Checking if auth request is confirmed")
	assert.Contains(t, out, "Auth request confirmed")
	assert.Contains(t, out, "Fetching license token")
	assert.Contains(t, out, "Login successful")
	assertAIAgentGuide(t, out)

	// Verify token was stored in keyring
	storedToken, err := GetAuthTokenFromKeyring()
	require.NoError(t, err)
	assert.Equal(t, licenseToken, storedToken)
	assertCommandTelemetry(t, events, "login", 0)
}

func TestDeviceFlowFailure_RequestNotConfirmed(t *testing.T) {
	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockAPIServer(t, "", false)
	defer mockServer.Close()

	analyticsSrv, events := mockAnalyticsServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	environ, openedURL := fakeBrowserOpener(t, env.Without(env.AuthToken).With(env.APIEndpoint, mockServer.URL).With(env.WebAppURL, mockServer.URL).With(env.AnalyticsEndpoint, analyticsSrv.URL))

	p := startLstkInPTY(t, ctx, environ, "login")

	// Wait for the auth completion prompt, then press ENTER.
	p.waitForOutput("Press any key when complete", "auth completion prompt should appear")
	p.write("\r")

	out, err := p.wait()
	require.Error(t, err, "expected login to fail when request not confirmed")
	requireExitCode(t, 1, err)
	assert.Equal(t, mockServer.URL+"/auth/request/test-auth-req-id?code=TEST123", openedURL(), "login should open the auth URL in a browser")
	assert.Contains(t, out, "Opening browser to login...")
	assert.Contains(t, out, "Browser didn't open? Visit")
	assert.Contains(t, out, "/auth/request/test-auth-req-id?code=TEST123")
	assert.Contains(t, out, "Waiting for authorization")
	assert.Contains(t, out, "Checking if auth request is confirmed")
	assert.Contains(t, out, "auth request not confirmed")
	assert.NotContains(t, out, aiAgentGuideHeading, "the AI agent guide is only for a successful login")

	// Verify no token was stored in keyring
	_, err = GetAuthTokenFromKeyring()
	assert.Error(t, err, "no token should be stored when login fails")
	assertCommandTelemetry(t, events, "login", 1)
}

func TestLoginShortCircuitsWhenEnvTokenSet(t *testing.T) {
	t.Parallel()

	environ := append(testEnvWithHome(t.TempDir(), ""), string(env.AuthToken)+"=fake-env-token")

	out, err := runLstkInPTY(t, testContext(t), environ, "login")
	require.NoError(t, err, "login should succeed when env token is set: %s", out)
	requireExitCode(t, 0, err)
	assert.Contains(t, out, "Using LOCALSTACK_AUTH_TOKEN from the environment")
	assert.NotContains(t, out, "You're already logged in", "lstk never checked the env token, so it must not claim a login")
	assert.NotContains(t, out, "Opening browser")
	assert.NotContains(t, out, "Waiting for authorization")
	assertAIAgentGuide(t, out)
}

func TestLoginShortCircuitsWhenStoredTokenExists(t *testing.T) {
	t.Parallel()

	tmpHome := t.TempDir()
	tokenDir := filepath.Join(tmpHome, ".config", "lstk")
	require.NoError(t, os.MkdirAll(tokenDir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(tokenDir, "auth-token"), []byte("stored-token"), 0600))

	environ := env.Environ(testEnvWithHome(tmpHome, "")).Without(env.AuthToken)

	out, err := runLstkInPTY(t, testContext(t), environ, "login")
	require.NoError(t, err, "login should succeed when stored token exists: %s", out)
	requireExitCode(t, 0, err)
	assert.Contains(t, out, "You're already logged in")
	assert.NotContains(t, out, "Opening browser")
	assert.NotContains(t, out, "Waiting for authorization")
	assertAIAgentGuide(t, out)
}

// TestDefaultTestEnvironmentDoesNotOpenARealBrowser pins installNoopBrowserLauncher:
// it stubs nothing itself, puts recorders on PATH under the names pkg/browser runs,
// and requires lstk never reach them. Unix only: Windows launches via ShellExecute,
// which is unobservable; TestDeviceFlowSuccess covers the hook there.
func TestDefaultTestEnvironmentDoesNotOpenARealBrowser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a browser launch via ShellExecute is not observable")
	}
	t.Parallel()

	mockServer := createMockAPIServer(t, "test-license-token", true)
	defer mockServer.Close()

	dir := t.TempDir()
	record := filepath.Join(dir, "opened-url")
	for _, name := range []string{"open", "xdg-open", "x-www-browser", "www-browser"} {
		installFakeTool(t, dir, name, fakeToolConfig{RecordFile: record, RecordContent: "{arg1}"})
	}

	environ := env.Environ(testEnvWithHome(t.TempDir(), "")).
		Without(env.AuthToken).
		With(env.APIEndpoint, mockServer.URL).
		With(env.WebAppURL, mockServer.URL).
		With(env.Path, dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	p := startLstkInPTY(t, ctx, environ, "login")
	p.waitForOutput("Press any key when complete", "auth completion prompt should appear")
	p.write("\r")

	out, err := p.wait()
	require.NoError(t, err, "login should succeed: %s", out)
	assert.NoFileExists(t, record, "no test may reach the OS browser launcher")
	assert.NotContains(t, out, "Failed to open browser", "the stubbed launcher must still report success")
}
