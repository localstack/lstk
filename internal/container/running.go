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

// ResolveRunningServing returns the name of a running container to send requests for c's
// emulator type to, and the host port to use: one of that type on c's port, else one started
// as the other of AWS and Azure, since current images run both. Images from 2026.11 and
// older do not, so the wrong emulator answers. Lifecycle commands need the exact type and use
// ResolveRunningContainerName.
func ResolveRunningServing(ctx context.Context, rt runtime.Runtime, c config.ContainerConfig) (name, port string, err error) {
	name, err = ResolveRunningContainerName(ctx, rt, c)
	if err != nil || name != "" {
		return name, c.Port, err
	}
	found, err := findStartedAsOtherType(ctx, rt, c)
	if err != nil || found == nil {
		return "", "", err
	}
	return found.Name, found.BoundPort, nil
}

// findStartedAsOtherType returns a running container started as the other of AWS and Azure
// that publishes c's container port, or nil. Callers have already found none of c's own type.
func findStartedAsOtherType(ctx context.Context, rt runtime.Runtime, c config.ContainerConfig) (*runtime.RunningContainer, error) {
	var other config.EmulatorType
	switch c.Type {
	case config.EmulatorAWS:
		other = config.EmulatorAzure
	case config.EmulatorAzure:
		other = config.EmulatorAWS
	default:
		return nil, nil
	}

	containerPort, err := c.ContainerPort()
	if err != nil {
		return nil, err
	}
	found, err := rt.FindRunningByType(ctx, other, containerPort)
	if err != nil {
		return nil, fmt.Errorf("failed to scan for running containers: %w", err)
	}
	return found, nil
}

// HandleNotRunningForLifecycle reports that no container of c's type runs, for commands that
// act on the container itself (stop, status, logs, restart) and so need its exact type.
// configured is the config in use. If request commands for c's type go to a container started
// as the other of AWS and Azure instead, it names that container rather than suggesting a
// start the occupied port would refuse; otherwise it emits fallback.
func HandleNotRunningForLifecycle(ctx context.Context, rt runtime.Runtime, sink output.Sink, c config.ContainerConfig, configured []config.ContainerConfig, fallback output.ErrorEvent) error {
	event := fallback
	if other, err := findStartedAsOtherType(ctx, rt, c); err == nil && other != nil && !configuresType(configured, other.EmulatorType()) {
		// "Sends requests to" rather than "serves": lstk does not check that the image runs both.
		summary := fmt.Sprintf("lstk sends %s requests to %s on port %s, which was started as the %s. Run lstk with the config it was started with, or stop it.",
			c.Type.ShortName(), other.Name, other.BoundPort, other.LabeledType.DisplayName())
		if other.LabeledType == "" {
			// Started outside lstk, or by an lstk that did not label containers: no config to name.
			summary = fmt.Sprintf("lstk sends %s requests to %s on port %s, which lstk did not start as the %s.",
				c.Type.ShortName(), other.Name, other.BoundPort, c.Type.DisplayName())
		}
		event = output.ErrorEvent{
			Title:   fallback.Title,
			Summary: summary,
			Actions: []output.ErrorAction{{Label: "Stop it:", Value: "docker stop " + other.Name}},
			Code:    fallback.Code,
		}
	}
	sink.Emit(event)
	return output.NewSilentError(fmt.Errorf("%s is not running", c.Name()))
}

func configuresType(containers []config.ContainerConfig, t config.EmulatorType) bool {
	for _, c := range containers {
		if c.Type == t {
			return true
		}
	}
	return false
}

// HandleNoRunningContainer emits the standard "not running" error for c
// through sink (naming it and pointing the user at how to start it), then
// returns a silent error for the caller to propagate. Callers that already
// resolved ResolveRunningContainerName to "" should use this instead of
// duplicating the ErrorEvent/Actions boilerplate.
func HandleNoRunningContainer(sink output.Sink, c config.ContainerConfig) error {
	sink.Emit(notRunningEvent(c))
	return output.NewSilentError(fmt.Errorf("%s is not running", c.Name()))
}

// notRunningJSONEvent is the "not running" error of stop and status --json: it carries an
// error code and no start suggestion.
func notRunningJSONEvent(c config.ContainerConfig) output.ErrorEvent {
	return output.ErrorEvent{
		Title: fmt.Sprintf("%s is not running", c.DisplayName()),
		Code:  output.ErrEmulatorNotRunning,
	}
}

func notRunningEvent(c config.ContainerConfig) output.ErrorEvent {
	return output.ErrorEvent{
		Title: fmt.Sprintf("%s is not running", c.DisplayName()),
		Actions: []output.ErrorAction{
			{Label: "Start LocalStack:", Value: "lstk"},
			{Label: "See help:", Value: "lstk -h"},
		},
	}
}
