package ledger

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"lapilli.dev/internal/incident"
)

// Roles kept in the ledger, and what a team's editors may change
// (docs/design/serveops.md). The flags give every role; an admin can give,
// in the UI, an editor's role, of every team or of one, and nothing more.

// Grant is a role an admin gave: an editor of every team (TeamID 0), or of
// one.
type Grant struct {
	ID int64 `json:"id"`
	// Who is user:NAME or group:NAME, as the sign-in proxy names them.
	Who string `json:"who"`
	// Role is editor: the only one the ledger keeps.
	Role    string    `json:"role"`
	TeamID  int64     `json:"team_id,omitempty"`
	Created time.Time `json:"created"`
	By      string    `json:"by,omitempty"`
	// Expires is when the role ends: past it, it is not applied, and it
	// stays listed, as ended, until an admin takes it away. Zero for never.
	Expires time.Time `json:"expires,omitzero"`
	// Declared says --config declares it: the UI and the API don't take it
	// away (docs/design/serveops.md).
	Declared bool `json:"declared,omitempty"`
	// GivenBack says a file declared it and a leader without --config gave
	// it back to the UI: until the UI changes it, the next file that
	// doesn't declare it again leaves it as one it no longer declares.
	GivenBack bool `json:"-"`
}

// RoleGiven and RoleTaken begin what the changes say of a role given or
// taken away, with whom: only admins see those.
const (
	RoleGiven = "role given to "
	RoleTaken = "role taken from "
)

// GrantedRole is the only role a grant gives.
const GrantedRole = "editor"

// MaxGrants is how many roles the ledger keeps.
const MaxGrants = 1000

// ErrNotYourTeam is a change a team's editor may not make: to what is
// another team's, or everyone's.
var ErrNotYourTeam = errors.New("only an editor of its team can change this")

// scoped is what the writes made with a context may change: the rows of
// these teams.
type scoped struct{ teams []int64 }

type scopeKey struct{}

// WithTeams limits the writes made with ctx to what the editors of these
// teams may change: the tasks, quiet windows and reports of these teams,
// and notes keeping their team. With no teams, nothing.
func WithTeams(ctx context.Context, teams []int64) context.Context {
	return context.WithValue(ctx, scopeKey{}, scoped{slices.Clone(teams)})
}

// scopeOf is the teams the writes made with ctx are limited to; limited is
// false for writes that aren't.
func scopeOf(ctx context.Context) (teams []int64, limited bool) {
	s, ok := ctx.Value(scopeKey{}).(scoped)
	return s.teams, ok
}

// TeamsOf is the teams the writes made with ctx are limited to; limited is
// false for writes that aren't.
func TeamsOf(ctx context.Context) (teams []int64, limited bool) { return scopeOf(ctx) }

// inScope refuses a write, in a transaction limited to some teams, to a row
// of none of them: everyone's (0), or a team removed's (negative).
func inScope(t *txn, team int64) error {
	teams, limited := scopeOf(t.ctx)
	if !limited || team > 0 && slices.Contains(teams, team) {
		return nil
	}
	return ErrNotYourTeam
}

// ownership says which team owns a rule's alert, as the pages work it out:
// a note's team; or else the first team, by name, whose pattern matches the
// rule's name; or else the first whose labels the alert has. The rule's
// name decides before any label, so a team that owns by labels can't take
// a rule another team's pattern or note claims. The pages read the labels
// the rule sets; this, the alert's, which hold those and more: they agree
// but where an alert carries a team's label its rule doesn't set.
type ownership struct {
	teams []ownTeam
	notes map[string]int64
	// first is, for each rule's name, the index of the first team whose
	// pattern matches it; len(teams) for none.
	first map[string]int
}

type ownTeam struct {
	id     int64
	re     *regexp.Regexp
	labels incident.Labels
}

