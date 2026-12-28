package serve

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"html/template"
	"io"
	"io/fs"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/signin"
	"lapilli.dev/internal/verdict"
)

//go:embed templates/*.html static/*
var files embed.FS

// The font and its licence: Go knows neither type, and an image without
// /etc/mime.types would send them as anything.
func init() {
	mime.AddExtensionType(".woff2", "font/woff2")
	mime.AddExtensionType(".txt", "text/plain; charset=utf-8")
}

var pages = template.Must(template.New("").Funcs(funcs).Funcs(offFuncs).Funcs(flowFuncs).Funcs(filterFuncs).ParseFS(files, "templates/*.html"))

// Handler is the web UI, the API and the metrics.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	assets, _ := fs.Sub(files, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", immutable(http.FileServerFS(assets))))
	// The UI's port answers anyone, whatever the host: its readiness says
	// no more than ok.
	s.checks(mux, false)

	page := func(name string, view func(*http.Request) (any, error)) http.HandlerFunc {
		worked := func(w http.ResponseWriter, r *http.Request) {
			// A page worked out, not kept already: a few at a time. The
			// turn is given back once it is rendered (render), before it
			// goes to the network.
			tn, err := s.renderTurn(r.Context())
			if err != nil {
				s.oops(w, r, err)
				return
			}
			defer tn.give()
			r = r.WithContext(context.WithValue(r.Context(), turnKey{}, tn))
			// The page context, read once; the view reads the reader's own
			// team as team= when it was taken for them.
			r, vr := s.withContext(r, name)
			v, err := view(vr)
			var to redirect
			if errors.As(err, &to) {
				http.Redirect(w, r, to.to, http.StatusSeeOther)
				return
			}
			if err != nil {
				s.oops(w, r, err)
				return
			}
			s.render(w, r, name, v)
		}
		h := s.cached(worked)
		return func(w http.ResponseWriter, r *http.Request) {
			// A query past maxQuery is refused before anything is read
			// for it.
			if len(r.URL.RawQuery) > maxQueryOf(name, r) {
				s.oops(w, r, errLongQuery)
				return
			}
			// A page that reads only some of its query is asked, and
			// cached, by them alone, in one order.
			if canon := readsOf[name]; canon != nil {
				r = r.Clone(r.Context())
				q := r.URL.Query()
				// A team no one has is all teams, as the page reads it:
				// another name mustn't make it worked out again.
				if vs, ok := q["team"]; ok && vs[0] != "" {
					if o, err := s.owners(r.Context()); err == nil {
						if _, ok := o.team(vs[0]); !ok {
							q.Set("team", "")
						}
					}
				}
				// A "?" with nothing after it is no query either.
				r.URL.RawQuery, r.URL.ForceQuery = canon(q), false
			}
			if freshPage(name, r) {
				w.Header().Set("Cache-Control", "no-store")
				worked(w, r)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /{$}", page("overview", s.overview))
	mux.HandleFunc("GET /rules", page("rules", s.rulesList))
	mux.HandleFunc("GET /rules/{name...}", page("rule", s.rulePage))
	mux.HandleFunc("GET /incidents", page("incidents", s.incidentsList))
	mux.HandleFunc("GET /incidents/{id...}", page("incident", s.incidentPage))
	mux.HandleFunc("GET /firings", page("firings", s.firingsPage))
	s.firingRoutes(mux, page)
	mux.HandleFunc("GET /settings", page("settings", s.settingsPage))
	mux.HandleFunc("GET /settings.yaml", s.settingsYAML)
	mux.HandleFunc("GET /config.yaml", s.configYAML)
	mux.HandleFunc("GET /runs", page("runs", s.runsPage))
	mux.HandleFunc("GET /manage", page("manage", s.managePage))
	mux.HandleFunc("GET /outcomes", page("outcomes", s.outcomesPage))
	mux.HandleFunc("GET /goals", page("goals", s.goalsPage))
	mux.HandleFunc("POST /goals/task", s.teamWrite(s.postGoalTask))
	s.goalRoutes(mux, page)
	mux.HandleFunc("POST /expectations/task", s.teamWrite(s.postExpectTask))
	s.draftRoutes(mux)
	mux.HandleFunc("GET /search", page("search", s.searchPage))
	mux.HandleFunc("GET /lang", chooseLang)
	s.workRoutes(mux, page)
	s.markedRoutes(mux, page)
	s.reportRoutes(mux, page)
	s.rolesRoutes(mux, page)
	s.orphansRoutes(mux, page)
	s.notificationsRoutes(mux, page)
	s.changesRoutes(mux, page)
	s.signInRoutes(mux, page)
	s.auditRoutes(mux, page)

	mux.HandleFunc("POST /incidents", s.write(s.postIncident))
	mux.HandleFunc("POST /incidents/{id}/delete", s.write(s.deleteIncident))
	mux.HandleFunc("POST /incidents/{id}/decide", s.write(s.decide))
	mux.HandleFunc("POST /incidents/{id}/backtest", s.teamWrite(s.postIncidentBacktest))
	mux.HandleFunc("POST /firings/{id}/real", s.write(s.real))
	s.bulkRoutes(mux)
	s.verdictRoutes(mux)
	mux.HandleFunc("POST /settings", s.admin(s.postSettings))
	mux.HandleFunc("POST /settings/impact", s.admin(s.postImpact))
	mux.HandleFunc("POST /settings/depends", s.admin(s.postDepends))
	mux.HandleFunc("POST /settings/signals", s.admin(s.postSignal))
	mux.HandleFunc("POST /settings/signals/again", s.admin(s.postSignalAgain))
	mux.HandleFunc("POST /settings/impact-rules", s.admin(s.postEntries))
	mux.HandleFunc("POST /settings/given-back", s.admin(s.postKeepGivenBack))
	mux.HandleFunc("GET /api/v1/me", s.me)

	mux.HandleFunc("GET /api/v1/report", s.report)
	mux.HandleFunc("GET /api/v1/rules", s.cached(s.apiRules))
	mux.HandleFunc("GET /api/v1/expectations", s.cached(s.apiExpectations))
	mux.HandleFunc("GET /api/v1/incidents", s.cached(s.apiIncidents))
	mux.HandleFunc("POST /api/v1/incidents", s.write(s.apiPutIncident))
	mux.HandleFunc("PUT /api/v1/incidents/{id}", s.write(s.apiPutIncident))
	mux.HandleFunc("DELETE /api/v1/incidents/{id}", s.write(s.apiDeleteIncident))
	mux.HandleFunc("GET /api/v1/runs", s.cached(s.apiRuns))
	mux.HandleFunc("GET /api/v1/sources", s.apiSourcesOf())
	mux.HandleFunc("GET /api/v1/settings", s.cached(s.apiSettings))
	mux.HandleFunc("GET /api/v1/outcomes", s.cached(s.apiOutcomes))
	mux.HandleFunc("GET /api/v1/summary", s.apiSummary)
	mux.Handle("/mcp", s.mcpHandler())

	cop := http.NewCrossOriginProtection()
	return s.renames(s.routeRenames, mux, s.hosts(s.fresh(headers(s.signedIn(gzipped(cop.Handler(s.unrouted(mux))))))))
}

// fresh reads, before a request is answered, what other replicas wrote
// since this one last did (ledger.Refresh), so that what a request shows
// holds every write made before it was asked, on whichever replica: a
// round trip to the database, with replicas. The health checks and the
// static files need none, nor does a malformed link (refusedLink).
func (s *Server) fresh(h http.Handler) http.Handler {
	if !s.l.Shared() {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; p != "/healthz" && p != "/readyz" && !strings.HasPrefix(p, "/static/") && !s.refusedLink(r) {
			// One that fails says nothing more than the request's own reads
			// will: it is answered from what this replica has.
			s.l.Refresh(r.Context())
		}
		h.ServeHTTP(w, r)
	})
}

// hosts answers only requests to a host name this server answers to. A
// page elsewhere can point a name of its own at this server (DNS
// rebinding): the browser then takes the server for the page's own site,
// and lets the page read it and write to it, through the cross-origin
// check. The health checks are answered whatever the name.
func (s *Server) hosts(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && !s.hostOK(r.Host, loopback(r.RemoteAddr)) {
			if s.refused.CompareAndSwap(false, true) {
				s.log.Warn("refused a request to a host name lapilli serve doesn't answer to; if it is yours, give it in --allowed-hosts or --external-url", "host", r.Host)
			}
			http.Error(w, "lapilli serve doesn't answer to this host name: give it in --allowed-hosts or --external-url", http.StatusMisdirectedRequest)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// hostOK reports whether the server answers to a host name: an address (as
// a pod's is reached), localhost or a name under .localhost; a name without
// dots or under .internal, .svc or .cluster.local, which a page elsewhere
// can't make a browser look up to here, unless the request came over
// loopback (from this machine, a port-forward, a sidecar), where someone
// with a hand in the company's or the cluster's names could; --external-url's
// name; and those given in --allowed-hosts.
func (s *Server) hostOK(hostport string, loopback bool) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	switch {
	case host == "":
		return false
	case net.ParseIP(host) != nil, host == "localhost", strings.HasSuffix(host, ".localhost"):
		return true
	case !loopback && !strings.Contains(host, "."):
		return true
	}
	for _, suffix := range []string{".internal", ".svc", ".cluster.local"} {
		if !loopback && strings.HasSuffix(host, suffix) {
			return true
		}
	}
	if u, err := url.Parse(s.cfg.ExternalURL); err == nil && strings.EqualFold(u.Hostname(), host) {
		return true
	}
	for _, a := range s.cfg.AllowedHosts {
		if a == "*" || strings.EqualFold(strings.TrimSuffix(a, "."), host) {
			return true
		}
	}
	return false
}

// loopback reports whether a request came from this machine.
func loopback(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// pageRenders is how many pages are worked out at once, those not kept
// already: a page of two thousand rules takes tens of megabytes while it
// is, and forty of them at once a gigabyte. Another waits its turn up to
// renderWait, then is answered 503, to try again. The API, MCP, the health
// checks, the metrics and the ports that take notifications and copies
// aren't pages, and don't wait.
const pageRenders = 8

var renderWait = 10 * time.Second

// errPagesBusy is a page that waited renderWait for its turn.
var errPagesBusy = errors.New("the server is busy with many pages at once: try again in a few seconds")

// turn is a page's turn to be worked out (pageRenders), held while it is:
// given back once it is rendered, before it goes to the network, which a
// reader who doesn't read can make take minutes; or when the request ends;
// and, while the page waits for the heavy turn (busy), given back and taken
// again.
type turn struct {
	mu   sync.Mutex
	of   chan struct{} // the turns it is one of, nil for none
	held bool
}

// turnKey is the context key a page's turn is kept under.
type turnKey struct{}

// turnOf is the turn the request whose context ctx is holds, nil for none.
func turnOf(ctx context.Context) *turn {
	t, _ := ctx.Value(turnKey{}).(*turn)
	return t
}

// give gives the turn back, once.
func (t *turn) give() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held {
		<-t.of
		t.held = false
	}
}

// take takes the turn again, given back, waiting for one up to renderWait.
func (t *turn) take(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held || t.of == nil {
		return nil
	}
	w := time.NewTimer(renderWait)
	defer w.Stop()
	select {
	case t.of <- struct{}{}:
		t.held = true
		return nil
	case <-w.C:
		return errPagesBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

// renderTurn takes a turn to work out a page, waiting for one up to
// renderWait.
func (s *Server) renderTurn(ctx context.Context) (*turn, error) { return takeTurn(ctx, s.renders) }

// takeTurn takes one of the turns of, waiting for one up to renderWait; nil
// is no turns, and one needn't be taken.
func takeTurn(ctx context.Context, of chan struct{}) (*turn, error) {
	if of == nil {
		return &turn{}, nil
	}
	select {
	case of <- struct{}{}:
		return &turn{of: of, held: true}, nil
	default:
	}
	t := time.NewTimer(renderWait)
	defer t.Stop()
	select {
	case of <- struct{}{}:
		return &turn{of: of, held: true}, nil
	case <-t.C:
		return nil, errPagesBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// errBusy is a heavy request that found another taking its turn.
var errBusy = errors.New("the server is busy with another large request: try again in a minute")

// busy takes the turn for a heavy request, waiting for it up to thirty
// seconds; the func it returns gives the turn back. A page waiting for it
// holds no turn to be worked out (renderTurn) meanwhile: its turn is given
// back while it waits, and taken again once this one is, so that pages
// waiting for heavy work never keep others from being worked out.
func (s *Server) busy(ctx context.Context) (func(), error) {
	give := func() { <-s.heavy }
	select {
	case s.heavy <- struct{}{}:
		return give, nil
	default:
	}
	tn := turnOf(ctx)
	if tn != nil {
		tn.give()
	}
	heavyWaiting.Add(1)
	defer heavyWaiting.Add(-1)
	t := time.NewTimer(busyWait)
	defer t.Stop()
	select {
	case s.heavy <- struct{}{}:
	case <-t.C:
		return nil, errBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if tn != nil {
		if err := tn.take(ctx); err != nil {
			give()
			return nil, err
		}
	}
	return give, nil
}

// heavyWaiting counts the requests waiting for the heavy turn, for tests.
var heavyWaiting atomic.Int64

// checks are the health checks and the metrics, which a second listener
// (--metrics-listen) serves alone: a NetworkPolicy can then let Prometheus
// reach them, and no more.
//
// detail says, on the port Prometheus alone reaches, which replica leads:
// this one's id and its host, the leader's and its version, the term, how
// many live. The UI's port, which answers anyone, says ok.
func (s *Server) checks(mux *http.ServeMux, detail bool) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	// Ready once the ledger has a run recorded: at once after a restart,
	// so a Prometheus that is slow, or down, doesn't keep the UI (and the
	// sign-in's callback) away from a load balancer for a run's timeout; on
	// a first start, after the backfill's first day. What is being worked
	// out is on the pages.
	//
	// A replica that follows is ready as the leader is, once a run is
	// recorded; one that can't reach the ledger's database isn't, so that
	// the others answer for it. One whose writes wait for the writers'
	// turn is: the turn is every replica's, and reads are answered. Which
	// replica leads is said after, and whether writes wait.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		// Told to stop, it answers on for --shutdown-delay, ready no
		// longer: what sends it requests is to send them elsewhere.
		if s.stopping.Load() {
			http.Error(w, "stopping", http.StatusServiceUnavailable)
			return
		}
		if !s.ready.Load() {
			if c, err := s.l.Cursor(r.Context()); err == nil && !c.IsZero() {
				s.ready.Store(true)
			}
		}
		if !s.ready.Load() {
			http.Error(w, "no run is recorded yet", http.StatusServiceUnavailable)
			return
		}
		if !s.l.Shared() {
			io.WriteString(w, "ok\n")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.l.Refresh(ctx); err != nil {
			http.Error(w, "can't reach the ledger's database", http.StatusServiceUnavailable)
			return
		}
		if !detail {
			io.WriteString(w, "ok\n")
			return
		}
		io.WriteString(w, "ok\n"+s.leadership()+"\n")
	})
	mux.HandleFunc("GET /metrics", s.metrics)
}

// MetricsHandler is the health checks and the metrics alone.
func (s *Server) MetricsHandler() http.Handler {
	mux := http.NewServeMux()
	s.checks(mux, true)
	return s.renames(s.routeRenames, mux, s.hosts(s.fresh(headers(gzipped(mux)))))
}

// IncidentsHandler is writing incidents, and firings recorded elsewhere,
// each with a token of its own, and nothing else. It is for jobs that copy
// them from where they are kept: on a port of its own, because a
// NetworkPolicy that let a job reach the UI's port would let it name itself
// anyone there, in the headers the sign-in proxy sets. Here, those headers
// mean nothing.
func (s *Server) IncidentsHandler() http.Handler {
	mux := http.NewServeMux()
	if s.cfg.IncidentsToken != "" {
		incidents := token{s.cfg.IncidentsToken, tokenUser, "--incidents-token-file", append([]string{s.cfg.FiringsToken, s.cfg.NotifyToken, s.cfg.TasksToken, s.cfg.ChangesToken}, s.cfg.ResponsesFiles()...), &s.tokenWarned, 1 << 20, s.tokenRate, s.tokenBusy}
		mux.HandleFunc("POST /api/v1/incidents", s.withToken(incidents, s.apiPutIncident))
		mux.HandleFunc("PUT /api/v1/incidents/{id}", s.withToken(incidents, s.apiPutIncident))
		mux.HandleFunc("DELETE /api/v1/incidents/{id}", s.withToken(incidents, s.apiDeleteIncident))
	}
	if s.cfg.FiringsToken != "" {
		firings := token{s.cfg.FiringsToken, ledger.FiringsCopier, "--firings-token-file", append([]string{s.cfg.IncidentsToken, s.cfg.NotifyToken, s.cfg.TasksToken, s.cfg.ChangesToken}, s.cfg.ResponsesFiles()...), &s.firingsWarned, maxFiringsBody, s.firingsRate, s.firingsBusy}
		mux.HandleFunc("PUT /api/v1/firings/{source}", s.withToken(firings, s.apiPutFirings))
	}
	if len(s.cfg.ResponsesTokens) > 0 {
		// One token for each source, which writes that source's pages and no
		// other's: a path's source picks the token its request must hold, and
		// one that names a source no token is for is as one with no token.
		bySource := make(map[string]http.HandlerFunc, len(s.cfg.ResponsesTokens))
		for source, file := range s.cfg.ResponsesTokens {
			// Every other token, another source's too.
			others := []string{s.cfg.IncidentsToken, s.cfg.FiringsToken, s.cfg.NotifyToken, s.cfg.TasksToken, s.cfg.ChangesToken}
			for other, f := range s.cfg.ResponsesTokens {
				if other != source {
					others = append(others, f)
				}
			}
			tk := token{file, ledger.ResponsesCopier, "--responses-token-file " + source + "=FILE", others, &s.responsesWarned, maxResponsesBody, s.responsesRate[source], s.responsesBusy[source]}
			bySource[source] = s.withToken(tk, s.apiPutResponses)
		}
		mux.HandleFunc("PUT /api/v1/responses/{source}", func(w http.ResponseWriter, r *http.Request) {
			if h, ok := bySource[r.PathValue("source")]; ok {
				h(w, r)
				return
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "this path takes the token in --responses-token-file SOURCE=FILE of its source, as a bearer token", http.StatusUnauthorized)
		})
	}
	s.trackerPaths(mux)
	s.changesTokenRoutes(mux)
	return s.renames(s.routeRenames, mux, s.hosts(s.fresh(headers(mux))))
}

// tokenUser is who changes made with the incidents token are noted as: not a
// person, so outcomes don't count them as use.
const tokenUser = ledger.Copier

// token is a token the incidents port takes: the file it is read from, who
// what it writes is noted as, and how much one request may send; others are
// the other tokens' files, none of which may hold the same. Each has its own
// rate and its own turn, so a job sending firings can't use up the incidents
// job's; both still wait their turn at the ledger, which writes one thing
// at a time.
type token struct {
	file, user, flag string
	others           []string
	// warned is set once a token that can't be used was logged.
	warned *atomic.Bool
	body   int64
	rate   *limiter
	busy   chan struct{}
}

// minToken is how long the incidents token is, at least.
const minToken = 16

// limiter lets so many things a second through, and a burst of more: in
// this process, or, shared, among the replicas of a ledger (shareLimits),
// from a bucket the ledger keeps.
type limiter struct {
	mu          sync.Mutex
	rate, burst float64
	left        float64
	last        time.Time
	// shared is the server whose ledger keeps the bucket, by name; nil
	// for this process's own.
	shared *Server
	name   string
}

// share has the limiter's bucket kept by the ledger the replicas share.
func (l *limiter) share(s *Server, name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shared, l.name = s, name
}

// take takes n from the ledger's bucket: refused when the ledger can't be
// asked, as the write it guards would be. A connection the server ended is
// tried again once, on another: taken twice, it costs a token, no more.
func (l *limiter) take(n float64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ok, err := l.shared.l.Take(ctx, l.name, l.rate, l.burst, n)
	if err != nil && ctx.Err() == nil {
		ok, err = l.shared.l.Take(ctx, l.name, l.rate, l.burst, n)
	}
	if err != nil {
		l.shared.log.Warn("a rate limit the replicas share couldn't be read: refused", "limit", l.name, "err", err)
		return false
	}
	return ok
}

func (l *limiter) allow(now time.Time) bool {
	if l.shared != nil {
		return l.take(1)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last.IsZero() {
		l.left = l.burst
	} else {
		l.left = min(l.burst, l.left+now.Sub(l.last).Seconds()*l.rate)
	}
	l.last = now
	if l.left < 1 {
		return false
	}
	l.left--
	return true
}

// allowN reports whether n may be taken now, as allow does for one: a
// budget of bytes, say. More than the burst is never taken.
func (l *limiter) allowN(now time.Time, n float64) bool {
	if l.shared != nil {
		return l.take(n)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last.IsZero() {
		l.left = l.burst
	} else {
		l.left = min(l.burst, l.left+now.Sub(l.last).Seconds()*l.rate)
	}
	l.last = now
	if l.left < n {
		return false
	}
	l.left -= n
	return true
}

// give gives back what allow took, for something that cost nothing.
func (l *limiter) give() {
	if l.shared != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		l.shared.l.Give(ctx, l.name, l.burst)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.left = min(l.burst, l.left+1)
}

// wait is how long, in whole seconds, until allow may say yes again.
func (l *limiter) wait() int {
	return max(1, int(math.Ceil(1/l.rate)))
}

// actingAs is who a request acts as, in its context, when that isn't for the
// sign-in proxy to say.
type actingAs struct{}

// withToken is a handler for those who hold a token.
func (s *Server) withToken(tk token, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.ReadOnly {
			http.Error(w, "lapilli serve is read-only (--read-only)", http.StatusForbidden)
			return
		}
		if !s.tokenOK(r, tk) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "this path takes the token in "+tk.flag+", as a bearer token", http.StatusUnauthorized)
			return
		}
		// A job copying incidents or firings needs a few writes a second,
		// and someone who has its token shouldn't get more: each write
		// holds the ledger's one writer, and is kept.
		if !tk.rate.allow(s.wall()) {
			w.Header().Set("Retry-After", strconv.Itoa(tk.rate.wait()))
			http.Error(w, "too many writes: try again in a few seconds", http.StatusTooManyRequests)
			return
		}
		// One at a time: a write that judges a long span again holds the
		// ledger's writer, and people's writes wait behind it.
		select {
		case tk.busy <- struct{}{}:
			defer func() { <-tk.busy }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "another write is being made with this token: one at a time", http.StatusTooManyRequests)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), actingAs{}, tk.user))
		r.Body = http.MaxBytesReader(w, r.Body, tk.body)
		h(w, r)
	}
}

// tokenOK reports whether a request holds a token. The file is read each
// time, so a rotated token is picked up; both are hashed first, so comparing
// them takes as long whatever their lengths.
func (s *Server) tokenOK(r *http.Request, tk token) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		return false
	}
	b, err := os.ReadFile(tk.file)
	want := strings.TrimSpace(string(b))
	if err != nil || len(want) < minToken {
		// Once: anyone who can reach the port could otherwise fill the log.
		if tk.warned.CompareAndSwap(false, true) {
			s.log.Warn("the token in "+tk.flag+" can't be read, or is shorter than 16 characters: nothing is taken with it until it is put right", "err", err)
		}
		return false
	}
	// One token for two would let a job that may copy one write the other,
	// or whoever can read an alert manager's webhook URL write either:
	// none is taken until each differs.
	for _, f := range tk.others {
		if f == "" {
			continue
		}
		if o, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(o)) == want {
			if tk.warned.CompareAndSwap(false, true) {
				s.log.Warn(tk.flag + " holds the same token as another of --incidents-token-file, --firings-token-file, --notifications-token-file, --tasks-token-file and --changes-recipe-token-file: it isn't taken until each has its own")
			}
			return false
		}
	}
	tk.warned.Store(false)
	x, y := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// headers are sent with everything: no scripts, no frames, no referrer.
func headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self' data:; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func immutable(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The files only: a directory would be listed.
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("v") == staticSum {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		h.ServeHTTP(w, r)
	})
}

// staticSum is a short hash of everything under /static/. Pages ask for
// /static/NAME?v=SUM, so the files a release brings are fetched at once
// after an upgrade, and kept for good until the next.
var staticSum = func() string {
	h := sha256.New()
	fs.WalkDir(files, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := files.ReadFile(p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// static is the URL of a file under /static/, for this release.
func static(name string) string { return "/static/" + name + "?v=" + staticSum }

// gzipWriter compresses a response once it knows there is a body.
type gzipWriter struct {
	http.ResponseWriter
	z         *gzip.Writer
	wrote, on bool
}

func (g *gzipWriter) WriteHeader(code int) {
	if g.wrote {
		return
	}
	g.wrote = true
	if code != http.StatusNoContent && code != http.StatusNotModified && g.Header().Get("Content-Encoding") == "" {
		g.Header().Set("Content-Encoding", "gzip")
		g.Header().Del("Content-Length")
		g.on = true
	}
	g.ResponseWriter.WriteHeader(code)
}

// Unwrap lets a ResponseController reach the connection beneath.
func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipWriter) Write(b []byte) (int, error) {
	if !g.wrote {
		g.WriteHeader(http.StatusOK)
	}
	if g.on {
		return g.z.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

var zippers = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

func gzipped(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Method == http.MethodHead {
			h.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		z := zippers.Get().(*gzip.Writer)
		z.Reset(w)
		g := &gzipWriter{ResponseWriter: w, z: z}
		defer func() {
			if g.on {
				z.Close()
			}
			zippers.Put(z)
		}()
		h.ServeHTTP(g, r)
	})
}

// cache keeps pages and answers already worked out, until the ledger or the
// status changes: a page read twice between runs is worked out once.
type cache struct {
	sync.Mutex
	gen   string
	body  map[string]cached
	bytes int
}

// What the cache holds, at most: a page or answer bigger than one
// worth keeping is worked out each time.
const cacheBytes = 32 << 20

var cacheOne = 2 << 20

// spillWithin is how long a page or answer too big to keep has to go to
// the network, from when the first of it does: a reader who doesn't read
// holds the request no longer.
var spillWithin = 30 * time.Second

// spills counts the pages and answers too big to keep, for tests.
var spills atomic.Int64

type cached struct {
	ctype string
	body  []byte
}

// tag is the version of everything a page can show.
func (s *Server) tag() string {
	shown := s.shownStatus()
	st := fmt.Sprintf("%s|%v|%s|%.2f|%s", shown.Doing, shown.Args, shown.Err, shown.Judged, s.healthKey())
	// What --config came to, which the ledger doesn't keep when the file
	// can't be used.
	if c := shown.Config; c != nil {
		st += "|" + c.Hash + "|" + c.ErrText("en")
	}
	// The file that pauses changes can come and go at any time.
	if s.cfg.Changes && s.changesPaused() {
		st += "|paused"
	}
	h := fnv.New64a()
	io.WriteString(h, st)
	return fmt.Sprintf("%s-%d-%d-%x", s.boot, s.l.Gen(), s.saidGen(), h.Sum64())
}

// recorder keeps a page or answer as it is written, to be cached: one
// bigger than the cache keeps (cacheOne) is written to the response, to,
// from then on, and not kept, so that it isn't held twice, by the
// recorder and by whatever wrote it.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	to     http.ResponseWriter
	// paced: a page, given spillWithin to go to the network when it is
	// too big to keep; an API's answer has the server's WriteTimeout.
	paced   bool
	spilled bool
}

func (r *recorder) Header() http.Header    { return r.header }
func (r *recorder) WriteHeader(status int) { r.status = status }

func (r *recorder) Write(b []byte) (int, error) {
	if !r.spilled && r.to != nil && r.body.Len()+len(b) > cacheOne {
		h := r.to.Header()
		for k, v := range r.header {
			h[k] = v
		}
		if r.status != http.StatusOK {
			h.Del("ETag")
		}
		spills.Add(1)
		if r.paced {
			http.NewResponseController(r.to).SetWriteDeadline(time.Now().Add(spillWithin))
		}
		r.to.WriteHeader(r.status)
		if _, err := r.to.Write(r.body.Bytes()); err != nil {
			return 0, err
		}
		r.body, r.spilled = bytes.Buffer{}, true
	}
	if r.spilled {
		return r.to.Write(b)
	}
	return r.body.Write(b)
}

func (s *Server) cached(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tag := s.tag()
		// A page is in the reader's language, and shows who reads it what
		// they can change: it is kept by both.
		key := lang(r) + " " + r.URL.RequestURI()
		if s.namesPeople() {
			key = s.user(r) + "\x00" + strings.Join(s.groups(r), ",") + "\x00" + key
		}
		// Signed in by a bearer token, as an API client is, a reader is
		// offered no approval, which a session's page offers: kept apart.
		if id, ok := whoOf(r); ok && id.by == byBearer {
			key = "bearer\x00" + key
		}
		etag := `"` + tag + "-" + strconv.FormatUint(hash(key), 16) + `"`
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Add("Vary", "Accept-Language, Cookie")
		if s.cfg.UserHeader != "" {
			w.Header().Add("Vary", s.cfg.UserHeader)
		}
		if s.cfg.GroupsHeader != "" {
			w.Header().Add("Vary", s.cfg.GroupsHeader)
		}
		switch {
		case s.in == nil:
		case s.in.proxy != nil:
			w.Header().Add("Vary", s.in.proxy.Header)
		default:
			w.Header().Add("Vary", "Authorization")
		}
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		c, ok := s.cache.get(tag, key)
		if !ok {
			rec := &recorder{header: http.Header{}, status: http.StatusOK, to: w, paced: !strings.HasPrefix(r.URL.Path, "/api/")}
			h(rec, r)
			if rec.spilled {
				return // too big to keep, and written
			}
			if rec.status != http.StatusOK || r.Context().Err() != nil {
				for k, v := range rec.header {
					w.Header()[k] = v
				}
				w.Header().Del("ETag")
				w.WriteHeader(rec.status)
				w.Write(rec.body.Bytes())
				return
			}
			c = cached{rec.header.Get("Content-Type"), rec.body.Bytes()}
			s.cache.put(tag, key, c)
		}
		w.Header().Set("Content-Type", c.ctype)
		w.Write(c.body)
	}
}

func (c *cache) get(tag, key string) (cached, bool) {
	c.Lock()
	defer c.Unlock()
	if c.gen != tag {
		c.gen, c.body, c.bytes = tag, map[string]cached{}, 0
	}
	x, ok := c.body[key]
	return x, ok
}

func (c *cache) put(tag, key string, x cached) {
	if len(x.body) == 0 || len(x.body) > cacheOne {
		return
	}
	c.Lock()
	defer c.Unlock()
	if c.gen != tag {
		return
	}
	if c.bytes+len(x.body) > cacheBytes {
		c.body, c.bytes = map[string]cached{}, 0
	}
	c.body[key] = x
	c.bytes += len(x.body)
}

func hash(s string) uint64 {
	h := fnv.New64a()
	io.WriteString(h, s)
	return h.Sum64()
}

// user is who a request comes from: who the sign-in of lapilli's own said,
// or the header a sign-in proxy sets, when told to trust one.
func (s *Server) user(r *http.Request) string {
	if by, ok := r.Context().Value(actingAs{}).(string); ok {
		return by
	}
	// A service account, by its token: the name it is kept under, which no
	// sign-in gives (signedName).
	if sa, ok := serviceOf(r); ok {
		return sa.Account.Name
	}
	if s.in != nil {
		if w, ok := whoOf(r); ok {
			return s.signedName(w.User)
		}
		return "anonymous"
	}
	// Named twice, the header may be the caller's as well as the proxy's.
	if s.cfg.UserHeader == "" || len(r.Header.Values(s.cfg.UserHeader)) != 1 {
		return "anonymous"
	}
	return s.signedName(r.Header.Get(s.cfg.UserHeader))
}

// signedName is a name a sign-in gave, as changes are recorded under it, or
// "anonymous" for one lapilli doesn't take.
func (s *Server) signedName(u string) string {
	// A name with a character that doesn't show (a zero-width space, a
	// soft hyphen, a control character: ledger.Hidden), spaces around it or
	// spacing that isn't the ASCII space (U+00A0, U+3000: signin.Plain), or
	// too long to keep whole, is no one's: taken out, or cut, or read, it
	// could become another's, an admin's.
	if len(u) > ledger.MaxName || ledger.Hidden(u) || !signin.Plain(u) {
		return "anonymous"
	}
	// Nor sa:, in any case: a service account's name begins so, and is no
	// person's.
	if ledger.IsServiceName(u) {
		return "anonymous"
	}
	// Nor take the names changes made with a token are noted under, or
	// Lapilli's own, in any case: the ledger folds names.
	if f := ledger.FoldName(u); u == "" || slices.ContainsFunc([]string{tokenUser, ledger.FiringsCopier, ledger.GrafanaCopier, ledger.TaskTracker,
		ledger.ChangesCopier, ledger.Proposer}, func(n string) bool { return f == ledger.FoldName(n) }) {
		return "anonymous"
	}
	return u
}

// write is a handler that changes the ledger, for editors; admin, for
// admins.
func (s *Server) write(h http.HandlerFunc) http.HandlerFunc { return s.need(editor, h) }

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc { return s.need(admin, h) }

// render writes a page.
// page is what every page is rendered with.
type page struct {
	Page   string
	View   any
	Status statusView
	Path   string
	Loc    *time.Location
	Lang   string
	Langs  []langLink
	// LangAuto is "Browser's language": to forget the language chosen.
	LangAuto langLink
	// Title is the page's, as its h1 has it: a template sets it with
	// titled, for the browser's tab and for screen readers; Short, with
	// crumbed, is the breadcrumb's name for it, when shorter.
	Title, Short string
	// Ctx is the team and period the page is looked at for, carried on
	// its links; Nav the sidebar, Here the page of it the reader is on,
	// Crumb where the page is, and Bar the bar at its top
	// (docs/design/ui.md).
	Ctx            pageCtx
	Nav            []navGroup
	Here, HereName string
	Crumb          crumbOf
	Bar            barView
	// Saved is what a write that worked says on the page it lands on, and
	// Form what a form sent with a mistake comes back with (flowweb.go).
	Saved string
	// SavedHref is where to see what was kept, "" for nowhere. SavedRow is
	// the firing whose row says it, where a write was about one: that row
	// says it, not the top of the page.
	SavedHref string
	SavedRow  int64
	Form      formBack
	// Add says a form to add one is asked for open: add=1, or a form the
	// link that came here filled in.
	Add bool
}

// Link is a page's URL with the page context; see pageCtx.Link.
func (p page) Link(target string, kv ...any) string { return p.Ctx.Link(target, kv...) }

// Hidden is the page context as a form's hidden fields, for a GET form of
// the page's own.
func (p page) Hidden() []field { return p.Ctx.hidden() }

// Rule is a rule's page, Incident an incident's, with the page context.
// From a page that shows a period of its own, a rule's page has its weeks:
// see pageCtx.ofPage.
func (p page) Rule(name string) string   { return p.RuleAt(name, "") }
func (p page) Incident(id string) string { return p.Ctx.Incident(id) }

// RuleAt is a part of a rule's page, frag ("#says", or ""), with the pairs
// kv as Link sets them, and the period of the page it is on.
func (p page) RuleAt(name, frag string, kv ...any) string {
	return p.Ctx.ofPage(p.Page).Link("/rules/"+url.PathEscape(name)+frag, kv...)
}

// errLongQuery is a page asked with a query past maxQuery bytes.
var errLongQuery = errors.New("this address asks too much: a page's query is 8192 bytes at most")

// redirect is a view's answer that the page is elsewhere: always a path on
// this server, built from fixed paths and escaped values.
type redirect struct{ to string }

func (r redirect) Error() string { return "see " + r.to }

// langLink is a language the page is offered in, named in that language.
type langLink struct {
	Code, Name, Href string
	// Used is the language the page is in; Current, the one chosen on the
	// page, which is none when the browser's is followed.
	Used, Current bool
}

func (s *Server) page(r *http.Request, name string, v any) page {
	l := lang(r)
	// What the page offers to change is what the reader may.
	role := s.role(r)
	p := page{Page: name, View: v, Status: s.statusView(l, role == admin), Path: r.URL.Path, Loc: s.cfg.Loc, Lang: l}
	p.Status.ReadOnly = role < editor
	p.Status.Admin = role == admin
	p.Status.Teams = s.editsTeams(r)
	p.Status.RolesKept = role == admin && s.rolesKept()
	if s.namesPeople() {
		p.Status.User, p.Status.Role = s.user(r), s.roleLabel(l, r, role)
	}
	if w, ok := whoOf(r); ok && w.by == bySession {
		p.Status.SignOut = true
	}
	if role < editor {
		p.Status.Why = s.why(r)
	}
	// A page that refuses or finds nothing, or says one has signed out, is
	// shown to whoever asked, a stranger too: nothing of the ledger, nor
	// of the team and period the URL names (docs/design/ui.md).
	if !bare(name) {
		p.Ctx = s.pageContext(r)
		p.Status.Health = s.health(r.Context())
		// The Data sources page leads with what is wrong itself.
		if name != "sourcelist" {
			p.Status.HealthLines, p.Status.HealthMore = s.healthLines(l, p.Status.Health)
		}
	} else {
		// Nor how the runs are going: an error's text can name a host
		// inside, and the version is no stranger's business.
		p.Status.Doing, p.Status.Judged, p.Status.Err, p.Status.ErrLead, p.Status.ChangesPaused, p.Status.Version = "", 0, "", "", false, ""
	}
	p.Saved, p.SavedHref = savedNote(l, r.URL.Query())
	if p.Saved == "" {
		p.Saved, p.SavedHref, p.SavedRow = s.savedAbout(r.Context(), l, r.URL.Query())
	}
	p.Form = formBackIn(r.Context())
	// A form to add one is open when it is asked for (add=1) or has been
	// filled in by the link that came here: a task for a rule, a quiet
	// window for one.
	q := r.URL.Query()
	p.Add = q.Get("add") == "1" || name == "tasks" && q.Get("title") != "" || name == "windows" && q.Get("for_rule") != ""
	p.Here, p.HereName = navPage(name)
	p.Nav, p.Crumb, p.Bar = s.nav(r, p), crumbFor(name), barOf(name, r, p.Ctx)
	s.weekBar(&p.Bar, name, r, p.Ctx)
	back := unsaid(r.URL)
	if len(r.URL.RawQuery) > maxQuery {
		back = r.URL.EscapedPath()
	}
	chosen := langChosen(r)
	for _, n := range names {
		p.Langs = append(p.Langs, langLink{n.Code, n.Name, "/lang?to=" + n.Code + "&back=" + url.QueryEscape(back), n.Code == l, chosen && n.Code == l})
	}
	p.LangAuto = langLink{Href: "/lang?to=auto&back=" + url.QueryEscape(back), Current: !chosen}
	return p
}

// unsaid is a page's own address as the links it makes name it: without
// what a bulk write did (bulkParams), which the page says once.
func unsaid(u *url.URL) string {
	q := u.Query()
	if !slices.ContainsFunc(bulkParams, q.Has) {
		return u.RequestURI()
	}
	for _, k := range bulkParams {
		q.Del(k)
	}
	v := *u
	v.RawQuery = q.Encode()
	return v.RequestURI()
}

// render writes a page, in the reader's language.
func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, v any) {
	s.renderStatus(w, r, name, v, http.StatusOK)
}

