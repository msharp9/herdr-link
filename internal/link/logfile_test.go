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
		if _, err := file.Write([]byte(line)); err != nil {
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

func TestLogStartsAgainWhileWriting(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "herdr-link.log")
	log, err := link.OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	line := []byte(strings.Repeat("x", 1023) + "\n")
	for range link.MaxLogBytes/len(line) + 10 {
		if _, err := log.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	current, err := os.Stat(path)
	if err != nil || current.Size() > link.MaxLogBytes || current.Size() == 0 {
		t.Errorf("the current log is %d bytes: %v", current.Size(), err)
	}
	if old, err := os.Stat(path + ".old"); err != nil || old.Size() > link.MaxLogBytes {
		t.Errorf("the previous log: %v", err)
	}
}

func TestLogKeepsOneOldLog(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "herdr-link.log")
	if err := os.WriteFile(path+".old", []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("y", link.MaxLogBytes+1)
	if err := os.WriteFile(path, []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	log, err := link.OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = log.Close()
	if info, err := os.Stat(path + ".old"); err != nil || info.Size() != int64(len(large)) {
		t.Errorf("the older log wasn't replaced: %v", err)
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

func TestLogThatCantStartAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr-link.log")
	if err := os.MkdirAll(filepath.Join(path+".old", "blocker"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("z", link.MaxLogBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := link.OpenLog(path); err == nil {
		t.Error("a log that couldn't be moved aside was opened")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log, err := link.OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	if _, err := log.Write([]byte("first\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := log.Write([]byte(strings.Repeat("z", link.MaxLogBytes))); err == nil {
		t.Error("a write that needed a new log succeeded although the old one couldn't be moved")
	}
}
