# Replaying rules written in LogQL

Status: built, for v0.28.0 (see "As built"), on v0.27.0. Under
[GOVERNANCE.md](../../GOVERNANCE.md) a change to how a firing is found needs
a design first; this adds rules a replay finds firings for, and a kind of
history it reads them against, and judges every firing as before. Nothing
new is kept in the ledger but where a document of rules came from. Written
down beside the build, as one pull request, as
[states.md](states.md) was, and waiting its week there.

What it says of Loki and Grafana was measured against Loki 3.7.9 and
Grafana 13.3.1 run in Docker, with Prometheus 3.5.0 keeping what they fired
(the answers quoted are their own), and is kept as test data.

## Why

Many teams alert on logs as well as metrics: errors counted in the last five
minutes, a latency pulled out of a log line. Two places run such rules:

- **Grafana alert rules on a Loki data source.** The same rules Lapilli
  replays when their queries are PromQL, with LogQL in their place.
- **Loki's ruler.** Prometheus's rule format, groups of `alert:`, `expr:`,
  `for:`, with LogQL in `expr`, evaluated by Loki itself. It sends to
  Alertmanager, and, with `remote_write`, writes `ALERTS` to a Prometheus,
  as Prometheus does (seen on 3.7.9).

Neither was replayed. How each was read in v0.26.0:

