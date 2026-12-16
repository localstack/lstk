package integration_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/localstack/lstk/internal/snap"
	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requireAzCLI(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("az"); err != nil {
		t.Skip("az CLI not available")
	}
}

// azTempHome returns a temporary HOME directory whose cleanup tolerates Windows
// failures. The Azure CLI spawns background processes that keep handles open
// under HOME\.azure, so Go's t.TempDir() auto-cleanup can fail with "being used
// by another process" on Windows and wrongly fail an otherwise-passing test.
// We remove it best-effort instead.
func azTempHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "lstk-az-home-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// azureWorkDir prepares a fresh workDir with a project-local `.lstk/config.toml`
// containing an Azure container, and returns its path. Tests run `lstk` with
// `cmd.Dir = workDir` so the project-local config search finds this file. (A
// `--config` flag works for `lstk az` too — see
// TestAzCommandConfigFlagSelectsConfigFile — but the project-local file keeps
// the setup-marker path in `.lstk/azure` alongside it.)
func azureWorkDir(t *testing.T) string {
	t.Helper()
	workDir := t.TempDir()
	lstkDir := filepath.Join(workDir, ".lstk")
	require.NoError(t, os.MkdirAll(lstkDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(lstkDir, "config.toml"), []byte(`
[[containers]]
type = "azure"
tag  = "latest"
port = "4566"
`), 0644))
	return workDir
}

func writeAzureSetupMarker(t *testing.T, workDir string) {
	t.Helper()
	dir := filepath.Join(workDir, ".lstk", "azure")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".lstk-setup-complete"), []byte("ok\n"), 0600))
}

func TestAzCommandErrorsWhenNotSetUp(t *testing.T) {
	t.Parallel()
	workDir := azureWorkDir(t)

	stdout, _, err := runLstk(t, testContext(t), workDir,
		env.WithHome(t.TempDir()),
		"az", "group", "list",
	)
	require.Error(t, err)
	requireExitCode(t, 1, err)
	snap.Match(t, sanitizeOutput(stdout))
}

// Non-interactive mode must not be rejected upfront (CI use case): with no
// Azure emulator in the config, the setup logic itself runs and reports the
// domain error instead of "requires an interactive terminal".
func TestSetupAzureNonInteractiveRunsWithoutTerminal(t *testing.T) {
	t.Parallel()

	_, stderr, err := runLstk(t, testContext(t), "",
		append(env.WithHome(t.TempDir()), unreachableDockerHost),
		"setup", "azure",
	)
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stderr))
}

// `lstk setup az` must resolve to `setup azure`: the Azure tool-proxy command
// is `lstk az` (mirroring the terraform/tf alias), so setup should accept the
// tool name too. Routing is proven by the azure setup logic running and
// reporting its domain error rather than Cobra failing with "unknown command".
func TestSetupAzureAliasAz(t *testing.T) {
	t.Parallel()

	_, stderr, err := runLstk(t, testContext(t), "",
		append(env.WithHome(t.TempDir()), unreachableDockerHost),
		"setup", "az",
	)
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stderr))
}

// When the az CLI is missing, the error must be reported exactly once —
// not as a warning and then again as the final error.
func TestSetupAzureReportsMissingAzCLIOnce(t *testing.T) {
	t.Parallel()
	workDir := azureWorkDir(t)

	stdout, stderr, err := runLstk(t, testContext(t), workDir,
		env.WithHome(t.TempDir()).With("PATH", t.TempDir()),
		"setup", "azure",
	)
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stderr))
	snap.Match(t, sanitizeOutput(stdout))
}

func TestAzCommandErrorsWhenEmulatorNotRunning(t *testing.T) {
	requireDocker(t)
	requireAzCLI(t)
	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupAzure)

	workDir := azureWorkDir(t)
	writeAzureSetupMarker(t, workDir)

	stdout, _, err := runLstk(t, testContext(t), workDir,
		env.WithHome(t.TempDir()),
		"az", "group", "list",
	)
	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "is not running")
	assert.Contains(t, stdout, "Start LocalStack")
}

// TestSetupAzureAndAzCommandSucceed requires Docker, the Azure CLI, and LOCALSTACK_AUTH_TOKEN.
func TestSetupAzureAndAzCommandSucceed(t *testing.T) {
	requireDocker(t)
	requireAzCLI(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupAzure)

	tmpHome := t.TempDir()
	// The emulator runs as root and writes root-owned files into the lstk
	// volume dir; Go's TempDir cleanup can't remove those without help.
	t.Cleanup(func() {
		volumeDir := filepath.Join(tmpHome, ".cache", "lstk", "volume")
		if _, err := os.Stat(volumeDir); err == nil {
			_ = exec.Command("docker", "run", "--rm", "-v", volumeDir+":/d", "alpine", "sh", "-c", "rm -rf /d/*").Run()
		}
	})

	baseEnv := env.With(env.AuthToken, env.Get(env.AuthToken)).WithHome(tmpHome)
	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	workDir := azureWorkDir(t)
	ctx := testContext(t)

	_, stderr, err := runLstk(t, ctx, workDir,
		baseEnv.With(env.APIEndpoint, mockServer.URL),
		"start",
	)
	require.NoError(t, err, "lstk start failed: %s", stderr)

	binPath, err := filepath.Abs(binaryPath())
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, binPath, "setup", "azure")
	cmd.Dir = workDir
	cmd.Env = baseEnv.With(env.APIEndpoint, mockServer.URL)
	p := startCmdInPTY(t, ctx, cmd)
	out, err := p.wait()
	require.NoError(t, err, "setup azure should succeed; output:\n%s", out)
	assert.Contains(t, out, "Azure CLI integration ready")

	markerPath := filepath.Join(workDir, ".lstk", "azure", ".lstk-setup-complete")
	_, err = os.Stat(markerPath)
	require.NoError(t, err, "marker file should be written on successful setup")

	// `az cloud show` reads the isolated config dir locally, so the assertion
	// doesn't depend on emulator-side behaviour for any specific Azure service.
	stdout, stderr2, err := runLstk(t, ctx, workDir,
		baseEnv.With(env.APIEndpoint, mockServer.URL),
		"az", "cloud", "show", "--name", "LocalStack",
	)
	require.NoError(t, err, "lstk az cloud show failed: %s", stderr2)
	assert.Contains(t, stdout, "azure.localhost.localstack.cloud:4566",
		"registered cloud should expose the LocalStack Azure endpoint")

	// Setup must also work without a terminal (CI use case): runLstk uses
	// pipes, so this exercises the plain-sink path end to end, updating the
	// already-registered cloud.
	stdoutNI, stderrNI, err := runLstk(t, ctx, workDir,
		baseEnv.With(env.APIEndpoint, mockServer.URL),
		"setup", "azure",
	)
	require.NoError(t, err, "non-interactive setup azure failed: stdout=%s stderr=%s", stdoutNI, stderrNI)
	assert.Contains(t, stdoutNI, "Azure CLI integration ready")
}

// A Docker daemon that accepts connections but never answers must not block setup.
func TestSetupAzureDoesNotHangOnUnresponsiveDocker(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	ctx, cancel := context.WithTimeout(testContext(t), 30*time.Second)
	defer cancel()
	e := env.WithHome(t.TempDir()).With("PATH", writeFakeAz(t, 0))
	_, stderr, err := runLstk(t, ctx, t.TempDir(), append(e, "DOCKER_HOST=tcp://"+listener.Addr().String()), "setup", "azure")

	require.Error(t, err)
	require.NoError(t, ctx.Err(), "setup azure hung")
	assert.Contains(t, stderr, "no azure emulator configured")
}
