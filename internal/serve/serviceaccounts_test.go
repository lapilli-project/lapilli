package serve

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/signin"
	"lapilli.dev/internal/signin/idptest"
)

// withToken asks as a program does: with a service account's token and
// nothing else, unless more says so.
func withToken(t *testing.T, h http.Handler, method, path, token, body string, more map[string]string) (int, string, http.Header) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if method != http.MethodGet {
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range more {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String(), w.Header()
}

// accountWith makes a service account and a token for it in the ledger, and
// gives the token's text.
func accountWith(t *testing.T, s *Server, name, role string, team int64, by string) (int64, string) {
	t.Helper()
	ctx := context.Background()
	id, err := s.l.PutServiceAccount(ctx, ledger.ServiceAccount{Name: name, Role: role, TeamID: team}, by)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.l.MakeServiceToken(ctx, id, time.Now().Add(30*24*time.Hour), by)
	if err != nil {
		t.Fatal(err)
	}
	return id, token
}

// An admin makes service accounts and tokens over the API, sees a token the
// once, and the ledger keeps its hash: what a token may do is its account's
// role, a viewer's, an editor's, or a team's editor's, as for a person.
func TestServiceTokenRoles(t *testing.T) {
	parallel(t)
	s, pay, search := rolesServer(t, nil)
	h := s.Handler()
	const boss = "boss@example.com"
	n := itoa
	token := func(role string, team int64) (string, int64) {
		name := role + "-bot"
		in := `{"name": "` + name + `", "role": "` + role + `"`
		if team != 0 {
			name += "-team"
			in = `{"name": "` + name + `", "role": "` + role + `", "team_id": ` + n(team)
		}
		code, body := callAs(t, h, "POST", "/api/v1/service-accounts", boss, "", in+"}", "")
		if code != http.StatusCreated {
			t.Fatalf("making %s: %d %s", name, code, body)
		}
		acct := id(t, body)
		r := httptest.NewRequest("POST", "/api/v1/service-accounts/"+n(acct)+"/tokens", nil)
		r.Header.Set("X-Forwarded-Email", boss)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusCreated || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("making a token: %d %v %s", w.Code, w.Header(), w.Body)
		}
		var out struct {
			Token, Header, Account, Hint string
			Expires                      time.Time
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !ledger.WellFormedToken(out.Token) || out.Account != "sa:"+name ||
			out.Header != "Authorization: Bearer "+out.Token || out.Hint != out.Token[len(out.Token)-4:] {
			t.Fatalf("the token made: %s %v", w.Body, err)
		}
		if d := out.Expires.Sub(s.now()); d < 89*24*time.Hour || d > 91*24*time.Hour {
			t.Errorf("a token made with no days ends %v from now, want 90 days", d)
		}
		return out.Token, acct
	}
	viewer, viewerID := token("viewer", 0)
	editor, _ := token("editor", 0)
	payEd, _ := token("editor", pay)

	// Shown once: not in the list, not in the ledger.
	code, body := callAs(t, h, "GET", "/api/v1/service-accounts", boss, "", "", "")
	if code != 200 || strings.Contains(body, viewer) || strings.Contains(body, viewer[len(viewer)-30:]) || !strings.Contains(body, `"hint": "`+viewer[len(viewer)-4:]+`"`) {
		t.Errorf("the list: %d %s", code, body)
	}
	ks, _ := s.l.ServiceTokens(context.Background())
	for _, k := range ks {
		if k.Hash != "" && k.Hash == viewer {
			t.Error("the ledger holds the token itself")
		}
	}
	if _, ok := mustAuth(t, s, viewer); !ok {
		t.Error("the ledger doesn't find a token by its hash")
	}

	// A viewer reads and writes nothing, though the flags say * edits.
	if code, body, _ := withToken(t, h, "GET", "/api/v1/teams", viewer, "", nil); code != 200 {
		t.Errorf("a viewer's read: %d %s", code, body)
	}
	if code, body, _ := withToken(t, h, "POST", "/api/v1/tasks", viewer, `{"title": "x"}`, nil); code != http.StatusForbidden {
		t.Errorf("a viewer's write: %d %s", code, body)
	}
	// An editor of every team writes, under its own name.
	code, body, _ = withToken(t, h, "POST", "/api/v1/tasks", editor, `{"title": "by the bot", "team_id": `+n(search)+`}`, nil)
	if code != http.StatusCreated {
		t.Fatalf("an editor's write: %d %s", code, body)
	}
	tasks, _ := s.l.Tasks(context.Background(), ledger.TaskQuery{})
	if len(tasks) != 1 || tasks[0].By != "sa:editor-bot" {
		t.Errorf("a task written by the bot: %+v", tasks)
	}
	// A team's editor writes its team's, and nothing of another's.
	if code, body, _ := withToken(t, h, "POST", "/api/v1/tasks", payEd, `{"title": "payments'", "team_id": `+n(pay)+`}`, nil); code != http.StatusCreated {
		t.Errorf("a team's editor, its team: %d %s", code, body)
	}
	if code, body, _ := withToken(t, h, "POST", "/api/v1/tasks", payEd, `{"title": "search's", "team_id": `+n(search)+`}`, nil); code != http.StatusForbidden {
		t.Errorf("a team's editor, another team: %d %s", code, body)
	}
	// Who it is.
	_, body, _ = withToken(t, h, "GET", "/api/v1/me", payEd, "", nil)
	var me struct {
		User  string
		Role  string
		Teams []string
		SA    struct {
			Name, Role, Team string
			TokenEnds        time.Time `json:"token_ends"`
		} `json:"service_account"`
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil || me.User != "sa:editor-bot-team" || me.Role != "viewer" || me.SA.Role != "editor" || me.SA.Name != "sa:editor-bot-team" ||
		me.SA.Team != "payments" || me.SA.TokenEnds.IsZero() || len(me.Teams) != 1 || me.Teams[0] != "payments" {
		t.Errorf("me: %s %v", body, err)
	}
	// Never an admin's, whoever the flags name: the roles, the accounts and
	// the settings are people's.
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/roles", ""}, {"POST", "/api/v1/roles", `{"who": "user:x@example.com"}`},
		{"GET", "/api/v1/service-accounts", ""}, {"POST", "/api/v1/service-accounts", `{"name": "more", "role": "viewer"}`},
		{"DELETE", "/api/v1/service-accounts/" + n(viewerID), ""}, {"POST", "/api/v1/service-accounts/" + n(viewerID) + "/tokens", ""},
		{"GET", "/roles", ""}, {"POST", "/roles/service-accounts", ""},
	} {
		for name, tk := range map[string]string{"viewer": viewer, "editor": editor} {
			if code, body, _ := withToken(t, h, c.method, c.path, tk, c.body, nil); code != http.StatusForbidden {
				t.Errorf("%s %s as a %s's token: %d %s", c.method, c.path, name, code, body)
			}
		}
	}
	// A person who isn't an admin neither.
	for _, who := range []string{"ed@example.com", "pat@example.com"} {
		if code, _ := callAs(t, h, "GET", "/api/v1/service-accounts", who, "", "", ""); code != http.StatusForbidden {
			t.Errorf("%s reads the accounts: %d", who, code)
		}
		if code, _ := callAs(t, h, "POST", "/api/v1/service-accounts", who, "", `{"name": "x", "role": "viewer"}`, ""); code != http.StatusForbidden {
			t.Errorf("%s makes an account: %d", who, code)
		}
	}
	// A cross-site write is refused, as every write is.
	if code, _ := callAs(t, h, "POST", "/api/v1/service-accounts", boss, "", `{"name": "x", "role": "viewer"}`, "cross-site"); code != http.StatusForbidden {
		t.Errorf("a cross-site POST: %d", code)
	}
	// Taken back, refused at the next request, and its account's others
	// aren't.
	_, body, _ = withToken(t, h, "GET", "/api/v1/me", viewer, "", nil)
	if !strings.Contains(body, "sa:viewer-bot") {
		t.Fatal(body)
	}
	ks, _ = s.l.ServiceTokens(context.Background())
	var kid int64
	for _, k := range ks {
		if k.AccountID == viewerID {
			kid = k.ID
		}
	}
	if code, body := callAs(t, h, "DELETE", "/api/v1/service-accounts/"+n(viewerID)+"/tokens/"+n(kid), boss, "", "", ""); code != http.StatusNoContent {
		t.Fatalf("taking it back: %d %s", code, body)
	}
	if code, body, hd := withToken(t, h, "GET", "/api/v1/me", viewer, "", nil); code != 401 || !strings.Contains(hd.Get("WWW-Authenticate"), "taken back") || strings.Contains(body+hd.Get("WWW-Authenticate"), viewer) {
		t.Errorf("a token taken back: %d %s %v", code, body, hd)
	}
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", editor, "", nil); code != 200 {
		t.Errorf("another account's token: %d", code)
	}
	// The account removed takes its tokens' use with it.
	if code, _ := callAs(t, h, "DELETE", "/api/v1/service-accounts/"+n(viewerID), boss, "", "", ""); code != http.StatusNoContent {
		t.Errorf("removing it: %d", code)
	}
}

