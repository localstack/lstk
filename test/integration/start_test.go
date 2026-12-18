package integration_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/localstack/lstk/internal/snap"
	"github.com/localstack/lstk/test/integration/env"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const snowflakeContainerName = "localstack-snowflake"

func TestStartCommandSucceedsWithValidToken(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	assert.True(t, inspect.Container.State.Running, "container should be running")

	assert.NotContains(t, stdout, "• Persistence:",
		"persistence bullet must be omitted when --persist is not set")
}

// PRO-323: a pinned image already present locally must be reused, not re-pulled.
// Only a full release version counts: "dev" or "2026.10" may have moved upstream,
// so lstk still pulls them, falling back to the local copy when the pull fails.
// We only assert the pull decision (emitted before the container starts) — the
// stand-in image is not a real emulator, so the subsequent start fails fast when
// it exits. A dedicated host port keeps this off the shared 4566 used by the
// other container tests.
func TestStartCommandPullsUnlessTagIsFullVersion(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	// Refuses connections, so a pull fails fast. Not localhost: Docker Desktop
	// resolves it to ::1, where the dial times out after 30s instead.
	const repo = "127.0.0.1:1/localstack-pro"
	const pinnedTag = "0.0.1"
	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	for _, tag := range []string{pinnedTag, "dev"} {
		image := repo + ":" + tag
		_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: image})
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = dockerClient.ImageRemove(context.Background(), image, client.ImageRemoveOptions{})
		})
	}

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	tests := []struct {
		name      string
		configTag string
		args      []string
		image     string
		wantPull  bool
	}{
		{name: "full version is reused", configTag: pinnedTag, image: repo + ":" + pinnedTag},
		{name: "dev is pulled", configTag: "dev", image: repo + ":dev", wantPull: true},
		{name: "tag in --image wins over config tag", configTag: pinnedTag, args: []string{"--image", repo + ":dev"}, image: repo + ":dev", wantPull: true},
		{name: "full version in --image is reused", configTag: "latest", args: []string{"--image", repo + ":" + pinnedTag}, image: repo + ":" + pinnedTag},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			configFile := filepath.Join(home, "config.toml")
			require.NoError(t, os.WriteFile(configFile,
				[]byte(fmt.Sprintf("[[containers]]\ntype = \"aws\"\nimage = %q\ntag = %q\nport = \"4599\"\n", repo, tt.configTag)), 0644))

			e := append(testEnvWithHome(home, ""),
				string(env.APIEndpoint)+"="+mockServer.URL,
				string(env.AuthToken)+"=fake-token")
			stdout, _, _ := runLstk(t, ctx, "", e, append([]string{"--config", configFile, "start"}, tt.args...)...)

			if tt.wantPull {
				assert.Contains(t, stdout, "Could not pull "+tt.image, "a moving tag must be pulled even when present locally")
				assert.NotContains(t, stdout, "Using local image")
			} else {
				assert.Contains(t, stdout, "Using local image "+tt.image, "a full version present locally should be reused")
				assert.NotContains(t, stdout, "Pulling", "lstk must not re-pull an image that is already present")
			}
		})
	}
}

// A container that exits during startup must fail with a styled
// ErrorEvent that reports the exit code, not the unstyled top-level fallback.
// The stand-in alpine image runs its default /bin/sh which exits immediately
// (exit code 0) without a TTY, so the container is gone almost at once.
func TestStartFailsWhenContainerExitsDuringStartup(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const pinnedTag = "0.0.2"
	const pinnedImage = "localstack/localstack-pro:" + pinnedTag
	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: pinnedImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), pinnedImage, client.ImageRemoveOptions{})
	})

	// A pinned tag with the image present locally skips the license pre-flight.
	wantContainer := "localstack-aws-" + pinnedTag
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), wantContainer, client.ContainerRemoveOptions{Force: true})
	})

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile,
		[]byte(fmt.Sprintf("[[containers]]\ntype = \"aws\"\ntag = %q\nport = \"4599\"\n", pinnedTag)), 0644))

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	e := append(testEnvWithHome(home, ""),
		string(env.APIEndpoint)+"="+mockServer.URL,
		string(env.AuthToken)+"=fake-token")
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start")

	require.Error(t, err, "expected start to fail when the container exits during startup")
	requireExitCode(t, 1, err)
	combined := stdout + stderr
	assert.Contains(t, combined, "exited unexpectedly", "the failure must be surfaced as a styled error")
	assert.Contains(t, combined, "exit code 0", "the captured exit code must be reported")
}

// The last lines a crashing container prints are usually the reason it crashed,
// so they must reach "Last container output" even when the container writes them
// in a burst right before exiting.
func TestStartShowsFinalContainerOutputWhenContainerExits(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const pinnedTag = "0.0.6"
	const pinnedImage = "localstack/localstack-pro:" + pinnedTag
	const lastLine = "crash-reason-last-line"
	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()

	src, err := dockerClient.ContainerCreate(ctx, client.ContainerCreateOptions{Config: &container.Config{Image: testImage}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), src.ID, client.ContainerRemoveOptions{Force: true})
	})
	// A few hundred lines and an instant exit: lstk sees the exit while Docker is
	// still delivering them. Much more output and the stream catches up first.
	_, err = dockerClient.ContainerCommit(ctx, src.ID, client.ContainerCommitOptions{
		Reference: pinnedImage,
		Changes:   []string{`CMD ["sh", "-c", "seq 1 600; echo ` + lastLine + `; exit 3"]`},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), pinnedImage, client.ImageRemoveOptions{Force: true})
	})

	wantContainer := "localstack-aws-" + pinnedTag
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), wantContainer, client.ContainerRemoveOptions{Force: true})
	})

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile,
		[]byte(fmt.Sprintf("[[containers]]\ntype = \"aws\"\ntag = %q\nport = \"4599\"\n", pinnedTag)), 0644))

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	e := append(testEnvWithHome(home, ""),
		string(env.APIEndpoint)+"="+mockServer.URL,
		string(env.AuthToken)+"=fake-token")
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start")

	require.Error(t, err)
	combined := stdout + stderr
	assert.Contains(t, combined, "exit code 3")
	assert.Contains(t, combined, "Last container output:")
	assert.Contains(t, combined, lastLine, "the container's final output line must be shown")
}

// A container that stays running but never serves /_localstack/health must not wait forever.
// With a short LSTK_STARTUP_TIMEOUT in non-interactive mode,
// lstk fails with a bounded timeout error and guidance,
// leaving the container running. The stand-in nginx image keeps its entrypoint
// alive but nothing listens on 4566, so the health check never connects.
func TestStartFailsWhenContainerNeverBecomesHealthy(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const standInImage = "nginx:alpine"
	const pinnedTag = "0.0.3"
	const pinnedImage = "localstack/localstack-pro:" + pinnedTag
	reader, err := dockerClient.ImagePull(ctx, standInImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull nginx test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: standInImage, Target: pinnedImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), pinnedImage, client.ImageRemoveOptions{})
	})

	// The container stays running on timeout (it is not auto-removed until it
	// exits), so force-remove it explicitly. Its name is localstack-aws-<tag>.
	wantContainer := "localstack-aws-" + pinnedTag
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), wantContainer, client.ContainerRemoveOptions{Force: true})
	})

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile,
		[]byte(fmt.Sprintf("[[containers]]\ntype = \"aws\"\ntag = %q\nport = \"4599\"\n", pinnedTag)), 0644))

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	e := append(testEnvWithHome(home, ""),
		string(env.APIEndpoint)+"="+mockServer.URL,
		string(env.AuthToken)+"=fake-token",
		string(env.StartupTimeout)+"=5s")
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start")

	require.Error(t, err, "expected start to fail when the container never becomes healthy")
	requireExitCode(t, 1, err)
	combined := stdout + stderr
	assert.Contains(t, combined, "did not become ready within 5s", "the bounded timeout must be surfaced")
	assert.Contains(t, combined, "lstk logs", "the guidance must point at lstk logs")
	assert.Contains(t, combined, "lstk stop", "the guidance must point at lstk stop")
}

