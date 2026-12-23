// Command herdr-link connects your computers' herdr-cores over Tailscale without SSH keys.
//
//	herdr-link serve [--port N]
//	herdr-link dial [--port N] HOST COMMAND
//
// serve speaks SSH on this computer's Tailscale address. Tailscale identifies each caller, so
// other devices signed in as the same user get in without a key, and nothing else does. dial runs
// a command on another computer through its serve; herdr uses it with hc machine add --via.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
)

const (
	defaultPort = 2222
	portEnv     = "HERDR_LINK_PORT"
	sshPort     = 22
	maxPort     = 65535
)

var errUsage = errors.New("usage: herdr-link serve [--port N] | herdr-link dial [--port N] HOST COMMAND")

func main() {
	status, err := run(os.Args[1:], os.Getenv(portEnv), os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "herdr-link:", err)
		os.Exit(1)
	}
	os.Exit(status)
}

func run(args []string, portSetting string, output io.Writer) (int, error) {
	if len(args) == 0 {
		return 0, errUsage
	}
	flags := flag.NewFlagSet("herdr-link "+args[0], flag.ContinueOnError)
	flags.SetOutput(output)
	port := flags.String("port", portSetting, fmt.Sprintf("TCP port of the link (default %d, or $%s)", defaultPort, portEnv))
	if err := flags.Parse(args[1:]); err != nil {
		return 0, errUsage
	}
	linkPort, err := parsePort(*port)
	if err != nil {
		return 0, err
	}
	switch rest := flags.Args(); {
	case args[0] == "serve" && len(rest) == 0:
		return 0, serve(linkPort)
	case args[0] == "dial" && len(rest) == 2:
		return dial(rest[0], rest[1], linkPort)
	}
	return 0, errUsage
}

func parsePort(setting string) (int, error) {
	if setting == "" {
		return defaultPort, nil
	}
	port, err := strconv.Atoi(setting)
	switch {
	case err != nil || port < 1 || port > maxPort:
		return 0, fmt.Errorf("port %q is not a TCP port", setting)
	case port == sshPort:
		return 0, errors.New("port 22 belongs to the computer's own SSH server; choose another")
	}
	return port, nil
}