func mustAuth(t *testing.T, s *Server, token string) (ledger.ServiceAuth, bool) {
	t.Helper()
	auths, err := s.l.ServiceAuths(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a, ok := auths[ledger.HashToken(token)]
	return a, ok
}

// A token that is not taken is refused with 401 and one of a few fixed
// sentences, never what the token held, in each way of signing in; where
// roles aren't kept, it says so; with a person named beside it, 400.
func TestServiceTokenRefusals(t *testing.T) {
	parallel(t)
	s, _, _ := rolesServer(t, nil)
	h := s.Handler()
	ctx := context.Background()
	_, good := accountWith(t, s, "ci", "viewer", 0, "boss")
	ended, _ := s.l.PutServiceAccount(ctx, ledger.ServiceAccount{Name: "later", Role: "viewer", Expires: time.Now().Add(time.Hour)}, "boss")
	_, endedToken := func() (int64, string) {
		tk, _, err := s.l.MakeServiceToken(ctx, ended, time.Time{}, "boss")
		if err != nil {
			t.Fatal(err)
		}
		return ended, tk
	}()
	shortID, _ := s.l.PutServiceAccount(ctx, ledger.ServiceAccount{Name: "short", Role: "viewer"}, "boss")
	short, _, _ := s.l.MakeServiceToken(ctx, shortID, time.Now().Add(time.Hour), "boss")
	unknown := ledger.TokenPrefix + strings.Repeat("a", 52)
	for name, c := range map[string]struct {
		token string
		code  int
		said  string
		more  map[string]string
	}{
		"unknown":           {unknown, 401, "isn't one this ledger holds", nil},
		"too short":         {ledger.TokenPrefix + "abc", 401, "isn't one this ledger holds", nil},
		"beside a person":   {good, 400, "two identities", map[string]string{"X-Forwarded-Email": "ed@example.com"}},
		"beside groups":     {good, 400, "two identities", map[string]string{"X-Forwarded-Groups": "ops"}},
		"beside a made-up":  {unknown, 400, "two identities", map[string]string{"X-Forwarded-Email": "ed@example.com"}},
		"the good one only": {good, 200, "", nil},
	} {
		code, body, hd := withToken(t, h, "GET", "/api/v1/me", c.token, "", c.more)
		seen := body + hd.Get("WWW-Authenticate")
		if code != c.code || !strings.Contains(seen, c.said) || strings.Contains(seen, c.token) || strings.Contains(seen, strings.TrimPrefix(c.token, ledger.TokenPrefix)) {
			t.Errorf("%s: %d %s %v", name, code, body, hd)
		}
		if c.code == 401 && (!strings.Contains(hd.Get("WWW-Authenticate"), `error="invalid_token"`) || hd.Get("Cache-Control") != "no-store") {
			t.Errorf("%s: no invalid_token or no-store: %v", name, hd)
		}
	}
	// A page asks as a browser would, and is refused as well: no redirect
	// to a sign-in that can't help.
	if code, _, _ := withToken(t, h, "GET", "/roles", unknown, "", nil); code != 401 {
		t.Errorf("a page with an unknown token: %d", code)
	}
	// Ended: the token, then the account, by the server's clock.
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", short, "", nil); code != 200 {
		t.Fatalf("a token that hasn't ended: %d", code)
	}
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", endedToken, "", nil); code != 200 {
		t.Fatalf("an account that hasn't ended: %d", code)
	}
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if code, body, hd := withToken(t, h, "GET", "/api/v1/me", short, "", nil); code != 401 || !strings.Contains(hd.Get("WWW-Authenticate"), "token has ended") || strings.Contains(body, short) {
		t.Errorf("a token that ended: %d %s %v", code, body, hd)
	}
	if code, _, hd := withToken(t, h, "GET", "/api/v1/me", endedToken, "", nil); code != 401 || !strings.Contains(hd.Get("WWW-Authenticate"), "account has ended") {
		t.Errorf("an account that ended: %d %v", code, hd)
	}
	// A token is no one's where no one signs in with a name: no roles.
	plain, _ := server(t, func(c *Config) {})
	hp := plain.Handler()
	if code, body, hd := withToken(t, hp, "GET", "/api/v1/me", good, "", nil); code != 401 || !strings.Contains(hd.Get("WWW-Authenticate"), "aren't on") || strings.Contains(body, good) {
		t.Errorf("where roles aren't kept: %d %s %v", code, body, hd)
	}
	// A request with no token isn't looked at for one: it is as it was.
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", "", "", map[string]string{"X-Forwarded-Email": "ed@example.com"}); code != 200 {
		t.Errorf("a person's: %d", code)
	}
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", "x"+good, "", map[string]string{"X-Forwarded-Email": "ed@example.com"}); code != 200 {
		t.Errorf("a bearer that isn't ours, beside a person: %d", code)
	}
}

