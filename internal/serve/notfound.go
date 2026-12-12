package serve

import (
	"bytes"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"lapilli.dev/internal/ledger"
)

// noPage is a request to an address no page is at: a not found, as every
// missing thing is.
type noPage struct{}

func (noPage) Error() string        { return "no such page" }
func (noPage) Is(target error) bool { return target == ledger.ErrNotFound }

// errorView is what the error page shows. Heading, when set, is the page's
// title instead of the status code; Links are where to go from here.
type errorView struct {
	Code    int
	Err     string
	Heading string
	Links   []errLink
	// Help are more lines under a refusal: who to ask.
	Help []string
}

// errLink is a link on the error page: Name a message to translate.
type errLink struct{ Href, Name string }

// absent is a thing the address names that isn't there: what it was asked
// for, as a message and its argument, where to look instead, and the list
// page it is an item of, for the breadcrumb (none for an address no page is
// at: its crumb is Not found alone).
type absent struct {
	msg, arg string
	list     string
	links    []errLink
}

// itemPages are the pages of one item of a list, by the first part of their
// address: the list page they are an item of, and what to say when one
// isn't there. A rule's page is asked by its name, the rest by their id.
var itemPages = map[string]struct{ list, msg string }{
	"rules":     {"rules", "No rule named %s. It may have been renamed or deleted."},
	"incidents": {"incidents", "No incident %s. It may have been deleted."},
	"proposals": {"proposals", "No proposal %s."},
	"tasks":     {"tasks", "No task %s."},
	"windows":   {"windows", "No quiet window %s."},
	"marked":    {"marked", "No marked window %s."},
	"reports":   {"reports", "No report %s."},
}

// absentOf is what a request that found nothing asked for: the item its
// address names, or, for an address no page is at, that. ok is false for a
// request that isn't for a page (an API call, a write).
func absentOf(r *http.Request, err error) (absent, bool) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return absent{}, false
	}
	if errors.As(err, new(noPage)) {
		return absent{msg: "There is no page at %s.", arg: r.URL.Path, list: "", links: []errLink{
			{"/", "Back to the overview"}, {"/search", "Search"}}}, true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return absent{}, false
	}
	first, rest, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	it, known := itemPages[first]
	if !known || !ok || rest == "" || !errors.Is(err, ledger.ErrNotFound) {
		return absent{}, false
	}
	a := absent{msg: it.msg, arg: rest, list: it.list}
	list := crumbsOf[it.list]
	if first == "rules" {
		a.links = []errLink{{"/search?q=" + url.QueryEscape(rest), "Search for it"}, {list.Href, list.Name}, {"/orphans", "Cleanup"}}
	} else {
		a.links = []errLink{{list.Href, list.Name}}
	}
	return a, true
}

// unrouted answers a request no page is at, a GET, in the frame: the mux's
// own answer, "404 page not found", was a bare line. Every other answer the
// mux gives (a redirect, a 405 for a path with another method) stands.
func (s *Server) unrouted(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" || r.Method != http.MethodGet && r.Method != http.MethodHead {
			mux.ServeHTTP(w, r)
			return
		}
		rec := &heldAnswer{h: http.Header{}, code: http.StatusOK}
		mux.ServeHTTP(rec, r)
		if rec.code != http.StatusNotFound {
			maps.Copy(w.Header(), rec.h)
			w.WriteHeader(rec.code)
			w.Write(rec.body.Bytes())
			return
		}
		s.oops(w, r, noPage{})
	})
}

// heldAnswer is an answer kept to be given, or not.
type heldAnswer struct {
	h    http.Header
	code int
	body bytes.Buffer
}

func (a *heldAnswer) Header() http.Header         { return a.h }
func (a *heldAnswer) WriteHeader(code int)        { a.code = code }
func (a *heldAnswer) Write(b []byte) (int, error) { return a.body.Write(b) }

// kinds are what a route is for, by the first part of its
// address, to say what isn't there: ledger.ErrNotFound says "no such
// incident" for every kind.
var kinds = map[string]string{
	"incidents": "incident", "proposals": "proposal", "changes": "proposal", "tasks": "task",
	"windows": "quiet window", "marked": "marked window", "reports": "report", "teams": "team",
	"roles": "role", "comments": "comment",
}

// absentKind is what a route, under /api/v1 or a page's form, found nothing
// of, as "no such KIND", or "" for a route it doesn't know. The drafts of expectations and
// a task's comment are told apart from the first part alone.
func absentKind(path string) string {
	parts := strings.Split(strings.TrimPrefix(strings.TrimPrefix(path, "/api/v1"), "/"), "/")
	switch {
	case len(parts) >= 2 && (parts[0] == "expectations" && parts[1] == "drafts" || parts[0] == "changes" && parts[1] == "expectations"):
		return "no such draft"
	case len(parts) >= 4 && parts[0] == "tasks" && parts[2] == "comments":
		return "no such task or comment"
	}
	if k, ok := kinds[parts[0]]; ok {
		return "no such " + k
	}
	return ""
}
