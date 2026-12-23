package signin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"lapilli.dev/internal/egress"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A provider's answer to the code that repeats a header sent to it
// (--header-file) is said without the value.
func TestFinishSaysNoHeader(t *testing.T) {
	_, o := newIdP(t, &clock{t0})
	const value = "a-gateway-secret"
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { egress.SetHeaders(nil) })
	if err := egress.SetHeaders([]egress.Header{{Origin: o.Issuer, Name: "X-Gate", File: file}}); err != nil {
		t.Fatal(err)
	}
	ctx, st := context.Background(), NewStart()
	if _, err := o.AuthURL(ctx, st); err != nil {
		t.Fatal(err)
	}
	o.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader("refused " + value))}, nil
	})}
	_, err := o.Finish(ctx, st, "code")
	var answered *oauth2.RetrieveError
	if err == nil || strings.Contains(err.Error(), value) || !strings.Contains(err.Error(), "refused [redacted]") || !errors.As(err, &answered) {
		t.Errorf("got %v", err)
	}
}
