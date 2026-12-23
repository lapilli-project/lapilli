package egress

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// issued is a client certificate of a CA made for it: the CA, the
// certificate and its key, PEM.
func issued(t *testing.T, name string) (ca *x509.Certificate, cert, key []byte) {
	t.Helper()
	newKey := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	caKey, leafKey := newKey(), newKey()
	sign := func(c, parent *x509.Certificate, pub *ecdsa.PublicKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, c, parent, pub, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name + " CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	ca, err := x509.ParseCertificate(sign(root, root, &caKey.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		KeyUsage: x509.KeyUsageDigitalSignature, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der := sign(leaf, ca, &leafKey.PublicKey)
	k, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	return ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k})
}

func put(t *testing.T, path string, b []byte) string {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A server that asks for a certificate is given the pair as its files are at
// the handshake; one whose CAs it isn't of is given none.
func TestClientCert(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	caA, certA, keyA := issued(t, "shop-a")
	caB, certB, keyB := issued(t, "shop-b")
	_, certC, keyC := issued(t, "shop-c")
	serve := func(auth tls.ClientAuthType, cas ...*x509.Certificate) *httptest.Server {
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, c := range r.TLS.PeerCertificates {
				io.WriteString(w, c.Subject.CommonName)
			}
		}))
		pool := x509.NewCertPool()
		for _, c := range cas {
			pool.AddCert(c)
		}
		s.TLS = &tls.Config{ClientAuth: auth, ClientCAs: pool}
		s.StartTLS()
		t.Cleanup(s.Close)
		return s
	}
	wants := serve(tls.RequireAndVerifyClientCert, caA, caB)
	others := serve(tls.RequestClientCert, caB)
	bundle := append(certPEM(wants), certPEM(others)...)
	client := &http.Client{Transport: Wrap(nil)}
	get := func(url string) (string, error) {
		client.CloseIdleConnections()
		resp, err := client.Get(url)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	if err := Private(bundle, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := get(wants.URL); err == nil || strings.Count(err.Error(), "; give one with --client-cert-file and --client-key-file") != 1 {
		t.Errorf("with none: %v", err)
	}
	http.DefaultTransport = before
	dir := t.TempDir()
	cert, key := put(t, filepath.Join(dir, "tls.crt"), certA), put(t, filepath.Join(dir, "tls.key"), keyA)
	if err := Private(bundle, cert, key); err != nil {
		t.Fatal(err)
	}
	if !Trusted() || Roots() == nil {
		t.Error("the bundle isn't trusted beside the pair")
	}
	for _, c := range []struct {
		cert, key []byte
		want      string
	}{{certA, keyA, "shop-a"}, {certB, keyB, "shop-b"}} {
		put(t, cert, c.cert)
		put(t, key, c.key)
		if got, err := get(wants.URL); err != nil || got != c.want {
			t.Errorf("%s: %q %v", c.want, got, err)
		}
	}
	put(t, cert, certC)
	put(t, key, keyC)
	if got, err := get(others.URL); err != nil || got != "" {
		t.Errorf("a server of other CAs was given %q %v", got, err)
	}
	put(t, key, []byte("not-a-key-s3cret"))
	_, err := get(wants.URL)
	if err == nil || !strings.Contains(err.Error(), "--client-cert-file and --client-key-file: ") || strings.Contains(err.Error(), "s3cret") ||
		strings.Contains(err.Error(), "give one with") {
		t.Errorf("a pair that stopped reading: %v", err)
	}

	// The pair alone leaves the SDKs their own clients, and the system's roots.
	http.DefaultTransport = before
	trusting.Store(nil)
	put(t, key, keyC)
	if err := Private(nil, cert, key); err != nil {
		t.Fatal(err)
	}
	if tr := http.DefaultTransport.(*http.Transport); Trusted() || Roots() != nil || tr.TLSClientConfig.RootCAs != nil || !tr.ForceAttemptHTTP2 {
		t.Error("a pair alone trusts a bundle")
	}
}

func TestPairRefused(t *testing.T) {
	_, cert, key := issued(t, "shop-a")
	_, _, other := issued(t, "shop-b")
	dir := t.TempDir()
	file := func(name string, b []byte) string { return put(t, filepath.Join(dir, name), b) }
	c, k := file("c", cert), file("k", key)
	enc := file("enc", pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("s3cret")}))
	old := file("old", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED"}, Bytes: []byte("s3cret")}))
	for name, x := range map[string]struct{ cert, key, want string }{
		"missing":        {c, filepath.Join(dir, "none"), "no such file"},
		"encrypted":      {c, enc, "encrypted"},
		"encrypted, old": {c, old, "encrypted"},
		"another's key":  {c, file("o", other), "does not match"},
		"text":           {file("t", []byte("s3cret")), k, "PEM"},
		"bad DER":        {file("d", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("s3cret")})), k, "doesn't parse"},
		"switched":       {k, c, "switched"},
		"too big":        {file("big", make([]byte, maxPEM+1)), k, "over 1 MB"},
	} {
		if _, err := Pair(x.cert, x.key); err == nil || !strings.Contains(err.Error(), x.want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v, want %q", name, err, x.want)
		}
	}
	if _, err := Pair(c, k); err != nil {
		t.Error(err)
	}
}
