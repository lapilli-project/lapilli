package egress

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

// Headers of the user's own (--header-file URL=NAME=FILE), as a gateway
// before a server may want: each goes to its URL's origin and no other.

// Header is one --header-file: the origin it goes to (Origin), its name,
// and the file holding its value.
type Header struct{ Origin, Name, File string }

// Origin is a URL's scheme, host and port, the host in lower case and a
// default port left out.
func Origin(u *url.URL) string {
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if scheme == "http" && port == "80" || scheme == "https" && port == "443" {
		port = ""
	}
	switch {
	case port != "":
		host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

const (
	// maxValue is the most a header's file may hold.
	maxValue = 64 << 10
	// keptFor is how long a value replaced in its file is still redacted:
	// an answer to a request sent with it may come late.
	keptFor = 15 * time.Minute
)

// sentHeader is a header and the values read of its file.
type sentHeader struct {
	Header
	mu      sync.Mutex
	current string
	before  map[string]time.Time
}

var headers atomic.Pointer[[]*sentHeader]

// read reads the header's value and keeps it, to be redacted. What an
// error says never holds any of the file.
func (h *sentHeader) read() (string, error) {
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("--header-file: %s from %s: %w", h.Name, h.File, err)
	}
	f, err := os.Open(h.File)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxValue+1))
	if err != nil {
		return fail(err)
	}
	v := strings.TrimSpace(string(b))
	switch {
	case len(b) > maxValue:
		return fail(errors.New("the file is over 64 KB"))
	case v == "":
		return fail(errors.New("the file is empty"))
	case strings.IndexFunc(v, unicode.IsControl) >= 0:
		return fail(errors.New("the file holds a line break or another control character: want the header's value alone, on one line"))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if v != h.current {
		if h.current != "" {
			if h.before == nil {
				h.before = map[string]time.Time{}
			}
			h.before[h.current] = time.Now()
		}
		h.current = v
		delete(h.before, v)
	}
	return v, nil
}

// CheckHeaders reads each header's file once, and sends nothing.
func CheckHeaders(list []Header) error {
	for _, x := range list {
		if _, err := (&sentHeader{Header: x}).read(); err != nil {
			return err
		}
	}
	return nil
}

// SetHeaders has requests to each header's origin carry it, in place of
// those set before. Each file is read now, and again for each request.
func SetHeaders(list []Header) error {
	var set []*sentHeader
	for _, x := range list {
		h := &sentHeader{Header: x}
		if _, err := h.read(); err != nil {
			return err
		}
		set = append(set, h)
	}
	headers.Store(&set)
	return nil
}

func set() []*sentHeader {
	if s := headers.Load(); s != nil {
		return *s
	}
	return nil
}

// Carries reports whether requests to raw's origin carry headers.
func Carries(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	origin := Origin(u)
	return slices.ContainsFunc(set(), func(h *sentHeader) bool { return h.Origin == origin })
}

// withHeaders is req with its origin's headers, a copy when there are any.
func withHeaders(req *http.Request) (*http.Request, error) {
	all := set()
	if len(all) == 0 {
		return req, nil
	}
	origin, cloned := Origin(req.URL), false
	for _, h := range all {
		if h.Origin != origin {
			continue
		}
		v, err := h.read()
		if err != nil {
			return nil, err
		}
		if !cloned {
			req, cloned = req.Clone(req.Context()), true
		}
		req.Header.Set(h.Name, v)
	}
	return req, nil
}

// Sent are the header values that may have been sent, to any origin, to be
// taken out of what a server answered: each as its file has it, and, of a
// value of two words such as "Key abc", the second alone too. One of fewer
// than 8 characters is left, as a token that short is.
func Sent() []string {
	var out []string
	add := func(v string) {
		if len(v) >= 8 {
			out = append(out, v)
		}
		if _, rest, ok := strings.Cut(v, " "); ok && len(strings.TrimSpace(rest)) >= 8 {
			out = append(out, strings.TrimSpace(rest))
		}
	}
	for _, h := range set() {
		h.mu.Lock()
		add(h.current)
		for v, at := range h.before {
			if time.Since(at) > keptFor {
				delete(h.before, v)
				continue
			}
			add(v)
		}
		h.mu.Unlock()
	}
	slices.SortFunc(out, func(a, b string) int { return len(b) - len(a) })
	return out
}

// Redact is s without the header values sent.
func Redact(s string) string {
	for _, v := range Sent() {
		s = strings.ReplaceAll(s, v, "[redacted]")
	}
	return s
}

// cleaned is an error whose text has no header value sent.
type cleaned struct{ err error }

func (e cleaned) Error() string { return Redact(e.err.Error()) }
func (e cleaned) Unwrap() error { return e.err }

// Cleaned is err said without the header values sent, for one that holds
// what a server answered.
func Cleaned(err error) error { return cleaned{err} }
