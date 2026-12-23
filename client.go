package main

import (
	"errors"
	"net"
	"os"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

const dialTimeout = 10 * time.Second

func dial(name, line string, port int) (int, error) {
	status, err := tailnetStatus()
	if err != nil {
		return 0, err
	}
	peer, err := findPeer(status, name)
	if err != nil {
		return 0, err
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(peer.TailscaleIPs[0].String(), strconv.Itoa(port)), &ssh.ClientConfig{
		User:    "herdr",
		Timeout: dialTimeout,
		// Tailscale proves which device holds the address, and findPeer that it is one of ours.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec
	})
	if err != nil {
		return 0, err
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return 0, err
	}
	session.Stdin, session.Stdout, session.Stderr = os.Stdin, os.Stdout, os.Stderr
	var exit *ssh.ExitError
	if err := session.Run(line); errors.As(err, &exit) {
		return exit.ExitStatus(), nil
	} else if err != nil {
		return 0, err
	}
	return 0, nil
}
