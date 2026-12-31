//go:build !android

package daemon

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// stores are the places for certificates that the administrator of a system adds, and
// the commands that apply them. The unit sitkad.service lets us write there.
var stores = []struct{ dir, command string }{
	{"/etc/pki/ca-trust/source/anchors", "update-ca-trust"},        // Fedora and relatives
	{"/usr/local/share/ca-certificates", "update-ca-certificates"}, // Debian, Ubuntu
}

func updateRoots(change func(dir string) error) error {
	for _, s := range stores {
		command, err := exec.LookPath(s.command)
		if err != nil {
			continue
		}
		if err := change(s.dir); err != nil {
			return err
		}
		if out, err := exec.Command(command).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", s.command, err, out)
		}
		return nil
	}
	return errors.New("sitkad cannot add certificates on this system: download the certificate at the page /account/ of the server and add it by hand")
}

func addRoot(c *x509.Certificate) error {
	text := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	err := updateRoots(func(dir string) error { return os.WriteFile(filepath.Join(dir, rootFile(c)), text, 0o644) })
	if err != nil {
		_ = removeRoot(c)
	}
	return err
}

func removeRoot(c *x509.Certificate) error {
	return updateRoots(func(dir string) error {
		if err := os.Remove(filepath.Join(dir, rootFile(c))); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}
