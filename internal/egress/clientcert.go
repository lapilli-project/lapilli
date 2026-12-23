package egress

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
)

// A client certificate (--client-cert-file, --client-key-file) is given in
// the TLS handshake to a server that asks for one.

// maxPEM is the most either file of the pair may be.
const maxPEM = 1 << 20

// pairFlags names both flags, for errors.
const pairFlags = "--client-cert-file and --client-key-file"

// pairing is the transport Private gave a client certificate.
var pairing atomic.Pointer[http.Transport]

// pairGiven reports whether the default transport has a client certificate.
func pairGiven() bool {
	t := pairing.Load()
	return t != nil && http.DefaultTransport == http.RoundTripper(t)
}

// Pair reads a client certificate and its key, PEM files. What an error
// says never holds any of either file.
func Pair(certFile, keyFile string) (*tls.Certificate, error) {
	read := func(path string) ([]byte, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxPEM+1))
		if err == nil && len(b) > maxPEM {
			err = fmt.Errorf("%s is over 1 MB", path)
		}
		return b, err
	}
	cert, err := read(certFile)
	if err != nil {
		return nil, err
	}
	key, err := read(keyFile)
	if err != nil {
		return nil, err
	}
	for rest := key; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(block.Headers["Proc-Type"], "ENCRYPTED") {
			return nil, errors.New("the key is encrypted: give it unencrypted")
		}
	}
	// Parsed here first: x509's own words may quote the certificate.
	for rest := cert; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			if _, err := x509.ParseCertificate(block.Bytes); err != nil {
				return nil, errors.New("a certificate of it doesn't parse")
			}
		}
	}
	// crypto/tls names what kind of PEM block it met, never its content.
	c, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// presented is the TLS config's GetClientCertificate: the files read again
// for each handshake, as a mounted Secret is rotated, and sent only when
// the server takes such a one.
func presented(certFile, keyFile string) func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	return func(asked *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		c, err := Pair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pairFlags, err)
		}
		if asked.SupportsCertificate(c) != nil {
			return &tls.Certificate{}, nil
		}
		return c, nil
	}
}

// unsent is a TLS failure of a server that asked for a certificate none
// was given for, said with how to give one.
type unsent struct{ err error }

func (e unsent) Error() string {
	return e.err.Error() + "; give one with " + pairFlags
}
func (e unsent) Unwrap() error { return e.err }

// pairHinted says how to give a client certificate where none was.
func pairHinted(err error) error {
	var said unsent
	if strings.Contains(err.Error(), "tls: certificate required") && !pairGiven() && !errors.As(err, &said) {
		return unsent{err}
	}
	return err
}
