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

type probes struct {
	mu        sync.Mutex
	answering map[string]bool
	asked     []string
}

func (p *probes) probe(_ context.Context, name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, name)
	if p.answering[name] {
		return nil
	}
	return errors.New("no link there")
}

func (p *probes) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, asked := range p.asked {
		if asked == name {
			n++
		}
	}
	return n
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func discoverer(t *testing.T, tailscale Tailscale, herdr Herdr, answering ...string) (*Discoverer, *probes, *clock, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	p := &probes{answering: map[string]bool{}}
	for _, name := range answering {
		p.answering[name] = true
	}
	c := &clock{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	return &Discoverer{
		Tailscale: tailscale,
		Herdr:     herdr,
		Link:      "/home/me/.local/bin/herdr-link",
		GOOS:      "darwin",
		Port:      DefaultPort,
		StatePath: filepath.Join(t.TempDir(), "discovered.json"),
		Log:       log.New(&logs, "", 0),
		Probe:     p.probe,
		Now:       c.Now,
	}, p, c, &logs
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
	d, p, _, logs := discoverer(t, tailscale, herdr, "pc", "laptop", "old", "phone", "ipad", "friend", "server")
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 2 || herdr.added["pc"] == "" || herdr.added["laptop"] == "" {
		t.Errorf("added %v, want pc and laptop", herdr.added)
	}
	if want := `'/home/me/.local/bin/herdr-link' dial pc`; herdr.added["pc"] != want {
		t.Errorf("via = %q, want %q", herdr.added["pc"], want)
	}
	for _, skipped := range []string{"old", "phone", "ipad", "friend", "server"} {
		if p.count(skipped) != 0 {
			t.Errorf("%s was probed", skipped)
		}
	}
	if !strings.Contains(logs.String(), "added pc to herdr") {
		t.Errorf("logs:\n%s", logs)
	}
}

func TestDiscoveryLeavesKnownAndRemovedMachinesAlone(t *testing.T) {
	t.Parallel()
	tailscale := tailnetWith(
		peer("pc", "windows", ownUser, true),
		peer("mac", "macOS", ownUser, true),
		peer("box", "linux", ownUser, true),
		peer("full", "linux", ownUser, true),
		peer("byhost", "linux", ownUser, true),
	)
	herdr := &fakeHerdr{machines: []Machine{
		{Name: "PC", Target: "pc"},
		{Name: "my-mac", Target: `"/x/herdr-link" dial MAC`, Via: true},
		{Name: "other", Target: "'/x/herdr-link' dial full.example.ts.net", Via: true},
		{Name: "renamed", Target: "me@10.0.0.5", Host: "byhost"},
	}}
	d, p, _, _ := discoverer(t, tailscale, herdr, "pc", "mac", "box", "full", "byhost")
	if err := saveNames(d.StatePath, map[string]bool{"box": true}); err != nil {
		t.Fatal(err)
	}
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 0 || len(p.asked) != 0 {
		t.Errorf("added %v, probed %v; a known or removed machine must be left alone", herdr.added, p.asked)
	}
	herdr.machines = nil
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 0 {
		t.Errorf("machines known before discovery came back after being removed: %v", herdr.added)
	}
}

func TestDiscoveryAddsOnceAndRemembers(t *testing.T) {
	t.Parallel()
	tailscale := tailnetWith(peer("pc", "windows", ownUser, true))
	herdr := &fakeHerdr{}
	d, _, _, _ := discoverer(t, tailscale, herdr, "pc")
	d.Port = 2300
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := `'/home/me/.local/bin/herdr-link' dial --port 2300 pc`; herdr.added["pc"] != want {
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

func TestDiscoveryQuotesTheLinkPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		goos, link, want string
	}{
		{"darwin", "/Users/o'brien/$HOME/`x`/herdr-link", `'/Users/o'\''brien/$HOME/` + "`x`" + `/herdr-link' dial pc`},
		{"windows", `C:\Users\Jörg Müller\herdr-link.exe`, `"C:\Users\Jörg Müller\herdr-link.exe" dial pc`},
	}
	for _, tt := range tests {
		d := &Discoverer{Link: tt.link, GOOS: tt.goos, Port: DefaultPort}
		if got := d.via("pc"); got != tt.want {
			t.Errorf("%s: via = %q, want %q", tt.goos, got, tt.want)
		}
	}
}

func TestDiscoverySkipsNamesHerdrRejects(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 33)
	tailscale := tailnetWith(peer("t7", "linux", ownUser, true), peer(long, "linux", ownUser, true), peer("ok_name-2", "linux", ownUser, true))
	herdr := &fakeHerdr{}
	d, p, _, logs := discoverer(t, tailscale, herdr, "t7", long, "ok_name-2")
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.count("t7") != 0 || p.count(long) != 0 || herdr.added["ok_name-2"] == "" {
		t.Errorf("probed %v, added %v", p.asked, herdr.added)
	}
	if strings.Count(logs.String(), "isn't a name herdr accepts") != 2 {
		t.Errorf("logs:\n%s", logs)
	}
}