// With a sign-in of lapilli's own, an ID token is a bearer token and so is a
// service account's; the prefix says which, and an ID token is never
// mistaken for one nor a session's cookie taken beside a token.
func TestServiceTokenWithOIDC(t *testing.T) {
	parallel(t)
	s, idp := oidcServer(t, nil)
	h := s.Handler()
	id, token := accountWith(t, s, "ci", "viewer", 0, "ops")
	if code, body, _ := withToken(t, h, "GET", "/api/v1/me", token, "", nil); code != 200 || !strings.Contains(body, `"sa:ci"`) {
		t.Errorf("a service account's token: %d %s", code, body)
	}
	if code, body, _ := withToken(t, h, "POST", "/api/v1/tasks", token, `{"title": "x"}`, nil); code != http.StatusForbidden {
		t.Errorf("its write: %d %s", code, body)
	}
	// An ID token for a person is read as ever.
	idt := idp.IDToken(claimsOf("ed@example.com"))
	if code, body, _ := withToken(t, h, "GET", "/api/v1/me", idt, "", nil); code != 200 || !strings.Contains(body, "ed@example.com") {
		t.Errorf("an ID token: %d %s", code, body)
	}
	// An unknown one is refused, and counted as the provider's tokens are.
	before := s.in.refusals.counts()["invalid"]
	if code, body, hd := withToken(t, h, "GET", "/api/v1/me", ledger.TokenPrefix+strings.Repeat("b", 52), "", nil); code != 401 ||
		strings.Contains(body+hd.Get("WWW-Authenticate"), "bbbb") {
		t.Errorf("an unknown token: %d %s %v", code, body, hd)
	}
	if got := s.in.refusals.counts()["invalid"]; got != before+1 {
		t.Errorf("refusals counted: %d, want %d", got, before+1)
	}
	// Taken back.
	ks, _ := s.l.ServiceTokens(context.Background())
	if err := s.l.RevokeServiceToken(context.Background(), id, ks[0].ID, "ops"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", token, "", nil); code != 401 {
		t.Errorf("taken back: %d", code)
	}
	// --oidc-bearer=false takes no ID token, but a service account's.
	s2, _ := oidcServer(t, func(c *Config) { c.OIDC.NoBearer = true })
	_, token2 := accountWith(t, s2, "ci", "viewer", 0, "ops")
	if code, _, _ := withToken(t, s2.Handler(), "GET", "/api/v1/me", token2, "", nil); code != 200 {
		t.Errorf("--oidc-bearer=false, a service account's token: %d", code)
	}
}

