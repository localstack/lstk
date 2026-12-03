package integration_test

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"net/netip"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

// syncBuffer is a thread-safe buffer for concurrent read/write access.
type syncBuffer struct {
	buf bytes.Buffer
	mu  sync.Mutex
}

func (b *syncBuffer) Write(p []byte) (n int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Bytes()
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

const (
	keyringService      = "lstk"
	keyringAuthTokenKey = "lstk.auth-token"
	authTokenFile       = "auth-token"
)

func binaryPath() string {
	if runtime.GOOS == "windows" {
		return "../../bin/lstk.exe"
	}
	return "../../bin/lstk"
}

var dockerClient *client.Client
var dockerAvailable bool
var useFileKeyring bool

// configDir returns the lstk config directory.
// Duplicated from internal/config to avoid importing prod code in tests.
func configDir() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		panic(fmt.Sprintf("failed to get user home directory: %v", err))
	}
	homeConfigDir := filepath.Join(homeDir, ".config")
	if info, err := os.Stat(homeConfigDir); err == nil && info.IsDir() {
		return filepath.Join(homeConfigDir, "lstk")
	}

	configHome, err := os.UserConfigDir()
	if err != nil {
		panic(fmt.Sprintf("failed to get user config directory: %v", err))
	}
	return filepath.Join(configHome, "lstk")
}

func TestMain(m *testing.M) {
	var err error
	dockerClient, err = client.New(client.FromEnv)
	if err == nil {
		_, err = dockerClient.Ping(context.Background(), client.PingOptions{})
		dockerAvailable = err == nil
	}

	// Default to the file keyring so the token helpers never touch a developer's
	// real keychain; LSTK_TEST_SYSTEM_KEYRING=1 opts back in. Exporting
	// LSTK_KEYRING keeps spawned lstk processes on the same store.
	useFileKeyring = env.Get(env.TestSystemKeyring) != "1"
	if useFileKeyring {
		if err := os.Setenv(string(env.Keyring), "file"); err != nil {
			panic(err)
		}
	}

	// Suite-wide no-op browser launcher; see installNoopBrowserLauncher.
	noopBrowserDir, err := installNoopBrowserLauncher()
	removeTempBuilds := func() {
		_ = os.RemoveAll(noopBrowserDir)
		cleanupFakeToolBuild()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to install the no-op browser launcher: %v\n", err)
		removeTempBuilds()
		os.Exit(1)
	}
	defer removeTempBuilds()

	// snap.Clean is deliberately NOT wired here (unlike unit-test packages):
	// it treats unvisited snapshots as obsolete, but this package skips whole
	// test groups per platform (Docker on Windows CI, PTY/sh fakes on Windows,
	// TLS trust on non-Linux), so a full run on any one OS never visits the
	// other platforms' snapshots — Clean would flag them (or delete them under
	// UPDATE_SNAPS=true). Stale snapshots here are caught by review instead.
	m.Run()
}

func requireDocker(t *testing.T) {
	t.Helper()
	if !dockerAvailable {
		t.Skip("Docker is not available")
	}
	// Skip Docker tests on Windows (GitHub Actions doesn't support Linux containers)
	// Note: CI env var is not in config.GetEnv() as it's a standard CI environment variable
	if runtime.GOOS == "windows" && env.Get(env.CI) != "" {
		t.Skip("Docker tests not supported on Windows CI (nested virtualization not available)")
	}
}

func GetAuthTokenFromKeyring() (string, error) {
	if useFileKeyring {
		data, err := os.ReadFile(filepath.Join(configDir(), authTokenFile))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("credential not found")
			}
			return "", err
		}
		return string(data), nil
	}
	token, err := keyring.Get(keyringService, keyringAuthTokenKey)
	if err != nil {
		return "", err
	}
	return token, nil
}

func SetAuthTokenInKeyring(password string) error {
	if useFileKeyring {
		dir := configDir()
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, authTokenFile), []byte(password), 0600)
	}
	return keyring.Set(keyringService, keyringAuthTokenKey, password)
}

