package source

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/egress"
)

// The history, Loki, a ruler and Grafana behind a private CA are refused
// without --ca-file and read with it: Grafana's client too, made as the
// process starts.
func TestPrivateCA(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}))
	defer s.Close()
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	ctx := context.Background()
	at := time.Unix(1700000000, 0)
	reads := map[string]func() error{
		"--prometheus": func() error {
			h, err := Prometheus{URL: s.URL}.History(ctx, "t")
			if err != nil {
				return err
			}
			_, err = h.QueryRange(ctx, "up", at, at, time.Minute)
			return err
		},
		"--loki": func() error {
			_, err := Loki{URL: s.URL}.History("t").QueryRange(ctx, `count_over_time({a="b"}[1m])`, at, at, time.Minute)
			return err
		},
		"--ruler": func() error {
			r, err := NewRuler(s.URL+"/rules", "t")
			if err != nil {
				return err
			}
			_, _, err = r.Call(ctx, http.MethodGet, s.URL+"/rules", nil, "", Creds{}, 1<<20)
			return err
		},
		"--grafana": func() error {
			_, _, err := Grafana(ctx, s.URL, "", "t", nil)
			return err
		},
		"--grafana's history": func() error {
			_, err := GrafanaVersion(ctx, s.URL, "", "t")
			return err
		},
	}
	for name, read := range reads {
		if err := read(); err == nil || strings.Count(err.Error(), "; give its CA with --ca-file") != 1 {
			t.Errorf("%s without the CA: %v", name, err)
		}
	}
	if err := egress.Trust(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})); err != nil {
		t.Fatal(err)
	}
	for name, read := range reads {
		if err := read(); err != nil {
			t.Errorf("%s with the CA: %v", name, err)
		}
	}
}

// With a user, the token is that user's password; without one, a bearer
// token. What a server repeats of it, raw or in base64, isn't said.
func TestBasicAuth(t *testing.T) {
	const password = "s3cretpassword"
	encoded := base64.StdEncoding.EncodeToString([]byte("shop:" + password))
	var got string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "refused: password "+password+" in "+encoded)
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	at := time.Unix(1700000000, 0)
	for name, ask := range map[string]func(user string) error{
		"history": func(user string) error {
			h, err := Prometheus{URL: s.URL, TokenFile: file, User: user}.History(ctx, "t")
			if err != nil {
				return err
			}
			_, err = h.QueryRange(ctx, "up", at, at, time.Minute)
			return err
		},
		"loki": func(user string) error {
			_, err := Loki{URL: s.URL, TokenFile: file, User: user}.History("t").QueryRange(ctx, `count_over_time({a="b"}[1m])`, at, at, time.Minute)
			return err
		},
		"loki's ruler": func(user string) error {
			_, _, err := Loki{URL: s.URL, TokenFile: file, User: user}.Ruler("t", nil).Read(ctx)
			return err
		},
		"ruler": func(user string) error {
			r, err := NewRuler(s.URL, "t")
			if err != nil {
				return err
			}
			r.Reads = Creds{TokenFile: file, User: user}
			_, _, err = r.Read(ctx)
			return err
		},
		"alertmanager": func(user string) error {
			_, _, _, err := AlertmanagerAPI(ctx, s.URL+"/api/v1/alerts", "", Creds{TokenFile: file, User: user}, "t", nil)
			return err
		},
	} {
		err := ask("shop")
		if got != "Basic "+encoded {
			t.Errorf("%s with a user sent %q", name, got)
		}
		if err == nil || strings.Contains(err.Error(), password) || strings.Contains(err.Error(), encoded) {
			t.Errorf("%s: the password said: %v", name, err)
		}
		ask("")
		if got != "Bearer "+password {
			t.Errorf("%s without a user sent %q", name, got)
		}
	}
}
