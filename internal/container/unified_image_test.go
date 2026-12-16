package container

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/runtime"
	"github.com/localstack/lstk/internal/telemetry"
)

// The image runs both AWS and Azure, so only the label tells which one this container is.
func unifiedContainer(labeled config.EmulatorType) *runtime.RunningContainer {
	return &runtime.RunningContainer{Name: "custom", Image: "localstack/localstack:dev", BoundPort: "4566", LabeledType: labeled}
}

func TestApplyEmulatorType_RefusesSwitchToAWSWhileUnifiedImageRunsAzure(t *testing.T) {
	path := loadTempConfig(t, "[[containers]]\ntype = \"azure\"\nport = \"4566\"\n")
	cfg, err := config.Get()
	require.NoError(t, err)
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().FindRunningByImage(gomock.Any(), gomock.Any(), gomock.Any()).Return(unifiedContainer(config.EmulatorAzure), nil)

	var buf bytes.Buffer
	_, err = ApplyEmulatorType(context.Background(), mockRT, output.NewPlainSink(&buf), config.EmulatorAWS, cfg.Containers, false, path)

	require.Error(t, err)
	assert.Contains(t, buf.String(), "LocalStack Azure Emulator is running on port 4566")
}

func TestSelectContainersToStart_ReportsConflictWhileUnifiedImageRunsAzure(t *testing.T) {
	c := runtime.ContainerConfig{Name: "localstack-aws", EmulatorType: config.EmulatorAWS, Port: "4566", ContainerPort: "4566/tcp"}
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().InspectBrief(gomock.Any(), c.Name).Return(runtime.ContainerBrief{}, nil)
	mockRT.EXPECT().FindRunningByImage(gomock.Any(), gomock.Any(), gomock.Any()).Return(unifiedContainer(config.EmulatorAzure), nil)

	var buf bytes.Buffer
	_, _, err := selectContainersToStart(context.Background(), mockRT, output.NewPlainSink(&buf), telemetry.New("", true), []runtime.ContainerConfig{c}, "", "")

	require.Error(t, err)
	assert.Contains(t, buf.String(), "LocalStack Azure Emulator is running on port 4566")
}

func TestResolveRunningAWS_FallsBackToAnAzureContainerThatRunsBoth(t *testing.T) {
	tests := []struct {
		name     string
		env      []string
		wantName string
		wantPort string
	}{
		{"both emulators", []string{"RUNTIME_COMPONENTS=fusion"}, "localstack-azure", "4571"},
		{"Azure only by choice", []string{"RUNTIME_COMPONENTS=azure"}, "", ""},
		{"Azure-only image", []string{"DEBUG=1"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockRT := runtime.NewMockRuntime(gomock.NewController(t))
			mockRT.EXPECT().IsRunning(gomock.Any(), "localstack-aws").Return(false, nil)
			mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAWS, "4566/tcp").Return(nil, nil)
			mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAzure, "4566/tcp").
				Return(&runtime.RunningContainer{Name: "localstack-azure", Image: "localstack/localstack-azure:dev", BoundPort: "4571"}, nil)
			mockRT.EXPECT().ContainerEnv(gomock.Any(), "localstack-azure").Return(tt.env, nil)

			name, port, err := ResolveRunningAWS(context.Background(), mockRT, config.ContainerConfig{Type: config.EmulatorAWS, Port: "4566"})

			require.NoError(t, err)
			assert.Equal(t, tt.wantName, name)
			assert.Equal(t, tt.wantPort, port)
		})
	}
}

func TestResolveRunningAWS_PrefersAContainerStartedAsAWS(t *testing.T) {
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().IsRunning(gomock.Any(), "localstack-aws").Return(true, nil)

	name, port, err := ResolveRunningAWS(context.Background(), mockRT, config.ContainerConfig{Type: config.EmulatorAWS, Port: "4580"})

	require.NoError(t, err)
	assert.Equal(t, "localstack-aws", name)
	assert.Equal(t, "4580", port)
}

func TestResolveRunningAWS_IgnoresAzureContainerThatDisappears(t *testing.T) {
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().IsRunning(gomock.Any(), "localstack-aws").Return(false, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAWS, "4566/tcp").Return(nil, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAzure, "4566/tcp").Return(unifiedContainer(config.EmulatorAzure), nil)
	mockRT.EXPECT().ContainerEnv(gomock.Any(), "custom").Return(nil, assert.AnError)

	name, _, err := ResolveRunningAWS(context.Background(), mockRT, config.ContainerConfig{Type: config.EmulatorAWS, Port: "4566"})

	require.NoError(t, err)
	assert.Empty(t, name)
}
