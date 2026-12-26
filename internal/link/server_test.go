package link

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func quietServer(tailscale Tailscale) Server {
	return Server{Tailscale: tailscale, Log: log.New(io.Discard, "", 0)}
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func sshClient(t *testing.T) *ssh.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	signer := newSigner(t)
	go func() {
		if conn, err := listener.Accept(); err == nil {
			defer func() { _ = conn.Close() }()
			quietServer(nil).serveSSH(conn, "test", signer)
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

type linkServer struct {
	port int
}

func startServer(t *testing.T, tailscale *fakeTailscale, logs io.Writer) linkServer {
	t.Helper()
	return startServerFor(t, tailscale, logs, callerIP)
}

func startServerFor(t *testing.T, tailscale *fakeTailscale, logs io.Writer, remoteIP string) linkServer {
	t.Helper()
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := remoteAddrListener{Listener: inner, remoteIP: remoteIP}
	ctx, cancel := context.WithCancel(context.Background())
	server := Server{Tailscale: tailscale, Log: log.New(logs, "", 0)}
	signer := newSigner(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.serve(ctx, listener, signer)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return linkServer{port: inner.Addr().(*net.TCPAddr).Port}
}

func TestSessionPassesBytesAndExitStatus(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses cat")
	}
	session, err := sshClient(t).NewSession()
	if err != nil {
		t.Fatal(err)
	}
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
	t.Parallel()
	client := sshClient(t)
	if _, err := client.Dial("tcp", "127.0.0.1:22"); err == nil || !strings.Contains(err.Error(), "sessions only") {
		t.Errorf("port forwarding: %v", err)
	}
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err == nil {
		t.Error("an interactive shell was accepted")
	}
	if ok, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil || ok {
		t.Errorf("keepalive: answered %v, %v; want a refusal", ok, err)
	}
}

func TestLoopbackCallerIsThisComputer(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	if !fromThisComputer(server) {
		t.Error("a connection from this computer's own address was not recognised")
	}
	if _, err := quietServer(serverTailscale()).admit(server); err == nil {
		t.Error("a caller on this computer was admitted")
	}
}

func TestAdmit(t *testing.T) {
	t.Parallel()
	broken := serverTailscale()
	broken.statusErr = errors.New("tailscale stopped")
	tests := []struct {
		name      string
		tailscale *fakeTailscale
		from      string
		admitted  bool
	}{
		{"own device", serverTailscale(), callerIP, true},
		{"someone else", serverTailscale(), strangerIP, false},
		{"tagged device", serverTailscale(), taggedIP, false},
		{"not on the tailnet", serverTailscale(), "192.0.2.9", false},
		{"tailscale down", broken, callerIP, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, b := net.Pipe()
			defer func() { _ = a.Close() }()
			defer func() { _ = b.Close() }()
			conn := addressedConn{Conn: a, local: &net.TCPAddr{IP: net.ParseIP("100.64.0.1"), Port: 2222}, remote: &net.TCPAddr{IP: net.ParseIP(tt.from), Port: 41000}}
			if _, err := quietServer(tt.tailscale).admit(conn); (err == nil) != tt.admitted {
				t.Errorf("admitted=%v, want %v (%v)", err == nil, tt.admitted, err)
			}
		})
	}
}

type addressedConn struct {
	net.Conn
	local, remote net.Addr
}

func (c addressedConn) LocalAddr() net.Addr  { return c.local }
func (c addressedConn) RemoteAddr() net.Addr { return c.remote }

func TestClientRunsThroughServer(t *testing.T) {
	t.Parallel()
	server := startServer(t, serverTailscale(), io.Discard)
	client := Client{Tailscale: clientTailscale("pc"), ConfigDir: t.TempDir(), Port: server.port}
	var out bytes.Buffer
	status, err := client.Run(context.Background(), "pc", "echo linked&& exit 3", strings.NewReader(""), &out, io.Discard)
	if err != nil || status != 3 || strings.TrimSpace(out.String()) != "linked" {
		t.Errorf("Run = %d, %v, output %q", status, err, out.String())
	}
	out.Reset()
	if status, err := client.Run(context.Background(), "pc", "echo again", strings.NewReader(""), &out, io.Discard); err != nil || status != 0 {
		t.Errorf("second run with the remembered key = %d, %v", status, err)
	}
}

func TestClientRefusals(t *testing.T) {
	t.Parallel()
	server := startServer(t, serverTailscale(), io.Discard)
	refusing := startServerFor(t, serverTailscale(), io.Discard, strangerIP)
	stopped := clientTailscale("pc")
	stopped.statusErr = errors.New("tailscale stopped")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	tests := []struct {
		name   string
		client Client
		target string
	}{
		{"caller not admitted", Client{Tailscale: clientTailscale("pc"), Port: refusing.port}, "pc"},
		{"tailscale down", Client{Tailscale: stopped, Port: server.port}, "pc"},
		{"unknown computer", Client{Tailscale: clientTailscale("pc"), Port: server.port}, "absent"},
		{"nothing listening", Client{Tailscale: clientTailscale("pc"), Port: closedPort}, "pc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.client.ConfigDir = t.TempDir()
			if _, err := tt.client.Run(context.Background(), tt.target, "echo no", strings.NewReader(""), io.Discard, io.Discard); err == nil {
				t.Error("the command ran")
			}
		})
	}
}

func TestClientRefusesChangedKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := startServer(t, serverTailscale(), io.Discard)
	client := Client{Tailscale: clientTailscale("pc"), ConfigDir: dir, Port: first.port}
	if _, err := client.Run(context.Background(), "pc", "echo first", strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	client.Port = startServer(t, serverTailscale(), io.Discard).port
	if _, err := client.Run(context.Background(), "pc", "echo impostor", strings.NewReader(""), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "different link key") {
		t.Errorf("a server with another key: %v", err)
	}
}

func TestTooManyCallersAtOnce(t *testing.T) {
	t.Parallel()
	tailscale := serverTailscale()
	tailscale.hold = make(chan struct{})
	server := startServer(t, tailscale, io.Discard)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(server.port))
	var waiting []net.Conn
	for range maxCallerChecks {
		conn, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		waiting = append(waiting, conn)
	}
	extra, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	_ = extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := extra.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("the extra caller wasn't turned away: %v", err)
	}
	close(tailscale.hold)
	for _, conn := range waiting {
		_ = conn.Close()
	}
	_ = extra.Close()
}

