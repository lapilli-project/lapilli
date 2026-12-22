# New Relic's NRQL alert conditions, replayed against New Relic

Status: built (step 1, and in step 2 serve, the chart, preflight and
the texts; see Steps). Under [GOVERNANCE.md](../../GOVERNANCE.md)
this adds a way of reading rules and a history other than a
Prometheus-compatible API or a Loki to replay them against, so it is a
design. Every statement about New Relic below is from its public
documentation and its Terraform provider's, read on 2026-12-14 (see
Sources). What only an account could settle was then marked **needs an
account**; on 2026-12-22 a free account settled most of it, written in
where it belongs, with what it showed (see "Checked on an account"), and
what it couldn't is listed there. "Decisions" at the end are the answers
to the questions the proposal left open.

## Why

New Relic's alert conditions aren't read as rules today
([cloud-alarms.md](../cloud-alarms.md#other-monitoring-tools),
[limits.md](../limits.md)). What they fired is copied in from `NrAiIncident`
by [recipes/firings/newrelic.sh](../../recipes/firings/newrelic.sh) and
judged, so a team that keeps its alerting in New Relic gets half of
Lapilli: which conditions are noisy and which caught incidents, but not a
longer threshold duration tried, the near misses, a change compared before
it is made, or a pull request that changes a condition backtested.

Most of New Relic's conditions are NRQL conditions: a query that returns
one number per aggregation window, per facet, held to one or two
thresholds. The data that query reads stays in the account, and NerdGraph
answers NRQL over a past period with the key that reads the conditions,
for as long as the account keeps that data type (eight days to thirteen
months; see "How far back"). That is what a replay needs: the rule, and
its history in a form its own query reads. A static NRQL condition can be
replayed as a PromQL rule is against Prometheus's API, with the condition's
own query asked over the past, window by window, and its thresholds held to
the answers in Lapilli.

What can't be replayed that way (anomaly and outlier conditions, which
hold the data to a model New Relic learns; predictive terms; the classic
APM and infrastructure conditions NerdGraph doesn't list among NRQL
conditions) is still read where it can be, listed with why, and judged
from what `newrelic.sh` copied, tied by the condition's ID as
[alarms.md](alarms.md) ties a cloud's alarm to its copied history.

## What it is, in one example

A condition named `Checkout p95`, in policy `1234567` of account `1000001`:

```
SELECT percentile(duration, 95) FROM Transaction
WHERE appName = 'checkout' FACET host
```

aggregation window 1 minute, event flow with a 2-minute delay, critical
when the value is above 2 for at least 5 minutes, warning when above 1.5
at least once in 5 minutes, gaps not filled, loss of signal after 10
minutes closes what is open. Lapilli asks NerdGraph, for each 6-hour
chunk of the period:

```
SELECT percentile(duration, 95) AS 'lapilli_value', count(*) AS 'lapilli_points'
FROM Transaction WHERE appName = 'checkout' FACET host
SINCE 1765670400000 UNTIL 1765692000000 TIMESERIES 1 minute LIMIT MAX
```

and gets, for each host, 360 one-minute windows with the value and how many
events it was of. In Lapilli each host is a signal: five breaching windows
in a row open a critical firing at the fifth window's end plus the delay;
one breaching window opens a warning firing; five non-breaching windows
close it, as of the start of the first of them (decision 11). The report has two rules, `Checkout
p95` with `severity: critical` and with `severity: warning`, each firing
labelled with its `host`, and judged against the incidents as any
replayed rule is.

## What stays as it is

- **Nothing is written to New Relic.** Steps 1 to 3 only read. Whether
  Lapilli ever changes a condition is decision 9: not now.
- **Runs without New Relic don't change.** Conditions are read only beside
  `--newrelic` (below): without it, a Terraform plan's
  `newrelic_nrql_alert_condition` resources are left out as they are
  today, and a file of NerdGraph's answer isn't a rule file, as today.
- **The history recipe stays.** `newrelic.sh` and `newrelic.jq` keep
  writing the same firings; what changes is that they can now be tied to a
  rule Lapilli read.
- **No new kind of data in the ledger in steps 1 and 2.** A condition is
  kept as a document (`rules.Doc`), as a cloud's alarm is. If building
  step 2 needs a schema change after all, it takes main's next number when
  its pull request opens.

## What it reads

### Where conditions come from

| From | What Lapilli reads | Tie to history |
|---|---|---|
| NerdGraph, live: `--alarms SOURCE=https://api.newrelic.com/graphql?account=ID` | `actor { account(id) { alerts { nrqlConditionsSearch(cursor) } } }`, every page, every `--alarms-every` in serve | the condition's `id`, the source named `SOURCE` |
| A file of NerdGraph's answer to that query, read with `--rules` or `--compare` | the same fields, in the same shape, one page a file (a directory for several) | `id` |
| A Terraform plan, `terraform show -json` | `newrelic_nrql_alert_condition` resources, beside `grafana_rule_group` | the condition ID after the colon of `id` (`<policy_id>:<condition_id>`); a condition not created yet has none, and is replayed but tied to nothing |

The live read asks one constant GraphQL document, its account and cursor
as variables:

```graphql
query($account: Int!, $cursor: String) {
  actor { account(id: $account) { alerts {
    nrqlConditionsSearch(cursor: $cursor) {
      nextCursor
      nrqlConditions {
        id name type enabled policyId description runbookUrl
        nrql { query dataAccountId evaluationOffset }
        terms { operator priority threshold thresholdDuration thresholdOccurrences }
        signal { aggregationWindow aggregationMethod aggregationDelay aggregationTimer
                 fillOption fillValue slideBy evaluationDelay evaluationOffset }
        expiration { expirationDuration openViolationOnExpiration
                     closeViolationsOnExpiration ignoreOnExpectedTermination }
        violationTimeLimitSeconds
        ... on AlertsNrqlStaticCondition {
          terms { prediction { predictBy preferPredictionViolation } } }
        ... on AlertsNrqlBaselineCondition { baselineDirection signalSeasonality }
      }
    }
  } } }
}
```

The fields are those New Relic's own Go client asks for (newrelic-client-go
`pkg/alerts/nrql_conditions.go`, generated from NerdGraph's schema) and the
NerdGraph tutorial shows. `valueFunction`, which an older tutorial shows, is
left out: neither the client nor the Terraform resource has it, and a query
that names a field the schema lacks is refused whole. A `SINGLE_VALUE`
condition is the only kind there is now, as far as the documentation
says, and on an account the field is gone: the type has no
`valueFunction`, and this document is answered as it stands.

How many conditions one page holds isn't documented; on an account a page
held 50 (218 conditions came as 50, 50, 50, 50 and 18). Lapilli follows
`nextCursor` until it is null, at most 1,000 pages and 10,000 conditions
a source, and 16 MiB an answer, as `newrelic.sh` bounds its pages.

