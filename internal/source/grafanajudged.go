package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// What a Grafana's own alert state history says its rules fired, for the
// rules Lapilli can't replay (rules.Rule.FromHistory,
// docs/design/grafanajudged.md): read as --check-replay reads it, within
// the same bounds, and each firing given the name its rule is judged
// under.

// JudgedLead is how long before a period the history is read from, as
// Grafana keeps changes of state, not states: an alert on since before
// the period, which changed state within a day of its start, is seen with
// its start.
const JudgedLead = 24 * time.Hour

// FromHistory is what the history says the rules judged by it fired.
type FromHistory struct {
	// Firings are the rules' firings over what was read, each under the
	// name its rule is judged under: one on since before it starting at
	// its start, as firing.FromTransitions has it.
	Firings []firing.Firing
	// Unsure are the rules, by name, the history judges none of over
	// what was read: it passed over changes of them, or doesn't tell their
	// alerts apart, or Grafana lists them no more as they were read
	// (ruleIDs), which are Unlisted too. Shared are those whose alert name,
	// as the history names it, another of Grafana's rules has too, where it
	// doesn't say which of them fired.
	Unsure, Unlisted, Shared []string
	// Over are the rules, by name, the history is read of alone, because
	// the read of every rule's changes was past the reader's bounds, whose
	// own read was past its share of them or a bound: judged by none of
	// it, as the others are (Judge). Sorted.
	Over []string
	// Failed are those of Over whose read alone failed with an answer
	// worth asking again (no answer, HTTP 5xx), not one past a bound;
	// FailedWhy is the first such error.
	Failed    []string
	FailedWhy string
	// Passed is how many changes the read passed over, past what is read
	// of one (HistoryRead.Passed).
	Passed int
}

// historyName is the name the history kept where gives a rule's alerts:
// an annotation's tags as AnnotationName writes its alert name, Loki's as
// it is.
func historyName(where string, r rules.Rule) string {
	if where == HistoryAnnotations {
		return AnnotationName(r.AlertName())
	}
	return r.AlertName()
}

// sharedNames are those of rs, each by the name it is judged under, whose
// alert name, as the history kept where names it, another of Grafana's
// rules among all has too, of another uid (rs alone, when all is nil).
func sharedNames(where string, rs, all []rules.Rule) map[string]bool {
	of := all
	if len(of) == 0 {
		of = rs
	}
	uids := map[string]map[string]bool{}
	for _, r := range of {
		if r.UID == "" {
			continue
		}
		n := historyName(where, r)
		if uids[n] == nil {
			uids[n] = map[string]bool{}
		}
		uids[n][r.UID] = true
	}
	twice := map[string]bool{}
	for _, r := range rs {
		if len(uids[historyName(where, r)]) > 1 {
			twice[r.Name] = true
		}
	}
	return twice
}

// Judge reads the history kept where over [from, to] and gives the firings
// of rs, the rules to judge by it, each under its Name. A change is taken
// for a rule of rs only where the history says it is that rule's: kept in
// Loki, by the rule's uid each change carries; in annotations, by the
// rule's uid each carries (alertUID, Grafana 13.4 and later) or its id in
// Grafana's database (alertId, before, and rows of 13.4 not yet given a
// uid), as Grafana lists the rule of its uid now (ruleIDs). A change of another rule of the name
// is passed over: its rule isn't the one judged, and the name isn't
// shared. A rule Grafana lists no more, or under another title, is unsure:
// what it fired under its title now isn't read. So is a rule a change of
// which the read passed over, by the rule the change says (HistoryRead),
// and each rule of the name where it says none: one of another rule of
// the name, passed over, leaves it be.
//
// Where the history doesn't say which rule a change of a rule's name is of
// (with no uid or id), the rule is judged by its name, as the history
// names it; and one whose name another rule has, among all, every rule
// read from the Grafana now, before any --rule (rs alone, when all is
// nil), and ever, every rule of a version in effect across the read, is
// neither's; and a change of the name passed over, whichever rule it says,
// leaves each rule of the name unsure. A name the read holds no change of
// is its rule's, which fired nothing of it, whoever else has it. A read
// past its bounds fails, as ErrTooManyChanges, and one whose answers can't
// be used, as ErrUnusable: none of rs is judged then.
//
// The whole of a Judge, the full read and each read alone after it, is held
// to one read's totals of requests and bytes, so that one past its bounds
// doesn't double what is asked (and the time a day takes); Grafana's list of
// its rules is asked within all of them, once.
//
// A read past the bounds of the reader, which takes every Grafana rule's
// changes, the many rules Lapilli replays among them, is read again for
// each rule of rs alone (judgeApart): see there.
func (g GrafanaHistory) Judge(ctx context.Context, where string, rs, all, ever []rules.Rule, from, to time.Time) (FromHistory, error) {
	if g.IDs == nil {
		g.IDs = &RuleIDs{}
	}
	ts, read, err := g.read(ctx, where, from, to, true)
	if errors.Is(err, ErrTooManyChanges) {
		return g.judgeApart(ctx, where, rs, all, ever, from, to, read)
	}
	if err != nil {
		return FromHistory{}, err
	}
	return g.judgeRead(ctx, where, rs, all, ever, ts, read, from)
}

