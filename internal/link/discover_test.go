package link

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeHerdr struct {
	mu       sync.Mutex
	machines []Machine
	added    map[string]string
	listErr  error
	addErr   error
}

func (f *fakeHerdr) Machines(context.Context) ([]Machine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Machine(nil), f.machines...), f.listErr
}

func (f *fakeHerdr) Add(_ context.Context, name, via string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.addErr != nil {
		return f.addErr
	}
	if f.added == nil {
		f.added = map[string]string{}
	}
	f.added[name] = via
	f.machines = append(f.machines, Machine{Name: name, Target: via, Via: true})
	return nil
}

func peer(name, os string, user int64, online bool, tags ...string) Node {
	return Node{ID: name, DNSName: name + ".example.ts.net.", OS: os, UserID: user, Online: online, Tags: tags,
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.9")}}
}

func tailnetWith(peers ...Node) *fakeTailscale {
	status := Tailnet{Self: Node{ID: "self", UserID: ownUser}, Peer: map[string]Node{}}
	for _, p := range peers {
		status.Peer[p.ID] = p
	}
	return &fakeTailscale{status: status}
}

func discoverer(t *testing.T, tailscale Tailscale, herdr Herdr, answering ...string) (Discoverer, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	return Discoverer{
		Tailscale: tailscale,
		Herdr:     herdr,
		Link:      "/home/me/.local/bin/herdr-link",
		Port:      DefaultPort,
		StatePath: filepath.Join(t.TempDir(), "discovered.json"),
		Log:       log.New(&logs, "", 0),
		Probe: func(_ context.Context, name string) error {
			for _, a := range answering {
				if a == name {
					return nil
				}
			}
			return errors.New("no link there")
		},
	}, &logs
}

func TestDiscoveryAddsOnlyOwnComputersThatAnswer(t *testing.T) {
	t.Parallel()
	tailscale := tailnetWith(
		peer("pc", "windows", ownUser, true),
		peer("laptop", "macOS", ownUser, true),
		peer("old", "macOS", ownUser, false),
		peer("phone", "android", ownUser, true),
		peer("ipad", "iOS", ownUser, true),
		peer("friend", "linux", otherUser, true),
		peer("server", "linux", ownUser, true, "tag:homelab"),
		peer("silent", "linux", ownUser, true),
	)
	herdr := &fakeHerdr{}
	d, logs := discoverer(t, tailscale, herdr, "pc", "laptop", "old", "phone", "ipad", "friend", "server")
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 2 || herdr.added["pc"] == "" || herdr.added["laptop"] == "" {
		t.Errorf("added %v, want pc and laptop", herdr.added)
	}
	if want := `"/home/me/.local/bin/herdr-link" dial pc`; herdr.added["pc"] != want {
		t.Errorf("via = %q, want %q", herdr.added["pc"], want)
	}
	if !strings.Contains(logs.String(), "added pc to herdr") {
		t.Errorf("logs:\n%s", logs)
	}
}

func TestDiscoveryLeavesKnownAndRemovedMachinesAlone(t *testing.T) {
	t.Parallel()
	tailscale := tailnetWith(peer("pc", "windows", ownUser, true), peer("mac", "macOS", ownUser, true), peer("box", "linux", ownUser, true))
	herdr := &fakeHerdr{machines: []Machine{
		{Name: "PC", Target: "pc"},
		{Name: "my-mac", Target: `"/x/herdr-link" dial mac`, Via: true},
	}}
	d, _ := discoverer(t, tailscale, herdr, "pc", "mac", "box")
	if err := saveNames(d.StatePath, map[string]bool{"box": true}); err != nil {
		t.Fatal(err)
	}
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 0 {
		t.Errorf("added %v; a machine already known, or removed after being added, must stay as it is", herdr.added)
	}
}

func TestDiscoveryAddsOnceAndRemembers(t *testing.T) {
	t.Parallel()
	tailscale := tailnetWith(peer("pc", "windows", ownUser, true))
	herdr := &fakeHerdr{}
	d, _ := discoverer(t, tailscale, herdr, "pc")
	d.Port = 2300
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := `"/home/me/.local/bin/herdr-link" dial --port 2300 pc`; herdr.added["pc"] != want {
		t.Errorf("via = %q, want %q", herdr.added["pc"], want)
	}
	herdr.machines = nil
	herdr.added = nil
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 0 {
		t.Error("a computer removed from herdr after discovery added it was added again")
	}
}

func TestDiscoveryProblems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	down := tailnetWith()
	down.statusErr = errors.New("tailscale stopped")
	if d, _ := discoverer(t, down, &fakeHerdr{}); d.Once(ctx) == nil {
		t.Error("discovery ran without Tailscale")
	}
	if d, _ := discoverer(t, tailnetWith(), &fakeHerdr{listErr: errors.New("no core")}); d.Once(ctx) == nil {
		t.Error("discovery ran without herdr-core")
	}
	d, logs := discoverer(t, tailnetWith(peer("pc", "windows", ownUser, true)), &fakeHerdr{addErr: errors.New("refused")}, "pc")
	if err := d.Once(ctx); err != nil || !strings.Contains(logs.String(), "refused") {
		t.Errorf("a failed add: %v; logs:\n%s", err, logs)
	}
	if names, err := loadNames(d.StatePath); err != nil || names["pc"] {
		t.Errorf("a failed add was remembered: %v %v", names, err)
	}
	corrupt, _ := discoverer(t, tailnetWith(), &fakeHerdr{})
	if err := os.WriteFile(corrupt.StatePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if corrupt.Once(ctx) == nil {
		t.Error("a corrupt state file was ignored")
	}
	unwritable, _ := discoverer(t, tailnetWith(peer("pc", "windows", ownUser, true)), &fakeHerdr{}, "pc")
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unwritable.StatePath = filepath.Join(blocker, "discovered.json")
	if unwritable.Once(ctx) == nil {
		t.Error("an add that couldn't be remembered was not reported")
	}
	if _, err := loadNames(t.TempDir()); err == nil {
		t.Error("a directory was read as the state file")
	}
}

func TestDiscoveryRunsUntilStopped(t *testing.T) {
	t.Parallel()
	down := tailnetWith()
	down.statusErr = errors.New("tailscale stopped")
	var logs safeBuffer
	d, _ := discoverer(t, down, &fakeHerdr{})
	d.Log = log.New(&logs, "", 0)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		d.Run(ctx, time.Millisecond)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(logs.String(), "tailscale stopped") < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if strings.Count(logs.String(), "tailscale stopped") < 2 {
		t.Errorf("discovery didn't repeat; logs:\n%s", logs.String())
	}
}

func TestFindHerdrCore(t *testing.T) {
	t.Parallel()
	found := func(want string) func(string) (string, error) {
		return func(name string) (string, error) {
			if name == want {
				return "/usr/local/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}
	only := func(want string) func(string) bool { return func(path string) bool { return path == want } }
	tests := []struct {
		name     string
		goos     string
		lookPath func(string) (string, error)
		exists   func(string) bool
		want     string
	}{
		{"herdr-core on PATH", "darwin", found("herdr-core"), only(""), "/usr/local/bin/herdr-core"},
		{"hc on PATH", "linux", found("hc"), only(""), "/usr/local/bin/hc"},
		{"installed in the home", "darwin", found(""), only(filepath.Join("/home/me", ".local", "bin", "herdr-core")), filepath.Join("/home/me", ".local", "bin", "herdr-core")},
		{"installed on Windows", "windows", found(""), only(filepath.Join(`C:\Users\me\AppData\Local`, "Programs", "herdr-core", "herdr-core.exe")), filepath.Join(`C:\Users\me\AppData\Local`, "Programs", "herdr-core", "herdr-core.exe")},
		{"nowhere", "darwin", found(""), only(""), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := FindHerdrCore(tt.goos, "/home/me", `C:\Users\me\AppData\Local`, tt.lookPath, tt.exists)
			if got != tt.want || (err == nil) != (tt.want != "") {
				t.Errorf("FindHerdrCore = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
