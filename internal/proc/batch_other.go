//go:build !windows

package proc

import "os/exec"

// quoteBatchCmdLine is a no-op: only Windows runs batch files through cmd.exe.
func quoteBatchCmdLine(*exec.Cmd) {}
