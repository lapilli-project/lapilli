package serve

import (
	"regexp"
	"slices"
	"strings"
)

// Why a Datadog monitor isn't replayed (docs/design/datadog.md), as its
// reader and its replay word it in English, said in the reader's language,
// as New Relic's reasons are (newrelictext.go).

// What a page says of a change proposed to a Datadog monitor.
const notYetDatadogChange = "Not yet for Datadog's monitors: a change to one is made in Datadog, and its backtest isn't run."

// datadogMonitorReasons are every reason internal/rules gives a monitor. A
// rule may have several, joined with "; ".
var datadogMonitorReasons = []string{
	"it is built of monitors that aren't among those read",
	"it is built of monitor %s, which isn't among those read",
	"it is built of monitor %s, which is read twice and not alike",
	"it is built of monitor %s, a composite too, which Datadog doesn't take",
	"it is built of monitor %s, which isn't replayed",
	"its query isn't of monitors' IDs with &&, ||, ! and parentheses",
	"it is built of more than %s monitors",
	"its query is too long",
	"its query is nested too deep",
	"a composite's timeout_h isn't replayed",
	"Datadog matches none of its groups, and it never alerts: monitor %s, which has no groups, has to come before monitor %s in its query",
	"monitor %s is grouped by more keys than monitor %s, which comes before it in its query, and which of its groups Datadog goes by isn't known",
	"an SLO alert is built on an SLO's budget, not on metric history",
	"it queries another of Datadog's products, not metric history",
	"it is a draft, which doesn't notify",
	"Terraform's plan doesn't know its %s until it is applied",
	"Terraform's JSON doesn't give require_full_window, whose default differs between the API (false) and the provider (true)",
	"its %s threshold isn't a number",
	"it has no critical threshold",
	"its critical threshold %s isn't the query's %s, and Datadog doesn't document which wins",
	"a threshold computed by a query (%s) isn't replayed",
	"Datadog documents no recovery threshold for %s",
	"a formula query (variables) isn't replayed",
	"scheduling_options.%s isn't replayed: it evaluates on a calendar",
	"notify_by has a key that isn't one the query is grouped by",
	"notify_by with %s isn't replayed: the value that stands for several groups isn't known",
	"its on_missing_data isn't one Lapilli knows",
	"its multi field disagrees with its query",
	"Datadog doesn't document the buckets of a full window written in weeks",
	"its %s isn't a number from 0 to %s",
	"its query is over %s bytes",
	"its query has characters that don't show",
	"its query isn't of the plain form time_aggr(last_N):space_aggr:metric{tags} [by {keys}] operator number, with .as_count(), .as_rate(), .rollup() or .fill() or none, or arithmetic, default_zero(), top() or a time shift such as week_before() of such metrics, or change() or pct_change() of one of these, which is all that is replayed",
	"its time aggregation %s isn't one that is replayed (avg, sum, min, max, percentile)",
	"its window %s isn't last_Nm, last_Nh, last_1d or last_1w",
	"its window %s is past what Datadog documents (last_1%s to last_%s%s)",
	"its query is of numbers alone",
	"the number %s in its query isn't one",
	"its arithmetic is of more than %s metrics",
	"its arithmetic is nested too deep",
	"its metrics are grouped by keys (%s) that aren't among one another's",
	"its query is grouped by more than %s keys",
	"its threshold %s isn't a number",
	"%s is Datadog's own model, which isn't replayed",
	"it compares with %s, which isn't minutes, hours, days or weeks before (as last_5m or 1h_ago)",
	"it compares with %s, past the month Datadog documents",
	"its timeshift isn't of the form timeshift(..., -3600), in seconds",
	"its timeshift reads what comes after",
	"its timeshift of %s seconds isn't a whole number of 10 seconds",
	`its calendar_shift isn't of the form calendar_shift(..., "-7d", "UTC")`,
	"its calendar_shift is of months, whose length isn't known: write it in days or weeks",
	"it reads what was more than 31 days before",
	"percentile() with %s isn't replayed: whether a percentile is over a threshold is known, and not what it is",
	"percentile() is of a percentile, such as p95:, alone",
	"a percentile with .as_count(), .as_rate() or .fill() isn't replayed",
	"a default_zero() of a distribution, but for its .as_count(), isn't replayed: an account had its groups at 0 at times no rule is known for",
	"a percentile with a .rollup() of more than a minute isn't replayed: what it is of the interval that isn't over isn't known",
	"the %s of a percentile over more than 10 minutes isn't replayed: it goes by the interval Datadog picks for its points, which isn't known. percentile(last_...) is, and is of the window's own values",
	"percentile() is replayed of one metric against a number, with no arithmetic, change or time shift: whether a percentile is over a threshold is known, and not what it is",
	"percentile() over a day or more isn't replayed",
	"a percentile of a metric that isn't a distribution isn't replayed",
	"a count of values, count: or count(v: …):, of a metric that isn't a distribution isn't replayed",
	"a distribution over this window isn't replayed without .as_count() or a .rollup(): it goes by the interval Datadog picks for its points, which isn't known",
	"a top beside a count(v: …): without .as_count() isn't replayed: an account ranked its groups by no rule that is known",
	"a distribution over this window beside a metric that isn't one, or with a .rollup() of its own, isn't replayed without .as_count(): Datadog reads it at an interval of its own, and what the other comes to at each isn't known",
	"a distribution over this window compared with a time that isn't a whole number of its points before isn't replayed: Datadog reads it at an interval of its own, and what it is compared with then isn't known",
	"what a percentile() came to isn't known, only whether it was over a threshold",
	"its top isn't of the form top(..., 5, 'mean', 'desc')",
	"its top is of no groups",
	"its top is of more than one metric alone, and how Datadog ranks the groups then isn't known",
	"its top has a time shift in it and another around it, and how Datadog ranks the groups then isn't known",
	"its top is of a metric less than a minute before, and how Datadog ranks the groups then isn't known",
	"its top is of a metric at another time with a .rollup() that doesn't divide a minute and the time shift, and how Datadog ranks the groups then isn't known",
	"its top is of a metric at another time, and how Datadog ranks the groups then is known over 30 minutes at most",
	"its top is in arithmetic of counts or rates, and what a group that isn't among them has then isn't known",
	"its top is of a metric with .fill(zero), and what its zeros rank a group by isn't known",
	"a change of a top isn't replayed: which groups are among them at both times isn't known",
	"a top of percentiles isn't replayed",
	"its top is beside a default_zero(), and which groups are there then isn't known",
	"a top by %s over this window isn't replayed: how Datadog ranks the groups is known over 1 to 12, 15 to 20 and 25 to 30 minutes, and over an hour by mean, with a .rollup() or of an .as_count()",
	"a top beside the average of a distribution isn't replayed: an account ranked its groups by more than the window, by no rule that is known",
	"its rollup isn't of the form .rollup(avg, 60), with avg, sum, min, max or count and an interval in seconds",
	"its rollup's interval of %s seconds isn't a whole number of 10 seconds, up to a day",
	"its rollup names no interval, and the one Datadog picks for this window isn't known: write it, as in .rollup(avg, 60)",
	"its fill isn't of the form .fill(last, 60), with zero, null, last or linear and a limit in seconds",
	"its fill's limit of %s seconds is past the 600 Datadog documents",
	"its default_zero() is beside both a metric with .as_count() and one without",
	"its default_zero() is of a rollup compared with a time that isn't a whole number of its intervals before",
	"its default_zero() has a value at every interval Datadog picks for the window, and what it comes to goes by that of this one, which isn't known",
	"Datadog takes as_count with the time aggregation sum alone",
	"the function %s isn't replayed",
	"its scope is over %s bytes",
	"its scope has braces or characters that don't show",
	"its scope's parentheses aren't balanced",
}

