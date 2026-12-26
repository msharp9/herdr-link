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
	"strings"
	"time"
)

const herdrTimeout = 90 * time.Second

// Machine is a machine herdr-core knows, as herdr-core machine ls reports it.
type Machine struct {
	Name   string
	Target string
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
// changes a machine. A computer it added once is not added again, so removing it in herdr sticks.
type Discoverer struct {
	Tailscale Tailscale
	Herdr     Herdr
	// Link is the path of this herdr-link binary, which herdr runs to reach the computer.
	Link string
	Port int
	// Probe reports whether a computer's link answers.
	Probe func(ctx context.Context, name string) error
	// StatePath holds the names it has added.
	StatePath string
	Log       *log.Logger
}

// Run looks for new computers now and then every interval until ctx ends.
func (d Discoverer) Run(ctx context.Context, interval time.Duration) {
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
func (d Discoverer) Once(ctx context.Context) error {
	status, err := d.Tailscale.Status(ctx)
	if err != nil {
		return err
	}
	machines, err := d.Herdr.Machines(ctx)
	if err != nil {
		return err
	}
	added, err := loadNames(d.StatePath)
	if err != nil {
		return err
	}
	for _, peer := range status.Peer {
		name := shortName(peer.DNSName)
		if !computerOf(status.Self, peer) || name == "" || added[name] || known(machines, name) {
			continue
		}
		if err := d.Probe(ctx, name); err != nil {
			continue
		}
		if err := d.Herdr.Add(ctx, name, d.via(name)); err != nil {
			d.Log.Printf("discovery: %v", err)
			continue
		}
		added[name] = true
		if err := saveNames(d.StatePath, added); err != nil {
			return err
		}
		d.Log.Printf("added %s to herdr", name)
	}
	return nil
}

func computerOf(self, peer Node) bool {
	switch peer.OS {
	case "iOS", "android":
		return false
	}
	return peer.Online && len(peer.Tags) == 0 && self.UserID != 0 && peer.UserID == self.UserID && len(peer.TailscaleIPs) > 0
}

func known(machines []Machine, name string) bool {
	for _, machine := range machines {
		if strings.EqualFold(machine.Name, name) || strings.HasSuffix(machine.Target, " dial "+name) {
			return true
		}
	}
	return false
}

func (d Discoverer) via(name string) string {
	port := ""
	if d.Port != DefaultPort {
		port = fmt.Sprintf(" --port %d", d.Port)
	}
	return fmt.Sprintf(`"%s" dial%s %s`, d.Link, port, name)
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
