package link

import (
	"errors"
	"net/netip"
	"testing"
)

func TestAuthorize(t *testing.T) {
	t.Parallel()
	self := Node{ID: "self", UserID: ownUser}
	tests := []struct {
		name    string
		self    Node
		who     Caller
		allowed bool
	}{
		{"own other device", self, newCaller("other", ownUser), true},
		{"someone else", self, newCaller("other", otherUser), false},
		{"tagged device", self, newCaller("other", ownUser, "tag:herdr"), false},
		{"this computer", self, newCaller("self", ownUser), false},
		{"unknown caller", self, Caller{}, false},
		{"tagged server", Node{ID: "self", UserID: ownUser, Tags: []string{"tag:x"}}, newCaller("other", ownUser), false},
		{"no user known", Node{ID: "self"}, newCaller("other", 0), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := authorize(tt.self, tt.who); (err == nil) != tt.allowed {
				t.Errorf("allowed=%v, want %v (%v)", err == nil, tt.allowed, err)
			}
		})
	}
}

func TestFindPeerOnlyOwnDevices(t *testing.T) {
	t.Parallel()
	address := []netip.Addr{netip.MustParseAddr("100.64.0.2")}
	status := Tailnet{Self: Node{UserID: ownUser}, Peer: map[string]Node{
		"a": {DNSName: "pc.example.ts.net.", UserID: ownUser, TailscaleIPs: address},
		"b": {DNSName: "friend.example.ts.net.", UserID: otherUser, TailscaleIPs: address},
		"c": {DNSName: "server.example.ts.net.", UserID: ownUser, Tags: []string{"tag:x"}, TailscaleIPs: address},
		"d": {DNSName: "pc.other-tailnet.ts.net.", UserID: 3, TailscaleIPs: address},
	}}
	for range 50 {
		if _, err := findPeer(status, "pc"); err != nil {
			t.Fatalf("a shared-in device with the same name hid ours: %v", err)
		}
	}
	tests := []struct {
		name  string
		found bool
	}{{"pc", true}, {"PC", true}, {"friend", false}, {"server", false}, {"absent", false}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := findPeer(status, tt.name); (err == nil) != tt.found {
				t.Errorf("found=%v, want %v (%v)", err == nil, tt.found, err)
			}
		})
	}
}

func TestFindTailscale(t *testing.T) {
	t.Parallel()
	onPath := func(string) (string, error) { return "/opt/bin/tailscale", nil }
	notOnPath := func(string) (string, error) { return "", errors.New("not found") }
	only := func(want string) func(string) bool { return func(path string) bool { return path == want } }
	tests := []struct {
		name     string
		goos     string
		lookPath func(string) (string, error)
		exists   func(string) bool
		want     string
	}{
		{"on PATH", "darwin", onPath, only(""), "/opt/bin/tailscale"},
		{"macOS app", "darwin", notOnPath, only("/Applications/Tailscale.app/Contents/MacOS/Tailscale"), "/Applications/Tailscale.app/Contents/MacOS/Tailscale"},
		{"Windows", "windows", notOnPath, only(`C:\Program Files\Tailscale\tailscale.exe`), `C:\Program Files\Tailscale\tailscale.exe`},
		{"nowhere", "linux", notOnPath, only(""), "tailscale"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := findTailscale(tt.goos, tt.lookPath, tt.exists); got != tt.want {
				t.Errorf("findTailscale = %q, want %q", got, tt.want)
			}
		})
	}
}
