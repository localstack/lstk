package integration_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNonInteractiveFlagBlocksLogin(t *testing.T) {
	t.Parallel()
	// CI sets LOCALSTACK_AUTH_TOKEN; with a token, login reports "already logged in" instead.
	e := env.Environ(testEnvWithHome(t.TempDir(), "")).Without(env.AuthToken)
	out, err := runLstkInPTY(t, testContext(t), e, "login", "--non-interactive")
	require.Error(t, err, "expected login --non-interactive to fail")
	requireExitCode(t, 1, err)
	assert.Contains(t, out, "login requires an interactive terminal")
	assert.Contains(t, out, "export LOCALSTACK_AUTH_TOKEN=<token>", "the error should give a runnable non-interactive alternative")
	assert.Contains(t, out, agentsMDURL, "an agent hitting this error should be pointed at the agent setup guide")
}

func TestNonInteractiveLoginWhenAlreadyLoggedInShowsAgentGuide(t *testing.T) {
	t.Parallel()
	e := env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.AuthToken, "fake-env-token")

	stdout, stderr, err := runLstk(t, testContext(t), "", e, "login", "--non-interactive")
	require.NoError(t, err, "login with a token already set should succeed non-interactively: %s", stderr)
	assert.Contains(t, stdout, "Using LOCALSTACK_AUTH_TOKEN from the environment")
	assert.NotContains(t, stdout, "You're already logged in", "lstk never checked the env token, so it must not claim a login")
	assertAIAgentGuide(t, stdout)
}

func TestNonInteractiveLoginWithStoredTokenShowsAgentGuide(t *testing.T) {
	t.Parallel()
	tmpHome := t.TempDir()
	tokenDir := filepath.Join(tmpHome, ".config", "lstk")
	require.NoError(t, os.MkdirAll(tokenDir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(tokenDir, "auth-token"), []byte("stored-token"), 0600))
	e := env.Environ(testEnvWithHome(tmpHome, "")).Without(env.AuthToken)

	stdout, stderr, err := runLstk(t, testContext(t), "", e, "login", "--non-interactive")
	require.NoError(t, err, "login with a stored token should succeed non-interactively: %s", stderr)
	assert.Contains(t, stdout, "You're already logged in")
	assertAIAgentGuide(t, stdout)
}

func TestNonInteractiveFlagFailsWithoutToken(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	out, err := runLstkInPTY(t, testContext(t), env.Without(env.AuthToken).With(env.APIEndpoint, mockServer.URL), "start", "--non-interactive")
	require.Error(t, err, "expected start --non-interactive to fail with no auth token")
	requireExitCode(t, 1, err)
	assert.Contains(t, out, "authentication required: set LOCALSTACK_AUTH_TOKEN or run in interactive mode")
	assert.Contains(t, out, agentsMDURL, "an agent starting without a token should be pointed at the agent setup guide")
	assert.Equal(t, 1, strings.Count(out, "LOCALSTACK_AUTH_TOKEN"), "the error title already names the token; the next steps must not repeat it")
}

func TestRootNonInteractiveFlagFailsWithoutToken(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	out, err := runLstkInPTY(t, testContext(t), env.Without(env.AuthToken).With(env.APIEndpoint, mockServer.URL), "--non-interactive")
	require.Error(t, err, "expected lstk --non-interactive to fail with no auth token")
	requireExitCode(t, 1, err)
	assert.Contains(t, out, "authentication required: set LOCALSTACK_AUTH_TOKEN or run in interactive mode")
	assert.Contains(t, out, agentsMDURL, "bare lstk shares start's missing-token error")
}
