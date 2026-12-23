package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func testClient(t *testing.T) *ssh.Client {
	t.Helper()
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(private)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		if conn, err := listener.Accept(); err == nil {
			defer conn.Close()
			serveSSH(conn, "test", signer)
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func TestSessionPassesBytesAndExitStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses cat")
	}
	client := testClient(t)
	session, _ := client.NewSession()
	sent := bytes.Repeat([]byte{0, 1, '\r', '\n', 0xff}, 200_000)
	var got bytes.Buffer
	session.Stdin, session.Stdout = bytes.NewReader(sent), &got
	var exit *ssh.ExitError
	if err := session.Run("cat; exit 7"); !errors.As(err, &exit) || exit.ExitStatus() != 7 {
		t.Errorf("exit: %v", err)
	}
	if !bytes.Equal(got.Bytes(), sent) {
		t.Errorf("got %d bytes back of %d, or altered", got.Len(), len(sent))
	}
}

func TestOnlySessionsWithCommands(t *testing.T) {
	client := testClient(t)
	if _, err := client.Dial("tcp", "127.0.0.1:22"); err == nil || !strings.Contains(err.Error(), "sessions only") {
		t.Errorf("port forwarding: %v", err)
	}
	session, _ := client.NewSession()
	if err := session.Shell(); err == nil {
		t.Error("an interactive shell was accepted")
	}
}

func TestLoopbackCallerIsThisComputer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if !fromThisComputer(server) {
		t.Error("a connection from this computer's own address was not recognised")
	}
}
