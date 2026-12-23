package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func newKey(t *testing.T) ssh.PublicKey {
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
	path := filepath.Join(t.TempDir(), "sub", "known_hosts.json")
	pc, laptop := node{ID: "n1", HostName: "pc"}, node{ID: "n2", HostName: "laptop"}
	first, other := newKey(t), newKey(t)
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
