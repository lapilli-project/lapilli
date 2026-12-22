package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/signin"
)

// A service account's token as the way in (docs/design/serviceaccounts.md):
// a request with Authorization: Bearer lapilli_sa_... is the service
// account's, in every way of signing in, and its role is the account's,
// through the roles' own paths (role, granted, editsTeams). It never
// approves, and never sees who holds a role.

// serviceWho is the service account a request came in as, and the token it
// came with, in the request's context.
type serviceWho struct {
	Account ledger.ServiceAccount
	Token   ledger.ServiceToken
}

type serviceKey struct{}

// serviceOf is the service account a request came in as.
func serviceOf(r *http.Request) (serviceWho, bool) { return serviceIn(r.Context()) }

func serviceIn(ctx context.Context) (serviceWho, bool) {
	w, ok := ctx.Value(serviceKey{}).(serviceWho)
	return w, ok
}

// tokenMaker is, of a request a service account made, the person who made the
// token it came with, who can't approve what it proposes; "" for any other.
func tokenMaker(ctx context.Context) string {
	if w, ok := serviceIn(ctx); ok {
		return w.Token.By
	}
	return ""
}

// serviceCache keeps the tokens the ledger holds until it changes, as the
// roles are kept (grantsCache): across replicas too, as their changes are
// counted. A token taken back is refused from the next request.
type serviceCache struct {
	sync.Mutex
	gen int64
	m   map[string]ledger.ServiceAuth
	// touched is when each token's last use was written, by its id.
	touched sync.Map
}

// serviceTouchEvery is how often at most a token's last use is written.
const serviceTouchEvery = time.Minute

func (s *Server) serviceAuths(ctx context.Context) (map[string]ledger.ServiceAuth, error) {
	gen := s.l.Gen()
	s.serviceC.Lock()
	defer s.serviceC.Unlock()
	if s.serviceC.m != nil && s.serviceC.gen == gen {
		return s.serviceC.m, nil
	}
	m, err := s.l.ServiceAuths(ctx)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]ledger.ServiceAuth{}
	}
	s.serviceC.gen, s.serviceC.m = gen, m
	return m, nil
}

// serviceRefusal is a token refused, in words that hold nothing the token
// held: they go in WWW-Authenticate's error_description.
type serviceRefusal struct {
	code int
	// reason is the metric's, one of refusalReasons.
	reason, desc string
}

func (e serviceRefusal) Error() string { return e.desc }

// The fixed words a token is refused in.
var (
	refusedNotOn    = serviceRefusal{http.StatusUnauthorized, "invalid", "service accounts aren't on here: they need --admins, and a sign-in that names people"}
	refusedUnknown  = serviceRefusal{http.StatusUnauthorized, "invalid", "the service account token isn't one this ledger holds"}
	refusedEnded    = serviceRefusal{http.StatusUnauthorized, "expired", "the service account token has ended"}
	refusedBack     = serviceRefusal{http.StatusUnauthorized, "invalid", "the service account token was taken back"}
	refusedAccount  = serviceRefusal{http.StatusUnauthorized, "expired", "the service account has ended"}
	refusedTwo      = serviceRefusal{http.StatusBadRequest, "invalid", "this request names two identities, a service account's token and the sign-in's: send one"}
	refusedUnreadOK = serviceRefusal{http.StatusServiceUnavailable, "provider", "the service account tokens can't be read now: try again in a minute"}
)

// serviceToken is the service account's token a request carries, by its
// prefix, before any ID token is parsed; false for no token of one.
func serviceToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) < len("Bearer ")+len(ledger.TokenPrefix) {
		return "", false
	}
	tok, ok := signin.CutBearer(h)
	if !ok || !strings.HasPrefix(tok, ledger.TokenPrefix) {
		return "", false
	}
	return tok, true
}