func DeleteAuthTokenFromKeyring() error {
	if useFileKeyring {
		err := os.Remove(filepath.Join(configDir(), authTokenFile))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	err := keyring.Delete(keyringService, keyringAuthTokenKey)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

const (
	containerName = "localstack-aws"
	testImage     = "alpine:latest"
)

// firstRunHome returns an isolated home with no lstk config, so the run under
// test is a first run (config.toml absent is what firstRun means).
func firstRunHome(t *testing.T) (env.Environ, string) {
	t.Helper()

	tmpHome := t.TempDir()
	scheduleVolumeCleanup(t, tmpHome)
	require.NoError(t, os.MkdirAll(filepath.Join(tmpHome, ".config"), 0755))
	e := env.Environ(testEnvWithHome(tmpHome, tmpHome)).With(env.DisableEvents, "1")

	configPath, _, err := runLstk(t, testContext(t), "", e, "config", "path")
	require.NoError(t, err)
	require.NoFileExists(t, configPath, "test setup: config must be absent for this to be a first run")

	return e, configPath
}

// scheduleVolumeCleanup removes the emulator volume under an isolated tmpHome.
// Call it right after t.TempDir(): t.Cleanup runs LIFO, so registering it later
// is what makes it run before TempDir's own cleanup. The emulator runs as root
// in the container, so on Linux its volume files are root-owned and TempDir
// cleanup cannot unlink them (Docker Desktop on macOS maps them to the calling
// user); deleting them from inside a container sidesteps that. Needed by any
// test that isolates HOME under t.TempDir() and starts a real emulator.
func scheduleVolumeCleanup(t *testing.T, tmpHome string) {
	t.Helper()
	t.Cleanup(func() {
		volumeDir := filepath.Join(tmpHome, ".cache", "lstk", "volume")
		if _, err := os.Stat(volumeDir); err != nil {
			return
		}
		_ = exec.Command("docker", "run", "--rm", "-v", volumeDir+":/d", "alpine", "sh", "-c", "rm -rf /d/*").Run()
	})
}

// startTestContainer starts the test container with no port bindings by default.
// Pass hostPort to bind 4566/tcp to a specific host port (e.g. to test that lstk status
// uses the actual bound port rather than the port from config).
func startTestContainer(t *testing.T, ctx context.Context, hostPort ...string) {
	t.Helper()

	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()

	cfg := &container.Config{
		Image: testImage,
		Cmd:   []string{"sleep", "infinity"},
	}
	var hostCfg *container.HostConfig
	if len(hostPort) > 0 {
		containerPort := network.MustParsePort("4566/tcp")
		cfg.ExposedPorts = network.PortSet{containerPort: struct{}{}}
		hostCfg = &container.HostConfig{
			PortBindings: network.PortMap{
				// 127.0.0.2 avoids conflicting with the mock HTTP server on 127.0.0.1:hostPort.
				containerPort: []network.PortBinding{{HostIP: netip.MustParseAddr("127.0.0.2"), HostPort: hostPort[0]}},
			},
		}
	}

	resp, err := dockerClient.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     cfg,
		HostConfig: hostCfg,
		Name:       containerName,
	})
	require.NoError(t, err, "failed to create test container")
	_, err = dockerClient.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{})
	require.NoError(t, err, "failed to start test container")
}

// Use this to simulate a LocalStack container started outside lstk.
func startExternalContainer(t *testing.T, ctx context.Context, imgName, name, hostPort string) {
	t.Helper()

	containerPort := network.MustParsePort("4566/tcp")
	resp, err := dockerClient.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:        imgName,
			Cmd:          []string{"sleep", "infinity"},
			ExposedPorts: network.PortSet{containerPort: struct{}{}},
		},
		HostConfig: &container.HostConfig{
			PortBindings: network.PortMap{
				containerPort: []network.PortBinding{{HostPort: hostPort}},
			},
		},
		Name: name,
	})
	require.NoError(t, err, "failed to create external container")
	_, err = dockerClient.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{})
	require.NoError(t, err, "failed to start external container")
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), name, client.ContainerRemoveOptions{Force: true})
	})
}

// commitNeverHealthyImage builds a local-only image whose default command stays
// running (sleep infinity) but never serves /_localstack/health. Starting it via
// lstk exercises the failure path where the emulator comes up but never reports
// healthy. The tag must stay a full version: such a locally-present image skips
// both the pull and the license checks, while a "latest" tag is validated
// post-pull via GetImageVersion, which fails on this image (no
// LOCALSTACK_BUILD_VERSION) before the health wait is ever reached. Returns the
// image reference; the image and its source container are removed on test cleanup.
func commitNeverHealthyImage(t *testing.T, ctx context.Context) string {
	t.Helper()

	const imageRef = "lstk-never-healthy:0.0.7"
	commitTestImage(t, ctx, imageRef, "lstk-never-healthy-src", `CMD ["sleep", "infinity"]`)
	return imageRef
}

