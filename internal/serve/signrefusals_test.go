package serve

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tokens refused are counted by reason, and each reason is in the log once,
// however many are refused after it: one reason can't use up the log's one
// line for the others. A browser that isn't signed in, or a request with no
// token, is neither counted nor logged.
func TestTokensRefusedCountedByReason(t *testing.T) {
	parallel(t)
	s, idp := oidcServer(t, nil)
	h := s.Handler()
	var logs bytes.Buffer
	var logMu sync.Mutex
	s.log = slog.New(slog.NewTextHandler(lockedWriter{&logMu, &logs}, nil))
	token := func(mutate func(map[string]any), claims map[string]any) string {
		idp.Mutate = mutate
		defer func() { idp.Mutate = nil }()
		return idp.IDToken(claims)
	}
	expired := token(func(c map[string]any) { c["exp"] = now.Add(-time.Minute).Unix() }, claimsOf("ed@example.com"))
	badAudience := token(func(c map[string]any) { c["aud"] = "another-client" }, claimsOf("ed@example.com"))
	nameless := token(nil, map[string]any{"email_verified": true})
	admin := token(nil, claimsOf("boss@example.com", "ops"))
	call := func(auth string) {
		r := httptest.NewRequest("GET", "/api/v1/me", nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	scrape := func() map[string]string {
		r := httptest.NewRequest("GET", "/metrics", nil)
		r.Header.Set("Authorization", "Bearer "+admin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("/metrics: %d %s", w.Code, w.Body)
		}
		got := map[string]string{}
		for _, l := range strings.Split(w.Body.String(), "\n") {
			if rest, ok := strings.CutPrefix(l, `lapilli_serve_tokens_refused_total{reason="`); ok {
				name, n, _ := strings.Cut(rest, `"} `)
				got[name] = n
			}
		}
		if !strings.Contains(w.Body.String(), "# TYPE lapilli_serve_tokens_refused_total counter") ||
			!strings.Contains(w.Body.String(), "# HELP lapilli_serve_tokens_refused_total ") {
			t.Errorf("no HELP and TYPE lines:\n%s", w.Body)
		}
		return got
	}

	// Every reason has its series at 0 before any token is refused.
	if got := scrape(); len(got) != 4 || got["expired"] != "0" || got["no_name"] != "0" || got["provider"] != "0" || got["invalid"] != "0" {
		t.Fatalf("at the start: %v", got)
	}

	// Not signed in, with no token: nothing counted or logged.
	call("")
	call("")
	if got := scrape(); got["expired"] != "0" || got["invalid"] != "0" || got["no_name"] != "0" {
		t.Errorf("not signed in counted: %v", got)
	}
	if logs.Len() != 0 {
		t.Errorf("not signed in logged: %s", logs.String())
	}

	// Refused from several requests at once.
	var wg sync.WaitGroup
	for range 8 {
		for _, a := range []string{"Bearer " + expired, "Bearer " + badAudience, "Basic bm90LWEtdG9rZW4=", "Bearer " + nameless} {
			wg.Add(1)
			go func() { defer wg.Done(); call(a) }()
		}
	}
	wg.Wait()
	got := scrape()
	if got["expired"] != "8" || got["invalid"] != "16" || got["no_name"] != "8" || got["provider"] != "0" {
		t.Errorf("counts: %v, want expired 8, invalid 16, no_name 8, provider 0", got)
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	reasons := map[string]int{}
	for _, l := range lines {
		if !strings.Contains(l, `msg="refused a token; others refused for this reason are counted, not logged"`) {
			t.Errorf("a line that isn't the refusal's: %s", l)
			continue
		}
		switch {
		case strings.Contains(l, `reason="the token has expired"`):
			reasons["expired"]++
		case strings.Contains(l, `reason="the token didn't verify"`):
			reasons["invalid"]++
		case strings.Contains(l, `reason="the Authorization header holds no bearer token"`):
			reasons["header"]++
		case strings.Contains(l, `reason="the token names no one lapilli takes"`):
			reasons["no_name"]++
		}
		if strings.Contains(l, expired) || strings.Contains(l, badAudience) {
			t.Errorf("a token in the log: %s", l)
		}
	}
	// Two of them count as invalid, and each is still logged in its words.
	if len(lines) != 4 || reasons["expired"] != 1 || reasons["no_name"] != 1 || reasons["invalid"] != 1 || reasons["header"] != 1 {
		t.Errorf("logged: %v\n%s", reasons, logs.String())
	}
}

// lockedWriter is a log's destination, safe to write from requests at once.
type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}
