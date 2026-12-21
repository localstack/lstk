package container

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var fusionContainerEnv = []string{"USER=localstack", "RUNTIME_COMPONENTS=fusion", "LOCALSTACK_BUILD_VERSION=2026.12.0"}

func TestRunningDisplayName(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    []string
		envErr error
		want   string
	}{
		{"fusion container", fusionContainerEnv, nil, "LocalStack Emulator"},
		{"container that is not fusion", []string{"LOCALSTACK_BUILD_VERSION=2026.11.3"}, nil, "LocalStack Azure Emulator"},
		{"other runtime components", []string{"RUNTIME_COMPONENTS=aws"}, nil, "LocalStack Azure Emulator"},
		{"unreadable env", nil, errors.New("inspect failed"), "LocalStack Azure Emulator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			mockRT := runtime.NewMockRuntime(ctrl)
			mockRT.EXPECT().ContainerEnv(gomock.Any(), "localstack-azure").Return(tc.env, tc.envErr)

			assert.Equal(t, tc.want, runningDisplayName(context.Background(), mockRT, "localstack-azure", config.EmulatorAzure))
		})
	}
}

func TestStatus_NamesFusionContainerWithoutProduct(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"fusion", fusionContainerEnv, "LocalStack Emulator is running"},
		{"not fusion", nil, "LocalStack Azure Emulator is running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			mockRT := runtime.NewMockRuntime(ctrl)
			mockRT.EXPECT().IsHealthy(gomock.Any()).Return(nil)
			mockRT.EXPECT().IsRunning(gomock.Any(), "localstack-azure").Return(true, nil)
			mockRT.EXPECT().GetBoundPort(gomock.Any(), "localstack-azure", "4566/tcp").Return("4566", nil)
			mockRT.EXPECT().ContainerStartedAt(gomock.Any(), "localstack-azure").Return(time.Time{}, errors.New("unknown"))
			mockRT.EXPECT().ContainerEnv(gomock.Any(), "localstack-azure").Return(tc.env, nil).AnyTimes()

			var out bytes.Buffer
			containers := []config.ContainerConfig{{Type: config.EmulatorAzure, Port: "4566"}}
			require.NoError(t, Status(context.Background(), mockRT, containers, "", nil, output.NewPlainSink(&out), false))

			assert.Contains(t, out.String(), tc.want)
			if tc.env != nil {
				assert.NotContains(t, out.String(), "Azure")
			}
		})
	}
}

func TestStop_NamesFusionContainerWithoutProduct(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRT := runtime.NewMockRuntime(ctrl)
	mockRT.EXPECT().IsHealthy(gomock.Any()).Return(nil)
	mockRT.EXPECT().IsRunning(gomock.Any(), "localstack-azure").Return(true, nil)
	mockRT.EXPECT().InspectBrief(gomock.Any(), "localstack-azure").Return(runtime.ContainerBrief{}, nil)
	// The container can be removed once it exits, so its env is only readable before the stop.
	stopped := false
	mockRT.EXPECT().ContainerEnv(gomock.Any(), "localstack-azure").DoAndReturn(func(context.Context, string) ([]string, error) {
		if stopped {
			return nil, errors.New("no such container")
		}
		return fusionContainerEnv, nil
	}).AnyTimes()
	mockRT.EXPECT().Stop(gomock.Any(), "localstack-azure", gomock.Any()).DoAndReturn(func(context.Context, string, *int) error {
		stopped = true
		return nil
	})
	tel, _ := newCapturingTelClient(t)
	t.Cleanup(tel.Close)

	sink := &recordingSink{}
	// Port 1: nothing answers there, so the info lookup for telemetry fails.
	containers := []config.ContainerConfig{{Type: config.EmulatorAzure, Port: "1"}}
	require.NoError(t, Stop(context.Background(), mockRT, sink, containers, StopOptions{Telemetry: tel}))

	events := eventsOfType[output.EmulatorStoppedEvent](sink.events)
	require.Len(t, events, 1)
	assert.Equal(t, "LocalStack Emulator", events[0].DisplayName)
	assert.Equal(t, "azure", events[0].Type, "the machine-readable type stays the configured one")
}