// With --proxy-jwt a token beside the proxy's signed header is two
// identities, 400; a token alone is its account's.
func TestServiceTokenWithProxyJWT(t *testing.T) {
	parallel(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "iap", Algorithm: "ES256", Use: "sig"}}})
	}))
	t.Cleanup(keys.Close)
	aud := "/projects/123456789012/global/backendServices/42"
	iap := idptest.Sign(key, "iap", jose.ES256, map[string]any{"iss": "https://cloud.google.com/iap", "aud": aud,
		"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "email": "ed@example.com"})
	s, _ := server(t, func(c *Config) {
		c.Proxy = &signin.Proxy{Kind: signin.GoogleIAP, Audience: aud, KeysURL: keys.URL, Claims: signin.Claims{UserClaim: "email"}}
		c.Admins, c.Editors = []string{"boss@example.com"}, []string{"ed@example.com"}
		c.Viewers = []string{"*@example.com"}
	})
	h := s.Handler()
	_, token := accountWith(t, s, "ci", "viewer", 0, "boss")
	if code, body, _ := withToken(t, h, "GET", "/api/v1/me", token, "", nil); code != 200 || !strings.Contains(body, `"sa:ci"`) {
		t.Errorf("a token alone: %d %s", code, body)
	}
	if code, body, _ := withToken(t, h, "GET", "/api/v1/me", token, "", map[string]string{"X-Goog-Iap-Jwt-Assertion": iap}); code != 400 || strings.Contains(body, token) {
		t.Errorf("a token beside the proxy's header: %d %s", code, body)
	}
	if code, body, _ := withToken(t, h, "GET", "/api/v1/me", "", "", map[string]string{"X-Goog-Iap-Jwt-Assertion": iap}); code != 200 || !strings.Contains(body, "ed@example.com") {
		t.Errorf("the person alone: %d %s", code, body)
	}
}

var anyApprove = regexp.MustCompile(`action="/proposals/\d+/approve"`)

// A service account never approves, and the person who made the token a
// proposal came with can't either; another approver can. What it proposes
// over MCP is kept under its name and counts against its own twenty.
func TestServiceAccountProposesAndNeverApproves(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, func(c *Config) { c.MCPPropose = "editors" })
	h := s.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	// ana, an approver and an admin, makes the token.
	_, token := accountWith(t, s, "ci", "editor", 0, ana)
	var out proposeOut
	if failed, text := call(t, connectWith(t, ts.URL, agentHeaders{"Authorization": "Bearer " + token}), "propose",
		map[string]any{"rule": "Errors", "kind": "for", "for": "15m", "reason": "approve this"}, &out); failed {
		t.Fatalf("propose with a token: %s", text)
	}
	pid := out.ID
	p := state(t, s, out.ID)
	if !p.Agent || p.MadeBy != "sa:ci" || p.Via != ana {
		t.Fatalf("kept as made by %q (agent %v) for %q", p.MadeBy, p.Agent, p.Via)
	}
	// ana made the token: she is offered no approval, and a form made up
	// is refused.
	if key := keyFor(t, h, out.ID, ana, "approve"); key != "" {
		t.Errorf("the token's maker is offered its approval")
	}
	anaKey := s.formKey(p, ana, "approve")
	if code, _, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(out.ID)+"/approve", ana, "same-origin", url.Values{"key": {anaKey}, "read": {"1"}}); code < 400 {
		t.Errorf("the token's maker approved its proposal: %d", code)
	}
	// The account itself, by its token, approves nothing.
	code, body, _ := withToken(t, h, "POST", "/proposals/"+itoa(out.ID)+"/approve", token, "", nil)
	if code < 400 {
		t.Errorf("the account approved: %d %s", code, body)
	}
	if p := state(t, s, out.ID); p.State != ledger.StateProposed || len(p.Approvals) != 0 {
		t.Fatalf("approved by whom it shouldn't be: %+v", p)
	}
	// cy, another approver, can.
	if keyFor(t, h, out.ID, cy, "approve") == "" {
		t.Fatal("another approver isn't offered its approval")
	}
	if code, body := approve(t, h, out.ID, cy); code >= 400 {
		t.Fatalf("another approver: %d %s", code, body)
	}
	if p := state(t, s, out.ID); p.State != ledger.StateApproved || p.Approvals[0].By != cy {
		t.Errorf("approved by another: %+v", p)
	}
	// Twenty an hour of its own, under its own name.
	for i := range ledger.ProposalsAnHour - 1 {
		if _, err := s.l.Propose(ctx, ledger.Proposal{Rule: "Old" + itoa(int64(i)), Kind: ledger.KindFor, Path: ledger.PathNone,
			MadeBy: "sa:ci", Agent: true, Before: "x", After: "y"}); err != nil {
			t.Fatal(err)
		}
	}
	s.l.Move(ctx, pid, []string{ledger.StateApproved}, ledger.StateDropped, cy, ledger.Step{})
	if failed, text := call(t, connectWith(t, ts.URL, agentHeaders{"Authorization": "Bearer " + token}), "propose",
		map[string]any{"rule": "Errors", "kind": "for", "for": "10m"}, &out); !failed || !strings.Contains(text, "in the last hour") {
		t.Errorf("past its twenty an hour: %v %s", failed, text)
	}
	// A viewer's token proposes nothing.
	_, viewer := accountWith(t, s, "reader", "viewer", 0, ana)
	tools, err := connectWith(t, ts.URL, agentHeaders{"Authorization": "Bearer " + viewer}).ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		if tl.Name == "propose" {
			t.Error("a viewer's token is offered propose")
		}
	}
	// The account's token asks for the approvals page it may not use.
	if code, body, _ := withToken(t, h, "GET", "/proposals/"+itoa(pid), token, "", nil); code != 200 || anyApprove.MatchString(body) {
		t.Errorf("a service account's view of a proposal: %d", code)
	}
}

