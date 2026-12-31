package daemon

import (
	"bytes"
	"crypto/x509"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openRoots opens the trusted authorities of the computer. Chrome, Edge and Firefox use them.
func openRoots() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("ROOT")
	if err != nil {
		return 0, err
	}
	return windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0, windows.CERT_SYSTEM_STORE_LOCAL_MACHINE, uintptr(unsafe.Pointer(name)))
}

func addRoot(c *x509.Certificate) error {
	store, err := openRoots()
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(store, 0)
	cert, err := windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING|windows.PKCS_7_ASN_ENCODING, &c.Raw[0], uint32(len(c.Raw)))
	if err != nil {
		return err
	}
	defer windows.CertFreeCertificateContext(cert)
	return windows.CertAddCertificateContextToStore(store, cert, windows.CERT_STORE_ADD_REPLACE_EXISTING, nil)
}

func removeRoot(c *x509.Certificate) error {
	store, err := openRoots()
	if err != nil {
		return err
	}
	defer windows.CertCloseStore(store, 0)
	var cert *windows.CertContext
	for {
		cert, err = windows.CertEnumCertificatesInStore(store, cert) // frees the previous one
		if errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) {
			return nil
		}
		if err != nil {
			return err
		}
		if bytes.Equal(unsafe.Slice(cert.EncodedCert, cert.Length), c.Raw) {
			return windows.CertDeleteCertificateFromStore(cert) // frees it too
		}
	}
}
