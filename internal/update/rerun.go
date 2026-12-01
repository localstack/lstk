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

// Rerun runs the same command again on the newly installed lstk.
// It looks up os.Args[0] on PATH because a Homebrew upgrade moves the binary
// and only the PATH symlink points to the new one. The update check is off so
// the rerun can't offer the same update again.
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
			// The new lstk already printed its error; pass on only its exit code.
			return output.NewSilentError(err)
		}
		return fmt.Errorf("cannot run the updated lstk: %w", err)
	}
	return nil
}