// An emulator that stays up but answers health with a 503 carrying
// startup_error won't become ready until the user acts, so start stops waiting
// at once and shows the emulator's reason instead of timing out (DEVX-1470).
func TestStartStopsWaitingWhenEmulatorReportsStartupError(t *testing.T) {
	requireDocker(t)
	ctx := testContext(t)
	e, configFile, containerName := setupStartupErrorEmulator(t, ctx)

	begin := time.Now()
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start", "--timeout", "60s")
	elapsed := time.Since(begin)

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Less(t, elapsed, 30*time.Second, "start must not wait out the deadline")
	combined := stdout + stderr
	assert.Contains(t, combined, "STATE_VERSION_UNSUPPORTED")
	assert.Contains(t, combined, "Keep using the emulator version that saved this state")
	assert.Contains(t, combined, "lstk volume clear")
	assert.NotContains(t, combined, "LSTK_STARTUP_TIMEOUT")
	assert.NotContains(t, combined, "did not become ready")

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err)
	assert.True(t, inspect.Container.State.Running, "lstk must leave the emulator running")
}

// setupStartupErrorEmulator configures a Snowflake emulator backed by the
// commitStartupErrorImage stand-in. Returns the env, config path and the name
// the container will get.
func setupStartupErrorEmulator(t *testing.T, ctx context.Context) ([]string, string, string) {
	t.Helper()
	cleanup()
	t.Cleanup(cleanup)

	imageRef := commitStartupErrorImage(t, ctx)
	imageName, imageTag, ok := strings.Cut(imageRef, ":")
	require.True(t, ok)

	// The emulator is left running on purpose, under a tag-suffixed name the
	// shared cleanup doesn't touch. Registered after the image cleanups so it
	// runs before them.
	containerName := "localstack-snowflake-" + imageTag
	_, _ = dockerClient.ContainerRemove(ctx, containerName, client.ContainerRemoveOptions{Force: true})
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), containerName, client.ContainerRemoveOptions{Force: true})
	})

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile,
		[]byte(fmt.Sprintf("[[containers]]\ntype = \"snowflake\"\nport = \"4566\"\nimage = %q\ntag = %q\n", imageName, imageTag)), 0644))

	e := append(testEnvWithHome(home, ""), string(env.AuthToken)+"=fake-token")
	return e, configFile, containerName
}

// Interrupting a start while it awaits readiness (Ctrl+C / SIGINT) renders no
// styled error — it is a deliberate abort — but must still be tracked as a
// start_error lifecycle telemetry event, as it was before startup monitoring
// was introduced. Decided in the PR #390 review; this test guards the decision.
func TestStartEmitsTelemetryWhenInterruptedDuringStartup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sending os.Interrupt to a child process is not supported on Windows")
	}
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	// Same stand-in as TestStartFailsWhenContainerNeverBecomesHealthy: nginx
	// keeps running but never serves the health endpoint, so the start stays in
	// the readiness wait until interrupted.
	const standInImage = "nginx:alpine"
	const pinnedTag = "0.0.4"
	const pinnedImage = "localstack/localstack-pro:" + pinnedTag
	reader, err := dockerClient.ImagePull(ctx, standInImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull nginx test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: standInImage, Target: pinnedImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), pinnedImage, client.ImageRemoveOptions{})
	})

	// The container stays running after the abort (it is detached), so
	// force-remove it explicitly.
	wantContainer := "localstack-aws-" + pinnedTag
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), wantContainer, client.ContainerRemoveOptions{Force: true})
	})

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile,
		[]byte(fmt.Sprintf("[[containers]]\ntype = \"aws\"\ntag = %q\nport = \"4599\"\n", pinnedTag)), 0644))

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()
	analyticsSrv, events := mockAnalyticsServer(t)

	binPath, err := filepath.Abs(binaryPath())
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, binPath, "--config", configFile, "--non-interactive", "start")
	cmd.Env = append(testEnvWithHome(home, ""),
		string(env.APIEndpoint)+"="+mockServer.URL,
		string(env.AuthToken)+"=fake-token",
		string(env.AnalyticsEndpoint)+"="+analyticsSrv.URL)
	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	require.NoError(t, cmd.Start())

	// Interrupt only once the container is running, so the SIGINT lands in the
	// readiness wait rather than during container creation.
	require.Eventually(t, func() bool {
		inspect, ierr := dockerClient.ContainerInspect(ctx, wantContainer, client.ContainerInspectOptions{})
		return ierr == nil && inspect.Container.State.Running
	}, 60*time.Second, 100*time.Millisecond, "container never started; output:\n%s", out.String())
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	_ = cmd.Wait()

	byName := collectTelemetryByName(t, events, 2)
	lifecycle, ok := byName["lstk_lifecycle"]
	require.True(t, ok, "an interrupted start must still emit a lifecycle telemetry event")
	lifePayload, _ := lifecycle["payload"].(map[string]any)
	assert.Equal(t, "start_error", lifePayload["event_type"])
	assert.Equal(t, "start_failed", lifePayload["error_code"])
	assert.Contains(t, lifePayload["error_msg"], "context canceled")
	assert.Contains(t, byName, "lstk_command")
}

func TestStartCommandSucceedsWithKeyringToken(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	// Store token in keyring before running command
	authToken := env.Require(t, env.AuthToken)
	err := SetAuthTokenInKeyring(authToken)
	require.NoError(t, err, "failed to store token in keyring")

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	// Run without LOCALSTACK_AUTH_TOKEN should use keyring
	_, stderr, err := runLstk(t, ctx, "", env.Without(env.AuthToken).With(env.APIEndpoint, mockServer.URL), "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	assert.True(t, inspect.Container.State.Running, "container should be running")
}

func TestStartCommandFailsWithInvalidToken(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(false)
	defer mockServer.Close()

	stdout, _, err := runLstk(t, testContext(t), "", env.With(env.AuthToken, "invalid-token").With(env.APIEndpoint, mockServer.URL), "start")
	require.Error(t, err, "expected lstk start to fail with invalid token")
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "License validation failed")
}

func TestStartCommandDoesNothingWhenAlreadyRunning(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	startTestContainer(t, ctx)

	analyticsSrv, events := mockAnalyticsServer(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.AuthToken, "fake-token").With(env.AnalyticsEndpoint, analyticsSrv.URL).With(env.WebAppURL, "https://app.localstack.cloud"), "start")
	require.NoError(t, err, "lstk start should succeed when container is already running: %s", stderr)
	requireExitCode(t, 0, err)
	assert.Contains(t, stdout, "already running")
	assert.Contains(t, stdout, "• Console: https://app.localstack.cloud\n")
	assert.NotContains(t, stdout, "Web app:")
	assertCommandTelemetry(t, events, "start", 0)
}

