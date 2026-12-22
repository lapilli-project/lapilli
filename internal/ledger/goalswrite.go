package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Goals made in the UI (docs/design/goals.md, "Goals made in the UI"): the
// goals table holds the file's (declared) and the UI's, by one unique name.
// An admin writes any; an editor a team's; a team's editors their team's,
// before and after, as a report is (inScope). Nobody changes a declared
// goal in the UI (ErrDeclared). What reads goals changes not at all: a
// goal is checked, told and made a task of as a declared one is.

// goalKept and the other words the activity log notes a goal by.
const (
	goalKeptNow     = " kept"
	goalDeletedNow  = " deleted"
	goalDeclaredNow = " declared in config"
)

// GoalKeptWhat and GoalDeclaredWhat are what the activity log notes of a
// goal kept, and of one the file takes over, as GoalChangedBy reads them.
func GoalKeptWhat(name string) string     { return "goal " + name + goalKeptNow }
func GoalDeclaredWhat(name string) string { return "goal " + name + goalDeclaredNow }

// fifthList refuses a set of lists of severities counted as critical that
// holds more than MaxGoalCriticals, naming those in use.
func fifthList(lists [][]string) error {
	if len(lists) <= MaxGoalCriticals {
		return nil
	}
	var in []string
	for _, l := range lists {
		in = append(in, "["+strings.Join(l, ", ")+"]")
	}
	slices.Sort(in)
	return invalid("the goals count %d lists of severities as critical at most, and these are in use: %s; give this goal one of them", MaxGoalCriticals, strings.Join(in, " "))
}

// GoalByName is the goal of a name, ErrNotFound for none.
func (l *Ledger) GoalByName(ctx context.Context, name string) (Goal, error) {
	return goalByName(ctx, l.r, name)
}

func goalByName(ctx context.Context, q queryer, name string) (Goal, error) {
	gs, err := goals(ctx, q)
	if err != nil {
		return Goal{}, err
	}
	if i := slices.IndexFunc(gs, func(g Goal) bool { return g.Name == name }); i >= 0 {
		return gs[i], nil
	}
	return Goal{}, ErrNotFound
}

// GoalChangedBy is who last kept a goal, and when: the activity log's
// latest entry for it, made by a person in the UI or by the file
// (ConfigBy). ok is false when the log holds none (one kept before the
// log was trimmed).
func (l *Ledger) GoalChangedBy(ctx context.Context, name string) (by string, at time.Time, ok bool, err error) {
	var secs int64
	err = l.r.QueryRowContext(ctx, "SELECT by, at FROM changes WHERE what IN (?, ?) ORDER BY id DESC LIMIT 1",
		GoalKeptWhat(name), GoalDeclaredWhat(name)).Scan(&by, &secs)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	return by, time.Unix(secs, 0).UTC(), true, nil
}

