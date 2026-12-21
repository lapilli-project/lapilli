package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// With rules found noisy by what was done about their firings, the digest's
// longer "for" keeps every useful firing: with Errors noisy and one of its
// firings, a short one, said by a person to have needed action, the 15m for
// that would drop all of them (and was suggested while the digest was given
// no firings) is not suggested.
func TestDigestSuggestsKeepingUsefulFirings(t *testing.T) {
	ctx := context.Background()
	suggested := func(useful bool) []verdict.Suggestion {
		s, _ := server(t, func(c *Config) {
			c.Backfill = 10 * 24 * time.Hour
			c.Impact = ""
			keepRecord(c)
			c.Options.NoisyBy = verdict.NoisyByUseful
		})
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		from := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
		if useful {
			// The runs have to have found the firings first.
			s.jobs(ctx, true)
			fs, err := s.l.Firings(ctx, ledger.FiringQuery{From: from, To: from.Add(7 * 24 * time.Hour)})
			if err != nil || len(fs) == 0 {
				t.Fatalf("firings: %d %v", len(fs), err)
			}
			yes := "yes"
			o, _ := s.options(ctx)
			if _, err := s.l.SetVerdict(ctx, ledger.FiringKey{ID: fs[0].ID, Series: fs[0].Series, Start: fs[0].Start}, ledger.VerdictChange{Action: &yes},
				ledger.VerdictBy{By: "ana", Admin: true, Now: time.Now()}, o); err != nil {
				t.Fatal(err)
			}
			// Worked out again with it.
			if err := s.l.SetMeta(ctx, "digest", "0"); err != nil {
				t.Fatal(err)
			}
			o, _ = s.options(ctx)
			if _, err := s.digest(ctx, o); err != nil {
				t.Fatal(err)
			}
		} else {
			s.jobs(ctx, true)
		}
		r, ok, err := s.l.ForPeriod(ctx, "suggestions", from)
		if err != nil || !ok {
			t.Fatalf("no suggestions kept: %v", err)
		}
		var sg []verdict.Suggestion
		if err := r.Decode(&sg); err != nil {
			t.Fatal(err)
		}
		return sg
	}
	if sg := suggested(false); len(sg) != 1 || sg[0].NewFor != 15*time.Minute {
		t.Fatalf("with none useful: %+v, want a for of 15m", sg)
	}
	if sg := suggested(true); len(sg) != 0 {
		t.Errorf("with a useful firing the 15m for drops: %+v", sg)
	}
}

// A change to one rule within the week leaves the others their suggestion:
// Errors is noisy all week, and only Slow's "for" changes on the 29th, so
// Errors is given its longer "for". When it is Errors that changes, it is
// given none, as the week had no one Errors to try a longer "for" on.
func TestDigestSuggestsForRulesThatStayedWhenAnotherChanged(t *testing.T) {
	ctx := context.Background()
	text := func(errorsFor, slowFor string) string {
		return "groups:\n  - name: shop\n    rules:\n" +
			"      - alert: Errors\n        expr: errors > 5\n        for: " + errorsFor + "\n        labels: {severity: page}\n" +
			"      - alert: Slow\n        expr: latency > 1\n        for: " + slowFor + "\n        labels: {severity: page}\n"
	}
	suggested := func(beforeErrors, beforeSlow, afterErrors, afterSlow string) []verdict.Suggestion {
		hist := t.TempDir()
		for name, body := range map[string]string{
			now.Add(-12 * 24 * time.Hour).Format(time.RFC3339): text(beforeErrors, beforeSlow),
			now.Add(-5 * 24 * time.Hour).Format(time.RFC3339):  text(afterErrors, afterSlow),
		} {
			if err := os.MkdirAll(filepath.Join(hist, name), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(hist, name, "shop.yaml"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s, rulesDir := server(t, func(c *Config) {
			c.Backfill = 10 * 24 * time.Hour
			c.Impact = ""
			c.RulesHistory = hist
			keepRecord(c)
			c.Options.NoisyBy = verdict.NoisyByUseful
		})
		if err := os.WriteFile(filepath.Join(rulesDir, "shop.yaml"), []byte(text(afterErrors, afterSlow)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := s.history(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.look(ctx, new(string)); err != nil {
			t.Fatal(err)
		}
		s.jobs(ctx, true)
		from := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
		if vs, err := s.l.Versions(ctx, from, from.Add(7*24*time.Hour), false); err != nil || len(vs) != 2 {
			t.Fatalf("the week had %d versions, want 2: %v", len(vs), err)
		}
		r, ok, err := s.l.ForPeriod(ctx, "suggestions", from)
		if err != nil || !ok {
			t.Fatalf("no suggestions kept: %v", err)
		}
		var sg []verdict.Suggestion
		if err := r.Decode(&sg); err != nil {
			t.Fatal(err)
		}
		return sg
	}
	if sg := suggested("2m", "5m", "2m", "10m"); len(sg) != 1 || sg[0].Rule != "Errors" || sg[0].NewFor != 15*time.Minute {
		t.Errorf("with Slow changed: %+v, want a for of 15m for Errors", sg)
	}
	if sg := suggested("1m", "5m", "2m", "5m"); len(sg) != 0 {
		t.Errorf("with Errors itself changed: %+v, want none", sg)
	}
}
