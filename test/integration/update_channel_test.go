package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// npmRegistryServer serves the npm registry's dist-tag endpoint for
// @localstack/lstk, which is where an npm install gets its version from.
func npmRegistryServer(t *testing.T, version string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/@localstack/lstk/latest" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": version})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func npmLayout() string {
	return "node_modules/@localstack/" + npmPlatformPackage()
}

// channelEnv points the updater's GitHub endpoints at github, its npm
// registry at registry (when set), and puts fakeDir first on PATH.
func channelEnv(t *testing.T, github, registry *httptest.Server, fakeDir string) []string {
	t.Helper()
	e := append(testEnvWithHome(t.TempDir(), ""),
		string(env.UpdateGitHubAPIEndpoint)+"="+github.URL,
		string(env.UpdateGitHubDownloadEndpoint)+"="+github.URL,
		unreachableDockerHost,
	)
	if registry != nil {
		e = append(e, string(env.UpdateNPMRegistryEndpoint)+"="+registry.URL)
	}
	if fakeDir != "" {
		e = append(e, "PATH="+fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return e
}

// GitHub has the release before npm does (DEVX-1329): an npm install must not
// be offered a version npm cannot install yet.
func TestUpdateCheckOnNPMInstallFollowsNPMRegistry(t *testing.T) {
	t.Parallel()

	github := mockGitHubReleaseServer(t, "v9.9.9", nil)
	bin := buildStampedLstk(t, npmLayout(), "0.0.1")
	configFile := writeConfigWithCLI(t, `check_for_update_on_startup = true`)

	t.Run("not yet on npm", func(t *testing.T) {
		t.Parallel()
		stdout, stderr, _ := runBinary(t, t.TempDir(), channelEnv(t, github, npmRegistryServer(t, "0.0.1"), ""), bin,
			"--config", configFile, "start", "--non-interactive")
		assert.NotContains(t, stdout+stderr, "Update available")
	})

	t.Run("published on npm", func(t *testing.T) {
		t.Parallel()
		stdout, stderr, _ := runBinary(t, t.TempDir(), channelEnv(t, github, npmRegistryServer(t, "9.9.9"), ""), bin,
			"--config", configFile, "start", "--non-interactive")
		assert.Contains(t, stdout+stderr, "Update available: 0.0.1 → 9.9.9")
	})
}

func TestUpdateOnNPMInstallDoesNotRunNPMBeforeVersionIsPublished(t *testing.T) {
	t.Parallel()

	record := filepath.Join(t.TempDir(), "npm.txt")
	fakeDir := writeFakeTool(t, "npm", fakeToolConfig{RecordFile: record, RecordContent: "{args}"})
	github := mockGitHubReleaseServer(t, "v9.9.9", nil)
	bin := buildStampedLstk(t, npmLayout(), "0.0.1")

	stdout, stderr, err := runBinary(t, t.TempDir(), channelEnv(t, github, npmRegistryServer(t, "0.0.1"), fakeDir), bin, "update")

	require.NoError(t, err, "stdout: %s\nstderr: %s", stdout, stderr)
	assert.Contains(t, stdout, "Already up to date (0.0.1)")
	assert.NoFileExists(t, record, "npm must not run when the registry has nothing newer")
}

// The package manager can exit 0 without installing the new version (a stale
// registry mirror, a tap not updated yet). lstk must not report success then.
func TestUpdateFailsWhenPackageManagerInstalledAnOldVersion(t *testing.T) {
	t.Parallel()

	t.Run("npm", func(t *testing.T) {
		t.Parallel()
		fakeDir := writeFakeTool(t, "npm", fakeToolConfig{Cases: []fakeToolCase{{
			Args:   []string{"ls"},
			Stdout: []string{`{"dependencies":{"@localstack/lstk":{"version":"0.0.1"}}}`},
		}}})
		github := mockGitHubReleaseServer(t, "v9.9.9", nil)
		bin := buildStampedLstk(t, npmLayout(), "0.0.1")

		stdout, stderr, err := runBinary(t, t.TempDir(), channelEnv(t, github, npmRegistryServer(t, "9.9.9"), fakeDir), bin, "update")

		requireExitCode(t, 1, err)
		combined := stdout + stderr
		assert.Contains(t, combined, "npm installed 0.0.1, not 9.9.9")
		assert.NotContains(t, combined, "Updated to")
	})

	t.Run("homebrew", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("Homebrew does not exist on Windows")
		}
		fakeDir := writeFakeTool(t, "brew", fakeToolConfig{Cases: []fakeToolCase{{
			Args:   []string{"list"},
			Stdout: []string{"lstk 0.0.1"},
		}}})
		github := mockGitHubReleaseServer(t, "v9.9.9", nil)
		bin := buildStampedLstk(t, "Caskroom/lstk/0.0.1", "0.0.1")

		stdout, stderr, err := runBinary(t, t.TempDir(), channelEnv(t, github, nil, fakeDir), bin, "update")

		requireExitCode(t, 1, err)
		combined := stdout + stderr
		assert.Contains(t, combined, "Homebrew installed 0.0.1, not 9.9.9")
		assert.NotContains(t, combined, "Updated to")
	})
}
