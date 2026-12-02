package reset

//go:generate mockgen -source=reset.go -destination=mock_state_resetter_test.go -package=reset_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/container"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/runtime"
	"github.com/localstack/lstk/internal/snapshot"
)

// StateResetter clears state in the running LocalStack instance. ResetState
// returns snapshot.ErrSnapshotFeatureUnavailable when the license lacks state reset.
type StateResetter interface {
	ResetState(ctx context.Context, host string) error
}

func Reset(ctx context.Context, rt runtime.Runtime, containers []config.ContainerConfig, resetter StateResetter, host string, force bool, sink output.Sink) (retErr error) {
	if err := rt.IsHealthy(ctx); err != nil {
		rt.EmitUnhealthyError(sink, err)
		return output.NewSilentError(fmt.Errorf("runtime not healthy: %w", err))
	}

	runningContainers, err := container.RunningEmulators(ctx, rt, containers)
	if err != nil {
		return fmt.Errorf("checking emulator status: %w", err)
	}
	if len(runningContainers) == 0 {
		sink.Emit(output.ErrorEvent{
			Title: "LocalStack is not running",
			Actions: []output.ErrorAction{
				{Label: "Start LocalStack:", Value: "lstk"},
				{Label: "See help:", Value: "lstk -h"},
			},
			Code: output.ErrEmulatorNotRunning,
		})
		return output.NewSilentError(fmt.Errorf("LocalStack is not running"))
	}

	if !force {
		responseCh := make(chan output.InputResponse, 1)
		sink.Emit(output.Confirm("Reset emulator state? All resources will be lost", output.DefaultNo, responseCh))

		select {
		case resp := <-responseCh:
			if resp.Cancelled || resp.SelectedKey != output.KeyYes {
				sink.Emit(output.MessageEvent{Severity: output.SeverityNote, Text: "Cancelled"})
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	sink.Emit(output.SpinnerStart("Resetting state..."))
	defer func() {
		sink.Emit(output.SpinnerStop())
		if retErr == nil {
			sink.Emit(output.EmulatorResetEvent{Type: string(runningContainers[0].Type), Name: runningContainers[0].Name()})
		}
	}()

	if err := resetter.ResetState(ctx, host); err != nil {
		if errors.Is(err, snapshot.ErrSnapshotFeatureUnavailable) {
			sink.Emit(output.ErrorEvent{
				Title:   "Reset is not available on your LocalStack plan",
				Summary: "Your plan does not include resetting emulator state.",
				Actions: []output.ErrorAction{
					{Label: "Compare plans:", Value: "https://www.localstack.cloud/pricing"},
				},
				Code: output.ErrLicenseNotCovered,
			})
			return output.NewSilentError(err)
		}
		return fmt.Errorf("reset state: %w", err)
	}
	return nil
}