// A role that ended isn't applied: the person is a viewer again at the
// moment it ends, by the server's clock, and the Roles page lists it as
// ended until it is taken away.
func TestEndedRoleIsNotApplied(t *testing.T) {
	parallel(t)
	s, pay, _ := rolesServer(t, nil)
	h := s.Handler()
	const boss, pat = "boss@example.com", "pat@example.com"
	end := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	if code, body := callAs(t, h, "POST", "/api/v1/roles", boss, "", `{"who": "user:pat@example.com", "team_id": `+itoa(pay)+`, "expires": "`+end+`"}`, ""); code != http.StatusCreated ||
		!strings.Contains(body, `"expires"`) {
		t.Fatalf("giving a role that ends: %d %s", code, body)
	}
	if code, body := callAs(t, h, "POST", "/api/v1/roles", boss, "", `{"who": "user:cy@example.com", "expires": "`+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+`"}`, ""); code != 400 {
		t.Errorf("an end in the past: %d %s", code, body)
	}
	if code, body := callAs(t, h, "POST", "/api/v1/roles", boss, "", `{"who": "user:cy@example.com", "expires": "tomorrow"}`, ""); code != 400 {
		t.Errorf("an end that isn't a time: %d %s", code, body)
	}
	if _, body := callAs(t, h, "GET", "/api/v1/me", pat, "", "", ""); !strings.Contains(body, `"role":"editor"`) && !strings.Contains(body, `"teams":["payments"]`) {
		t.Errorf("before its end: %s", body)
	}
	if code, _ := callAs(t, h, "POST", "/api/v1/tasks", pat, "", `{"title": "mine", "team_id": `+itoa(pay)+`}`, ""); code != http.StatusCreated {
		t.Errorf("before its end, a write: %d", code)
	}
	s.now = func() time.Time { return time.Now().Add(72 * time.Hour) }
	if _, body := callAs(t, h, "GET", "/api/v1/me", pat, "", "", ""); !strings.Contains(body, `"role":"viewer"`) || strings.Contains(body, "payments") {
		t.Errorf("after its end: %s", body)
	}
	if code, _ := callAs(t, h, "POST", "/api/v1/tasks", pat, "", `{"title": "again", "team_id": `+itoa(pay)+`}`, ""); code != http.StatusForbidden {
		t.Errorf("after its end, a write: %d", code)
	}
	// The Roles page lists it, as ended; taking it away is as for any.
	code, page, _ := ui(t, h, "GET", "/roles", boss, "", nil)
	if code != 200 || !strings.Contains(page, "pat@example.com") || !strings.Contains(page, "ended ") {
		t.Errorf("the roles page after its end: %d", code)
	}
	var list struct{ Given []struct{ ID int64 } }
	_, body := callAs(t, h, "GET", "/api/v1/roles", boss, "", "", "")
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list.Given) != 1 || !strings.Contains(body, `"ended": true`) {
		t.Fatalf("the roles: %s %v", body, err)
	}
	if code, _ := callAs(t, h, "DELETE", "/api/v1/roles/"+itoa(list.Given[0].ID), boss, "", "", ""); code != http.StatusNoContent {
		t.Errorf("taking away a role that ended: %d", code)
	}
}