// renderStatus writes a page with a status: a form sent with a mistake
// comes back as its page, 400.
func (s *Server) renderStatus(w http.ResponseWriter, r *http.Request, name string, v any, code int) {
	var b bytes.Buffer
	p := s.page(r, name, v)
	if err := pagesIn[p.Lang].ExecuteTemplate(&b, name, p); err != nil {
		s.oops(w, r, err)
		return
	}
	// Rendered: the page's turn is given back before it goes to the
	// network, however long the reader takes to read it.
	if t := turnOf(r.Context()); t != nil {
		t.give()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if code != http.StatusOK {
		w.WriteHeader(code)
	}
	out := b.Bytes()
	if s.keepDates.Load() {
		out = wholeDates(out)
	}
	w.Write(out)
}

// Problems is how many things the frame says are wrong: the data sources
// down or quiet, and the read that failed; a narrow screen's one line of
// them says it.
func (v statusView) Problems() int {
	// What the frame says, not what the health holds: the Data sources
	// page says its own, and draws none in the frame.
	n := len(v.HealthLines) + v.HealthMore
	if v.Err != "" {
		n++
	}
	return n
}

// HasNotices says the frame has notices to draw.
func (v statusView) HasNotices() bool { return v.ChangesPaused || v.Problems() > 0 }

type statusView struct {
	Doing, Err string
	Judged     int
	ReadOnly   bool // the reader may change nothing, but what Teams have
	Admin      bool // the reader may change settings and teams
	// Teams are the teams the reader edits, when they are no editor.
	Teams []int64
	// RolesKept says the reader, an admin, may give roles in the UI.
	RolesKept  bool
	User, Role string
	Version    string
	Zone       string
	// Changes to the rules: on (--changes), and paused.
	ChangesOn, ChangesPaused bool
	// SignOut offers to sign out: the reader is signed in with a session.
	SignOut bool
	// Why is why the reader may change nothing, when it isn't their role
	// (see Server.why).
	Why string
	// ErrSource says Err is a source's read, which the Data sources page shows.
	ErrSource bool
	// ErrLead is what the failure means for the reader, in plain words and,
	// for a read of a history source, what to check: said before the error,
	// which is behind "The error".
	ErrLead template.HTML
	// Health are the data sources that are down or quiet past their bound,
	// which every page says.
	Health []healthView
	// HealthLines say the first of them in the reader's language, and
	// HealthMore how many more there are.
	HealthLines []template.HTML
	HealthMore  int
}

// zoneName is the zone the pages' times are in, by its name: the machine's
// own, when no name of it can be known, by its offset at a time and never as
// Go names it, Local.
func zoneName(loc *time.Location, at time.Time) string {
	if n := loc.String(); n != "Local" {
		return n
	}
	return verdict.Zone(loc, at, at)
}

// SignedIn says someone is named, or has a session to end: the account
// picker is drawn, and the language is in its list.
func (v statusView) SignedIn() bool { return v.SignOut || v.User != "" && v.User != "anonymous" }

// statusView is the status banner in language l, as an admin reads it or
// anyone else.
func (s *Server) statusView(l string, adminReads bool) statusView {
	// The leader's, on a replica that follows.
	st := s.shownStatus()
	v := statusView{Judged: int(100 * st.Judged), ReadOnly: s.cfg.ReadOnly, Version: s.cfg.Version, Zone: zoneName(s.cfg.Loc, s.now()),
		ChangesOn: s.cfg.Changes}
	v.ChangesPaused = s.cfg.Changes && s.changesPaused()
	if st.Doing != "" {
		v.Doing = tr(l, st.Doing, st.args()...)
	}
	if st.Err != "" {
		why := st.Err
		switch {
		case adminReads:
		case unreached(st.Err):
			// Why the ledger's database can't be reached says where it is
			// and as whom serve connects: the server's address, and what
			// it answered, which can name the user and the database.
			why = tr(l, unreachedText)
		case st.ErrWhat == expectReading && strings.HasPrefix(st.Err, expectHeldBad):
			// What --expect and --config's expectations can't hold
			// together, which names what --config declares: an admin's, as
			// a --config problem's text is.
			why = tr(l, "the expectations of --expect and --config can't be held together; an admin sees why")
		case st.ErrWhat == expectReading:
			// Why --expect can't be read is what the file holds, or
			// where it is: only that it can't, by its path as anyone but
			// an admin reads it, as a --config file's is said.
			why = tr(l, "%s can't be read as an expectations file; an admin sees why", s.redactPaths(s.cfg.Expect, l))
		case historyFailures[st.ErrWhat]:
			// A read of the history that failed names the address it asked
			// and the one it reached: an admin's, as a classified failure's
			// lead says (faultLead).
			why = tr(l, "An admin sees the error.")
		default:
			// The paths of the files serve was started with (sources.go).
			why = s.hideAddresses(s.redactPaths(why, l), false)
		}
		v.Err = tr(l, st.ErrWhat) + ": " + why
		v.ErrSource = errOfSource(st.ErrWhat)
		v.ErrLead = trBDI(l, "Lapilli hit a problem in %s: what these pages show may be out of date until it is put right.", tr(l, st.ErrWhat))
		if lead, ok := unnumberedLead(l, st.ErrWhat); ok {
			// A failure that changes none of the numbers the pages show says
			// what didn't happen, not that the pages may be out of date.
			v.ErrLead = lead
		}
		if st.ErrKind != "" {
			// The address is the Sources page's, for an admin alone, and the
			// error holds it, as the request's URL.
			c := errClass{kind: st.ErrKind, at: st.ErrAt, flag: st.ErrFlag, code: st.ErrCode}
			if !adminReads {
				c.at = ""
				v.Err = tr(l, "An admin sees the error.")
			}
			v.ErrLead = faultLead(l, c)
			v.ErrSource = true
		}
	}
	return v
}

// unnumberedLead is the lead of a failure that changes nothing the pages
// show, by what the status line says failed: what didn't happen.
func unnumberedLead(l, what string) (template.HTML, bool) {
	switch what {
	case "the weekly digest":
		return trBDI(l, "The weekly digest wasn't sent. What these pages show is not affected."), true
	case "a scheduled report":
		return trBDI(l, "A scheduled report wasn't sent. What these pages show is not affected."), true
	case "notifying":
		return trBDI(l, "A notice wasn't sent. What these pages show is not affected."), true
	}
	return "", false
}

// expectReading is what the status line says failed when --expect, or it
// and --config's expectations together, can't be read (expectAfter);
// expectHeldBad begins what it says of the second. statusView says either
// to anyone but an admin without what the files hold.
const (
	expectReading = "reading the expectations"
	expectHeldBad = "--expect and --config's expectations: "
)

// unreachedText is why the ledger's database can't be reached, as it is
// said to anyone but an admin: that no connection was made, or that one
// failed once made.
const unreachedText = "can't reach the ledger's database; an admin sees why"

// stoppedText is what a request is answered when its context ended before
// it was done: serve stopping, or a ledger lost. One whose client went
// away is answered so too, read by no one.
const stoppedText = "stopped before it was done: try again"

// unreached reports whether an error is that the ledger's database couldn't
// be reached (ledger.ErrConnect), or that a connection to it failed once
// made (ledger.ErrDropped): told by its text, as a run keeps its error and
// the leader shares its status with the other replicas.
func unreached(err string) bool {
	return strings.Contains(err, ledger.ErrConnect.Error()) || strings.Contains(err, ledger.ErrDropped.Error())
}

// oops answers with an error, as a page or as JSON.
func (s *Server) oops(w http.ResponseWriter, r *http.Request, err error) {
	code := http.StatusInternalServerError
	var bad badRequest
	if c, ok := errCode(err); ok {
		code = c
	}
	var no forbidden
	if errors.As(err, &no) {
		code = http.StatusForbidden
	}
	switch {
	case code != http.StatusInternalServerError:
	case errors.As(err, &bad):
		code = http.StatusBadRequest
	case errors.Is(err, ledger.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, ledger.ErrNotYours), errors.Is(err, ledger.ErrTaken), errors.Is(err, ledger.ErrTooMany), errors.Is(err, ledger.ErrSignalsChanged):
		code = http.StatusConflict
	case errors.Is(err, context.Canceled):
		// Not done: whoever still waits is to ask again, not told it was
		// (an answer of nothing is a 200).
		code = http.StatusServiceUnavailable
	}
	if code == http.StatusInternalServerError {
		s.log.Error("serving", "path", r.URL.Path, "err", err)
	}
	text := func(lang string) string { return message(lang, err) }
	// A page refused is one that can't be opened; a write, one that can't be
	// changed.
	if errors.As(err, &no) && !no.closed && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		text = func(lang string) string {
			if no.need == admin {
				return tr(lang, "only an admin can open this page")
			}
			return tr(lang, "only an editor can open this page")
		}
	}
	if errors.As(err, new(notLetIn)) {
		text = func(lang string) string { return tr(lang, notLetInText, s.user(r)) }
	}
	if unreached(err.Error()) && s.role(r) != admin {
		// Where the ledger's database is, and as whom serve connects, are
		// an admin's to read, as in the status banner.
		text = func(lang string) string { return tr(lang, unreachedText) }
	}
	if err == ledger.ErrNotFound {
		// Said by what the route is for, not "no such incident" of a task.
		if what := absentKind(r.URL.Path); what != "" {
			text = func(lang string) string { return tr(lang, what) }
		}
	}
	if errors.Is(err, context.Canceled) {
		text = func(lang string) string { return tr(lang, stoppedText) }
	}
	if errors.Is(err, errPagesBusy) {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(renderWait/time.Second))))
	}
	var many ledger.TooManyVerdicts
	if errors.As(err, &many) {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int((many.Retry+time.Second-1)/time.Second))))
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"error": text("en")})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	var b bytes.Buffer
	p := s.page(r, "error", errorView{Code: code, Err: err.Error()})
	v := errorView{Code: code, Err: text(p.Lang)}
	if code == http.StatusForbidden {
		v.Heading = tr(p.Lang, "Not allowed")
		v.Err, v.Help, v.Links = s.refusal(p.Lang, r, err, v.Err)
	}
	// A thing that isn't there is told by what it was: its own message,
	// where to look instead, and the list it would have been in.
	if a, ok := absentOf(r, err); ok && code == http.StatusNotFound {
		v.Heading, v.Err = tr(p.Lang, "Not found"), tr(p.Lang, a.msg, a.arg)
		v.Links = append(v.Links, a.links...)
		c := crumbFor(a.list)
		p.Crumb, p.Short = crumbOf{Group: c.Group, Name: c.Name, Href: c.Href, Item: true}, v.Heading
	}
	p.View = v
	pagesIn[p.Lang].ExecuteTemplate(&b, "error", p)
	w.Write(b.Bytes())
}