// judgeApart judges each rule of rs by a read of its own changes alone
// over [from, to], where the read of every rule's changes was past the
// bounds: one noisy rule anywhere, one Lapilli judges by nothing among
// them, would leave every rule of rs unjudged. The changes are asked for
// by the rule: in annotations by its uid (alertUID) and its id in Grafana's
// database where it has one (alertId, from ruleIDs, asked first within the
// whole of the reader's bounds, once), in Loki by its uid (ruleUID); a rule
// with none is unsure, and in annotations unlisted too, as Judge says.
// Grafana 13.3.1 takes alertId at pkg/api/annotations.go:43 (alertUID, line
// 44, is what it prefers) and applies it as `a.alert_id = ?` in
// pkg/services/annotations/annotationsimpl/xorm_store.go:362-366; Grafana
// 13.4.0 no longer reads alertId (its annotations.go takes alertUID only,
// a bad one HTTP 400) and filters `a.alert_uid = ?` in the same file, so
// both are asked, each Grafana taking its own. Loki: Grafana takes
// ruleUID at pkg/services/ngalert/api/api_ruler_history.go:52, passes it on
// at :91, and Loki's historian puts it in its query at
// pkg/services/ngalert/state/historian/loki.go:489-505. Each read is held to
// the reader's bounds of changes, alerts, labels, changes told apart and an
// answer's size, and its requests and bytes to an equal share of those of
// the reader, no less than one page of each span of the period, and no more
// than is left of the reader's totals after the reads before it and the
// list of ids (asked and used): a rule reached with too little left is Over
// without being read, as one whose read is past a bound is, left out
// alone, and the others are judged, each as Judge judges a rule (judgeRead, rs the rule alone). None
// is judged where all are Over, which is a result, not an error. Any other
// error is the read's.
//
// The reads are held together to the reader's totals, the full read's
// among them: requests and bytes are what the full read left (a Judge asks
// no more than one read does, not twice), and the changes, alerts and
// labels kept are one read's (MaxChanges, historyAlerts, historyLabels)
// across the reads of the rules, a rule whose read would pass them being
// Over. A read alone that fails with an answer worth asking again (Grafana
// fails one by ruleUID with HTTP 500 for a rule it doesn't find where the
// token can't read every rule) leaves that rule Over, in Failed; where
// every read failed, the error is the read's.
//
// Two answers differ from the full read's. A Loki line of a rule's title
// with no ruleUID is taken for the rule's by the full read, unless the title
// is shared, and a rule read alone doesn't see it (Grafana 13.3.1 always
// writes ruleUID: StateTransitionToLokiEntry, loki.go:367), which is the
// cost of reading alone, done only where the full read is past its bounds.
// And a rule Grafana's list doesn't name is unsure and unlisted even where
// it has no change, where the full read judges it quiet: the safer answer.
func (g GrafanaHistory) judgeApart(ctx context.Context, where string, rs, all, ever []rules.Rule, from, to time.Time, full HistoryRead) (FromHistory, error) {
	var out FromHistory
	unsure, unlisted, shared, over := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	var ids map[string]int64
	// asked and used are the requests and bytes of answers the reads take
	// together, the list of the rules' ids among them: never past the
	// reader's totals.
	asked, used := full.asked, full.read
	// kept, and the alerts and labels they take, are what the reads keep
	// together.
	var kept, alerts int
	var labels int64
	var firstErr error
	failed := map[string]bool{}
	if where == HistoryAnnotations {
		// The ids once, for every read: asked within the whole of the
		// reader's bounds, and counted if asked here.
		listed := g.IDs.ids != nil
		var err error
		if ids, err = g.ruleIDs(ctx, rs, HistoryRead{}); err != nil {
			return FromHistory{}, err
		}
		if !listed {
			asked, used = asked+1, used+g.IDs.bytes
		}
	}
	type one struct {
		r      rules.Rule
		filter url.Values
	}
	var reads []one
	for _, r := range rs {
		switch {
		case where == HistoryLoki && r.UID == "":
			unsure[r.Name] = true
		case where == HistoryLoki:
			reads = append(reads, one{r, url.Values{"ruleUID": {r.UID}}})
		case ids[r.UID] == 0:
			unsure[r.Name], unlisted[r.Name] = true, true
		default:
			// Grafana 13.4 filters by alertUID alone, and ignores alertId;
			// before, alertId wins where it is not zero, else alertUID.
			q := url.Values{"alertUID": {r.UID}}
			if id := ids[r.UID]; id != 0 {
				q.Set("alertId", strconv.FormatInt(id, 10))
			}
			reads = append(reads, one{r, q})
		}
	}
	spans := 0
	for a := from; a.Before(to) || a.Equal(from); a = a.Add(historySpan) {
		spans++
		if !a.Add(historySpan).Before(to) {
			break
		}
	}
	// Each rule's share, which no more than what is left of the totals is
	// taken from. A rule reached with less left than a page of each span, or
	// no bytes, is Over without being read.
	shareReqs, shareBytes := max(historyRequests/max(len(reads), 1), spans), max(historyBytes/int64(max(len(reads), 1)), historyBody)
	for _, x := range reads {
		leftReqs, leftBytes := historyRequests-asked, historyBytes-used
		if leftReqs < spans || leftBytes <= 0 {
			over[x.r.Name] = true
			continue
		}
		left := func(most, have int) int { return max(most-have, -1) }
		scope := historyScope{query: x.filter, requests: min(shareReqs, leftReqs), bytes: min(shareBytes, leftBytes),
			changes: left(MaxChanges, kept), alerts: left(historyAlerts, alerts), labels: max(historyLabels-labels, -1)}
		ts, read, err := g.readScoped(ctx, where, from, to, true, scope)
		asked, used = asked+read.asked, used+read.read
		var j FromHistory
		if err == nil {
			j, err = g.judgeRead(ctx, where, []rules.Rule{x.r}, all, ever, ts, read, from)
		}
		switch {
		case errors.Is(err, ErrTooManyChanges):
			over[x.r.Name] = true
			continue
		case errors.Is(err, ErrUnusable) && badRequest(err) && ctx.Err() == nil:
			// Grafana 13.4 answers HTTP 400 for an alertUID that fails its
			// own check of a name: this rule's read alone is what failed.
			over[x.r.Name], failed[x.r.Name] = true, true
			if firstErr == nil {
				firstErr = err
			}
			continue
		case errors.Is(err, ErrUnusable) || ctx.Err() != nil:
			return FromHistory{}, err
		case err != nil:
			// An answer worth asking again (Grafana 13.3.1 fails a read by
			// ruleUID with HTTP 500 for a rule it doesn't find where the
			// token can't read every rule, loki.go:582-636): the rule alone
			// is Over. Only where every read failed is it the read's error,
			// as a Grafana that is down is.
			over[x.r.Name], failed[x.r.Name] = true, true
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		kept, alerts, labels = kept+read.changes, alerts+read.alerts, labels+read.labels
		out.Passed += j.Passed
		out.Firings = append(out.Firings, j.Firings...)
		for _, n := range j.Unsure {
			unsure[n] = true
		}
		for _, n := range j.Unlisted {
			unlisted[n] = true
		}
		for _, n := range j.Shared {
			shared[n] = true
		}
	}
	if len(failed) > 0 && len(failed) == len(reads) {
		return FromHistory{}, firstErr
	}
	if firstErr != nil {
		out.FailedWhy = firstErr.Error()
	}
	out.Failed = slices.Sorted(maps.Keys(failed))
	firing.Sort(out.Firings)
	out.Unsure, out.Unlisted, out.Shared, out.Over = slices.Sorted(maps.Keys(unsure)), slices.Sorted(maps.Keys(unlisted)),
		slices.Sorted(maps.Keys(shared)), slices.Sorted(maps.Keys(over))
	return out, nil
}

// judgeRead is Judge over the changes ts, which the read that gave read
// kept of [from, to].
func (g GrafanaHistory) judgeRead(ctx context.Context, where string, rs, all, ever []rules.Rule, ts []firing.Transition, read HistoryRead, from time.Time) (FromHistory, error) {
	var err error
	j := FromHistory{Passed: read.Passed}
	byName := map[string][]rules.Rule{}
	unsure, unlisted := map[string]bool{}, map[string]bool{}
	for _, r := range rs {
		if read.UnsureMore {
			unsure[r.Name] = true
			continue
		}
		n := historyName(where, r)
		byName[n] = append(byName[n], r)
	}
	// The changes of each name, and whether each says which rule it is of.
	of := map[string][]int{}
	for i, t := range ts {
		if _, ok := byName[t.Rule]; ok {
			of[t.Rule] = append(of[t.Rule], i)
		}
	}
	says := func(t firing.Transition) bool {
		if where == HistoryLoki {
			return t.Of.UID != ""
		}
		return t.Of.ID != 0 || t.Of.UID != ""
	}
	// The rules the changes passed over that say theirs are of, by the name
	// the changes give them.
	passed := map[string][]firing.RuleOf{}
	for _, x := range read.unsureOf {
		passed[x.name] = append(passed[x.name], x.of)
	}
	everShared := sharedNames(where, rs, slices.Concat(all, ever))
	shared := map[string]bool{}
	whose := make([]string, len(ts)) // the name of the rule judged each change is of
	// The ids of the rules judged, read once, when a rule needs its own.
	var ids map[string]int64
	for _, n := range slices.Sorted(maps.Keys(byName)) {
		if len(of[n]) == 0 && len(passed[n]) == 0 {
			continue // no change of it: nothing to say whose
		}
		told := !slices.ContainsFunc(of[n], func(i int) bool { return !says(ts[i]) })
		for _, r := range byName[n] {
			// The rule as the changes say it: whether a change is of it.
			its := firing.RuleOf{}
			matches := func(o firing.RuleOf) bool { return o == its }
			switch {
			case !told && everShared[r.Name]:
				shared[r.Name] = true
				continue
			case !told:
				// Every change of the name is taken for it: one passed over,
				// whatever rule it says, leaves it unsure.
				if len(passed[n]) > 0 {
					unsure[r.Name] = true
				}
			case where == HistoryLoki:
				its = firing.RuleOf{UID: r.UID}
			default:
				// An annotation is of the rule by its uid (Grafana 13.4 and
				// later, beside its id) or its id (before, and old rows of
				// 13.4). Grafana's
				// list is read for either: it is what says the rule is
				// still listed under the title it is judged by.
				if ids == nil {
					if ids, err = g.ruleIDs(ctx, rs, HistoryRead{}); err != nil {
						return FromHistory{}, err
					}
				}
				id := ids[r.UID]
				if id == 0 {
					unsure[r.Name], unlisted[r.Name] = true, true
					continue
				}
				matches = func(o firing.RuleOf) bool {
					return o.UID != "" && o.UID == r.UID || o.ID != 0 && o.ID == id
				}
			}
			mine := func(firing.RuleOf) bool { return true }
			if told {
				// It is judged by its own changes alone, and left unsure by
				// those of them passed over alone.
				if slices.ContainsFunc(passed[n], matches) {
					unsure[r.Name] = true
				}
				mine = matches
			}
			for _, i := range of[n] {
				if whose[i] == "" && mine(ts[i].Of) {
					whose[i] = r.Name
				}
			}
		}
	}
	var keep []firing.Transition
	for i, t := range ts {
		if whose[i] != "" {
			t.Rule = whose[i]
			if where == HistoryAnnotations {
				// One alert's changes say their rule by an id (older rows)
				// or a uid beside it (Grafana 13.4's): its key is of its name, now
				// one rule's, and its labels (length-prefixed, as the
				// reader keeps an alert), not of what the change says.
				t.Key = annotationAlertKey(t.Rule, t.Labels)
			}
			keep = append(keep, t)
		}
	}
	// A name passed over changes of that say no rule: each rule of it is
	// unsure, as any may be the one they are of.
	for _, n := range read.Unsure {
		for _, r := range byName[n] {
			if !shared[r.Name] {
				unsure[r.Name] = true
			}
		}
	}
	fs, odd := firing.FromTransitions(keep, from)
	for _, n := range odd {
		unsure[n] = true
	}
	for _, f := range fs {
		if !unsure[f.Rule] && !shared[f.Rule] {
			j.Firings = append(j.Firings, f)
		}
	}
	j.Unsure, j.Unlisted, j.Shared = slices.Sorted(maps.Keys(unsure)), slices.Sorted(maps.Keys(unlisted)), slices.Sorted(maps.Keys(shared))
	return j, nil
}

// RuleIDs keeps the ids Grafana's list of its rules gives the rules
// judged (GrafanaHistory.ruleIDs), so that the reads sharing it, of the
// same rules, list them once: the reads of a day. One read at a time.
type RuleIDs struct {
	ids map[string]int64
	// bytes is the size of the answer that gave ids, when this list asked.
	bytes int64
}

// ruleIDs are the ids in Grafana's database of the rules of rs, by uid, as
// Grafana's provisioning API lists its rules now
// (/api/v1/provisioning/alert-rules): what an annotation names its rule
// by (alertId). Grafana asks of a token the same to list them as to
// export them, which Lapilli reads its rules from, and the export holds no
// id. A rule it doesn't list, lists twice, lists with an id it lists
// another rule with too, or lists under another title than rs has
// (renamed since they were read) has none. A list past ListLimit or
// MaxRules can't be used. It is asked within what read, the read
// before it, leaves of the reader's bounds of requests and bytes, and past
// them fails as ErrTooManyChanges; with g.IDs, once. Judge asks it with none
// taken, so that it is asked once, whichever read needs it: a Judge asks one
// request and ListLimit bytes more than one read does.
func (g GrafanaHistory) ruleIDs(ctx context.Context, rs []rules.Rule, read HistoryRead) (map[string]int64, error) {
	if g.IDs != nil && g.IDs.ids != nil {
		return g.IDs.ids, nil
	}
	const what = "Grafana's alert rules"
	tooMuch := fmt.Errorf("%s, listed beside its state history: %w (more than %d requests, or %d MiB of answers)", what, ErrTooManyChanges,
		historyRequests, historyBytes>>20)
	limit := min(int64(ListLimit), historyBytes-read.read)
	if read.asked >= historyRequests || limit <= 0 {
		return nil, tooMuch
	}
	body, err := g.client().Get(ctx, "/api/v1/provisioning/alert-rules", limit)
	if errors.Is(err, prom.ErrTooLarge) && limit < ListLimit {
		return nil, tooMuch
	}
	if err != nil {
		return nil, unusable(what, err)
	}
	title := make(map[string]string, len(rs))
	for _, r := range rs {
		if r.UID != "" {
			title[r.UID] = r.AlertName()
		}
	}
	type listed struct {
		id    int64
		title string
		n     int
	}
	got := map[string]*listed{}
	listedIDs := map[int64]int{} // how many rules each id is listed with
	d := json.NewDecoder(bytes.NewReader(body))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return nil, fmt.Errorf("%w: reading %s: not a list of rules", ErrUnusable, what)
	}
	for n := 0; d.More(); n++ {
		if n >= MaxRules {
			return nil, fmt.Errorf("%w: reading %s: more than %d rules", ErrUnusable, what, MaxRules)
		}
		var x struct {
			ID    int64  `json:"id"`
			UID   string `json:"uid"`
			Title string `json:"title"`
		}
		if err := d.Decode(&x); err != nil {
			return nil, fmt.Errorf("%w: reading %s: %v", ErrUnusable, what, err)
		}
		listedIDs[x.ID]++
		if _, ok := title[x.UID]; !ok {
			continue
		}
		l := got[x.UID]
		if l == nil {
			l = &listed{}
			got[x.UID] = l
		}
		l.id, l.title, l.n = x.ID, x.Title, l.n+1
	}
	ids := make(map[string]int64, len(got))
	for uid, l := range got {
		if l.n == 1 && l.id > 0 && listedIDs[l.id] == 1 && l.title == title[uid] {
			ids[uid] = l.id
		}
	}
	if g.IDs != nil {
		g.IDs.ids, g.IDs.bytes = ids, int64(len(body))
	}
	return ids, nil
}

// badRequest reports whether err is Grafana's HTTP 400.
func badRequest(err error) bool {
	var ae *prom.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusBadRequest
}

// annotationAlertKey tells an alert of the rule judged under name apart
// from the rule's others by the name it is judged under and its labels,
// each length-prefixed so no two sets of labels read alike, however long a
// name: not by the id or uid its changes say, which differ for one alert
// between the rows of Grafana before 13.4 and its own.
func annotationAlertKey(name string, labels map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s", len(name), name)
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		fmt.Fprintf(h, "\x00%d:%s=%d:%s", len(k), k, len(labels[k]), labels[k])
	}
	return string(h.Sum(nil)[:16])
}
