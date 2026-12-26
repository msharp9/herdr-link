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
// Ending ctx closes the connection, wherever the run has got to.
func (c Client) Run(ctx context.Context, name, line string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	statusCtx, cancel := context.WithTimeout(ctx, tailscaleTimeout)
	status, err := c.Tailscale.Status(statusCtx)
	cancel()
	if err != nil {
		return 0, err
	}
	peer, err := findPeer(status, name)
	if err != nil {
		return 0, err
	}
	address := net.JoinHostPort(peer.TailscaleIPs[0].String(), strconv.Itoa(c.Port))
	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return 0, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	knownHosts := filepath.Join(c.ConfigDir, "known_hosts")
	sshConn, channels, requests, err := ssh.NewClientConn(conn, address, &ssh.ClientConfig{
		User: "herdr",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			return checkHostKey(knownHosts, peer, key)
		},
	})
	if err != nil {
		_ = conn.Close()
		return 0, err
	}
	client := ssh.NewClient(sshConn, channels, requests)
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
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, err
	}
	return 0, nil
}