func TestStartCommandFailsWhenPortInUse(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	// Simulates port in use by non-LocalStack process (/_localstack/info will fail)
	ln, err := net.Listen("tcp", ":4566")
	require.NoError(t, err, "failed to bind port 4566 for test")
	defer func() { _ = ln.Close() }()

	analyticsSrv, events := mockAnalyticsServer(t)
	stdout, _, err := runLstk(t, testContext(t), "", env.With(env.AuthToken, "fake-token").With(env.AnalyticsEndpoint, analyticsSrv.URL), "start")
	require.Error(t, err, "expected lstk start to fail when port is in use")
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "Port 4566 already in use")
	assert.Contains(t, stdout, "Free the port or configure a different one.")
	assert.Contains(t, stdout, "Use another port in the configuration:")

	// Both lstk_lifecycle (start_error) and lstk_command events should be emitted.
	byName := collectTelemetryByName(t, events, 2)
	assert.Contains(t, byName, "lstk_lifecycle")
	assert.Contains(t, byName, "lstk_command")
}

func TestStartDoesNotHangWithExternalContainerAndNoCachedLabel(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const fakeImage = "localstack/localstack-pro:test-fake"
	_, err := dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: fakeImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), fakeImage, client.ImageRemoveOptions{})
	})

	startExternalContainer(t, ctx, fakeImage, "localstack-external", "4566")

	// Fresh HOME = no cached plan_label. --config prevents firstRun=true, which would
	// trigger emulator selection and block on keyboard input.
	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte("[[containers]]\ntype = \"aws\"\ntag = \"latest\"\nport = \"4566\"\n"), 0644))

	stdout, err := runLstkInPTY(t, ctx,
		env.With(env.AuthToken, "fake-token").WithHome(home),
		"start", "--config", configFile,
	)
	require.NoError(t, err, "lstk start hung: TUI did not exit when external container was running and no plan label was cached")
	assert.Contains(t, stdout, "already running")
}

func TestStartCommandAttachesToExternalContainer(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const fakeImage = "localstack/localstack-pro:test-fake"
	_, err := dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: fakeImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), fakeImage, client.ImageRemoveOptions{})
	})

	// Start a container with a different name to simulate an externally-managed instance.
	startExternalContainer(t, ctx, fakeImage, "localstack-external", "4566")

	analyticsSrv, events := mockAnalyticsServer(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.AuthToken, "fake-token").With(env.AnalyticsEndpoint, analyticsSrv.URL), "start")
	require.NoError(t, err, "lstk start should succeed when external container is running: %s", stderr)
	requireExitCode(t, 0, err)
	assert.Contains(t, stdout, "already running")
	assertCommandTelemetry(t, events, "start", 0)
}

func TestStartCommandAttachesWhenLocalStackRespondingOnPort(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	// Serve a mock /_localstack/info on port 4566 so lstk can identify the running version.
	ln, err := net.Listen("tcp", ":4566")
	require.NoError(t, err, "failed to bind port 4566 for test")
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_localstack/info" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":"3.4.0","edition":"pro"}`))
			return
		}
		http.NotFound(w, r)
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	stdout, stderr, err := runLstk(t, testContext(t), "", env.With(env.AuthToken, "fake-token"), "start")
	require.NoError(t, err, "lstk start should succeed when LocalStack is already running: %s", stderr)
	requireExitCode(t, 0, err)
	assert.Contains(t, stdout, "3.4.0")
	assert.Contains(t, stdout, "already running")
}

func TestStartCommandFailsWhenLocalStackRunningOnDifferentPort(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	// Tag the test image as a LocalStack pro image to simulate an instance running.
	const fakeImage = "localstack/localstack-pro:test-fake"
	_, err := dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: fakeImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), fakeImage, client.ImageRemoveOptions{})
	})

	// Start it on another port
	startExternalContainer(t, ctx, fakeImage, "localstack-external", "4566")

	configContent := `
[[containers]]
type = "aws"
port = "4567"
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	analyticsSrv, events := mockAnalyticsServer(t)
	stdout, _, err := runLstk(t, ctx, "", env.With(env.AuthToken, "fake-token").With(env.AnalyticsEndpoint, analyticsSrv.URL), "--config", configFile, "start")
	require.Error(t, err, "expected lstk start to fail when LS is already running on a different port")
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "already running")
	assertCommandTelemetry(t, events, "start", 1)
}

func TestStartCommandFailsOnEmulatorTypeMismatch(t *testing.T) {
	requireDocker(t)
	cleanup()
	cleanupSnowflake()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupSnowflake)

	ctx := testContext(t)

	// Tag the test image as a LocalStack pro image to simulate AWS LocalStack running.
	const fakeImage = "localstack/localstack-pro:test-fake"
	_, err := dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: fakeImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), fakeImage, client.ImageRemoveOptions{})
	})

	startExternalContainer(t, ctx, fakeImage, "localstack-external-aws", "4566")

	// Start lstk with a Snowflake config on the same port — expect a clear mismatch error.
	configFile := writeSnowflakeConfig(t, "4566")

	analyticsSrv, events := mockAnalyticsServer(t)
	stdout, _, err := runLstk(t, ctx, "", env.With(env.AuthToken, "fake-token").With(env.AnalyticsEndpoint, analyticsSrv.URL), "--config", configFile, "start")
	require.Error(t, err, "lstk start should fail on emulator type mismatch")
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "LocalStack AWS Emulator is running on port 4566")
	assert.Contains(t, stdout, "Your config specifies the LocalStack Snowflake Emulator")
	assert.Contains(t, stdout, "docker stop localstack-external-aws")

	byName := collectTelemetryByName(t, events, 2)
	cmdPayload, _ := byName["lstk_command"]["payload"].(map[string]any)
	cmdParams, _ := cmdPayload["parameters"].(map[string]any)
	cmdResult, _ := cmdPayload["result"].(map[string]any)
	assert.Equal(t, "start", cmdParams["command"])
	assert.InDelta(t, 1, cmdResult["exit_code"], 0)

	lifecycle, ok := byName["lstk_lifecycle"]
	require.True(t, ok, "expected lstk_lifecycle telemetry event")
	lifePayload, _ := lifecycle["payload"].(map[string]any)
	assert.Equal(t, "start_error", lifePayload["event_type"])
	assert.Equal(t, "emulator_mismatch", lifePayload["error_code"])
	assert.Equal(t, "snowflake", lifePayload["emulator"])
	assert.Contains(t, lifePayload["error_msg"], "running aws on port 4566, configured snowflake")
}

func TestStartCommandSucceedsWithNonDefaultPort(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4567"
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "localhost.localstack.cloud:4567", envVars["LOCALSTACK_HOST"],
		"LOCALSTACK_HOST must reflect configured host port so LocalStack accepts requests on it")
}

func TestStartCommandConfiguresGatewayListen(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	// A custom GATEWAY_LISTEN supplied via an [env.*] profile must be honored:
	// the value reaches the container, the host part exposes ports beyond
	// loopback, and an extra gateway port (8443) is published on the host.
	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
env = ["expose"]

[env.expose]
GATEWAY_LISTEN = "0.0.0.0:4566,0.0.0.0:443,0.0.0.0:8443"
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")

	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "0.0.0.0:4566,0.0.0.0:443,0.0.0.0:8443", envVars["GATEWAY_LISTEN"],
		"configured GATEWAY_LISTEN must be passed to the container")

	for _, p := range []string{"4566/tcp", "443/tcp", "8443/tcp", "4510/tcp"} {
		bindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort(p)]
		if assert.NotEmpty(t, bindings, "port %s should be bound", p) {
			assert.Equal(t, "0.0.0.0", bindings[0].HostIP.String(),
				"port %s should bind to the host IP from GATEWAY_LISTEN", p)
		}
	}
}

