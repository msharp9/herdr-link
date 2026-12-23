package link

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"sync"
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
	dir := filepath.Join(t.TempDir(), "known_hosts")
	pc, laptop := Node{ID: "n1", HostName: "pc"}, Node{ID: "n2", HostName: "laptop"}
	first, other := newPublicKey(t), newPublicKey(t)
	if err := checkHostKey(dir, pc, first); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if err := checkHostKey(dir, pc, first); err != nil {
		t.Errorf("same key again: %v", err)
	}
	if err := checkHostKey(dir, pc, other); err == nil {
		t.Error("a different key for the same computer was accepted")
	}
	if err := checkHostKey(dir, laptop, other); err != nil {
		t.Errorf("another computer's own key: %v", err)
	}
}

func TestFirstConnectionsAtOnceKeepEveryKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var wg sync.WaitGroup
	for _, id := range []string{"n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8"} {
		key := newPublicKey(t)
		wg.Go(func() {
			if err := checkHostKey(dir, Node{ID: id}, key); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		})
	}
	wg.Wait()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 8 {
		t.Errorf("kept %d keys of 8: %v", len(entries), err)
	}
}

func TestHostKeyProblems(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, id := range []string{"", "..", "../escape", `a\b`} {
		if err := checkHostKey(dir, Node{ID: id}, newPublicKey(t)); err == nil {
			t.Errorf("node ID %q was used as a file name", id)
		}
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkHostKey(file, Node{ID: "n1"}, newPublicKey(t)); err == nil {
		t.Error("a key was saved under a file")
	}
	if err := os.Mkdir(filepath.Join(dir, "n2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkHostKey(dir, Node{ID: "n2"}, newPublicKey(t)); err == nil {
		t.Error("a directory was read as a saved key")
	}
}
