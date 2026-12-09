package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"

	"github.com/localstack/lstk/internal/output"
)

const npmPackage = "@localstack/lstk"

// npmRegistryEndpointEnv is an undocumented, test-only override for the npm
// registry, same pattern as githubAPIEndpointEnv.
const npmRegistryEndpointEnv = "LSTK_UPDATE_NPM_REGISTRY_ENDPOINT"

func updateNPM(ctx context.Context, sink output.Sink) error {
	cmd := exec.CommandContext(ctx, "npm", "install", "-g", npmPackage+"@latest")
	w := newLogLineWriter(sink, output.LogSourceNPM)
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	w.Flush()
	return err
}

// fetchNPMLatestVersion reads the version npm's `latest` dist-tag resolves to.
// An npm install must ask npm, not GitHub: the release job publishes to npm
// after the GitHub release, so GitHub can announce a version npm does not
// serve yet (DEVX-1329). The wrapper package is published after the platform
// packages, so once it shows a version the whole set is installable.
func fetchNPMLatestVersion(ctx context.Context, _ string) (string, error) {
	base := "https://registry.npmjs.org"
	if v := os.Getenv(npmRegistryEndpointEnv); v != "" {
		base = v
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+npmPackage+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("npm registry returned %s", resp.Status)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&pkg); err != nil {
		return "", err
	}
	if pkg.Version == "" {
		return "", fmt.Errorf("npm registry returned no version for %s", npmPackage)
	}
	return pkg.Version, nil
}

// npmInstalledVersion asks npm which version of lstk it has installed
// globally. `npm ls` exits non-zero on unrelated problems in the global tree
// (extraneous or invalid packages) while still printing valid JSON, so the
// output decides, not the exit code.
func npmInstalledVersion(ctx context.Context) (string, error) {
	out, runErr := exec.CommandContext(ctx, "npm", "ls", "-g", npmPackage, "--depth=0", "--json").Output()
	var tree struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if err := json.Unmarshal(out, &tree); err != nil || tree.Dependencies[npmPackage].Version == "" {
		return "", fmt.Errorf("cannot read the installed version from npm ls: %v", runErr)
	}
	return tree.Dependencies[npmPackage].Version, nil
}
