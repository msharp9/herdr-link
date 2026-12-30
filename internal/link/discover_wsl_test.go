package link

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestDiscoveryFindsWSLInstalledAfterWindows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tailscale := tailnetWith(
		peer("pc", "windows", ownUser, true),
		peer("offline", "windows", ownUser, false),
		peer("tagged", "windows", ownUser, true, "tag:server"),
		peer("foreign", "windows", otherUser, true),
		peer("mac", "macOS", ownUser, true),
	)
	herdr := &fakeHerdr{}
	d, probes, _, _ := discoverer(t, tailscale, herdr, "pc", "mac")
	d.Port = 2300
	var distros []string
	var hosts []string
	var coreInstalled bool
	var probesWSL []string
	d.ListWSL = func(_ context.Context, host string) ([]string, error) {
		hosts = append(hosts, host)
		return slices.Clone(distros), nil
	}
	d.ProbeWSL = func(_ context.Context, host, distro string) bool {
		probesWSL = append(probesWSL, host+"/"+distro)
		return distro == "Ubuntu" && coreInstalled
	}

	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 2 || herdr.added["pc"] == "" || len(probesWSL) != 0 {
		t.Fatalf("before WSL: added %v, probed %v", herdr.added, probesWSL)
	}
	distros = []string{"docker-desktop", "Ubuntu", "--unsafe"}
	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 2 {
		t.Fatalf("a distro without a core was added: %v", herdr.added)
	}
	coreInstalled = true
	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	want := "'/home/me/.local/bin/herdr-link' dial --port 2300 --wsl Ubuntu pc"
	if len(herdr.added) != 3 || herdr.added["pc-ubuntu"] != want || probes.count("pc") != 1 {
		t.Errorf("after installation: added %v, native PC probed %d times", herdr.added, probes.count("pc"))
	}
	if !slices.Equal(hosts, []string{"pc", "pc", "pc"}) || slices.Contains(probesWSL, "pc/--unsafe") {
		t.Errorf("WSL scans %v, probes %v", hosts, probesWSL)
	}

	herdr.machines = nil
	herdr.added = nil
	if err := d.Once(ctx); err != nil || len(herdr.added) != 0 || len(hosts) != 3 {
		t.Errorf("after removal: added %v, scanned hosts %v, error %v", herdr.added, hosts, err)
	}
}

