package ledger

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Service accounts, and the tokens that sign them in
// (docs/design/serviceaccounts.md): a name no person holds, sa:NAME, with
// a viewer's role or an editor's, of every team or of one, and tokens an
// admin makes, which lapilli serve takes as bearer tokens.

// Service accounts and their tokens are kept this many at most.
const (
	MaxServiceAccounts = 100
	// MaxServiceTokens is how many tokens an account has at most, taken
	// back and ended included: those ended or taken back over
	// serviceTokenKeep ago are let go of when a token is made.
	MaxServiceTokens = 50
)

const serviceTokenKeep = 90 * 24 * time.Hour

// ServicePrefix begins every service account's name, and so is no one's
// else: the sign-in takes no name that begins with it, and no role is
// given to one.
const ServicePrefix = "sa:"

// TokenPrefix begins every service account's token, so that a secret
// scanner can name one in a leak, and lapilli serve tell it from an ID
// token before it parses it.
const TokenPrefix = "lapilli_sa_"

// tokenChars is how many characters of base32 follow the prefix: 256 bits.
const tokenChars = 52

// ServiceNote begins what the changes say of a service account, and of a
// token of one: only admins read those, as they read a role given.
const ServiceNote = "service account "

// Roles a service account is given: never an admin's or an approver's.
const (
	ServiceViewer = "viewer"
	ServiceEditor = "editor"
)

var serviceName = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// ServiceAccount is a name of its own with a role.
type ServiceAccount struct {
	ID int64 `json:"id"`
	// Name is sa:NAME, whole.
	Name string `json:"name"`
	// Role is viewer or editor; TeamID the team an editor edits, 0 for
	// every team.
	Role    string    `json:"role"`
	TeamID  int64     `json:"team_id,omitempty"`
	Created time.Time `json:"created"`
	By      string    `json:"by"`
	// Expires is when the account ends and none of its tokens is taken;
	// zero for never.
	Expires time.Time `json:"expires,omitzero"`
}

// ServiceToken is an account's way in, as the ledger keeps it: never the
// token itself.
type ServiceToken struct {
	ID        int64 `json:"id"`
	AccountID int64 `json:"account_id"`
	// Hint is the token's last four characters, to tell it apart.
	Hint    string    `json:"hint"`
	Created time.Time `json:"created"`
	By      string    `json:"by"`
	// Expires, LastUsed and Revoked are zero for never, never and not taken
	// back.
	Expires  time.Time `json:"expires,omitzero"`
	LastUsed time.Time `json:"last_used,omitzero"`
	Revoked  time.Time `json:"revoked,omitzero"`
	// Hash is the SHA-256 of the token, in hexadecimal: how it is found. It
	// is in no answer.
	Hash string `json:"-"`
}

// ServiceName is a service account's name as the ledger keeps it, from NAME
// or sa:NAME; invalid when it isn't 1 to 64 lower-case letters, digits and
// hyphens.
func ServiceName(s string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(s), ServicePrefix)
	if !serviceName.MatchString(name) {
		return "", invalid("a service account's name is 1 to 64 lower-case letters, digits and hyphens, as sa:ci-bot")
	}
	return ServicePrefix + name, nil
}

// IsServiceName reports whether a name is one a service account would have:
// sa: in any letter case, which no person may be called.
func IsServiceName(s string) bool {
	return len(s) >= len(ServicePrefix) && strings.EqualFold(s[:len(ServicePrefix)], ServicePrefix)
}

