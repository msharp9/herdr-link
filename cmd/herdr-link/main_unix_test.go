//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/msharp9/herdr-link/internal/link"
)

func TestInstalledHerdrFindsHerdrCore(t *testing.T) {
	dir := t.TempDir()
	core := filepath.Join(dir, "herdr-core")
	if err := os.WriteFile(core, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	herdr, err := installedHerdr()
	if err != nil || herdr.(link.HerdrCLI).Program != core {
		t.Errorf("installedHerdr = %+v, %v; want %s", herdr, err, core)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if _, err := installedHerdr(); err == nil {
		t.Error("herdr-core was found where there is none")
	}
}
