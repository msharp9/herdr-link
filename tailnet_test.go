package main

import (
	"net/netip"
	"testing"
)

func callerWith(id string, user int64, tags ...string) caller {
	var who caller
	who.Node.StableID, who.Node.Tags, who.UserProfile.ID = id, tags, user
	return who
}

func TestAuthorize(t *testing.T) {
	self := node{ID: "self", UserID: 1}
	cases := map[string]struct {
		self    node
		who     caller
		allowed bool
	}{
		"own other device": {self, callerWith("other", 1), true},
		"someone else":     {self, callerWith("other", 2), false},
		"tagged device":    {self, callerWith("other", 1, "tag:herdr"), false},
		"this computer":    {self, callerWith("self", 1), false},
		"unknown caller":   {self, caller{}, false},
		"tagged server":    {node{ID: "self", UserID: 1, Tags: []string{"tag:x"}}, callerWith("other", 1), false},
		"no user known":    {node{ID: "self"}, callerWith("other", 0), false},
	}
	for name, c := range cases {
		if err := authorize(c.self, c.who); (err == nil) != c.allowed {
			t.Errorf("%s: allowed=%v, want %v (%v)", name, err == nil, c.allowed, err)
		}
	}
}

func TestFindPeerOnlyOwnDevices(t *testing.T) {
	address := []netip.Addr{netip.MustParseAddr("100.64.0.2")}
	status := tailnet{Self: node{UserID: 1}, Peer: map[string]node{
		"a": {DNSName: "pc.example.ts.net.", UserID: 1, TailscaleIPs: address},
		"b": {DNSName: "friend.example.ts.net.", UserID: 2, TailscaleIPs: address},
		"c": {DNSName: "server.example.ts.net.", UserID: 1, Tags: []string{"tag:x"}, TailscaleIPs: address},
	}}
	status.Peer["d"] = node{DNSName: "pc.other-tailnet.ts.net.", UserID: 3, TailscaleIPs: address}
	for range 50 {
		if _, err := findPeer(status, "pc"); err != nil {
			t.Fatalf("a shared-in device with the same name hid ours: %v", err)
		}
	}
	for name, want := range map[string]bool{"pc": true, "PC": true, "friend": false, "server": false, "absent": false} {
		if _, err := findPeer(status, name); (err == nil) != want {
			t.Errorf("%s: found=%v, want %v", name, err == nil, want)
		}
	}
}