// PutGoal makes a goal (isNew) or changes the one of g's name, made in the
// UI. A name is fixed once made. It is checked as the file's goals are
// (CheckGoal), then as the ledger holds them: a declared goal is refused
// (ErrDeclared); a write limited to some teams (a team's editors) is
// refused for a goal of everyone's, of each team's, or of another team's,
// before and after; the UI makes MaxGoals at most, the last AdminGoals an
// admin's, and a team's editors MaxTeamGoals of a team's; the ledger keeps
// twice MaxGoals with the file's; and the goals count MaxGoalCriticals
// lists of severities as critical at most, the file's and the UI's
// together.
func (l *Ledger) PutGoal(ctx context.Context, g Goal, by string, isNew bool) error {
	g.ID, g.Declared = 0, false
	if err := CheckGoal(&g); err != nil {
		return err
	}
	for _, n := range []struct {
		key string
		v   *string
	}{{"at_least", &g.AtLeast}, {"at_most", &g.AtMost}, {"by", &g.By}} {
		w, err := goalNumberWritten(n.key, *n.v)
		if err != nil {
			return err
		}
		*n.v = w
	}
	if g.EveryTeam {
		g.TeamID = 0
	}
	if g.TeamID < 0 {
		return invalid("there is no team %d", g.TeamID)
	}
	now := time.Now()
	return l.write(ctx, func(t *txn) error {
		have, err := goals(t.ctx, t)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(have, func(h Goal) bool { return h.Name == g.Name })
		switch {
		case isNew && i >= 0:
			return invalid("there is a goal called %s already: a goal's name is unique, across everyone's and every team's", g.Name)
		case !isNew && i < 0:
			return ErrNotFound
		case !isNew && have[i].Declared:
			return ErrDeclared
		}
		if !isNew {
			if err := inScope(t, have[i].TeamID); err != nil {
				return err
			}
		}
		if err := inScope(t, g.TeamID); err != nil {
			return err
		}
		if g.TeamID > 0 {
			var ok bool
			if err := t.QueryRowContext(t.ctx, "SELECT EXISTS (SELECT 1 FROM teams WHERE id = ?)", g.TeamID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return invalid("there is no team %d", g.TeamID)
			}
		}
		// A goal moved to a team (its editors may move it to another they
		// edit) is one more of that team's: counted as one made is.
		moved := !isNew && !g.EveryTeam && (have[i].EveryTeam || have[i].TeamID != g.TeamID)
		if moved {
			if _, limited := scopeOf(t.ctx); limited {
				team := 0
				for _, h := range have {
					if !h.Declared && !h.EveryTeam && h.TeamID == g.TeamID {
						team++
					}
				}
				if team >= MaxTeamGoals {
					return invalid("a team's editors make %d of its goals at most; an admin can make more", MaxTeamGoals)
				}
			}
		}
		if isNew {
			var team, ui int
			for _, h := range have {
				if h.Declared {
					continue
				}
				ui++
				if h.TeamID == g.TeamID && !h.EveryTeam && !g.EveryTeam {
					team++
				}
			}
			if _, limited := scopeOf(t.ctx); limited {
				if team >= MaxTeamGoals {
					return invalid("a team's editors make %d of its goals at most; an admin can make more", MaxTeamGoals)
				}
				if ui >= MaxGoals-AdminGoals {
					return invalid("the last %d goals the UI keeps are for admins to make", AdminGoals)
				}
			}
			if ui >= MaxGoals {
				return invalid("the UI keeps %d goals at most", MaxGoals)
			}
			if len(have) >= allMost["goals"] {
				return full("goals", len(have))
			}
		}
		var all []Goal
		for j, h := range have {
			if j != i {
				all = append(all, h)
			}
		}
		if err := fifthList(CriticalLists(append(all, g), l.Critical())); err != nil {
			return err
		}
		critical, _ := json.Marshal(orNoStrings(g.Critical))
		if isNew {
			if _, err := t.ExecContext(t.ctx, `INSERT INTO goals (name, team_id, every_team, measure, at_least, at_most, no_worse_than, slack, critical, each, declared, updated, stones)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
				g.Name, g.TeamID, g.EveryTeam, g.Measure, g.AtLeast, g.AtMost, g.NoWorseThan, g.By, string(critical), g.Each, now.Unix(), g.Stones); err != nil {
				if unique(err) {
					return invalid("there is a goal called %s already: a goal's name is unique, across everyone's and every team's", g.Name)
				}
				return err
			}
			return change(t, by, GoalKeptWhat(g.Name), nil, g)
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE goals SET team_id = ?, every_team = ?, measure = ?, at_least = ?, at_most = ?, no_worse_than = ?, slack = ?,
			critical = ?, each = ?, updated = ?, stones = ? WHERE id = ?`,
			g.TeamID, g.EveryTeam, g.Measure, g.AtLeast, g.AtMost, g.NoWorseThan, g.By, string(critical), g.Each, now.Unix(), g.Stones, have[i].ID); err != nil {
			return err
		}
		return change(t, by, GoalKeptWhat(g.Name), have[i], g)
	})
}

// DeleteGoal deletes a goal made in the UI: a declared one is refused
// (ErrDeclared), and, in a write limited to some teams, one that isn't
// their team's. What was told of it, and the tasks made for it, stay by
// its name, as they do when the file takes a goal out.
func (l *Ledger) DeleteGoal(ctx context.Context, name, by string) error {
	return l.write(ctx, func(t *txn) error {
		g, err := goalByName(t.ctx, t, name)
		if err != nil {
			return err
		}
		if g.Declared {
			return ErrDeclared
		}
		if err := inScope(t, g.TeamID); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM goals WHERE id = ?", g.ID); err != nil {
			return err
		}
		return change(t, by, "goal "+name+goalDeletedNow, g, nil)
	})
}

// deleteTeamGoals deletes, in a write, the goals made in the UI for a
// team that is deleted: a goal of a team that isn't there is of no one,
// and its name would stay taken. Noted as the team's deletion.
func deleteTeamGoals(t *txn, id int64, team, by string) error {
	have, err := goals(t.ctx, t)
	if err != nil {
		return err
	}
	for _, g := range have {
		if g.TeamID != id || g.EveryTeam || g.Declared {
			continue
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM goals WHERE id = ?", g.ID); err != nil {
			return err
		}
		if err := change(t, by, "goal "+g.Name+" deleted, as team "+team+" was deleted", g, nil); err != nil {
			return err
		}
	}
	return nil
}
