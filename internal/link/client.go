package link

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

const dialTimeout = 10 * time.Second

// Client runs commands on the user's other computers through their link.
type Client struct {
	Tailscale Tailscale
	// ConfigDir holds the link keys of the computers seen before.
	ConfigDir string
	Port      int
}

// Run runs one command line on the computer Tailscale calls name, and returns its exit status.
func (c Client) Run(name, line string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tailscaleTimeout)
	status, err := c.Tailscale.Status(ctx)
	cancel()
	if err != nil {
		return 0, err
	}
	peer, err := findPeer(status, name)
	if err != nil {
		return 0, err
	}
	knownHosts := filepath.Join(c.ConfigDir, "known_hosts.json")
	client, err := ssh.Dial("tcp", net.JoinHostPort(peer.TailscaleIPs[0].String(), strconv.Itoa(c.Port)), &ssh.ClientConfig{
		User:    "herdr",
		Timeout: dialTimeout,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			return checkHostKey(knownHosts, peer, key)
		},
	})
	if err != nil {
		return 0, err
	}
	defer func() { _ = client.Close() }()
	session, err := client.NewSession()
	if err != nil {
		return 0, err
	}
	session.Stdin, session.Stdout, session.Stderr = stdin, stdout, stderr
	var exit *ssh.ExitError
	if err := session.Run(line); errors.As(err, &exit) {
		return exit.ExitStatus(), nil
	} else if err != nil {
		return 0, err
	}
	return 0, nil
}
