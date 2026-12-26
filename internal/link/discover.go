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

// Discoverer adds the user's other computers that run the link to herdr, and never removes or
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
	// StatePath holds the names herdr has known.
	StatePath string
	Log       *log.Logger
	// Now is the clock; nil means time.Now.
	Now     func() time.Time
	retries map[string]*retry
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

// Once adds every new computer that answers.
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
	changed := false
	for _, peer := range status.Peer {
		name := strings.ToLower(shortName(peer.DNSName))
		switch {
		case !computerOf(status.Self, peer) || remembered[name]:
			continue
		case known(machines, peer, name):
			remembered[name], changed = true, true
			continue
		case !herdrMachineName.MatchString(name) || terminalAddress.MatchString(name):
			d.failed(name, fmt.Errorf("%q isn't a name herdr accepts; add it by hand under another name", name))
			continue
		case !d.due(name):
			continue
		}
		if err := d.Probe(ctx, name); err != nil {
			d.failed(name, nil)
			continue
		}
		if err := d.Herdr.Add(ctx, name, d.via(name)); err != nil {
			d.failed(name, err)
			continue
		}
		delete(d.retries, name)
		remembered[name], changed = true, true
		d.Log.Printf("added %s to herdr, trusting the link key it presented", name)
	}
	if changed {
		return saveNames(d.StatePath, remembered)
	}
	return nil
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
	return peer.Online && len(peer.Tags) == 0 && self.UserID != 0 && peer.UserID == self.UserID && len(peer.TailscaleIPs) > 0
}

func known(machines []Machine, peer Node, name string) bool {
	fullName := strings.ToLower(strings.TrimSuffix(peer.DNSName, "."))
	for _, machine := range machines {
		target := strings.ToLower(machine.Target)
		host := strings.ToLower(machine.Host)
		switch {
		case strings.EqualFold(machine.Name, name), host == name, strings.EqualFold(machine.Host, peer.HostName),
			strings.HasSuffix(target, " "+name), strings.HasSuffix(target, " "+fullName), strings.HasSuffix(target, "@"+name):
			return true
		}
	}
	return false
}

func (d *Discoverer) via(name string) string {
	port := ""
	if d.Port != DefaultPort {
		port = fmt.Sprintf(" --port %d", d.Port)
	}
	link := `"` + d.Link + `"`
	if d.GOOS != "windows" {
		link = "'" + strings.ReplaceAll(d.Link, "'", `'\''`) + "'"
	}
	return fmt.Sprintf("%s dial%s %s", link, port, name)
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
