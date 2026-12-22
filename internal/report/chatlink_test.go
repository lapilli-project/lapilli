package report

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A link longer than a whole post leaves no room for any of the text: it is
// posted, for the chat to refuse, rather than cut below nothing.
func TestChatLineLinkOverTheMost(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		posts++
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(file, []byte(srv.URL), 0o600); err != nil {
		t.Fatal(err)
	}
	link := "https://lapilli.example.com/" + strings.Repeat("a", 40_000)
	for _, format := range []string{TeamsFormat, GoogleChatFormat} {
		err := Chat{File: file, Flag: "--slack-webhook-file", Format: format}.Line(context.Background(), "A task is due", link)
		if err == nil || !strings.Contains(err.Error(), "HTTP 413") {
			t.Errorf("%s: %v, want the chat's refusal", format, err)
		}
	}
	if posts != 2 {
		t.Errorf("%d posts, want 2", posts)
	}
}