func (l *Ledger) ownership(ctx context.Context, q queryer) (*ownership, error) {
	o := &ownership{notes: map[string]int64{}, first: map[string]int{}}
	rows, err := q.QueryContext(ctx, "SELECT id, rules, labels FROM teams ORDER BY name")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t ownTeam
		var rules, labels string
		if err := rows.Scan(&t.id, &rules, &labels); err != nil {
			rows.Close()
			return nil, err
		}
		if rules != "" {
			t.re, _ = regexp.Compile(rules)
		}
		if t.labels, err = readLabels(labels); err != nil {
			rows.Close()
			return nil, err
		}
		o.teams = append(o.teams, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.QueryContext(ctx, "SELECT rule, team_id FROM notes WHERE team_id IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rule string
		var team int64
		if err := rows.Scan(&rule, &team); err != nil {
			return nil, err
		}
		o.notes[rule] = team
	}
	return o, rows.Err()
}

// of is the team that owns a rule's alert with these labels; 0 for none.
func (o *ownership) of(rule string, labels map[string]string) int64 {
	if id, ok := o.notes[rule]; ok {
		return id
	}
	first, ok := o.first[rule]
	if !ok {
		first = slices.IndexFunc(o.teams, func(t ownTeam) bool { return t.re != nil && t.re.MatchString(rule) })
		if first < 0 {
			first = len(o.teams)
		}
		o.first[rule] = first
	}
	if first < len(o.teams) {
		return o.teams[first].id
	}
	for _, t := range o.teams {
		if len(t.labels) > 0 && hasLabels(labels, t.labels) {
			return t.id
		}
	}
	return 0
}

// hasLabels reports whether labels have, for each label named, one of its
// values.
func hasLabels(labels map[string]string, want incident.Labels) bool {
	for k, vs := range want {
		if v, ok := labels[k]; !ok || !slices.Contains(vs, v) {
			return false
		}
	}
	return true
}

// pendTeamWindows notes, to be judged again, the spans of every team's
// quiet window: who owns what changed, and with it what they quiet.
func (l *Ledger) pendTeamWindows(t *txn) error {
	ws, err := l.windows(t.ctx, t, "WHERE team_id != 0")
	if err != nil {
		return err
	}
	// And every team's marked window: what they mark changes too.
	ms, err := l.markedRows(t.ctx, t, "WHERE m.team_id != 0")
	if err != nil || len(ws)+len(ms) == 0 {
		return err
	}
	now := time.Now()
	spans := make([][2]int64, 0, len(ws)+len(ms))
	for _, w := range ws {
		spans = append(spans, w.span(now))
	}
	for _, m := range ms {
		spans = append(spans, m.span(now))
	}
	return pend(t, spans)
}

// MaxName is how long a name the sign-in proxy gives may be, in bytes.
const MaxName = 200

// blank are letters and marks that show nothing on their own: a name
// with one can look like another's.
var blank = map[rune]bool{0x034F: true, 0x115F: true, 0x1160: true, 0x17B4: true, 0x17B5: true, 0x2800: true, 0x3164: true, 0xFFA0: true}

// Hidden reports whether a name has a character that doesn't show, and so
// could make it look like another's: a control character; a format
// character (a zero-width space, a soft hyphen, a word joiner, a byte
// order mark, those that turn text around), but the zero-width joiner and
// non-joiner between two letters of one script, or two emoji, as names
// written in Persian or with emoji use them; a letter or mark that shows
// nothing on its own; or a variation selector but after a symbol.
func Hidden(name string) bool {
	rs := []rune(name)
	for i, r := range rs {
		switch {
		case unicode.IsControl(r), blank[r]:
			return true
		case r == 0x200C || r == 0x200D:
			p := i - 1
			for p >= 0 && (rs[p] >= 0xFE00 && rs[p] <= 0xFE0F) {
				p--
			}
			if p < 0 || i+1 >= len(rs) || !joins(rs[p], rs[i+1]) {
				return true
			}
		case unicode.Is(unicode.Cf, r):
			return true
		case r >= 0xFE00 && r <= 0xFE0F:
			if i == 0 || !emoji(rs[i-1]) {
				return true
			}
		}
	}
	return false
}

// joins reports whether a joiner may stand between two characters: two
// letters of one script beyond ASCII, or two emoji.
func joins(a, b rune) bool {
	if emoji(a) && emoji(b) {
		return true
	}
	if a < 0x80 || b < 0x80 || !unicode.IsLetter(a) || !unicode.IsLetter(b) {
		return false
	}
	for _, script := range unicode.Scripts {
		if unicode.Is(script, a) {
			return unicode.Is(script, b)
		}
	}
	return false
}

// emoji is a symbol beyond ASCII, or a skin tone, as emoji are made of.
func emoji(r rune) bool {
	return r >= 0x80 && unicode.Is(unicode.So, r) || r >= 0x1F3FB && r <= 0x1F3FF
}

// Ended reports whether a role has ended at a time.
func (g Grant) Ended(now time.Time) bool { return !g.Expires.IsZero() && !g.Expires.After(now) }

// grantName is a name a grant gives a role to: user:NAME or group:NAME.
func grantName(who string) (string, error) {
	who = strings.TrimSpace(who)
	kind, name, ok := strings.Cut(who, ":")
	name = strings.TrimSpace(name)
	switch {
	case !ok || kind != "user" && kind != "group" || name == "":
		return "", invalid("a role is given to user:NAME or group:NAME, as the sign-in proxy names them")
	case len(name) > MaxName || Hidden(name):
		return "", invalid("a name is 200 bytes at most, with no character that doesn't show")
	case name == "*":
		return "", invalid("everyone is given a role by the flags only")
	case kind == "user" && IsServiceName(name):
		return "", invalid("%s is a name Lapilli keeps for service accounts: they are made as such, and given their role there", name)
	case kind == "group" && strings.Contains(name, ","):
		return "", invalid("a group's name has no comma: the sign-in proxy separates groups by commas")
	}
	if f := FoldName(name); kind == "user" && slices.ContainsFunc([]string{"anonymous", Copier, FiringsCopier, ResponsesCopier, GrafanaCopier, TaskTracker, ChangesCopier, Proposer, ConfigBy},
		func(n string) bool { return f == FoldName(n) }) {
		return "", invalid("%s is a name Lapilli keeps for itself", name)
	}
	return kind + ":" + name, nil
}

// Grants are the roles given in the UI, by whom they are given to.
func (l *Ledger) Grants(ctx context.Context) ([]Grant, error) {
	return grants(ctx, l.r)
}

// grants are the roles given in the UI or declared, read with q: the
// ledger's reader, or a write.
func grants(ctx context.Context, q queryer) ([]Grant, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, who, role, team_id, created, created_by, declared, given_back, expires FROM grants ORDER BY who, team_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Grant
	for rows.Next() {
		var g Grant
		var at, expires int64
		if err := rows.Scan(&g.ID, &g.Who, &g.Role, &g.TeamID, &at, &g.By, &g.Declared, &g.GivenBack, &expires); err != nil {
			return nil, err
		}
		g.Created, g.Expires = unix(at), fromZero(expires)
		out = append(out, g)
	}
	return out, rows.Err()
}

// PutGrant gives a role: an editor's, of every team or of one. Any other
// is refused, here and by the table.
func (l *Ledger) PutGrant(ctx context.Context, g Grant, by string) (int64, error) {
	if g.Role == "" {
		g.Role = GrantedRole
	}
	if g.Role != GrantedRole {
		return 0, invalid("the UI gives an editor's role, of every team or of one: admins and approvers are named by the flags")
	}
	who, err := grantName(g.Who)
	if err != nil {
		return 0, err
	}
	g.Who = who
	if g.TeamID < 0 {
		return 0, invalid("no such team")
	}
	if !g.Expires.IsZero() && !g.Expires.After(time.Now()) {
		return 0, invalid("its end is in the past")
	}
	var id int64
	err = l.write(ctx, func(t *txn) error {
		if _, limited := scopeOf(t.ctx); limited {
			return ErrNotYourTeam
		}
		if g.TeamID != 0 {
			var x int
			if err := t.QueryRowContext(t.ctx, "SELECT 1 FROM teams WHERE id = ?", g.TeamID).Scan(&x); err != nil {
				return invalid("no such team")
			}
		}
		// What --config declares has its own most (MaxGrants a file).
		var n int
		if err := t.QueryRowContext(t.ctx, "SELECT count(*) FROM grants WHERE declared = 0").Scan(&n); err != nil {
			return err
		}
		if n >= MaxGrants {
			return invalid("the ledger keeps %d roles at most", MaxGrants)
		}
		if err := fullOf(t, "grants"); err != nil {
			return err
		}
		err := t.QueryRowContext(t.ctx, "INSERT INTO grants (who, role, team_id, created, created_by, expires) VALUES (?, ?, ?, ?, ?, ?) RETURNING id",
			g.Who, g.Role, g.TeamID, time.Now().Unix(), by, zeroable(g.Expires)).Scan(&id)
		if err != nil {
			if unique(err) {
				return invalid("%s has that role already", g.Who)
			}
			return err
		}
		g.ID = id
		return change(t, by, RoleGiven+g.Who, nil, g)
	})
	return id, err
}

// DeleteGrant takes a role away.
func (l *Ledger) DeleteGrant(ctx context.Context, id int64, by string) error {
	return l.write(ctx, func(t *txn) error {
		if _, limited := scopeOf(t.ctx); limited {
			return ErrNotYourTeam
		}
		var g Grant
		var at, expires int64
		if err := t.QueryRowContext(t.ctx, "SELECT id, who, role, team_id, created, created_by, expires FROM grants WHERE id = ?", id).
			Scan(&g.ID, &g.Who, &g.Role, &g.TeamID, &at, &g.By, &expires); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		g.Created, g.Expires = unix(at), fromZero(expires)
		if err := isDeclared(t, "grants", id); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM grants WHERE id = ?", id); err != nil {
			return err
		}
		// What was taken, of which team, kept with it.
		return change(t, by, RoleTaken+g.Who, g, nil)
	})
}
