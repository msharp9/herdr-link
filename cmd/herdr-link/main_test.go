package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msharp9/herdr-link/internal/link"
)

type stubTailscale struct {
	status link.Tailnet
	err    error
}

func (s stubTailscale) Status(context.Context) (link.Tailnet, error) { return s.status, s.err }

func (s stubTailscale) Whois(context.Context, string) (link.Caller, error) {
	return link.Caller{}, errors.New("not used")
}

func testEnvironment(t *testing.T, port string, tailscale link.Tailscale) environment {
	t.Helper()
	dir := t.TempDir()
	return environment{
		portSetting: port,
		configDir:   func() (string, error) { return dir, nil },
		tailscale:   tailscale,
		herdr:       func() (link.Herdr, error) { return nil, errors.New("no herdr-core here") },
		executable:  func() (string, error) { return "/x/herdr-link", nil },
		stdin:       strings.NewReader(""),
		stdout:      io.Discard,
		stderr:      io.Discard,
	}
}

func TestUsage(t *testing.T) {
	t.Parallel()
	tests := [][]string{nil, {"serve", "extra"}, {"dial", "pc"}, {"other"}, {"serve", "--nope"}, {"serve", "--wsl", "Ubuntu"}, {"dial", "--log", "x", "pc", "true"}, {"dial", "--no-discover", "pc", "true"}}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if _, err := run(context.Background(), args, testEnvironment(t, "", nil)); !errors.Is(err, errUsage) {
				t.Errorf("%v: %v, want usage", args, err)
			}
		})
	}
}

func TestInvalidWSLDistribution(t *testing.T) {
	t.Parallel()
	for _, distro := range []string{"", "--exec", "Ubuntu & whoami", "Ubuntu%PATH%", "Ubuntu Test"} {
		t.Run(distro, func(t *testing.T) {
			t.Parallel()
			args := []string{"dial", "--wsl=" + distro, "pc", "pwd"}
			env := testEnvironment(t, "", nil)
			var stderr strings.Builder
			env.stderr = &stderr
			_, err := run(context.Background(), args, env)
			if !errors.Is(err, errUsage) || !strings.Contains(stderr.String(), "invalid WSL distribution") {
				t.Fatalf("run(%q) = %v, stderr = %q, want invalid distribution", args, err, stderr.String())
			}
		})
	}
}

func TestWSLCommand(t *testing.T) {
	t.Parallel()
	line := "printf '%s\\n' 'one & two' \"$HOME\"\n"
	want := `wsl.exe -d Ubuntu-24.04 --cd ~ -e /bin/sh -c "line=$(echo cHJpbnRmICclc1xuJyAnb25lICYgdHdvJyAiJEhPTUUiCg== | base64 -d && echo .) || exit; exec /bin/sh -c \"${line%.}\""`
	if got := link.WSLCommand("Ubuntu-24.04", line); got != want {
		t.Errorf("wslCommand = %q, want %q", got, want)
	}
}

func TestPortSettings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		args    []string
		setting string
	}{
		{"flag over environment", []string{"dial", "--port", "22", "pc", "true"}, "2300"},
		{"environment", []string{"serve"}, "22"},
		{"not a number", []string{"serve", "--port", "ssh"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := run(context.Background(), tt.args, testEnvironment(t, tt.setting, nil))
			if err == nil || errors.Is(err, errUsage) {
				t.Errorf("%v with %q: %v, want a port error", tt.args, tt.setting, err)
			}
		})
	}
}

func TestNoConfigDirectory(t *testing.T) {
	t.Parallel()
	env := testEnvironment(t, "", nil)
	env.configDir = func() (string, error) { return "", errors.New("no home") }
	if _, err := run(context.Background(), []string{"serve"}, env); err == nil {
		t.Error("serve started without a configuration directory")
	}
}

func TestCommandsReachTailscale(t *testing.T) {
	t.Parallel()
	down := stubTailscale{err: errors.New("tailscale stopped")}
	for _, args := range [][]string{{"serve"}, {"dial", "pc", "true"}, {"dial", "--wsl", "Ubuntu", "pc", "true"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if _, err := run(context.Background(), args, testEnvironment(t, "", down)); err == nil || !strings.Contains(err.Error(), "tailscale stopped") {
				t.Errorf("%v: %v", args, err)
			}
		})
	}
}

