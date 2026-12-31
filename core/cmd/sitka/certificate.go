package main

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"sitka/internal/daemon"
)

const renewBefore = 20 * 24 * time.Hour // of the 30 days that a certificate lasts

// saveCertificate writes sitka.crt and sitka.key for a web server. It keeps those that
// are there if they are good for long enough, so it can run every day.
func saveCertificate(dir string, f daemon.SiteFiles) (names []string, saved bool, err error) {
	fresh, err := parse([]byte(f.Certificate))
	if err != nil {
		return nil, false, err
	}
	crt, key := filepath.Join(dir, "sitka.crt"), filepath.Join(dir, "sitka.key")
	if text, err := os.ReadFile(crt); err == nil {
		old, err := parse(text)
		_, noKey := os.Stat(key)
		if err == nil && noKey == nil && time.Until(old.NotAfter) > renewBefore && slices.Equal(old.DNSNames, fresh.DNSNames) &&
			bytes.Equal(old.AuthorityKeyId, fresh.AuthorityKeyId) {
			return old.DNSNames, false, nil
		}
	}
	return fresh.DNSNames, true, errors.Join(replace(key, f.Key, 0o600), replace(crt, f.Certificate, 0o644))
}

func parse(text []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(text)
	if block == nil {
		return nil, errors.New("not a certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// replace never leaves half a file for the web server. It keeps the owner and the
// rights of the previous one if it can, because the web server may run as another user.
func replace(path, text string, mode os.FileMode) error {
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".sitka-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Chmod(mode), sameOwner(f, path), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
