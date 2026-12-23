//go:build !windows

package link

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func fakeTailscaleProgram(t *testing.T, status, whois string, exit int) CLI {
	t.Helper()
	script := "#!/bin/sh\ncase \"$1\" in\nstatus) printf '%s' '" + status + "' ;;\nwhois) printf '%s' '" + whois + "' ;;\nesac\nexit " + string(rune('0'+exit)) + "\n"
	path := filepath.Join(t.TempDir(), "tailscale")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return CLI{Program: path}
}

func TestCLI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("status and whois", func(t *testing.T) {
		t.Parallel()
		cli := fakeTailscaleProgram(t,
			`{"Self":{"ID":"n1","UserID":1,"TailscaleIPs":["100.64.0.1"]},"Peer":{}}`,
			`{"Node":{"StableID":"n2","Name":"pc"},"UserProfile":{"ID":1}}`, 0)
		status, err := cli.Status(ctx)
		if err != nil || status.Self.ID != "n1" || status.Self.TailscaleIPs[0].String() != "100.64.0.1" {
			t.Errorf("Status = %+v, %v", status, err)
		}
		who, err := cli.Whois(ctx, "100.64.0.2:41000")
		if err != nil || who.Node.StableID != "n2" || who.UserProfile.ID != 1 {
			t.Errorf("Whois = %+v, %v", who, err)
		}
	})
	t.Run("not connected", func(t *testing.T) {
		t.Parallel()
		if _, err := fakeTailscaleProgram(t, `{"Self":{}}`, ``, 0).Status(ctx); err == nil {
			t.Error("a tailnet without addresses was accepted")
		}
	})
	t.Run("command fails", func(t *testing.T) {
		t.Parallel()
		if _, err := fakeTailscaleProgram(t, `{}`, `{}`, 1).Whois(ctx, "x:1"); err == nil {
			t.Error("a failing tailscale command was accepted")
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		t.Parallel()
		if _, err := fakeTailscaleProgram(t, `oops`, ``, 0).Status(ctx); err == nil {
			t.Error("output that isn't JSON was accepted")
		}
	})
}
