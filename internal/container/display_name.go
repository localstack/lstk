package container

import (
	"context"
	"slices"

	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/runtime"
)

// envFusionRuntime is set by Fusion images, which run several emulator types in one container.
const envFusionRuntime = "RUNTIME_COMPONENTS=fusion"

// runningDisplayName names the running container in human-readable output. It reads the
// container's env, not its image's: a tag can have moved to a different build since the
// container started. Naming is cosmetic, so an unreadable env falls back to t's own name.
func runningDisplayName(ctx context.Context, rt runtime.Runtime, containerName string, t config.EmulatorType) string {
	env, err := rt.ContainerEnv(ctx, containerName)
	if err == nil && slices.Contains(env, envFusionRuntime) {
		return config.FusionDisplayName
	}
	return t.DisplayName()
}