### How each condition becomes rules

`internal/rules` gets a reader, `newRelicConditions`, which `parseDocRec`
reaches for NerdGraph's shape (`data.actor.account.alerts.nrqlConditionsSearch`)
and `terraformRules` for the Terraform resource, whose values are first
turned into NerdGraph's shape (lowercase enums upper-cased, `critical` and
`warning` blocks into `terms` with their priority, the deprecated `term`
blocks' `duration` in minutes and `time_function` `all`/`any` into
`thresholdDuration` seconds and `ALL`/`AT_LEAST_ONCE`, `id` cut at its
colon), so that one reader reads both. `TerraformRulesOnly` keeps the
resource type beside `grafana_rule_group` only when the run has a New
Relic (a reading option, `rules.WithNewRelic(ctx, account)`, as
`rules.NoAliases` is one).

Each condition gives one rule for each priority that can open an incident
of it: `critical` when it has a critical term or opens on loss of signal,
`warning` when it has a warning term.

| `rules.Rule` | From the condition |
|---|---|
| `Name` | `name`, as serve takes a name (characters that don't show taken out, 512 at most), the same as `newrelic.jq` gives its firings; two conditions of one name in one source are told apart by their policy, `Checkout p95 [policy 1234567]`, with the name their alerts carry kept in `Alert` |
| `Group` | `policyId` |
| `Source` | for one read live, `id`, as an alarm's ID is its `Source` when read with `--alarms`; for one read from a file, the file, as for any rule |
| `Namespace` | the `--alarms` source, for one read live; "" from a file |
| `Cloud` | `newrelic` (decision 2) |
| `Labels` | `severity`: `critical` or `warning`, from the term's priority |
| `NRQL` | a new field, `*nrql.Condition`: the condition's `id` (empty for one not created yet), the parsed query, the terms of this priority, the signal and expiration settings, the time limit. `Expr` stays "", so that nothing reading PromQL ever reads it |
| `Digest` | a digest of the condition's definition as read, so that `Key` and `Exactly` change when anything that decides its firings does, as a Grafana rule's do |
| `Says` | `runbookUrl` as `Runbook`, `description` as `Description` |
| `Unsupported` | why it isn't replayed, for the conditions in "Not replayed" below; `rules.Disabled` when `enabled` is false |

The facets of the query become the labels of each firing, under the
attribute's name as NRQL gives it (`host`, `appName`, `tags.team`; an
expression without `AS` is `facet_N`, N its place, as a label's name is kept
by `--redact` and an expression may hold literals), bounded
as serve bounds labels (32 a firing, 256 bytes a value, 4 KB in all).
The evaluator keeps signals apart by their whole facet values; a label
value past 256 bytes is cut short and ends in `…` and a short hash of the
whole, so that two signals don't show as one. A facet value that isn't a
string (a number, a boolean, null) says so in a second label,
`NAME.nrql_type`: `1` and `"1"`, or `null` and `""`, are two signals and are
told apart by it, and the value stays as it is for `--match`.

### The query asked

