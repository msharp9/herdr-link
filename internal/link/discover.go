package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	herdrTimeout = 90 * time.Second
	firstRetry   = 2 * time.Minute
	lastRetry    = time.Hour
)

var (
	herdrMachineName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	terminalAddress  = regexp.MustCompile(`^t[0-9]+[a-z]?$`)
	wslRouteWord     = `["']?([a-z0-9._-]+)["']?`
	directWSLTarget  = regexp.MustCompile(`(?i)\bwsl(?:\.exe)?["']?[ \t]+(?:--cd[ \t]+[^ \t]+[ \t]+)?(?:-d|--distribution)[ \t]+` + wslRouteWord + `(?:[ \t]|$)`)
	localWSLTarget   = regexp.MustCompile(`(?i)^[ \t]*(?:"(?:[^"]*[\\/])?wsl(?:\.exe)?"|(?:[^ \t]*[\\/])?wsl(?:\.exe)?)(?:[ \t]|$)`)
	linkWSLTarget    = regexp.MustCompile(`(?i)[ \t]--wsl(?:[ \t]+|=)` + wslRouteWord + `(?:[ \t]+--port(?:[ \t]+|=)[0-9]+)?[ \t]+` + wslRouteWord + `[ \t]*$`)
	nativeLinkTarget = regexp.MustCompile(`[ \t]dial(?:[ \t]+-{1,2}port(?:[ \t]+|=)[0-9]+)?(?:[ \t]+--)?[ \t]+` + wslRouteWord + `[ \t]*$`)
	tailscaleName    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// Machine is a machine herdr-core knows, as herdr-core machine ls reports it.
type Machine struct {
	Name   string
	Target string
	Host   string
	Via    bool
}

// Herdr lists and adds herdr-core's machines.
type Herdr interface {
	Machines(ctx context.Context) ([]Machine, error)
	Add(ctx context.Context, name, via string) error
}

// HerdrCLI runs this computer's herdr-core. Program is its path.
type HerdrCLI struct {
	Program string
}

// Machines runs herdr-core machine ls.
func (h HerdrCLI) Machines(ctx context.Context) ([]Machine, error) {
	ctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, h.Program, "machine", "ls", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("herdr-core machine ls: %w", err)
	}
	var listed struct{ Machines []Machine }
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("herdr-core machine ls: %w", err)
	}
	return listed.Machines, nil
}

