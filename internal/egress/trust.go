package egress

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
)

// A bundle (--ca-file) is the certificates of private CAs, trusted beside
// the system's for the HTTPS requests lapilli makes.

// trusting is the transport Trust put in place of Go's default.
var trusting atomic.Pointer[http.Transport]

// Trusted reports whether Trust's transport is the default one: what an
// SDK's client is given then is Client, so that its requests trust the
// bundle too.
func Trusted() bool {
	t := trusting.Load()
	return t != nil && http.DefaultTransport == http.RoundTripper(t)
}

// Roots are the certificates Trust's transport trusts, the bundle's beside
// the system's, a copy to add to; nil when it isn't the default.
func Roots() *x509.CertPool {
	if t := trusting.Load(); t != nil && Trusted() {
		return t.TLSClientConfig.RootCAs.Clone()
	}
	return nil
}

// Bundle reads a PEM bundle: one certificate or more, and nothing else in
// blocks. What an error says never holds any of the file.
func Bundle(b []byte) ([]*x509.Certificate, error) {
	// Counted, as pem.Decode passes over a block it can't read to the next.
	begins := strings.Count(string(b), "-----BEGIN ")
	var certs []*x509.Certificate
	blocks := 0
	for rest := b; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		blocks++
		if strings.Contains(block.Type, "PRIVATE KEY") {
			return nil, errors.New("it holds a private key, so it is likely the wrong file: give the CA's certificates alone")
		}
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("its block %d isn't a certificate", blocks)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("its block %d doesn't parse as a certificate", blocks)
		}
		certs = append(certs, c)
	}
	switch {
	case strings.Contains(string(b), "PRIVATE KEY-----"):
		return nil, errors.New("it holds a private key, so it is likely the wrong file: give the CA's certificates alone")
	case begins > blocks:
		return nil, errors.New("it holds a block that doesn't parse")
	case len(certs) == 0:
		return nil, errors.New("it holds no certificate: want a PEM file, -----BEGIN CERTIFICATE-----")
	}
	return certs, nil
}

// Trust is Private with a bundle alone.
func Trust(bundle []byte) error { return Private(bundle, "", "") }

// Private has the default transport trust the bundle's certificates beside
// the system's, when a bundle is given, and give the client certificate of
// certFile and keyFile to a server that asks, when those are, keeping its
// other settings. Call it once, at start, before any request: the bundle
// isn't read again, the pair is, for each handshake.
func Private(bundle []byte, certFile, keyFile string) error {
	var certs []*x509.Certificate
	if bundle != nil {
		var err error
		if certs, err = Bundle(bundle); err != nil {
			return err
		}
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return errors.New("the default transport can't be given certificates")
	}
	t := base.Clone()
	if t.TLSClientConfig == nil {
		t.TLSClientConfig = &tls.Config{}
	}
	if certs != nil {
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		for _, c := range certs {
			pool.AddCert(c)
		}
		t.TLSClientConfig.RootCAs = pool
	}
	if certFile != "" {
		t.TLSClientConfig.GetClientCertificate = presented(certFile, keyFile)
	}
	http.DefaultTransport = t
	if certs != nil {
		trusting.Store(t)
	}
	if certFile != "" {
		pairing.Store(t)
	}
	return nil
}

// unknownCA is a TLS failure of a certificate no trusted CA signed, said
// with how to give the CA.
type unknownCA struct{ err error }

func (e unknownCA) Error() string { return e.err.Error() + "; give its CA with --ca-file" }
func (e unknownCA) Unwrap() error { return e.err }

// hinted says how to give the CA of a certificate err didn't know.
func hinted(err error) error {
	var unknown x509.UnknownAuthorityError
	var said unknownCA
	if errors.As(err, &unknown) && !errors.As(err, &said) {
		return unknownCA{err}
	}
	return err
}
