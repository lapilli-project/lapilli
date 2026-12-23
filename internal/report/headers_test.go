package report

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/verdict"
)

// A header's value a Pushgateway's gateway repeats isn't said, cut or not.
func TestPushHeaderNotSaid(t *testing.T) {
	t.Cleanup(func() { egress.SetHeaders(nil) })
	const value = "s3cret-header-value"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, strings.Repeat(".", 190)+r.Header.Get("X-Client-Id"))
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(file, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := egress.SetHeaders([]egress.Header{{Origin: egress.Origin(u), Name: "X-Client-Id", File: file}}); err != nil {
		t.Fatal(err)
	}
	err = Push(context.Background(), s.URL, &verdict.Report{}, time.Unix(1700000000, 0))
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "s3cr") {
		t.Errorf("%v", err)
	}
}
