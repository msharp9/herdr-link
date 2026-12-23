package main

import (
	"io"
	"testing"
)

func TestParsePort(t *testing.T) {
	cases := map[string]struct {
		port int
		ok   bool
	}{
		"":      {defaultPort, true},
		"2200":  {2200, true},
		"65535": {65535, true},
		"22":    {0, false},
		"0":     {0, false},
		"65536": {0, false},
		"ssh":   {0, false},
	}
	for setting, want := range cases {
		port, err := parsePort(setting)
		if (err == nil) != want.ok || port != want.port {
			t.Errorf("parsePort(%q) = %d, %v; want %d, ok=%v", setting, port, err, want.port, want.ok)
		}
	}
}

func TestFlagOverridesEnvironment(t *testing.T) {
	if _, err := run([]string{"dial", "--port", "22", "pc", "true"}, "2300", io.Discard); err == nil {
		t.Error("--port 22 was accepted over a valid environment setting")
	}
	if _, err := run([]string{"serve"}, "22", io.Discard); err == nil {
		t.Error("HERDR_LINK_PORT=22 was accepted")
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"serve", "extra"}, {"dial", "pc"}, {"other"}, {"serve", "--nope"}} {
		if _, err := run(args, "", io.Discard); err != errUsage {
			t.Errorf("%v: %v, want usage", args, err)
		}
	}
}
