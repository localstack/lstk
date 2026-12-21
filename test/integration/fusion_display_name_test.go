package integration_test

import (
	"encoding/json"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A Fusion container runs several emulator types, so lstk names it without a
// product even though it was started as Azure. The stand-in image carries the
// variable a real Fusion image sets, plus the label of a `--type azure` start.
func TestFusionContainerStartedAsAzureIsNamedWithoutProduct(t *testing.T) {
	requireDocker(t)
	cleanup()
	cleanupAzure()
	t.Cleanup(cleanup)
	t.Cleanup(cleanupAzure)

	ctx := testContext(t)
	const fakeImage = "localstack/localstack-azure:test-fusion"
	commitTestImage(t, ctx, fakeImage, "lstk-fusion-src",
		`ENV RUNTIME_COMPONENTS=fusion`,
		`LABEL "cloud.localstack.lstk.emulator-type"="azure"`)
	startExternalContainer(t, ctx, fakeImage, azureContainerName, "4566")

	configFile := writeTestConfig(t, "[[containers]]\ntype = \"azure\"\nport = \"4566\"\n")
	e, _ := typeTestEnvWithDocker(t)
	run := func(t *testing.T, args ...string) (string, error) {
		t.Helper()
		stdout, stderr, err := runLstk(t, ctx, t.TempDir(), e, append([]string{"--config", configFile, "--non-interactive"}, args...)...)
		return stdout + stderr, err
	}

	t.Run("status", func(t *testing.T) {
		out, err := run(t, "status")
		require.NoError(t, err, out)
		assert.Regexp(t, `(?m)^\S+ LocalStack Emulator is running$`, out)
		assert.Contains(t, out, "Container: "+azureContainerName)
		assert.NotContains(t, out, "Azure Emulator")
	})

	t.Run("status json keeps the configured type", func(t *testing.T) {
		out, err := run(t, "status", "--json")
		require.NoError(t, err, out)
		var envelope struct {
			Data struct {
				Emulators []struct {
					Type string `json:"type"`
				} `json:"emulators"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(out), &envelope), out)
		require.Len(t, envelope.Data.Emulators, 1)
		assert.Equal(t, "azure", envelope.Data.Emulators[0].Type)
	})

	t.Run("start", func(t *testing.T) {
		out, err := run(t, "start")
		require.NoError(t, err, out)
		assert.Contains(t, out, "LocalStack Emulator is already running")
		assert.NotContains(t, out, "Azure Emulator")
	})

	t.Run("stop", func(t *testing.T) {
		out, err := run(t, "stop")
		require.NoError(t, err, out)
		assert.Regexp(t, `(?m)^\S+ LocalStack Emulator stopped$`, out)
		_, err = dockerClient.ContainerInspect(ctx, azureContainerName, client.ContainerInspectOptions{})
		assert.Error(t, err, "the container should be gone")
	})
}
