package main

import (
	"os/exec"
	"syscall"
)

// Like Windows' OpenSSH, cmd.exe gets the line verbatim: Go's own argument quoting would break it.
func shellCommand(line string) *exec.Cmd {
	command := exec.Command("cmd.exe")
	command.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + line + `"`, HideWindow: true}
	return command
}