- A Grafana rule whose condition reads Loki was read as if its queries were
  PromQL, and asked of `--prometheus`. Prometheus refuses most LogQL
  (`|=` doesn't parse), and the rule was "query failed". Some LogQL is also
  PromQL: `count_over_time({app="shop"}[5m])` is a range selector to
  Prometheus, matching no series, so such a rule was replayed as never
  firing, wrongly and without a word. A rule whose condition reads
  Prometheus, with a Loki query beside it, was replayed in part, as states.md
  says (F6); it is replayed whole now (section 2).
- A Loki ruler's rule file given to `--rules` reads as a Prometheus rule
  file, and its LogQL went to Prometheus the same way. There was no way to
  say a file was Loki's.
- SQL and the other data sources: as Loki.

ROADMAP.md asks for Loki and SQL. This does Loki and leaves SQL out
(below).

## What a LogQL rule is, to a replay

LogQL has two kinds of query. A log query (`{app="shop"} |= "error"`)
returns log lines; a metric query (`sum(count_over_time({app="shop"}
|= "error" [5m]))`, `rate`, `bytes_over_time`, `quantile_over_time` over an
`unwrap`, `absent_over_time`, `sum by`, comparisons) returns numbers, a
series a label set, exactly as PromQL does. Only metric queries alert: Loki's
ruler refuses a log query, and Grafana can't reduce one.

Loki answers `/loki/api/v1/query_range` in Prometheus's shape: a matrix,
each series its labels and `[time, "value"]` pairs, and an evaluation at
each step from `start` to `end`, both in. Measured on 3.7.9: a range query's
value at a step is the instant query's at that time, to the digit, for
`count_over_time`, `rate`, `max_over_time` over an `unwrap`, and a
comparison. So a LogQL metric query replays as a PromQL one does: asked at
each evaluation, its series are the alerts whose condition held. What a
replay does with that, `for`, `keep_firing_for`, Grafana's states, is
already the engine's, and unchanged.

What differs from Prometheus, all measured:

- Errors are plain text, not JSON (`parse error at line 1, col 28: syntax
  error: unexpected $end`, HTTP 400), and a log query answers
  `resultType: streams`.
- A point's time is written to the millisecond (`1794431717.24`). It is
  read as written: read as a float64 and multiplied, it was up to 128ns off,
  and a point off by that was dropped as not on its step; at Grafana's steps
  over three hours (1.146s for 3.5h, 1.31s for 4h, 1.637s for 5h, 2.291s for
  7h, 2.619s for 8h, 7.855s for a day) half to three in four of the points
  a real Loki answered were lost. Prometheus's times are read the same way.
- Loki counts a range's series over the whole range, and refuses one with
  more than its `max_query_series` (500 by default): "maximum number of
  series (500) reached for a single query; consider ... reducing the time
  range". The range is asked again in halves, on its own grid, down to a
  single evaluation, as the ruler asks; a single evaluation with more
  series fails in the replay as in the ruler. Mimir's limit
  (`max_fetched_series_per_query`, "the query exceeded the maximum number
  of series") counts series over the range the same way, so a Prometheus
  path to a Mimir is halved alike. Where series come and go, a replay asking a long
  range can be refused where the ruler, asking an instant, isn't; then the
  halves answer.
- Grafana's data source proxy takes only GET for Loki (`non allow-listed
  POSTs not allowed on proxied loki datasource`, 403). Every request to Loki
  is a GET.
- Loki puts a range's points on whole multiples of its step since the Unix
  epoch, the first at or before `start` and the last at or after `end`
  (from 471 every 5s it answered 470 to 770); Prometheus puts them at
  `start` and every step after. A group Loki runs 11s into its minute is
  replayed at 11s past each minute: asked of Loki every 10s, its points
  would all fall on the minute's tens, and none on 11. So a range off its
  step's grid is asked at the greatest step dividing both the step and how
  far off the grid it starts (1s, there), and only its own points kept;
  a request stays within Loki's 11,000 points by covering less of the
  period.
- Loki adds labels of its own to what a rule returns (`service_name`,
  `detected_level`, from Loki 3), in its alerts as in the replay.
- There are no subqueries in LogQL. What Lapilli asks Prometheus as one
  (Grafana's reduces over a range query, and the question of whether a
  query had returned anything the day before) is worked out another way
  (below).

## 1. Loki's ruler

New flags, for `verdict` and `serve`:

- `--loki URL`: a Loki's API, which rules written in LogQL are replayed
  against: Loki, or anything serving its query API. `--loki-token-file`
  sends a bearer token, read again for each request; `--loki-tenant` sends
  `X-Scope-OrgID`, for a Loki with tenants and no gateway to set it.
- `--loki-rules PATH`: Loki ruler rule files, or a directory of them, as
  `--rules` takes Prometheus's; repeatable for `verdict`, one for `serve`,
  which reads it again every minute.
- `--loki-loaded-rules`: the rules the Loki at `--loki` holds, from its
  ruler's API.

Either goes beside any other source of rules, or alone, as `--alarms`
does: a team has Prometheus rules and Loki rules, and one verdict should
judge both. `verdict` needs `--prometheus` only for what reads metrics:
Prometheus rules, `--impact`, `--alerts`, and `--check-replay`, which reads
what Loki's ruler fired from where its `remote_write` sends `ALERTS`.
`serve` always needs it, with Loki's rules alone too: it checks the replay
against what really fired, and reads the impact and the scrape intervals
there, every hour. A token sent to `--loki` over plain http is warned of, as
`--grafana`'s is.

**Read as Loki holds them.** Loki's ruler has two APIs. Its
configuration API, `/loki/api/v1/rules` (YAML, a namespace to its groups,
Cortex's shape), says each rule as Loki holds it: its expression as
written, `for`, labels and annotations. Its Prometheus-shaped
`/prometheus/api/v1/rules` (JSON) says where each group runs
(`lastEvaluation`), with each expression written again by LogQL's printer.
`--loki-loaded-rules` reads the rules from the first, through the same
reader as `--ruler` reads Mimir and Cortex, a document a namespace; and
where each group runs from the second, matched by namespace (the `file` it
says) and group name.

**What Loki drops.** A rule file with a group's `query_offset` and a rule's
`keep_firing_for` loads in Loki 3.7.9 without a word, and neither API says
them again: Loki's own rule format hasn't them. Measured, Loki runs the
rule without them: what a rule with `keep_firing_for: 1m` and one in a
group with `query_offset: 30s` fired was alike, to the evaluation, to their
replay without them; with them, the first would have fired a minute longer
each time, and the second half a minute later. So a rule read from a Loki
ruler's files is read without either, and `verdict` and `serve` say which
rules had them. What its API gives is trusted as Loki holds it: should a
Loki honour them, its API would say them, and they would be replayed.
`verdict` and `serve` read both alike, from the documents the ledger keeps.

**Where a group runs** is Prometheus's hash of the group's name and the
path Loki loaded it from, which no one outside Loki knows; the rules API
says it as `lastEvaluation`, as for `--loaded-rules` (states.md, section 5).
It is a fact about the ruler now, not about the rules: kept beside them,
read again each time the rules are, and put on each Loki ruler rule when it
is replayed, by namespace and group (`Replaying.Places`). A group the API
doesn't name is replayed on the grid. Rules read from files (`--loki-rules`)
are placed by the ruler's API too, by the group's name alone, as a file
has no namespace: where the one group of that name last ran, when the
file gives the same interval (`rules.Listing`, states.md, section 5); no hash layout is taken from Loki's listing, whose `file` is the namespace, not the path Loki hashes; a
name in two namespaces, or none, is replayed on the grid, and the run says
so. A placed group of Loki's, read from files or its API, is replayed from
its last evaluation before the period, so a firing on when the period
starts is seen (states.md, section 5).

**A rule knows it is LogQL.** `rules.Rule.Logs` says which Loki a rule's
queries are asked of: `loki` for `--loki`; for a Grafana rule, the uid of
its Loki data source (section 2); empty for PromQL. A document of rules
read from `--loki-rules` or `--loki-loaded-rules` says so too
(`rules.Doc.Logs`: `loki-file` and `loki`), and the ledger keeps it in the
version's list of documents, beside the namespace it already keeps there: a
JSON field in a column that is JSON, so no migration. A ledger read by an
older `lapilli` would read such rules as PromQL; a ledger isn't meant to go
back a version. A Loki ruler rule's key has `Logs` in it, so a rule moved
from Prometheus to Loki with the same text is a new rule.

**Its name.** A Loki ruler's rule sharing a name with another rule is told
apart with `loki:` before its namespace and group (`HighErrors
[loki:prod/api]`), and `serve` carries its name from one version to the
next by an identity with `Logs` in it: someone who may write rules to a
Loki can't write one that the ledger counts as a Mimir rule of the same
namespace, group, name and labels. No other rule's name or identity
changes.

**Changing it.** As built for v0.28.0, Lapilli wrote neither to Loki nor
to a Loki's rule files: a change proposed for a Loki ruler's rule, with its
backtest against Loki, was for a person, and never taken for `--ruler`'s,
whose namespace may have the same name. From v0.70.0 a rule read with
`--loki-loaded-rules` is changed through Loki's ruler's API where
`--changes-in` names its namespace as `loki:NAMESPACE`, on a path of its
own, `loki` ([rulers.md](rulers.md#lokis-ruler)); one read from its files
is still for a person ("it is from a Loki ruler's rule files, which
Lapilli doesn't write").
Their document's `API` stays false, as a Mimir's do: it says the document is
Prometheus's JSON rules API answer, which it isn't. An agent's `compare`
keeps a changed Loki rule Loki's: in its namespace, where its group runs,
asked of Loki, and run as a file's is, without `keep_firing_for` and
`query_offset`.

## 2. Grafana's rules on Loki

**Which data sources are Loki.** A rule's queries name data sources by
uid. With `--grafana`, Lapilli reads each one the rules name, as it already
reads some for their scrape interval (`GET /api/datasources/uid/UID`, which
a Viewer's token reads), and keeps its type: `loki` is Loki. A data source
whose type is known to speak PromQL is replayed against `--prometheus` as
before: `prometheus` (Prometheus, Thanos, Mimir, Cortex and Google Cloud's
managed Prometheus), `grafana-amazonprometheus-datasource`,
`grafana-azureprometheus-datasource`, `victoriametrics-metrics-datasource`
and its id before v0.12.0, `victoriametrics-datasource`; and those
`--grafana-promql-types` names.
A rule whose condition reads any other type that Grafana names is listed:
"its condition reads a mysql data source: only PromQL and LogQL are
replayed". A data source that can't be read is taken as before, as PromQL.
Without `--grafana` (Grafana's rules from provisioning files), a query whose
model says `datasource.type: loki`, as Grafana's editor writes, is Loki; any
other is taken as PromQL.

**Where Loki is asked.** Through Grafana's data source proxy,
`GET GRAFANA/api/datasources/proxy/uid/UID/loki/api/v1/query_range`, with
the token that reads the rules. It is the Loki, the tenant and the
credentials Grafana itself asked when it evaluated the rule, whatever the
data source's URL and headers are, none of which the API shows (the URL is
as Grafana sees it, inside its own network; the tenant header's value is a
secret). Measured: a Viewer's token may ask it, by GET. Without
`--grafana`, a Grafana rule on Loki is asked of `--loki`, and is listed
without either.

**One kind a rule, and a query beside it.** A rule whose condition reads
both a Prometheus and a Loki data source is listed ("its condition reads
Prometheus and Loki together"): the condition is evaluated over one history.
A rule whose condition reads Prometheus, with a Loki query beside it (one
the condition doesn't read, whose values an annotation shows), is replayed
whole: the Loki query is asked too, to know when it returned nothing, which
Grafana takes as the rule's no data (states.md, F6), and the rule's history
is in two places (below).

**A rule's history in two places.** The condition is replayed against the
rule's own history, `--prometheus`. A query beside it, on a Loki data
source, is asked through that data source's proxy, as a rule on Loki is, with
a history of its own. A rule has one history of its own (`Rule.Logs`, the
Loki a condition reads, or none) and, for the queries beside the condition,
`Graph.Aside`: a ref of its queries to the uid of the Loki it is on. What it
needed:

- **The queries.** Read as Grafana's Loki data source asks them (below):
  an instant query as a value at each evaluation; a range query as an ask
  of whether a point is in its window (`Ask` with `Logs`, `Classic`, and the
  reducer `present`), as the condition of a rule on Loki asks it. A query
  that can't be asked (a log query, which returns lines; one Grafana can't
  run; a step finer than a replay asks) is left as a query on another data
  source, as before: the rule is replayed in part and says so.
- **An asker of its own for each Loki**, beside the rule's. The requests of
  a rule are planned before they are asked, so that rules share them
  (`shared`); the queries beside the condition are planned against the
  Loki's own asker, numbered as a Grafana Loki data source is, so a rule on
  that Loki and one beside it share an answer. Run, Plan and the
  backtest port's pace count them by the Loki they go to (`By`:
  `grafana/UID`).
- **The history of each ask.** Each query is asked of the history it is on:
  the rule's for the condition's, the Loki's for a query beside it. The day
  before (no data or no history, below) is looked through in the history of
  the query, in LogQL where it is a Loki's.
- **What no data and failures mean for it.** A query beside the condition
  that returns nothing is NoData as any query is, once it has returned
  something. One that fails is not known, as a query outside the condition
  of a rule on Prometheus is, and the rule says so (`Failed`). One a Loki
  refuses as written (400) is not taken as no data, as a Prometheus one is:
  see Builder's decisions. The rule isn't replayed when there is no Loki to
  ask; without `--grafana` or `--loki` its Loki queries are left as queries
  on another data source, and the rule is replayed in part.

**Queries, as Grafana's Loki data source asks them**, measured through
`/api/v1/eval` and Loki's own log of what it was asked:

- `queryType: instant` (the model's, else the query's): Loki's instant
  query, at the end of the query's window (`relativeTimeRange.to` before
  the evaluation).
- `range` (Loki's default, and a model without `queryType`, as alert
  queries stored before it had one were, whatever an `instant: true`
  beside it says: measured, a point a second): from `from` before the
  evaluation to `to` before it, every step, both ends in. The step is the
  model's `step` when it has one (`15s`, or seconds alone, `7`), times its
  `resolution`, with no floor (15s at resolution 2 gave points 30s apart);
  otherwise the query's `intervalMs` (1s when not set) times its
  `resolution`, and at least the window over 11,000, rounded up to the
  millisecond: 1s for 10 minutes, 1.964s for six hours. A resolution is 1
  to 5, or 10; any other is 1. `maxDataPoints` doesn't come into it (100
  asked 1s points of ten minutes). The points fall on whole multiples of the
  step since the Unix epoch (`…866172` for 1.964s).
- Macros: `$__auto` is the step for a range query and the window for an
  instant one (`1s`, `300s`); `$__interval` is the query's interval, its
  `intervalMs`, not its step, `$__interval_ms` in milliseconds (at a step
  of 10s, Grafana counted `[$__interval]` over 1s);
  `$__range`, `$__range_s` and `$__range_ms` the window (`300s`, `300`,
  `300000`). Loki's data source has no `$__rate_interval`. What Grafana
  13.3.1 asked a real Loki through `/api/v1/eval` is kept as testdata
  (`internal/rules/testdata/grafana-13.3.1-loki-eval.json`).
- A log query is listed: "query A is a log query, which returns log lines,
  not numbers".

**Reduces over a range query.** Grafana reduces the window's points to one
number for each series. Over PromQL, Lapilli asks Prometheus for that number
as a subquery. LogQL has no subqueries, so the replay asks Loki for the
query's points at Grafana's step over the stretch it replays, the window
before it included, and reduces each evaluation's window itself, with
Grafana's reducers (`last`, `mean`, `min`, `max`, `sum`, `count`), on the
same points Grafana reduced. A series with no point in a window has no
value there, as with Grafana. At a 1s step a day is 86,400 points a series;
the evaluations are worked out a batch at a time, each batch's points
(10,000 and a window's) asked for and reduced before the next, so what is
held is a batch's, not a day's. A window over three hours is asked at its
own step, as Grafana does.

**A step too fine.** Grafana asks one window an evaluation, which Loki
allows up to 11,000 points; a replay asks every window of the period. At a
step of a millisecond (a query's own `step: 1ms`, or `intervalMs: 1`) that
was 86.4 million points a series a day, held at once: one such rule made
`serve` run out of memory. A reduce whose step is under a second
(`rules.LokiLeastStep`) isn't replayed, and says its step: "query A asks
Loki for a point every 1ms: a replay asks no finer than every 1s (86,400
points a series a day)". Its step isn't changed to fit: the replay would
reduce other points than Grafana did.

**A query Grafana can't run** isn't replayed as if it ran, and says so: a
range over Loki's 11,000 points (a step of its own of a second over thirty
days, 2,592,000 points a window, which Loki refuses, so the rule errs at
every evaluation in Grafana; the replay asked 1,802 requests and allocated
9 GB for an hour of one series); a step Grafana can't read
(`pkg/components/gtime`: a number rather than text, `1.5` with no unit, a
step in months or years); a `queryType` other than range or instant. With
both bounds, a reduce asks at most 11,000 points a window and a second a
point: at the edge, a step of 1s over three hours, an hour of one series
is 11 requests, 14,581 points and 29 MB. A Loki ruler's rule is an
instant query an evaluation, a point a series a step on Lapilli's side
however wide its range selector; what that costs Loki is what the ruler
costs it, an evaluation at a time.

**Classic conditions over Loki.** Over Prometheus their reducers are worked
out by subqueries (states.md, section 2). LogQL has none, so for a classic
condition on a Loki range query the replay reads the points of the range
query Grafana's evaluation reads (as for a reduce, above) and works each
window's reducer out in Go: `rules.ClassicReduce`. Two copies of the twelve
reducers, then: the Prometheus path is kept as measured against a real
Grafana, and a test (`TestClassicLokiAgreesWithPrometheus`) runs the same
points through both, over a Prometheus stand-in that answers the subqueries as
PromQL defines them, and wants the same states for every reducer, every
evaluator and each operator joining conditions. Each choice follows Grafana
13.3.1 (`pkg/expr/classic`), and `TestClassicReduceAsGrafana` holds the
reducers to Grafana's own tests of them (`reduce_test.go`) and to what its
code does where those say nothing:

- **Reducers** (`reduce.go`, `reducer.Reduce`, with `nilOrNaN` and
  `calculateDiff`): a series with no point reduces to none. `avg`, `sum`,
  `median` and `count_non_null` leave NaN out, and are none when no point is
  a number (`count_non_null` when none is counted). `count` counts every
  point, NaN too, and is never none. `min` and `max` start from
  `math.MaxFloat64` and `-math.MaxFloat64`, so a series of `+Inf` alone has
  a `min` of `MaxFloat64`: kept as Grafana has it. `last` is the newest
  number. `median` is the middle of the sorted numbers, the mean of the two
  in the middle when there is an even count. `diff`, `diff_abs`,
  `percent_diff` and `percent_diff_abs` (`calculateDiff`) take the newest
  number and, when it isn't the series' first point, the oldest number; a
  newest number that is the first point alone is 0, whatever it is; with
  NaN before it, the oldest number can be itself, whose percent diff is NaN
  when it is 0. The Prometheus path says 0 there (it knows a window holds
  one number, not where): one difference left, for a window whose only
  number is a 0 that isn't its first point.
- **Evaluators** (`evaluator.go`, `thresholdEvaluator.Eval`,
  `rangedEvaluator.Eval`, `noValueEvaluator.Eval`): none meets every
  comparison but `no_value`; NaN is a value, meeting `ne` and no ordering;
  the ranges, either way round. (`rules.ClassicCond.Pass`, shared with the
  Prometheus path.)
- **Conditions and operators** (`classic.go`, `ConditionsCmd.Execute`,
  `executeCond`, `compareWithOperator`): a condition holds when any of its
  series passes; it is no data when every series reduces to none; the
  results fold left to right with each condition's own operator, `and`, `or`
  or `logic-or`, with no precedence, no data folded as firing is; `logic-or`
  leaves the rest out once those before it hold; no data is decided before
  firing. (`rules.Classic.Eval`, shared.)
- **No data** (`executeCond`). A condition with no series at all holds for
  `no_value`, and is otherwise no data. A data source query that returned
  nothing makes the whole evaluation NoData before, as for any query
  (states.md, section 1). `no_value` holds for a series that reduces to
  none. An instant query's value is compared as it is.
- **Asks.** A condition's reducer and which series have a point in the
  window are two reads of one range, answered from one request (`logSame`).
  A step finer than a second isn't replayed, as for a reduce.

**No data or no history** (states.md, section 1): a query is taken to have
returned nothing only once it has returned something, in the replay or in
the day before. For PromQL the day before is one subquery. For LogQL it is
the query over the day, at the rule's interval, a minute at most and a
second at least, looking for any point: 1,441 a series at a minute, once
for each set of rules replayed together, and kept, as for PromQL. A group's
interval of a nanosecond, which a rule file may say, asked a day in
requests of 1,440ns until the run's deadline; for PromQL, Prometheus
refused such a step.

**A condition that is a time series** is listed, for PromQL and LogQL alike
(`Graph.seriesCondition`). Grafana 13.3.1 runs every query and expression, and
`evaluateExecutionResult` (`pkg/services/ngalert/eval`) turns a condition
frame with a time field into an error, "looks like time series data, only
reduced data can be alerted on": seen, as the error state, in `test/e2e/loki.sh`
(`LkSeries`, a threshold on a range query; so were the first beside rules,
whose Prometheus query was a range query). A range query is a series, a
threshold or math over one is a series, a reduce and classic conditions give a
number, and so do Prometheus's and Loki's instant queries. Errors aren't
replayed, so a replay of such a rule fired where Grafana errored; it is listed.
Where a query returns nothing Grafana says NoData before it says the error;
the rule is listed all the same, as its errors can't be told from the history.

## SQL and the rest stay out

A SQL data source's query is a statement against a database Lapilli
doesn't read, whose answer changes as rows are written, updated and
deleted: there is no history of what it returned at 10:00 to replay. A
replay would need the database as it stood then, or every answer kept.
Elasticsearch, InfluxDB, CloudWatch Logs Insights, Azure's KQL and the
rest each have a language and an API of their own; each would be a piece
as large as this, and none is asked for. They are listed, by the type
Grafana gives, so a rule that isn't replayed says why.

## A condition reading Prometheus and Loki together

Status: built, in its own pull request. A change to how a firing
is found is designed first ([GOVERNANCE.md](../../GOVERNANCE.md)). No rule
replayed whole now changes.

**The read is what refuses.** The replay already asks each query of its own
history (`historyOf`, by `Graph.Aside`) and plans, shares and paces
requests by history (`side`, `By`). `grafanaGraph` refuses: it reads a
condition as all PromQL or all one Loki's (`g.Logs`).

**One history of the rule's own, the rest aside.**
- A rule's own history is Prometheus when any of its queries is PromQL, and
  a Loki only when every query is LogQL on that one Loki, as now.
  `Rule.Logs` keeps its meaning.
- `Graph.Aside` then holds every ref asked of a Loki, whether the condition
  reads it or not: each query, and the asks made of it.
- Whether a ref is LogQL is asked of the ref (`Graph.LokiOf`), not the
  rule, wherever the rule was asked.
- A Loki condition with a Prometheus query beside it becomes a rule on
  Prometheus with its Loki queries aside. Its parsed form changes, so a
  pull request's backtest replays it once rather than holding its record.
- A rule with Loki queries aside counts one history: `HistoryUIDs` skips
  what is aside, so `verdict` no longer warns that a 0.72 rule with a Loki
  query beside its condition queries two data sources.

**Each query at each evaluation.**
- Both histories are asked at the rule's evaluations, never on a history's
  own grid: Loki's client asks a range off its step's grid at a finer step.
  Both land on the same second.
- Each query keeps its data source's rules: its window ends
  `relativeTimeRange.to` (or `--late`) before the evaluation; a Prometheus
  range is reduced by a subquery (`resolutionOf`), a Loki range in Go from
  its points at Grafana's Loki step (`logReduceMany`). The steps needn't
  agree: math reads one number a series an evaluation.
- No data is told per query, in its own history; a NoData result is one per
  data source, as Grafana gives it ([states.md](states.md), section 1).
- A classic condition reduces each query in its own history; its
  conditions pair no series.

**Pairing in math** is as for any two sets ([states.md](states.md), section
6), on the labels each data source gives Grafana: Prometheus's with
`__name__`, as Grafana's frames have it (states.md, section 6); Loki's with
those it adds (`service_name`). One
series a side with unrelated labels pairs anyway, with no labels, as
Grafana pairs them to combine data sources: the case is commonest here.

**Refused, with why.**
- A reduce over math, or a threshold, that reads range queries of both:
  Grafana pairs their points by time at two steps, which a replay
  evaluating at its own can't see. Designed to be replayed (the next
  section); refused until that is built.
- A Loki query the condition reads that can't be asked (a log query, a step
  under a second): its own reason. It can't be left aside.
- No way to the Loki, neither `--grafana` nor `--loki`: listed as now.
  `AsOther` takes only refs the condition doesn't read.
- Two Lokis in one condition stay refused.

**What it costs.** Nothing new is asked: each query costs what it costs on
its own history, a day at a time, with Loki's bounds (10,000 points and a
window a request, a second a point at finest). Requests are planned, paced
and shared by history. Held at once: a day's answers of both, each to
`--max-samples`; math to section 6's bound.

**Checked against real servers.** `test/e2e/loki.sh`, in the pull
request's `Loki on real servers` job: its Prometheus scrapes nothing, so
its side is a function of the clock (`vector(1 + (time() % 300 < bool
150))`, labels by `label_replace`). Rules: `LkMixed`, replayed now; a
ratio by `app`; unaggregated Loki series against Prometheus by `app`; one
series a side with unrelated labels; a classic condition on one query of
each; both reduced, then math; a Loki condition beside a Prometheus query
that returns nothing half the time. Each fires alike; the refused shape is
listed. `TestRealLokiGrafana` stops listing `LkMixed`.

## A reduce over Prometheus and Loki points together

Status: built, all seven steps of the plan (0.76; see "As built"): the
paired evaluation replays a reduce over Prometheus and Loki points together,
and `test/e2e/loki.sh` has the six rules that check it against a real
Grafana, which CI runs. A change to how a firing is found is designed
first ([GOVERNANCE.md](../../GOVERNANCE.md)); this is that design. The
rules it replays were refused before, so no rule replayed before changes,
but for math on NaN (step 1 of the plan) and a query step that follows
Grafana's `Calculate` (step 4), each a fix of its own.

**The shape.** A Grafana condition whose reduce reads, through math or a
threshold, range queries of both Prometheus and Loki: errors counted from
the logs over requests from a metric, `$A / $B`, reduced by `mean` over ten
minutes. Each reduced first and then math (`LkMixedReduced`) is replayed.
This was refused when the rules were read (`Graph.togetherPoints`): "reduce R
is over range queries of Prometheus (B) and Loki (A) together: Grafana
pairs their points by time, at two steps, which a replay evaluating at its
own can't see".

**The replay now**, for the shapes beside it:
- A reduce over math of two Prometheus range queries: each query is asked
  at the replay's step (`shifted`), the math worked out at each step
  (`sse.EvalIn`), and the reduce taken over the steps in its window
  (`condition`, `past`). Those are the replay's points, not Grafana's (below,
  "Found on the way").
- A reduce straight over a Loki range query: Grafana's own points, asked at
  Grafana's Loki step on its grid and reduced in Go (`logReduceMany`,
  section 2).
- Over both kinds: refused at read, before anything is asked (before 0.76;
  now what this section builds).

**What Grafana 13.3.2 does**, read from source: `grafana/grafana` v13.3.2
(`pkg/expr`, `pkg/expr/mathexp`, `pkg/services/ngalert`),
`grafana/grafana-prometheus-datasource` v13.3.2 (`pkg/promlib`),
`grafana/grafana-plugin-sdk-go` v0.302.0 (`backend/gtime`),
`grafana/grafana-loki-datasource` v13.2.6, its latest tag (`pkg/loki`; which
version 13.3.2 runs is for the e2e to show), and `grafana/loki` v3.7.9
(`pkg/querier/queryrange`). T is the evaluation; F and O are a query's
`relativeTimeRange` `from` and `to`.

- **Prometheus asks at its step, from a start rounded down.**
  `CalculatePrometheusInterval` (`promlib/models/query.go`): the least step
  is the query's `interval`, else its `intervalMs`, else the data source's
  scrape interval, else 15s (`gtime.GetIntervalFrom`). The step is the
  larger of two: the least step, or the window over `maxDataPoints` rounded
  (`gtime.RoundInterval`) when that passes the least step; and the window
  over 11,000, rounded. It is then times `intervalFactor` (0 is 1).
  `$__rate_interval` as the `interval` gives a step of its own, final.
  `Query.TimeRange` rounds both the start and the end down to a multiple of
  the step (`AlignTimeRange`, less the model's `utcOffsetSec`), and
  `client.QueryRange` asks that range. So the points are at multiples of the
  step from `T-F` rounded down to `T-O` rounded down. An alert's query has
  `intervalMs` 1000 and `maxDataPoints` 43,200
  (`ngalert/models/alert_query.go`): 1s up to a window of about 4.6 hours,
  2s at six hours, 10s at a day.
- **Loki asks at its step, and its frontend aligns the range.**
  `calculateStep` (`pkg/loki/step.go`): the query's own `step` times its
  `resolution`, else the larger of `intervalMs` times `resolution` and the
  window over 11,000, rounded up to the millisecond (section 2, measured).
  `api.go` asks the window's ends as they are. Loki's query frontend rounds
  the start down and the end up to a multiple of the step when it splits a
  query by time (`splitters.go`, `alignStartEnd`), which it does by default:
  points at multiples of the step from `T-F` rounded down to `T-O` rounded
  up, as measured (section 2, `…866172`). 1s up to 3.06 hours; 1.31s at
  four hours, 1.964s at six, 2.619s at eight, 7.855s at a day.
- **One converter reads both** (`promlib/converter`,
  `ReadPrometheusStyleResult`, which Loki's `api.go` calls too), a time to
  the millisecond: the same time from either is the same time to the
  math.
- **Pairing** (`mathexp/exp.go`). Series pair by their labels as any two
  sets do (states.md, section 6). Of a pair of series, `biSeriesSeries`
  keeps the times both have, equal to the nanosecond (`t.UTC().String()`), in
  the left side's order, and drops a time either lacks. A series and a
  number: each point of the series (`biSeriesNumber`). Each point is worked
  out by `binaryOp`: `||` is 1 when its left is not 0, and `&&` 0 when its
  left is 0, before anything else; otherwise NaN on either side is NaN,
  comparisons included. `-` and `!` of NaN are NaN (`unaryOp`); functions
  go point by point.
- **A threshold over a series** (`threshold.go`) is 1 or 0 at each point,
  the times kept. NaN passes no predicate but `ne`.
- **A reduce over a series** (`mathexp/reduce.go`, `Series.Reduce`) is one
  number with the series' labels, however many points the series has, none
  included. In the default mode, strict: `sum` is 0 of no points, and NaN
  when any is NaN; `mean` is the sum over the count, so NaN of none; `min`
  and `max` are NaN of none or when any is NaN; `last` is the last point, NaN
  of none; `count` is the points, 0 of none. `replaceNN`: NaN and infinities
  become its number before reducing, and a NaN result becomes it. `dropNN`:
  they are left out, and a NaN result is no value. A number passes through.
- **The condition** (`ngalert/eval/eval.go`, `stateFromVal`): no value is
  NoData, 0 Normal, anything else Alerting, NaN too.

**Which times are shared.** A time is shared when it is on both grids, in
both answers, and both series have a point there. The grids meet at
multiples of the two steps' least common multiple (less Prometheus's
offset); the answers overlap from the later of their two starts to
Prometheus's end.

- **Defaults, a window up to 3.06 hours.** Both at 1s on whole seconds:
  every second both have a point is shared.
- **Defaults, longer windows.** At four hours, 1s and 1.31s meet every 131s,
  about 110 times a window; at six, 2s and 1.964s every 982s, about 22
  times; at eight, 2s and 2.619s every 5,238s, 5 or 6 times; at a day, 10s
  and 7.855s every 15,710s, 5 or 6 times.
- **Steps of their own.** 15s against 10s meet every 30s. 15s against 7s
  meet every 105s, so a minute's window has one shared time or none.
- **Points a side lacks.** Prometheus has none where a series had no sample
  in its lookback (five minutes by default); a Loki metric query none where
  its range held no line (`count_over_time`). Those times aren't shared.
- **The window's ends.** Both starts are rounded down, so each side has
  points up to a step before `T-F`, its own step; shared ones start at the
  later of the two starts. Loki's end is rounded up: a Loki point after
  `T-O`, there when `T-O` is off Loki's grid, has no Prometheus point beside
  it (Prometheus's last is at or before `T-O`), and is never paired.
- **No time shared.** The pair's series has no point. `count` and `sum` are
  0, which a threshold above 0 doesn't pass. `mean`, `min`, `max` and `last`
  are NaN, which no threshold Lapilli reads passes (only `ne` would), but
  math on it is NaN: `$R > 5` is NaN, and the condition is Alerting. Under
  `dropNN` the result is no value: NoData for that series alone.
- **A query with no series at all** is NoData for the evaluation, as any
  query is (states.md, section 1), before anything is paired.

**What the replay does.**
- **Read** (`internal/rules`). A reduce whose input reads range queries of
  both kinds, through math and thresholds (the walk `togetherPoints` makes
  now), is paired rather than refused: `Reduce.Paired` holds each range
  query under it, its kind, its step, its window, its end and, for
  Prometheus, its offset. Prometheus's step is `resolutionOf`'s, Loki's
  `lokiStep`'s. The other refs under it (instant queries, reduces folded
  into a query) are numbers, read at each evaluation as now.
- **Asked** (`internal/replay`). Each source is asked once for a batch of
  evaluations, at its own step on its own grid: Prometheus from `T-F`
  rounded down at the batch's first evaluation to `T-O` rounded down at its
  last; Loki from the first rounded down to the last rounded up. A range
  query's point at a time doesn't depend on the range's other times
  (Prometheus evaluates each step alone; Loki was measured to, "What a LogQL
  rule is"), so one long range holds the points of each of Grafana's
  windows. Each window ends `max(O, --late)` before the evaluation, as
  every query's does.
- **At each evaluation T**, each source's series are cut to their window at
  T (a search in the batch's points). The math and thresholds under the
  reduce are worked out on series as Grafana's are: pairs by labels, then by
  time, to the millisecond. Each series is reduced by Grafana's reducers,
  with their results for none and NaN, and the mode. Nothing is carried
  from one evaluation to the next, so no evaluation before the period is
  needed for it (`warmup` leaves it out).
- **No data.** A source returned something at T when one of its series has
  a point in its window at T: Grafana's NoData exactly. Today a range query
  under math is taken from its value at `T-O` alone.
- **Math on NaN** follows `binaryOp` and `unaryOp` (`sse.apply`). Today a
  comparison with NaN is 0, `NaN && 1` is 1 and `!NaN` is 0, where Grafana's
  are NaN, which is Alerting. This changes rules replayed now whose math
  reads a NaN, toward what Grafana did; it is said as a fix.

**What is asked, and what is shared.** A batch is as many evaluations as
hold `reducePoints` (10,000) points a series beyond the window, at the
finest of the rule's paired steps, as a Loki reduce's batch is
(`logBatches`), within each chunk the replay evaluates (1,440 steps). A
source's batch is one range, in requests of 1,440 points for Prometheus
(`prom.Pieces`) and 10,000 for Loki.
- Evaluated every 10s over a ten-minute window, both at 1s: a chunk is four
  hours and two batches (1,000 and 440 evaluations); a day is 72 requests to
  Prometheus and, as designed, 18 to Loki, about 93,500 points a series of
  each. (As built, `prom.Pieces` cuts a Loki range at 10,000 points at a step
  under a minute, so Loki's is 18 here, 19 with the stretch before the day;
  see "As built, steps 6 and 7".)
- Over a six-hour window, 2s and 1.964s: a chunk is one batch; a day is 78
  requests to Prometheus and 12 to Loki, about 108,000 and 110,000 points a
  series, the window's points asked again each chunk.
- The ranges are planned, counted (`Plan`) and shared as every request is,
  by history and expression: two rules reading the same query at the same
  step and evaluations share them. A paired source is no longer asked at the
  replay's step; a query that a reduce not paired reads too is asked both
  ways. The day before, for no history, is asked as now. A request is told
  apart by its step too, so a batch never takes an answer planned at
  another step.

**What is held.**
- A source's points: a batch's and a window's, at most about 21,000 a
  series (no window Grafana asks is over 11,000), and each answer within
  `--max-samples`, as every answer is.
- One evaluation's math, within Lapilli's bound (states.md, section 6, a
  tenth of `--max-samples`): each point a pair looks up and each it makes
  count as an item does. At the default that is about 830 pairs of
  ten-minute windows at 1s, or 138 of hour-long ones; past it the rule isn't
  replayed, and says where.
- Grafana's estimate (`estimateBinaryMemory`), against
  `--grafana-math-limit`, from the points the series have at T, as Grafana's
  is: of a pair, the longer side's points at 40 bytes, 88 more each when
  both are series, its labels and 500.

**Still refused, with why.**
- **A source's step under a second**: Prometheus's (an `interval` or
  `intervalMs` under 1s), or Loki's, as for a reduce (`LokiLeastStep`); more
  than 86,400 points a series a day. Its step isn't changed to fit: the pairs would be others.
- **A reduce in `dropNN` mode.** A series it empties reduces to no value,
  which Grafana takes as NoData for that series beside the others' states;
  the replay takes NoData for an evaluation as a whole (states.md, section
  1).
- As before: a reducer Lapilli doesn't read (`median`), a threshold it
  doesn't (`eq`, `ne`), two Lokis, a log query, no way to the Loki.

**Found on the way**, not changed here:
- A reduce over math of one kind's range queries is worked out on the
  replay's steps. At Grafana's 1s against a 10s replay, `count` and `sum`
  come to a tenth of Grafana's; `mean`, `min` and `max` are of a tenth of
  the points. The paired evaluation would replay it on Grafana's points, at
  about ten times the points asked, and change the firings of rules replayed
  now: its own decision (Questions for review).
- The math estimate counts a Prometheus range query's points at the larger
  of its resolution and its scrape interval (states.md, section 6). From
  source, Grafana counts the series' points, which an alert's query has at
  its `intervalMs`, 1s: fifteen times more at a 15s scrape interval. To be
  measured.
- A reduce's mode was read but not applied by the reduces worked out in Go
  (`logReduceMany`, `past`): applied in step 3, a fix.
- `resolutionOf` takes the larger of the query's interval and the window
  over `maxDataPoints` rounded. `Calculate` takes the rounded one whenever
  the window over `maxDataPoints` passes the interval, even when rounding
  takes it below (a low `maxDataPoints`, an interval that isn't a round
  step). Made to follow `Calculate` in step 4 of the plan, for every query;
  only those steps change (built: "As built, steps 4 and 5").
- Loki's grid is the epoch's only when its frontend splits queries by time
  (the default). With splitting off, its points start at `T-F` as asked;
  `logGrid` assumes the default.

**Checked against real servers.** `test/e2e/loki.sh`, beside
`LkMixedReduced`, its group at 10s and `--step 10s` as the others. A helper
for a Prometheus range query with an `interval` and `utcOffsetSec` of its
own; `late` gives Loki's step of its own:

```
promi() { # refId, PromQL, window in seconds, interval, utcOffsetSec
  jq -nc --arg r "$1" --arg e "$2" --argjson f "$3" --arg i "$4" --argjson u "$5" '{refId: $r, queryType: "range",
    relativeTimeRange: {from: $f, to: 0}, datasourceUid: "prom", model: {expr: $e, instant: false, range: true,
    queryType: "range", interval: $i, utcOffsetSec: $u, refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
# The shop's info lines, one a second all the time: a point at every step.
info='sum(count_over_time({app="shop", level="info"}[30s]))'
# 1 for the first 150s of every 300s, then 0/0, NaN.
nan='vector((time() % 300 < bool 150) / (time() % 300 < bool 150))'
# Loki at 10s, Prometheus at 15s: they meet every 30s. Over a window of 65s,
# evaluated on multiples of 10s: three shared times at an evaluation on a
# multiple of 30s or 10s past one (at 10s past, one is 70s before: both
# starts are rounded down), two at 20s past. Fires at two of every three.
rule LkMixedPairedSteps E OK 0s "$(late A "$info" 65 0 10s)" "$(promi B "vector($wave)" 65 15s 0)" \
  "$(step C '{"type":"math","expression":"$A * $B"}')" "$(reduce D C count)" "$(threshold E D 2)"
# Loki at 7s, Prometheus at 15s: every 105s, so one time in a minute or none.
rule LkMixedPairedFew E OK 0s "$(late A "$info" 60 0 7s)" "$(promi B "vector($wave)" 60 15s 0)" \
  "$(step C '{"type":"math","expression":"$A * $B"}')" "$(reduce D C count)" "$(threshold E D 0)"
# The same by mean: none shared is NaN, and NaN > 1000 is NaN, Alerting.
rule LkMixedPairedNone E OK 0s "$(late A "$info" 60 0 7s)" "$(promi B "vector($wave)" 60 15s 0)" \
  "$(step C '{"type":"math","expression":"$A / $B"}')" "$(reduce D C mean)" "$(step E '{"type":"math","expression":"$D > 1000"}')"
# Both at 1s over the errors, there 70s of every 180s: sparse points pair
# where both have one, and no data between. A threshold on the series, then
# its sum.
rule LkMixedPairedDefault F OK 0s "$(query A "$errors" range 60)" "$(promx B "vector($wave)" range 60)" \
  "$(step C '{"type":"math","expression":"$A / $B"}')" "$(threshold D C 10)" "$(reduce E D sum)" "$(threshold F E 20)"
# NaN half the time on Prometheus's side: max is NaN, and so is the comparison.
rule LkMixedPairedNaN E OK 0s "$(query A "$info" range 60)" "$(promx B "$nan" range 60)" \
  "$(step C '{"type":"math","expression":"$A * $B"}')" "$(reduce D C max)" "$(step E '{"type":"math","expression":"$D > 1000"}')"
# Both at 7s, Prometheus's grid 2s before Loki's by utcOffsetSec 3600: none
# shared, so it fires throughout, if Grafana applies the offset; never if not.
rule LkMixedPairedOffset E OK 0s "$(late A "$info" 60 0 7s)" "$(promi B "vector($wave)" 60 7s 3600)" \
  "$(step C '{"type":"math","expression":"$A / $B"}')" "$(reduce D C mean)" "$(step E '{"type":"math","expression":"$D > 1000"}')"
```

Each is added to the names the script wants checked; `LkMixed` in the
listed check already covers them. Each must fire alike; none may be listed.
The info lines make the grids alone decide all but `LkMixedPairedDefault`,
so each fires within the script's six minutes at least, wherever the
evaluations fall. `LkMixedPairedNaN` fails with today's `sse.apply`.

**What the e2e must settle**, not certain from source:
- The Loki data source Grafana 13.3.2 runs, and that its steps and ends are
  v13.2.6's: the 7s and 10s points on the epoch's grid.
- That Grafana's Prometheus range at an `interval` of 15s starts rounded
  down, on multiples of 15s; and that an alert model's `utcOffsetSec`, which
  Grafana's editor doesn't save, is applied when it is there
  (`LkMixedPairedOffset`).
- That a pair with no shared time reduces as `reduce.go` says, and that NaN
  through math is Alerting (`LkMixedPairedFew`, `LkMixedPairedNone`,
  `LkMixedPairedNaN`).
- That the evaluation's time is the replay's, to the second (states.md,
  section 5): on a 30s or 105s grid, which evaluations pair depends on it.
- Left unmeasured: a step that isn't a whole or half second (1.31s, four
  hours of feed), where Grafana reads a time as float seconds
  (`timeFromFloat`); the same text from both data sources reads alike, so
  only a data source that wrote a time differently could pair it apart.

**Plan.** Unit tests build their histories by hand, values only, no clock.
1. `internal/sse` `apply` and `unaryOp`: NaN as `binaryOp` and `unaryOp`.
   Test: each operator with NaN on the left, the right and both, and the
   short circuits. A CHANGELOG "Fixed".
2. `internal/sse`: `Item` gains a series' points (milliseconds and values;
   none for a number). `Run.Join` pairs by labels as now, then a pair of
   series by time (the left's order, exact times), a series and a number
   point by point; `unaryOp` and `call` point by point; each point looked up
   and made charged; Grafana's estimate from the points the series have.
   Tests: 15s and 10s grids give the 30s times; disjoint grids give a series
   of no points with the union's labels; the left's order; NaN points; the
   bound stops at the point counted; the estimate is `estimateBinaryMemory`'s
   for given lengths.
3. `internal/replay` `reduce`: Grafana's results for no points (`count`,
   `sum` 0) and the modes (`replaceNN` and its number). Test: each reducer
   over none, a NaN, an infinity and plain numbers, against `reduce.go`.
4. `internal/rules`: `togetherPoints` becomes `pairedSources`, filling
   `Reduce.Paired` and refusing as above; `resolutionOf` follows `Calculate`;
   `utcOffsetSec` read; `grafanaparsed.go` writes a paired reduce's sources,
   so a change to a step or an offset is a change. Tests: the case
   `TestGrafanaMixedRefused` refuses now is paired, with its sources and
   steps (15s and 10s, 1s and 1s, an offset); each refusal; a low
   `maxDataPoints`; the parsed form differs on a source's step.
5. `internal/prom` `queryRange` asks Prometheus a range off whole seconds in
   milliseconds; `internal/replay/shared.go` `request` gains its step.
   Tests: the range asked on a 1.5s grid; two planned requests that differ
   by step alone.
6. `internal/replay`: `pairedBatches`, shared by `condition` and `ranges`; a
   holder for each rule that asks a batch's ranges together when an
   evaluation passes the last batch's; the `Reduce` case for a paired reduce,
   working the steps under it on series with a memo of its own;
   `dataSeen.noData` from the holder; `queriesUnder` and `asked` leaving out
   what only paired reduces read; `warmup` leaving them out; `plan.go`
   counting the batches; `internal/serve/backtest.go` `checkGraph` reading a
   paired source back its window. Tests with stand-ins, a Prometheus answering
   from `start` every step (`points`, `loki_test.go`) and a Loki on the
   epoch's grid: the count at each evaluation at 15s and 10s, and at 15s
   and 7s; a Loki point after `T-O` unpaired and points before `T-F` in; none
   shared firing through math and not through a threshold; NoData from a
   source with no point in its window; a window across a batch's end alike
   to one range, and the requests asked equal to `Plan`'s count; the bound.
7. The e2e cases above, ROADMAP.md, CHANGELOG.md and this section's "As
   built".

**As built, steps 6 and 7** (branch `fid-m3`; `internal/replay/paired.go`).
- **Grids and batches.** `pairedSource` is a `Reduce.Paired` entry with its
  expression (`Graph.Queries`), its Loki's uid (`Graph.Aside`, "" for
  Prometheus) and its lag (`max(to, --late)`). `down` and `up` are its grid
  on `UnixNano`: Prometheus's `floor((t + offset) / step) * step - offset`,
  as `AlignTimeRange` does (read from `grafana-prometheus-datasource`
  v13.3.2, `promlib/models/query.go`: it works on the nanosecond, no whole
  second is cut first), Loki's the epoch's multiples; `window(T)` is
  `down(T-lag-window)` to `down(T-lag)` for Prometheus and to `up(T-lag)`
  for Loki. `pairedBatches` cuts the evaluations of a chunk (`evalGrid`:
  from where the alerts are worked out, as often as the group is) into
  batches of the evaluations within `reducePoints` points at the finest step
  (a span, not a count of evaluations: with a group interval longer than
  `--step` the evaluations are further apart, and a count by the step held
  up to eight times the points), each source's range from its window at the
  batch's first evaluation to its window at the last.
  `ranges` lists them (`askedRange.paired`), `queries` plans them as shared
  requests (a request's start and end are in milliseconds now, as a 1.5s
  grid needs; a replay's own are whole seconds, but for a `query_offset` or
  `--late` of a fraction of a second, which the shared answer used to cut
  to the second and is asked as it is now), and
  `Plan` counts the pieces the client makes of each.
- **Held.** `pairedHolder` (one for each replay of a rule) asks a batch's
  ranges together, one goroutine each, when an evaluation passes the
  last batch's, and holds their points as milliseconds and values, a batch
  at a time: the one before is let go before the next is asked. `cut` gives
  each series' points in the window at T, as subslices (nothing copied), a
  series with none in it left out, as Prometheus and Loki return none.
- **Evaluated.** `condition` has the `Reduce` case for a paired reduce: the
  steps under it are worked out on series with a memo of its own
  (`pairedHolder.reduce`): a source is its `cut`, a math step is
  `sse.EvalIn` over them (so pairs by labels and then by time, each point
  charged), a threshold gives 1 or 0 at each point (`sse.Run.Map`, new,
  charged), anything else (an instant query, a reduce, classic conditions) is
  a number read as before. The series is then reduced by `reduceMode`; a
  number passes through. A Grafana error (a step past `--grafana-math-limit`,
  repeated labels) is the evaluation's Error as for any math; Lapilli's
  bound fails the replay as before. `dataSeen.noData` takes the holder: a
  source returned something when a series of it has a point in its window.
  The rest of what it does (the day before, `unknown`) is as before.
- **What leaves the replay's step.** `queriesUnder` doesn't count the
  sources only a paired reduce reads, `asked` neither (nor their data
  presence), `warmup` leaves a paired reduce out (nothing is carried), and
  `Queries` (preflight) lists the sources' queries, a Loki's by its
  data source's uid. A source another step reads too is asked both ways.
  `serve`'s `checkGraph` reads a paired source back its window and a step
  before the evaluation as well as its `to` (its start is rounded down), so a
  window past `backtestReach` is refused as a Loki reduce's is.
- **Requests, for the design's example.** Evaluated every 10s over a
  ten-minute window, both at 1s, a day is 72 requests to Prometheus and 18 to
  Loki, and one more of each for the stretch before the day the alerts are
  worked out from (a chunk of its own, 73 and 19): `Plan` counts the same,
  request for request (`TestPairedRequestsAreThePlan`). `prom.Pieces` cuts a Loki range at 10,000 points at a
  step under a minute, as this design counted. The points held are
  those of a batch and a window: about 10,600 a series here (a batch's
  10,000 points at the finest step, and the window's 600), at most about
  21,000 for any rule (no window Grafana asks is over 11,000), and each
  answer is within `--max-samples` as every answer of the client is.
- **After review.** A paired reduce is worked out only at an evaluation its
  batch was asked for (`ensure`), never at the steps between, where a reduce
  over several steps reads the steps under it; a reduce over a paired reduce
  has no window and passes each value through, with its mode, as Grafana
  does for a number (states.md, section 6). `Plan` agrees with the batches
  by span (`TestPairedBatchesBySpanLongInterval`: an interval of 10m at a
  step of 1m, 1s points, 600s window, 9 batches of 17 evaluations a day, not
  one of 144).
- **Still the same.** The estimate for items that carry no points
  (`Limits.Points`, a flat 88 bytes a pair) is still what every rule that
  isn't paired uses: step 2 expected it to go, and it stays for them. The
  refusals are the read-time ones of step 4 (a step under a second,
  `dropNN`, two Lokis, a log query, no way to the Loki); nothing in the
  replay refuses beyond them.
- **Tests** (`paired_test.go`, stand-ins that answer from the range's start
  every step, so the grid is Lapilli's alone): the count at each evaluation
  at 15s and 10s (three, three, two) and at 15s and 7s (one or none), against
  a count made from the grids' own definition; an offset that shifts
  Prometheus's grid; the first and last shared time of a window ending
  before the evaluation, and the Loki point after `T-O` that is held and
  never paired; none shared firing through math (`mean`, `max`, `last`) and
  not through a threshold, nor `count` or `sum`; NaN through `max`; NoData
  for a source with no point in its window; the batches of a chunk of 1,440
  evaluations (1,000 and 440) and a count across their end; a threshold over
  the pair's series, summed; the requests asked of the day equal to `Plan`'s;
  the points a range holds; the bound at four pairs, not two.
- **Step 7.** `test/e2e/loki.sh` has `promi` and the six rules
  `LkMixedPairedSteps`, `Few`, `None`, `Default`, `NaN` and `Offset`, each in
  the names the check wants. The shop's info lines they read are pushed by
  `push()` already, one a second all the time, so nothing there changed. They
  are not run by this change: CI runs them, and what they must settle (above)
  is open until they have.

**As built, steps 4 and 5** (the lane of `internal/rules`, `internal/prom` and
`internal/replay/shared.go`; step 6 follows, above):
- **`intervalFactor` is no refusal.** It is built on this branch
  (states.md, section 8: `resolutionOf`, `intervalFactorOf`): a paired
  Prometheus source's step is the factored one, as Grafana's, so the
  refusal of a factor other than 1 that this section first had is gone. A
  factor that isn't a whole number from 1 is refused as for any query.
- **Step 4.** `togetherPoints` is `pairedSources`, filling `Reduce.Paired`:
  one `PairedSource` for each range query under the reduce (through math
  and thresholds), sorted by ref, with its data source's uid, whether it is
  Loki's, its step (`resolutionOf` for Prometheus, `lokiStep` for Loki), its
  window, its end (`to`) and, for Prometheus, its offset (`utcOffsetSec`,
  read by `utcOffsetOf`, a whole number of seconds up to 1e9; a fraction is
  a query Grafana fails, and refuses the rule when it is paired, and isn't
  read of a query that isn't). It refuses what stays refused: a source's
  step under a second, Prometheus's or Loki's, and a reduce in `dropNN`
  mode; the rest was refused before (two Lokis, a log query, no way to the
  Loki, a reducer or threshold not read). `resolutionOf` follows
  `Calculate` for every query: the window over `maxDataPoints` (integer
  division, as Grafana's) is rounded and taken whenever it reaches the
  least step; below it, the least step; then the larger of that and the
  window over 11,000 rounded, times the factor. The steps that change are
  those of a query whose `interval` or `intervalMs` isn't a round step and
  whose window over `maxDataPoints` lies in the stretch from that step up to
  where it rounds above it: `interval: 3s` over ten minutes at
  `maxDataPoints: 187` is 2s now, 3s before. An alert's own `intervalMs`
  1000 and `maxDataPoints` 43,200 are unchanged at every window.
  `grafanaparsed.go` writes each paired source (ref, uid, kind, step,
  window, end, offset), so a change to a step or an offset is a change of
  the rule. Not replayed yet: `historyFor` in `internal/replay` refuses a
  rule with a paired reduce as "not replayed yet: a reduce over Prometheus
  and Loki points together", which Run, Held, Condition and Plan all take as
  a rule that asks nothing, until step 6.
- **Step 5.** `internal/prom` `queryRange` asks a range whose start, end or
  step isn't a whole second in milliseconds (`start=1794424474.500`), for
  Prometheus as it did for Loki; whole seconds are asked as they were.
  `internal/replay/shared.go`'s `request` gains `step` (nanoseconds), set
  from the step each ask is planned and made at (`asker.QueryRange`,
  `probe`, `queries`, `PlanEach`), so two planned requests that differ by
  step alone aren't shared. A request's start and end are still whole
  seconds, as the replay's grid is; a paired source's grid at a half second
  (a 1.5s step) is for step 6 to plan.

Steps 1 to 3 and steps 4 and 5 are two lanes, each built and tested on its
own; step 6 needs both, and 7 follows.

**As built, steps 1 to 3** (branch `fid-m1`; read from Grafana v13.3.2
`pkg/expr/mathexp/exp.go` and `reduce.go`).
1. `sse.apply` and the new `sse.unary` are `binaryOp` and `unaryOp`: the short
   circuits of `||` and `&&` first (so `NaN || x` is 1 and `NaN && x` is NaN,
   `0 && NaN` is 0 and `0 || NaN` is NaN), then NaN on either side is NaN. As
   planned. It applies to numbers as well as series points.
2. `Item` gains `Pts *Samples` (`points.go`: times in milliseconds and values).
   `Item` is 40 bytes, from 32: one pointer, so an evaluation's millions of
   numbers pay 8 bytes each. nil is a number; a series with no points is a
   non-nil empty `Samples`, which stays a series (math on it has no points).
   `Run.Join` pairs by labels as before, then by time (`seriesSeries`: the
   left's order and times, `map[int64]` of the right with its last point
   winning on a repeated time, as Grafana's map of strings does), a series
   against a number point by point, `unaryOp` and `call` point by point. The
   charge: a pair of series pays the points of both sides for the lookups
   before the map is built, then a unit for each point made before it is
   appended; a series with a number, or through `unaryOp` or a function, pays
   twice its points (looked at, made) before it allocates. Numbers are charged
   as before (the whole `internal/sse` suite and `FuzzJoin` hold it). The
   estimate (`Run.estimate`) is `estimateBinaryMemory`'s whenever either item
   of a pair carries points: the longer side's points at 40 bytes, and 88
   bytes a point more when both have points, the bigger labels and 500. It
   differs from the plan in one place found on the way: for items that carry
   no points, the estimate still comes from `Limits.Points` and charges a flat
   88 a pair when both sides are series, as before, where Grafana charges 88
   a point (`outputDP * bytesPerBPoint`). That path is left as it was (its
   test holds the number) and goes when step 6 gives the math real points. The
   pair of one series a side that matched nothing is estimated too when it
   carries points. A point Grafana holds as nil (no value, not NaN) isn't
   modelled: the replay's points always have a value.
3. `replay.reduce` is `Series.Reduce` in its default mode (`count` and `sum`
   of no points 0, `mean` NaN, `min`, `max`, `last` NaN; any NaN makes `sum`,
   `mean`, `min` and `max` NaN; infinities are numbers), and `reduceMode`
   adds `dropNN` (non-numbers left out, a NaN result is no value) and
   `replaceNN` (them replaced, and a NaN result). It is used where a reduce
   is worked out in Go: `logReduced`, so `logReduceMany` and every reduce of a
   Loki range query, and `past`, a reduce over math. The mode and
   `replaceWithValue` are read into `Ask` (`Mode`, `Replace`) and `Reduce`
   (`Replace`) in `internal/rules` (a hook: three fields and where the two are
   made). A classic condition's reducers (`rules.ClassicReduce`) are its own
   and aren't changed, and a reduce folded into PromQL is Prometheus's.
   A series `dropNN` leaves with no value is left out of the step's results
   (as `logReduceMany` already left out a series with no point in the
   window), where Grafana keeps it as a number with no value, NoData for that
   series beside the others' states; the replay can't tell the two apart, and
   the paired evaluation refuses `dropNN` for this reason still.

## A reduce over math of one kind's range queries, on Grafana's points

Status: built, all four steps of the plan (0.76; see "As built" below).

### What is wrong now

A Grafana reduce whose input is math or a threshold over range queries of
one kind (Prometheus alone, or one Loki alone) is worked out on the
replay's steps: the math at each step on each query's value there, and
the reduce over the past steps' values within its window (`past` in
`condition`). Grafana works the math out on each query's points, at the
query's step (1s for an alert query of up to 12 hours), and reduces those
(`pkg/expr`, `ReduceCommand` over a series). At a 10s replay against
Grafana's 1s, `count` and `sum` come to a tenth of Grafana's, and `mean`,
`min` and `max` are of a tenth of the points, missing a short spike. Found
with the paired reduce (above), which is worked out on Grafana's points
already.

Two smaller ones go with it:

- `utcOffsetSec` on a reduce of one Prometheus range query, folded into a
  subquery: a subquery's points are on multiples of its step since the
  epoch, so an offset the step doesn't divide (an `interval` of 7s with an
  hour's offset) isn't followed. Grafana's points are on the step's grid
  less the offset (`AlignTimeRange`).
- The math estimate for `--grafana-math-limit` counts a range query's
  points at its scrape interval or its step, whichever is longer
  (`g.Points`): Prometheus answers a range at every step a sample is
  within its lookback of, so Grafana's frame has a point every step, and
  `estimateBinaryMemory` counts them (88 bytes a point).

### What changes

1. **The same evaluation as the paired reduce.** `pairedSources` finds
   the range queries under a reduce whose input is a step (math or a
   threshold), and gives them for one kind as well as for two: each query
   asked at its own step on its own grid, a batch of evaluations at a time
   (`pairedBatches`, by span), the math worked out on the points with each
   point charged, the reduce over the points (`pairedHolder.reduce`).
   Nothing new in `internal/replay`'s evaluation: what was built for two
   kinds holds for one. A reduce directly over a query stays as it is (a
   subquery for Prometheus, `logReduce` for Loki), which is Grafana's
   points already, save the next.
2. **A reduce directly over a Prometheus range query with a
   `utcOffsetSec` its step doesn't divide** is worked out on the points too
   (one source, the reduce over its points), so its grid is Grafana's.
   One the step divides stays a subquery: its grid is the epoch's.
3. **What stays on the replay's steps, not refused.** For two kinds, the
   paired reduce refuses a step under a second, `dropNN`, and an
   `utcOffsetSec` that isn't whole seconds; for one kind, such a reduce is
   worked out on the replay's steps as before, not refused: no rule
   replayed now stops being replayed. (Two kinds have no steps to fall back
   to: refused as now.)
4. **The bound.** A reduce on points charges every point its math makes
   against one evaluation's bound (a tenth of `--max-samples`, 1,000,000
   items at the default): about 800 series at 1s over a 10m window through
   one math step, 140 over an hour. A rule of one kind that passes it at
   any evaluation is worked out again, from its start, on the replay's
   steps, as before 0.76, and says so: its result carries why (`rules`
   field, as `Errored` is carried: a `failedRefs`-like collector in the
   replay's context), and `lapilli verdict` shows it beside the rule as it
   shows a rule's Grafana errors ("worked out on the replay's steps:
   Grafana's points passed the bound on one evaluation's math; raise
   --max-samples to replay it on them"). Two kinds are refused at the
   bound as now. The retry is once per rule replay; both attempts' asks
   are within `--max-samples`, as every ask is.
5. **An option.** `--grafana-points=false` (the chart's `grafanaPoints`,
   `lapilli serve` too) works every one-kind reduce out on the replay's
   steps, as before 0.76: for a run that must ask less, at the old
   answer's fidelity. It is on by default. `Plan` counts what either way
   asks.
6. **The estimate** counts a range query's points at its step
   (`window/res`, and one for both ends), Grafana's count, where an item carries no points (the
   replay's steps); an item that carries points is estimated from them, as
   now.

### What changes for rules replayed now

- A reduce over math or a threshold of one kind's range queries: its
  values are Grafana's points', so a `count` or `sum` is about ten times
  what it was at a 10s replay, and a `max` sees a spike between steps.
  Firings can change: in "Before upgrading".
- Such a rule asks each query a batch at a time at its step (a day at 1s
  is 86,400 points a series, in ranges of `reducePoints`), where it asked
  the query a chunk at a time at each step: more requests and more points.
  `Plan` for one rule over a week is 431 to 508 requests on points (a
  window of a minute or ten, a step of 10s or 1m; a Loki asked at a second
  takes 65 to 72, a request holding 10,000 points) against 9 to 44 on steps,
  and about ten times the samples; `lapilli serve`'s backtest port admits by
  the requests planned, so a pull request backtest that fit can be refused or
  cut to fewer days (`--grafana-points=false` asks as 0.75 did). A rule just
  under the bound costs several times the CPU on points (about 4.8s a day at
  a 1m step for 800 series, against 0.74s): `--backtest-timeout` bounds it in
  serve.
- A rule of many series (about 1,000, whatever the window, or about 800
  through one math step over ten minutes) is worked out as before, with the
  note.
- A reduce of one Prometheus range query with an `utcOffsetSec` its step
  doesn't divide is on Grafana's grid.
- The estimate for `--grafana-math-limit` is up to the scrape interval
  over the step times larger, where the replay's steps are used: a rule
  near Grafana's limit can now be Grafana's Error, as in Grafana.

### Tests

- `count`, `sum`, `max` over `$A * 2` and over a threshold of A, a
  Prometheus range query at 1s, against a brute-force count from the grid
  (as the paired tests do), at a 10s and a 1m replay; a Loki one alike.
- A spike between replay steps: `max` fires, as Grafana's does.
- One kind at a step under 1s, in `dropNN`: replayed on steps, not refused.
- The bound: a rule of one kind past it is replayed on steps and says so;
  one of two kinds is refused; `--grafana-points=false` asks as before
  (the requests equal to `Plan`'s count either way).
- `utcOffsetSec` 7s step with an hour's offset: Grafana's grid; with a 15s
  step it stays a subquery.
- The estimate: `window/res` points, and one for both ends.
- Real Grafana: in `test/e2e/loki.sh`, `PmMathSum` (a sum over
  `$A > 0` of a range query of 60s at 1s, a clock function, above a
  number only Grafana's points reach) and `LkMathSum` alike for Loki.

### Plan

1. `internal/rules`: `pairedSources` for one kind (a reduce over a step),
   and for a reduce directly over a Prometheus query whose offset the
   step doesn't divide; what is refused for two kinds left on steps for
   one (`Paired` nil); `Replaying` (or the replay's options) carries
   `--grafana-points`; `g.Points` at the step. The parsed form writes the
   sources as now.
2. `internal/replay`: the retry on the bound for one kind, the collector
   and the rule's field; `Plan` with the option.
3. `cmd/lapilli`, `internal/verdict`, `internal/serve`, the chart:
   `--grafana-points` and `grafanaPoints`; the note in `verdict`'s report
   and `--check-replay`; serve passes the option to its replays.
4. Tests as above, e2e cases, CHANGELOG (Added, Changed, "Before
   upgrading"), ROADMAP (the three residuals done), this section's "As
   built".

### As built

Steps 1 to 4 of the plan, 0.76 (branch `pts`).

- **`internal/rules`.** `pairedSources` finds the range queries under a
  reduce whose input is math or a threshold for one kind as for two
  (`Reduce.OneKind` says it was one), and returns none, not an error, for
  one kind where it refuses two: a step under a second, `dropNN`, an offset
  Grafana fails the query on. A reduce straight over a Prometheus range
  query whose step doesn't divide its `utcOffsetSec` is built as a reduce
  step (`Reduce.Folded` keeps the subquery it would be on steps); every
  other direct reduce is the subquery as before. `Graph.OnSteps()` is the
  graph with the one-kind reduces put back on steps (a `Folded` one a
  subquery again, the others with no `Paired`), which is what the option and
  the retry both use, so the two can't differ. `g.Points` is `window` over
  the step. An item that carries points is estimated from them, as before: a
  range holds both its ends, so an hour at 15s is 241 points, 61 at a minute.
- **The option** is `Replaying.NoGrafanaPoints`, set by `--grafana-points=false`
  (`verdictFlags.noGrafanaPoints`, `verdictFlags.replaying()`), by serve's
  `Config.NoGrafanaPoints` (`replayedAs`), and by preflight's, and by the
  chart's `grafanaPoints: false`; `Apply`, where every rule is set up for a
  replay, puts the graph on steps. It is not a client option, as
  `--grafana-math-limit` is, because it changes what a rule is, not what a
  history answers: the parsed form (`parsedGraph`, which writes the paired
  sources) follows it.
- **The retry** is in `condition`, which every entry point calls. A
  one-kind reduce on points that ends in `sse.ErrTooMany` returns a
  `pastBound`; `condition` then works the rule out again from its start on
  `Graph.OnSteps()`, once. The first try has a collector of its own
  (`failedRefs`) whose failed refs and Grafana errors are let go with it; the
  second's go to the replay's. The note is `rules.OnStepsBound`, carried as
  `Rule.OnSteps` as `Errored` is (`replayRun`), into `RuleResult.OnSteps` (JSON
  `on_steps`), a paragraph of `lapilli verdict`'s text beside the Grafana
  errors, and `RuleCheck.OnSteps` in `--check-replay`. The text has no label
  and no number of the deployment's, so a comment and a redacted report keep
  it. A rule of two kinds past the bound is refused as before. The second
  try's requests were not planned: `asker` sends a request it wasn't told of
  straight to the history, so the shared answers stay as Plan counted them,
  the unasked ones of the first try let go at `done()`, and the retry asks
  for each query once a step as 0.75 did (not shared with another rule, which
  asks the same). Plan counts the points, as it can't know a rule will pass
  the bound.
- **Serve** shows no rule's Grafana errors from a replay in a page of its
  own (they are in a result's JSON, which now has `on_steps` too), so there
  is nothing to show the note beside.
- **Existing tests' values that changed**, each Grafana's: a reduce over math
  of one query holds both ends of its range (`TestAcrossDays`: 11 points, a
  mean of 6 of 11 until 00:05; `TestReduceModeOverMath`: a NaN stays in a
  window of four, fires to minute 5), and the estimate of a math step on
  points is 40 and 88 bytes a point of the points returned
  (`TestGrafanaSeriesMathEstimate`).
- `test/e2e/loki.sh` has `PmMathSum`, `PmMathCount` and `LkMathSum`, written, not run
  here: CI runs them.

**As built, after review** (the fixes a review of the above found):

- **A batch's answers past `--max-samples`** are past the bound too. A batch
  asks each source one range of about `reducePoints` of Grafana's steps a
  series and a window, so a rule of about 1,000 series passes the 10,000,000
  samples of the default in one answer (0.75's steps asked 1,440 a series
  and replayed up to about 6,900). `prom.OverSamples` names the client's
  error for it (the tally's, not the series or labels bounds), and
  `pairedHolder.ensure` returns it as a `pastBound` for a rule with no reduce
  over two kinds. The note and the error advice say to raise `--max-samples`:
  a longer `--step` doesn't change a batch. The tests give their history the
  cap a real client has (`capped`).
- **Any `sse.ErrTooMany` in the evaluation** of a rule with one-kind reduces
  and no two-kind one is past the bound: the reduce's items count against
  the evaluation's `sse.Run`, so math after it can pass the bound the
  reduce didn't, where on steps the rule replayed. It falls back as one
  passed inside the reduce does.
- **The fallback is remembered**: the replay's context carries which rules
  fell back, by name, group, namespace, uid, version (`Digest`) and `--late`
  (`withOnSteps`, set by `RunEach`, `WithFor`, `Held`, `Fired`, `Values` and
  `Sweep`), so the sweep's, `WithFor`'s and `Held`'s calls after the first go
  straight to steps, and don't try points up to the bound each time. Where
  there is no collector (every call but `RunEach`'s) nothing shows the note:
  the rule falls back silently.
- **`--compare`** works a rule out on points on one side and on steps on the
  other (one fell back, the other didn't: a PR that widens a window) as a
  rule that couldn't be replayed: `verdict.OnStepsMixed` is its reason in
  `CompareText` and `CompareMarkdown`, its firings and catches are left out,
  and an incident it alone caught is not known, so it is not in `Lost()` or
  the gate. Its pages can't be taken out of the pages worked out, its
  alerts grouped with other rules' into one notification, so where it told
  of a firing on either side those are not known (`pagesMixed`), and a
  budget of pages is neither held nor broken, as when a work-out stops
  short. Both on steps (both fell back, or the option off) compare as
  usual.
- **Batches don't span a gap**: an evaluation whose window starts 1,000 of
  the finest step or more after the batch's last window ends starts a batch
  of its own (`reduceGap`), so a rule every hour with a minute's window asks
  61 points an evaluation, not the 10,000 between. `Plan` follows.
- **The fallback's asks are the option's**: `Replaying.Apply` gives the
  scrape interval to the asks of `Graph.OnSteps()` as well, so a direct
  reduce over an odd offset, which is an ask only on steps, is asked as the
  option asks it.

## Two Loki data sources in one condition

A Grafana rule whose condition reads two Loki data sources is refused
today ("its condition reads two Loki data sources"). Grafana asks each
query of its own data source; the replay can too, as it asks a Loki query
beside a Prometheus condition of its own Loki (`Graph.Aside`, reached by
`asideFor`: Grafana's data source proxy by the query's uid with
`--grafana`, or `--loki`).

**Design.** The rule's history is still one: Prometheus when any query is
PromQL (`Together`, every Loki query aside by its uid, as now for one), and
otherwise the first Loki in the order of the condition's queries by refId
(`Logs`), the queries of each other Loki aside by its uid. A paired reduce
already asks each source of `side`; a source of the second Loki is one
more side. Where a Loki can't be reached (rules read from files with one
`--loki`, which is one Loki, not two data sources), the rule is refused
for that reason, naming the data source: read the rules with `--grafana`
to ask each Loki through Grafana. Nothing pairs across two Lokis that
doesn't pair across a Loki and Prometheus: Grafana's math joins by labels
and its paired points by time, whichever data source gave them.

**Tests.** The refusal goes for `--grafana` (a rule of two Loki data
sources, each asked of its own side, the requests counted by `Plan`),
stays for one `--loki` with its new reason; a paired reduce over a
Prometheus and two Loki queries. Real Grafana in `test/e2e/loki.sh`: a
second Loki data source provisioned with its own uid on the same Loki
(`LkTwoLokis`: the shop's errors on one, the cart's on the other, math
over both, as `LkMixed` is over Prometheus and Loki).

**As built.** `Graph.Lokis` holds the uids of the Loki queries when there
are two or more, and a condition with no PromQL query puts the first Loki
query by refId as `Graph.Logs`, the history the rule is replayed on; every
other Loki query is `Aside` by its uid, so `Plan` and `Run` ask each data
source of its own and `Plan` names them `grafana/<uid>`. A reduce over such
a query is as aside as the query. Where the rules are read from files with
one `--loki` and no `--grafana`, `Replaying.OneLoki` is set and the rule is
listed with the reason naming the data sources and saying to read the rules
with `--grafana`, as one Loki address can't tell them apart (the design had
this as a refusal for every case; with `--grafana` none is). `serve` and
the preflight set it the same way. `test/e2e/loki.sh` provisions a second
data source (uid `loki2`) of the same Loki for `LkTwoLokis`, not run at the
time of writing.

## Not done, and why

- **A reduce or threshold over range queries of both kinds**: Grafana pairs
  their points by time at two steps. Designed ("A reduce over Prometheus and
  Loki points together"), not built; refused, with its reason, until it is.
- **Sub-second phases.** Built in 0.76 as
  [states.md, section 12](states.md#12-a-groups-fraction-of-a-second): a
  placed group is evaluated at its place to the millisecond, and a placed
  Loki group is asked on Loki's grid with its ranges moved back by an
  offset, one point an evaluation. What stays: Loki asks at the nanosecond
  and the place is the millisecond below, so a line stamped in that last
  millisecond is the limit; and an expression the reader can't move back is
  asked as before, at its place to the second, and said.
- **A ruler that started within an interval of the period.** A placed
  group is replayed from its evaluation before the period, as one that ran;
  a Loki ruler restarted just before the period (or a rule file loaded
  then) hadn't run it: measured, a restarted Loki ran its 1m group first
  two and a half minutes on, and the replay had a firing from an evaluation
  that never happened, which `ALERTS` doesn't have. Lapilli can't know when
  the ruler began; `test/e2e/loki.sh` waits for the groups to have run.
- **Recording rules** in Loki's ruler, as in Prometheus's, aren't alerts,
  and aren't read.
- **Changing Loki's rules** (changes.md). Loki's configuration API is
  Cortex's, which the ruler path writes; a proposal for a Loki rule was for
  a person. Built for v0.70.0 for the rules its API gives
  ([rulers.md](rulers.md#lokis-ruler)). For v0.72.0 its rule files go the
  git path too: a rule read with `--loki-rules` is edited in its file, as
  LogQL, and a rule is added to a Loki rule file or to Loki's ruler
  ([changes.md](changes.md)). What a file read as Loki's drops
  (`keep_firing_for`, `query_offset`) stays in the file, which the edit
  doesn't touch, and isn't added to it.

## Builder's decisions

Taken while building; each is open to the review.

- **Grafana's proxy, not the data source's URL.** The URL a data source
  shows is the one Grafana reaches, and its tenant header and credentials
  are secrets the API doesn't give: asking Loki directly would need them
  all again, per data source, and would ask a Loki other than the one
  Grafana did when one was wrong. The cost is that Grafana carries the
  replay's queries.
- **Loki rules beside the others**, as `--alarms`, not one source more to
  pick one of.
- **Where a Loki group runs is read, not stored**, with the rules each
  time; it is a fact of the ruler, as a Grafana data source's scrape
  interval is.
- **Data source types that aren't PromQL or LogQL are listed**, by a list
  of the types known to speak PromQL. A data source of a PromQL type not on
  the list says so, rather than being replayed as before: such a type
  should be added.
- **Reduces in Go only for Loki**, Grafana's reduce expressions and its
  classic conditions' reducers alike. PromQL's stay subqueries, which
  Prometheus works out near its data, and measured against Grafana.
- **Every request to Loki is a GET**, for the proxy, which a long query could
  take past a URL's length; none of those measured came near.
- **`query_range`, not an instant query an evaluation**, for every replay:
  a day is a few requests, not 1,440 a rule. A log shipper sends lines a
  second or two after they were written; Loki's ruler sees what had arrived,
  the replay everything: `--late 2s` replays as if each line arrived two
  seconds late, as for a cloud's metrics (states.md, section 4).
- **A Grafana rule's Loki through Grafana's proxy**, decided in review, as
  built.
- **A 400 from Loki on a query beside the condition is not known, not no
  data.** A 400 at replay time is a query that would have failed when Grafana
  evaluated it too, so the rule was in Grafana's error state, which history
  can't show; taking it as no data would make up a state. The rule says it
  (`Failed`, "replayed in part": a query beside the condition failed). The
  Prometheus path takes a 400 on a query outside the condition as no data,
  as Grafana 13.3.1 was seen to (`internal/replay/replay.go`, `condition`,
  the `http.StatusBadRequest` case): left as it is.

## Questions for review

- Decided: a replay evaluates Loki's ruler at the fraction of a second it
  runs at, to the millisecond ("Sub-second phases" in Not done, and
  [states.md, section 12](states.md#12-a-groups-fraction-of-a-second), "As
  built"): the group's place is the millisecond below its last evaluation,
  and the group is asked on Loki's grid, which doesn't take a start off it
  (`alignStartEnd`), with every range moved back by an offset, so the point at
  `t` is the evaluation at `t - o`. Answers are shared between rules of one
  place only.
- Decided in review: a Loki ruler's rule files are read without the
  `keep_firing_for` and `query_offset` Loki 3.7.9 drops, and said; what its
  API gives is trusted.
- Should a Grafana rule on Loki be asked of `--loki` rather than through
  Grafana when both are given? Today `--loki` is for Loki's ruler, and for
  Grafana's rules only when they are read from files.
- Decided: the list of types that speak PromQL stays short, and
  `--grafana-promql-types` adds to it (a fork, a private plugin), so a plugin
  that does and isn't on it needn't wait for a release. The reason a rule is
  left out doesn't name the flag: the reason is in the rule's key, which the
  ledger keeps, so other words would split the rule's history.
- Decided in review: Loki's `max_query_series` is said apart, and a range
  over it asked again in halves (above).
- Decided: no per-evaluation instant queries. A placed Loki group is asked
  one point an evaluation as a range, on Loki's grid with the offset, which
  reads what the ruler's instant query at that time reads (`range_vector.go`:
  `(t - o - r, t - o]`), so a line arriving within the fraction of a second a
  group runs past its second is seen, at fewer requests than the instant
  queries would be, and `--check-replay` checks the replay as it asks
  (states.md, section 12).
- Decided: the paired evaluation replays a reduce over math of one kind's
  range queries too ("A reduce over math of one kind's range queries, on
  Grafana's points", built in 0.76).
- Should a paired source be asked only at the times that can be shared
  (multiples of both steps) when every step under the reduce pairs two
  series? Fewer points off the defaults, none fewer at them; a source's no
  data still needs its own grid, so it isn't designed in.

## As built

As above. Measured against Loki 3.7.9, Grafana 13.3.1 and Prometheus 3.5.0
run in Docker for an hour, logs written every second, each stamped at .95
of its second and sent before it (so none was late, and none fell in the
fraction of a second a Loki group runs past its second): the shop's errors,
two a second for 40s of every three minutes; the cart's, one a second for
the first minute of every five; an api's latency, 900 for 20s of every two
minutes; and a stream there for two minutes of every ten. Nine Loki ruler
rules in four groups, at 10s, 20s, 30s and 1m, placed 2s to 14s into their
intervals: `count_over_time`, `rate`, `bytes_over_time`, `max_over_time`
and `quantile_over_time` over an `unwrap`, `absent_over_time`, `sum by`, a
`for`, and the `keep_firing_for` and `query_offset` Loki drops. Seventeen
Grafana rules on Loki: instant queries with NoData, OK and KeepLast; range
queries reduced by `last`, `max`, `mean`, `sum`, `count` and `min`, at 1s,
3s and a query's own 10s with `$__auto`; a math expression over two
queries; a `for`; series by level that come and go; and a classic
condition (listed then), a condition on Prometheus and Loki together and one
on MySQL, which are listed.

`lapilli verdict --check-replay` over forty minutes, 19:35 to 20:15:

| | v0.26.0 | as built |
|---|---|---|
| Loki's ruler (v0.26.0: its files, as Prometheus rules) | 23% (13 alike, 4 only replayed, 39 only real; 5 rules not replayed) | 100% (88 of 88) |
| Grafana on Loki | 20% (31 alike, 4 only replayed, 122 only real; 4 rules not replayed) | 100% (166 of 166) |

Built after, for the same Grafana: classic conditions over Loki, and a Loki
query beside a condition that reads Prometheus. They are tested with
stand-ins (`lokiclassic_test.go`, `lokiaside_test.go`), and the rules of
both shapes are kept with the recording (`rules.yaml`: each classic reducer
over Loki, a range, `no_value`, conditions joined by each operator, and a
condition on Prometheus with a Loki query beside it, instant and range),
for the next recording to measure: the answers they ask for aren't recorded
yet, so `TestRealLokiGrafana` says those rules' requests are not recorded
until it is.

Each firing starts and ends at the same evaluation as Loki's or Grafana's,
but for one on when the period starts, which was seen only from its
group's first evaluation in it: a placed group is now replayed from its
last evaluation before the period (states.md, section 5), asking its query
for the interval before. The recording is kept as test data
(`internal/replay/testdata/loki-3.7.9`, `grafana-13.3.1-loki`) and replayed
by `TestRealLoki` and `TestRealLokiGrafana` on every change.
`test/e2e/loki.sh` runs a smaller set against real servers in CI: its
first runs found that a SQL rule said "no PromQL expr", as a rule that
couldn't be read never had its data sources' types asked (fixed: it is read
again once they are), and the firing on at a period's start (its check
once started on a minute no firing ends near, which the replay from the
evaluation before the period no longer needs: it starts on any minute, two
minutes after the ruler's groups have all run).

## A `for` one line can't outlast (0.70)

A rule that counts events can be given a `for` one event can't wait out
(content.md, `rules.Rule.ForOutlasts`): `increase(restarts[30m]) > 0.5`
holds for 30 minutes after one restart, so `for: 1h` fires only on
restarts that keep coming for an hour. Until 0.70 that was said of PromQL
alone. A log line is an event the same way, so it is said of LogQL too:

- **Which values.** `count_over_time`, `rate`, `bytes_over_time` and
  `bytes_rate` of a stream's lines over a range: the stream selector, its
  pipeline, then the range, with an `offset` after it or not. Summed or
  maxed by some labels or not, times or over numbers or not, as of PromQL.
  Of a condition of comparisons joined by `and`, each that counts lines,
  the longest range.
- **What one line comes to.** `count_over_time` one; `rate` one over the
  range's seconds; `bytes_over_time` its bytes, taken as one at least, so
  only a bound one byte passes says it (`> 0`, `>= 1`); `bytes_rate` that
  over the range's seconds. The bound must be one no line doesn't pass and
  one line does, as of PromQL: `count_over_time(...) > 5` counts bursts,
  not an event, and says nothing.
- **Where.** A Loki ruler's rule, and a Grafana rule on Loki whose
  condition compares its one instant query's value, as it is or through
  `last`, `max`, `min` or `mean`, with a threshold of one number or one
  math comparison: what the PromQL path already takes of a Grafana rule.
- **What isn't.** A pipeline that unwraps a label (`| unwrap latency`):
  its values are taken, not its lines, so `rate` of it is no count. A
  range before the pipeline, which LogQL reads too, isn't read. A comment
  Loki reads that PromQL doesn't (`//`, `/* */`) outside a string leaves
  the whole condition unread, as what is read of it is by PromQL's rules.
  A Grafana range query, as for PromQL: its points one line can hold for as
  long again as its range. `absent_over_time`, `*_over_time` of an
  `unwrap`, `or`, `unless`, a value added to another: nothing said.

What is said is what PromQL's rules get: the report's line under the rule,
`for_outlasts` in `--json` and on a proposal, the content check's fact, a
longer `for` never suggested as long as the range, and, with no record,
every firing an event that happened (`verdict.Unrecorded.Events`).

## What the reviews found

Two reviews before release, one as an attacker and one for correctness,
found these. Each is fixed, with a test that fails without the fix:

- **Too fine a step held memory without bound (attacker M1).** A Grafana
  Editor's rule asking Loki every millisecond over a 10s window made
  `serve` hold about 2.8 GB a series a day, past the chart's 1Gi; a rule
  file's group interval of a nanosecond asked the day before in requests of
  1,440ns until the run's deadline, and the run recorded nothing. A step
  under a second isn't replayed, and says so; the day before is looked
  through no finer than a second; a reduce is worked out a batch at a time.
- **Points at a millisecond step were lost (attacker M2, correctness C1).**
  Read as float64s; read as written now (above). A real Loki 3.7.9's answers
  at six such steps are kept as testdata: 50, 50, 25, 26, 25 and 20 points
  of 101, 101, 101, 101, 101 and 83 were kept before; all are now. A four
  hour `count` rule that Grafana fired at every evaluation never fired in
  the replay.
- **A Loki rule could pass for a Mimir rule (attacker L3)**: named apart now.
- **Proposals (attacker N1, correctness C8).** A rule from Loki's API could
  be taken for `--ruler`'s, its proposal then refused for ever, or for a
  git file's; now deliberately for a person.
- **A Loki token over plain http (attacker N2)**: warned of.
- **`$__interval` (C2)** was the step; it is the query's interval.
- **`serve` with Loki's rules alone (C3)** read nothing; it reads them, and
  needs `--prometheus`, as the docs now say.
- **An agent's compare (C4)** sent a changed Loki rule's LogQL to
  Prometheus; it keeps the rule Loki's.
- **The chart (C5)** refused `es` and `ja`.
- **Grafana's step (C6)**: a query's own step times its resolution, no
  floor; a resolution 1 to 5 or 10; a model without `queryType` is a range
  query. Measured on Grafana 13.3.1 and kept as testdata.
- **VictoriaMetrics' plugin's old id (C7)**, replayed in 0.27, was listed;
  it is replayed again.
- **The docs (C9)**: what "alone" means for `serve`; the chart's and the
  site's languages; what a failed bundle check stops; the cosign command,
  which needs the certificate's identity and issuer, and `--source-ref`,
  without which an older genuine archive passes; both checked against
  v0.27.0's real attestation.

A verification of those fixes found M1 bypassed by a query's own step of a
second over a long window (fixed: a query Grafana can't run isn't
replayed, above); the halving stopping at two evaluations, where the
ruler asks one (fixed); `compare` dropping `keep_firing_for` from a rule
Loki's API gives (fixed: only a rule file's); a step or `queryType` Grafana
can't read replayed as if it could (fixed); and the chart refusing a
Loki ruler's rules alone through `extraArgs` (fixed). A file read with both
`--rules` and `--loki-rules` gave the Loki rule the other document; its
proposal was for a person only by accident, and is now by design.

## Running the measurement again

`test/e2e/measure.sh` does it (states.md, "Running the measurement again"),
Loki and Grafana included: Loki with its ruler on, rules from a directory
(the recording's `rules.yaml`: Loki's configuration API's answer, a file to
its groups), and `remote_write` to the Prometheus run with
`--web.enable-remote-write-receiver`; Grafana with its state history
written to the same Prometheus, and data sources `loki` (Loki), `prom`
(Prometheus) and `orders` (MySQL, which needn't be there); a Viewer's
service account token. `test/e2e/loki.sh` sets up the same by hand for CI.
The log lines are written every second by `test/e2e/measure-feed`, each
stamped a fraction of a second past the whole second it is for and sent
before it. A group runs a fraction of a second past its second, and a line
stamped in that fraction is in what the ruler reads but not in what a replay
at the second reads, so the feed asks the ruler when each group last ran
(`lastEvaluation`, every half minute) and stamps past the latest fraction of
them all, half way to the next second (.95 until it has asked). The lines:
the shop's info,
a line a second; its errors, two a second for 40s of every three minutes;
the cart's, one a second for the first minute of every five; the api's
latency, 900 for 20s of every two minutes and about 100 otherwise; and
`gappy`, a line a second for two minutes of every ten. The period starts on
a minute with no firing about to end, as above (`GappyQuiet`, firing until
the stream's lines come back, ended at its group's first evaluation after a
period that began as they did; the replay missed it until it started a placed
group from its last evaluation before the period, and `TestRealLoki` no
longer moves what really fired to match). `TestRealLoki` and
`TestRealLokiGrafana` are recorded into `loki-VERSION` and
`grafana-VERSION-loki`, with their `period.json`, as the script does:

```
LAPILLI_RECORD=http://127.0.0.1:28391 LAPILLI_RECORD_DIR=loki-3.7.9 \
LAPILLI_RECORD_LOKI=http://127.0.0.1:28393 LAPILLI_RECORD_GRAFANA=http://127.0.0.1:28392 \
LAPILLI_RECORD_GRAFANA_TOKEN=FILE go test ./internal/replay -run '^TestRealLoki$'
```

Grafana holds the rules of every recording; the export the test keeps is
the folder `Logs`'s.
