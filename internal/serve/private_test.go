package serve

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The writes to a ruler and to Loki's sign in as their users.
func TestWritesUsers(t *testing.T) {
	var user, password string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ = r.BasicAuth()
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("writes-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &Server{log: slog.New(slog.DiscardHandler), cfg: Config{Changes: true,
		Ruler: s.URL, RulerUser: "reader", ChangesRulerUser: "writer", ChangesRulerToken: file,
		Loki: s.URL, LokiLoaded: true, LokiUser: "reader", ChangesLokiUser: "logs-writer", ChangesLokiToken: file}}
	ctx := context.Background()
	if err := srv.newRuler(ctx); err != nil {
		t.Fatal(err)
	}
	if err := srv.newLoki(); err != nil {
		t.Fatal(err)
	}
	if srv.ruler.Reads.User != "reader" || srv.loki.Reads.User != "reader" {
		t.Errorf("the reads' users: %q, %q", srv.ruler.Reads.User, srv.loki.Reads.User)
	}
	if _, _, err := srv.ruler.Call(ctx, http.MethodPost, s.URL+"/ns", []byte("x"), "text/plain", srv.rulerWrites, 1<<10); err != nil || user != "writer" || password != "writes-password" {
		t.Errorf("the ruler's write: %v, %q %q", err, user, password)
	}
	if _, _, err := srv.loki.Call(ctx, http.MethodPost, s.URL+"/loki/api/v1/rules/ns", []byte("x"), "text/plain", srv.lokiWrites, 1<<10); err != nil || user != "logs-writer" {
		t.Errorf("Loki's write: %v, %q", err, user)
	}
}
