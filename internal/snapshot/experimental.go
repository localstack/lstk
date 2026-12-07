package snapshot

import (
	"fmt"

	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/output"
)

// emitExperimentalWarning warns the user when a snapshot operation targets an
// emulator whose snapshot support is not yet fully tested. AWS and Snowflake
// (DEVX-1480) are fully supported and produce no warning.
func emitExperimentalWarning(containers []config.ContainerConfig, sink output.Sink) {
	for _, c := range containers {
		if c.Type == config.EmulatorAWS || c.Type == config.EmulatorSnowflake {
			continue
		}
		sink.Emit(output.MessageEvent{
			Severity: output.SeverityWarning,
			Text:     fmt.Sprintf("Snapshot support for the %s emulator is experimental and not fully tested.", c.Type.ShortName()),
		})
	}
}