func TestServeStopsWithContext(t *testing.T) {
	t.Parallel()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
	_ = free.Close()
	up := stubTailscale{status: link.Tailnet{Self: link.Node{TailscaleIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := run(ctx, []string{"serve", "--port", port}, testEnvironment(t, "", up)); !errors.Is(err, context.Canceled) {
		t.Errorf("serve = %v, want it to stop with its context", err)
	}
}

func TestExecuteReportsErrors(t *testing.T) {
	t.Parallel()
	var stderr strings.Builder
	if status := execute(nil, &stderr); status != 1 || !strings.Contains(stderr.String(), "usage") {
		t.Errorf("execute = %d, %q", status, stderr.String())
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	env := testEnvironment(t, "", nil)
	var stdout strings.Builder
	env.stdout = &stdout
	if status, err := run(context.Background(), []string{"version"}, env); err != nil || status != 0 || stdout.String() != version+"\n" {
		t.Errorf("version = %d, %v, %q", status, err, stdout.String())
	}
}

func TestServeLogsToFile(t *testing.T) {
	t.Parallel()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
	_ = free.Close()
	up := stubTailscale{status: link.Tailnet{Self: link.Node{TailscaleIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := filepath.Join(t.TempDir(), "logs", "herdr-link.log")
	if _, err := run(ctx, []string{"serve", "--port", port, "--log", path}, testEnvironment(t, "", up)); !errors.Is(err, context.Canceled) {
		t.Fatalf("serve = %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !strings.Contains(string(got), "listening on 127.0.0.1:"+port) {
		t.Errorf("log = %q, %v", got, err)
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(ctx, []string{"serve", "--log", filepath.Join(blocked, "x.log")}, testEnvironment(t, "", up)); err == nil {
		t.Error("serve started with a log it couldn't open")
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = free.Close() }()
	return strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
}

func TestServeStartsDiscovery(t *testing.T) {
	t.Parallel()
	up := stubTailscale{status: link.Tailnet{Self: link.Node{TailscaleIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name string
		env  func(environment) environment
		args []string
		want string
	}{
		{"without herdr-core", func(e environment) environment { return e }, nil, "discovery off: no herdr-core here"},
		{"without its own path", func(e environment) environment {
			e.herdr = func() (link.Herdr, error) { return nil, nil }
			e.executable = func() (string, error) { return "", errors.New("no path") }
			return e
		}, nil, "discovery off: no path"},
		{"turned off", func(e environment) environment { return e }, []string{"--no-discover"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "serve.log")
			args := append([]string{"serve", "--port", freePort(t), "--log", path}, tt.args...)
			if _, err := run(ctx, args, tt.env(testEnvironment(t, "", up))); !errors.Is(err, context.Canceled) {
				t.Fatalf("serve = %v", err)
			}
			logged, _ := os.ReadFile(path)
			if (tt.want == "") != !strings.Contains(string(logged), "discovery off") || !strings.Contains(string(logged), tt.want) {
				t.Errorf("log:\n%s", logged)
			}
		})
	}
}

func TestDiscoveryProbesThroughTheLink(t *testing.T) {
	t.Parallel()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
	_ = free.Close()
	herdr := &recordingHerdr{}
	up := stubTailscale{status: link.Tailnet{
		Self: link.Node{UserID: 1, TailscaleIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}},
		Peer: map[string]link.Node{"pc": {ID: "pc", DNSName: "pc.example.ts.net.", OS: "windows", UserID: 1, Online: true,
			TailscaleIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}},
	}}
	env := testEnvironment(t, "", up)
	env.herdr = func() (link.Herdr, error) { return herdr, nil }
	env.discoverIn = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := filepath.Join(t.TempDir(), "serve.log")
	done := make(chan struct{})
	go func() {
		_, _ = run(ctx, []string{"serve", "--port", port, "--log", path}, env)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if logged, _ := os.ReadFile(path); strings.Contains(string(logged), "refused") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	logged, _ := os.ReadFile(path)
	if herdr.listed() == 0 || !strings.Contains(string(logged), "the caller is this computer itself") {
		t.Errorf("discovery didn't probe through the link; log:\n%s", logged)
	}
	if herdr.addedAny() {
		t.Error("a computer whose link refuses this caller was added")
	}
}

type recordingHerdr struct {
	mu    sync.Mutex
	lists int
	adds  int
}

func (r *recordingHerdr) Machines(context.Context) ([]link.Machine, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lists++
	return nil, nil
}

func (r *recordingHerdr) Add(context.Context, string, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adds++
	return nil
}

func (r *recordingHerdr) listed() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists
}

func (r *recordingHerdr) addedAny() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.adds > 0
}
