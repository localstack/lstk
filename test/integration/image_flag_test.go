package integration_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0644))
	return path
}

func TestStartImageFlagRejectsInvalidReference(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configPath := resolvedConfigPath(t, e)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, "start", "--image", "bad image;rm", "--non-interactive")

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "invalid image")
	assert.NoFileExists(t, configPath, "a rejected --image must not create a config")
}

func TestStartImageFlagRejectsKnownImageOfAnotherType(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	const content = "[[containers]]\ntype = \"snowflake\"\nport = \"4566\"\n"
	configFile := writeTestConfig(t, content)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "-t", "aws", "--image", "localstack/snowflake")

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "localstack/snowflake runs the Snowflake emulator")
	data, readErr := os.ReadFile(configFile)
	require.NoError(t, readErr)
	assert.Equal(t, content, string(data), "the config must not change when --image is rejected")
}

func TestStartImageFlagKnowsSnowflakeNextIsSnowflake(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\nport = \"4566\"\n")

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "--image", "localstack/snowflake-next")

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "localstack/snowflake-next runs the Snowflake emulator")
	assert.Contains(t, stdout+stderr, "lstk --type snowflake --image localstack/snowflake-next")
}

func TestRestartImageFlagRejectsKnownImageOfAnotherType(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\nport = \"4566\"\n")

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "restart", "--image", "localstack/snowflake")

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "localstack/snowflake runs the Snowflake emulator")
}

func TestStartImageFlagAcceptsUnifiedImageForAzure(t *testing.T) {
	t.Parallel()
	for _, image := range []string{"localstack/localstack:dev", "localstack/localstack-pro:dev"} {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			e, _ := typeTestEnv(t)
			configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\nport = \"4566\"\n")

			// Docker is unreachable here, so getting as far as the switch is the success signal.
			stdout, stderr, _ := runLstk(t, testContext(t), t.TempDir(), e,
				"--config", configFile, "--non-interactive", "start", "--type", "azure", "--image", image)

			assert.NotContains(t, stdout+stderr, "wrong emulator type")
			assert.Contains(t, stdout, "Switched configured emulator to Azure")
		})
	}
}

func TestRestartImageFlagAcceptsUnifiedImageForAzure(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configFile := writeTestConfig(t, "[[containers]]\ntype = \"azure\"\nport = \"4566\"\n")

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "restart", "--image", "localstack/localstack:dev")

	require.Error(t, err)
	assert.NotContains(t, stdout+stderr, "wrong emulator type")
	assert.Contains(t, stdout+stderr, "Docker", "restart should get past the image check and fail on the unreachable runtime")
}

func TestStartTypeFlagSwitchesToAzureWithUnifiedImageInConfig(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\nport = \"4566\"\nimage = \"localstack/localstack:dev\"\n")

	stdout, _, _ := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "start", "--type", "azure")

	assert.NotContains(t, stdout, "Cannot switch emulator")
	assert.Contains(t, stdout, "Switched configured emulator to Azure")
	data, err := os.ReadFile(configFile)
	require.NoError(t, err)
	assert.Contains(t, string(data), `type = "azure"`)
	assert.Contains(t, string(data), `image = "localstack/localstack:dev"`)
}

func TestStartImageFlagRejectsUnifiedImageForSnowflake(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	const content = "[[containers]]\ntype = \"aws\"\nport = \"4566\"\n"
	configFile := writeTestConfig(t, content)

	stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "start", "--type", "snowflake", "--image", "localstack/localstack:dev")

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "localstack/localstack:dev runs the AWS or Azure emulator")
	assert.Contains(t, stdout+stderr, "lstk --type aws --image localstack/localstack:dev")
	assert.Contains(t, stdout+stderr, "lstk --type azure --image localstack/localstack:dev")
	data, readErr := os.ReadFile(configFile)
	require.NoError(t, readErr)
	assert.Equal(t, content, string(data), "the config must not change when --image is rejected")
}