// namedByProxy reports whether a sign-in in front also names someone in the
// request: its header, or its groups'.
func (s *Server) namedByProxy(r *http.Request) bool {
	switch {
	case s.in != nil && s.in.proxy != nil:
		// A proxy that signs the Authorization header is the token's own
		// header: one identity, whichever it is.
		return s.in.proxy.Header != "Authorization" && len(r.Header.Values(s.in.proxy.Header)) > 0
	case s.in == nil:
		return s.cfg.UserHeader != "" && len(r.Header.Values(s.cfg.UserHeader)) > 0 ||
			s.cfg.GroupsHeader != "" && len(r.Header.Values(s.cfg.GroupsHeader)) > 0
	}
	return false
}

// serviceIdentity is the service account a token is, or why it is refused.
func (s *Server) serviceIdentity(r *http.Request, token string) (serviceWho, error) {
	switch {
	case !s.rolesKept():
		return serviceWho{}, refusedNotOn
	case s.namedByProxy(r):
		return serviceWho{}, refusedTwo
	case !ledger.WellFormedToken(token):
		return serviceWho{}, refusedUnknown
	}
	auths, err := s.serviceAuths(r.Context())
	if err != nil {
		s.log.Warn("the service account tokens can't be read: none is taken", "err", err)
		return serviceWho{}, refusedUnreadOK
	}
	a, ok := auths[ledger.HashToken(token)]
	now := s.now()
	switch {
	case !ok:
		return serviceWho{}, refusedUnknown
	case !a.Token.Revoked.IsZero():
		return serviceWho{}, refusedBack
	case !a.Token.Expires.IsZero() && !a.Token.Expires.After(now):
		return serviceWho{}, refusedEnded
	case !a.Account.Expires.IsZero() && !a.Account.Expires.After(now):
		return serviceWho{}, refusedAccount
	}
	return serviceWho{Account: a.Account, Token: a.Token}, nil
}

// touchService notes a token was used, at most once a minute for each, in
// this process: the write isn't counted as a change to the ledger.
func (s *Server) touchService(ctx context.Context, k ledger.ServiceToken) {
	now := s.now()
	if v, ok := s.serviceC.touched.Load(k.ID); ok && now.Sub(v.(time.Time)) < serviceTouchEvery {
		return
	}
	s.serviceC.touched.Store(k.ID, now)
	if err := s.l.TouchServiceToken(context.WithoutCancel(ctx), k.ID, now); err != nil {
		s.log.Warn("a service account token's last use couldn't be kept", "err", err)
	}
}

// refuseService answers a token refused: 401 with what RFC 6750 says (so a
// client knows to get another), 400 for two identities. Never what the token
// held.
func (s *Server) refuseService(w http.ResponseWriter, r *http.Request, e serviceRefusal) {
	if s.in != nil && e.code == http.StatusUnauthorized && s.in.refusals.note(tokenError{e.reason, e.desc}) {
		s.log.Warn("refused a token; others refused for this reason are counted, not logged", "reason", e.desc)
	}
	w.Header().Set("Cache-Control", "no-store")
	if e.code == http.StatusUnauthorized {
		challenge := `Bearer realm="lapilli"`
		if s.in != nil && s.in.oidc != nil {
			challenge += `, resource_metadata="` + strings.TrimRight(s.cfg.ExternalURL, "/") + `/.well-known/oauth-protected-resource"`
		}
		w.Header().Set("WWW-Authenticate", challenge+`, error="invalid_token", error_description="`+e.desc+`"`)
	}
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(e.code)
		json.NewEncoder(w).Encode(map[string]string{"error": e.desc})
		return
	}
	http.Error(w, e.desc, e.code)
}

// viaService lets a request with a service account's token in, as the
// account, or refuses it; false when the request carries none, and goes on
// as it was. Open paths take none.
func (s *Server) viaService(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	token, ok := serviceToken(r)
	if !ok || openPath(r.URL.Path) {
		return r, true
	}
	// Two Authorization headers, a token's and another's (a proxy's JWT,
	// an ID token): two identities, whichever is read first.
	if len(r.Header.Values("Authorization")) > 1 {
		s.refuseService(w, r, refusedTwo)
		return r, false
	}
	who, err := s.serviceIdentity(r, token)
	if err != nil {
		s.refuseService(w, r, err.(serviceRefusal))
		return r, false
	}
	s.touchService(r.Context(), who.Token)
	return r.WithContext(context.WithValue(r.Context(), serviceKey{}, who)), true
}
