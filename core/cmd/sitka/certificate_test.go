package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"sitka/internal/daemon"
)

func TestSaveCertificate(t *testing.T) {
	make := func(left time.Duration, issuer string, names ...string) daemon.SiteFiles {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: names, NotAfter: time.Now().Add(left), AuthorityKeyId: []byte(issuer)}
		raw, err := x509.CreateCertificate(rand.Reader, c, &x509.Certificate{SubjectKeyId: []byte(issuer)}, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		private, _ := x509.MarshalPKCS8PrivateKey(key)
		return daemon.SiteFiles{Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})), Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}))}
	}
	dir := t.TempDir()
	const day = 24 * time.Hour
	for _, c := range []struct {
		name  string
		files daemon.SiteFiles
		saved bool
	}{
		{"first", make(30*day, "a", "git.office.sitka"), true},
		{"nothing new", make(30*day, "a", "git.office.sitka"), false},
		{"another name", make(30*day, "a", "git.office.sitka", "wiki.office.sitka"), true},
		{"another authority", make(19*day, "b", "git.office.sitka", "wiki.office.sitka"), true},
		{"the old one ends soon", make(30*day, "b", "git.office.sitka", "wiki.office.sitka"), true},
	} {
		names, saved, err := saveCertificate(dir, c.files)
		if err != nil || saved != c.saved || len(names) == 0 {
			t.Fatalf("%s: %v %v %v", c.name, names, saved, err)
		}
		if key, _ := os.ReadFile(filepath.Join(dir, "sitka.key")); (string(key) == c.files.Key) != c.saved {
			t.Errorf("%s: the key does not match", c.name)
		}
	}
	if fi, _ := os.Stat(filepath.Join(dir, "sitka.key")); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("others can read the key: %v", fi.Mode())
	}
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Errorf("files are left: %v", files)
	}
}