// The image name alone says AWS here; only the label lstk sets on its containers tells them apart.
func TestUnifiedImageStartedAsAzureIsNotMistakenForAWS(t *testing.T) {
	requireDocker(t)
	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	const fakeImage = "localstack/localstack:test-fake"
	commitTestImage(t, ctx, fakeImage, "lstk-unified-src", `LABEL "cloud.localstack.lstk.emulator-type"="azure"`)
	// Not the default name, so the container can only be found by image and label.
	const name = "localstack-external-azure"
	startExternalContainer(t, ctx, fakeImage, name, "4566")

	const content = "[[containers]]\ntype = \"azure\"\nport = \"4566\"\n"
	e, _ := typeTestEnvWithDocker(t)

	t.Run("type switch is refused", func(t *testing.T) {
		configFile := writeTestConfig(t, content)
		stdout, _, err := runLstk(t, ctx, t.TempDir(), e, "--config", configFile, "--non-interactive", "start", "--type", "aws")

		require.Error(t, err)
		assert.Contains(t, stdout, "LocalStack Azure Emulator is running on port 4566")
		data, readErr := os.ReadFile(configFile)
		require.NoError(t, readErr)
		assert.Equal(t, content, string(data))
	})

	t.Run("start from an AWS config reports the conflict", func(t *testing.T) {
		configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\nport = \"4566\"\n")
		stdout, _, err := runLstk(t, ctx, t.TempDir(), e, "--config", configFile, "--non-interactive", "start")

		require.Error(t, err)
		assert.Contains(t, stdout, "LocalStack Azure Emulator is running on port 4566")
	})

	t.Run("stop from an AWS config leaves it running", func(t *testing.T) {
		configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\nport = \"4566\"\n")
		stdout, _, err := runLstk(t, ctx, t.TempDir(), e, "--config", configFile, "--non-interactive", "stop")

		require.Error(t, err)
		assert.Contains(t, stdout, "LocalStack AWS Emulator is not running")
		inspect, err := dockerClient.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		require.NoError(t, err)
		assert.True(t, inspect.Container.State.Running)
	})

	t.Run("stop from an Azure config finds it", func(t *testing.T) {
		configFile := writeTestConfig(t, content)
		_, stderr, err := runLstk(t, ctx, t.TempDir(), e, "--config", configFile, "--non-interactive", "stop")
		require.NoError(t, err, stderr)
		_, err = dockerClient.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		assert.Error(t, err, "the container should be gone")
	})
}

func TestAWSCommandsUseUnifiedImageStartedAsAzure(t *testing.T) {
	requireDocker(t)
	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	const fakeImage = "localstack/localstack-azure:test-fake" // what a plain --type azure runs
	commitTestImage(t, ctx, fakeImage, "lstk-unified-src", "ENV RUNTIME_COMPONENTS=fusion")
	startExternalContainer(t, ctx, fakeImage, "localstack-azure", "4571")

	configFile := writeTestConfig(t, "[[containers]]\ntype = \"azure\"\nport = \"4571\"\n")
	for _, tt := range []struct {
		binDir string
		args   []string
	}{
		{writeFakeAWS(t), []string{"aws", "s3", "ls"}},
		{writeFakeCDK(t, "2.177.0"), []string{"cdk", "deploy"}},
	} {
		t.Run(tt.args[0], func(t *testing.T) {
			e, _ := typeTestEnvWithDocker(t)
			stdout, stderr, err := runLstk(t, ctx, t.TempDir(), e.With("PATH", tt.binDir), append([]string{"--config", configFile, "--non-interactive"}, tt.args...)...)

			require.NoError(t, err, stdout+stderr)
			assert.Regexp(t, `ENDPOINT(_URL)?[:=]http://\S+:4571`, stdout)
		})
	}

	t.Run("extension", func(t *testing.T) {
		extDir := t.TempDir()
		installExtension(t, extDir, "ref")
		e, _ := typeTestEnvWithDocker(t)
		stdout, stderr, err := runLstk(t, ctx, t.TempDir(), e.With("PATH", extDir), "--config", configFile, "ref")

		require.NoError(t, err, stdout+stderr)
		assert.Regexp(t, `EMULATOR=aws http://\S+:4571 4571`, stdout)
		assert.Regexp(t, `EMULATOR=azure https://\S+:4571 4571`, stdout)
	})
}

