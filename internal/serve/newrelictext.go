package serve

import (
	"regexp"
	"strings"

	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// Why a New Relic condition isn't replayed, and what its replay can't see
// (docs/design/newrelic.md), as the readers of its conditions word them in
// English, said in the reader's language. Each reason is a format with %s
// where the condition's own text goes (a type, an operator, a number): it
// is a key of the catalogs, so that what a person sees reads as a sentence.

// What a page says of the steps that aren't yet for New Relic's conditions.
const (
	notYetNearMisses = "Not yet for New Relic's conditions: their near misses and the room in their catches aren't worked out."
	notYetSweep      = "Not yet for New Relic's conditions: a condition's threshold and its duration aren't swept."
)

// newRelicQueryFailed is a reason the replay's query failed with, whose
// own words are one of newRelicReasons.
const newRelicQueryFailed = "query failed: %s"

// newRelicReasons are every reason a condition isn't replayed that
// internal/rules, internal/nrql and the replay give.
var newRelicReasons = []string{
	"it is an anomaly condition, whose band is New Relic's own model of the signal",
	"it is an outlier condition, which New Relic's own clustering of signals decides",
	"its type, %s, isn't one Lapilli replays",
	"its %s isn't a number of seconds between %s and %s",
	"its aggregation method, %s, isn't one Lapilli knows",
	"it fills gaps with a value that isn't a number",
	"its gap filling, %s, isn't one Lapilli knows",
	"it uses sliding windows, whose threshold duration New Relic doesn't document",
	"it times its windows by the deprecated evaluation offset",
	"it reads another account's data (%s)",
	"a term that isn't an object",
	"a term of a priority other than critical and warning",
	"it has no threshold",
	"its threshold is held to New Relic's forecast (predictive alerts)",
	"its operator, %s, isn't one Lapilli knows",
	"its threshold isn't a number",
	"its threshold duration isn't a number of seconds up to %s",
	"its threshold occurrences, %s, isn't one Lapilli knows",
	"its threshold duration, %s, isn't a whole number of its windows of %s",
	"it reads a timeslice metric (%s), whose values a chart doesn't give as the condition reads them",
	"its query's parentheses don't match",
	"its query has a subquery, which needs New Relic's two-step evaluation",
	"its query starts with a %s clause, not SELECT or FROM",
	"its query doesn't start with SELECT or FROM",
	"its query has %s twice",
	"its query has a %s clause, which changes what is asked over time",
	"its query joins data, which needs New Relic's two-step evaluation",
	"its query has something after EXTRAPOLATE",
	"it reads timeslice metrics (WITH METRIC_FORMAT)",
	"its query has a WITH clause other than WITH TIMEZONE",
	"its query has a %s clause, which Lapilli doesn't ask over the past",
	"its query has nothing after %s",
	"its query selects nothing",
	"its query has no FROM",
	"the query of its history would be longer than %s bytes",
	"its query has an AS that doesn't name the expression before it",
	"its query selects more than one value",
	"its query selects no value to hold to a threshold",
	"its query has a nested aggregation, which needs New Relic's two-step evaluation",
	"its query's FROM isn't a list of data types",
	"its query is faceted by more than %s attributes",
	"its query has an empty facet",
	"its query is longer than %s bytes",
	"its query isn't UTF-8",
	"its query has a comment that doesn't end",
	"its query has a string that doesn't end",
	"its query has a character that doesn't show in a string",
	"its query has a name in backticks that doesn't end",
	"its query has a name in backticks that is empty or doesn't show",
	"its query has a string in double quotes, which Lapilli doesn't read",
	"its query has %s, which Lapilli doesn't read",
	"its query has %s outside a string or backticks, which Lapilli doesn't read",
	"it is a New Relic condition, and there is no New Relic to ask (--newrelic)",
	"its signals and incidents are more than %s (--max-samples)",
	"New Relic's answer is over 16 MiB",
}

// newRelicSettings are the names of what a reason of "its %s isn't a number
// of seconds between %s and %s" says, which are translated too.
var newRelicSettings = []string{"aggregation window", "aggregation delay", "aggregation timer", "evaluation delay", "loss-of-signal duration", "incident time limit"}

type newRelicReason struct {
	format string
	re     *regexp.Regexp
}

var newRelicMatchers = func() []newRelicReason {
	out := make([]newRelicReason, len(newRelicReasons))
	for i, f := range newRelicReasons {
		parts := strings.Split(f, "%s")
		for j := range parts {
			parts[j] = regexp.QuoteMeta(parts[j])
		}
		out[i] = newRelicReason{f, regexp.MustCompile(`(?s)^` + strings.Join(parts, "(.*?)") + `$`)}
	}
	return out
}()

// unsupportedText is why a rule isn't replayed, in lang: a New Relic
// condition's reason, a Datadog monitor's or a replay out of time said in
// it, any other as it is.
func unsupportedText(lang, reason string) string {
	if lang == "en" || reason == "" {
		return reason
	}
	if reason == rules.Unfinished {
		return tr(lang, reason)
	}
	if rest, ok := strings.CutPrefix(reason, rules.QueryFailed); ok {
		if said := unsupportedText(lang, rest); said != rest {
			return tr(lang, newRelicQueryFailed, said)
		}
		return reason
	}
	if said, ok := datadogText(lang, reason); ok {
		return said
	}
	for _, m := range newRelicMatchers {
		sub := m.re.FindStringSubmatch(reason)
		if sub == nil {
			continue
		}
		args := make([]any, len(sub)-1)
		for i, a := range sub[1:] {
			args[i] = a
		}
		if m.format == "its %s isn't a number of seconds between %s and %s" && len(args) == 3 {
			for _, what := range newRelicSettings {
				if args[0] == what {
					args[0] = tr(lang, what)
				}
			}
		}
		return tr(lang, m.format, args...)
	}
	return reason
}

// unseenText is what a replay can't see of a rule, in lang (verdict.UnseenText
// for each code), the day a New Relic's retention reaches back to put in.
func unseenText(lang, code string) string {
	if day, ok := strings.CutPrefix(code, rules.UnseenRetention+":"); ok {
		return tr(lang, "New Relic no longer keeps the data it reads from before %s: it is replayed from then", day)
	}
	return tr(lang, verdict.UnseenText(code))
}