`internal/nrql` (new) holds a lexer for NRQL as the documentation
describes it: keywords and functions without regard to case, attribute and
type names with it, strings in single quotes, names in backticks, comments
in `--`, `//` and `/* */`, 4 KB a query at most ([NRQL
introduction](https://docs.newrelic.com/docs/nrql/get-started/introduction-nrql-new-relics-query-language/)).
From the condition's query it takes the `SELECT` expression, the `FROM`
types, the `WHERE` and the `FACET` attributes (at most five), as tokens, and
writes the history query from those tokens: comments dropped (a `--` left
in would swallow every clause after it), the `SELECT` expression with
`AS 'lapilli_value'` (replacing an alias of its own), `count(*) AS
'lapilli_points'` beside it, then `SINCE`, `UNTIL`, `TIMESERIES` and
`LIMIT MAX`, each of numbers Lapilli works out. A query with any of the
clauses the documentation says a condition can't have (`SINCE`,
`UNTIL`, `TIMESERIES`, `COMPARE WITH`, `SLIDE BY`, `LIMIT`, `PREDICT`,
`ORDER BY`), with a subquery, a `JOIN` or a nested aggregation, or that
the lexer doesn't read, isn't replayed, and says which ([create NRQL
conditions](https://docs.newrelic.com/docs/alerts/create-alert/create-alert-condition/create-nrql-alert-conditions/)).
So is one whose history query would pass 4 KB.

`lapilli_points` is how New Relic's evaluator would have told an empty
window from a zero. The documentation says a condition's query runs `FROM`,
then `WHERE`, then `SELECT`: a window no event reached has no value at all
(`NULL`), even for `count()`, which "will never return a zero value"; but a
`TIMESERIES` chart has a bucket for every interval. `count(*)` of the same
`FROM` and `WHERE` is above zero exactly in the windows where the
condition had a data point. On an account a query of two aggregates with
`FACET` and `TIMESERIES` answers both for each facet and bucket, and a
bucket no point reached with `lapilli_points` 0 and `lapilli_value` null.
An aliased `percentile` comes back as an object of one key, `{"95": 1.8}`,
and `median` as `{"50": …}`: each is taken as its value. An `apdex` comes
back as its score and the counts it is of, `{"score", "s", "t", "f",
"count"}`, and is taken as its `score`, which is what its condition holds
to the threshold. Any other object of more than one number fails the
rule's replay, as a query that failed.

The answer is read from `results` (a flat list, one entry a facet and
bucket, with `facet`, `beginTimeSeconds`, `endTimeSeconds` and the two
aliases), as the NerdGraph tutorial shows it; the client's
`rawResponse` (NRDB's own shape, `facets[].timeSeries[]`, as the chart
documentation shows) is the fallback should `results` not give each
bucket. On an account `results` gives every bucket of every facet, the
empty ones too; a facet's `facet` is a list for two facets, with numbers
as strings (`"61"`), and the facet attribute's own name holds it as well.

`FROM Metric` is asked with `RAW` at the end of the query, as the metric
documentation writes it, since a condition evaluates the raw points ("RAW
data points will be returned") while a query otherwise reads the
aggregate New Relic picks for its range and bucket size. `RAW` reads 48
hours a query at most, which a 6-hour chunk is under, and raw points are
kept 30 days; days before that aren't replayed (`retention`, below)
([query metric
data](https://docs.newrelic.com/docs/data-apis/understand-data/metric-data/query-metric-data-type/)).
On an account `RAW` takes both. Its answer is then only in
`rawResponse`: `facets[]` of `name` (a list, for two facets) and
`timeSeries`, each bucket's `results` the two aggregates in order,
`[{"average": v}, {"count": n}]`, a `percentile` as `{"percentiles":
{"95": v}}`, and an `apdex` as its own object, with no function's name
around it.

The infrastructure agent's samples (`SystemSample`, `StorageSample`,
`NetworkSample`, `ProcessSample`) are downsampled by the query's own
range: raw for a range under an hour, kept eight days; one-minute data
for a range up to six hours; coarser beyond ([manage data
retention](https://docs.newrelic.com/docs/data-apis/manage-data/manage-data-retention/)).
A condition on them is asked in chunks under 59 minutes, and only within
eight days; earlier days aren't replayed (`retention`).

### Chunks and windows

The window `W` is `aggregationWindow`. `TIMESERIES` answers 366 buckets at
most ([NRQL
clauses](https://docs.newrelic.com/docs/nrql/nrql-syntax-clauses-functions/)),
so a chunk is at most 360 windows, and `SINCE` falls on a multiple of `W`
since 1970 (`UNTIL` is exclusive). A replay takes the history a chunk at a
time and evaluates it as it comes, each signal's evaluation (where its
threshold duration stands, what it has open) carried from chunk to chunk,
so that a period's windows are never held at once. Before the period it
reads as far back
as the condition can look: its threshold duration, its loss-of-signal
duration and the two hours a signal's last value is kept, whichever is
longest, and one window more.

Whether New Relic's own windows start on those multiples isn't
documented. On an account they do: with `SINCE` on a multiple of `W`,
every `W` from 30 seconds to an hour gave buckets that start at `SINCE`,
each `W` long, the last ending at `UNTIL`, and a condition's windows in
`NrAiSignal` start on whole minutes (`timestamp`, with `endTimestamp` its
end). With `SINCE` off a multiple, one- and two-minute buckets start at
the next multiple and 90-second and five-minute ones at `SINCE`, which
Lapilli never asks. `SINCE` and `UNTIL` in milliseconds since 1970 are
taken.

An answer that reaches 16 MiB is cut off, and its chunk asked again in
halves, down to 30 windows; still too large, the rule isn't replayed, as
one whose query failed (`rules.QueryFailed`, "New Relic's answer is over
16 MiB"). One that holds 5,000 facets, `LIMIT MAX`'s most, may have more
than it shows: the rule is replayed in part, and says so (`facet-limit`,
below).

## What it reproduces, and how faithfully

The evaluator, `nrql.Evaluate`, works on one signal (one facet's values) at
a time, from the windows the history query answered, and returns its
incidents as firings. Its fidelity, rule by rule, goes into the report in
the words below.

### Reproduced as the documentation says

- **The value of each window**: the condition's own query, over the same
  window of data timestamps, for event flow and event timer, which
  aggregate by data timestamps ([choose your aggregation
  method](https://docs.newrelic.com/docs/alerts/create-alert/fine-tune/choose-your-aggregation-method/)).
- **When a window is evaluated**: under event flow, once a point at or past
  the window's end plus the delay came, so that the last windows of a
  signal that stops are never evaluated, and an incident in its recovery
  then stays open; a gap is filled as the window after it is evaluated.
  The replay takes a later window ending past that time for the point. On an account that rule told, for three conditions, which
  windows `NrAiSignal` shows evaluated and which not, to the window.
- **The operators**: `ABOVE`, `ABOVE_OR_EQUALS`, `BELOW`,
  `BELOW_OR_EQUALS`, `EQUALS`, `NOT_EQUALS`, as the Go client's enum names
  them.
- **Opening**: with `thresholdOccurrences` `ALL` ("for at least"), when
  every window of `thresholdDuration` breaches, that is `thresholdDuration
  / W` breaching windows in a row (the duration is a multiple of the
  window); with `AT_LEAST_ONCE` ("at least once in"), at the first
  breaching window, the glossary's "degradation period always lasts a
  single minute"
  ([glossary](https://docs.newrelic.com/docs/new-relic-solutions/get-started/glossary/)).
  The incident is dated by its data, as `NrAiIncident`'s `openTime` is
  (decision 11): "for at least" at the end of the duration's last window,
  "at least once" at the start of the window that breached.
- **Gap filling**: `NONE` leaves an empty window empty, and "an empty
  aggregation window will reset the threshold duration timer"; `STATIC`
  fills it with `fillValue`; `LAST_VALUE` with the last value, kept two
  hours or the threshold duration if longer. A gap is filled only once a
  later point came, and not when it is longer than the loss-of-signal
  duration ([gap filling](https://docs.newrelic.com/docs/apis/nerdgraph/examples/nerdgraph-api-loss-signal-gap-filling/)).
  The windows it fills are dated as any: on an account, a breach of one
  minute, six minutes without data, then a point, opened a "for at least
  3 minutes" condition under `STATIC` and under `LAST_VALUE` alike, dated
  three minutes after the breach, and opened once the later point's window
  was evaluated.
- **Closing**: once `thresholdDuration` of non-breaching windows in a row
  passed, with the close "backdated to the start of the recovery period"
  (decision 11), and the evaluation
  started afresh from there ([how events
  close](https://docs.newrelic.com/docs/alerts/alert-event-management/how-alert-condition-events-are-closed/)).
- **The time limit**: `violationTimeLimitSeconds` closes an incident still
  open that long after it opened (`closeCause` `EXPIRED`), and the
  evaluation starts over: a signal still breaching opens another a whole
  threshold duration later, counted from the first window at or after the
  limit. On an account, a 10-minute limit and a 2-minute duration opened
  at minute 17, closed at 27, opened at 29, closed at 39, and opened at 41.
- **The two terms**: each priority's incidents are its own, a critical and
  a warning open at once when both breach.
- **A new signal**: a facet first seen, or seen again after two hours
  without data (or its threshold duration, if longer), starts with no
  history, and `evaluationDelay` keeps it from opening for that long.

### Approximated, and the report says so

Each of these is an `Unseen` code (`rules.Rule.Unseen`, the "replayed in
part" line of the report, `verdict.UnseenText`), as `late` is for a
cloud's own metrics:

- **`arrival`**, on every New Relic rule: *"it is a New Relic condition,
  replayed on its data as New Relic keeps it now, by each point's own
  time: points that came too late for it then, or too early, are counted
  now; it is dated by its data, as New Relic dates an incident, though New
  Relic told of it only once the window and its delay had passed"*. Event
  flow aggregates a window once a point of a later window comes, plus the
  delay; event timer once the timer runs out after the window's last
  point; cadence by the clock, with what had arrived. The replay evaluates
  a window under event flow once a later window ends past its end plus the
  delay, under cadence at its end plus the delay, and under event timer the
  timer after; a window not evaluated by the period's end opens nothing in
  it, and what it opens is dated by the data (decision 11). On an
  account the open event (`NrAiIncident`'s `timestamp`) came that long
  after the window, and about a minute more. Cadence's values are
  approximated too: it
  counts only what had arrived. `--late` doesn't apply: New Relic's data
  can't be read as it stood, so `Unseen` gives `arrival` and not `late`
  for these rules, and `--late` patterns that match only them are
  refused.
- **`signal-loss`**, on a condition with `expirationDuration`: *"it opens
  or closes on loss of signal, which New Relic times by when data arrives,
  and the replay by the data's own time"*. The documentation says loss of
  signal is "based on the time when data arrives at our platform and not
  on data timestamps". The replay opens a lost-signal incident, critical
  as the documentation says, `expirationDuration` after a signal's last
  point when `openViolationOnExpiration` is set, closes the signal's open
  incidents then when `closeViolationsOnExpiration` is set (both: close,
  then open), and ends the lost-signal incident when data comes back. A
  signal lost before the period ends is lost though its data came back in a
  window not yet evaluated then. A signal must have been seen first: one seen only before the look-back
  can't be lost in the replay. `ignoreOnExpectedTermination` reads a tag
  the history query doesn't see, so it is approximated as not set.
- **`facet-limit`**, on a rule whose answer reached 5,000 facets: *"it
  has more facets than one answer of New Relic's holds (5,000): those
  past it aren't replayed"*.
- **`retention`**, on a rule whose period starts before the first day the
  account still keeps of a type it reads: *"New Relic no longer keeps the
  data it reads from before DAY: it is replayed from then"* ("How far
  back", below).

### Not replayed: listed, and judged from history

These get an `Unsupported` reason and are judged from `newrelic.sh`'s
firings where those are tied to them (below), as a Grafana rule that
can't be replayed is judged from Grafana's history
([grafanajudged.md](grafanajudged.md)):

| Condition | Why it isn't replayed |
|---|---|
| `type: BASELINE` (anomaly) | its band is New Relic's model of the signal, learned over one to four weeks and not stored for facets ([anomaly detection](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/anomaly-detection/)) |
| `type: OUTLIER` | it compares signals with each other by New Relic's clustering (DBSCAN), in beta ([outlier detection](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/outlier-detection/)) |
| a term with `prediction` | its threshold is held to New Relic's forecast ([predictive alerts](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/predictive-alerts/)) |
| `slideBy` set (sliding windows) | how the threshold duration counts overlapping windows isn't documented (decision 6) |
| a nested aggregation or a subquery | it needs New Relic's two-step evaluation |
| a timeslice metric (`metricTimesliceName`, `newrelic.timeslice.value`, `apm.service.*`, `apm.browser.*`, `apm.mobile.*`, `apm.key.transaction.*`, `WITH METRIC_FORMAT`) | its values are rollups the condition reads otherwise than a chart; whether the history query returns what the evaluator saw is unknown |
| `dataAccountId` another account's | it reads an account the key may not; decision 8 |
| `nrql.evaluationOffset` or `signal.evaluationOffset` set | the deprecated way of timing a cadence condition, superseded by the delay |
| a query the lexer doesn't read, or longer than 4 KB with Lapilli's clauses | as above |

New Relic's classic APM, browser, mobile and infrastructure conditions
aren't NRQL conditions and aren't returned by `nrqlConditionsSearch`
([classic alert builder](https://docs.newrelic.com/docs/alerts/create-alert/create-alert-condition/classic-alert-builder/apm-metric-alert-conditions/)):
they aren't read, and their history is judged as it is today, as rules of
the recipe's names.

## Into Lapilli's model

### The replay

`internal/replay` gets the New Relic history beside the Prometheus one, as
`WithLogs` puts the Lokis beside it: `WithNewRelic(h, ask)`, where `ask` is the
`source.NerdGraph` of the run. `replayRun` takes a rule with `NRQL` set to
`nrql.Evaluate` instead of `condition` and `fire`: New Relic's opening and
closing aren't Prometheus's `for` and `keep_firing_for`, so
`firing.FromSeries` isn't used. A failed request fails that rule's replay,
as a PromQL query's does (`rules.HistoryUnread` for a refusal of access,
`rules.QueryFailed` for a query New Relic refused as written, the message
clipped).

### Judging

The firings are judged as every replayed rule's are, by `--lead`,
`--match` and the rest. `verdict.WholeAlarms` leaves New Relic's rules out:
New Relic opens an incident for each signal, not one for the whole
condition as CloudWatch does.

### The history tie

`newrelic.jq` labels each firing with the condition's ID as `alarm_id` and
the incident's priority as `severity`. `verdict.AlarmHistory` ties a firing
to the one alarm of its ID, an ID it takes from `Source` only for an
alarm read live; for a New Relic rule it takes `NRQL`'s ID, read live or
from a file, and since two rules of one condition share it, it ties by ID
and `severity` together. The
documentation is of two minds on the warning priority's name:
`NrAiIncident`'s `priority` is "`warning` or `critical`", while a warning
threshold "will open a high priority level alert event" (decision 4).
On an account `priority` is `warning`.

- With **`--check-replay --check-firings FILE`** (`cmd/lapilli/check.go`),
  the replay of each condition is set beside what it really fired, rule by
  rule, as for a cloud's PromQL alarms. `ReplayedAlarm` takes a rule with
  `NRQL` set. The incident's facet values aren't documented among
  `NrAiIncident`'s attributes (it has `targetName`, `entity.*`, `tags.*`):
  firings are alike when they agree on the labels both have. On an
  account a faceted condition's incident has the facet's value as
  `targetName` and under the facet's own name in `tags` (`tags.host`),
  which `newrelic.jq` copies as a label: firings tie signal by signal. One
  with no facet has the condition's query as its target (`LapilliLive
  query`) and no such tag. `evaluationType:
  Expiration` marks a lost-signal incident, and `closeCause` says why one
  closed (`CONDITION_MODIFIED`, `USER`, `EXPIRED` and others): naming those
  beside the firings only in history, to tell a difference the replay can't
  have (an incident closed by hand, a condition edited) from one it should
  have, is step 2's, decided on 2026-12-14.
- With **`--firings FILE`** in `lapilli verdict` (`cmd/lapilli/judged.go`,
  `recordedFirings`), a firing tied to a replayed condition is left out of
  the judging, since the replay stands for it, and kept for
  `--check-firings`; one tied to a condition that isn't replayed is judged
  as that condition's rule (`verdict.RecordedReason`), under its name; any
  other is judged by the recipe's name, as today. Today a recorded name
  that a replayed rule has is refused (`clashSaid`); a tie by ID takes its
  place for these rules.
- In **`lapilli serve`** (built), as for a cloud's alarms: the history
  copied in under `SOURCE` by `put.sh` is tied by the condition's ID
  (`alarm_id`) and its priority (`severity`: `critical`, and `warning` or
  `high` for the warning term). A condition not replayed and its history are
  one rule, under the condition's name (`internal/ledger/ties.go`). A
  replayed condition is judged by its replay: its history is a recorded rule
  beside it, not counted again, and the replay check (`check.go`) sets the
  two side by side.

### What the other features get

| Feature | New Relic's conditions |
|---|---|
| `--compare FILE`, `--changed-only` | step 1, between files (NerdGraph answers or Terraform plans): `Exactly` changes with the definition's digest |
| pull request backtests (the backtest action, `recipes/backtest`) | step 2: a Terraform plan's conditions, rendered as the action renders `grafana_rule_group` today ([verdict.md](../verdict.md#rules-kept-in-terraform)), with the New Relic URL and key as inputs |
| `--sweep RULE` | step 2: the term's threshold as the rule's one number (`rules.Rule.Bounds` gives it, `WithBound` sets it), and multiples of `W` as its durations (`replay.SweepFors`); every pair from the windows already read, no request more (`replay.Sweep` refuses a Grafana rule today and is taught this one) |
| near misses, `--room` | not yet in serve (left out and said so); step 2: the windows' values are already read, so how near a signal came to its threshold is known without a request (`ValueOf`, which gives a PromQL rule's compared value as a rule to replay, gives these instead) |
| `--rules FILE@TIME`, versions | a Terraform plan kept in git, read at each commit, gives versions as for any rule file; New Relic keeps no versions of a condition |
| `--impact`, `--incidents`, digests, MCP | as for any replayed rule |

## Cost and bounds

### Requests

A condition costs `ceil(86400 / W / 360)` NRQL requests a day of the period,
whatever its facets, while its answers stay under 16 MiB:

| Window `W` | Windows a day | Requests a day |
|---|---|---|
| 30 seconds | 2,880 | 8 |
| 1 minute | 1,440 | 4 |
| 5 minutes | 288 | 1 |
| 15 minutes or more | 96 or fewer | 1 |
| infrastructure samples, `W` up to 1 minute | 1,440 | 25 (chunks under 59 minutes) |

and one more a run for each data type it reads, `SELECT min(timestamp)
FROM <type> SINCE … UNTIL …`, for the first day the account still keeps,
so that a day past its retention isn't taken for a quiet one (below). A
many-faceted condition whose answers are halved costs up to twelve times
as many.

New Relic's documented limits are 3,000 NRQL queries per account per
minute, 120 a minute of one repeated query (each chunk's is another
query), 25 NerdGraph requests at once per user, and five complex queries
at once as its advice; a query runs a minute at most, ten on Data Plus,
and NerdGraph waits 5 seconds unless asked with `timeout`
([NerdGraph limits](https://docs.newrelic.com/docs/apis/nerdgraph/nerdgraph-usage-limits/),
[NRQL rate limits](https://docs.newrelic.com/docs/nrql/using-nrql/rate-limits-nrql-queries/)).
Lapilli asks five at a time, with `timeout: 60` and 90 seconds of its own,
and no more than `--newrelic-requests` a minute (default 600, a fifth of the
account's). On 429 it waits as `newrelic.sh` does: `Retry-After`, or 5
seconds doubling, 120 seconds a wait at most, five waits a request, ten
minutes a run.

A week's replay of 200 conditions at one minute is 5,600 requests, some
ten minutes at the default rate; serve's day of them is 800.

### Memory

A window is 16 bytes (its start and its value). What is held of a read is
one chunk, 360 windows a signal at most (29 MB for 5,000 signals), and for
each signal where its evaluation stands, told by a 32-byte hash of its facet
values (which are held once, as its labels), and its incidents. Those two
grow with the facets and the period, so each signal and each incident of a
rule is charged to `--max-samples` (default 10,000,000): past it the rule
isn't replayed, as one whose query failed, and its history is read no
further. The windows of one day are held to the same number as they are read
(some 6,900 signals at one minute). An answer is decoded from at most 16 MiB, in a stream, with
JSON depth bounded, before any of it is kept.

### How far back

What the replay reads is what the account still keeps, by type (Original
Data / Data Plus, days): APM, browser, distributed tracing, Lambda,
infrastructure processes 8 / 98; custom events, logs, network flows 30 /
120; infrastructure integrations 395 / 485; synthetics 395; raw dimensional
metrics 30 ([manage data
retention](https://docs.newrelic.com/docs/data-apis/manage-data/manage-data-retention/)).
An account can change them. The day of a type's first event is asked, and
taken for the first day kept only when it is the day one of the type's
documented retentions predicts: a type first written later, a custom event a
release added, has lost nothing, and its rule is replayed from the period's
start and says nothing. A rule whose type is at that edge is replayed from
that day on, and says so (`retention`, under "Approximated" above). So a
retention an account changed isn't seen, and its missing days read as quiet
ones, as a PromQL replay reads a server's.

## Security

Everything New Relic answers is read as untrusted, the conditions too:
anyone who can edit a condition in the account writes its name, its query
and its facets.

- **The key comes from a file**, `--newrelic-key-file FILE`: one line of
  the characters `newrelic.sh` takes (`[A-Za-z0-9._~+/=-]`), sent only as
  the `API-Key` header to the host of `--newrelic`. Never in argv, the
  environment, a log, an error or the ledger; an error that quotes the
  request quotes it without headers.
- **Hosts are allowed by name**: `api.newrelic.com`, `api.eu.newrelic.com`,
  `api.jp.newrelic.com`, the three NerdGraph's documentation names, over
  https, path `/graphql`, with `account=ID` (digits, no leading zero) and
  nothing else in the query, no user, port or fragment. Redirects are
  refused. Tests reach a stand-in by replacing the transport, as
  `source.Alarms.Transport` is replaced, not by an allowed loopback host.
- **Only queries are sent.** The two GraphQL documents are constants with
  no `mutation`; the account, cursor, NRQL and timeout go as variables,
  never into the document. A test reads every document Lapilli can send
  and fails on a `mutation`. A user key can do what its user can, writes
  included: Lapilli's never doing them is what keeps it to reads, so the
  docs of step 1 say to give it a user whose role reads alerts and data
  only.
- **The NRQL sent is the condition's own, and Lapilli's numbers.** It is
  rebuilt from the lexer's tokens of the condition's query, comments
  dropped, with only clauses of numbers Lapilli worked out (milliseconds,
  seconds) after it. Nothing from another input goes into it: not a
  label, a facet value from an answer, a flag but `--newrelic`'s account,
  an incident or a file name. A query with a clause that would change what
  the rebuilt query asks (time, limit, comparison) isn't replayed.
- **Answers are bounded**: 16 MiB an answer, 1,000 pages and 10,000
  conditions a source, 4 KB a query, 512 a name, labels as serve takes
  them, `--max-samples` a day. A value that isn't a finite number, or a
  bucket outside the chunk asked, fails the rule's replay. GraphQL's
  `errors` fail what was asked, their text clipped and stripped of what
  doesn't show.
- **`lapilli preflight`** (step 2) adds one entry to its allowlist (`allow`
  in `internal/preflight/allow.go`): `POST` to the three hosts' `/graphql`,
  with a JSON body whose `query` is one of the two constant documents,
  and an `API-Key` header. Its estimate (`estimate.beside`) counts the
  requests above.

### Attacker's look

- **A condition's author makes Lapilli run an expensive query.** It is
  the account's own query, asked as often as the table above says, five at
  a time and at most `--newrelic-requests` a minute; New Relic bounds each
  query's time. Lapilli can't be made to ask more than the period's chunks.
- **A condition's author names a facet that holds something private**
  (a user's email): its values become labels in Lapilli's report and, in
  serve, its ledger, as New Relic's own incidents and charts carry them.
  The docs of step 1 say so, and `--redact` gives them aliases in a report
  shown outside, as it does every label value.
- **A condition's query tries to break out of its clauses** with a comment,
  an unclosed string or a backtick: the lexer reads the whole query or
  refuses it, and the rebuilt query has no comment and every string closed.
  A word with a letter or digit outside ASCII is refused too (`ſINCE`
  lower-cases to itself, and New Relic may take it for `SINCE`).
- **A stand-in host** (a DNS answer, a proxy) can't be reached: the
  allowlist is of names, over https, without redirects.

## Alternatives

- **Judge from `NrAiIncident` only, as today.** It says what fired, not
  what a change would fire. It stays for what can't be replayed.
- **Replay from `NrAiSignal`.** New Relic writes one event for every
  window of every signal of every NRQL condition, "immediately after each
  aggregation window is aggregated and evaluated", with the value it
  evaluated (`signalValue`), what it dropped as late or early
  (`lateEventDropCount`, `earlyEventDropCount`), and, for anomaly
  conditions, the deviations it saw (`numberOfDeviations`). That is the
  evaluator's own view, late data and all: a replay of a threshold or a
  duration changed on it would be exact. It can't replay a changed query
  or window, which a pull request may change; it is an event a window a
  signal, of some thirty attributes, far more to read than the query's
  answer; and how long it is kept isn't documented. Step 3 reads it as
  the replay's check, and asks the maintainer whether to replay threshold
  changes from it.
- **Translate NRQL into PromQL** and replay it as a PromQL rule. NRQL's
  conditions read events, which PromQL has no form for, and the
  evaluation (gap filling, loss of signal, closing) isn't Prometheus's
  either.

## Tests

No account is needed for any of them; what an account settled is in
"Checked on an account", and the tests hold the replay to it.

- **The evaluator** (`internal/nrql`), table tests from the documentation's
  own examples: event flow at a 1-minute window and 3-minute delay; "at
  least once in 5 minutes" closing after five non-breaching minutes,
  backdated; each incident dated as an account's were, and the last
  windows of a signal under event flow left unevaluated, as there;
  `NONE` resetting
  the duration, `STATIC` and `LAST_VALUE`
  filling only gaps a later point closed; loss of signal closing then
  opening; the time limit; two terms at once; a new signal's delay.
- **The lexer**: a table of the documentation's query examples, a fuzz
  test (`FuzzNRQL`) that it never panics, that what it rebuilds has no
  comment and closes every string, and that Lapilli's clauses are always
  the last tokens; a golden file of the history queries built from a set
  of made-up conditions.
- **The readers**: a NerdGraph answer and a Terraform plan of the same
  made-up conditions read to the same rules; every reason for not
  replaying, one condition each.
- **A stand-in NerdGraph** in `internal/alarmtest`, beside the clouds',
  answering the two documents as the documentation shows: pages and
  cursors, a chunk's answer by facet and bucket, 429 with `Retry-After`,
  `errors`, an answer past 16 MiB, a redirect. Through it, `lapilli
  verdict` end to end: a golden report, a `--check-replay` against
  `newrelic.jq`'s output of the same incidents, and a `--compare` of two
  Terraform plans.
- **Security**: the key never in argv, a log, an error or a report; hosts
  off the list refused before a request; no document has a mutation; the
  NRQL sent for a condition whose name, facets and query hold every
  character NRQL treats specially.
- Goldens are written at `TZ=UTC` and pass at `TZ=Asia/Seoul`; nothing is
  decided by elapsed time; no Docker.

## Steps

**Step 1, this Run** (some 4,500 lines, tests included): `lapilli verdict`
replays New Relic's static NRQL conditions.

1. `internal/nrql`: the lexer, the query check and rebuild, the
   `Condition` type and `Evaluate`.
2. `internal/rules`: `newRelicConditions` from NerdGraph's answer and,
   through `terraformRules`, from a Terraform plan; `Rule.NRQL`; `Unseen`
   and `Unsupported` as above; `rules.WithNewRelic`.
3. `internal/source`: `NerdGraph`, the client of the two documents, with
   the key file, the host allowlist, the bounds and the waits;
   `AlarmsKind` taking a NerdGraph URL as `AlarmsNewRelic`.
4. `internal/replay`: `WithNewRelic`, and `replayRun` taking a rule with `NRQL`
   to `nrql.Evaluate`.
5. `internal/verdict`: `ReplayedAlarm`, `AlarmHistory` by ID and severity,
   `WholeAlarms` leaving these out, the new `UnseenText`s.
6. `cmd/lapilli`: `--newrelic URL`, `--newrelic-key-file FILE`,
   `--newrelic-requests N`; `--alarms` taking `--newrelic`'s URL;
   `--firings` tied by ID; serve refuses a New Relic `--alarms` until step
   2, saying so.
7. Docs: [limits.md](../limits.md) ("Cloud alarms and other tools": New
   Relic's static conditions replayed, the rest listed and judged),
   [cloud-alarms.md](../cloud-alarms.md) ("Other monitoring tools"),
   [verdict.md](../verdict.md) (a section beside "Rules kept in
   Terraform"), [recipes/firings/README.md](../../recipes/firings/README.md)
   (the tie); CHANGELOG under `[Unreleased]`.

Not in step 1: serve, sweeps, near misses, `--room`, pull request
backtests, sliding windows, `NrAiSignal`, anomaly and outlier conditions,
another account's data, writes.

**Step 2, built so far**: `lapilli serve` reads `--alarms` of New Relic
every `--alarms-every` and replays the conditions in its hourly runs, within
its bounds and `--timeout`, paced by `--newrelic-requests`
(`serve.Config.NewRelic`, `--newrelic`, `--newrelic-key-file`, which serve
refuses at its start as `lapilli verdict` does); the copied history is tied
as in "The history tie"; a New Relic condition's ledger document is read
again without an account (`rules.NewRelicDocs`), so no new kind of data is
kept; the chart (`newrelic.url`, `newrelic.tokenSecret`,
`newrelic.requests`); `lapilli preflight`'s allowlist (`POST` of the two
documents, an `API-Key` header) and estimate (`beside`: `newrelic`); and the
`Unsupported` and `Unseen` texts in the web UI in English, Korean, Japanese
and Spanish. In serve, sweeps, near misses, the room of a catch,
suggestions and a change proposal say "Not yet for New Relic's conditions"
and ask nothing of New Relic; a condition is never written. **Left of step
2**: the backtest action's inputs; `Bounds`, `WithBound` and `ValueOf` for
sweeps, near misses and `--room`; `evaluationType` and `closeCause`.

**Step 2, as first written**: `lapilli serve` reads `--alarms` of New Relic every
`--alarms-every`, replays in its runs and ties the copied history; chart
values (`newrelic.url`, the key's Secret); `lapilli preflight`'s allowlist
and estimate; the backtest action's inputs; `Bounds`, `WithBound` and
`ValueOf` for sweeps, near misses and `--room`; the `Unseen` texts in the
web UI in English, Korean, Japanese and Spanish. Also `evaluationType` and `closeCause` in `--check-replay`
(put off from step 1, whose `newrelic.jq` writes the firings it did): either
two optional keys in the recipe's lines (`closed`, `evaluation`), read by
`firing.Firing` and printed by the check, after checking that `lapilli
serve`, an older one too, takes them through `put.sh`; or `--check-replay`
asking `NrAiIncident` itself. Not as labels: `lapilli serve` ties copied
history by its labels, so a new one changes its ties.

**Step 3**: `NrAiSignal` as the replay's check (`--check-replay` beside
it): windows where the replay's value differs from `signalValue`, the late
and early drops, and for each rule how far its replay is from what New
Relic evaluated, beside the `arrival` text.
With that measured, sliding windows.

**Step 4, if the maintainer wants it**: changes (decision 9).

## Decisions

The proposal asked ten questions; each was accepted as proposed on
2026-12-14. Three points it didn't settle were decided the same day, as
building began (11 to 13).

1. **Flags.** `--newrelic URL` (the history, as `--loki` is for LogQL) with
   `--newrelic-key-file FILE`, conditions read from files beside it, and
   `--alarms SOURCE=URL` with the same URL for the conditions the account
   holds, named for the copied history; `--newrelic-requests N`. One account
   a run in step 1.
2. **`Rule.Cloud` is `newrelic`**, so that the listing, the tie and serve's
   handling of a cloud's alarms apply as they are; its comment says "a
   cloud's or a monitoring tool's".
3. **ROADMAP's "features for one cloud that the others can have but
   don't".** The reader and history seam (`Rule.NRQL`, `WithNewRelic`) is New
   Relic's, since NRQL is; Datadog's metric monitors replayed against its
   query API are a ROADMAP line of their own, designed when someone asks.
4. **The warning term's `severity` is `warning`**, the term's own priority,
   and the tie takes a recorded `warning` or `high` for it. An account
   writes `warning`; `high` stays taken, for a history copied otherwise.
5. **An empty window doesn't count towards closing.** Under `NONE` an
   incident stays open over a gap until non-breaching data, loss of signal
   or the time limit closes it; step 3 checks it against `NrAiSignal`,
   whose `event` says which windows had a value.
6. **Sliding windows aren't replayed** until `NrAiSignal` shows how the
   threshold duration counts them; the documentation's two pages also
   disagree on which of `TIMESERIES` and `SLIDE BY` is the window.
7. **Loss of signal is replayed by the data's time** and marked
   `signal-loss`.
8. **Another account's data (`dataAccountId`) isn't replayed** in step 1;
   later, `--newrelic` given once for each account, and a condition replayed
   when its data account is one of them.
9. **Nothing is changed in New Relic.** If wanted later, as
   [alarms.md](alarms.md) changes a cloud's alarm: only a condition kept
   nowhere else (not in a Terraform plan Lapilli read), only its terms'
   `threshold` and `thresholdDuration`, through
   `alertsNrqlConditionStaticUpdate`, which changes only the fields given;
   read again before and after, undone the same way; never
   `alertsConditionDelete`; a person's approval first. The key would then
   need a user who may write, which is a reason to wait for someone to ask.
10. **Days past retention**: the rule is replayed from the first day kept,
    marked `retention`, that day found by `min(timestamp)` per type rather
    than by a retention API: which NerdGraph field says a type's retention
    wasn't found in the documentation read. On an account `min(timestamp)
    AS 'lapilli_first'` answers milliseconds under its alias.
    `dataManagement.retentions` lists namespaces with their least and most
    days (custom events 1 to 30, APM 1 to 8), not the days kept, and names
    none for `NrAiSignal` or `NrAiIncident`.
11. **An incident is dated by its data, as New Relic dates one.** Its
    close is backdated, as documented, to the start of the first window of
    the recovery period. Its open is dated the same way, as an account
    showed (`NrAiIncident`'s `openTime`, 2026-12-22): "for at least" at the
    end of the threshold duration's last window, "at least once" at the
    start of the window that breached, a three-minute "at least once" of
    one-minute windows too. Event timer, `STATIC` and `LAST_VALUE` dated
    theirs as event flow does. The open event itself came a window and the
    delay on, and about a minute more. The replay was first built to open
    at the window's end plus the delay, so that a close backdated before
    it was clamped to it; beside that account's history it came two
    minutes after every "for at least" open and three after every "at
    least once", and 25 of 35 firings were alike. Dated by the data, it
    opens with them, and nothing closes before it opens.
12. **A changed condition ends its open incidents at the change**, as New
    Relic closes them with `closeCause` `CONDITION_MODIFIED`
    ([how alert events are closed](https://docs.newrelic.com/docs/alerts/alert-event-management/how-alert-condition-events-are-closed/)),
    and counting starts afresh: `--rules FILE@TIME` versions whose
    definition differs. An unchanged condition carries over, renamed or
    moved to another policy too: it is told by its ID and priority.
13. **`EXTRAPOLATE` and `WITH TIMEZONE` stay in the history query**, as the
    condition has them. A query with any other clause this note doesn't
    list isn't replayed, and says which.

## Checked on an account

On 2026-12-22 a free account (US region) was given six hours of custom
events and a dimensional metric, then 70 minutes and 20 minutes of live
ones on a schedule, and 13 conditions to evaluate them: averages,
`percentile`, `count(*)` under `STATIC` fill, `max` under `LAST_VALUE`
with a 10-minute time limit, `apdex`, event timer, a metric, a `r'...'`
pattern in `WHERE`, two terms on one condition, "at least once" over
several windows, two-minute windows, and gaps filled.
`recipes/firings/newrelic.sh` copied what fired, and `lapilli verdict
--check-replay` set the replay beside it: of 36 incidents, all 36 alike,
each with the same start and end to the second, the four New Relic left
open open in the replay too. That took three changes: `apdex` read as its
score, where the replay refused it; incidents dated by their data
(decision 11), without which 25 of the first 35 were alike; and under
event flow a window evaluated only once a later point came, without which
the replay closed two incidents whose last recovery windows New Relic
never evaluated.

What each question had as its answer:

- `results` gives every bucket of every facet; `percentile` and `median`
  under an alias are objects of one key, and `apdex` an object of its
  score and counts, which the replay at first refused (`apdex` is now read
  as its score).
- Two aggregates with `FACET` and `TIMESERIES` answer both; `RAW` takes
  both, answering in `rawResponse` only; `LIMIT MAX` with `TIMESERIES`
  holds.
- Windows start on multiples of `W` since 1970, `SINCE` and `UNTIL` in
  milliseconds are taken.
- `valueFunction` is gone; a page holds 50 conditions.
- A faceted incident's `targetName` and `tags.<facet>` hold the facet's
  value; `priority` is `warning`; `event` is `open` and `close`, lower
  case.
- `min(timestamp)` answers milliseconds under its alias.
- After the time limit closes an incident, one still breaching opens again
  a whole threshold duration later.
- `r'...'` is taken; `\'` escapes the quote in it and in other strings, as
  the lexer reads it; New Relic refuses a double-quoted string too.
- An incident is dated by its data, as above (decision 11).
- Under event flow, a window waits for a point past its end and delay; a
  signal's last windows are never evaluated.

Still open, which this account couldn't show:

- Whether `STATIC` fill, like `LAST_VALUE`, is limited to two hours (or
  the threshold duration): only a gap longer than that would tell, and the
  replay limits both.
- `NrAiSignal`'s and `NrAiIncident`'s retention: the account's
  retention list names neither, and a new account holds no older events.
- Cadence, sliding windows, loss of signal timed by arrival, and another
  account's data were not tried.

## Sources

New Relic's documentation, read on 2026-12-14:

- [Create NRQL alert conditions](https://docs.newrelic.com/docs/alerts/create-alert/create-alert-condition/create-nrql-alert-conditions/): syntax, the clauses a condition can't have, `NULL` and zero, evaluation resets, windows, sliding windows.
- [Alert conditions](https://docs.newrelic.com/docs/alerts/create-alert/create-alert-condition/alert-conditions/) and [streaming alerts: key terms](https://docs.newrelic.com/docs/alerts/create-alert/fine-tune/streaming-alerts-key-terms-concepts/): window, delay, timer, gap filling, loss of signal.
- [Choose your aggregation method](https://docs.newrelic.com/docs/alerts/create-alert/fine-tune/choose-your-aggregation-method/): event flow, event timer, cadence.
- [Set thresholds](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/set-thresholds-alert-condition/), [how alert events are closed](https://docs.newrelic.com/docs/alerts/alert-event-management/how-alert-condition-events-are-closed/), [glossary](https://docs.newrelic.com/docs/new-relic-solutions/get-started/glossary/) (degradation and recovery periods).
- [Anomaly detection](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/anomaly-detection/), [outlier detection](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/outlier-detection/), [predictive alerts](https://docs.newrelic.com/docs/alerts/create-alert/set-thresholds/predictive-alerts/), [APM metric conditions](https://docs.newrelic.com/docs/alerts/create-alert/create-alert-condition/classic-alert-builder/apm-metric-alert-conditions/), [cross-account conditions](https://docs.newrelic.com/docs/alerts/create-alert/create-alert-condition/cross-account-alert/).
- [Alert event attributes](https://docs.newrelic.com/docs/alerts/create-alert/condition-details/alert-event-attributes/) (`NrAiIncident`) and the [attribute dictionary for `NrAiSignal`](https://docs.newrelic.com/attribute-dictionary/?event=NrAiSignal).
- [NerdGraph: NRQL conditions](https://docs.newrelic.com/docs/apis/nerdgraph/examples/nerdgraph-api-nrql-condition-alerts/), [loss of signal and gap filling](https://docs.newrelic.com/docs/apis/nerdgraph/examples/nerdgraph-api-loss-signal-gap-filling/), [introduction](https://docs.newrelic.com/docs/apis/nerdgraph/get-started/introduction-new-relic-nerdgraph/) (endpoints, `API-Key`), [NRQL tutorial](https://docs.newrelic.com/docs/apis/nerdgraph/examples/nerdgraph-nrql-tutorial/) (`timeout`, `results`), [usage limits](https://docs.newrelic.com/docs/apis/nerdgraph/nerdgraph-usage-limits/).
- [NRQL rate limits](https://docs.newrelic.com/docs/nrql/using-nrql/rate-limits-nrql-queries/), [NRQL clauses and functions](https://docs.newrelic.com/docs/nrql/nrql-syntax-clauses-functions/), [NRQL introduction](https://docs.newrelic.com/docs/nrql/get-started/introduction-nrql-new-relics-query-language/), [sliding windows](https://docs.newrelic.com/docs/nrql/using-nrql/create-smoother-charts-sliding-windows/), [chart types](https://docs.newrelic.com/docs/query-your-data/explore-query-data/use-charts/chart-types/) (a raw answer's shape).
- [Query metric data](https://docs.newrelic.com/docs/data-apis/understand-data/metric-data/query-metric-data-type/), [manage data retention](https://docs.newrelic.com/docs/data-apis/manage-data/manage-data-retention/).

New Relic's code:

- [`newrelic_nrql_alert_condition`](https://registry.terraform.io/providers/newrelic/newrelic/latest/docs/resources/nrql_alert_condition) (Terraform provider docs, `website/docs/r/nrql_alert_condition.html.markdown`).
- [newrelic-client-go](https://github.com/newrelic/newrelic-client-go): `pkg/alerts/nrql_conditions.go` and `pkg/alerts/types.go` (the fields and enums NerdGraph's schema has), `pkg/nrdb/types.go` (`results`, `rawResponse`).

Where the documentation disagrees with itself: the window's longest (120
minutes on the create page, six hours on the streaming page, 21,600
seconds in Terraform), where the replay takes any window a condition read
has; which of `TIMESERIES` and `SLIDE BY` is the window (decision 6); and
the warning priority's name (decision 4).
