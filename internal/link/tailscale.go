package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Node is a device on the tailnet, as tailscale status reports it.
type Node struct {
	ID           string
	HostName     string
	DNSName      string
	UserID       int64
	TailscaleIPs []netip.Addr
	Tags         []string
	OS           string
	Online       bool
}

// Tailnet is this device and the peers it can see.
type Tailnet struct {
	Self Node
	Peer map[string]Node
}

// Caller is what Tailscale knows about the device behind an address.
type Caller struct {
	Node struct {
		StableID string
		Name     string
		Tags     []string
	}
	UserProfile struct {
		ID        int64
		LoginName string
	}
}

// Tailscale answers the two questions the link asks: what the tailnet looks like, and who is
// behind an address.
type Tailscale interface {
	Status(ctx context.Context) (Tailnet, error)
	Whois(ctx context.Context, address string) (Caller, error)
}

// CLI asks the tailscale command. Program is its path; empty finds it on PATH or where the
// Tailscale apps install it.
type CLI struct {
	Program string
}

// Status runs tailscale status.
func (cli CLI) Status(ctx context.Context) (Tailnet, error) {
	var status Tailnet
	if err := cli.run(ctx, &status, "status", "--json"); err != nil {
		return Tailnet{}, err
	}
	if len(status.Self.TailscaleIPs) == 0 {
		return Tailnet{}, errors.New("tailscale is not connected")
	}
	return status, nil
}

// Whois runs tailscale whois for an address (host:port).
func (cli CLI) Whois(ctx context.Context, address string) (Caller, error) {
	var who Caller
	err := cli.run(ctx, &who, "whois", "--json", address)
	return who, err
}

func (cli CLI) run(ctx context.Context, into any, args ...string) error {
	program := cli.Program
	if program == "" {
		program = findTailscale(runtime.GOOS, exec.LookPath, fileExists)
	}
	out, err := exec.CommandContext(ctx, program, args...).Output()
	if err != nil {
		return fmt.Errorf("tailscale %s: %w", args[0], err)
	}
	return json.Unmarshal(out, into)
}

var installedTailscale = map[string][]string{
	"darwin":  {"/usr/local/bin/tailscale", "/Applications/Tailscale.app/Contents/MacOS/Tailscale"},
	"windows": {`C:\Program Files\Tailscale\tailscale.exe`},
}

func findTailscale(goos string, lookPath func(string) (string, error), exists func(string) bool) string {
	if path, err := lookPath("tailscale"); err == nil {
		return path
	}
	for _, path := range installedTailscale[goos] {
		if exists(path) {
			return path
		}
	}
	return "tailscale"
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// authorize admits other devices signed in as this computer's own user. This computer itself is
// refused: Tailscale can't tell its local accounts apart, so any of them would get a shell as the
// user running the server.
func authorize(self Node, who Caller) error {
	switch {
	case len(self.Tags) > 0 || self.UserID == 0:
		return errors.New("this computer is tagged, so it has no user to match callers with")
	case who.Node.StableID == "":
		return errors.New("tailscale doesn't know the caller")
	case who.Node.StableID == self.ID:
		return errors.New("the caller is this computer itself")
	case len(who.Node.Tags) > 0:
		return fmt.Errorf("%s is a tagged device", shortName(who.Node.Name))
	case who.UserProfile.ID != self.UserID:
		return fmt.Errorf("%s is signed in as someone else", shortName(who.Node.Name))
	}
	return nil
}

func findPeer(status Tailnet, name string) (Node, error) {
	named := false
	for _, peer := range status.Peer {
		short, _, _ := strings.Cut(peer.DNSName, ".")
		if !strings.EqualFold(short, name) {
			continue
		}
		named = true
		if len(peer.Tags) == 0 && peer.UserID == status.Self.UserID && len(peer.TailscaleIPs) > 0 {
			return peer, nil
		}
	}
	if named {
		return Node{}, fmt.Errorf("%s isn't one of your own devices", name)
	}
	return Node{}, fmt.Errorf("no device named %s on the tailnet", name)
}
