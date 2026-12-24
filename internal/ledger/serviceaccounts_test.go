package ledger

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"lapilli.dev/internal/ledger/ledgertest"
)

// A service account is made with a name that begins sa:, a viewer's role or
// an editor's, and nothing else: its name, role and team are checked, and
// the names a person is given are not its.
func TestServiceAccountMade(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	team, err := l.PutTeam(ctx, Team{Name: "payments", Rules: "^Pay"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []ServiceAccount{
		{Name: "", Role: "viewer"}, {Name: "sa:", Role: "viewer"}, {Name: "CI", Role: "viewer"}, {Name: "ci bot", Role: "viewer"},
		{Name: "sa:" + strings.Repeat("a", 65), Role: "viewer"}, {Name: "ci:bot", Role: "viewer"}, {Name: "sa:sa:x", Role: "viewer"},
		{Name: "ci", Role: "admin"}, {Name: "ci", Role: "approver"}, {Name: "ci", Role: ""},
		{Name: "ci", Role: "editor", TeamID: team + 40}, {Name: "ci", Role: "editor", TeamID: -1}, {Name: "ci", Role: "viewer", TeamID: team},
		{Name: "ci", Role: "viewer", Expires: time.Now().Add(-time.Hour)},
	} {
		if _, err := l.PutServiceAccount(ctx, bad, "ana"); !errors.As(err, new(ErrInvalid)) {
			t.Errorf("%+v: %v, want refused", bad, err)
		}
	}
	id, err := l.PutServiceAccount(ctx, ServiceAccount{Name: "ci-bot", Role: "editor", TeamID: team}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.PutServiceAccount(ctx, ServiceAccount{Name: "sa:ci-bot", Role: "viewer"}, "ana"); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("twice: %v", err)
	}
	as, err := l.ServiceAccounts(ctx)
	if err != nil || len(as) != 1 || as[0].ID != id || as[0].Name != "sa:ci-bot" || as[0].Role != "editor" || as[0].TeamID != team || as[0].By != "ana" {
		t.Fatalf("accounts: %+v %v", as, err)
	}
	// The table holds no other role, whatever is above it.
	if _, err := l.w.ExecContext(ctx, "INSERT INTO service_accounts (name, role, created, created_by) VALUES ('sa:x', 'admin', 1, 'ana')"); err == nil {
		t.Error("the table kept an admin")
	}
	if _, err := l.w.ExecContext(ctx, "INSERT INTO service_accounts (name, role, created, created_by) VALUES ('ana', 'viewer', 1, 'ana')"); err == nil {
		t.Error("the table kept a name that doesn't begin sa:")
	}
	// No grant, or sign-in name, is one.
	for _, who := range []string{"user:sa:ci-bot", "user:SA:ci-bot", "sa:ci-bot", "group:sa:x"} {
		if _, err := l.PutGrant(ctx, Grant{Who: who}, "ana"); who != "group:sa:x" && err == nil {
			t.Errorf("a role was given to %s", who)
		}
	}
	// Made and removed are noted, and are of the "role" kind, which only
	// admins read.
	if err := l.DeleteServiceAccount(ctx, id, "ana"); err != nil {
		t.Fatal(err)
	}
	if err := l.DeleteServiceAccount(ctx, id, "ana"); !errors.Is(err, ErrNotFound) {
		t.Errorf("twice: %v", err)
	}
	got := changesBy(t, l, "ana")
	for _, want := range []string{"service account sa:ci-bot made", "service account sa:ci-bot removed"} {
		if !slices.Contains(got, want) {
			t.Errorf("the log lacks %q: %v", want, got)
		}
		if KindOfChange(want) != "role" {
			t.Errorf("%q is of kind %s", want, KindOfChange(want))
		}
	}
}

// A token is shown once: the ledger holds its SHA-256 and its last four
// characters, in no column, change or log; it is found by its hash, taken
// back, and goes with its account.
func TestServiceTokenKeptByHash(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	id, err := l.PutServiceAccount(ctx, ServiceAccount{Name: "ci-bot", Role: "viewer"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(30 * 24 * time.Hour)
	token, k, err := l.MakeServiceToken(ctx, id, end, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if !WellFormedToken(token) || len(token) != len(TokenPrefix)+52 || k.Hint != token[len(token)-4:] || k.By != "ana" || k.AccountID != id {
		t.Fatalf("token %q, %+v", "…"+token[len(token)-4:], k)
	}
	other, _, err := l.MakeServiceToken(ctx, id, time.Time{}, "ana")
	if err != nil || other == token {
		t.Fatalf("a second token: %v", err)
	}
	// Nothing the ledger holds is the token.
	for _, q := range []string{"SELECT hash || hint || created_by FROM service_tokens", "SELECT what || before || after FROM changes", "SELECT name || created_by FROM service_accounts"} {
		rows, err := l.r.QueryContext(ctx, q)
		if err != nil {
			t.Fatal(q, err)
		}
		for rows.Next() {
			var s string
			rows.Scan(&s)
			if strings.Contains(s, token) || strings.Contains(s, other) || strings.Contains(s, token[len(TokenPrefix):]) {
				t.Errorf("%s holds the token: %q", q, s)
			}
		}
		rows.Close()
	}
	var hash string
	if err := l.r.QueryRowContext(ctx, "SELECT hash FROM service_tokens WHERE id = ?", k.ID).Scan(&hash); err != nil || hash != HashToken(token) || len(hash) != 64 {
		t.Fatalf("hash %q: %v", hash, err)
	}
	auths, err := l.ServiceAuths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := auths[HashToken(token)]
	if !ok || a.Account.Name != "sa:ci-bot" || a.Token.ID != k.ID || !a.Token.Expires.Equal(end.Truncate(time.Second)) {
		t.Fatalf("by hash: %+v %v", a, ok)
	}
	if _, ok := auths[token]; ok {
		t.Error("found by the token itself")
	}
	// Last use is noted, and doesn't count as a change to the ledger.
	gen := l.Gen()
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := l.TouchServiceToken(ctx, k.ID, at); err != nil {
		t.Fatal(err)
	}
	if l.Gen() != gen {
		t.Error("a token's last use counted as a change")
	}
	ks, _ := l.ServiceTokens(ctx)
	if i := slices.IndexFunc(ks, func(x ServiceToken) bool { return x.ID == k.ID }); i < 0 || !ks[i].LastUsed.Equal(at) {
		t.Errorf("last used: %+v", ks)
	}
	// Taken back: listed, as taken back; not again.
	if err := l.RevokeServiceToken(ctx, id, k.ID, "bo"); err != nil {
		t.Fatal(err)
	}
	if err := l.RevokeServiceToken(ctx, id, k.ID, "bo"); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("twice: %v", err)
	}
	if err := l.RevokeServiceToken(ctx, id+1, k.ID, "bo"); !errors.Is(err, ErrNotFound) {
		t.Errorf("of another account: %v", err)
	}
	auths, _ = l.ServiceAuths(ctx)
	if got := auths[HashToken(token)]; got.Token.Revoked.IsZero() || !auths[HashToken(other)].Token.Revoked.IsZero() {
		t.Errorf("taken back: %+v, the other %+v", got.Token, auths[HashToken(other)].Token)
	}
	if got := changesBy(t, l, "bo"); !slices.Equal(got, []string{"service account sa:ci-bot token taken back"}) {
		t.Errorf("bo's changes: %v", got)
	}
	// Made for no account, for one that ended, or ending in the past.
	if _, _, err := l.MakeServiceToken(ctx, id+9, time.Time{}, "ana"); !errors.Is(err, ErrNotFound) {
		t.Errorf("for no account: %v", err)
	}
	if _, _, err := l.MakeServiceToken(ctx, id, time.Now().Add(-time.Hour), "ana"); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("ending in the past: %v", err)
	}
	// Removed with its account.
	if err := l.DeleteServiceAccount(ctx, id, "ana"); err != nil {
		t.Fatal(err)
	}
	if ks, _ := l.ServiceTokens(ctx); len(ks) != 0 {
		t.Errorf("tokens left: %+v", ks)
	}
}

// An account has so many tokens, and those ended or taken back long ago go
// to make room.
func TestServiceTokensBounded(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	id, _ := l.PutServiceAccount(ctx, ServiceAccount{Name: "ci-bot", Role: "viewer"}, "ana")
	for range MaxServiceTokens {
		if _, _, err := l.MakeServiceToken(ctx, id, time.Time{}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := l.MakeServiceToken(ctx, id, time.Time{}, "ana"); !errors.As(err, new(ErrInvalid)) {
		t.Fatalf("one more: %v", err)
	}
	// One taken back long ago makes room.
	if _, err := l.w.ExecContext(ctx, "UPDATE service_tokens SET revoked = ? WHERE id = (SELECT min(id) FROM service_tokens)", time.Now().Add(-100*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.MakeServiceToken(ctx, id, time.Time{}, "ana"); err != nil {
		t.Errorf("after one went: %v", err)
	}
	// Accounts, too.
	for i := 1; i < MaxServiceAccounts; i++ {
		if _, err := l.PutServiceAccount(ctx, ServiceAccount{Name: "a" + string(rune('a'+i/26)) + string(rune('a'+i%26)), Role: "viewer"}, "ana"); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := l.PutServiceAccount(ctx, ServiceAccount{Name: "one-more", Role: "viewer"}, "ana"); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("past the most: %v", err)
	}
}

// A team removed takes the service accounts scoped to it, with their
// tokens, in the same write, each noted; another's stay.
func TestServiceAccountsGoWithTheirTeam(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	pay, _ := l.PutTeam(ctx, Team{Name: "payments", Rules: "^Pay"}, "ana")
	sea, _ := l.PutTeam(ctx, Team{Name: "search", Rules: "^Search"}, "ana")
	a, err := l.PutServiceAccount(ctx, ServiceAccount{Name: "pay-bot", Role: "editor", TeamID: pay}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := l.PutServiceAccount(ctx, ServiceAccount{Name: "search-bot", Role: "editor", TeamID: sea}, "ana")
	all, _ := l.PutServiceAccount(ctx, ServiceAccount{Name: "all-bot", Role: "editor"}, "ana")
	for _, id := range []int64{a, b, all} {
		if _, _, err := l.MakeServiceToken(ctx, id, time.Time{}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.DeleteTeam(ctx, pay, "bo"); err != nil {
		t.Fatal(err)
	}
	as, _ := l.ServiceAccounts(ctx)
	var names []string
	for _, x := range as {
		names = append(names, x.Name)
	}
	if !slices.Equal(names, []string{"sa:all-bot", "sa:search-bot"}) {
		t.Errorf("left: %v", names)
	}
	ks, _ := l.ServiceTokens(ctx)
	if len(ks) != 2 || slices.ContainsFunc(ks, func(k ServiceToken) bool { return k.AccountID == a }) {
		t.Errorf("tokens left: %+v", ks)
	}
	if got := changesBy(t, l, "bo"); !slices.Contains(got, "service account sa:pay-bot removed") {
		t.Errorf("bo's changes: %v", got)
	}
}

// A role given may end: past it Ended says so, the ledger keeps it listed,
// and a time in the past is refused. A declared one takes the end the
// file gives, and loses it when the file drops it.
func TestGrantEnds(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	if _, err := l.PutGrant(ctx, Grant{Who: "user:bo", Expires: time.Now().Add(-time.Minute)}, "ana"); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("an end in the past: %v", err)
	}
	end := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	id, err := l.PutGrant(ctx, Grant{Who: "user:bo", Expires: end}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.PutGrant(ctx, Grant{Who: "user:cy"}, "ana"); err != nil {
		t.Fatal(err)
	}
	gs, _ := l.Grants(ctx)
	if len(gs) != 2 || gs[0].ID != id || !gs[0].Expires.Equal(end) || !gs[1].Expires.IsZero() {
		t.Fatalf("grants: %+v", gs)
	}
	if gs[0].Ended(end.Add(-time.Second)) || !gs[0].Ended(end) || gs[1].Ended(end.Add(1000*time.Hour)) {
		t.Error("Ended")
	}
	// Taken away as one that ended is.
	if err := l.DeleteGrant(ctx, id, "ana"); err != nil {
		t.Fatal(err)
	}

	// --config's until.
	ends := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	d := declaredOf()
	d.Grants[1].Until = ends
	if r, skipped := reconcile(t, l, d, Leave{}); len(skipped) != 0 || r.Made == 0 {
		t.Fatalf("%+v %v", r, skipped)
	}
	gs, _ = l.Grants(ctx)
	by := map[string]Grant{}
	for _, g := range gs {
		by[g.Who] = g
	}
	if g := by["user:ana@example.com"]; !g.Declared || !g.Expires.Equal(ends) {
		t.Errorf("declared with an end: %+v", g)
	}
	if g := by["group:payments-oncall"]; !g.Expires.IsZero() {
		t.Errorf("declared with none: %+v", g)
	}
	// The same again writes nothing; another end changes it; none removes it.
	if r, _ := reconcile(t, l, d, Leave{}); r.Any() {
		t.Errorf("the same file again: %+v", r)
	}
	d.Grants[1].Until = ends.Add(time.Hour)
	if r, _ := reconcile(t, l, d, Leave{}); r.Changed != 1 {
		t.Errorf("another end: %+v", r)
	}
	d.Grants[1].Until = time.Time{}
	if r, _ := reconcile(t, l, d, Leave{}); r.Changed != 1 {
		t.Errorf("no end: %+v", r)
	}
	gs, _ = l.Grants(ctx)
	for _, g := range gs {
		if !g.Expires.IsZero() {
			t.Errorf("still ends: %+v", g)
		}
	}
}

// Whoever made the token a service account proposed with can't approve its
// proposal, any more than the account can; another may.
func TestApproveNotByTheTokensMaker(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	p := proposal("HighErrors", KindFor)
	p.MadeBy, p.Agent, p.Via = "sa:ci-bot", true, "Ana"
	id, err := l.Propose(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.ProposalByID(ctx, id)
	if err != nil || got.Via != "ana" || got.MadeBy != "sa:ci-bot" {
		t.Fatalf("kept as %q for %q: %v", got.MadeBy, got.Via, err)
	}
	for _, by := range []string{"ana", "ANA", "sa:ci-bot"} {
		if _, err := l.Approve(ctx, id, by, 1, time.Time{}); !errors.Is(err, ErrOwnProposal) {
			t.Errorf("approved by %s: %v", by, err)
		}
	}
	if p, err := l.Approve(ctx, id, "bo", 1, time.Time{}); err != nil || p.State != StateApproved {
		t.Errorf("approved by another: %+v %v", p, err)
	}
	// A proposal with none is as it was.
	id2, err := l.Propose(ctx, proposal("Latency", KindFor))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Approve(ctx, id2, "ana", 1, time.Time{}); err != nil {
		t.Errorf("one that no token made: %v", err)
	}
}

// A ledger migrated from 036 keeps its roles, with no end, and takes
// service accounts and ends after.
func TestMigrate037(t *testing.T) {
	ctx := context.Background()
	where := place(t)
	l, err := openAt(ctx, where, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.PutGrant(ctx, Grant{Who: "user:bo"}, "ana"); err != nil {
		t.Fatal(err)
	}
	pid, err := l.Propose(ctx, proposal("HighErrors", KindFor))
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if strings.HasPrefix(where, "postgres") {
		c, err := pgx.Connect(ctx, where)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range append(slices.Concat(ledgertest.Undo038, ledgertest.Undo037), "UPDATE schema_version SET version = 36") {
			if _, err := c.Exec(ctx, q); err != nil {
				t.Fatal(q, err)
			}
		}
		c.Close(ctx)
	} else {
		l, err := Open(ctx, where, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range append(slices.Concat(ledgertest.Undo038, ledgertest.Undo037), "PRAGMA user_version = 36") {
			if _, err := l.w.ExecContext(ctx, q); err != nil {
				t.Fatal(q, err)
			}
		}
		l.Close()
	}
	l2, err := openAt(ctx, where, time.UTC)
	if err != nil {
		t.Fatalf("migrating to 037: %v", err)
	}
	defer l2.Close()
	gs, err := l2.Grants(ctx)
	if err != nil || len(gs) != 1 || gs[0].Who != "user:bo" || !gs[0].Expires.IsZero() {
		t.Fatalf("roles after migrating: %+v %v", gs, err)
	}
	if p, err := l2.ProposalByID(ctx, pid); err != nil || p.Via != "" {
		t.Fatalf("a proposal after migrating: %+v %v", p, err)
	}
	id, err := l2.PutServiceAccount(ctx, ServiceAccount{Name: "ci-bot", Role: "viewer"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l2.MakeServiceToken(ctx, id, time.Time{}, "ana"); err != nil {
		t.Fatal(err)
	}
}
