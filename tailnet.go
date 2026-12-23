package main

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
	"time"
)

const tailscaleTimeout = 10 * time.Second

type node struct {
	ID           string
	HostName     string
	DNSName      string
	UserID       int64
	TailscaleIPs []netip.Addr
	Tags         []string
	Online       bool
}

type tailnet struct {
	Self node
	Peer map[string]node
}

type caller struct {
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

func tailscaleProgram() string {
	if path, err := exec.LookPath("tailscale"); err == nil {
		return path
	}
	candidates := map[string][]string{
		"darwin":  {"/usr/local/bin/tailscale", "/Applications/Tailscale.app/Contents/MacOS/Tailscale"},
		"windows": {`C:\Program Files\Tailscale\tailscale.exe`},
	}
	for _, path := range candidates[runtime.GOOS] {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return "tailscale"
}

func tailscaleJSON(into any, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), tailscaleTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, tailscaleProgram(), args...).Output()
	if err != nil {
		return fmt.Errorf("tailscale %s: %w", args[0], err)
	}
	return json.Unmarshal(out, into)
}

func tailnetStatus() (tailnet, error) {
	var status tailnet
	err := tailscaleJSON(&status, "status", "--json")
	if err == nil && len(status.Self.TailscaleIPs) == 0 {
		err = errors.New("tailscale is not connected")
	}
	return status, err
}

func whois(address string) (caller, error) {
	var who caller
	err := tailscaleJSON(&who, "whois", "--json", address)
	return who, err
}

// authorize lets in other devices signed in as this computer's own user. Tagged devices belong to
// no user. This computer itself is refused too: Tailscale can't tell its local accounts apart, so
// any of them would get a shell as the user running the server.
func authorize(self node, who caller) error {
	switch {
	case len(self.Tags) > 0 || self.UserID == 0:
		return errors.New("this computer is tagged, so it has no user to match callers with")
	case who.Node.StableID == "":
		return errors.New("tailscale doesn't know the caller")
	case who.Node.StableID == self.ID:
		return errors.New("the caller is this computer itself")
	case len(who.Node.Tags) > 0:
		return fmt.Errorf("%s is a tagged device", who.Node.Name)
	case who.UserProfile.ID != self.UserID:
		return fmt.Errorf("%s is signed in as someone else", who.Node.Name)
	}
	return nil
}

func findPeer(status tailnet, name string) (node, error) {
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
		return node{}, fmt.Errorf("%s isn't one of your own devices", name)
	}
	return node{}, fmt.Errorf("no device named %s on the tailnet", name)
}