// TestStartCommandExposesConfiguredPorts covers the expose_ports config option
// (DEVX-994): the motivating case is publishing port 53 so the emulator's DNS
// server can serve the host. Ports 53 and 5353 are avoided here because they are
// privileged/commonly held on CI hosts; the mechanism is identical.
func TestStartCommandExposesConfiguredPorts(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
expose_ports = [15353, "15354:15355/udp"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")

	// A bare port is published on the same host port for both protocols (DNS needs
	// both); an entry with an explicit host port and protocol is published as written.
	expected := map[string]string{
		"15353/tcp": "15353",
		"15353/udp": "15353",
		"15355/udp": "15354",
	}
	for port, hostPort := range expected {
		bindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort(port)]
		if assert.NotEmpty(t, bindings, "port %s should be bound", port) {
			assert.Equal(t, hostPort, bindings[0].HostPort)
			assert.Equal(t, "127.0.0.1", bindings[0].HostIP.String())
		}
	}
	assert.Empty(t, inspect.Container.HostConfig.PortBindings[network.MustParsePort("15355/tcp")],
		"an entry that names udp must not also publish tcp")
}

// TestStartCommandExposePortsCannotRemapPrimaryEdgePort covers the delicate case
// where an expose_ports entry names the primary edge port's container side (4566)
// but a different host port: lstk already owns that container-port/protocol
// mapping (bound to the configured host port, 4566), so the conflicting entry is
// dropped with a warning rather than silently rebinding the edge port.
func TestStartCommandExposePortsCannotRemapPrimaryEdgePort(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
expose_ports = ["8080:4566"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	assert.Contains(t, stdout+stderr, "Ignoring expose_ports entry 8080:4566/tcp",
		"expected a warning explaining why the entry was dropped")
	assert.Contains(t, stdout+stderr, "already publishes container port 4566/tcp on host port 4566")

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")

	edgeBindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort("4566/tcp")]
	require.NotEmpty(t, edgeBindings, "the edge port must still be published")
	assert.Equal(t, "4566", edgeBindings[0].HostPort, "the edge port's host binding must be unchanged")
	assert.Empty(t, inspect.Container.HostConfig.PortBindings[network.MustParsePort("8080/tcp")],
		"the conflicting host port must not be published")
}

// TestStartCommandExposePortsAddsMissingProtocolForPrimaryEdgePort covers the other
// delicate case: an expose_ports entry names the primary edge port itself but a
// protocol lstk does not already publish (4566 is tcp-only by default). Since it
// doesn't collide with the existing tcp/4566 mapping, it is added — no warning.
func TestStartCommandExposePortsAddsMissingProtocolForPrimaryEdgePort(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
expose_ports = ["4566/udp"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	assert.NotContains(t, stdout+stderr, "Ignoring expose_ports entry",
		"a new protocol on the edge port does not collide with anything and needs no warning")

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")

	udpBindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort("4566/udp")]
	if assert.NotEmpty(t, udpBindings, "4566/udp should now be published") {
		assert.Equal(t, "4566", udpBindings[0].HostPort)
	}
	tcpBindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort("4566/tcp")]
	require.NotEmpty(t, tcpBindings, "4566/tcp must remain published")
	assert.Equal(t, "4566", tcpBindings[0].HostPort)
}

// TestStartCommandFailsWhenExposedPortIsTaken covers a busy host port requested via
// expose_ports: unlike lstk's own optional ports (e.g. 443), an expose_ports entry
// is an explicit request, so a conflict must fail the start rather than degrade
// silently — the same rule as a user-supplied GATEWAY_LISTEN port.
func TestStartCommandFailsWhenExposedPortIsTaken(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ln, err := net.Listen("tcp", ":15360")
	require.NoError(t, err, "failed to bind port 15360 for test")
	defer func() { _ = ln.Close() }()

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
expose_ports = [15360]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	stdout, _, err := runLstk(t, testContext(t), "", env.With(env.AuthToken, "fake-token"), "--config", configFile, "start")
	require.Error(t, err, "expected lstk start to fail when a requested expose_ports port is in use")
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout, "Port 15360 is already in use")
	assert.Contains(t, stdout, "LocalStack requires this port. Free it before starting.")
}

// TestStartCommandPublishesOnlyDefaultPortsWhenExposePortsUnset pins the no-op case:
// with expose_ports absent, the published ports are exactly the default set (edge
// port, gateway 443, service range 4510-4559) — nothing extra sneaks in.
func TestStartCommandPublishesOnlyDefaultPortsWhenExposePortsUnset(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")

	wantPublished := map[string]bool{"4566/tcp": true, "443/tcp": true}
	for p := 4510; p <= 4559; p++ {
		wantPublished[strconv.Itoa(p)+"/tcp"] = true
	}

	gotPublished := map[string]bool{}
	for port, bindings := range inspect.Container.HostConfig.PortBindings {
		if len(bindings) > 0 {
			gotPublished[port.String()] = true
		}
	}
	assert.Equal(t, wantPublished, gotPublished, "no expose_ports configured should publish exactly the default port set")
}

