package link

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

// checkHostKey trusts a computer's link key the first time it is seen, by its Tailscale node, so a
// program another account starts on the link's port while the link is down is refused. Each
// computer's key is its own file in dir, created only if absent, so two first connections at once
// can't overwrite each other.
func checkHostKey(dir string, peer Node, key ssh.PublicKey) error {
	if !validNodeID(peer.ID) {
		return fmt.Errorf("%s has no usable Tailscale node ID", peer.HostName)
	}
	path := filepath.Join(dir, peer.ID)
	presented := ssh.MarshalAuthorizedKey(key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = file.Write(presented)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		return err
	}
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(saved, presented) {
		return fmt.Errorf("%s presented a different link key than before. If herdr-link was reinstalled there, delete %s", peer.HostName, path)
	}
	return nil
}

func validNodeID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\:`)
}
