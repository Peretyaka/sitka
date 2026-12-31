package daemon

import (
	"crypto/x509"
	"errors"
)

// Android lets only the user add an authority, in the settings.
func addRoot(*x509.Certificate) error {
	return errors.New("Android lets apps add no certificates: download it at the page of your account")
}

func removeRoot(*x509.Certificate) error { return nil }