// The reasons of a replay that hold another one.
const (
	datadogUnread   = "the history couldn't be read: %s"
	datadogTypeOf   = "the type of metric %s: %s"
	datadogTooLarge = "Datadog's answer is too large: %s"
)

// datadogReplayReasons are every reason the replay (internal/replay) and
// Datadog's client (internal/datadog) give a monitor. Each is a rule's
// only one; the more exact comes before one that would take it too.
var datadogReplayReasons = []string{
	"more than one group of a monitor it is built of matches one of another's, and which of them Datadog goes by isn't known",
	"the monitors it is built of change state more often, over their groups, than one rule is read with (--max-samples): replay a shorter range (--since), or with a larger --max-samples",
	"it is a Datadog monitor, and there is no Datadog to ask (--datadog)",
	"it fires at more evaluations, over its groups, than one rule is read with (--max-samples): replay a shorter range (--since), or with a larger --max-samples",
	"its metric holds more points, over its groups, than one rule is read with (--max-samples): replay a shorter range (--since), or with a larger --max-samples",
	"its metric's points for one group don't come in time order",
	"no metric is named %s",
	"the type of metric %s: an answer that isn't its metadata",
	datadogTypeOf,
	"an interval of %s isn't whole seconds",
	"Datadog keeps metrics for %s months, and the period's first window, with the day read before it, starts earlier (%s): replay a later period (--since)",
	datadogTooLarge,
	"Datadog answered at %s where %s was asked (it keeps no finer points there)",
	"Datadog answered an error: %s",
	"Datadog's answer has a series whose head is too long",
	"Datadog's answer isn't a timeseries response",
	"Datadog answered two series whose tags come to the same labels, which can't be told apart: not replayed",
	"Datadog's answer has a group whose tags are more than a firing's labels may be (32, a name of 128 bytes, a value of 256, 4 KB in all, each showing)",
	"at half Datadog's rate limit the next request goes in %s, more than the %s a request waits: gave up (give a rate with --datadog-max-rate)",
	"Datadog's rate limit lets the next request go in %s, more than the %s a request waits: gave up (run later, a shorter period with --since, or a lower --datadog-max-rate)",
	datadogUnread,
}