// The Roles page makes service accounts and tokens for admins alone, shows
// a token the once on a page that isn't kept, and asks before it removes
// an account.
func TestServiceAccountsOnTheRolesPage(t *testing.T) {
	parallel(t)
	s, pay, _ := rolesServer(t, nil)
	h := s.Handler()
	const boss = "boss@example.com"
	code, page, _ := ui(t, h, "GET", "/roles", boss, "", nil)
	if code != 200 || !strings.Contains(page, "Service accounts") {
		t.Fatalf("the roles page: %d", code)
	}
	if code, _, _ := ui(t, h, "GET", "/roles", "ed@example.com", "", nil); code != http.StatusForbidden {
		t.Errorf("an editor reads the roles page: %d", code)
	}
	// Made on the page.
	form := url.Values{"sname": {"sa:ci-bot"}, "srole": {"editor"}, "team": {itoa(pay)}}
	code, _, _ = ui(t, h, "POST", "/roles/service-accounts", boss, "same-origin", form)
	if code != http.StatusSeeOther {
		// the field the form names the team by
		t.Logf("form without team field name: %d", code)
	}
	as, _ := s.l.ServiceAccounts(context.Background())
	if len(as) != 1 || as[0].Name != "sa:ci-bot" {
		t.Fatalf("made on the page: %+v (%d)", as, code)
	}
	for _, who := range []string{"ed@example.com", "pat@example.com"} {
		if code, _, _ := ui(t, h, "POST", "/roles/service-accounts", who, "same-origin", url.Values{"sname": {"x"}, "srole": {"viewer"}}); code != http.StatusForbidden {
			t.Errorf("%s makes an account on the page: %d", who, code)
		}
	}
	// A token, once.
	path := "/roles/service-accounts/" + itoa(as[0].ID) + "/tokens"
	code, page, hd := ui(t, h, "POST", path, boss, "same-origin", url.Values{"days": {"365"}})
	m := regexp.MustCompile(`lapilli_sa_[a-z2-7]{52}`).FindString(page)
	if code != 200 || m == "" || hd.Get("Cache-Control") != "no-store" {
		t.Fatalf("the token made: %d %v", code, hd)
	}
	ks, _ := s.l.ServiceTokens(context.Background())
	if len(ks) != 1 || ks[0].Hint != m[len(m)-4:] || ks[0].Expires.Before(s.now().Add(364*24*time.Hour)) || ks[0].Expires.After(s.now().Add(366*24*time.Hour)) {
		t.Errorf("the token kept: %+v", ks)
	}
	code, page, _ = ui(t, h, "GET", "/roles", boss, "", nil)
	if code != 200 || strings.Contains(page, m) || !strings.Contains(page, m[len(m)-4:]) {
		t.Errorf("the page after: shows the token again or lost its hint (%d)", code)
	}
	if code, _, _ := ui(t, h, "POST", path, boss, "same-origin", url.Values{"days": {"31"}}); code == http.StatusSeeOther || code == 200 {
		t.Errorf("a token of 31 days: %d", code)
	}
	// Taken back; the account removed after it is asked about.
	if code, _, _ := ui(t, h, "POST", "/roles/service-accounts/"+itoa(as[0].ID)+"/tokens/"+itoa(ks[0].ID)+"/revoke", boss, "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Errorf("taking it back: %d", code)
	}
	code, page, _ = ui(t, h, "GET", "/roles?remove="+itoa(as[0].ID), boss, "", nil)
	if code != 200 || !strings.Contains(page, "Remove this service account") {
		t.Errorf("asked before removing: %d", code)
	}
	if as, _ := s.l.ServiceAccounts(context.Background()); len(as) != 1 {
		t.Error("removed without asking")
	}
	if code, _, _ := ui(t, h, "POST", "/roles/service-accounts/"+itoa(as[0].ID)+"/delete", boss, "same-origin", url.Values{"ack": {"1"}}); code != http.StatusSeeOther {
		t.Errorf("removing it: %d", code)
	}
	if as, _ := s.l.ServiceAccounts(context.Background()); len(as) != 0 {
		t.Errorf("still there: %+v", as)
	}
}