func TestAzureCommandsUseUnifiedImageStartedAsAWS(t *testing.T) {
	requireDocker(t)

	for _, tt := range []struct {
		name          string
		imageChanges  []string
		azErr         string // empty when az runs
		interceptErr  string
		setupAzureErr string
	}{
		{
			name:         "both emulators",
			imageChanges: []string{"ENV RUNTIME_COMPONENTS=fusion"},
			// The test container serves nothing, so reaching its port is the proof.
			interceptErr:  ":4571",
			setupAzureErr: ":4571",
		},
		{
			name:          "AWS-only image",
			azErr:         "LocalStack Azure Emulator is not running",
			interceptErr:  "LocalStack Azure Emulator is not running",
			setupAzureErr: "no azure emulator configured",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cleanup()
			cleanupAzure()
			t.Cleanup(cleanup)

			ctx := testContext(t)
			const fakeImage = "localstack/localstack-pro:test-fake"
			commitTestImage(t, ctx, fakeImage, "lstk-unified-src", tt.imageChanges...)
			startExternalContainer(t, ctx, fakeImage, "localstack-aws", "4571")

			workDir := t.TempDir()
			writeAzureSetupMarker(t, workDir)
			require.NoError(t, os.WriteFile(filepath.Join(workDir, ".lstk", "config.toml"), []byte("[[containers]]\ntype = \"aws\"\nport = \"4571\"\n"), 0o644))
			e, _ := typeTestEnvWithDocker(t)
			e = e.With("PATH", writeFakeAz(t, 0))
			run := func(args ...string) (string, error) {
				stdout, stderr, err := runLstk(t, ctx, workDir, e, append([]string{"--non-interactive"}, args...)...)
				return stdout + stderr, err
			}

			out, err := run("az", "group", "list")
			if tt.azErr == "" {
				require.NoError(t, err, out)
				assert.Contains(t, out, "AZ_ARGS:group list")
			} else {
				require.Error(t, err)
				assert.Contains(t, out, tt.azErr)
			}

			out, err = run("az", "start-interception")
			require.Error(t, err)
			assert.Contains(t, out, tt.interceptErr)

			out, err = run("setup", "azure")
			require.Error(t, err)
			assert.Contains(t, out, tt.setupAzureErr)

			if tt.azErr == "" {
				// The container's port wins over a configured Azure entry that is not running.
				azureConfig := writeTestConfig(t, "[[containers]]\ntype = \"azure\"\nport = \"4566\"\n")
				out, err = run("--config", azureConfig, "setup", "azure")
				require.Error(t, err)
				assert.Contains(t, out, tt.setupAzureErr)
			}
		})
	}
}

func TestStartImageFlagFirstRunDoesNotWriteImageToConfig(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configPath := resolvedConfigPath(t, e)
	require.NoFileExists(t, configPath)

	stdout, _, _ := runLstk(t, testContext(t), t.TempDir(), e,
		"-t", "snowflake", "--image", "localstack/snowflake-next", "--non-interactive")

	assert.Contains(t, stdout, "Snowflake emulator selected.")
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `type = "snowflake"`)
	assert.NotContains(t, string(data), "snowflake-next")
	assert.NotRegexp(t, `(?m)^\s*image\s*=`, string(data))
}

func TestStartImageFlagWithTypeSwitchDoesNotWriteImageToConfig(t *testing.T) {
	t.Parallel()
	e, _ := typeTestEnv(t)
	configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\ntag = \"latest\"\nport = \"4566\"\n")

	stdout, _, _ := runLstk(t, testContext(t), t.TempDir(), e,
		"--config", configFile, "--non-interactive", "-t", "snowflake", "--image", "localstack/snowflake-next")

	assert.Contains(t, stdout, "Switched configured emulator to Snowflake")
	data, err := os.ReadFile(configFile)
	require.NoError(t, err)
	assert.Contains(t, string(data), `type = "snowflake"`)
	assert.NotContains(t, string(data), "snowflake-next")
}

