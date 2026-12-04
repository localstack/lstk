package update

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/localstack/lstk/internal/output"
)

const brewCask = "localstack/tap/lstk"

func updateHomebrew(ctx context.Context, sink output.Sink) error {
	cmd := exec.CommandContext(ctx, "brew", "upgrade", brewCask)
	w := newLogLineWriter(sink, output.LogSourceBrew)
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	w.Flush()
	return err
}

// brewInstalledVersion asks Homebrew which version of the cask it has
// installed. Its output is "lstk <version>". `brew list` takes the bare token:
// given the tap-qualified name it prints nothing and exits 1.
func brewInstalledVersion(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "brew", "list", "--cask", "--versions", "lstk").Output()
	fields := strings.Fields(string(out))
	if err != nil || len(fields) < 2 {
		return "", fmt.Errorf("cannot read the installed version from brew list: %v", err)
	}
	return fields[len(fields)-1], nil
}
