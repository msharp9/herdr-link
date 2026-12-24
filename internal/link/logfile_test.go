package link_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msharp9/herdr-link/internal/link"
)

func TestOpenLogAppends(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "logs", "herdr-link.log")
	for _, line := range []string{"first\n", "second\n"} {
		file, err := link.OpenLog(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteString(line); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "first\nsecond\n" {
		t.Errorf("log = %q, %v", got, err)
	}
}

func TestOpenLogStartsAgainWhenLarge(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "herdr-link.log")
	large := strings.Repeat("x", link.MaxLogBytes+1)
	if err := os.WriteFile(path, []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := link.OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Errorf("the new log isn't empty: %v", err)
	}
	if info, err := os.Stat(path + ".old"); err != nil || info.Size() != int64(len(large)) {
		t.Errorf("the previous log wasn't kept: %v", err)
	}
}

func TestOpenLogProblems(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := link.OpenLog(filepath.Join(file, "herdr-link.log")); err == nil {
		t.Error("a log was opened under a file")
	}
	if _, err := link.OpenLog(dir); err == nil {
		t.Error("a directory was opened as a log")
	}
}