type failingListener struct {
	net.Listener
	failures int
}

func (l *failingListener) Accept() (net.Conn, error) {
	if l.failures > 0 {
		l.failures--
		return nil, errors.New("too many open files")
	}
	return nil, net.ErrClosed
}

func TestAcceptErrorsAreRetried(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	server := Server{Log: log.New(&logs, "", 0)}
	err := server.serve(context.Background(), &failingListener{failures: 2}, newSigner(t))
	if !errors.Is(err, net.ErrClosed) || strings.Count(logs.String(), "retrying") != 2 {
		t.Errorf("serve = %v; logs:\n%s", err, logs.String())
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if err := quietServer(serverTailscale()).withDir(dir).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want it to stop when the context ends", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "host_key")); err != nil {
		t.Errorf("no host key was saved: %v", err)
	}
	broken := serverTailscale()
	broken.statusErr = errors.New("tailscale stopped")
	if err := quietServer(broken).withDir(dir).Run(ctx); err == nil {
		t.Error("Run started without Tailscale")
	}
	file := filepath.Join(dir, "host_key")
	if err := quietServer(serverTailscale()).withDir(file).Run(ctx); err == nil {
		t.Error("Run started without a usable host key directory")
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	taken := quietServer(serverTailscale()).withDir(dir)
	taken.Port = busy.Addr().(*net.TCPAddr).Port
	if err := taken.Run(ctx); err == nil {
		t.Error("Run started on a port in use")
	}
}

func (s Server) withDir(dir string) Server {
	s.ConfigDir = dir
	return s
}

func TestLoadHostKey(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sub", "host_key")
	first, err := loadHostKey(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := loadHostKey(path)
	if err != nil || !bytes.Equal(first.PublicKey().Marshal(), again.PublicKey().Marshal()) {
		t.Errorf("the saved key wasn't reused: %v", err)
	}
	if err := os.WriteFile(path, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHostKey(path); err == nil {
		t.Error("a corrupt key was accepted")
	}
	if _, err := loadHostKey(filepath.Dir(path)); err == nil {
		t.Error("a directory was read as a key")
	}
}

func TestHandshakeFailureIsLogged(t *testing.T) {
	t.Parallel()
	var logs safeBuffer
	server := startServer(t, serverTailscale(), &logs)
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(server.port)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("not ssh\r\n"))
	_ = conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "handshake with laptop") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "handshake with laptop") {
		t.Errorf("logs:\n%s", logs.String())
	}
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestFileExists(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if !fileExists(dir) || fileExists(filepath.Join(dir, "absent")) {
		t.Error("fileExists is wrong")
	}
}

func TestOfferedCredentialsAreNotWhatAdmits(t *testing.T) {
	t.Parallel()
	server := startServer(t, serverTailscale(), io.Discard)
	key := newSigner(t)
	config := &ssh.ClientConfig{
		User:            "anyone",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(key), ssh.Password("anything")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(server.port)), config)
	if err != nil {
		t.Fatalf("a client offering a key was turned away: %v", err)
	}
	_ = client.Close()
	config.Auth = []ssh.AuthMethod{ssh.Password("anything")}
	client, err = ssh.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(server.port)), config)
	if err != nil {
		t.Fatalf("a client offering a password was turned away: %v", err)
	}
	_ = client.Close()
}

func TestClientGivesUpWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
		}
	}()
	client := Client{Tailscale: clientTailscale("pc"), ConfigDir: t.TempDir(), Port: silent.Addr().(*net.TCPAddr).Port}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := client.Run(ctx, "pc", "true", strings.NewReader(""), io.Discard, io.Discard); err == nil {
		t.Error("a server that never answered was reported as working")
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("Run took %v against a server that never answers", took)
	}
}