func TestDiscoveryBacksOff(t *testing.T) {
	t.Parallel()
	tailscale := tailnetWith(peer("silent", "linux", ownUser, true), peer("pc", "windows", ownUser, true))
	herdr := &fakeHerdr{addErr: errors.New("hc_missing")}
	d, p, c, logs := discoverer(t, tailscale, herdr, "pc")
	ctx := context.Background()
	for range 3 {
		if err := d.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if p.count("silent") != 1 || p.count("pc") != 1 {
		t.Errorf("probed %v within the first wait", p.asked)
	}
	c.now = c.now.Add(firstRetry)
	_ = d.Once(ctx)
	c.now = c.now.Add(firstRetry)
	_ = d.Once(ctx)
	if p.count("silent") != 2 {
		t.Errorf("silent probed %d times; the second wait should be twice the first", p.count("silent"))
	}
	if strings.Count(logs.String(), "hc_missing") != 1 {
		t.Errorf("the same error was logged more than once:\n%s", logs)
	}
	c.now = c.now.Add(100 * time.Hour)
	herdr.addErr = nil
	_ = d.Once(ctx)
	if herdr.added["pc"] == "" {
		t.Error("pc wasn't added once herdr stopped refusing")
	}
	for range 10 {
		d.failed("silent", nil)
	}
	if wait := d.retries["silent"].wait; wait != lastRetry {
		t.Errorf("the wait grew to %v, past %v", wait, lastRetry)
	}
}

func TestDiscoveryProblems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	down := tailnetWith()
	down.statusErr = errors.New("tailscale stopped")
	if d, _, _, _ := discoverer(t, down, &fakeHerdr{}); d.Once(ctx) == nil {
		t.Error("discovery ran without Tailscale")
	}
	if d, _, _, _ := discoverer(t, tailnetWith(), &fakeHerdr{listErr: errors.New("no core")}); d.Once(ctx) == nil {
		t.Error("discovery ran without herdr-core")
	}
	d, _, _, _ := discoverer(t, tailnetWith(peer("pc", "windows", ownUser, true)), &fakeHerdr{addErr: errors.New("refused")}, "pc")
	if err := d.Once(ctx); err != nil {
		t.Errorf("a failed add: %v", err)
	}
	if names, err := loadNames(d.StatePath); err != nil || names["pc"] {
		t.Errorf("a failed add was remembered: %v %v", names, err)
	}
	corrupt, _, _, logs := discoverer(t, tailnetWith(peer("pc", "windows", ownUser, true)), &fakeHerdr{}, "pc")
	if err := os.WriteFile(corrupt.StatePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := corrupt.Once(ctx); err != nil || !strings.Contains(logs.String(), "starting over") {
		t.Errorf("a corrupt state file: %v; logs:\n%s", err, logs)
	}
	unwritable, _, _, _ := discoverer(t, tailnetWith(peer("pc", "windows", ownUser, true)), &fakeHerdr{}, "pc")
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
	unnamed := tailnetWith(Node{ID: "x", OS: "linux", UserID: ownUser, Online: true, TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.9")}})
	quiet, p, _, _ := discoverer(t, unnamed, &fakeHerdr{})
	if err := quiet.Once(ctx); err != nil || len(p.asked) != 0 {
		t.Errorf("a peer without a DNS name: %v, probed %v", err, p.asked)
	}
	taggedSelf := tailnetWith(peer("pc", "windows", ownUser, true))
	taggedSelf.status.Self = Node{ID: "self", Tags: []string{"tag:server"}}
	tagged, p, _, _ := discoverer(t, taggedSelf, &fakeHerdr{}, "pc")
	if err := tagged.Once(ctx); err != nil || len(p.asked) != 0 {
		t.Errorf("a tagged computer looked for its user's devices: %v, probed %v", err, p.asked)
	}
}

func TestDiscoveryRunsUntilStopped(t *testing.T) {
	t.Parallel()
	down := tailnetWith()
	down.statusErr = errors.New("tailscale stopped")
	var logs safeBuffer
	d, _, _, _ := discoverer(t, down, &fakeHerdr{})
	d.Log = log.New(&logs, "", 0)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		d.Run(ctx, 0, time.Millisecond)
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
