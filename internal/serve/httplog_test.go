package serve

import (
	"bytes"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// net/http's own errors are lines of serve's log, as warnings, in its
// format: the servers' ErrorLog is the log's handler.
func TestHTTPErrorsAreLinesOfTheLog(t *testing.T) {
	parallel(t)
	for _, format := range []string{"text", "json"} {
		var b bytes.Buffer
		var h slog.Handler = slog.NewTextHandler(&b, nil)
		if format == "json" {
			h = slog.NewJSONHandler(&b, nil)
		}
		s := &Server{log: slog.New(h)}
		srv := s.backtestServer(t.Context())
		if srv.ErrorLog == nil {
			t.Fatal("the backtest port's server has no ErrorLog")
		}
		srv.ErrorLog.Printf("http: panic serving 127.0.0.1:1: %s", "boom")
		got := b.String()
		if !strings.Contains(got, "http: panic serving 127.0.0.1:1: boom") || !strings.Contains(got, "WARN") || strings.Count(got, "\n") != 1 {
			t.Errorf("%s: %q", format, got)
		}
	}
}

// Every http.Server serve makes has an ErrorLog: one that hasn't writes
// to the standard logger, plain text on stderr, whatever the format.
// A server of a port is made where a handler of serve's is given it, so
// none can be reached with a handler that panics.
func TestEveryServerHasAnErrorLog(t *testing.T) {
	parallel(t)
	files, _ := filepath.Glob("*.go")
	servers := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			sel, ok := lit.Type.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Server" || sel.X.(*ast.Ident).Name != "http" {
				return true
			}
			servers++
			named := false
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "ErrorLog" {
					named = true
				}
			}
			if !named {
				t.Errorf("%s: an http.Server with no ErrorLog", name)
			}
			return true
		})
	}
	if servers != 5 {
		t.Errorf("%d http.Servers, want 5 (the UI, metrics, jobs, notifications and backtest ports)", servers)
	}
}
