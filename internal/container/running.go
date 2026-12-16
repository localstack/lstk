package container

import (
	"context"
	"fmt"
	"strings"

	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/runtime"
)

func StillRunningMessage(running []config.ContainerConfig) string {
	names := make([]string, len(running))
	for i, c := range running {
		names[i] = c.DisplayName()
	}
	if len(names) == 1 {
		return fmt.Sprintf("%s is still running in the background", names[0])
	}
	return fmt.Sprintf("%s are still running in the background", strings.Join(names, ", "))
}

func RunningEmulators(ctx context.Context, rt runtime.Runtime, containers []config.ContainerConfig) ([]config.ContainerConfig, error) {
	var running []config.ContainerConfig
	for _, c := range containers {
		name, err := ResolveRunningContainerName(ctx, rt, c)
		if err != nil {
			return nil, err
		}
		if name != "" {
			running = append(running, c)
		}
	}
	return running, nil
}

func ResolveRunningContainerName(ctx context.Context, rt runtime.Runtime, c config.ContainerConfig) (string, error) {
	running, err := rt.IsRunning(ctx, c.Name())
	if err != nil {
		return "", fmt.Errorf("checking %s running: %w", c.Name(), err)
	}
	if running {
		return c.Name(), nil
	}

	containerPort, err := c.ContainerPort()
	if err != nil {
		return "", err
	}

	found, err := rt.FindRunningByType(ctx, c.Type, containerPort)
	if err != nil {
		return "", fmt.Errorf("failed to scan for running containers: %w", err)
	}
	if found != nil {
		return found.Name, nil
	}

	return "", nil
}

// ResolveRunningServing returns the name of a running container that can serve requests for
// c's emulator type, and the host port to use: one of that type on c's port, else an AWS or
// Azure container that runs both. Lifecycle commands need the exact type and use
// ResolveRunningContainerName.
func ResolveRunningServing(ctx context.Context, rt runtime.Runtime, c config.ContainerConfig) (name, port string, err error) {
	name, err = ResolveRunningContainerName(ctx, rt, c)
	if err != nil || name != "" {
		return name, c.Port, err
	}

	var other config.EmulatorType
	switch c.Type {
	case config.EmulatorAWS:
		other = config.EmulatorAzure
	case config.EmulatorAzure:
		other = config.EmulatorAWS
	default:
		return "", "", nil
	}

	containerPort, err := c.ContainerPort()
	if err != nil {
		return "", "", err
	}
	found, err := rt.FindRunningByType(ctx, other, containerPort)
	if err != nil {
		return "", "", fmt.Errorf("failed to scan for running containers: %w", err)
	}
	if found == nil {
		return "", "", nil
	}
	env, err := rt.ContainerEnv(ctx, found.Name)
	if err != nil {
		return "", "", nil // most likely stopped since the scan
	}
	// The emulator's own setting for what it runs. The image name cannot tell: older
	// tags run only one emulator.
	if envValue(env, "RUNTIME_COMPONENTS") != "fusion" {
		return "", "", nil
	}
	return found.Name, found.BoundPort, nil
}

// HandleNoRunningContainer emits the standard "not running" error for c
// through sink (naming it and pointing the user at how to start it), then
// returns a silent error for the caller to propagate. Callers that already
// resolved ResolveRunningContainerName to "" should use this instead of
// duplicating the ErrorEvent/Actions boilerplate.
func HandleNoRunningContainer(sink output.Sink, c config.ContainerConfig) error {
	sink.Emit(output.ErrorEvent{
		Title: fmt.Sprintf("%s is not running", c.DisplayName()),
		Actions: []output.ErrorAction{
			{Label: "Start LocalStack:", Value: "lstk"},
			{Label: "See help:", Value: "lstk -h"},
		},
	})
	return output.NewSilentError(fmt.Errorf("%s is not running", c.Name()))
}
