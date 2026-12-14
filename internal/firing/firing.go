// Package firing is when alerts fired: recorded, or worked out by replaying
// a rule against history.
package firing

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"lapilli.dev/internal/prom"
)

// Firing is one alert, one label set, from when it fired until it resolved.
type Firing struct {
	Rule   string            `json:"rule"`
	Labels map[string]string `json:"labels,omitempty"`
	Start  time.Time         `json:"start"`
	// End is when it resolved; zero when it was still firing at the end of
	// the period.
	End time.Time `json:"end,omitzero"`
	// Held, when not zero, is from when, by the time of the history it
	// read, its condition held before it fired: its start, less its rule's
	// "for" and how late the rule's metrics arrive, as a report judged it
	// (verdict.Judge). Zero is its start. Read back with the rest, a
	// report's firings judged again say what the report said; one after
	// its start is not believed, and read as none.
	Held time.Time `json:"held_from,omitzero"`
}

// Active reports whether the firing was on at any time in [from, to]. Its
// End is the first time it was off: one that ended at from was off all
// through [from, to].
func (f Firing) Active(from, to time.Time) bool {
	return !f.Start.After(to) && (f.End.IsZero() || f.End.After(from))
}

// ReadJSONL reads one firing per line, as written by other tools or by
// "lapilli replay --json".
func ReadJSONL(r io.Reader) ([]Firing, error) {
	var out []Firing
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var f Firing
		if err := json.Unmarshal(line, &f); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if f.Rule == "" || f.Start.IsZero() {
			return nil, fmt.Errorf("line %d: a firing needs rule and start", n)
		}
		if f.Held.After(f.Start) {
			f.Held = time.Time{} // a condition holds before it fires: not believed
		}
		out = append(out, f)
	}
	return out, sc.Err()
}

// FromSeries works out when a rule fired from the history of its
// expression, sampled every step: a label set is pending from its first
// sample, fires at fireAt(that time) if it is still there, and resolves at
// the first step it is missing; or, once firing, keep after that, as
// Prometheus's keep_firing_for does, unless it is back by then. Firings
// still on at end have no End.
func FromSeries(rule string, ruleLabels map[string]string, series []prom.Series, step time.Duration, fireAt func(pending time.Time) time.Time, keep time.Duration, end time.Time) []Firing {
	var out []Firing
	gap := step + step/2 // allow for evaluation jitter
	keep = (keep + step - 1) / step * step
	for _, s := range series {
		l := maps.Clone(s.Labels)
		delete(l, "__name__")
		maps.Copy(l, ruleLabels)
		if len(s.Samples) == 0 {
			continue
		}
		runStart, last := s.Samples[0].T, s.Samples[0].T
		// fires is the first evaluation, from the run's first, at or after
		// the time the alert may fire: a "for" of 90s over evaluations a
		// minute apart fires at the third, two minutes on.
		fires := func() time.Time {
			t := fireAt(runStart)
			if d := t.Sub(runStart); d > 0 {
				if r := d % step; r > 0 {
					t = t.Add(step - r)
				}
			}
			return t
		}
		// resolves is when the alert, last seen at last, resolves.
		resolves := func() time.Time {
			if keep > 0 && !last.Before(fires()) {
				return last.Add(step + keep)
			}
			return last.Add(step)
		}
		flush := func(resolved time.Time) {
			fire := fires()
			if last.Before(fire) {
				return // pending, never fired
			}
			f := Firing{Rule: rule, Labels: l, Start: fire}
			if !resolved.IsZero() {
				f.End = resolved
			}
			out = append(out, f)
		}
		for _, smp := range s.Samples[1:] {
			if r := resolves(); smp.T.Sub(last) > gap && smp.T.After(r) {
				flush(r)
				runStart = smp.T
			}
			last = smp.T
		}
		if r := resolves(); end.Sub(last) > gap && !end.Before(r) {
			flush(r)
		} else {
			flush(time.Time{})
		}
	}
	Sort(out)
	return out
}

// After is series without what held from start: what held at start may
// have held from before it, and fired before, so when it fired isn't known.
// What follows within keep goes with it, as a firing kept on through a dip
// does. step is how often the series were evaluated.
func After(series []prom.Series, start time.Time, step, keep time.Duration) []prom.Series {
	keep = (keep + step - 1) / step * step
	bridge := max(step+step/2, step+keep)
	var out []prom.Series
	for _, s := range series {
		smp := s.Samples
		if len(smp) > 0 && smp[0].T.Before(start.Add(step)) {
			i := 0
			for i+1 < len(smp) && smp[i+1].T.Sub(smp[i].T) <= bridge {
				i++
			}
			smp = smp[i+1:]
		}
		if len(smp) > 0 {
			out = append(out, prom.Series{Labels: s.Labels, Samples: smp})
		}
	}
	return out
}

// For is how a rule with a "for" fires: once a label set has been pending
// that long.
func For(d time.Duration) func(time.Time) time.Time {
	return func(pending time.Time) time.Time { return pending.Add(d) }
}

// FromAlerts reads the ALERTS series Prometheus keeps for its own rules.
// Those samples only exist while an alert fires, so "for" has already been
// applied. Grafana's GRAFANA_ALERTS has one series while an alert is
// alerting and another while it is recovering (keep_firing_for): to its
// notifications they are one alert, firing until it resolves, and so they
// are one firing here. Its NoData and Error states are alerts of their own.
func FromAlerts(series []prom.Series, step time.Duration, end time.Time) []Firing {
	type one struct {
		name   string
		labels map[string]string
	}
	byKey := map[string]*one{}
	samples := map[string][]prom.Sample{}
	for _, s := range series {
		l := maps.Clone(s.Labels)
		name := l["alertname"]
		delete(l, "alertname")
		delete(l, "alertstate")
		if st := l["grafana_alertstate"]; st == "alerting" || st == "recovering" {
			delete(l, "grafana_alertstate")
		}
		k := name + "\x00" + labelKey(l)
		if byKey[k] == nil {
			byKey[k] = &one{name, l}
		}
		samples[k] = append(samples[k], s.Samples...)
	}
	byRule := map[string][]prom.Series{}
	for k, o := range byKey {
		smp := samples[k]
		sort.SliceStable(smp, func(i, j int) bool { return smp[i].T.Before(smp[j].T) })
		byRule[o.name] = append(byRule[o.name], prom.Series{Labels: o.labels, Samples: smp})
	}
	var out []Firing
	for name, ss := range byRule {
		out = append(out, FromSeries(name, nil, ss, step, For(0), 0, end)...)
	}
	Sort(out)
	return out
}

// labelKey writes a label set as one string, equal for equal sets.
func labelKey(l map[string]string) string {
	ks := slices.Sorted(maps.Keys(l))
	var b strings.Builder
	for _, k := range ks {
		b.WriteString(k + "=" + l[k] + "\x00")
	}
	return b.String()
}

// Sort orders firings by start, then rule.
func Sort(fs []Firing) {
	sort.SliceStable(fs, func(i, j int) bool {
		if !fs[i].Start.Equal(fs[j].Start) {
			return fs[i].Start.Before(fs[j].Start)
		}
		return fs[i].Rule < fs[j].Rule
	})
}