func TestSelectContainersToStart_NamesRunningFusionContainerWithoutProduct(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRT := runtime.NewMockRuntime(ctrl)
	c := runtime.ContainerConfig{
		Image:         "localstack/localstack-azure:latest",
		Name:          "localstack-azure",
		EmulatorType:  config.EmulatorAzure,
		Port:          "0",
		ContainerPort: "4566/tcp",
	}
	mockRT.EXPECT().InspectBrief(gomock.Any(), c.Name).Return(runtime.ContainerBrief{Exists: true, Running: true, Image: c.Image}, nil)
	mockRT.EXPECT().ContainerEnv(gomock.Any(), c.Name).Return(fusionContainerEnv, nil).AnyTimes()

	var out bytes.Buffer
	_, alreadyRunning, err := selectContainersToStart(context.Background(), mockRT, output.NewPlainSink(&out), nil, []runtime.ContainerConfig{c}, "", "")

	require.NoError(t, err)
	require.Len(t, alreadyRunning, 1)
	assert.Contains(t, out.String(), "LocalStack Emulator is already running")
	assert.NotContains(t, out.String(), "Azure")
	assert.Equal(t, config.EmulatorAzure, alreadyRunning[0].Type)
}

func TestSelectContainersToStart_NamesFusionContainerOnThePortWithoutProduct(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRT := runtime.NewMockRuntime(ctrl)
	c := runtime.ContainerConfig{
		Image:         "localstack/localstack-pro:latest",
		Name:          "localstack-aws",
		EmulatorType:  config.EmulatorAWS,
		Port:          "4566",
		ContainerPort: "4566/tcp",
	}
	mockRT.EXPECT().InspectBrief(gomock.Any(), c.Name).Return(runtime.ContainerBrief{}, nil)
	mockRT.EXPECT().FindRunningByImage(gomock.Any(), config.KnownImageRepos(), "4566/tcp").
		Return(&runtime.RunningContainer{Name: "localstack-azure", Image: "localstack/localstack-azure:latest", BoundPort: "4566", LabeledType: config.EmulatorAzure}, nil)
	mockRT.EXPECT().ContainerEnv(gomock.Any(), "localstack-azure").Return(fusionContainerEnv, nil).AnyTimes()

	tel, _ := newCapturingTelClient(t)
	t.Cleanup(tel.Close)

	sink := &recordingSink{}
	_, _, err := selectContainersToStart(context.Background(), mockRT, sink, tel, []runtime.ContainerConfig{c}, "", "")

	require.Error(t, err)
	errs := eventsOfType[output.ErrorEvent](sink.events)
	require.Len(t, errs, 1)
	assert.Equal(t, "LocalStack Emulator is running on port 4566", errs[0].Title)
}

func TestRejectIfConflictingEmulatorRunning_NamesFusionContainerWithoutProduct(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRT := runtime.NewMockRuntime(ctrl)
	mockRT.EXPECT().FindRunningByImage(gomock.Any(), config.KnownImageRepos(), "4566/tcp").
		Return(&runtime.RunningContainer{Name: "localstack-azure", Image: "localstack/localstack-azure:latest", BoundPort: "4566", LabeledType: config.EmulatorAzure}, nil)
	mockRT.EXPECT().ContainerEnv(gomock.Any(), "localstack-azure").Return(fusionContainerEnv, nil).AnyTimes()

	sink := &recordingSink{}
	err := rejectIfConflictingEmulatorRunning(context.Background(), mockRT, sink, config.EmulatorAWS)

	require.Error(t, err)
	errs := eventsOfType[output.ErrorEvent](sink.events)
	require.Len(t, errs, 1)
	assert.Equal(t, "LocalStack Emulator is running on port 4566", errs[0].Title)
}

func eventsOfType[T output.Event](events []output.Event) []T {
	var matched []T
	for _, e := range events {
		if ev, ok := e.(T); ok {
			matched = append(matched, ev)
		}
	}
	return matched
}
