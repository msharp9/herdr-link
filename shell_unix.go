//go:build !windows

package main

import (
	"os"
	"os/exec"
)

func shellCommand(line string) *exec.Cmd {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return exec.Command(shell, "-c", line)
}
