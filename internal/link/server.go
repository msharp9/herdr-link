package link

import (
	"context"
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
	tailscaleTimeout = 10 * time.Second
	handshakeTimeout = 20 * time.Second
	waitDelay        = 5 * time.Second
	maxCallerChecks  = 8
	firstAcceptRetry = 50 * time.Millisecond
	lastAcceptRetry  = time.Second
	commandNotRun    = 127
	killedBySignal   = 255
)

// Server accepts the link's connections from the user's other devices.
type Server struct {
	Tailscale Tailscale
	// ConfigDir holds the server's SSH host key, created on first start.
	ConfigDir string
	Port      int
	Log       *log.Logger
}

// Run listens on this computer's Tailscale address until ctx ends.
func (s Server) Run(ctx context.Context) error {
	status, err := s.Tailscale.Status(ctx)
	if err != nil {
		return err
	}
	signer, err := loadHostKey(filepath.Join(s.ConfigDir, "host_key"))
	if err != nil {
		return err
	}
	address := net.JoinHostPort(status.Self.TailscaleIPs[0].String(), strconv.Itoa(s.Port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	s.Log.Printf("listening on %s for your own devices", listener.Addr())
	return s.serve(ctx, listener, signer)
}

func (s Server) serve(ctx context.Context, listener net.Listener, signer ssh.Signer) error {
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	checks := make(chan struct{}, maxCallerChecks)
	retry := firstAcceptRetry
	for {
		conn, err := listener.Accept()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, net.ErrClosed):
			return err
		case err != nil:
			s.Log.Printf("accept: %v; retrying in %v", err, retry)
			time.Sleep(retry)
			retry = min(retry*2, lastAcceptRetry)
			continue
		}
		retry = firstAcceptRetry
		select {
		case checks <- struct{}{}:
			go s.handle(conn, signer, checks)
		default:
			s.Log.Printf("refused %s: too many callers being checked", conn.RemoteAddr())
			_ = conn.Close()
		}
	}
}

func loadHostKey(path string) (ssh.Signer, error) {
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

func (s Server) handle(conn net.Conn, signer ssh.Signer, checks <-chan struct{}) {
	defer func() { _ = conn.Close() }()
	who, err := s.admit(conn)
	<-checks
	if err != nil {
		s.Log.Printf("refused %s: %v", conn.RemoteAddr(), err)
		return
	}
	s.serveSSH(conn, shortName(who.Node.Name), signer)
}

func (s Server) admit(conn net.Conn) (Caller, error) {
	if fromThisComputer(conn) {
		return Caller{}, errors.New("the caller is this computer itself")
	}
	ctx, cancel := context.WithTimeout(context.Background(), tailscaleTimeout)
	defer cancel()
	status, err := s.Tailscale.Status(ctx)
	if err != nil {
		return Caller{}, err
	}
	who, err := s.Tailscale.Whois(ctx, conn.RemoteAddr().String())
	if err != nil {
		return Caller{}, err
	}
	return who, authorize(status.Self, who)
}

func fromThisComputer(conn net.Conn) bool {
	remote, remoteOK := conn.RemoteAddr().(*net.TCPAddr)
	local, localOK := conn.LocalAddr().(*net.TCPAddr)
	return !remoteOK || !localOK || remote.IP.Equal(local.IP)
}

func (s Server) serveSSH(conn net.Conn, name string, signer ssh.Signer) {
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
		s.Log.Printf("handshake with %s: %v", name, err)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	s.Log.Printf("%s connected", name)
	defer s.Log.Printf("%s disconnected", name)
	go answerKeepalives(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.UnknownChannelType, "sessions only")
			continue
		}
		go s.handleSession(channel, name)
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

func (s Server) handleSession(newChannel ssh.NewChannel, name string) {
	channel, requests, err := newChannel.Accept()
	if err != nil {
		return
	}
	defer func() { _ = channel.Close() }()
	for request := range requests {
		var exec struct{ Command string }
		if request.Type != "exec" || ssh.Unmarshal(request.Payload, &exec) != nil {
			s.Log.Printf("%s asked for %q: not supported", name, request.Type)
			_ = request.Reply(false, nil)
			continue
		}
		_ = request.Reply(true, nil)
		s.Log.Printf("%s runs %s", name, describeCommand(exec.Command))
		status := s.runCommand(exec.Command, channel, requests)
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
		return
	}
}

func (s Server) runCommand(line string, channel ssh.Channel, requests <-chan *ssh.Request) int {
	command := shellCommand(line)
	command.Dir, _ = os.UserHomeDir()
	command.Stdout, command.Stderr = channel, channel.Stderr()
	command.WaitDelay = waitDelay
	stdin, err := command.StdinPipe()
	if err == nil {
		err = command.Start()
	}
	if err != nil {
		_, _ = fmt.Fprintln(channel.Stderr(), "herdr-link:", err)
		return commandNotRun
	}
	tree := contain(command, s.Log)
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
	return killedBySignal
}
