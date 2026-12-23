package link

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

// checkHostKey trusts a computer's link key the first time it is seen, by its Tailscale node, so a
// program another account starts on the link's port while the link is down is refused.
func checkHostKey(path string, peer Node, key ssh.PublicKey) error {
	known := map[string]string{}
	if saved, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(saved, &known); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	presented := string(ssh.MarshalAuthorizedKey(key))
	switch saved, ok := known[peer.ID]; {
	case ok && saved == presented:
		return nil
	case ok:
		return fmt.Errorf("%s presented a different link key than before. If herdr-link was reinstalled there, remove %q from %s", peer.HostName, peer.ID, path)
	}
	known[peer.ID] = presented
	return saveKnownHosts(path, known)
}

func saveKnownHosts(path string, known map[string]string) error {
	data, _ := json.MarshalIndent(known, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".known_hosts-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}
