package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	handshakeTimeout = 20 * time.Second
	waitDelay        = 5 * time.Second
	maxCallerChecks  = 8
	firstAcceptRetry = 50 * time.Millisecond
	lastAcceptRetry  = time.Second
)

func serve(port int) error {
	status, err := tailnetStatus()
	if err != nil {
		return err
	}
	signer, err := hostKey()
	if err != nil {
		return err
	}
	address := net.JoinHostPort(status.Self.TailscaleIPs[0].String(), strconv.Itoa(port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	log.Printf("listening on %s for your own devices", address)
	checks := make(chan struct{}, maxCallerChecks)
	retry := firstAcceptRetry
	for {
		conn, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil {
			log.Printf("accept: %v; retrying in %v", err, retry)
			time.Sleep(retry)
			retry = min(retry*2, lastAcceptRetry)
			continue
		}
		retry = firstAcceptRetry
		select {
		case checks <- struct{}{}:
			go handle(conn, signer, checks)
		default:
			log.Printf("refused %s: too many callers being checked", conn.RemoteAddr())
			_ = conn.Close()
		}
	}
}

func hostKey() (ssh.Signer, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "herdr-link", "host_key")
	if saved, err := os.ReadFile(path); err == nil {
		return ssh.ParsePrivateKey(saved)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(private, "herdr-link")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(private)
}

func handle(conn net.Conn, signer ssh.Signer, checks <-chan struct{}) {
	defer conn.Close()
	who, err := admit(conn)
	<-checks
	if err != nil {
		log.Printf("refused %s: %v", conn.RemoteAddr(), err)
		return
	}
	serveSSH(conn, who.Node.Name, signer)
}

func admit(conn net.Conn) (caller, error) {
	if fromThisComputer(conn) {
		return caller{}, errors.New("the caller is this computer itself")
	}
	status, err := tailnetStatus()
	if err != nil {
		return caller{}, err
	}
	who, err := whois(conn.RemoteAddr().String())
	if err != nil {
		return caller{}, err
	}
	return who, authorize(status.Self, who)
}

func fromThisComputer(conn net.Conn) bool {
	remote, remoteOK := conn.RemoteAddr().(*net.TCPAddr)
	local, localOK := conn.LocalAddr().(*net.TCPAddr)
	return !remoteOK || !localOK || remote.IP.Equal(local.IP)
}

func serveSSH(conn net.Conn, name string, signer ssh.Signer) {
	// Tailscale has already identified the caller; a key or password a client offers anyway is
	// not what admits it.
	config := &ssh.ServerConfig{
		NoClientAuth:      true,
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil },
		PasswordCallback:  func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil },
	}
	config.AddHostKey(signer)
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	session, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		log.Printf("handshake with %s: %v", name, err)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	log.Printf("connected: %s", name)
	defer log.Printf("disconnected: %s", name)
	go answerKeepalives(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.UnknownChannelType, "sessions only")
			continue
		}
		go handleSession(channel, name)
	}
	_ = session.Wait()
}

// OpenSSH's keepalives only need an answer, and a refusal is one.
func answerKeepalives(requests <-chan *ssh.Request) {
	for request := range requests {
		if request.WantReply {
			_ = request.Reply(false, nil)
		}
	}
}

func handleSession(newChannel ssh.NewChannel, name string) {
	channel, requests, err := newChannel.Accept()
	if err != nil {
		return
	}
	defer channel.Close()
	for request := range requests {
		var exec struct{ Command string }
		if request.Type != "exec" || ssh.Unmarshal(request.Payload, &exec) != nil {
			log.Printf("%s asked for %q: not supported", name, request.Type)
			_ = request.Reply(false, nil)
			continue
		}
		_ = request.Reply(true, nil)
		log.Printf("%s runs: %.160s", name, exec.Command)
		status := runCommand(exec.Command, channel, requests)
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
		return
	}
}

func runCommand(line string, channel ssh.Channel, requests <-chan *ssh.Request) int {
	command := shellCommand(line)
	command.Dir, _ = os.UserHomeDir()
	command.Stdout, command.Stderr = channel, channel.Stderr()
	command.WaitDelay = waitDelay
	stdin, err := command.StdinPipe()
	if err == nil {
		err = command.Start()
	}
	if err != nil {
		fmt.Fprintln(channel.Stderr(), "herdr-link:", err)
		return 127
	}
	tree, err := contain(command)
	if err != nil {
		log.Printf("can't contain %q, so only it ends on hang-up: %v", line, err)
	}
	defer tree.close()
	finished := make(chan struct{})
	go func() {
		_, _ = io.Copy(stdin, channel)
		_ = stdin.Close()
	}()
	go func() {
		for request := range requests {
			_ = request.Reply(false, nil)
		}
		select {
		case <-finished:
		default:
			tree.kill()
			_ = command.Process.Kill()
		}
	}()
	_ = command.Wait()
	close(finished)
	if code := command.ProcessState.ExitCode(); code >= 0 {
		return code
	}
	return 255
}
