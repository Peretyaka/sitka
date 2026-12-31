package daemon

import (
	"crypto/x509"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsRoots(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	ca := newAuthority(t, func(*x509.Certificate) {})
	trusts := func(name string) bool {
		leaf := ca.site(t, name).Leaf
		_, err := leaf.Verify(x509.VerifyOptions{DNSName: name}) // asks Windows
		return err == nil
	}
	if trusts("git.office.sitka") {
		t.Fatal("trusted without the certificate")
	}
	if err := addRoot(ca.cert); err != nil {
		t.Fatal(err)
	}
	defer removeRoot(ca.cert)
	if !trusts("git.office.sitka") {
		t.Error("the certificate does not work")
	}
	if trusts("example.com") {
		t.Error("Windows does not limit the authority to its names")
	}
	if err := removeRoot(ca.cert); err != nil {
		t.Fatal(err)
	}
	if trusts("git.office.sitka") {
		t.Error("the certificate is left")
	}
	if err := removeRoot(ca.cert); err != nil {
		t.Error("removing twice:", err)
	}
}
