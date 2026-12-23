//go:build !windows

package link

import (
	"log"
	"os"
	"os/exec"
	"syscall"
)

func shellCommand(line string) *exec.Cmd {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	command := exec.Command(shell, "-c", line)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return command
}

type processTree struct{ group int }

func contain(command *exec.Cmd, _ *log.Logger) processTree {
	return processTree{group: command.Process.Pid}
}

func (tree processTree) kill() { _ = syscall.Kill(-tree.group, syscall.SIGKILL) }

func (processTree) close() {}
