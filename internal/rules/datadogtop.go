package rules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// top() of a Datadog monitor's query, and its short names, such as top5_max()
// (docs/design/datadog.md, "The top groups").

var (
	monitorTop = regexp.MustCompile(`^(?:top|(top|bottom)(5|10|15|20)(?:_(mean|min|max|last|area|l2norm|norm))?)\(`)
	topArgs    = regexp.MustCompile(`^,[ \t\n]*([0-9]{1,4})[ \t\n]*,[ \t\n]*(?:'(mean|min|max|last|sum|area|l2norm)'|"(mean|min|max|last|sum|area|l2norm)")[ \t\n]*,[ \t\n]*(?:'(asc|desc)'|"(asc|desc)")[ \t\n]*\)`)
)

var (
	errTopCounts       = errors.New("its top is in arithmetic of counts or rates, and what a group that isn't among them has then isn't known")
	errTopDistribution = errors.New("a top beside the average of a distribution isn't replayed: an account ranked its groups by more than the window, by no rule that is known")
)

// topped reads a top(..., 5, 'mean', 'desc'), or a top5(...) and such.
func (p *mathParser) topped(depth int) error {
	name := monitorTop.FindStringSubmatch(p.rest)
	p.rest = p.rest[len(name[0]):]
	if err := p.sum(depth + 1); err != nil {
		return err
	}
	p.next()
	step := MathStep{Op: "top", How: name[3], Asc: name[1] == "bottom"}
	limit := name[2]
	if limit == "" {
		a := topArgs.FindStringSubmatch(p.rest)
		if a == nil {
			return errors.New("its top isn't of the form top(..., 5, 'mean', 'desc')")
		}
		p.rest = p.rest[len(a[0]):]
		limit, step.How, step.Asc = a[1], a[2]+a[3], a[4]+a[5] == "asc"
	} else {
		if !strings.HasPrefix(p.rest, ")") {
			return errNotPlain
		}
		p.rest = p.rest[1:]
	}
	switch step.How {
	case "":
		step.How = "mean"
	case "norm":
		step.How = "l2norm"
	}
	n, _ := strconv.Atoi(limit)
	if n == 0 {
		return errors.New("its top is of no groups")
	}
	step.N = float64(n)
	p.steps = append(p.steps, step)
	return nil
}

// Tops reports whether top() is in the query.
func (q MonitorQuery) Tops() bool { return tops(q.Math) }

func tops(steps []MathStep) bool {
	return slices.ContainsFunc(steps, func(s MathStep) bool { return s.Op == "top" })
}

// topped reports why arithmetic with a top() in it isn't replayed. An account
// ranked the groups by what is known here of a metric alone, and not of others
// (docs/design/datadog.md, "The top groups").
func (q *MonitorQuery) topped(of []Measured, steps []MathStep) error {
	if !tops(steps) {
		return nil
	}
	for i, s := range steps {
		if s.Op != "top" {
			continue
		}
		if steps[i-1].Op != "of" {
			return errors.New("its top is of more than one metric alone, and how Datadog ranks the groups then isn't known")
		}
		m := of[steps[i-1].Of]
		switch {
		case s.Ago != 0 && m.Ago != s.Ago:
			return errors.New("its top has a time shift in it and another around it, and how Datadog ranks the groups then isn't known")
		case m.Ago != 0 && m.Ago < time.Minute:
			return errors.New("its top is of a metric less than a minute before, and how Datadog ranks the groups then isn't known")
		case m.Ago != 0 && m.Roll != nil && (time.Minute%m.Roll.Every != 0 || m.Ago%m.Roll.Every != 0):
			return errors.New("its top is of a metric at another time with a .rollup() that doesn't divide a minute and the time shift, and how Datadog ranks the groups then isn't known")
		case m.Ago != 0 && q.Window > 30*time.Minute:
			return errors.New("its top is of a metric at another time, and how Datadog ranks the groups then is known over 30 minutes at most")
		case m.Fill != nil && m.Fill.How == "zero" && m.SpaceAgg != "avg":
			return errors.New("its top is of a metric with .fill(zero), and what its zeros rank a group by isn't known")
		}
	}
	switch {
	case len(steps) > 2 && slices.ContainsFunc(of, func(m Measured) bool { return m.Mod != "" }):
		return errTopCounts
	case q.Change != nil:
		return errors.New("a change of a top isn't replayed: which groups are among them at both times isn't known")
	case slices.ContainsFunc(of, func(m Measured) bool { return m.percentile() }):
		return errors.New("a top of percentiles isn't replayed")
	case slices.ContainsFunc(steps, func(s MathStep) bool { return s.Op == "zero" }):
		return errors.New("its top is beside a default_zero(), and which groups are there then isn't known")
	}
	for i, s := range steps {
		if s.Op == "top" && !topWindow(q.Window, s.How, of[steps[i-1].Of]) {
			return fmt.Errorf("a top by %s over this window isn't replayed: how Datadog ranks the groups is known over 1 to 12, 15 to 20 and 25 to 30 minutes, and over an hour by mean, with a .rollup() or of an .as_count()", s.How)
		}
	}
	return nil
}

// topWindow reports whether it is known what a top() ranks the groups by over a
// window.
func topWindow(window time.Duration, how string, m Measured) bool {
	whole := m.Roll != nil || m.Mod == "as_count" // at no interval of the window's
	switch {
	case window == time.Hour:
		return whole || how == "mean"
	case whole:
		return window <= 30*time.Minute
	}
	return window <= 30*time.Minute && topGrid(window) > 0
}

// topGrid is the interval a top() was seen to rank by over a window, 0 for one it
// wasn't.
func topGrid(window time.Duration) time.Duration {
	switch m := time.Minute; {
	case window <= 12*m, 15*m <= window && window <= 20*m:
		return pace(window)
	case 25*m <= window && window <= 4*time.Hour:
		return Finest
	}
	return 0
}

// TopGrid is the interval of the values a top() ranks a group by, of a metric
// with no .rollup(): those of the line between its points, at the interval a
// default_zero() has a value at. Over an hour an account had averages of 20
// seconds of it, which the values each 10 seconds have the same mean as.
func (q MonitorQuery) TopGrid() time.Duration {
	return max(topGrid(q.Window), Finest/10)
}