// badRequest is a request that can't be done as it is; its message is
// kept as a format and args, to be shown in the reader's language.
type badRequest struct {
	error
	format string
	args   []any
}

func bad(format string, args ...any) error {
	return badRequest{fmt.Errorf(format, args...), format, args}
}

// message is an error in a language: one whose text was kept apart from
// its values is translated, a refusal it says of another (incident L-1
// would grow past its bounds: …) too, or one that is the same text each
// time.
func message(lang string, err error) string {
	var b badRequest
	var inv ledger.ErrInvalid
	switch {
	case errors.As(err, &b) && b.format != "":
		return tr(lang, b.format, b.args...)
	case errors.As(err, &inv):
		args := slices.Clone(inv.Args)
		for i, a := range args {
			if in, ok := a.(ledger.ErrInvalid); ok {
				args[i] = tr(lang, in.Format, in.Args...)
			}
		}
		return tr(lang, inv.Format, args...)
	}
	if t, ok := catalogs[lang][err.Error()]; ok {
		return t
	}
	return err.Error()
}

// back sends a browser back to a page after a form.
func back(w http.ResponseWriter, r *http.Request, to string) {
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// form reads a posted form.
func form(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return bad("%v", err)
	}
	return nil
}

// parseTime reads a time from a form, in the zone the UI shows times in.
func (s *Server) parseTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, v, s.cfg.Loc); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Time{}, bad("%q: want a time like 2026-11-02T09:30", v)
}

