package link

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func newPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestHostKeyTrustedOnFirstUse(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sub", "known_hosts.json")
	pc, laptop := Node{ID: "n1", HostName: "pc"}, Node{ID: "n2", HostName: "laptop"}
	first, other := newPublicKey(t), newPublicKey(t)
	if err := checkHostKey(path, pc, first); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if err := checkHostKey(path, pc, first); err != nil {
		t.Errorf("same key again: %v", err)
	}
	if err := checkHostKey(path, pc, other); err == nil {
		t.Error("a different key for the same computer was accepted")
	}
	if err := checkHostKey(path, laptop, other); err != nil {
		t.Errorf("another computer's own key: %v", err)
	}
}

func TestHostKeyFileProblems(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkHostKey(corrupt, Node{ID: "n1"}, newPublicKey(t)); err == nil {
		t.Error("a corrupt known hosts file was accepted")
	}
	if err := checkHostKey(dir, Node{ID: "n1"}, newPublicKey(t)); err == nil {
		t.Error("a directory was read as the known hosts file")
	}
	blocked := filepath.Join(dir, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkHostKey(filepath.Join(blocked, "known_hosts.json"), Node{ID: "n1"}, newPublicKey(t)); err == nil {
		t.Error("a key was saved under a file")
	}
}