func TestDiscoveryAddsAtMostOneLocalWSLCore(t *testing.T) {
	t.Parallel()
	herdr := &fakeHerdr{}
	d, _, _, _ := discoverer(t, tailnetWith(), herdr)
	d.GOOS = "windows"
	lists, probes := 0, 0
	d.ListWSL = func(_ context.Context, host string) ([]string, error) {
		lists++
		if host != "" {
			t.Errorf("local WSL scan used host %q", host)
		}
		return []string{"Ubuntu", "Debian"}, nil
	}
	d.ProbeWSL = func(_ context.Context, host, distro string) bool {
		probes++
		if host != "" || distro != "Debian" {
			t.Errorf("probed %q/%q, want only local Debian", host, distro)
		}
		return true
	}
	for range 2 {
		if err := d.Once(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if lists != 1 || probes != 1 || len(herdr.added) != 1 || herdr.added["debian"] != "wsl.exe -d Debian --cd ~ -e sh -c" {
		t.Errorf("lists %d, probes %d, local WSL machines added = %v", lists, probes, herdr.added)
	}
}

func TestDiscoveryDoesNotConfuseWindowsAndItsWSLCore(t *testing.T) {
	t.Parallel()
	pc := peer("pc", "windows", ownUser, true)
	pc.HostName = "pc"
	herdr := &fakeHerdr{machines: []Machine{
		{Name: "linux-alias", Host: "pc", Via: true, Target: "'/x/herdr-link' dial --wsl=Ubuntu pc"},
		{Name: "legacy", Host: "pc", Via: true, Target: "'/x/local-relay' 'wsl.exe -d Debian -e sh -c'"},
	}}
	d, _, _, _ := discoverer(t, tailnetWith(pc), herdr, "pc")
	d.ListWSL = func(context.Context, string) ([]string, error) {
		t.Error("a host with a manually registered WSL route was listed")
		return nil, nil
	}
	d.ProbeWSL = func(context.Context, string, string) bool {
		t.Error("a manually registered WSL route was probed")
		return true
	}
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(herdr.added) != 1 || herdr.added["pc"] == "" {
		t.Errorf("added %v, want the native Windows machine only", herdr.added)
	}
}

func TestDiscoveryRetriesWSLScanAndAdd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	herdr := &fakeHerdr{}
	d, _, clock, _ := discoverer(t, tailnetWith(), herdr)
	d.GOOS = "windows"
	scans := 0
	d.ListWSL = func(context.Context, string) ([]string, error) {
		scans++
		if scans == 1 {
			return nil, errors.New("WSL listing temporarily unavailable")
		}
		return []string{"Ubuntu"}, nil
	}
	probes := 0
	d.ProbeWSL = func(context.Context, string, string) bool {
		probes++
		return true
	}
	herdr.addErr = errors.New("core stopped during registration")
	for _, advance := range []bool{false, false, true, false} {
		if advance {
			clock.now = clock.now.Add(firstRetry)
		}
		if err := d.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if scans != 3 || probes != 1 || len(herdr.added) != 0 {
		t.Fatalf("scans %d, probes %d, added %v", scans, probes, herdr.added)
	}
	clock.now = clock.now.Add(firstRetry)
	herdr.addErr = nil
	if err := d.Once(ctx); err != nil || herdr.added["ubuntu"] == "" {
		t.Fatalf("retry: added %v, error %v", herdr.added, err)
	}
}

func TestWSLMachineNamesFitAndAvoidCollisions(t *testing.T) {
	t.Parallel()
	state := discoveryState{machines: []Machine{{Name: "pc-ubuntu-24"}, {Name: strings.Repeat("p", 32)}}}
	if name := state.wslName("pc", "Ubuntu.24"); name != "pc-ubuntu-24-2" {
		t.Errorf("colliding name = %q", name)
	}
	if name := state.wslName("", "t7"); name != "t7-2" {
		t.Errorf("terminal-shaped name = %q", name)
	}
	if name := state.wslName(strings.Repeat("p", 31), "Ubuntu"); len(name) > 32 || !herdrMachineName.MatchString(name) {
		t.Errorf("invalid long name %q", name)
	}
}

func TestDiscoveryKeepsNativeNamesAvailableAlongsideWSL(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pc := peer("pc", "windows", ownUser, true)
	other := peer("pc-ubuntu", "linux", ownUser, false)
	win := peer("win", "windows", ownUser, true)
	tailscale := tailnetWith(pc, other, win)
	herdr := &fakeHerdr{}
	d, _, _, _ := discoverer(t, tailscale, herdr, "pc", "win", "pc-ubuntu", "win-debian", "win-debian-2")
	d.ListWSL = func(_ context.Context, host string) ([]string, error) {
		if host == "pc" {
			return []string{"Ubuntu"}, nil
		}
		return []string{"Debian"}, nil
	}
	d.ProbeWSL = func(context.Context, string, string) bool { return true }
	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(herdr.added["pc-ubuntu-2"], "--wsl Ubuntu") || !strings.Contains(herdr.added["win-debian"], "--wsl Debian") {
		t.Fatalf("first scan: added %v, want reserved native name pc-ubuntu and WSL aliases", herdr.added)
	}
	other.Online = true
	tailscale.status.Peer[other.ID] = other
	later := peer("win-debian", "linux", ownUser, true)
	tailscale.status.Peer[later.ID] = later
	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if herdr.added["pc-ubuntu"] != d.via("pc-ubuntu") || herdr.added["win-debian-2"] != d.via("win-debian") ||
		!strings.Contains(herdr.added["win-debian"], "--wsl Debian") {
		t.Fatalf("second scan: added %v, want both native computers with existing WSL aliases preserved", herdr.added)
	}
	namesake := peer("win-debian-2", "linux", ownUser, true)
	tailscale.status.Peer[namesake.ID] = namesake
	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if herdr.added["win-debian-2"] != d.via("win-debian") || herdr.added["win-debian-2-2"] != d.via("win-debian-2") {
		t.Errorf("third scan: added %v, want the existing fallback alias and the newly arrived namesake", herdr.added)
	}
}

func TestDiscoveryRemembersManualWSLWhileStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pc := peer("pc", "windows", ownUser, true)
	herdr := &fakeHerdr{machines: []Machine{
		{Name: "linux-alias", Host: "pc", Via: true, Target: "'/x/herdr-link' dial --wsl=\"Ubuntu\" --port=2300 pc"},
	}}
	d, _, _, _ := discoverer(t, tailnetWith(pc), herdr, "pc")
	running := false
	d.ListWSL = func(context.Context, string) ([]string, error) {
		t.Errorf("already known WSL was listed, running = %v", running)
		return nil, nil
	}
	d.ProbeWSL = func(context.Context, string, string) bool {
		t.Error("removed manual alias was probed")
		return true
	}
	if err := d.Once(ctx); err != nil {
		t.Fatal(err)
	}
	herdr.machines = nil
	herdr.added = nil
	running = true
	if err := d.Once(ctx); err != nil || len(herdr.added) != 0 {
		t.Errorf("removed manual WSL alias returned: %v, %v", herdr.added, err)
	}
}

func TestDiscoverySkipsKnownDefaultLocalWSLRoute(t *testing.T) {
	t.Parallel()
	herdr := &fakeHerdr{machines: []Machine{
		{Name: "my-wsl", Via: true, Target: "wsl.exe --cd ~ -e sh -c"},
	}}
	d, _, _, _ := discoverer(t, tailnetWith(), herdr)
	d.GOOS = "windows"
	d.ListWSL = func(context.Context, string) ([]string, error) {
		t.Error("Windows already has a WSL connection, but WSL was queried")
		return nil, nil
	}
	d.ProbeWSL = func(context.Context, string, string) bool {
		t.Error("Windows already has a WSL connection, but a distro was probed")
		return false
	}
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	herdr.machines = nil
	if err := d.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
}
