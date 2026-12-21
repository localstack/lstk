package container

import (
	"bytes"
	"context"
	"fmt"
	"strings"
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
	mockRT.EXPECT().ContainerEnv(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	mockRT.EXPECT().FindRunningByImage(gomock.Any(), gomock.Any(), gomock.Any()).Return(unifiedContainer(config.EmulatorAzure), nil)

	var buf bytes.Buffer
	_, err = ApplyEmulatorType(context.Background(), mockRT, output.NewPlainSink(&buf), config.EmulatorAWS, cfg.Containers, false, path)

	require.Error(t, err)
	assert.Contains(t, buf.String(), "LocalStack Azure Emulator is running on port 4566")
}

func TestSelectContainersToStart_ReportsConflictWhileUnifiedImageRunsAzure(t *testing.T) {
	c := runtime.ContainerConfig{Name: "localstack-aws", EmulatorType: config.EmulatorAWS, Port: "4566", ContainerPort: "4566/tcp"}
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().ContainerEnv(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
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

// Lifecycle commands match the exact type, but must not claim nothing serves the type when a
// container started as the other of AWS and Azure does.
func TestLifecycleCommandsNameAContainerStartedAsTheOtherType(t *testing.T) {
	commands := map[string]func(runtime.Runtime, output.Sink, []config.ContainerConfig) error{
		"stop": func(rt runtime.Runtime, sink output.Sink, cs []config.ContainerConfig) error {
			return Stop(context.Background(), rt, sink, cs, StopOptions{})
		},
		"status": func(rt runtime.Runtime, sink output.Sink, cs []config.ContainerConfig) error {
			return Status(context.Background(), rt, cs, "", nil, sink, false)
		},
		"status --json": func(rt runtime.Runtime, sink output.Sink, cs []config.ContainerConfig) error {
			return StatusJSON(context.Background(), rt, cs, "", nil, sink, false)
		},
		"logs": func(rt runtime.Runtime, sink output.Sink, cs []config.ContainerConfig) error {
			return Logs(context.Background(), rt, sink, cs, false, "all", false)
		},
	}
	// The plain "not running" message of status and logs suggests starting LocalStack.
	suggestsStart := map[string]bool{"status": true, "logs": true}

	aws := config.ContainerConfig{Type: config.EmulatorAWS, Port: "4566"}
	azure := config.ContainerConfig{Type: config.EmulatorAzure, Port: "4566"}
	tests := []struct {
		name       string
		configured []config.ContainerConfig
		running    config.EmulatorType
		found      *runtime.RunningContainer
		summary    string // empty when the plain "not running" message is expected
	}{
		{
			name:       "AWS config, started as Azure",
			configured: []config.ContainerConfig{aws},
			running:    config.EmulatorAzure,
			found:      &runtime.RunningContainer{Name: "localstack-azure", BoundPort: "4571", LabeledType: config.EmulatorAzure},
			summary:    "lstk sends AWS requests to localstack-azure on port 4571, which was started as the LocalStack Azure Emulator. Run lstk with the config it was started with, or stop it.",
		},
		{
			name:       "Azure config, started as AWS",
			configured: []config.ContainerConfig{azure},
			running:    config.EmulatorAWS,
			found:      &runtime.RunningContainer{Name: "localstack-aws", BoundPort: "4571", LabeledType: config.EmulatorAWS},
			summary:    "lstk sends Azure requests to localstack-aws on port 4571, which was started as the LocalStack AWS Emulator. Run lstk with the config it was started with, or stop it.",
		},
		{
			// Started without lstk, or by an lstk that did not label containers: no config to point at.
			name:       "Azure config, container without the label",
			configured: []config.ContainerConfig{azure},
			running:    config.EmulatorAWS,
			found:      &runtime.RunningContainer{Name: "localstack-main", BoundPort: "4566", Image: "localstack/localstack-pro:latest"},
			summary:    "lstk sends Azure requests to localstack-main on port 4566, which lstk did not start as the LocalStack Azure Emulator.",
		},
		{
			name:       "AWS config, nothing running",
			configured: []config.ContainerConfig{aws},
			running:    config.EmulatorAzure,
		},
	}
	for _, tt := range tests {
		for cmdName, run := range commands {
			t.Run(tt.name+"/"+cmdName, func(t *testing.T) {
				c := tt.configured[0]
				mockRT := runtime.NewMockRuntime(gomock.NewController(t))
				mockRT.EXPECT().IsHealthy(gomock.Any()).Return(nil)
				mockRT.EXPECT().IsRunning(gomock.Any(), c.Name()).Return(false, nil)
				mockRT.EXPECT().FindRunningByType(gomock.Any(), c.Type, "4566/tcp").Return(nil, nil)
				mockRT.EXPECT().FindRunningByType(gomock.Any(), tt.running, "4566/tcp").Return(tt.found, nil)

				var buf bytes.Buffer
				err := run(mockRT, output.NewPlainSink(&buf), tt.configured)

				require.Error(t, err)
				assert.True(t, output.IsSilent(err))
				out := buf.String()
				assert.Contains(t, out, c.DisplayName()+" is not running")
				if tt.summary != "" {
					assert.Contains(t, out, tt.summary)
					assert.Contains(t, out, "Stop it: docker stop "+tt.found.Name)
					assert.NotContains(t, out, "Start LocalStack")
				} else {
					assert.NotContains(t, out, "docker stop")
					assert.Equal(t, suggestsStart[cmdName], strings.Contains(out, "Start LocalStack"))
				}
			})
		}
	}
}

// With both emulators configured, a container of the other type came from this config, so the
// hint to use another config would mislead.
func TestLifecycleCommandsKeepThePlainMessageWhenTheOtherTypeIsConfigured(t *testing.T) {
	configured := []config.ContainerConfig{
		{Type: config.EmulatorAWS, Port: "4566"},
		{Type: config.EmulatorAzure, Port: "4567"},
	}
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().IsHealthy(gomock.Any()).Return(nil)
	mockRT.EXPECT().IsRunning(gomock.Any(), "localstack-aws").Return(false, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAWS, "4566/tcp").Return(nil, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAzure, "4566/tcp").
		Return(&runtime.RunningContainer{Name: "localstack-azure", BoundPort: "4567", LabeledType: config.EmulatorAzure}, nil).AnyTimes()

	var buf bytes.Buffer
	err := Status(context.Background(), mockRT, configured, "", nil, output.NewPlainSink(&buf), false)

	require.Error(t, err)
	assert.Contains(t, buf.String(), "LocalStack AWS Emulator is not running")
	assert.NotContains(t, buf.String(), "docker stop")
	assert.Contains(t, buf.String(), "Start LocalStack")
}

func TestLifecycleCommandsKeepTheJSONErrorCodeForAContainerStartedAsTheOtherType(t *testing.T) {
	c := config.ContainerConfig{Type: config.EmulatorAWS, Port: "4566"}
	mockRT := runtime.NewMockRuntime(gomock.NewController(t))
	mockRT.EXPECT().IsHealthy(gomock.Any()).Return(nil)
	mockRT.EXPECT().IsRunning(gomock.Any(), c.Name()).Return(false, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAWS, "4566/tcp").Return(nil, nil)
	mockRT.EXPECT().FindRunningByType(gomock.Any(), config.EmulatorAzure, "4566/tcp").
		Return(&runtime.RunningContainer{Name: "localstack-azure", BoundPort: "4566", LabeledType: config.EmulatorAzure}, nil)

	var got []output.ErrorEvent
	sink := output.SinkFunc(func(e output.Event) {
		if ev, ok := e.(output.ErrorEvent); ok {
			got = append(got, ev)
		}
	})
	err := StatusJSON(context.Background(), mockRT, []config.ContainerConfig{c}, "", nil, sink, false)

	require.Error(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, output.ErrEmulatorNotRunning, got[0].Code)
	require.Len(t, got[0].Actions, 1)
	assert.Equal(t, "Stop it:", got[0].Actions[0].Label, "a stable action id for scripts")
}
