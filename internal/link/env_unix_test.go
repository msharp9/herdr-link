//go:build !windows

package link

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIFindsTailscaleOnPath(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s' '{\"Self\":{\"ID\":\"n1\",\"TailscaleIPs\":[\"100.64.0.1\"]}}'\n"
	if err := os.WriteFile(filepath.Join(dir, "tailscale"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if status, err := (CLI{}).Status(context.Background()); err != nil || status.Self.ID != "n1" {
		t.Errorf("Status = %+v, %v", status, err)
	}
}

func TestCommandsUseTheLoginShell(t *testing.T) {
	t.Setenv("SHELL", "")
	if command := shellCommand("true"); command.Path != "/bin/sh" {
		t.Errorf("without SHELL, ran %s", command.Path)
	}
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "missing-shell"))
	session, err := sshClient(t).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	session.Stderr = &stderr
	if err := session.Run("true"); err == nil || !strings.Contains(stderr.String(), "herdr-link:") {
		t.Errorf("a missing shell: %v, %q", err, stderr.String())
	}
}

func TestUnwritableDirectories(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := checkHostKey(filepath.Join(dir, "known_hosts.json"), Node{ID: "n1"}, newPublicKey(t)); err == nil {
		t.Error("a key was saved in a read-only directory")
	}
	if _, err := loadHostKey(filepath.Join(dir, "host_key")); err == nil {
		t.Error("a host key was saved in a read-only directory")
	}
	if _, err := loadHostKey(filepath.Join(dir, "sub", "host_key")); err == nil {
		t.Error("a host key directory was made in a read-only directory")
	}
}