// HashToken is a token's SHA-256, in hexadecimal.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// WellFormedToken reports whether a string has the shape of a service
// account's token: the prefix and 52 characters of lower-case base32.
func WellFormedToken(s string) bool {
	rest, ok := strings.CutPrefix(s, TokenPrefix)
	if !ok || len(rest) != tokenChars {
		return false
	}
	for _, c := range rest {
		if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return TokenPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

func zeroable(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromZero(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return unix(n)
}

const serviceAccountColumns = "id, name, role, team_id, created, created_by, expires"

func scanAccount(row interface{ Scan(...any) error }) (ServiceAccount, error) {
	var a ServiceAccount
	var created, expires int64
	if err := row.Scan(&a.ID, &a.Name, &a.Role, &a.TeamID, &created, &a.By, &expires); err != nil {
		return a, err
	}
	a.Created, a.Expires = unix(created), fromZero(expires)
	return a, nil
}

// ServiceAccounts are the service accounts, by name.
func (l *Ledger) ServiceAccounts(ctx context.Context) ([]ServiceAccount, error) {
	return serviceAccounts(ctx, l.r)
}

func serviceAccounts(ctx context.Context, q queryer) ([]ServiceAccount, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+serviceAccountColumns+" FROM service_accounts ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServiceAccount
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ServiceTokens are every account's tokens, by account and when they were
// made. The token itself is gone from them: only its last four
// characters.
func (l *Ledger) ServiceTokens(ctx context.Context) ([]ServiceToken, error) {
	rows, err := l.r.QueryContext(ctx, "SELECT id, account_id, hash, hint, created, created_by, expires, last_used, revoked FROM service_tokens ORDER BY account_id, created, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServiceToken
	for rows.Next() {
		var k ServiceToken
		var created, expires, used, revoked int64
		if err := rows.Scan(&k.ID, &k.AccountID, &k.Hash, &k.Hint, &created, &k.By, &expires, &used, &revoked); err != nil {
			return nil, err
		}
		k.Created, k.Expires, k.LastUsed, k.Revoked = unix(created), fromZero(expires), fromZero(used), fromZero(revoked)
		out = append(out, k)
	}
	return out, rows.Err()
}

// PutServiceAccount makes a service account, a viewer or an editor of every
// team or of one, which ends at Expires if that isn't zero. Its name is
// NAME or sa:NAME.
func (l *Ledger) PutServiceAccount(ctx context.Context, a ServiceAccount, by string) (int64, error) {
	name, err := ServiceName(a.Name)
	if err != nil {
		return 0, err
	}
	a.Name = name
	switch {
	case a.Role != ServiceViewer && a.Role != ServiceEditor:
		return 0, invalid("a service account is a viewer or an editor: admins and approvers are people's, named by the flags")
	case a.TeamID < 0:
		return 0, invalid("no such team")
	case a.Role == ServiceViewer && a.TeamID != 0:
		return 0, invalid("a viewer looks at every team: give a team only to an editor")
	case !a.Expires.IsZero() && !a.Expires.After(time.Now()):
		return 0, invalid("its end is in the past")
	}
	var id int64
	err = l.write(ctx, func(t *txn) error {
		if _, limited := scopeOf(t.ctx); limited {
			return ErrNotYourTeam
		}
		if a.TeamID != 0 {
			var x int
			if err := t.QueryRowContext(t.ctx, "SELECT 1 FROM teams WHERE id = ?", a.TeamID).Scan(&x); err != nil {
				return invalid("no such team")
			}
		}
		var n int
		if err := t.QueryRowContext(t.ctx, "SELECT count(*) FROM service_accounts").Scan(&n); err != nil {
			return err
		}
		if n >= MaxServiceAccounts {
			return invalid("the ledger keeps %d service accounts at most", MaxServiceAccounts)
		}
		now := time.Now()
		err := t.QueryRowContext(t.ctx, "INSERT INTO service_accounts (name, role, team_id, created, created_by, expires) VALUES (?, ?, ?, ?, ?, ?) RETURNING id",
			a.Name, a.Role, a.TeamID, now.Unix(), by, zeroable(a.Expires)).Scan(&id)
		if err != nil {
			if unique(err) {
				return invalid("%s is a service account already", a.Name)
			}
			return err
		}
		a.ID, a.Created, a.By = id, unix(now.Unix()), by
		return change(t, by, ServiceNote+a.Name+" made", nil, a)
	})
	return id, err
}

// DeleteServiceAccount removes a service account with its tokens.
func (l *Ledger) DeleteServiceAccount(ctx context.Context, id int64, by string) error {
	return l.write(ctx, func(t *txn) error {
		if _, limited := scopeOf(t.ctx); limited {
			return ErrNotYourTeam
		}
		a, err := scanAccount(t.QueryRowContext(t.ctx, "SELECT "+serviceAccountColumns+" FROM service_accounts WHERE id = ?", id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		return removeService(t, a, by)
	})
}

// removeService deletes an account and its tokens, and notes it.
func removeService(t *txn, a ServiceAccount, by string) error {
	for _, q := range []string{"DELETE FROM service_tokens WHERE account_id = ?", "DELETE FROM service_accounts WHERE id = ?"} {
		if _, err := t.ExecContext(t.ctx, q, a.ID); err != nil {
			return err
		}
	}
	return change(t, by, ServiceNote+a.Name+" removed", a, nil)
}

// MakeServiceToken makes a token for a service account, which ends at
// expires (zero for never), and gives it: the only time it is, as the
// ledger keeps its SHA-256 and its last four characters alone.
func (l *Ledger) MakeServiceToken(ctx context.Context, account int64, expires time.Time, by string) (token string, k ServiceToken, err error) {
	if !expires.IsZero() && !expires.After(time.Now()) {
		return "", k, invalid("its end is in the past")
	}
	token, err = newToken()
	if err != nil {
		return "", k, err
	}
	hash := HashToken(token)
	err = l.write(ctx, func(t *txn) error {
		if _, limited := scopeOf(t.ctx); limited {
			return ErrNotYourTeam
		}
		a, err := scanAccount(t.QueryRowContext(t.ctx, "SELECT "+serviceAccountColumns+" FROM service_accounts WHERE id = ?", account))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		now := time.Now()
		if !a.Expires.IsZero() && !a.Expires.After(now) {
			return invalid("%s has ended: a token is made for an account that hasn't", a.Name)
		}
		// Those ended or taken back long ago go, to make room.
		old := now.Add(-serviceTokenKeep).Unix()
		if _, err := t.ExecContext(t.ctx, "DELETE FROM service_tokens WHERE account_id = ? AND (revoked != 0 AND revoked < ? OR expires != 0 AND expires < ?)", account, old, old); err != nil {
			return err
		}
		var n int
		if err := t.QueryRowContext(t.ctx, "SELECT count(*) FROM service_tokens WHERE account_id = ?", account).Scan(&n); err != nil {
			return err
		}
		if n >= MaxServiceTokens {
			return invalid("%s has %d tokens: remove the account, or wait until some have been ended or taken back for %d days", a.Name, MaxServiceTokens, int(serviceTokenKeep/(24*time.Hour)))
		}
		hint := token[len(token)-4:]
		var id int64
		if err := t.QueryRowContext(t.ctx, "INSERT INTO service_tokens (account_id, hash, hint, created, created_by, expires) VALUES (?, ?, ?, ?, ?, ?) RETURNING id",
			account, hash, hint, now.Unix(), by, zeroable(expires)).Scan(&id); err != nil {
			return err
		}
		k = ServiceToken{ID: id, AccountID: account, Hint: hint, Created: unix(now.Unix()), By: by, Expires: fromZero(zeroable(expires))}
		return change(t, by, ServiceNote+a.Name+" token made", nil, k)
	})
	if err != nil {
		return "", ServiceToken{}, err
	}
	return token, k, nil
}

// RevokeServiceToken takes a token of an account back: it is refused from
// the next request, and stays listed, as taken back.
func (l *Ledger) RevokeServiceToken(ctx context.Context, account, token int64, by string) error {
	return l.write(ctx, func(t *txn) error {
		if _, limited := scopeOf(t.ctx); limited {
			return ErrNotYourTeam
		}
		var name, hint string
		var revoked int64
		err := t.QueryRowContext(t.ctx, `SELECT a.name, k.hint, k.revoked FROM service_tokens k JOIN service_accounts a ON a.id = k.account_id
			WHERE k.id = ? AND k.account_id = ?`, token, account).Scan(&name, &hint, &revoked)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if revoked != 0 {
			return invalid("this token was taken back already")
		}
		now := time.Now().Unix()
		if _, err := t.ExecContext(t.ctx, "UPDATE service_tokens SET revoked = ? WHERE id = ?", now, token); err != nil {
			return err
		}
		return change(t, by, ServiceNote+name+" token taken back", ServiceToken{ID: token, AccountID: account, Hint: hint}, nil)
	})
}

// ServiceAuth is a token's account, as a request is let in by it.
type ServiceAuth struct {
	Account ServiceAccount
	Token   ServiceToken
}

// ServiceAuths are every token and the account it belongs to, by the
// token's hash (HashToken): what lapilli serve reads once for each change
// to the ledger, to let a request in by its token.
func (l *Ledger) ServiceAuths(ctx context.Context) (map[string]ServiceAuth, error) {
	as, err := serviceAccounts(ctx, l.r)
	if err != nil {
		return nil, err
	}
	ks, err := l.ServiceTokens(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ServiceAuth, len(ks))
	for _, k := range ks {
		if i := slices.IndexFunc(as, func(a ServiceAccount) bool { return a.ID == k.AccountID }); i >= 0 {
			out[k.Hash] = ServiceAuth{Account: as[i], Token: k}
		}
	}
	return out, nil
}

// TouchServiceToken notes when a token was last used, as a write that
// changes nothing a page shows.
func (l *Ledger) TouchServiceToken(ctx context.Context, token int64, at time.Time) error {
	return l.writeAside(ctx, func(t *txn) error {
		_, err := t.ExecContext(t.ctx, "UPDATE service_tokens SET last_used = ? WHERE id = ? AND last_used < ?", at.Unix(), token, at.Unix())
		return err
	})
}

// removeTeamServices removes the service accounts of a team that is taken
// away, with their tokens, each noted.
func removeTeamServices(t *txn, team int64, by string) error {
	as, err := serviceAccounts(t.ctx, t)
	if err != nil {
		return err
	}
	for _, a := range as {
		if a.TeamID != team {
			continue
		}
		if err := removeService(t, a, by); err != nil {
			return err
		}
	}
	return nil
}