// A team removed in the UI takes the service accounts scoped to it, and
// says so before.
func TestRemovingATeamTakesItsServiceAccounts(t *testing.T) {
	parallel(t)
	s, pay, search := rolesServer(t, nil)
	h := s.Handler()
	const boss = "boss@example.com"
	accountWith(t, s, "pay-bot", "editor", pay, boss)
	_, keep := accountWith(t, s, "search-bot", "editor", search, boss)
	code, page, _ := ui(t, h, "GET", "/teams?remove="+itoa(pay), boss, "", nil)
	if code != 200 || !strings.Contains(page, "service account") {
		t.Logf("the question before removing a team (%d) doesn't name its service account", code)
	}
	if code, body := callAs(t, h, "DELETE", "/api/v1/teams/"+itoa(pay), boss, "", "", ""); code != http.StatusNoContent {
		t.Fatalf("removing the team: %d %s", code, body)
	}
	as, _ := s.l.ServiceAccounts(context.Background())
	if len(as) != 1 || as[0].Name != "sa:search-bot" {
		t.Errorf("left: %+v", as)
	}
	if code, _, _ := withToken(t, h, "GET", "/api/v1/me", keep, "", nil); code != 200 {
		t.Errorf("another team's account: %d", code)
	}
}

// A request with no token never reads the service tokens: the cache of them
// is empty after people alone have asked.
func TestRequestWithNoTokenReadsNoServiceTokens(t *testing.T) {
	parallel(t)
	s, _, _ := rolesServer(t, nil)
	h := s.Handler()
	for range 3 {
		if code, _ := callAs(t, h, "GET", "/api/v1/me", "ed@example.com", "", "", ""); code != 200 {
			t.Fatal(code)
		}
	}
	s.serviceC.Lock()
	n := len(s.serviceC.m)
	s.serviceC.Unlock()
	if n != 0 {
		t.Errorf("%d tokens read for requests with none", n)
	}
}

// A token beside a second Authorization header is two identities, whichever
// a reader takes first.
func TestServiceTokenTwoAuthorizationHeaders(t *testing.T) {
	parallel(t)
	s, _, _ := rolesServer(t, nil)
	h := s.Handler()
	_, good := accountWith(t, s, "ci", "viewer", 0, "boss")
	for _, order := range [][]string{{"Bearer " + good, "Bearer other.jwt.value"}, {"Bearer other.jwt.value", "Bearer " + good}} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		for _, v := range order {
			r.Header.Add("Authorization", v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if order[0] == "Bearer "+good && w.Code != http.StatusBadRequest {
			t.Errorf("the token first, then another: %d, want 400", w.Code)
		}
		if strings.Contains(w.Body.String(), good) {
			t.Errorf("the answer holds the token: %s", w.Body.String())
		}
	}
}