// TestStartCommandRejectsInvalidExposePorts checks the config surface fails at load
// time with a clear message rather than at container creation.
func TestStartCommandRejectsInvalidExposePorts(t *testing.T) {
	t.Parallel()

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
expose_ports = ["53/sctp"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	_, stderr, err := runLstk(t, testContext(t), "", testEnvWithHome(t.TempDir(), ""), "--config", configFile, "status")
	require.Error(t, err)
	snap.Match(t, sanitizeOutput(stderr))
}

func TestStartCommandSetsUpContainerCorrectly(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	t.Run("environment variables", func(t *testing.T) {
		envVars := containerEnvToMap(inspect.Container.Config.Env)
		assert.Equal(t, ":4566,:443", envVars["GATEWAY_LISTEN"])
		assert.Equal(t, containerName, envVars["MAIN_CONTAINER_NAME"])
		assert.Equal(t, "localhost.localstack.cloud:4566", envVars["LOCALSTACK_HOST"])
		assert.NotEmpty(t, envVars["LOCALSTACK_AUTH_TOKEN"])
	})

	t.Run("docker socket mount", func(t *testing.T) {
		if !strings.HasPrefix(dockerClient.DaemonHost(), "unix://") {
			t.Skip("Docker daemon is not reachable via unix socket")
		}

		assert.True(t, hasBindTarget(inspect.Container.HostConfig.Binds, "/var/run/docker.sock"),
			"expected Docker socket bind mount to /var/run/docker.sock, got: %v", inspect.Container.HostConfig.Binds)
		assert.True(t, hasBindSource(inspect.Container.HostConfig.Binds, "/var/run/docker.sock"),
			"expected Docker socket bind mount from /var/run/docker.sock, got: %v", inspect.Container.HostConfig.Binds)

		envVars := containerEnvToMap(inspect.Container.Config.Env)
		assert.Equal(t, "unix:///var/run/docker.sock", envVars["DOCKER_HOST"])
	})

	t.Run("service port range", func(t *testing.T) {
		for p := 4510; p <= 4559; p++ {
			port := network.MustParsePort(fmt.Sprintf("%d/tcp", p))
			bindings := inspect.Container.HostConfig.PortBindings[port]
			if assert.NotEmpty(t, bindings, "port %d/tcp should be bound", p) {
				assert.Equal(t, strconv.Itoa(p), bindings[0].HostPort)
			}
		}
	})

	t.Run("main port", func(t *testing.T) {
		mainBindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort("4566/tcp")]
		require.NotEmpty(t, mainBindings, "port 4566/tcp should be bound")
		assert.Equal(t, "4566", mainBindings[0].HostPort)
	})

	t.Run("https port", func(t *testing.T) {
		httpsBindings := inspect.Container.HostConfig.PortBindings[network.MustParsePort("443/tcp")]
		require.NotEmpty(t, httpsBindings, "port 443/tcp should be bound")
		assert.Equal(t, "443", httpsBindings[0].HostPort)
	})

	t.Run("volume mount", func(t *testing.T) {
		assert.True(t, hasBindTarget(inspect.Container.HostConfig.Binds, "/var/lib/localstack"),
			"expected volume bind mount to /var/lib/localstack, got: %v", inspect.Container.HostConfig.Binds)
	})

	t.Run("auto remove", func(t *testing.T) {
		assert.True(t, inspect.Container.HostConfig.AutoRemove,
			"expected container to be created with AutoRemove (--rm) so it does not linger after exit")
	})

	t.Run("http health endpoint", func(t *testing.T) {
		resp, err := http.Get("http://localhost.localstack.cloud:4566/_localstack/health")
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("https health endpoint", func(t *testing.T) {
		// LS certificate is not in system trust store
		// But cert validity is out of scope here: use InsecureSkipVerify
		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		}
		resp, err := client.Get("https://localhost.localstack.cloud/_localstack/health")
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

func TestStartCommandUsesCustomContainerName(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	const customName = "lstk-custom-name"
	cleanupCustom := func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), customName, client.ContainerRemoveOptions{Force: true})
	}
	cleanup()
	cleanupCustom()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupCustom)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	configContent := fmt.Sprintf(`
[[containers]]
type = "aws"
tag  = "latest"
port = "4566"
container_name = %q
`, customName)
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	testEnv := env.With(env.APIEndpoint, mockServer.URL)

	stdout, stderr, err := runLstk(t, ctx, "", testEnv, "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s%s", stdout, stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, customName, client.ContainerInspectOptions{})
	require.NoError(t, err, "expected a container named %q", customName)
	require.True(t, inspect.Container.State.Running)

	// The name Docker gave the container and the name the emulator reports for itself
	// (used to introspect itself and to name the containers it spawns) must agree.
	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, customName, envVars["MAIN_CONTAINER_NAME"])

	_, err = dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	assert.Error(t, err, "the derived name %q must not be used when 'name' is set", containerName)

	// The default persistence directory stays keyed to the derived name, so setting or
	// changing 'name' never silently orphans existing state.
	volumePath, stderr, err := runLstk(t, ctx, "", testEnv, "--config", configFile, "volume", "path")
	require.NoError(t, err, "lstk volume path failed: %s", stderr)
	assert.Contains(t, volumePath, filepath.Join("lstk", "volume", containerName))

	// Discovery resolves the custom name for the downstream commands.
	statusOut, stderr, err := runLstk(t, ctx, "", testEnv, "--config", configFile, "status")
	require.NoError(t, err, "lstk status failed: %s", stderr)
	assert.Contains(t, statusOut, "Container: "+customName)

	_, stderr, err = runLstk(t, ctx, "", testEnv, "--config", configFile, "stop")
	require.NoError(t, err, "lstk stop failed: %s", stderr)

	// Removal is asynchronous — the container is created with AutoRemove, so an inspect
	// immediately after `stop` can still catch it mid-removal. Poll rather than assert once.
	require.Eventually(t, func() bool {
		_, err := dockerClient.ContainerInspect(ctx, customName, client.ContainerInspectOptions{})
		return err != nil
	}, 30*time.Second, 200*time.Millisecond, "lstk stop should have removed %q", customName)
}

func TestStartCommandMountsExtraVolumes(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	// A real init-hook script that lstk mounts as a file (it must already exist).
	scriptDir := t.TempDir()
	scriptPath := filepath.Join(scriptDir, "init.sf.sql")
	require.NoError(t, os.WriteFile(scriptPath, []byte("SHOW DATABASES;\n"), 0644))

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
volumes = ["` + escapeTomlPath(scriptPath) + `:/etc/localstack/init/ready.d/init.sf.sql:ro"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	binds := inspect.Container.HostConfig.Binds
	assert.True(t, hasBindTarget(binds, "/var/lib/localstack"),
		"persistence mount must still be present, got: %v", binds)
	assert.True(t, hasBindTarget(binds, "/etc/localstack/init/ready.d/init.sf.sql"),
		"expected init-hook mount target, got: %v", binds)
	assert.True(t, hasBindSource(binds, scriptPath),
		"expected init-hook mount source %s, got: %v", scriptPath, binds)
}

func TestStartCommandMountsMultipleVolumes(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	// A custom persistence dir plus two real init-hook scripts that lstk mounts
	// as files (they must already exist).
	persistBase := t.TempDir()
	persistDir := filepath.Join(persistBase, "persist")
	require.NoError(t, os.MkdirAll(persistDir, 0755))

	// LocalStack runs as root inside the container and writes root-owned files
	// (certs, state) into the persistence mount. On Linux CI (non-root user),
	// Go's t.TempDir cleanup cannot unlink them and fails with EPERM, so remove
	// them as root via Docker first. Registered after the t.TempDir above so it
	// runs before TempDir's RemoveAll (cleanups run LIFO).
	t.Cleanup(func() {
		_ = exec.Command("docker", "run", "--rm",
			"-v", persistBase+":/vol", "alpine", "sh", "-c", "rm -rf /vol/persist",
		).Run()
	})

	scriptDir := t.TempDir()
	bootScript := filepath.Join(scriptDir, "boot.sh")
	require.NoError(t, os.WriteFile(bootScript, []byte("#!/bin/sh\necho boot\n"), 0644))
	readyScript := filepath.Join(scriptDir, "init.sf.sql")
	require.NoError(t, os.WriteFile(readyScript, []byte("SHOW DATABASES;\n"), 0644))

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
volumes = [
  "` + escapeTomlPath(persistDir) + `:/var/lib/localstack",
  "` + escapeTomlPath(bootScript) + `:/etc/localstack/init/boot.d/boot.sh:ro",
  "` + escapeTomlPath(readyScript) + `:/etc/localstack/init/ready.d/init.sf.sql:ro",
]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	binds := inspect.Container.HostConfig.Binds

	assert.True(t, hasBindTarget(binds, "/var/lib/localstack"),
		"expected persistence mount target, got: %v", binds)
	assert.True(t, hasBindSource(binds, persistDir),
		"expected persistence mount source %s, got: %v", persistDir, binds)

	assert.True(t, hasBindTarget(binds, "/etc/localstack/init/boot.d/boot.sh"),
		"expected boot init-hook mount target, got: %v", binds)
	assert.True(t, hasBindSource(binds, bootScript),
		"expected boot init-hook mount source %s, got: %v", bootScript, binds)

	assert.True(t, hasBindTarget(binds, "/etc/localstack/init/ready.d/init.sf.sql"),
		"expected ready init-hook mount target, got: %v", binds)
	assert.True(t, hasBindSource(binds, readyScript),
		"expected ready init-hook mount source %s, got: %v", readyScript, binds)
}

func TestStartCommandFailsOnMissingVolumeSource(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	missing := filepath.Join(t.TempDir(), "does-not-exist.sf.sql")
	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
volumes = ["` + escapeTomlPath(missing) + `:/etc/localstack/init/ready.d/x.sf.sql"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	_, stderr, err := runLstk(t, testContext(t), "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stderr, "does not exist")
}

func TestStartCommandPassesCIAndLocalStackEnvVars(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	// LOCALSTACK_PATH must not reach the emulator: its entrypoint strips the
	// LOCALSTACK_ prefix and re-exports the rest, so a forwarded LOCALSTACK_PATH
	// overrides PATH inside the emulator and startup dies with
	// "mkdir: command not found" (DEVX-984).
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL).
		With(env.CI, "true").
		With(env.DisableEvents, "1").
		With("LOCALSTACK_PATH", "/home/user/repos/localstack"),
		"start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)
	assert.Contains(t, stdout+stderr, "Not forwarding LOCALSTACK_PATH",
		"dropping a critical-collision variable must be surfaced to the user")

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "true", envVars["CI"])
	assert.Equal(t, "1", envVars["LOCALSTACK_DISABLE_EVENTS"])
	assert.NotEmpty(t, envVars["LOCALSTACK_AUTH_TOKEN"])
	assert.NotContains(t, envVars, "LOCALSTACK_PATH")
}

func TestStartCommandPersistFlagSetsPersistenceEnv(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "start", "--persist")
	require.NoError(t, err, "lstk start --persist failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "1", envVars["LOCALSTACK_PERSISTENCE"])

	assert.Contains(t, stdout, "• Persistence: Enabled",
		"lstk start --persist should surface persistence state in the header")

	statusStdout, statusStderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "status")
	require.NoError(t, err, "lstk status failed: %s", statusStderr)
	assert.Contains(t, statusStdout, "• Persistence: Enabled",
		"lstk status should surface persistence state when the running container has it enabled")
}