func TestStartImageFlagOverridesConfiguredImage(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	const content = "[[containers]]\ntype = \"aws\"\ntag = \"latest\"\nport = \"4566\"\nimage = \"lstk-configured-image\"\n"
	configFile := writeTestConfig(t, content)

	e := env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.AuthToken, "dummy-token")
	stdout, stderr, err := runLstk(t, testContext(t), "", e,
		"--config", configFile, "--non-interactive", "start", "--image", "lstk-nonexistent-flag-image")

	require.Error(t, err)
	requireExitCode(t, 1, err)
	assert.Contains(t, stdout+stderr, "Failed to pull lstk-nonexistent-flag-image:latest")
	assert.NotContains(t, stdout+stderr, "lstk-configured-image")
	data, readErr := os.ReadFile(configFile)
	require.NoError(t, readErr)
	assert.Equal(t, content, string(data), "--image must never be written to the config")
}

func TestStartExplainsImageThatIsNotAnAWSEmulator(t *testing.T) {
	requireDocker(t)
	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	const localImage = "lstk-not-an-emulator"
	reader, err := dockerClient.ImagePull(ctx, testImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull test image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: testImage, Target: localImage + ":latest"})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), localImage+":latest", client.ImageRemoveOptions{})
	})

	configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\ntag = \"latest\"\nport = \"4566\"\n")
	e := env.Environ(testEnvWithHome(t.TempDir(), "")).With(env.AuthToken, "dummy-token")
	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start", "--image", localImage)

	require.Error(t, err)
	requireExitCode(t, 1, err)
	out := stdout + stderr
	assert.Contains(t, out, "lstk-not-an-emulator:latest does not look like a LocalStack AWS emulator image")
	assert.Contains(t, out, "lstk --type <snowflake|azure> --image lstk-not-an-emulator:latest")
	assert.NotContains(t, out, "LOCALSTACK_BUILD_VERSION")
}

func TestRestartKeepsImageFromImageFlag(t *testing.T) {
	requireDocker(t)
	authToken := env.Require(t, env.AuthToken)

	cleanup()
	t.Cleanup(cleanup)

	ctx := testContext(t)
	const sourceImage = "localstack/localstack-pro:latest"
	const localImage = "lstk-image-flag-test"
	reader, err := dockerClient.ImagePull(ctx, sourceImage, client.ImagePullOptions{})
	require.NoError(t, err, "failed to pull source image")
	_, _ = io.Copy(io.Discard, reader)
	_ = reader.Close()
	_, err = dockerClient.ImageTag(ctx, client.ImageTagOptions{Source: sourceImage, Target: localImage + ":latest"})
	require.NoError(t, err, "failed to tag local image")
	t.Cleanup(func() {
		_, _ = dockerClient.ImageRemove(context.Background(), localImage+":latest", client.ImageRemoveOptions{})
	})

	home := t.TempDir()
	scheduleVolumeCleanup(t, home)
	configFile := writeTestConfig(t, "[[containers]]\ntype = \"aws\"\ntag = \"latest\"\nport = \"4566\"\n")

	mockServer := createMockLicenseServer(true)
	defer mockServer.Close()
	e := env.Environ(testEnvWithHome(home, "")).
		With(env.APIEndpoint, mockServer.URL).
		With(env.AuthToken, authToken)

	_, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start", "--image", localImage)
	require.NoError(t, err, "lstk start --image failed: %s", stderr)
	requireContainerImage(t, ctx, localImage+":latest")

	stdout, stderr, err := runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "start", "--image", "lstk-other-image")
	require.NoError(t, err, "second start should report the running emulator: %s", stderr)
	assert.Contains(t, stdout+stderr, "--image lstk-other-image:latest was not applied")

	_, stderr, err = runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "restart")
	require.NoError(t, err, "lstk restart failed: %s", stderr)
	requireContainerImage(t, ctx, localImage+":latest")

	_, stderr, err = runLstk(t, ctx, "", e, "--config", configFile, "--non-interactive", "stop")
	require.NoError(t, err, "lstk stop should find the container started with --image: %s", stderr)
}

func requireContainerImage(t *testing.T, ctx context.Context, want string) {
	t.Helper()
	inspect, err := dockerClient.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	require.NoError(t, err, "failed to inspect container")
	require.True(t, inspect.Container.State.Running, "container should be running")
	assert.Equal(t, want, inspect.Container.Config.Image)
}
