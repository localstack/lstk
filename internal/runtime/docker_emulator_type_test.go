package runtime

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/localstack/lstk/internal/config"
)

func TestStart_LabelsTheContainerWithItsEmulatorType(t *testing.T) {
	daemon := &fakeDaemon{}
	rt := newFakeDaemonRuntime(t, daemon)

	_, _, err := rt.Start(context.Background(), ContainerConfig{
		Image: "localstack/localstack:dev", Name: "localstack-azure", EmulatorType: config.EmulatorAzure, Port: "4566", ContainerPort: "4566/tcp",
	})
	require.NoError(t, err)

	daemon.mu.Lock()
	defer daemon.mu.Unlock()
	assert.Equal(t, "azure", daemon.created["Labels"].(map[string]any)["cloud.localstack.lstk.emulator-type"])
}

func TestFindRunningByImage_ReportsTheEmulatorType(t *testing.T) {
	tests := []struct {
		name   string
		image  string
		labels string
		want   config.EmulatorType
	}{
		{"label outranks the image name", "localstack/localstack:dev", `{"cloud.localstack.lstk.emulator-type":"azure"}`, config.EmulatorAzure},
		{"image name decides without a label", "localstack/localstack:dev", `{}`, config.EmulatorAWS},
		{"image name decides without a label for Azure", "localstack/localstack-azure:latest", `{}`, config.EmulatorAzure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := newFakeDaemonRuntime(t, &fakeDaemon{inspect: `[{"Names":["/c"],"Image":"` + tt.image + `","Labels":` + tt.labels + `,"Ports":[{"PrivatePort":4566,"PublicPort":4566,"Type":"tcp"}]}]`})

			found, err := rt.FindRunningByImage(context.Background(), config.KnownImageRepos(), "4566/tcp")

			require.NoError(t, err)
			require.NotNil(t, found)
			assert.Equal(t, tt.want, found.EmulatorType())
		})
	}
}

func TestFindRunningByType_SkipsContainersOfOtherTypes(t *testing.T) {
	const port = `,"Ports":[{"PrivatePort":4566,"PublicPort":4566,"Type":"tcp"}]`
	const containers = `[
		{"Names":["/other"],"Image":"redis:latest","Labels":{}` + port + `},
		{"Names":["/aws"],"Image":"localstack/localstack-pro:latest","Labels":{}` + port + `},
		{"Names":["/azure-unified"],"Image":"localstack/localstack:dev","Labels":{"cloud.localstack.lstk.emulator-type":"azure"}` + port + `},
		{"Names":["/azure"],"Image":"localstack/localstack-azure:latest","Labels":{}` + port + `}
	]`
	for wanted, want := range map[config.EmulatorType]string{config.EmulatorAWS: "aws", config.EmulatorAzure: "azure-unified", config.EmulatorSnowflake: ""} {
		t.Run(string(wanted), func(t *testing.T) {
			rt := newFakeDaemonRuntime(t, &fakeDaemon{inspect: containers})

			found, err := rt.FindRunningByType(context.Background(), wanted, "4566/tcp")

			require.NoError(t, err)
			if want == "" {
				assert.Nil(t, found)
				return
			}
			require.NotNil(t, found)
			assert.Equal(t, want, found.Name)
		})
	}
}