// parseLabels reads labels written as service=checkout service=cart
// team=pay.
func parseLabels(v string) (incident.Labels, error) {
	var out incident.Labels
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' }) {
		k, val, ok := strings.Cut(f, "=")
		if !ok || k == "" || val == "" {
			return nil, bad("labels %q: write them as service=checkout team=pay", v)
		}
		if out == nil {
			out = incident.Labels{}
		}
		out[k] = append(out[k], val)
	}
	return out, nil
}

func (s *Server) postIncident(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	// The form to write one down comes back with what was typed and each
	// mistake at its field; the one that changes an incident answers as it did.
	adding := r.PostFormValue("add") == "1"
	failed := func(errs ...fieldErr) bool {
		if len(errs) == 0 {
			return false
		}
		if adding {
			s.formFail(w, r, s.incidentAddFail(), errs...)
		} else {
			s.oops(w, r, errs[0].Err)
		}
		return true
	}
	var errs []fieldErr
	start, err := s.parseTime(r.PostFormValue("start"))
	if err != nil {
		errs = append(errs, fieldErr{"start", err})
	}
	end, err := s.parseTime(r.PostFormValue("end"))
	if err != nil {
		errs = append(errs, fieldErr{"end", err})
	}
	labels, err := parseLabels(r.PostFormValue("labels"))
	if err != nil {
		errs = append(errs, fieldErr{"labels", err})
	}
	if failed(errs...) {
		return
	}
	in := incident.Incident{ID: strings.TrimSpace(r.PostFormValue("id")), Title: strings.TrimSpace(r.PostFormValue("title")),
		Start: start, End: end, Labels: labels}
	if kept, same := s.sameTitle(r, in.ID, in.Title); same {
		in.Title = kept
	}
	// The form has no alerts: those given through the API stay
	// (docs/design/links.md).
	if in.ID != "" {
		if old, err := s.l.IncidentByID(r.Context(), in.ID); err == nil {
			in.Alerts = old.Alerts
		}
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.Put(r.Context(), in, s.user(r), o)
	if err != nil {
		failed(fieldErr{Err: wrapBad(err)})
		return
	}
	back(w, r, "/incidents/"+url.PathEscape(id))
}

// incidentAddFail is the page the form to write an incident down comes back
// as, with its fields' labels and the rules that say which field a refusal
// is at.
func (s *Server) incidentAddFail() formPage {
	return formPage{name: "incidents", view: s.incidentsList, path: "/incidents?add=1", form: "incident-add", anchor: "#add",
		labels: map[string]string{"title": "Title", "start": "Start", "end": "End", "labels": "Labels", "id": "Id"},
		rules: []fieldRule{{"needs a start", "start"}, {"can't end before", "end"}, {"lasts 31 days", "end"}, {"an id is", "id"}, {"title is", "title"},
			{"times are from", "start"}, {"label", "labels"}, {"want a time", "start"}},
		order: []string{"title", "start", "end", "labels", "id"}}
}

// wrapBad makes an error from checking what was written a 400.
func wrapBad(err error) error {
	if errors.Is(err, ledger.ErrNotYours) || errors.Is(err, ledger.ErrTaken) || errors.Is(err, ledger.ErrNotFound) {
		return err
	}
	if strings.HasPrefix(err.Error(), "an ") || strings.HasPrefix(err.Error(), "state ") || strings.Contains(err.Error(), "isn't an impact window") {
		return badRequest{error: err}
	}
	return err
}

func (s *Server) deleteIncident(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		fp := formPage{name: "incident", view: s.incidentPage, path: "/incidents/" + url.PathEscape(r.PathValue("id")), pathID: r.PathValue("id"),
			labels: map[string]string{"ack": "Confirm"}}
		s.formFail(w, r, fp.deleting(), errNotAcked)
		return
	}
	o, err := s.options(r.Context())
	if err == nil {
		err = s.l.Delete(r.Context(), r.PathValue("id"), s.user(r), o)
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	back(w, r, "/incidents")
}

// sameTitle says whether title, sent back by a form, is incident id's own
// title as the page showed it (shown) in the reader's language, and what
// its own title is: the form is filled with the page's words, which aren't
// to be written into the ledger in their place.
func (s *Server) sameTitle(r *http.Request, id, title string) (string, bool) {
	if id == "" || title == "" {
		return "", false
	}
	in, err := s.l.IncidentByID(r.Context(), id)
	if err != nil || in.Title == title || shown(lang(r), in).Title != title {
		return "", false
	}
	return in.Title, true
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// Sent back unchanged, the window's own title is kept: empty keeps it.
	title := strings.TrimSpace(r.PostFormValue("title"))
	if _, same := s.sameTitle(r, r.PathValue("id"), title); same {
		title = ""
	}
	made, err := s.l.Decide(r.Context(), r.PathValue("id"), r.PostFormValue("state"), title, s.user(r), o)
	if err != nil {
		s.oops(w, r, wrapBad(err))
		return
	}
	// Dismissed with the other signals' windows at that time, those not
	// decided yet, each noted on its own (docs/design/signals.md).
	if r.PostFormValue("state") == "dismissed" && r.PostFormValue("together") != "" {
		if err := s.dismissWith(r, o); err != nil {
			s.oops(w, r, wrapBad(err))
			return
		}
	}
	if made != "" {
		back(w, r, "/incidents/"+url.PathEscape(made))
		return
	}
	back(w, r, "/incidents")
}

// dismissWith dismisses the windows of other named signals on at some time
// in the window r names, that nothing was decided of.
func (s *Server) dismissWith(r *http.Request, o verdict.Options) error {
	ctx := r.Context()
	in, err := s.l.IncidentByID(ctx, r.PathValue("id"))
	if err != nil || in.Origin != "impact" || in.Signal == "" {
		return err
	}
	ws, err := s.l.ImpactWindowsMeeting(ctx, in.Start, in.End)
	if err != nil {
		return err
	}
	for _, x := range ws {
		if x.Signal == "" || x.Signal == in.Signal || x.State != "" {
			continue
		}
		if _, err := s.l.Decide(ctx, x.ID, "dismissed", "", s.user(r), o); err != nil {
			return err
		}
	}
	return nil
}

// real writes an incident from a black stone: the firing caught something
// nobody wrote down.
func (s *Server) real(w http.ResponseWriter, r *http.Request) {
	k, err := formFiring(r, r.PathValue("id"))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	made, f, err := s.realOne(r, k)
	switch {
	case err != nil:
		s.oops(w, r, err)
	case made == "":
		// Pressed twice, or caught since: there is an incident already.
		to := "/firings?day=" + f.Start.In(s.cfg.Loc).Format("2006-01-02")
		if r.PostFormValue("back") != "" {
			s.wroteAbout(w, r, s.verdictBack(r, k), "real-already", "", k.ID)
			return
		}
		back(w, r, to)
	case r.PostFormValue("back") != "":
		// From a list: back to it, at the row, saying which incident.
		s.wroteAbout(w, r, s.verdictBack(r, k), "real", made, k.ID)
	default:
		back(w, r, "/incidents/"+url.PathEscape(made))
	}
}

// formFiring is the firing a form is about: its id, from the path, with
// the series and start of its alert the page was read with, which the
// ledger holds to the firing's own (ledger.ErrFiringChanged): a run gives
// its firings again, and SQLite a gone row's id to another.
func formFiring(r *http.Request, id string) (ledger.FiringKey, error) {
	if err := form(r); err != nil {
		return ledger.FiringKey{}, err
	}
	return firingRef(id + ":" + r.PostFormValue("series") + ":" + r.PostFormValue("start"))
}

// firingRef reads a firing as a form picks it: ID:SERIES:START, the
// start in Unix seconds, as the pages write it (pickRef).
func firingRef(v string) (ledger.FiringKey, error) {
	parts := strings.Split(v, ":")
	if len(parts) != 3 {
		return ledger.FiringKey{}, bad("no such firing")
	}
	var n [3]int64
	for i, p := range parts {
		x, err := strconv.ParseInt(p, 10, 64)
		if err != nil || x <= 0 && i < 2 {
			if i == 0 {
				return ledger.FiringKey{}, bad("no such firing")
			}
			return ledger.FiringKey{}, ledger.ErrFiringChanged
		}
		n[i] = x
	}
	return ledger.FiringKey{ID: n[0], Series: n[1], Start: time.Unix(n[2], 0).UTC()}, nil
}

// verdictBy is who writes about a firing (a verdict, or "This was real"),
// and when: an admin's reaches any firing kept, an editor's the last 14
// days'.
func (s *Server) verdictBy(r *http.Request) ledger.VerdictBy {
	return ledger.VerdictBy{By: s.user(r), Admin: s.role(r) == admin, Now: s.now()}
}

// pickRef is a firing as a form picks it (firingRef).
func pickRef(f ledger.Firing) string { return fmt.Sprintf("%d:%d:%d", f.ID, f.Series, f.Start.Unix()) }

// realOne writes the firing k picks down as an incident, from its start and
// end, with the labels --match matches on: the incident's id, or "" when
// the firing has caught something, or one was written from it already. The
// ledger does it in one write (ledger.Real): two at once write one. An
// editor writes one from the last 14 days' firings, an admin from any.
func (s *Server) realOne(r *http.Request, k ledger.FiringKey) (string, ledger.Firing, error) {
	o, err := s.options(r.Context())
	if err != nil {
		return "", ledger.Firing{}, err
	}
	return s.l.Real(r.Context(), k, s.verdictBy(r), o)
}

func (s *Server) postSettings(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	values := map[string]string{}
	// The part of the page the form was on, which its hidden field says.
	tab := "matching"
	if r.PostFormValue("tab") == "noise" {
		tab = "noise"
	}
	fp := s.settingsFail("settings", tab, "#matching")
	var errs []fieldErr
	for _, st := range settable {
		v := strings.TrimSpace(r.PostFormValue(st.key))
		if r.PostFormValue("reset-"+st.key) != "" {
			v = ""
		} else if !r.PostForm.Has(st.key) {
			continue // not in the form (the API's, of one setting): as it is
		}
		if v != "" {
			var o verdict.Options
			if err := apply(&o, st.key, v); err != nil {
				errs = append(errs, fieldErr{st.key, bad("%s %s: %v", st.flag, v, err)})
				continue
			}
			if v == show(s.cfg.Options, st.key) {
				v = "" // the command line's: nothing to keep
			}
		}
		values[st.key] = v
	}
	if len(errs) > 0 {
		if strings.HasPrefix(errs[0].Field, "noisy-") {
			fp.anchor, fp.path = "#noise", "/settings?tab=noise" // the noise section's form, not the matching one
		}
		s.formFail(w, r, fp, errs...)
		return
	}
	before, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if err := s.l.SetSettings(r.Context(), values, s.user(r)); err != nil {
		s.formFail(w, r, fp, fieldErr{Err: err})
		return
	}
	after, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// The noisy thresholds are read when stones are counted; the rest
	// decide the stones themselves.
	if before.Lead != after.Lead || before.RefireWithin != after.RefireWithin || strings.Join(before.Match, ",") != strings.Join(after.Match, ",") ||
		before.LinkedOnly != after.LinkedOnly {
		// Here, and through the ledger, wherever the leader runs.
		s.askRejudge(r.Context())
	}
	s.wrote(w, r, "/settings?tab="+tab, "settings", 0)
}

func (s *Server) settingsYAML(w http.ResponseWriter, r *http.Request) {
	set, err := s.l.Settings(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	var b strings.Builder
	b.WriteString("# Judging settings changed in lapilli serve's UI, as Helm values.\n")
	b.WriteString("# Commit them, then reset them in the UI.\n")
	var args []string
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	for _, st := range settable {
		if _, ok := set[st.key]; !ok {
			continue
		}
		if st.key == "match" {
			fmt.Fprintf(&b, "match: %s\n", yamlList(o.Match))
			continue
		}
		if st.key == "linked-only" {
			// The chart's own value, which passes --linked-only in both modes.
			fmt.Fprintf(&b, "linkedOnly: %t\n", o.LinkedOnly)
			continue
		}
		args = append(args, fmt.Sprintf("%q", st.flag+"="+show(o, st.key)))
	}
	// The incident criteria: the chart's impact, empty for none, and
	// --impact-for among the flags; with named signals, the chart's impact
	// as a mapping of them and the rule entries, when the Settings page
	// changed any (docs/design/signals.md, step 3).
	c := s.criterionOf(set)
	n := s.signalsIn(set)
	changed := len(n.UI) > 0 || n.EntriesUI != nil
	switch {
	case n.named():
		// An impact the UI kept for one with no name stands aside, and is
		// no value to commit, which would take their place.
		if _, ok := set["impact"]; ok {
			b.WriteString("# impact: the named impact signals are the chart's impact mapping; the impact the Settings page kept for one with no name is ignored beside them, and not given here\n")
		}
		if changed {
			b.WriteString(impactYAML(n))
		}
	default:
		if _, ok := set["impact"]; ok || changed {
			// The named signals taken away here, the one with no name in
			// effect, or none.
			fmt.Fprintf(&b, "impact: %s\n", strconv.Quote(c.Expr))
		}
		if _, ok := set["impact-for"]; ok {
			args = append(args, fmt.Sprintf("%q", "--impact-for="+verdict.Duration(c.For)))
		}
	}
	// The service graph the Settings page changed, as the chart's values
	// (docs/design/dependencies.md): an expression, its labels, depth and
	// direction, each as it is in effect.
	if d := s.dependsOf(set); dependsChanged(set) {
		fmt.Fprintf(&b, "depends: %s\n", strconv.Quote(d.Expr))
		if d.From != "" {
			fmt.Fprintf(&b, "dependsLabels: %s\n", strconv.Quote(d.From+","+d.To))
		}
		fmt.Fprintf(&b, "dependsDepth: %d\ndependsDirection: %s\n", d.Depth, d.Direction)
	}
	if len(args) > 0 {
		fmt.Fprintf(&b, "extraArgs: [%s]\n", strings.Join(args, ", "))
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, b.String())
}

func yamlList(vs []string) string {
	q := make([]string, len(vs))
	for i, v := range vs {
		q[i] = strconv.Quote(v)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// The API.

func writeJSON(w http.ResponseWriter, v any) { writeJSONAs(w, http.StatusOK, v) }

// writeJSONAs is writeJSON with a status: the header's type is set before
// the status is written, as a header set after it is not sent.
func writeJSONAs(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	if code != http.StatusOK {
		w.WriteHeader(code)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

// timeOrDay is an RFC 3339 time, or a day, as the summary takes one: in the
// server's time zone, from its start, or, as a `to`, to its end.
func (s *Server) timeOrDay(v string, end bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	if len(v) > len("2006-01-02") {
		return time.Time{}, errors.New("not a day")
	}
	day, err := dateDay(v)
	if err != nil {
		return time.Time{}, err
	}
	if end {
		day++
	}
	return s.l.Midnight(day), nil
}

// period reads from and to (an RFC 3339 time, or a day), the last seven days
// when not given.
func (s *Server) period(r *http.Request, longest time.Duration) (time.Time, time.Time, error) {
	q := r.URL.Query()
	to := s.now()
	from := to.Add(-7 * 24 * time.Hour)
	var err error
	if v := q.Get("from"); v != "" {
		if from, err = s.timeOrDay(v, false); err != nil {
			return from, to, bad("%s %q: want a day like 2026-11-02, or an RFC 3339 time", "from", v)
		}
	}
	if v := q.Get("to"); v != "" {
		if to, err = s.timeOrDay(v, true); err != nil {
			return from, to, bad("%s %q: want a day like 2026-11-02, or an RFC 3339 time", "to", v)
		}
	}
	switch {
	case !to.After(from):
		return from, to, bad("to must be after from")
	case to.Sub(from) > longest:
		return from, to, bad("at most %s at a time", verdict.Duration(longest))
	}
	return from, to, nil
}

// report is the report API. With every firing it is heavy: a hundred
// thousand firings at a time, one request at a time, its turn held until
// the answer is written, and the writing given 30 seconds, so a client that
// doesn't read can't keep one answer after another in memory. It isn't
// kept with the pages: it is too big to.
func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	switch format := r.URL.Query().Get("format"); {
	case format != "" && format != "json" && format != "csv":
		s.oops(w, r, bad("format %q: want json or csv", format))
		return
	case format == "csv" && r.URL.Query().Get("firings") == "false":
		s.oops(w, r, bad("format=csv is a row for each firing: it doesn't go with firings=false"))
		return
	}
	if r.URL.Query().Get("firings") == "false" {
		// Up to 31 days, the firings are read again to count them by the
		// hours they came in: one such report at a time, as with firings.
		// With the notifications worked out, a report of any length loads
		// every group's key over its period: one at a time as well.
		// A cache hit, or a 304, takes no turn: the turn is for a miss, to
		// compute into the cache, and is given back before the answer is
		// written, which has its 30 seconds as with firings.
		heavy := false
		if from, to, err := s.period(r, 366*24*time.Hour); err == nil && (to.Sub(from) <= ledger.HoursLongest && s.countsHours(r.Context()) || s.notifies()) {
			heavy = true
		}
		s.cached(func(rec http.ResponseWriter, r *http.Request) {
			if heavy {
				done, err := s.busy(r.Context())
				if err != nil {
					s.oops(rec, r, err)
					return
				}
				defer done()
				http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
			}
			s.apiReport(rec, r)
		})(w, r)
		return
	}
	from, to, err := s.period(r, 31*24*time.Hour)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	done, err := s.heavyTurn(r.Context(), from, to)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	defer done()
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	s.apiReport(w, r)
}

// heavyTurn takes the turn for loading every firing of [from, to), and
// refuses more firings than reportFirings.
func (s *Server) heavyTurn(ctx context.Context, from, to time.Time) (func(), error) {
	n, err := s.l.CountFirings(ctx, from, to)
	if err != nil {
		return nil, err
	}
	if n > reportFirings {
		return nil, bad("%d firings in that period, more than %d at a time: ask for a shorter period, or firings=false", n, reportFirings)
	}
	return s.busy(ctx)
}

// reportFirings is the most firings a report gives at once, and busyWait
// how long a heavy request waits for its turn.
var (
	reportFirings = 100_000
	busyWait      = 30 * time.Second
)

func (s *Server) apiReport(w http.ResponseWriter, r *http.Request) {
	withFirings := r.URL.Query().Get("firings") != "false"
	longest := 366 * 24 * time.Hour
	if withFirings {
		longest = 31 * 24 * time.Hour
	}
	from, to, err := s.period(r, longest)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	rep, err := s.ledgerReport(r.Context(), from, to, s.withOwn(r.Context(), o, from, to), withFirings)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if s.notifies() {
		// Who the firings reached, worked out: in the fields lapilli
		// verdict gives them in (docs/design/routing.md).
		if err := s.reportRouted(r.Context(), rep, o); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	redact, _ := strconv.ParseBool(r.URL.Query().Get("redact"))
	if r.URL.Query().Get("format") == "csv" {
		s.reportCSV(w, r, rep, redact)
		return
	}
	if redact {
		// Every name an alias of this answer's own, for a report shown
		// outside (lapilli verdict --redact).
		rep = verdict.NewRedactor(nil).Report(rep)
	}
	writeJSON(w, rep)
}

// reportCSV writes a report's firings as CSV (docs/numbers.md): with the
// firings quiet windows excused, which the report leaves out, and each
// rule's team. Under the report's turn and bounds: heavyTurn counted the
// excused firings too.
//
// With redact, the report, the excused firings and the teams are given
// their aliases by one Redactor, so a rule, a label's value and a team is
// the same alias in every row, and none is named.
func (s *Server) reportCSV(w http.ResponseWriter, r *http.Request, rep *verdict.Report, redact bool) {
	ctx := r.Context()
	own, err := s.owners(ctx)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	fs, err := s.l.Firings(ctx, ledger.FiringQuery{From: rep.From, To: rep.To, Excused: true})
	if err != nil {
		s.oops(w, r, err)
		return
	}
	excused := make([]verdict.Judged, 0, len(fs))
	for _, f := range fs {
		excused = append(excused, verdict.Judged{Firing: f.Firing, Refired: f.Refired, DuringDeploy: f.Deploy})
	}
	// Each rule's team, on the rules, so a Redactor gives teams aliases
	// with the rest; an excused firing's rule is among them, its firings
	// counted in its Excused.
	withTeams := *rep
	withTeams.Rules = slices.Clone(rep.Rules)
	for i := range withTeams.Rules {
		withTeams.Rules[i].Team = own.teamOf(withTeams.Rules[i].Rule)
	}
	shown := &withTeams
	if redact {
		shown, excused = verdict.NewRedactor(nil).ReportWith(shown, excused)
	}
	team := map[string]string{}
	for _, rr := range shown.Rules {
		team[rr.Rule] = rr.Team
	}
	// Written as it is made, as the JSON is: what fails past the first
	// row is a client gone, or the writing's time up.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="lapilli-firings.csv"`)
	verdict.CSV(w, shown, excused, func(rule string) string {
		if t, ok := team[rule]; ok || redact {
			return t // redacted, a rule not among them has no team to say
		}
		return own.teamOf(rule)
	})
}

// apiIncident is an incident as the API gives and takes it.
type apiIncident struct {
	ID     string          `json:"id"`
	Title  string          `json:"title,omitempty"`
	Start  time.Time       `json:"start"`
	End    time.Time       `json:"end,omitzero"`
	Labels incident.Labels `json:"labels,omitempty"`
	// Alerts are those the incident's tool linked to it
	// (docs/design/links.md).
	Alerts   []incident.Alert `json:"alerts,omitempty"`
	Origin   string           `json:"origin,omitempty"`
	State    string           `json:"state,omitempty"`
	Counts   bool             `json:"counts"`
	Updated  time.Time        `json:"updated,omitzero"`
	By       string           `json:"by,omitempty"`
	CaughtBy []verdict.Catch  `json:"caught_by"`
	// Unreplayed says nothing caught it and it started before the ledger's
	// first replayed time: not missed.
	Unreplayed bool `json:"unreplayed,omitempty"`
	// CaughtBarely is, of one a rule that isn't noisy caught, whether each
	// such rule had little room: a longer for or a stricter number would
	// have lost it (docs/design/room.md). Left out when its room wasn't
	// looked at, which the weekly digest does for twenty a week, and with
	// --rooms=false.
	CaughtBarely *bool `json:"caught_barely,omitempty"`
}

func (s *Server) apiIncidents(w http.ResponseWriter, r *http.Request) {
	from, to, err := s.period(r, 366*24*time.Hour)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	incs, err := s.l.Incidents(r.Context(), from, to, true)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	rooms, err := s.roomsKept(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	out := []apiIncident{}
	for _, in := range incs {
		out = append(out, apiIncident{in.ID, in.Title, in.Start, in.End, in.Labels, in.Alerts, in.Origin, in.State, in.Counts, in.Updated, in.By, in.CaughtBy, in.Unreplayed,
			caughtBarely(in.CaughtBy, rooms[in.ID])})
	}
	writeJSON(w, out)
}

func (s *Server) apiPutIncident(w http.ResponseWriter, r *http.Request) {
	var in apiIncident
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		s.oops(w, r, bad("want an incident as JSON: %v", err))
		return
	}
	if id := r.PathValue("id"); id != "" {
		in.ID = id
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.Put(r.Context(), incident.Incident{ID: in.ID, Title: in.Title, Start: in.Start, End: in.End, Labels: in.Labels, Alerts: in.Alerts}, s.user(r), o)
	if err != nil {
		s.oops(w, r, wrapBad(err))
		return
	}
	if s.user(r) == tokenUser {
		// Written, or written again as it was: its job is alive.
		s.noteReceived(r.Context(), id)
	}
	got, err := s.l.IncidentByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	code := http.StatusOK
	if r.Method == http.MethodPost {
		w.Header().Set("Location", "/api/v1/incidents/"+url.PathEscape(id))
		code = http.StatusCreated
	}
	writeJSONAs(w, code, apiIncident{got.ID, got.Title, got.Start, got.End, got.Labels, got.Alerts, got.Origin, got.State, got.Counts, got.Updated, got.By, got.CaughtBy, got.Unreplayed, nil})
}

func (s *Server) apiDeleteIncident(w http.ResponseWriter, r *http.Request) {
	o, err := s.options(r.Context())
	if err == nil {
		err = s.l.Delete(r.Context(), r.PathValue("id"), s.user(r), o)
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if s.user(r) == tokenUser {
		s.noteReceived(r.Context(), r.PathValue("id"))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiRules(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Asked of a team no one has, the page shows everyone's; the API says
	// so, as the summary does.
	if name := q.Get("team"); name != "" {
		o, err := s.owners(r.Context())
		if err != nil {
			s.oops(w, r, err)
			return
		}
		if _, ok := o.team(name); !ok {
			s.oops(w, r, bad("there is no team called %q", name))
			return
		}
	}
	// week= is a Monday, or any day in a week before this one, of the
	// twelve kept: that week alone, as the page's drill-down is.
	week := s.weekOf(q)
	if q.Get("week") != "" && week == 0 {
		s.oops(w, r, bad("week is a day in one of the twelve whole weeks before this one"))
		return
	}
	d, err := s.rulesOver(r, week)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	v := d.rulesView
	// Black is every firing that caught nothing, as it always was, those
	// not judged among them: BlackJudged is the judged ones, and PrecisionRatio
	// the share as a number.
	v.Lines = slices.Clone(v.Lines)
	if in, out := markedAsked(q); in == "" && out == "" {
		// Of a kind of marked window, or outside it, White is a part of the
		// weeks' catches, which these aren't told apart by.
		from, to := s.l.Midnight(d.t.weeks[len(d.t.weeks)-d.Weeks]), s.l.Midnight(d.t.weeks[len(d.t.weeks)-1]+7)
		if week != 0 {
			from, to = s.l.Midnight(week), s.l.Midnight(week+7)
		}
		s.ownLines(r.Context(), from, to, d.t.o, v.Lines)
	}
	for i := range v.Lines {
		l := &v.Lines[i]
		n := l.Nothing()
		l.BlackJudged = &n
		// The shares are said as the API always said them, in whole
		// percents: "<1%" and ">99%" are a page's words.
		l.RefiredShare = plainPct(l.Refired, l.Firings)
		l.Without = plainPct(l.White-l.DeploysCaught, l.Firings-l.Unjudged-(l.Deploys-l.deploysUnjudged))
		if l.PrecisionByLapilli != "" {
			l.PrecisionByLapilli = plainPct(l.byLapilli[0], l.byLapilli[1])
		}
		if l.EpisodesCounted {
			l.EpisodesPrecision = plainPct(l.EpisodesWhite, l.Episodes-l.EpisodesUnjudged)
		}
		if j := l.Firings - l.Unjudged; j > 0 {
			p := float64(l.White) / float64(j)
			// Precision is the whole percent it always was in the API.
			l.Precision = fmt.Sprintf("%.0f%%", 100*p)
			if !l.NoRecord {
				l.PrecisionRatio = &p
				l.PrecisionInterval = intervalOf(&p, l.White, j)
			}
		}
	}
	writeJSON(w, v)
}

func (s *Server) apiRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.l.Runs(r.Context(), 100)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if runs == nil {
		runs = []ledger.Run{}
	}
	writeJSON(w, s.runsFor(runs, s.role(r) == admin, "en"))
}

func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.settingsView(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	v.Config = s.configFor(r)
	writeJSON(w, v)
}
