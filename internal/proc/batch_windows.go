//go:build windows

package proc

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// quoteBatchCmdLine sets the command line of a batch file (.bat, .cmd), which
// Windows runs through cmd.exe. os/exec quotes arguments for programs that parse
// their own command line, but cmd.exe strips the first and last quote of a line
// holding more than two, so a quoted path with spaces (C:\Program Files\...)
// next to a quoted argument broke at the space. One extra pair around the line
// is what cmd.exe strips instead. The line starts with cmd.Path rather than
// Args[0] because cmd.exe finds the batch file from the line's first word.
func quoteBatchCmdLine(cmd *exec.Cmd) {
	ext := strings.ToLower(filepath.Ext(cmd.Path))
	if ext != ".bat" && ext != ".cmd" {
		return
	}
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		return
	}

	words := []string{syscall.EscapeArg(cmd.Path)}
	if len(cmd.Args) > 1 {
		for _, arg := range cmd.Args[1:] {
			words = append(words, syscall.EscapeArg(arg))
		}
	}
	line := strings.Join(words, " ")
	// Without a quote cmd.exe keeps the line as it is, so it needs no extra pair.
	if strings.Contains(line, `"`) {
		line = `"` + line + `"`
	}

	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = line
}