// commitStartupErrorImage builds a local-only image that stays running and
// answers /_localstack/health on 4566 with a 503 carrying startupErrorBody, like
// an emulator that refuses its saved state. The pinned tag skips the pull (see
// commitNeverHealthyImage). Returns the image reference.
func commitStartupErrorImage(t *testing.T, ctx context.Context) string {
	t.Helper()

	const imageRef = "lstk-startup-error:0.0.1"
	conf := "server {\n" +
		"    listen 4566;\n" +
		"    location /_localstack/health {\n" +
		"        default_type application/json;\n" +
		"        return 503 '" + startupErrorBody + "';\n" +
		"    }\n" +
		"}\n"
	commitTestImageFrom(t, ctx, "nginx:alpine", imageRef, "lstk-startup-error-src",
		map[string]string{"etc/nginx/conf.d/default.conf": conf})
	return imageRef
}

// startupErrorBody is the health response of an emulator that won't become
// ready until the user acts (snowflake-rs, LAV-8842).
const startupErrorBody = `{"version":"0.4.0+c0b157a","edition":"pro","services":{"snowflake":"available"},` +
	`"startup_error":{"code":"STATE_VERSION_UNSUPPORTED","message":"Keep using the emulator version that saved this state, or stop the emulator and deliberately clear the saved state with ` +
	"`lstk volume clear`" + ` (or remove the volume mounted at ` + "`/var/lib/localstack`" + ` if using another launcher). Clearing the state discards saved data."}}`

// commitTestImage commits a local-only image named imageRef from testImage, with
// the given Dockerfile changes, through a source container named sourceName.
// The image and its source container are removed on test cleanup.
func commitTestImage(t *testing.T, ctx context.Context, imageRef, sourceName string, changes ...string) {
	t.Helper()
	commitTestImageFrom(t, ctx, testImage, imageRef, sourceName, nil, changes...)
}

// commitTestImageFrom is commitTestImage on top of baseImage, with files
// (container path relative to "/" → content) written into the image.
func commitTestImageFrom(t *testing.T, ctx context.Context, baseImage, imageRef, sourceName string, files map[string]string, changes ...string) {
	t.Helper()

	reader, err := dockerClient.ImagePull(ctx, baseImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()

	// A run that was killed may have left the source container behind.
	_, _ = dockerClient.ContainerRemove(ctx, sourceName, client.ContainerRemoveOptions{Force: true})
	resp, err := dockerClient.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{Image: baseImage},
		Name:   sourceName,
	})
	require.NoError(t, err, "failed to create source container")
	t.Cleanup(func() {
		_, _ = dockerClient.ContainerRemove(context.Background(), resp.ID, client.ContainerRemoveOptions{Force: true})
	})

	if len(files) > 0 {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for name, content := range files {
			require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}))
			_, err := tw.Write([]byte(content))
			require.NoError(t, err)
		}
		require.NoError(t, tw.Close())
		_, err = dockerClient.CopyToContainer(ctx, resp.ID, client.CopyToContainerOptions{DestinationPath: "/", Content: &buf})
		require.NoError(t, err, "failed to copy files into source container")
	}

	_, err = dockerClient.ContainerCommit(ctx, resp.ID, client.ContainerCommitOptions{
		Reference: imageRef,
		Changes:   changes,
	})
	require.NoError(t, err, "failed to commit image %s", imageRef)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), imageRef, client.ImageRemoveOptions{Force: true})
	})
}

func startTestSnowflakeContainer(t *testing.T, ctx context.Context) {
	t.Helper()
	startNamedTestContainer(t, ctx, snowflakeContainerName, "snowflake")
}

func startTestAzureContainer(t *testing.T, ctx context.Context) {
	t.Helper()
	startNamedTestContainer(t, ctx, azureContainerName, "azure")
}

// startNamedTestContainer starts a placeholder container (sleep infinity) under
// the given name so emulator running-detection matches it by image and port.
func startNamedTestContainer(t *testing.T, ctx context.Context, name, label string) {
	t.Helper()

	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()

	resp, err := dockerClient.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: testImage,
			Cmd:   []string{"sleep", "infinity"},
		},
		Name: name,
	})
	require.NoError(t, err, "failed to create %s test container", label)
	_, err = dockerClient.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{})
	require.NoError(t, err, "failed to start %s test container", label)
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func runLstk(t *testing.T, ctx context.Context, dir string, env []string, args ...string) (string, string, error) {
	t.Helper()

	binPath, err := filepath.Abs(binaryPath())
	require.NoError(t, err)

	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func requireExitCode(t *testing.T, expected int, err error) {
	t.Helper()
	if expected == 0 {
		require.NoError(t, err)
		return
	}
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, expected, exitErr.ExitCode())
}

func createMockLicenseServer(success bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/license/request" {
			if success {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"license_type":"ultimate"}`))
			} else {
				w.WriteHeader(http.StatusForbidden)
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func createMockLicenseServerWithBody(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/license/request" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}