func TestStartCommandForwardsPersistenceEnvFromHost(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL).
		With(env.Persistence, "1"),
		"start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "1", envVars["LOCALSTACK_PERSISTENCE"])

	assert.Contains(t, stdout, "• Persistence: Enabled",
		"lstk start should surface persistence state when LOCALSTACK_PERSISTENCE=1 is set in the shell")
}

func TestStartCommandSetsPersistenceEnvFromConfig(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	configContent := `
[env.persistence]
LOCALSTACK_PERSISTENCE = "1"

[[containers]]
type = "aws"
tag = "latest"
port = "4566"
env = ["persistence"]
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running)

	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "1", envVars["LOCALSTACK_PERSISTENCE"])

	assert.Contains(t, stdout, "• Persistence: Enabled",
		"lstk start should surface persistence state when LOCALSTACK_PERSISTENCE=1 is set in the config profile")
}

// hasBindTarget checks if any bind mount targets the given container path.
func hasBindTarget(binds []string, containerPath string) bool {
	for _, b := range binds {
		parts := strings.Split(b, ":")
		if len(parts) >= 2 && parts[1] == containerPath {
			return true
		}
	}
	return false
}

func hasBindSource(binds []string, hostPath string) bool {
	for _, b := range binds {
		parts := strings.Split(b, ":")
		if len(parts) >= 2 && parts[0] == hostPath {
			return true
		}
	}
	return false
}

// containerEnvToMap converts a Docker container's []string env to a map.
func containerEnvToMap(envList []string) map[string]string {
	m := make(map[string]string, len(envList))
	for _, e := range envList {
		k, v, _ := strings.Cut(e, "=")
		m[k] = v
	}
	return m
}

func TestStartHidesHeaderUntilAuthComplete(t *testing.T) {
	requireDocker(t)

	cleanup()
	t.Cleanup(cleanup)

	mockServer := createMockAPIServer(t, "test-license-token", true)
	defer mockServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Fresh HOME so no stored token can pre-empt the login flow, and --config so
	// firstRun stays false — its emulator selector would follow auth instead of
	// the header this test is about.
	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte("[[containers]]\ntype = \"aws\"\ntag = \"latest\"\nport = \"4566\"\n"), 0644))
	e := env.Environ(testEnvWithHome(home, "")).
		Without(env.AuthToken).
		With(env.APIEndpoint, mockServer.URL).
		With(env.WebAppURL, mockServer.URL)

	p := startLstkInPTY(t, ctx, e, "start", "--config", configFile)

	// Wait for the login prompt — header must not be visible yet.
	p.waitForOutput("Press any key when complete", "auth prompt should appear")

	assert.NotContains(t, p.output(), "lstk ", "header must be hidden while auth is pending")

	// Complete auth by pressing ENTER.
	p.write("\r")

	// After auth completes, the header must appear. Look for the header's
	// "lstk " prefix — the version that follows is wrapped in ANSI styling
	// so a contiguous "lstk (" match would fail under terminal rendering.
	p.waitForOutput("lstk ", "header should appear after auth completes")

	p.kill()
}

// TestStartWithCustomImageFailsClearlyWhenUnavailable verifies that a configured
// custom image is honored and that, when it can be neither pulled nor found
// locally, the start fails with the pull error rather than hanging. The "latest"
// tag defers the license check until after the pull, so the (unreachable) license
// endpoint is never contacted — the pull failure surfaces first.
func TestStartWithCustomImageFailsClearlyWhenUnavailable(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	configContent := `
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
image = "lstk-nonexistent-custom-image"
`
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	// A dummy token satisfies the up-front auth check (it is not validated here);
	// the flow fails when the custom image cannot be pulled or found locally.
	e := env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.AuthToken, "dummy-token")
	stdout, stderr, err := runLstk(t, testContext(t), "", e, "--config", configFile, "--non-interactive", "start")

	require.Error(t, err, "expected start to fail when the custom image is unavailable")
	requireExitCode(t, 1, err)
	combined := stdout + stderr
	assert.Contains(t, combined, "Failed to pull lstk-nonexistent-custom-image:latest")
}

// TestStartTimesOutWhenEmulatorNeverBecomesHealthy verifies that --timeout bounds
// the health-check wait (PRO-357): a container that stays running but never serves
// /_localstack/health must fail fast with a clear error and a non-zero exit,
// instead of hanging indefinitely.
func TestStartTimesOutWhenEmulatorNeverBecomesHealthy(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	imageRef := commitNeverHealthyImage(t, ctx)
	imageName, imageTag, ok := strings.Cut(imageRef, ":")
	require.True(t, ok, "never-healthy image reference must carry a pinned tag")

	// A non-interactive startup timeout deliberately leaves the container running
	// for inspection, and the pinned tag names it "localstack-aws-<tag>" — a name
	// the shared cleanup() (which only removes "localstack-aws") never touches.
	// Remove it explicitly, or it keeps holding port 4566 and breaks every later
	// test that starts an emulator. Registered after commitNeverHealthyImage's
	// cleanups so it runs before them (LIFO): the container goes first, then its image.
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), "localstack-aws-"+imageTag, client.ContainerRemoveOptions{Force: true})
	})

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile,
		[]byte(fmt.Sprintf("[[containers]]\ntype = \"aws\"\nport = \"4566\"\nimage = %q\ntag = %q\n", imageName, imageTag)), 0644))

	// A pinned tag already present locally skips both the pull and the license
	// checks (see commitNeverHealthyImage), so a dummy token is enough to reach
	// the health wait.
	e := append(testEnvWithHome(home, ""), string(env.AuthToken)+"=fake-token")
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start", "--timeout", "3s")

	require.Error(t, err, "expected start to fail when the emulator never becomes healthy")
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "LocalStack did not become ready within 3s")
}

// TestStartFallsBackToLocalImageWhenPullFails verifies the offline degradation
// path for image pulls: when the configured image cannot be pulled (registry
// unreachable, or the image was never published) but is already present locally,
// lstk warns and starts the local image instead of failing.
//
// The scenario is reproduced without cutting off the network by tagging a real
// LocalStack image under a name no registry can serve: the pull fails, but
// ImageExists reports the image locally, so the fallback fires. A valid token is
// still required for the (real) container to activate and become healthy.
func TestStartFallsBackToLocalImageWhenPullFails(t *testing.T) {
	requireDocker(t)
	authToken := env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const sourceImage = "localstack/localstack-pro:latest"
	const localImage = "lstk-offline-fallback-test"
	reader, err := dockerClient.ImagePull(ctx, sourceImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull source image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()

	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: sourceImage, Target: localImage + ":latest"})
	require.NoError(t, err, "failed to tag local image")
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), localImage+":latest", client.ImageRemoveOptions{Force: true})
	})

	// The started container writes root-owned files into its volume dir; keep that
	// dir outside t.TempDir (whose cleanup runs as the unprivileged test user and
	// would fail on root-owned files) so HOME can stay fully isolated below.
	volumeDir, err := os.MkdirTemp("", "lstk-volume")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(volumeDir) }) // best-effort; root-owned files may remain

	home := t.TempDir()
	configContent := fmt.Sprintf(`
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
image = %q
volume = %q
`, localImage, volumeDir)
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	e := env.Environ(testEnvWithHome(home, "")).
		With(env.APIEndpoint, mockServer.URL).
		With(env.AuthToken, authToken)
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start")
	require.NoError(t, err, "lstk start should fall back to the local image: %s", stderr)
	requireExitCode(t, 0, err)

	assert.Contains(t, stdout+stderr, "using the local image", "expected the local-image fallback warning")

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	assert.True(t, inspect.Container.State.Running, "container should be running from the local image")
}

// TestStartContinuesWhenLicenseServerUnreachable verifies the offline degradation
// path for license validation: when the license server cannot be reached — a
// transport-level failure (offline/proxy/cert), not a definitive rejection — lstk
// skips the pre-flight check and lets the container validate its own bundled
// license instead of blocking the start.
//
// The endpoint is made unreachable by closing the mock server immediately, so the
// pre-flight request is refused at the transport level rather than returning an
// *api.LicenseError. A "latest" tag defers validation until after the (successful)
// pull, so the unreachable endpoint is hit at the post-pull check.
func TestStartContinuesWhenLicenseServerUnreachable(t *testing.T) {
	requireDocker(t)
	authToken := env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	unreachable := createMockLicenseServer(true)
	unreachableURL := unreachable.URL
	unreachable.Close()

	// The started container writes root-owned files into its volume dir; keep that
	// dir outside t.TempDir (whose cleanup runs as the unprivileged test user and
	// would fail on root-owned files) so HOME can stay fully isolated below.
	volumeDir, err := os.MkdirTemp("", "lstk-volume")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(volumeDir) }) // best-effort; root-owned files may remain

	home := t.TempDir()
	configContent := fmt.Sprintf(`
[[containers]]
type = "aws"
tag = "latest"
port = "4566"
volume = %q
`, volumeDir)
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	e := env.Environ(testEnvWithHome(home, "")).
		With(env.APIEndpoint, unreachableURL).
		With(env.AuthToken, authToken)
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start")
	require.NoError(t, err, "lstk start should continue when the license server is unreachable: %s", stderr)
	requireExitCode(t, 0, err)

	assert.Contains(t, stdout+stderr, "Could not reach the license server", "expected the license-unreachable warning")

	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	assert.True(t, inspect.Container.State.Running, "container should be running")
}

// TestStartUsesLocalCustomImageWithoutPullOrLicenseCheck verifies the offline
// success path from the #325 review: when a custom image is configured with a
// pinned tag and is already present locally, lstk starts it with no pull and no
// CLI license check at all. Covers all four points: image set in config, found
// locally and started, no image pulled, no license call from the CLI.
//
// This is intentionally a small, token-free test: the custom image is a
// lightweight stand-in tagged locally (so it exits right after it is created),
// which lets us assert the pull/license decisions and that the container lstk
// created uses the local image — without a real auth token or a reachable
// registry/license server. A real container reaching a healthy state from a
// local image is already covered by TestStartFallsBackToLocalImageWhenPullFails.
func TestStartUsesLocalCustomImageWithoutPullOrLicenseCheck(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)

	const customImage = "lstk-offline-only-image"
	const pinnedTag = "1.0.0"
	const fullRef = customImage + ":" + pinnedTag
	// A pinned tag names the container "localstack-aws-<tag>", not the bare
	// "localstack-aws" that the shared cleanup() removes.
	const wantContainer = "localstack-aws-" + pinnedTag

	// Make the custom image present locally without a registry by tagging the
	// lightweight test image under it.
	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: fullRef})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), fullRef, client.ImageRemoveOptions{Force: true})
	})

	// The pinned-tag container isn't the bare "localstack-aws" that cleanup()
	// removes, so remove it explicitly to avoid leaking it onto port 4566.
	removeContainer := func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), wantContainer, client.ContainerRemoveOptions{Force: true})
	}
	removeContainer()
	t.Cleanup(removeContainer)

	// Any request to the license server fails the test: a local pinned image must
	// not trigger a CLI license check.
	var licenseHits int32
	licenseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&licenseHits, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer licenseServer.Close()

	home := t.TempDir()
	configFile := filepath.Join(home, "config.toml")
	configContent := fmt.Sprintf(`
[[containers]]
type = "aws"
tag = %q
port = "4566"
image = %q
`, pinnedTag, customImage)
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	// A dummy token satisfies the up-front auth check; it is never validated
	// because the license pre-flight is skipped for a local image.
	e := env.Environ(testEnvWithHome(home, "")).
		With(env.APIEndpoint, licenseServer.URL).
		With(env.AuthToken, "dummy-token")
	stdout, stderr, _ := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start")
	combined := stdout + stderr

	// Found locally and used — nothing is pulled.
	assert.Contains(t, combined, "Using local image "+fullRef,
		"the configured custom image, present locally, should be reused: %s", combined)
	assert.NotContains(t, combined, "Pulling",
		"lstk must not pull when the configured custom image is already present locally")

	// No license check from the CLI for a local image.
	assert.Equal(t, int32(0), atomic.LoadInt32(&licenseHits),
		"the CLI must not contact the license server for a local image")
	assert.NotContains(t, combined, "Checking license",
		"lstk must not run a pre-flight license check for a local image")

	// Started from the configured local image: lstk created the container using it.
	// With --rm the stub image's container is auto-removed the instant it exits, so
	// it may already be gone — the "Using local image" output above is the
	// authoritative signal. When the container is still present, additionally
	// confirm it was created from the configured image.
	if inspect, err := dockerClient.ContainerInspect(ctx, wantContainer, client.ContainerInspectOptions{}); err == nil {
		assert.Equal(t, fullRef, inspect.Container.Config.Image,
			"the container should be created from the configured custom image")
	}
}

func cleanup() {
	ctx := context.Background()
	// ContainerRemove with Force already SIGKILLs the container; an explicit
	// ContainerStop first would add the default 10s SIGTERM grace period.
	_, _ = dockerClient.ContainerRemove(ctx, containerName, client.ContainerRemoveOptions{Force: true})
	_ = DeleteAuthTokenFromKeyring()
}

func cleanupSnowflake() {
	ctx := context.Background()
	_, _ = dockerClient.ContainerRemove(ctx, snowflakeContainerName, client.ContainerRemoveOptions{Force: true})
}

func writeSnowflakeConfig(t *testing.T, hostPort string) string {
	t.Helper()
	content := fmt.Sprintf(`
[[containers]]
type = "snowflake"
tag  = "latest"
port = %q
`, hostPort)
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(content), 0644))
	return configFile
}

func TestStartCommandForSnowflakeSkipsLicenseValidation(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupSnowflake()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupSnowflake)

	// Mock server that rejects all license requests — this would cause lstk start to fail for AWS.
	mockServer := createMockLicenseServer(false)
	defer mockServer.Close()

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", writeSnowflakeConfig(t, "4566"), "start")
	require.NoError(t, err, "lstk start should succeed for snowflake even when the license server rejects the request: %s", stderr)
	requireExitCode(t, 0, err)
}

func TestStartCommandSucceedsForSnowflake(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupSnowflake()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupSnowflake)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	const hostPort = "4566"
	configFile := writeSnowflakeConfig(t, hostPort)

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, snowflakeContainerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect snowflake container")
	require.True(t, inspect.Container.State.Running, "snowflake container should be running")
	assert.Contains(t, inspect.Container.Config.Image, "localstack/snowflake",
		"expected localstack/snowflake image, got %s", inspect.Container.Config.Image)

	resp, err := http.Get(fmt.Sprintf("http://localhost:%s/_localstack/health", hostPort))
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	assert.Contains(t, stdout, "• Snowflake endpoint: http://snowflake.",
		"snowflake start should print the snowflake-prefixed endpoint hint")
	assert.NotContains(t, stdout, "• Endpoint: localhost.localstack.cloud",
		"snowflake start should not print the bare AWS-style endpoint line")
	assert.Contains(t, stdout, "> Tip:",
		"snowflake start should print a tip line like AWS does")
}

// The preview image must stay a container-level drop-in for localstack/snowflake
// (GATEWAY_LISTEN binding, health on the gateway port); this catches it drifting.
func TestStartCommandSucceedsForSnowflakeNextImage(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupSnowflake()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupSnowflake)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	const hostPort = "4566"
	configFile := writeSnowflakeConfig(t, hostPort)

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL),
		"--config", configFile, "start", "--image", "localstack/snowflake-next")
	require.NoError(t, err, "lstk start failed:\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, snowflakeContainerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect snowflake container")
	require.True(t, inspect.Container.State.Running, "snowflake-next container should be running")
	assert.Equal(t, "localstack/snowflake-next:latest", inspect.Container.Config.Image)

	resp, err := http.Get(fmt.Sprintf("http://localhost:%s/_localstack/health", hostPort))
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	assert.Contains(t, stdout, "• Snowflake endpoint: http://snowflake.")
}

func TestStartCommandSetsSnowflakeS3EndpointFromPort(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupSnowflake()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupSnowflake)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	const hostPort = "4599"
	configFile := writeSnowflakeConfig(t, hostPort)

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, snowflakeContainerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect snowflake container")
	envVars := containerEnvToMap(inspect.Container.Config.Env)
	assert.Equal(t, "s3.localhost.localstack.cloud:"+hostPort, envVars["SF_S3_ENDPOINT"],
		"SF_S3_ENDPOINT should match the configured Snowflake port")
}

const azureContainerName = "localstack-azure"

func cleanupAzure() {
	ctx := context.Background()
	_, _ = dockerClient.ContainerRemove(ctx, azureContainerName, client.ContainerRemoveOptions{Force: true})
}

func writeAzureConfig(t *testing.T, hostPort string) string {
	t.Helper()
	content := fmt.Sprintf(`
[[containers]]
type = "azure"
tag  = "latest"
port = %q
`, hostPort)
	configFile := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(content), 0644))
	return configFile
}

func TestStartCommandSucceedsForAzure(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupAzure)

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()

	const hostPort = "4566"
	configFile := writeAzureConfig(t, hostPort)

	ctx := testContext(t)
	stdout, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", configFile, "start")
	require.NoError(t, err, "lstk start failed: %s", stderr)
	requireExitCode(t, 0, err)

	inspect, err := dockerClient.ContainerInspect(ctx, azureContainerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect azure container")
	require.True(t, inspect.Container.State.Running, "azure container should be running")
	assert.Contains(t, inspect.Container.Config.Image, "localstack/localstack-azure",
		"expected localstack/localstack-azure image, got %s", inspect.Container.Config.Image)

	resp, err := http.Get(fmt.Sprintf("http://localhost:%s/_localstack/health", hostPort))
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	assert.Contains(t, stdout, "> Tip:",
		"azure start should print a tip line like AWS does")
}

func TestStartCommandForAzureShowsPlanFromActivatedLicense(t *testing.T) {
	requireDocker(t)
	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupAzure)

	ctx := testContext(t)

	// Azure self-validates its license, so the header plan label must come from
	// the license the container activated into its volume — not the license API.
	const fakeImage = "localstack/localstack-azure:test-fake"
	_, err := dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: fakeImage})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), fakeImage, client.ImageRemoveOptions{})
	})
	startExternalContainer(t, ctx, fakeImage, "localstack-external-azure", "4566")

	home := t.TempDir()
	volumeDir := filepath.Join(home, "volume")
	require.NoError(t, os.MkdirAll(filepath.Join(volumeDir, "cache"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(volumeDir, "cache", "license.json"),
		[]byte(`{"license_type":"enterprise"}`), 0600))

	configContent := fmt.Sprintf(`
[[containers]]
type = "azure"
tag  = "latest"
port = "4566"
volume = %q
`, volumeDir)
	configFile := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(configFile, []byte(configContent), 0644))

	// Fresh HOME = no cached plan_label, so the label must come from the volume license.
	stdout, err := runLstkInPTY(t, ctx,
		env.Environ(testEnvWithHome(home, "")).Without(env.AuthToken).With(env.AuthToken, "fake-token"),
		"start", "--config", configFile,
	)
	require.NoError(t, err, "lstk start failed: %s", stdout)
	assert.Contains(t, stdout, "already running")
	assert.Contains(t, stdout, "LocalStack Enterprise",
		"azure header should show the plan from the license the emulator activated into its volume")
}

func TestStartCommandForAzureSkipsLicenseValidation(t *testing.T) {
	requireDocker(t)
	_ = env.Require(t, env.AuthToken)

	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupAzure)

	// Mock server that rejects all license requests — this would cause lstk start to fail for AWS.
	// Azure activates its own license against the licensing server, so lstk must skip the pre-flight check.
	mockServer := createMockLicenseServer(false)
	defer mockServer.Close()

	ctx := testContext(t)
	_, stderr, err := runLstk(t, ctx, "", env.With(env.APIEndpoint, mockServer.URL), "--config", writeAzureConfig(t, "4566"), "start")
	require.NoError(t, err, "lstk start should succeed for azure even when the license server rejects the request: %s", stderr)
	requireExitCode(t, 0, err)
}
