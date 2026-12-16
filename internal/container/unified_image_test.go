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

func TestResolveRunningServing_FallsBackToAContainerThatRunsBoth(t *testing.T) {
	envs := []struct {
		name string
		env  []string
		err  error
		ok   bool
	}{
		{name: "both emulators", env: []string{"RUNTIME_COMPONENTS=fusion"}, ok: true},
		{name: "one emulator by choice", env: []string{"RUNTIME_COMPONENTS=fusion", "RUNTIME_COMPONENTS=azure"}},
		{name: "single-emulator image", env: []string{"DEBUG=1"}},
		{name: "container disappears", err: assert.AnError},
	}
	for _, dir := range []struct{ wanted, running config.EmulatorType }{
		{config.EmulatorAWS, config.EmulatorAzure},
		{config.EmulatorAzure, config.EmulatorAWS},
	} {
		for _, tt := range envs {
			t.Run(string(dir.wanted)+"/"+tt.name, func(t *testing.T) {
				c := config.ContainerConfig{Type: dir.wanted, Port: "4566"}
				mockRT := runtime.NewMockRuntime(gomock.NewController(t))
				mockRT.EXPECT().IsRunning(gomock.Any(), c.Name()).Return(false, nil)
				mockRT.EXPECT().FindRunningByType(gomock.Any(), dir.wanted, "4566/tcp").Return(nil, nil)
				mockRT.EXPECT().FindRunningByType(gomock.Any(), dir.running, "4566/tcp").
					Return(&runtime.RunningContainer{Name: "other", BoundPort: "4571"}, nil)
				mockRT.EXPECT().ContainerEnv(gomock.Any(), "other").Return(tt.env, tt.err)

				name, port, err := ResolveRunningServing(context.Background(), mockRT, c)

				require.NoError(t, err)
				if tt.ok {
					assert.Equal(t, "other", name)
					assert.Equal(t, "4571", port)
				} else {
					assert.Empty(t, name)
				}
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
