package container

import (
	"bytes"
	"context"
	"fmt"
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

func TestResolveRunningServing_FallsBackToTheOtherType(t *testing.T) {
	for _, dir := range []struct{ wanted, running config.EmulatorType }{
		{config.EmulatorAWS, config.EmulatorAzure},
		{config.EmulatorAzure, config.EmulatorAWS},
	} {
		for _, running := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/running=%t", dir.wanted, running), func(t *testing.T) {
				c := config.ContainerConfig{Type: dir.wanted, Port: "4566"}
				var found *runtime.RunningContainer
				wantName, wantPort := "", ""
				if running {
					found = &runtime.RunningContainer{Name: "other", BoundPort: "4571"}
					wantName, wantPort = "other", "4571"
				}
				mockRT := runtime.NewMockRuntime(gomock.NewController(t))
				mockRT.EXPECT().IsRunning(gomock.Any(), c.Name()).Return(false, nil)
				mockRT.EXPECT().FindRunningByType(gomock.Any(), dir.wanted, "4566/tcp").Return(nil, nil)
				mockRT.EXPECT().FindRunningByType(gomock.Any(), dir.running, "4566/tcp").Return(found, nil)

				name, port, err := ResolveRunningServing(context.Background(), mockRT, c)

				require.NoError(t, err)
				assert.Equal(t, wantName, name)
				assert.Equal(t, wantPort, port)
			})
		}
	}
}

func TestResolveRunningServing_PrefersAContainerStartedAsTheWantedType(t *testing.T) {
	for _, wanted := range []config.EmulatorType{config.EmulatorAWS, config.EmulatorAzure} {
		c := config.ContainerConfig{Type: wanted, Port: "4580"}
		mockRT := runtime.NewMockRuntime(gomock.NewController(t))
		mockRT.EXPECT().IsRunning(gomock.Any(), c.Name()).Return(true, nil)

		name, port, err := ResolveRunningServing(context.Background(), mockRT, c)

		require.NoError(t, err)
		assert.Equal(t, c.Name(), name)
		assert.Equal(t, "4580", port)
	}
}

func TestResolveRunningServing_SnowflakeHasNoFallback(t *testing.T) {
	c := config.ContainerConfig{Type: config.EmulatorSnowflake, Port: "4566"}
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().IsRunning(gomock.Any(), c.Name()).Return(false, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorSnowflake, "4566/tcp").Return(nil, nil)

	name, _, err := ResolveRunningServing(context.Background(), mockRT, c)

	require.NoError(t, err)
	assert.Empty(t, name)
}
