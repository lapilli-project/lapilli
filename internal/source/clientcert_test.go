package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"

	"lapilli.dev/internal/cloud"
	"lapilli.dev/internal/egress"
)

// apis answers as the history, Loki, a ruler and Grafana do, once see lets
// a request by.
func apis(see func(w http.ResponseWriter, r *http.Request) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !see(w, r) {
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/provisioning/"):
			io.WriteString(w, "apiVersion: 1\ngroups: []\n")
		case r.URL.Path == "/api/frontend/settings":
			io.WriteString(w, `{"buildInfo":{"version":"13.0.0"}}`)
		case r.URL.Path == "/rules":
			io.WriteString(w, "{}")
		default:
			io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
		}
	}
}

// readers are each of the four read at base, the ruler with creds.
func readers(base string, creds Creds) map[string]func() error {
	ctx := context.Background()
	at := time.Unix(1700000000, 0)
	return map[string]func() error{
		"--prometheus": func() error {
			h, err := Prometheus{URL: base}.History(ctx, "t")
			if err != nil {
				return err
			}
			_, err = h.QueryRange(ctx, "up", at, at, time.Minute)
			return err
		},
		"--loki": func() error {
			_, err := Loki{URL: base}.History("t").QueryRange(ctx, `count_over_time({a="b"}[1m])`, at, at, time.Minute)
			return err
		},
		"--ruler": func() error {
			r, err := NewRuler(base+"/rules", "t")
			if err != nil {
				return err
			}
			code, body, err := r.Call(ctx, http.MethodGet, base+"/rules", nil, "", creds, 1<<20)
			if err == nil && code != http.StatusOK {
				err = Failed(code, body)
			}
			return err
		},
		"--grafana": func() error {
			_, _, err := Grafana(ctx, base, "", "t", nil)
			return err
		},
		"--grafana's history": func() error {
			_, err := GrafanaVersion(ctx, base, "", "t")
			return err
		},
	}
}

// A server that asks for a client certificate refuses the four without
// --client-cert-file and is read with it.
func TestClientCertReads(t *testing.T) {
	s := httptest.NewUnstartedServer(apis(func(http.ResponseWriter, *http.Request) bool { return true }))
	// Any certificate: which is sent is egress's test.
	s.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	s.StartTLS()
	defer s.Close()
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	// httptest's own pair, as a client's.
	der, err := x509.MarshalPKCS8PrivateKey(s.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if err := os.WriteFile(cert, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := egress.Trust(ca); err != nil {
		t.Fatal(err)
	}
	for name, read := range readers(s.URL, Creds{}) {
		if err := read(); err == nil || strings.Count(err.Error(), "; give one with --client-cert-file") != 1 {
			t.Errorf("%s without the pair: %v", name, err)
		}
	}
	http.DefaultTransport = before
	if err := egress.Private(ca, cert, key); err != nil {
		t.Fatal(err)
	}
	for name, read := range readers(s.URL, Creds{}) {
		if err := read(); err != nil {
			t.Errorf("%s with the pair: %v", name, err)
		}
	}
}

// --header-file's headers reach the four at their origin, unsigned beside a
// signature, and what a server repeats of one isn't said.
func TestHeaderReads(t *testing.T) {
	t.Cleanup(func() { egress.SetHeaders(nil) })
	const value = "s3cret-header-value"
	var got, signed string
	refuse := false
	s := httptest.NewServer(apis(func(w http.ResponseWriter, r *http.Request) bool {
		got, signed = r.Header.Get("X-Client-Id"), r.Header.Get("Authorization")
		if refuse {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, "refused: "+got)
		}
		return !refuse
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(file, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := egress.SetHeaders([]egress.Header{{Origin: egress.Origin(u), Name: "X-Client-Id", File: file}}); err != nil {
		t.Fatal(err)
	}
	creds := Creds{Sign: cloud.SignRequest(credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "wJalrXUtnFEMI", ""), "aps", "eu-west-1", time.Now)}
	for name, read := range readers(s.URL, creds) {
		refuse, got = false, ""
		if err := read(); err != nil || got != value {
			t.Errorf("%s: sent %q, %v", name, got, err)
		}
		if name == "--ruler" && (!strings.Contains(signed, "SignedHeaders=") || strings.Contains(signed, "x-client-id")) {
			t.Errorf("signed: %s", signed)
		}
		refuse = true
		if err := read(); err == nil || strings.Contains(err.Error(), value) {
			t.Errorf("%s: the value said: %v", name, err)
		}
	}
}
