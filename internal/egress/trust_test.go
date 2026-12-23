package egress

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func certPEM(s *httptest.Server) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
}

func TestBundle(t *testing.T) {
	s := httptest.NewTLSServer(http.NotFoundHandler())
	defer s.Close()
	cert := string(certPEM(s))
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	key := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	for name, c := range map[string]struct {
		in, want string
		certs    int
	}{
		"one":               {cert, "", 1},
		"two, with a note":  {"# the shop's CA\n" + cert + "\n" + cert, "", 2},
		"empty":             {"", "no certificate", 0},
		"text":              {"not a certificate", "no certificate", 0},
		"a key":             {cert + key, "private key", 0},
		"a key cut short":   {cert + key[:60], "private key", 0},
		"another block":     {cert + "-----BEGIN PUBLIC KEY-----\nYWJj\n-----END PUBLIC KEY-----\n", "isn't a certificate", 0},
		"not DER":           {"-----BEGIN CERTIFICATE-----\nYWJj\n-----END CERTIFICATE-----\n", "doesn't parse", 0},
		"cut short":         {cert + cert[:100], "doesn't parse", 0},
		"bad, then a good ": {"-----BEGIN CERTIFICATE-----\n!!!\n-----END CERTIFICATE-----\n" + cert, "doesn't parse", 0},
	} {
		got, err := Bundle([]byte(c.in))
		switch {
		case c.want == "" && (err != nil || len(got) != c.certs):
			t.Errorf("%s: %d certificates, %v", name, len(got), err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "YWJj")):
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// A server a private CA signed is refused, with how to give the CA, and
// asked once Trust has its certificate: by a client of Wrap, and by one of
// Following made before.
func TestTrust(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Proto) }))
	defer s.Close()
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	plain := &http.Client{Transport: Wrap(nil)}
	follows := &http.Client{Transport: Wrap(Following(func(tr *http.Transport) { tr.ResponseHeaderTimeout = 1e10 }))}
	own := &http.Client{Transport: Wrap(&http.Transport{})}
	for name, c := range map[string]*http.Client{"wrap": plain, "following": follows, "a transport of its own": own} {
		_, err := c.Get(s.URL)
		if err == nil {
			t.Fatalf("%s: asked without the CA", name)
		}
		want := 1
		if name == "a transport of its own" {
			want = 0
		}
		if n := strings.Count(err.Error(), "; give its CA with --ca-file"); n != want {
			t.Errorf("%s: said %d times: %v", name, n, err)
		}
	}
	if Trusted() {
		t.Error("trusted before Trust")
	}
	if err := Trust(certPEM(s)); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*http.Client{"wrap": plain, "following": follows} {
		resp, err := c.Get(s.URL)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		resp.Body.Close()
	}
	if _, err := own.Get(s.URL); err == nil {
		t.Error("a transport of its own trusts the bundle")
	}
	tr := http.DefaultTransport.(*http.Transport)
	if was := before.(*http.Transport); !Trusted() || tr.ForceAttemptHTTP2 != was.ForceAttemptHTTP2 || tr.Proxy == nil || tr.MaxIdleConns != was.MaxIdleConns {
		t.Errorf("the transport: %+v", tr)
	}
}