// datadogTooLargeWhys are what datadogTooLarge holds.
var datadogTooLargeWhys = []string{
	"more than %s series",
	"more than %s MiB of labels",
	"more than %s values",
}

// datadogArgs narrow what a %s takes, where any text would let a reason be
// taken for another, or for two joined.
var datadogArgs = map[string]string{
	"%s is Datadog's own model, which isn't replayed": `(anomalies|outliers|forecast)`,
	datadogTypeOf: `([A-Za-z0-9_.]+)`,
}

type datadogMatcher struct {
	format string
	// joins says the reason may be one of several of a rule.
	joins bool
	re    *regexp.Regexp
}

func datadogMatch(format string, joins bool) datadogMatcher {
	parts := strings.Split(format, "%s")
	var re strings.Builder
	re.WriteString(`(?s)^` + regexp.QuoteMeta(parts[0]))
	for i, p := range parts[1:] {
		arg := `(.*?)`
		if a := datadogArgs[format]; a != "" && i == 0 {
			arg = a
		}
		re.WriteString(arg + regexp.QuoteMeta(p))
	}
	re.WriteString(`$`)
	return datadogMatcher{format, joins, regexp.MustCompile(re.String())}
}

func datadogMatchersOf(joins bool, formats []string) []datadogMatcher {
	out := make([]datadogMatcher, len(formats))
	for i, f := range formats {
		out[i] = datadogMatch(f, joins)
	}
	return out
}

var (
	datadogMatchers        = slices.Concat(datadogMatchersOf(true, datadogMonitorReasons), datadogMatchersOf(false, datadogReplayReasons))
	datadogTooLargeMatches = datadogMatchersOf(false, datadogTooLargeWhys)
)

// datadogText is a Datadog monitor's reason in lang, each of several on its
// own, one it doesn't know left as it is; false when it knows none of it. A
// part's own words may hold "; " too (a window as it was written, what
// Datadog answered), so a part ends where what is before is a whole reason.
func datadogText(lang, reason string) (string, bool) {
	for i := 0; ; i += 2 {
		n := strings.Index(reason[i:], "; ")
		if n < 0 {
			break
		}
		i += n
		if said, ok := datadogPart(lang, reason[:i], true); ok {
			rest := reason[i+2:]
			if r, ok := datadogText(lang, rest); ok {
				rest = r
			}
			return said + "; " + rest, true
		}
	}
	if said, ok := datadogPart(lang, reason, false); ok {
		return said, true
	}
	if first, rest, ok := strings.Cut(reason, "; "); ok {
		if said, ok := datadogText(lang, rest); ok {
			return first + "; " + said, true
		}
	}
	return "", false
}

// datadogPart is one reason in lang; with joined, only one that may be one
// of several.
func datadogPart(lang, reason string, joined bool) (string, bool) {
	for _, m := range datadogMatchers {
		if joined && !m.joins {
			continue
		}
		sub := m.re.FindStringSubmatch(reason)
		if sub == nil {
			continue
		}
		args := make([]any, len(sub)-1)
		for i, a := range sub[1:] {
			args[i] = a
		}
		switch m.format {
		case datadogUnread:
			// Any history's reason: only Datadog's is said here.
			said, ok := datadogText(lang, sub[1])
			if !ok {
				return "", false
			}
			args[0] = said
		case datadogTypeOf:
			if said, ok := datadogText(lang, sub[2]); ok {
				args[1] = said
			}
		case datadogTooLarge:
			for _, why := range datadogTooLargeMatches {
				if w := why.re.FindStringSubmatch(sub[1]); w != nil {
					args[0] = tr(lang, why.format, w[1])
				}
			}
		}
		return tr(lang, m.format, args...), true
	}
	return "", false
}