// Add runs herdr-core machine add with a --via command.
func (h HerdrCLI) Add(ctx context.Context, name, via string) error {
	ctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, h.Program, "machine", "add", "--json", "--name", name, "--via", via).CombinedOutput()
	if err != nil {
		return fmt.Errorf("herdr-core machine add %s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// FindHerdrCore returns where herdr-core is installed: on PATH, or where its installers put it.
func FindHerdrCore(goos, home, localAppData string, lookPath func(string) (string, error), exists func(string) bool) (string, error) {
	for _, name := range []string{"herdr-core", "hc"} {
		if path, err := lookPath(name); err == nil {
			return path, nil
		}
	}
	candidates := []string{filepath.Join(home, ".local", "bin", "herdr-core")}
	if goos == "windows" {
		candidates = []string{filepath.Join(localAppData, "Programs", "herdr-core", "herdr-core.exe")}
	}
	for _, path := range candidates {
		if exists(path) {
			return path, nil
		}
	}
	return "", errors.New("herdr-core isn't installed")
}

// Discoverer adds the user's linked computers and their WSL cores to herdr, and never removes or
// changes a machine. A computer herdr has known once is not added again, so removing it sticks.
// A computer that doesn't answer, or that herdr won't add, is tried less and less often.
type Discoverer struct {
	Tailscale Tailscale
	Herdr     Herdr
	// Link is the path of this herdr-link binary, which herdr runs to reach the computer.
	Link string
	// GOOS decides how Link is quoted in the command herdr runs.
	GOOS string
	Port int
	// Probe reports whether a computer's link answers.
	Probe func(ctx context.Context, name string) error
	// ListWSL and ProbeWSL discover cores in running distros. An empty host is the local Windows computer.
	ListWSL  func(ctx context.Context, host string) ([]string, error)
	ProbeWSL func(ctx context.Context, host, distro string) bool
	// StatePath holds the names herdr has known.
	StatePath string
	Log       *log.Logger
	// Now is the clock; nil means time.Now.
	Now     func() time.Time
	retries map[string]*retry
}

type discoveryState struct {
	machines    []Machine
	nativeNames map[string]bool
	remembered  map[string]bool
	changed     bool
}

func (s *discoveryState) remember(key string) {
	s.remembered[key] = true
	s.changed = true
}

type retry struct {
	after   time.Time
	wait    time.Duration
	lastErr string
}

// Run looks for new computers after first, then every interval, until ctx ends.
func (d *Discoverer) Run(ctx context.Context, first, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(first):
	}
	for {
		if err := d.Once(ctx); err != nil && ctx.Err() == nil {
			d.Log.Printf("discovery: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// Once adds new computers that answer and Linux cores in running WSL distributions.
func (d *Discoverer) Once(ctx context.Context) error {
	status, err := d.Tailscale.Status(ctx)
	if err != nil {
		return err
	}
	machines, err := d.Herdr.Machines(ctx)
	if err != nil {
		return err
	}
	remembered, err := loadNames(d.StatePath)
	if err != nil {
		d.Log.Printf("discovery: starting over: %v", err)
		remembered = map[string]bool{}
	}
	state := discoveryState{
		machines: machines, remembered: remembered, nativeNames: make(map[string]bool, len(status.Peer)),
	}
	var windowsHosts []string
	if d.GOOS == "windows" {
		windowsHosts = append(windowsHosts, "")
	}
	for _, peer := range status.Peer {
		if !computerOf(status.Self, peer) {
			continue
		}
		name := strings.ToLower(shortName(peer.DNSName))
		state.nativeNames[name] = true
		if !peer.Online {
			continue
		}
		d.discoverComputer(ctx, &state, peer, name)
		if peer.OS == "windows" && tailscaleName.MatchString(name) {
			windowsHosts = append(windowsHosts, name)
		}
	}
	if d.ListWSL != nil && d.ProbeWSL != nil {
		for _, machine := range state.machines {
			host, distro, isWSL := machineWSLRoute(machine)
			if key := wslDiscoveryKey(host, distro); isWSL && !state.remembered[key] {
				state.remember(key)
			}
		}
		sort.Strings(windowsHosts)
		for _, host := range windowsHosts {
			d.discoverWSL(ctx, &state, host)
		}
	}
	if state.changed {
		return saveNames(d.StatePath, state.remembered)
	}
	return nil
}

func (d *Discoverer) discoverComputer(ctx context.Context, state *discoveryState, peer Node, name string) {
	switch {
	case state.remembered[name]:
		return
	case known(state.machines, peer, name):
		state.remember(name)
	case !herdrMachineName.MatchString(name) || terminalAddress.MatchString(name):
		d.failed(name, fmt.Errorf("%q isn't a name herdr accepts; add it by hand under another name", name))
	case d.due(name):
		if err := d.Probe(ctx, name); err != nil {
			d.failed(name, nil)
			return
		}
		alias := name
		if state.hasName(alias) {
			alias = state.availableName(name)
		}
		d.add(ctx, state, name, alias, d.via(name))
	}
}

func (d *Discoverer) discoverWSL(ctx context.Context, state *discoveryState, host string) {
	scanKey := "wsl-list/" + host
	prefix := wslDiscoveryKey(host, "")
	for key := range state.remembered {
		if strings.HasPrefix(key, prefix) {
			return
		}
	}
	if !d.due(scanKey) {
		return
	}
	distros, err := d.ListWSL(ctx, host)
	if err != nil {
		d.failed(scanKey, nil)
		return
	}
	delete(d.retries, scanKey)
	sort.Strings(distros)
	for _, distro := range distros {
		if !ValidWSLDistro(distro) {
			continue
		}
		key := wslDiscoveryKey(host, distro)
		if !d.due(key) || !d.ProbeWSL(ctx, host, distro) {
			continue
		}
		name := state.wslName(host, distro)
		via := fmt.Sprintf("wsl.exe -d %s --cd ~ -e sh -c", distro)
		if host != "" {
			via = d.via(host, "--wsl", distro)
		}
		d.add(ctx, state, key, name, via)
		if state.remembered[key] {
			return
		}
	}
}

func (d *Discoverer) add(ctx context.Context, state *discoveryState, key, name, via string) {
	if err := d.Herdr.Add(ctx, name, via); err != nil {
		d.failed(key, err)
		return
	}
	delete(d.retries, key)
	state.remember(key)
	state.machines = append(state.machines, Machine{Name: name, Target: via, Via: true})
	d.Log.Printf("added %s to herdr", name)
}

func (s *discoveryState) wslName(host, distro string) string {
	base := strings.ToLower(strings.ReplaceAll(distro, ".", "-"))
	if host != "" {
		base = host + "-" + base
	}
	return s.availableName(base)
}

func (s *discoveryState) availableName(base string) string {
	name := base[:min(len(base), 32)]
	for number := 2; terminalAddress.MatchString(name) || s.hasName(name) || s.nativeNames[name]; number++ {
		suffix := "-" + strconv.Itoa(number)
		name = base[:min(len(base), 32-len(suffix))] + suffix
	}
	return name
}

func (s *discoveryState) hasName(name string) bool {
	for _, machine := range s.machines {
		if strings.EqualFold(machine.Name, name) {
			return true
		}
	}
	return false
}

func wslDiscoveryKey(host, distro string) string {
	return "wsl/" + strings.ToLower(host) + "/" + strings.ToLower(distro)
}

func machineWSLRoute(machine Machine) (host, distro string, isWSL bool) {
	if !machine.Via {
		return "", "", false
	}
	if route := linkWSLTarget.FindStringSubmatch(machine.Target); route != nil {
		return route[2], route[1], true
	}
	route := directWSLTarget.FindStringSubmatch(machine.Target)
	if localWSLTarget.MatchString(machine.Target) {
		if route == nil {
			return "", "", true
		}
		return "", route[1], true
	}
	if route != nil && machine.Host != "" {
		return machine.Host, route[1], true
	}
	return "", "", false
}

func (d *Discoverer) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Discoverer) due(name string) bool {
	r := d.retries[name]
	return r == nil || !d.now().Before(r.after)
}

// failed waits longer before trying name again, and logs err only when it differs from the last.
func (d *Discoverer) failed(name string, err error) {
	if d.retries == nil {
		d.retries = map[string]*retry{}
	}
	r := d.retries[name]
	if r == nil {
		r = &retry{wait: firstRetry}
		d.retries[name] = r
	} else {
		r.wait = min(r.wait*2, lastRetry)
	}
	r.after = d.now().Add(r.wait)
	if err != nil && err.Error() != r.lastErr {
		d.Log.Printf("discovery: %v", err)
		r.lastErr = err.Error()
	}
}

func computerOf(self, peer Node) bool {
	switch peer.OS {
	case "iOS", "android":
		return false
	}
	return len(peer.Tags) == 0 && self.UserID != 0 && peer.UserID == self.UserID && len(peer.TailscaleIPs) > 0
}

func known(machines []Machine, peer Node, name string) bool {
	fullName := strings.ToLower(strings.TrimSuffix(peer.DNSName, "."))
	for _, machine := range machines {
		if _, _, isWSL := machineWSLRoute(machine); isWSL {
			continue
		}
		target := strings.ToLower(machine.Target)
		if machine.Via {
			if route := nativeLinkTarget.FindStringSubmatch(target); route != nil {
				destination := strings.TrimSuffix(route[1], ".")
				if destination == name || destination == fullName {
					return true
				}
				continue
			}
		}
		host := strings.ToLower(machine.Host)
		switch {
		case strings.EqualFold(machine.Name, name), host == name, peer.HostName != "" && strings.EqualFold(machine.Host, peer.HostName),
			strings.HasSuffix(target, " "+name), strings.HasSuffix(target, " "+fullName), strings.HasSuffix(target, "@"+name):
			return true
		}
	}
	return false
}

func (d *Discoverer) via(name string, options ...string) string {
	link := `"` + d.Link + `"`
	if d.GOOS != "windows" {
		link = "'" + strings.ReplaceAll(d.Link, "'", `'\''`) + "'"
	}
	args := []string{link, "dial"}
	if d.Port != DefaultPort {
		args = append(args, "--port", strconv.Itoa(d.Port))
	}
	args = append(args, options...)
	return strings.Join(append(args, name), " ")
}

func loadNames(path string) (map[string]bool, error) {
	names := map[string]bool{}
	saved, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	var list []string
	if err := json.Unmarshal(saved, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, name := range list {
		names[name] = true
	}
	return names, nil
}

func saveNames(path string, names map[string]bool) error {
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	sort.Strings(list)
	data, _ := json.Marshal(list)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary := path + ".new"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
