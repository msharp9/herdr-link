package link

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseWSLDistros(t *testing.T) {
	t.Parallel()
	list := "Ubuntu\r\n\r\nUbuntu-24.04\r\nunsafe & name\r\n-flag\r\n"
	data := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(list)) {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	want := []string{"Ubuntu", "Ubuntu-24.04"}
	for _, input := range [][]byte{[]byte(list), data, data[2:]} {
		if got := parseWSLDistros(input); !slices.Equal(got, want) {
			t.Errorf("parseWSLDistros = %v, want %v", got, want)
		}
	}
}

func TestLocalWSLQueries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var args []string
	wsl := WSL{local: func(_ context.Context, input ...string) ([]byte, error) {
		args = input
		if input[0] == "--list" {
			return []byte("Ubuntu\r\n"), nil
		}
		return []byte("ready"), nil
	}}
	distros, err := wsl.List(ctx, "")
	if err != nil || !slices.Equal(distros, []string{"Ubuntu"}) ||
		!slices.Equal(args, []string{"--list", "--running", "--quiet"}) {
		t.Fatalf("List = %v, %v, args %v", distros, err, args)
	}
	if !wsl.HasCore(ctx, "", "Ubuntu") || !slices.Equal(args[:7], []string{"-d", "Ubuntu", "--cd", "~", "-e", "/bin/sh", "-c"}) {
		t.Fatalf("HasCore command = %v", args)
	}
	if wsl.HasCore(ctx, "", "Ubuntu & whoami") {
		t.Error("invalid distro passed the check")
	}

	for _, absent := range []error{&exec.ExitError{}, exec.ErrNotFound} {
		wsl.local = func(context.Context, ...string) ([]byte, error) { return nil, absent }
		if distros, err := wsl.List(ctx, ""); len(distros) != 0 || err != nil {
			t.Errorf("no local WSL = %v, %v", distros, err)
		}
		if wsl.HasCore(ctx, "", "Ubuntu") {
			t.Error("reported a core while WSL was unavailable")
		}
	}
	wsl.local = func(context.Context, ...string) ([]byte, error) { return nil, context.DeadlineExceeded }
	if _, err := wsl.List(ctx, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("List error = %v, want deadline", err)
	}
}

func TestRemoteWSLQueriesUseTheLink(t *testing.T) {
	t.Parallel()
	server := startServer(t, serverTailscale(), io.Discard)
	wsl := WSL{Client: Client{Tailscale: clientTailscale("pc"), ConfigDir: filepath.Join(t.TempDir(), "client"), Port: server.port}}
	ctx := context.Background()
	got, err := wsl.run(ctx, "pc", "echo Ubuntu")
	if err != nil || strings.TrimSpace(string(got)) != "Ubuntu" {
		t.Fatalf("remote output = %q, %v", got, err)
	}
	if got, err := wsl.run(ctx, "pc", "exit 1"); len(got) != 0 || err != nil {
		t.Errorf("remote nonzero status = %q, %v", got, err)
	}
	if _, err := wsl.List(ctx, "unknown"); err == nil {
		t.Error("a missing peer was accepted")
	}
}
