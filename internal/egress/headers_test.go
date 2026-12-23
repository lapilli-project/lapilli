package egress

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://Prom.Example.com/api?x=1":  "https://prom.example.com",
		"HTTPS://prom.example.com:443/":     "https://prom.example.com",
		"http://prom.example.com:80":        "http://prom.example.com",
		"https://prom.example.com:80":       "https://prom.example.com:80",
		"http://[2001:db8::1]:9090/a":       "http://[2001:db8::1]:9090",
		"https://[2001:DB8::1]:443":         "https://[2001:db8::1]",
		"https://user:pw@prom.example.com/": "https://prom.example.com",
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := Origin(u); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// A header goes to its origin alone, on a copy of the request, read again
// for each; what was sent is redacted, the value before a rotation too.
func TestHeaders(t *testing.T) {
	t.Cleanup(func() { headers.Store(nil) })
	got := map[string][]string{}
	var mu sync.Mutex
	handler := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			got[name] = append(got[name], r.Header.Get("X-Client-Id"))
			if to := r.URL.Query().Get("to"); to != "" {
				http.Redirect(w, r, to, http.StatusFound)
			}
		})
	}
	s, other := httptest.NewServer(handler("shop")), httptest.NewServer(handler("other"))
	defer s.Close()
	defer other.Close()
	file := put(t, filepath.Join(t.TempDir(), "id"), []byte("  first-s3cret-value\n"))
	u, _ := url.Parse(s.URL)
	if err := SetHeaders([]Header{{Origin(u), "X-Client-Id", file}}); err != nil {
		t.Fatal(err)
	}
	// Following redirects, as no client of lapilli's does.
	client := &http.Client{Transport: Wrap(nil), Timeout: time.Minute}
	ask := func(c *http.Client, to string) *http.Request {
		req, err := http.NewRequest(http.MethodGet, to, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return req
	}
	if req := ask(client, s.URL); len(req.Header) != 0 {
		t.Errorf("the caller's request: %v", req.Header)
	}
	ask(client, other.URL) // the same host, another port
	ask(client, s.URL+"?to="+url.QueryEscape(other.URL))
	put(t, file, []byte("Key second-s3cret-value"))
	ask(client, s.URL)
	ask(&http.Client{Transport: Wrap(&http.Transport{})}, s.URL) // a transport of the caller's own
	want := map[string][]string{"shop": {"first-s3cret-value", "first-s3cret-value", "Key second-s3cret-value", ""}, "other": {"", ""}}
	for name, w := range want {
		if !slices.Equal(got[name], w) {
			t.Errorf("%s got %q, want %q", name, got[name], w)
		}
	}
	echo := "first-s3cret-value, Key second-s3cret-value and second-s3cret-value"
	if said := Redact(echo); strings.Contains(said, "s3cret") {
		t.Errorf("redacted: %s", said)
	}
	// Past the time kept, the old value is let go.
	(*headers.Load())[0].before["first-s3cret-value"] = time.Now().Add(-keptFor - time.Second)
	if slices.Contains(Sent(), "first-s3cret-value") {
		t.Error("an old value is kept")
	}
	// A file that stops reading fails that request, with no value said.
	for name, content := range map[string]string{"empty": " \n", "two lines": "s3cret\ns3cret", "a control": "s3c\x01ret"} {
		put(t, file, []byte(content))
		_, err := client.Get(s.URL)
		if err == nil || !strings.Contains(err.Error(), "--header-file: X-Client-Id from "+file) || strings.Contains(err.Error(), "s3c") {
			t.Errorf("%s: %v", name, err)
		}
		if err := CheckHeaders([]Header{{Origin(u), "X-Client-Id", file}}); err == nil {
			t.Errorf("%s: taken at start", name)
		}
	}
	os.Remove(file)
	if _, err := client.Get(s.URL); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("gone: %v", err)
	}
}

// Read and rotated at once, for -race.
func TestHeadersAtOnce(t *testing.T) {
	t.Cleanup(func() { headers.Store(nil) })
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	dir := t.TempDir()
	file := put(t, filepath.Join(dir, "id"), []byte("value-000000"))
	u, _ := url.Parse(s.URL)
	if err := SetHeaders([]Header{{Origin(u), "X-Client-Id", file}}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: Wrap(nil)}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			next := put(t, filepath.Join(dir, strings.Repeat("n", i+1)), []byte("value-"+strings.Repeat("1", i+6)))
			os.Rename(next, file)
			if resp, err := client.Get(s.URL); err == nil {
				resp.Body.Close()
			} else {
				t.Error(err)
			}
			Redact("value-000000")
		})
	}
	wg.Wait()
}
