package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A hosts file entry maps only the bare name, never its subdomains, so the
// note must not claim the bare name failed to resolve. lstk runs in a
// container here so the test controls name resolution.
func TestDNSFallbackNoteWhenOnlyBareNameResolves(t *testing.T) {
	requireDocker(t)
	t.Parallel()
	ctx := testContext(t)

	bin := buildLinuxLstk(t)
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm",
		"--network", "none",
		"--add-host", "localhost.localstack.cloud:127.0.0.1",
		"-e", string(env.DisableEvents)+"=1",
		"-v", bin+":/usr/local/bin/lstk:ro",
		testImage, "sh", "-c",
		"getent hosts localhost.localstack.cloud && lstk setup aws --non-interactive && cat ~/.aws/config",
	).CombinedOutput()
	require.NoError(t, err, string(out))

	assert.NotContains(t, string(out), "Could not resolve localhost.localstack.cloud")
	assert.Contains(t, string(out), "Could not resolve subdomains of localhost.localstack.cloud, falling back to 127.0.0.1.")
	assert.Contains(t, string(out), "endpoint_url = http://127.0.0.1:4566")
}

func buildLinuxLstk(t *testing.T) string {
	t.Helper()
	repoRoot, err := filepath.Abs("../..")
	require.NoError(t, err)
	bin := filepath.Join(t.TempDir(), "lstk")
	build := exec.CommandContext(testContext(t), "go", "build", "-o", bin, ".")
	build.Dir = repoRoot
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	out, err := build.CombinedOutput()
	require.NoError(t, err, "go build failed: %s", string(out))
	return bin
}
