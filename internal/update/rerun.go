package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/localstack/lstk/internal/env"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/proc"
)

// Rerun runs lstk's command line again on the lstk now installed, so a start
// that applied an update carries on with the new version (DEVX-1467).
//
// The path is os.Args[0] resolved the way the shell found it: a Homebrew
// upgrade installs into a new versioned directory and repoints the symlink on
// PATH, so the resolved path of the running executable is still the old one.
//
// The rerun skips the update check, or a channel that lags GitHub (a tap or
// registry not bumped yet) would offer the same update again on every run.
func Rerun(ctx context.Context) error {
	exe, err := exec.LookPath(os.Args[0])
	if err != nil {
		if exe, err = os.Executable(); err != nil {
			return fmt.Errorf("cannot find the updated lstk: %w", err)
		}
	}
	cmd := exec.CommandContext(ctx, exe, os.Args[1:]...)
	cmd.Env = append(os.Environ(), env.CheckForUpdateOnStartupVar+"=false")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Not proc.MarkUserToolExit: the rerun is lstk itself.
	if err := proc.Run(cmd); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// The new lstk already reported its failure; only its exit code is left to pass on.
			return output.NewSilentError(err)
		}
		return fmt.Errorf("cannot run the updated lstk: %w", err)
	}
	return nil
}
