# Replaying what happens around a rule's condition

Status: built, on the branch for v0.25.0. Under
[GOVERNANCE.md](../../GOVERNANCE.md) a change to how a firing is judged
needs a design first; this changes which firings a replay finds, not how
one is judged, and nothing in the ledger, so it is written down beside the
build, as one pull request, and waits its week there. The companion to
[fidelity.md](fidelity.md), which sets a replay beside what really fired:
this is what that comparison found wrong, and what was done about it.

## Why

A replay reads a rule's condition against history. What fires is more than
the condition:

- **Grafana when a query returns nothing.** Its rule then goes to the state
  its `noDataState` names: `NoData` (the default), `Alerting`, `OK`, or
  `KeepLast`. With `NoData`, Grafana sends an alert of its own,
  `DatasourceNoData`. A rule written as a filtering query (`errors > 5`)
  returns nothing whenever all is well: left at the default, it pages
  whenever all is well. The replay saw none of it.
- **Grafana when a query fails:** `execErrState`, `Error` (an alert of its
  own, `DatasourceError`), `Alerting`, `OK` or `KeepLast`.
- **Grafana when one series of several goes:** the alert stays as it was for
  `missing_series_evals_to_resolve` evaluations, two by default, and then
  resolves. The replay resolved it at once.
- **Classic conditions** were written as PromQL, which has nothing like
  `diff`, `percent_diff` or the `no_value` evaluator: such rules weren't
  replayed. Those that were lost Grafana's no data, its null and NaN
  handling, and `logic-or`.
- **Metrics that arrive late.** A rule evaluated at 10:00 sees what had
  arrived by 10:00; a replay a day later sees what arrived since, too.
  Prometheus has `query_offset` for this; Grafana a query window that ends
  before now (`relativeTimeRange.to`). The replay read neither.
- **Where Prometheus places a group in its interval.** A group with a one
  minute interval is evaluated at the same second of every minute, set by
  a hash of its name and file. The replay evaluated on the minute.

And near misses by value, which say "with 0.87 in place of 0.9 it would
have caught INC-12", read only a single comparison. A Grafana math
expression joining comparisons with `&&` or `||`, and classic conditions,
were read as a whole and had none.

## How it was measured

Against a real Grafana 13.3.1 and Prometheus 3.5.0, run in Docker for an
hour, Grafana writing its state history to Prometheus as `GRAFANA_ALERTS`.
Every query is a function of `time()` alone, such as
`vector(1) and on() (vector(time() % 300) < 150)`: what the replay reads is
exactly what Grafana and Prometheus read when they evaluated it. Twenty-one
Grafana rules: each `noDataState` with no `for` and with `30s`, a series
that goes missing, a classic condition with each reducer PromQL has no
function for, `count_non_null`, `avg` over NaN, `median` and `count`
joined by `or`, a window ending two minutes before now, a classic condition
going no data, a math `&&`, and a query that always fails. Six Prometheus
groups: the same 40-second window every three minutes, at a one-minute
interval, in five groups placed differently, and one group with
`query_offset: 1m`.

`lapilli verdict --check-replay` over the 44 minutes first recorded (57
for Prometheus), before and after (measured again after the review, with
more shapes: see "As built"):

| | v0.22.2 | this |
|---|---|---|
| Grafana: firings alike | 56% (72 alike, 15 only replayed, 41 only real) | 100% (131 of 131) |
| Grafana: rules that couldn't be replayed | 7 | 1 (the failing query) |
| Prometheus, rules from its API: alike | 82% (19 replayed that never fired) | 100% (85 of 85) |

What was recorded last is kept as test data
(`internal/replay/testdata`), with a test that replays it on every change
and wants each firing the same, starting and ending at the same
evaluation (`TestRealGrafana`, `TestRealPrometheus`). How to run it again is
at the end.

## 1. No data and errors (Grafana)

Read from Grafana's source (`pkg/services/ngalert/eval`, `.../state` in
13.3) and checked against it running.

**When an evaluation is NoData.** When any one of the rule's data source
queries returns nothing, whether the condition reads it or not: Grafana
runs every query. Then the result is one NoData result for each
data source, labelled `datasource_uid` and `ref_id` (the refIds that
returned nothing, joined by commas). Also when the condition comes to
nothing (a math join that pairs nothing) and when classic conditions say
no data; those have no labels.

**What it becomes**, by `noDataState`:

- `NoData`: an alert of its own with those labels, pending for the rule's
  `for` and then in the NoData state, which fires. The rule's other alerts
  are missing from the evaluation, and resolve as missing ones do. Grafana
  writes it to `GRAFANA_ALERTS` with `grafana_alertstate="nodata"`, and the
  replay gives its firing that label too, so the two can be told apart from
  the rule's alerts and set beside each other.
- `Alerting`: every alert Grafana has for the rule (those of the last
  evaluations, firing or not) is held as alerting, pending first for those
  that weren't; with none, an alert with the NoData labels.
- `OK`: every alert the rule has resolves; with none, nothing.
- `KeepLast`: every alert stays as it was, a pending one still counting
  towards its `for`; with none, nothing.

**States, as Grafana's state manager keeps them.** Each alert is Normal,
Pending, Alerting, Recovering (`keep_firing_for`) or NoData, and moves
only on an evaluation's result for it, `for` and `keep_firing_for` worked
out there; the replay fires an alert at the evaluations it is firing at
(Alerting, Recovering, NoData), with no `for` or `keep_firing_for` of its
own after. A Grafana rule that changed starts its alerts afresh.

**A series that goes** while others stay: its alert stays as it was, a
pending one pending and never firing while gone, until it has been missing
for `missing_series_evals_to_resolve` evaluations (2 by default); then it is
Normal at once, with no Recovering, so `keep_firing_for` doesn't hold it.
One in the NoData state, or pending because of no data, goes after one.

**A value that isn't a number** (NaN, from `$A / $B` with both 0) is
Alerting, as Grafana reads any value but 0. The replay passed it over.

**To know which alerts Grafana had** when a period starts, the replay works
the states out from before it: one evaluation longer than
`missing_series_evals_to_resolve` takes, or an hour for `Alerting`, `OK`
and `KeepLast`, which act on the alerts there are; a day at most; and the
rule's `for` and `keep_firing_for` besides. A stretch of no data longer
than that, running into the period, is replayed as if Grafana had no alert
for the rule.

**No data or no history.** A query that returns nothing may have nothing
because nothing is there, which is Grafana's NoData, or because the
history isn't: before the server's retention starts, before the metric
existed, or on another data source than the one Lapilli reads. So a query
is taken to have returned nothing only once it has returned something: in
the evaluations replayed so far, or, asked once, in the day before the
first that came up empty (`count_over_time((q)[1d:5m])`). Until then,
nothing it returns is NoData, and an evaluation whose condition comes to
nothing because of it leaves the alerts as they are. The server's own
first sample time (`prometheus_tsdb_lowest_timestamp_seconds`) isn't
asked for: only a Prometheus that scrapes itself keeps it, and Thanos,
Mimir and the managed services don't answer for it alike; a query's own
history tells it every way. A rule whose query has returned nothing for
more than a day, a filtering query on a system that has been well that
long, is replayed as quiet, where Grafana sent NoData all along.

The alert Grafana made in that time, of a query that had nothing yet, is one
the replay doesn't have, and it can outlast the query's first data: it goes
as a series that goes does (above), unless the rule has no data of its own
then, which acts on every alert the rule has, that one among them. Measured
on `test/e2e/loki.sh`'s `LkNone` (`noDataState` `Alerting`), whose Grafana
ran a few seconds before the logs began: logs that began after 150s of the
rule's five minutes had points only where `$B` is NaN, so the rule had no
data to the five minutes' end and held the alert of its first evaluation
(`datasource_uid`, `ref_id`), which was still there at the first evaluation
with data and gone at the second. A period that began on that evaluation
had one firing the replay didn't (2 runs of 26). The test starts Grafana
once the logs have begun.

**Errors of a query aren't replayed** (those a condition's own math makes, a repeat of labels or a step past Grafana's memory limit, are: section 6). History can't say when a query failed: a
Prometheus that was down leaves the same gap as a series that wasn't
there. Rather than guess, the replay says so:

- `--check-replay` and `serve`'s check leave Grafana's error alerts out of
  what really fired, `GRAFANA_ALERTS{grafana_alertstate!="error"}`: the
  replay can't be right or wrong about them. `--check-replay` says, by rule,
  how many it left out, where errors did happen. With `execErrState:
  Alerting` an error makes the rule's own alerts fire, which nothing tells
  apart, and those are counted as firings the replay missed.
- No rule is marked for it otherwise: nearly every Grafana rule fires on an
  error (`Alerting` is the default), so a mark on each would say nothing.

Defaults are Grafana's provisioning defaults: `noDataState` `NoData`,
`execErrState` `Alerting`. Its exports always write both.

## 2. Classic conditions

Evaluated in Go, as Grafana's `ConditionsCmd` does, and no longer written
as PromQL. Each condition reduces every series its query returned and
compares; it holds when any series passes, and is no data when every series
reduces to none (or there is none). Conditions join in order, by their own
`and`, `or` or `logic-or`, which stops at the first that holds; no data
comes before firing. Evaluators `gt`, `lt`, `gte`, `lte`, `eq`, `ne`, the
four ranges (either way round, as Grafana takes them) and `no_value`.
`no_value` holds for a series that reduces to none; a query that returns
nothing at all has already made the evaluation NoData, as Grafana has it,
and as it was seen to do running.

Reducers are as Grafana defines them in `pkg/expr/classic/reduce.go`. What
the replay asks the server for, per condition:

| reducer | asked as | |
|---|---|---|
| `count` | `count_over_time((q)[W:R])` | every point, NaN too |
| `count_non_null`, `sum` | `…_over_time(((q) >= -Inf)[W:R])` | NaN left out (`>= -Inf` fails only NaN) |
| `median` | `quantile_over_time(0.5, ((q) >= -Inf)[W:R])` | NaN left out; every point, as a sample counts once for each of Grafana's points it was the newest at |
| `avg` | `avg_over_time(((q) >= -Inf)[W:R])` | NaN left out; every point, as a sample is weighed by the seconds it was the newest (`S` with `--grafana-points=false`) |
| `min`, `max` | `…_over_time(((q) >= -Inf)[S])` | |
| `last` | `((q) >= -Inf) or last_over_time(((q) >= -Inf)[S])` | the query's own value at the evaluation; for a series that ended in the window, its last |
| `diff`, `diff_abs` | the newest number, as `last`, and the number at the window's start, `last_over_time(((q) >= -Inf)[R/2:R] offset w)` | worked out in Go |
| `percent_diff`, `percent_diff_abs` | as the diffs, and how many numbers there are, `count_over_time(((q) >= -Inf)[W:R])` | one number alone differs from itself by nothing, 0 too, as `calculateDiff` has it |

`R` is how far apart Grafana asks for the points, measured on Grafana
13.3 through its `/api/v1/eval`: the query's `interval`, else its
`intervalMs`, 1s when it has neither (the data source's scrape interval
doesn't come into it), or more for a long window (2s for six hours, 10s
for a day), as `maxDataPoints` and Prometheus's 11,000 points ask. Grafana
asks from the window's start to its end, both in; `W`, the window and half
a point, holds exactly those points whether the server's subqueries leave
out their start (Prometheus 3) or not (Prometheus 2).

`S` is the scrape interval, `[w + S/2 : S]`, when `--scrape-interval`
gives it: a series scraped every 15s has the same numbers at 15s as at
Grafana's 1s, each held until the next scrape, so `min` and `max` come out
the same. Without it, `[w:]`, the server's own resolution. A reduce that
counts points, or that weighs them (`median`: the middle of the points,
each sample counting once for each of Grafana's points it was the newest
at, so over five minutes of a series scraped each minute the middle of a
ramp is a sample's own value, where at the scrape interval it is the mean
of two; `avg`, the mean of them, a sample weighing as many as the seconds it
was the newest, so that at the scrape interval, where each weighs alike, it
isn't Grafana's, and over 60s of `t % 10` is 2.31 on 13 points 5s apart where
Grafana's 61 give 4.43), needs them all, at `R`. With
`--grafana-points=false` an `avg` is asked at `S` as it was before 0.76
(`Ask.Weighs`, which `Graph.AtTheScrape` takes off), and a `median` stays at `R`. The same holds for a reduce folded over a
range query. Asking Grafana's 1s points of a reduce
that doesn't need them has the server work out sixty times as many for the
same answer: over 600 series, a day of a ten-minute `max` asked at 1s was
refused by Prometheus 3.5 (422, too many samples); at 15s it took 3.0s, at
the server's own 0.48s. The newest number, `last` and the diffs', is the
query's own value at the evaluation, which is exactly Grafana's newest
point, whatever the window.

For the diff reducers, a series with no point at the window's start (it
appeared within the window) has its first number asked for over the window
itself, at `R`: Grafana takes the first in the window. Its first number
stays the same until the window passes it, so it is asked for once for
each series, not once an evaluation; a question that fails fails the
rule's replay ("query failed"), rather than reading as no data.

An instant query's value is compared as it is; Grafana passes the reducer
over.

Over Loki, which has no subqueries, the reducers are worked out in Go from
the points of the range query, as Grafana's are (`rules.ClassicReduce`):
[loki.md](loki.md), section 2.

What it costs: two or three subqueries for each condition, at Grafana's
resolution only where points are counted or weighed (`count`,
`count_non_null`, `sum`, `median`, `avg`, and the percent diffs' count); the rest at the scrape interval or
the server's own; the newest number as an instant value.

## 3. Near misses by value

- **A math expression joining comparisons with `&&` and `||`**, in brackets
  or not: each comparison of an expression with a number is a number of the
  rule's (a `Bound`), named by what it compares (`$A`). A comparison under
  `!`, or inside arithmetic, isn't one: it decides the other way, or not
  alone. The value read for one is, at each evaluation, the value it
  compares where the condition turns on it, holding with it holding and not
  without: worked out by evaluating the condition twice, with that
  comparison said to hold and said not to, series by series. Where it holds
  either way, the value is as near as can be (±Inf); where neither, it
  isn't one. So the near miss says the number that would have caught the
  incident, how close the value came, and which comparison. A comparison
  beside something that isn't one (`$A > 5 && $B`) is read the same way.
- **Classic conditions:** each `gt`, `gte`, `lt` or `lte` number, named by
  its reducer and query (`avg(A)`, or `A` for an instant query). Its value
  at each evaluation is the largest of the series' reduced values (the
  smallest, below), where the conditions' outcome turns on it, as for math.
  A range's two ends are numbers too, looked at by replaying the rule with
  nearer numbers, as PromQL's `or` operands are. `eq`, `ne` and `no_value`
  have no direction to come near from.

A proposed change to such a number backtests like any other; Grafana's
thresholds are still changed by a person, in Grafana.

## 4. Metrics that arrive late

What can be modelled is a fixed delay: each evaluation at `t` sees what had
arrived by `t`, the history up to `t − lag`. The replay asks each of the
rule's queries at `t − lag` and keeps its answer at `t`.

- **`query_offset`**, a Prometheus group's (Prometheus 2.53 and later):
  Prometheus does exactly this. Read from rule files and PrometheusRules.
  The rules API doesn't say it, so rules read from it are replayed without.
  Prometheus writes `ALERTS` at the query's time, not the evaluation's, so
  the check sets such a rule's firings that much earlier before matching:
  those of the rule whose labels they carry; of rules of one name in
  several groups whose offsets differ, and either of which could have fired
  one, it is left as it is.
- **A Grafana query's window ending before now** (`relativeTimeRange.to`):
  Grafana asks `[t − from, t − to]`. The replay read the window as ending at
  `t`. It reads it as Grafana does now.
- **`--late DUR`**, for `verdict` and `serve`, opt in: replay as if every
  metric arrived `DUR` after its time. `--late PATTERN=DUR` for the rules
  whose name, or the file or cloud they came from, matches; repeatable, the
  first that matches counting. The lag a query is asked at is the longest of
  `--late`, its own `query_offset` or window end: a rule that already reads
  far enough back sees everything.

What can't be modelled, and isn't claimed: a delay that varies. Prometheus
keeps a sample's time, not when it arrived, so history can't say that the
live rule saw a gap at 10:00 that was filled at 10:03, nor that an
out-of-order sample came in later. The replay of a lagged rule is exact for
a selector whose samples all arrived `DUR` late, while the lookback covers
`DUR`; a range function (`rate(x[5m])`) live saw its window cut short at
`t − DUR`, and the replay reads the whole window ending there.

**Rules on a cloud's own monitoring** (CloudWatch alarms and Google Cloud
policies read from their lists) are marked "replayed in part" unless
`--late` covers them: Google Cloud lists, for each of its metrics, how long
after sampling it can take to be visible (up to several minutes), and
CloudWatch documents data points that arrive after an alarm has evaluated.
Every cloud read alike.

## 5. Where Prometheus places a group

Prometheus evaluates a group at the same offset within each interval,
`hash(name, file) % interval`. A replay on the minute evaluates up to an
interval sooner or later; for a condition that holds for less than an
interval, whether it fires at all depends on the offset: in the
measurement above, of five groups with the same 40-second window, three
fired every three minutes and two never did; the replay on the minute fired
all five.

**Built, for rules read from an API that runs them** (`--loaded-rules`, and
`serve` with it): its rules API says when each group last ran, and the
offset is that time within the interval, to the millisecond (to the second
until 0.76: section 12). Such a group, at an
interval a whole number of `--step`s, is evaluated at its own times. The
rules API of Prometheus, Thanos, Mimir and vmalert says `lastEvaluation`;
where it doesn't, the group is evaluated on the steps' grid, as before.

**Rule files: from the rules API, by the group's name.** The hash takes
the name and the path Prometheus loaded the file from, which a file on
Lapilli's disk doesn't say (`/etc/prometheus/rules/prometheus-k8s-rulefiles-0/...`
for the Prometheus Operator). The rules API does, for each group it runs.
So, when rules are read from files and the history's server (or a Loki
ruler) lists a group of the same name, the group is placed as the server
places it: one request of the API for a run (`lapilli serve` asks it with
each read of the rules, as a read it can do without, and keeps what it last
read), not one a rule. Prometheus's hash is xxhash of the group's `file`
and `name` labels, modulo the interval in nanoseconds, and which bytes of
the label set it hashes depends on the build: Prometheus 3's default (string
labels) writes each string's length as one byte below 255, else 0xFF and
three bytes, little endian (measured on 3.5.0); Prometheus 2's string labels
build writes a uvarint, the same below 128 bytes and not from there, which
is where an Operator's rule paths (130 to 180 bytes) fall; the slice labels'
is a third. Lapilli takes the layout that the last evaluations of every
listed group that has run agree with, to the second (the layout's place is
then taken to the millisecond, as the group is asked at it), and at least three of
them (one or two fit a layout by chance, about two in the interval), and
places the file's group by it, at the interval the file gives, so a group
changed in a pull request is placed too. A group that ran at the same
interval is checked against its own last evaluation, and refused, with
why, where the hash doesn't give it. Where no layout agrees (Thanos Ruler,
Mimir, and the managed services may place groups their own way, vmalert
at random), or there are too few groups to tell, it takes where the group of
that name last ran, if the file's interval is the one it runs at. A group
isn't placed, and is replayed on the steps' grid as before, when the API
lists its name twice (two files), or not at all, when it hasn't run, or
when no layout agrees and the interval differs. A group whose file gives no
interval runs at the server's global `evaluation_interval`, which the API
says for the group: it is placed at that, and replayed as often as the
server runs it, by `Rule.Placed`, which is not the rule's `Interval` and
is in neither its key nor its comparison with another version of it; the run says which, and why (`lapilli verdict` on stderr,
`lapilli serve` in its log), and an API that isn't served, or can't be
read, is said and doesn't fail the run. A Loki ruler's hash can't be checked
(the `file` its API gives is the namespace), so no layout is taken from its
listing, and its groups of rule files are placed by their last evaluation. There is no `--offset`: it would ask a
person for a number per group that the API gives.

vmalert is the exception, told apart by the `concurrency` only its groups
say. It starts a group a while into its interval, at random by the group,
and `lastEvaluation` says when, but it asks each rule, and stamps what
fires, at a time of its own: `eval_offset` past a multiple of the interval
where the group has one, which the API says, or else the time less
`eval_delay`, truncated to a multiple of the interval (`eval_alignment`,
its default). So its groups are placed at `eval_offset`, or on the
interval's own grid, whatever `lastEvaluation` says (Go's `Truncate`
counts from the year 1: a seven-minute group falls six minutes past the
Unix epoch's multiples). A group whose file turns `eval_alignment` off,
which the API doesn't say, is taken as aligned.

**A firing on when the period starts.** A placed group's last evaluation
before the period decides the state the period starts in: a firing on then
may end before the group's first evaluation in the period, and replayed
from the first, it would be left out, though it was on, and a real
`ALERTS` shows it. A placed group (read with `--loaded-rules` or placed
from the rules API, Loki's too) is replayed from that evaluation, whole
steps before the period's start; with a `for` or a `keep_firing_for`, from
an interval before the evaluation that, so the alert pending or held on
there is seen as it was. A rule that took effect after that evaluation (a version's `From`) has no
firing from it. A firing from there that is on when the period
starts is reported from the period's start, as one that held on into it
is, and `--check-replay` sets both sides' so (its clamp); one that ended
before the period isn't reported. Every replay of a firing starts so: `Run`,
a longer or shorter `for` tried (`WithFor`, `Fired`), the stretches a
condition held (`Held`), and the near misses and numbers that ask them; a
firing on at the start that a `for` tried would still have fired is seen by
it too, and one it would have quieted is quieted by the evaluations before
the period, not by where the period starts. `Values` and `NoData` are of the evaluations in
the period alone, and start at its start. What is reported in the period, and the
period's bounds, are as before. The cost is a request for the interval
before the period, and a `for` and a `keep_firing_for` more. A group on
the steps' grid has no evaluation before the period that isn't the
step before.

Grafana places a rule on its interval's own grid, by default, which the
replay already uses.

## Builder's decisions

Taken while building; each is open to the review.

- **The default `noDataState` is `NoData`**, as Grafana's. Rules read from
  a file that leaves it out, whose queries return nothing at times, now have
  NoData firings they didn't, which Grafana sent.
- **A NoData firing is the rule's**, with `grafana_alertstate="nodata"`.
  Grafana names its notification `DatasourceNoData`, but it comes from the
  rule, routed by the rule's labels, and wakes the same person.
- **Classic conditions all go through Go**, not only the new reducers: one
  way of reading them, with Grafana's no data and NaN.
- **A reduce that doesn't count points is asked at the scrape interval**,
  or the server's own resolution, never at Grafana's (review, M1).
- **An hour** of states before a period, for `Alerting`, `OK` and
  `KeepLast`; **a day** at most for any; **a day** looked back for a query's
  first data (review, H1, M3).
- **The phase to the second**, below: an evaluation starts just after its
  slot, and the range query API takes whole seconds.
- **Error alerts are left out of what really fired**; `--check-replay`
  says how many, by rule, but `serve` keeps no count of them: that would be
  a new column in the ledger. No rule is marked for its errors (review, L6).
- **`--late PATTERN`** matches name, file and cloud, rather than a flag per
  source: a source can hold rules that read late metrics and rules that
  don't.

## What it changes

- No ledger schema; no new command. `serve` replays only what its runs
  replay again: a day it has settled keeps the firings the earlier replay
  found, so a ledger shows both, before and after the upgrade.
- `serve`'s check reads `GRAFANA_ALERTS` without error states; its "series
  held nothing" note for the old selector is passed over.
- Rule keys don't change, but for a Prometheus rule with a `query_offset`,
  whose key now has it: such a rule is a new version once. A change proposed
  to it before the upgrade, and not yet carried out, is refused as made to
  a rule that has changed since, and is proposed again.
- `--scrape-interval` goes with a replay too, not only the content check.

## Questions for review

- A rule from a file is placed where the history's rules API says a group
  of the same name runs: built. It can place a group of that name that is
  another one (a rule file Prometheus doesn't load, a group name reused in
  two files, which is refused as listed twice, or a file that isn't the one
  the server loaded); `--check-replay` says when a placement is wrong.
- Should a Grafana rule whose `noDataState` is `NoData` and whose query
  filters (`x > 5`) be told, before anything is judged, that it pages
  whenever all is well? It is a fact about the rule, as the content check
  has others.
- Is an hour enough to find the alerts Grafana had? A rule that has had no
  data for longer looks as if it had no alert.
- `--late` takes one delay for a rule. Google Cloud says each metric's;
  reading them from its metric descriptors would be one cloud's feature
  unless the others say theirs.
- Error states left out of what really fired hide nothing the replay could
  have got right, but a rule that errs all day looks fine beside its
  replay. `--check-replay` now says how many; should `serve` keep it, in a
  column of its own?
- A query that returned nothing for more than a day before a period is
  taken to have no history there: should the look back be longer, or the
  server's own first sample time be asked where it is kept?

## A rule read as Grafana reads it

Found after the review, on Grafana 13.3.1 itself. Grafana's file
provisioning puts environment variables in a rule's title, uid, labels,
durations, states, group and folder (`$VAR`, `${VAR}`, `$__env{VAR}`), and
takes `$$` for a `$`; its export, which `--grafana` reads, writes every `$`
there as `$$`. It takes annotations and each query's model as written, and
doesn't escape them. Lapilli now reads `$$` as `$` in exactly those fields,
and puts in no environment variable: it doesn't have Grafana's
environment, and a rule exported by Grafana has none left to put in.

Grafana's Prometheus data source puts `$__interval`, `$__rate_interval` and
`$__range` in a query before asking; Lapilli asked with them in, which
Prometheus refused. They are put in as Grafana does, as measured through
its `/api/v1/eval`: the step as Grafana writes it (`1s`), the rate interval
as Go writes a duration (`1m0s`: the larger of the step and a scrape
interval together and four scrape intervals, the scrape interval the
query's `interval` or the data source's, which a rule doesn't say, so
Grafana's default, 15s), and the window in seconds (`600s`). The export and
the measurements are kept as test data, and `TestRealGrafanaExport`
replays three exported rules beside what Grafana fired.

Since 0.25.0 the content check routes a Grafana rule by its folder and the
receiver of its notification settings, as Grafana's notification policies
name them; both are among what Grafana escapes. Provisioned from a file
with every `$` written `$$`, Grafana 13.3.1 kept a rule in the folder
`Ops $1`, sent to the contact point `pager $team`, and exported both with
`$$` again; they are read as Grafana has them
(`testdata/grafana-13.3.1-export-notify.*`).

## Beside the changes made through rulers and cloud alarms

Rebased on 0.25.0, which changes rules through Mimir's, Cortex's,
Amazon's and Azure's rulers and a cloud's own alarms:

- A rule's key carries its group's `query_offset` only when it has one,
  as it carries its namespace. A ruler's groups are read by the same
  reader as a file's, so a rule read from a ruler and from the group a
  proposal edits have the same key; no cloud alarm has a `query_offset`,
  and no other key changes.
- A proposal's backtest replayed the rule as read again from the ledger,
  without `--late` and `--scrape-interval`, while the runs replay it with
  them. It is replayed as the runs replay it, whichever way it was read:
  a file, Grafana, a ruler or a cloud's alarms.
- Grafana's rules changed through its API are read back from its export,
  as `--grafana` reads them: the same states, `$` and macros.

## What the review found

A review before release, reading Grafana's state manager again and
running the shapes it found against Grafana 13.3.1 and Prometheus 3.5.0,
found two High, four Medium and eight Low. Each is fixed, with a test that
fails without the fix:

- **H1. Periods with no history became NoData firings.** Before a server's
  retention, before a metric existed, or for a query on another data source,
  a rule at the default `noDataState` fired for the whole gap: a 28-day
  backfill against 15 days of history would have written a 13-day firing for
  each Grafana rule. A query is now taken to have returned nothing only once
  it has returned something, in the replay or the day before (section 1).
- **H2. `for` and `keep_firing_for` were applied after the states**, over
  alerts held through their series going missing. Grafana's state manager
  moves an alert only on a result: a pending alert whose series has gone
  never fires while gone, and a stale one is Normal at once, with no
  Recovering. Against Grafana, `for: 1m` on a series there 60s of 120s never
  fired, and the replay fired it 10s each cycle; `keepFiringFor: 1m` on a
  series that goes fired 14:08:00–14:09:10 each cycle, and the replay held it
  on. The states are now all Grafana's (section 1), and Grafana's alerting
  and recovering series of an alert are read as one firing, as its
  notifications are.
- **M1.** Reduces that don't count points were asked at Grafana's 1s: ten
  times and more the work, refused outright over a day of 600 series
  (section 2).
- **M2.** A window's first number that couldn't be asked for read as no
  data, and was asked for every evaluation a series was younger than the
  window: a day of an hour's window was 1,441 requests, 5.19M points.
- **M3.** A large `missing_series_evals_to_resolve` made the states' warm-up
  years long, or overflowed into none.
- **M4.** Grafana rules alike in several sets (`--compare`, `serve`'s
  comparisons) stopped sharing their requests: the planner and the replay
  started from different times.
- **L1.** `percent_diff` of a window with one number, 0, was NaN, where
  Grafana gives 0. **L2.** A group's place read from a `lastEvaluation`
  past 2262 overflowed (a fuzz crasher, kept). **L3.** The check set back
  every rule of a name by one rule's `query_offset`. **L4.** A rule compared
  over MCP was replayed without `--late`. **L5.** A comparison beside
  something that isn't one (`$A > 5 && $B`) had no near miss by value.
  **L6.** "Replayed in part" was on nearly every Grafana rule. **L7.** What
  the upgrade does to settled days and pending proposals wasn't said.
  **L8.** Over windows longer than ten minutes, `last` and the diffs read
  their newest number a minute old (section 2).

## What the verification found

A second check before release, against Grafana 13.3.1 and Prometheus 3.5.0
run afresh with 27 rules, a second data source whose own scrape interval
(`jsonData.timeInterval`) is 30s, and a gauge scraped every 15s that
spikes every two minutes: H2 held on its 212 firings, and eight more were
found. Each is fixed, with a test that fails without the fix, and measured
again on Grafana 13.3.1 (`TestRealGrafanaScraped`, `TestRealGrafanaChange`):

- **F1. `$__rate_interval` took no data source's own scrape interval.**
  Grafana puts in the larger of the query's `intervalMs` and a scrape
  interval together, and four scrape intervals: the query's own
  `interval`, else the data source's, else 15s. On a data source of 30s
  that is 2m, where Lapilli put in 1m, and a rule Grafana fired throughout
  never fired in the replay. With `--grafana`, `verdict` and `serve` read
  each data source's (`/api/datasources/uid/{uid}`, which a Viewer's token
  reads; `serve` an hour at most before), and a rule's queries are put in
  again with it; one that can't be read is said, and taken as
  `--scrape-interval` says, or as Grafana's 15s. Measured through
  `/api/v1/eval` on both data sources, with a query's own interval,
  `$__interval` and `$__rate_interval` as it, and ten data points
  (`internal/rules/testdata/grafana-13.3.1-macros-ds.json`): the rate
  interval takes the query's `intervalMs`, not its step, which ten data
  points over 10m make a minute.
- **F2. Without `--scrape-interval`, the default, a reduce the server works
  out was asked at the server's own resolution**, its evaluation interval:
  a minute stepped over a 15s spike, and a classic `max` of a minute, which
  Grafana fired eight times, never fired. It is asked at the shortest
  interval the series it reads are scraped at, as `/api/v1/status/config`
  and `/api/v1/targets` say (by the jobs a selector names; every job's and
  the global for one that names none), in `verdict` and `serve`, as the
  range check reads them. Where they aren't served (Mimir, Thanos, a
  managed Prometheus), at Grafana's 1s, as the reduces that count points
  are: right, and the cost M1 found, which `--scrape-interval` spares.
- **F3. At the scrape interval, a firing on a spike started an evaluation
  late.** The server's subquery steps are on the epoch's grid, not the
  scrapes': a sample is seen at the first step after it, up to a scrape
  interval after Grafana's 1s points see it. Widening the window by a
  scrape interval, as the verification asked to measure, moves only its
  end, which `max` and `min` had right. A reduce is asked instead at the
  greatest step dividing the scrape interval, the rule's interval and the
  window, so each evaluation, and its window's start, are steps of the
  subquery, and a sample is seen at the first evaluation after it, as
  Grafana sees it: on the recording, a rule every 10s on a gauge scraped
  every 15s is asked every 5s; asked every 15s, 60 of its 135 firings
  started an evaluation after Grafana (classic `max` and `min`, a reduce's
  `max`) and 20 ended one after (classic `avg`); every 5s, none.
- **F4. A question about the day before that failed read as no history**,
  which took a rule's NoData alert away and said nothing. It fails the
  rule, as a query does.
- **F5. The day before was looked through on a 5m grid**, which missed a
  query there for a minute every 15: Grafana sent NoData, the replay
  nothing. It is looked through as often as the rule is evaluated, a minute
  at most, for when the query last returned anything; asked once for every
  set of rules replayed together, and kept for each Prometheus, so
  `serve`'s next run doesn't ask again while that is within the day.
- **F6. Every data source query was asked, where 0.25.0 asked only what the
  condition reads**: a rule whose condition reads Prometheus, with a Loki
  query for an annotation's values, failed, Prometheus refusing the LogQL,
  where 0.25.0 replayed it. Grafana takes a rule as having no data when
  any data source query returns nothing, the condition's or not
  (`queryDataResponseToExecutionResults`), and fails it only on the
  condition's error (`FindConditionError`); seen, a query beside the
  condition that returns nothing, and one Prometheus refuses as written
  (its answer has no frames), made every evaluation NoData (`ref_id=L`).
  So only the data sources the condition reads are asked, its queries
  outside it too; one of those the server refuses as written is taken as
  returning nothing, as Grafana took it, and one that fails otherwise as
  not known, which doesn't fail the rule and is said. A query on another
  data source isn't asked, nor an expression over it: the rule is replayed
  in part, as whenever that returns nothing Grafana takes it as no data.
  A Loki one is asked since, through Grafana's data source proxy, and the
  rule is replayed whole ([loki.md](loki.md), section 2).
- **F7. Any edit started a rule's alerts afresh**, its annotations too:
  Grafana carried a firing alert across an edit to what the rule says,
  where the replay split it with a gap. Grafana starts afresh only on what
  its fingerprint of a rule holds (`pkg/services/ngalert/schedule/registry.go`):
  its uid, title, folder, group, labels, condition, queries, pause,
  notification settings, `for`, dashboard and panel, and no data and error
  states; not its annotations, `keepFiringFor`,
  `missing_series_evals_to_resolve` or its group's interval. The replay
  restarts on the same. (That is Grafana before 13.4. From 13.4 its
  fingerprint leaves out `for`, the group and a recording rule's settings,
  and replaces the model of a condition that is a threshold expression
  with the refId it reads (`registry.go` at v13.4.0). Lapilli takes the
  Grafana's `buildInfo.version` from its frontend settings: `serve` reads
  it with the rules and keeps it in memory, `verdict` reads it once from
  `--check-grafana` or `--grafana` where it replays more than one version;
  at 13.4.0 or later every version of the rules in a replay is given the
  13.4 fingerprint, and otherwise, the version unread or 13.4.0-pre
  included, the one above. One replay has one kind, so edits made before
  the Grafana was upgraded to 13.4 are replayed as 13.4 carries them: the
  ledger doesn't keep which Grafana a version was read from.) Seen, changed through Grafana's API at 17:45:05: a
  threshold started its alert afresh, pending again for its 30s `for` from
  17:45:10; a summary and a `keepFiringFor` carried theirs on.
- **F8. `$$` read as `$` broke changing a rule in a provisioning file**
  ("A rule read as Grafana reads it"): one with `$$` in its folder, group,
  uid or title was looked for by the names as written. It is found by what
  Grafana calls it; what a change writes is in no field Grafana
  interpolates but `for`, which has no `$`, so the file keeps its own
  escaping.

## As built

As above. Measured again, with the review's shapes added (a series there
60s of 120s, with `for: 1m` and with `keepFiringFor: 1m`; `keepFiringFor`
through no data and while its value is 0; a pending alert whose series goes
and comes back), against Grafana 13.3.1 and Prometheus 3.5.0 run afresh, 26
Grafana rules over 46 minutes:

| | v0.22.2 | before the review | as built |
|---|---|---|---|
| Grafana: firings alike | 37% (102 alike, 15 only replayed, 158 only real) | 62% (187, 23, 91) | 100% (255 of 255) |
| Prometheus, from its API | 83% | 100% | 100% (71 of 71) |

Before the review, `for: 1m` on the series that comes and goes fired 23
times that never fired; `keepFiringFor` while missing and through no data
held on where Grafana let go (45 and 23 firings only in what really fired);
and Grafana's alerting and recovering series were read as two firings.
`TestRealGrafana` keeps the recording, each firing the same, starting and
ending at the same evaluation.

Measured again after the verification, on its recording: 13 Grafana rules
over 40 minutes of real scrapes, and three changed through Grafana's API
over 17 minutes (`TestRealGrafanaScraped`, `TestRealGrafanaChange`):

| | before the verification | as built |
|---|---|---|
| Scraped every 15s, as `verdict` and `serve` read them | 35% (47 alike, 87 only real) | 100% (135 of 135) |
| The same, with `--scrape-interval 15s` | 99% (132 alike, 2 only real; one rule couldn't be replayed) | 100% (135 of 135) |
| Not knowing how often Prometheus scrapes (Grafana's 1s) | | 100% (135 of 135) |
| Rules changed while Grafana ran | K2's alert split by an edit to what it says, 30s apart | 12 of 12, K1's end read a step later (below) |

As read by `verdict --check-replay`, before at the branch's tip before the
verification. Every firing starts and ends at the same evaluation as
Grafana's but one: K1's alert, started afresh by its change, reads as
firing at the evaluation the change took effect at too, as Grafana stops
its series a moment after that evaluation (a stale marker written at the
reset), which the replay ends at the reset.

## Running the measurement again

`test/e2e/measure.sh` does it, at any version of the three servers:

```
test/e2e/measure.sh                       # up, record, down: about two hours
PROMETHEUS_IMAGE=prom/prometheus:v3.6.0 GRAFANA_IMAGE=grafana/grafana:13.4.0 \
  LOKI_IMAGE=grafana/loki:3.8.0 test/e2e/measure.sh
test/e2e/measure.sh up                    # the servers, kept until `down`; returns once the change is made
test/e2e/measure.sh record                # asks them again: minutes, not hours
test/e2e/measure.sh reprovision           # the rules of the directories read into the running Grafana, the periods planned again
test/e2e/measure.sh down
```

It runs Prometheus with `--web.enable-remote-write-receiver`, Grafana with

```
GF_UNIFIED_ALERTING_STATE_HISTORY_ENABLED=true
GF_UNIFIED_ALERTING_STATE_HISTORY_BACKEND=prometheus
GF_UNIFIED_ALERTING_STATE_HISTORY_PROMETHEUS_TARGET_DATASOURCE_UID=prom
```

and its Prometheus data source provisioned with `uid: prom` and
`jsonData.prometheusType: Prometheus` (Grafana writes to `/api/v1/push`
otherwise, which Prometheus doesn't serve), and Loki with its ruler on
(`loki.md`), all in Docker, on ports that aren't their defaults. The rules
are those of the newest recording of each kind in `internal/replay/testdata`:
Grafana's as `rules.json`, provisioned as they are, and Prometheus's as
`rules.yml`. For about two hours it feeds them (`test/e2e/measure-feed`:
the scraped metrics and the log lines below, all functions of the clock),
then records each with the tests' own recording, `LAPILLI_RECORD` (the
tests are told which directory with `LAPILLI_RECORD_DIR`), into a directory
named for the version it finds running: `grafana-13.4.0`,
`prometheus-3.6.0`, and the same with `-export`, `-scraped`, `-change` and
`-loki`, and `loki-3.8.0`. In each is its `period.json`, read by the test:
the period asked about, `from`, `to` and `step`, and for `-change` when the
rule was changed. A recording of a new version is a new directory, and
nothing else changes: `go test ./internal/replay` replays every one. The
Prometheus of the recording keeps what it has been given until `down`, so a
replay that asks other queries is recorded again in minutes.

Grafana's alerts are worked out from an hour before a period (above), so no
period starts less than an hour and a warm-up (`BEFORE`, 65 minutes) after
the rules came in: a period that starts ten minutes after the servers came
up has no hour to read, and the replay and Grafana part ways on the alerts
that began before it. The periods are as long as the first recordings' were
(`MINUTES`, 60, is the longest allowed), so a run is `BEFORE` plus a period
plus up to half an hour for where each starts, about two hours. A rule added
to a recording's directory is read into the running Grafana by
`reprovision`, which counts the hour from then.

A server on a host too busy to run its evaluations on time misses some
(Prometheus's and Loki's `rule_group_iterations_missed_total`, Grafana's
`alerting_schedule_rule_evaluations_missed_total`): a group whose evaluation
before a firing ran ten seconds late skips the next, so the firing starts an
evaluation later than any replay starts it. `record` says how many each
missed in the periods, and a recording whose test fails with some missed is
not one to keep: record it again on a host less busy, as the `measure`
workflow's runner is. The end-to-end scripts that set a replay beside what a
real server fired (`test/e2e/loki.sh`, `compat.sh`, `kubernetes-rules.sh`)
read the same counters (and vmalert's `vmalert_iteration_missed_total`) when
the period starts and when it ends, say `evaluations missed in the period`,
and when a comparison fails with some missed, say so and, for Grafana, print
its "Tick dropped" log lines for the period. The comparison still fails: the
line explains the difference, it doesn't excuse it. The counting is
`test/e2e/missed.sh`, which `measure.sh` uses too.

Each period starts where nothing is about to end: a firing on when a period
starts and over before its group's first evaluation in it was decided
before the period, and the replay now starts a placed group from its last
evaluation before the period, so it sees it; but a start where nothing ends
is still the cleanest. The script picks the earliest start after the hour
from the clock: for Prometheus's groups and Grafana's, where the 40-second
windows are over (360 seconds, and 120 more); for Loki's, as `loki.md`
says; for the scraped metrics, ten minutes into the 15 of `fv_gappy` and a
minute into two of `fv_spiky`'s (1500 past a multiple of 1800 seconds, as
the first recording's was); for the export and the change, on a minute.
None ends on the second a Prometheus or Loki group evaluates on: such a
group evaluates a fraction of a second past the second, so what it writes
on the period's end is past the period (the replay leaves that evaluation
out of a placed group), and a group placed on second 0 of its interval is
read as not placed, which the rules API's whole seconds can't tell.

One Prometheus, Grafana and Loki run every recording's rules at once, so
what really fired is taken for the rules of the recording alone (the
tests choose by rule name; the export of Grafana's rules, by folder). The
replay reads the recording with a scrape interval of 10s: the queries are
functions of `time()`, whose numbers change every second, so a coarser
resolution reads a different `median` than Grafana's 1s.

The verification's recordings, `-scraped` and `-change`, are of real
scrapes: Prometheus scraping, every 15s, a target serving `fv_spiky`, 100
for the first 15s of every two minutes and 1 otherwise, `fv_dippy` the other
way round, and `fv_gappy`, there for the first minute of every 15. Grafana
has a second Prometheus data source, `uid: prom30`, with
`jsonData.timeInterval: 30s`. The rules are Grafana's export (`rules.yaml`,
which provisions as it is), the `fid2api` group made through its API and
changed seven minutes into the recording (`rules-before.yaml`,
`rules-after.yaml`, which the script takes from Grafana's export just before
and after, and `changed` in `period.json`); what Grafana said of its data
sources, and Prometheus's configuration and targets, are kept beside them.
The script makes the group and the change through Grafana's provisioning
API, and takes the three the way it took them first.

Run by hand as the workflow `measure` (`.github/workflows/measure.yml`),
with the images as inputs, it writes nothing to the repository: the
recordings are the run's artifact, to unpack and commit.


## 6. Pairing series in a math expression

Status: built, in its own pull request. It changes which firings
are found for a Grafana rule whose math pairs sets unevenly, so it is
designed first ([GOVERNANCE.md](../../GOVERNANCE.md)). It replaces
0.75.5's bound on a step.

**What Grafana does**, read from its source at 13.3.2 (`pkg/expr/mathexp`,
its `union`; `pkg/services/ngalert/eval` and `.../state`). The rules are
restated here; none of Grafana's code is copied, Grafana being AGPL and
Lapilli Apache 2.0.
- A side with nothing gives nothing. A side that is one NoData result pairs
  with the other's first, with no labels: the step is NoData.
- Each series of the left meets each of the right, in that order. They pair
  when their labels are equal, or either has none (the pair takes the
  other's), or one's contain the other's (the pair takes the bigger's).
  Two of as many labels that differ never pair.
- When nothing paired and each side is one series, the two pair anyway,
  with no labels, so that two data sources' series combine without
  matching labels.
- Repeats are kept. A condition that gives two results of the same labels
  makes the whole evaluation one Error ("frame cannot uniquely be
  identified by its labels"), labelled as the repeated results.
- From 13.1, before a step pairs, its cost is estimated pair by pair: the
  bigger side's label bytes and 500, and for series 40 bytes a point, 88
  more when both are series. Past `[expressions]
  math_expression_memory_limit` (1 GiB by default; 0, none) the step errs
  and the evaluation is an Error, with no labels. 13.0 and before have no
  such limit.
- An Error is to the rule's alerts what NoData is, by `execErrState`:
  `Alerting`, `OK` and `KeepLast` move every alert the rule has, as
  section 1's NoData of the same name does; `Error` makes an alert of its
  own, in the error state.

**What the replay does now** (`sse.Join`): the same pairs, but not the pair
of one series a side that matched nothing; each with each when the sides'
label counts differ, a hundred million comparisons an evaluation for
10,000 series by `pod` and `namespace` against 10,000 by `pod`; and a
refusal of any step past 100,000 series. No answer holds more than 100,000
series (`maxRangeSeries`), so 0.75.5's "or more than the bigger of its two
sides" never raised the bound: it was 100,000 flat. A condition that
repeats labels moves its alert twice and the last value wins, where
Grafana errs.

**Pairing by index.**
- Each side's series are grouped by their set of label names; a query's
  series have one set, or a few.
- A group of the left can pair only with a group of the right whose names
  are the same, fewer or more (no names is fewer than any). Equal names
  pair by the whole label set, a hash lookup, as now; otherwise the group
  with more names is looked up by its labels cut to the other's names.
- Each series of the left takes its partners in the right's order, from
  every group that can pair: the result is Grafana's, order and repeats
  included. Then the pair of one series a side, and NoData, as Grafana.
- The work is the lookups and the pairs made, not the product of the
  sides. Every lane a left series walks, every group compared (by the
  names it holds) and every right series indexed is counted; a right group
  cut to the same names by several lanes is indexed once, under a 64-bit
  hash of its labels cut to those names, a hit checked against the labels,
  so memory is what the bound counted and not the labels' bytes again for
  each lane. The hash is of each name and value written after its length,
  so no label set's bytes are another's, whatever its values hold, and sets
  can't be made to share a bucket (the seed is per run, as the hash's own).
  Each entry of a bucket a series walks past the first is counted before it
  is walked (the first is the lane's own unit: a well-formed pairing has
  one entry, so an ordinary rule is counted as it was before walks were,
  and the most series a side at the default bound is 120,000 for
  `$A * 100 > 1`, 90,000 for `$A / $B > 1` and 40,000 for
  `($A + $B) / ($A - $B) > 0.5`), so a bucket that is full anyway, of series
  that share the labels it is cut by, stops at the bound as its pairs do.
  What is hashed, and each entry compared, is counted by its bytes: a unit
  for each whole kilobyte of the cut's names and values past its first, so
  that labels of up to two kilobytes cost nothing more, and 200 series of
  megabyte values through a chain of joins stop within a few joins. A key
  that tells label sets apart
  writes a NUL, or an `=` in a name, as an escape, so no value forges
  another set's.
- A backtest that has timed out stops at the next evaluation of a Grafana
  condition, which looks at its context once an evaluation, and inside one:
  the math's run looks at the same context every 4,096 units it is charged
  (`Limits.Ctx`), and ends with the context's error, which is no Grafana
  error and no bound.
- `SameGraph` (which a pull request's sweep asks) holds each graph as
  `Parsed` does, a query's `relativeTimeRange` with no `from` or no `to`
  read as 0 as Grafana and the Graph do. What `Parsed` can't read (PromQL
  its parser doesn't, a node it can't tell the fields of) is held as
  written, so a graph is the same as itself and as another written alike
  there, never "not the same" for being unread.

**Grafana's limit, replayed.** `--grafana-math-limit BYTES`, 1 GiB by
default as Grafana's, 0 for none (Grafana 13.0 and before, or a server set
so). Each step's cost is estimated as Grafana estimates it, from the
index, before any pair is made; past the limit the evaluation is Grafana's
Error. The estimate is, of a pair, the labels' bytes and 500 and, when an
input of the math is an unreduced range query (series, to Grafana's math),
40 bytes for each of its points, and 88 more for each when both inputs are
series (`pairCost`: `outputDP` times `bytesPerBPoint`). A query's points
are those of Grafana's range at its step, both ends in (its window over the
step, and one: 3,601 for an hour at 1s), however seldom the series is
scraped, as Prometheus answers a point at every step a sample is within its
lookback of (0.76; before, the greater of its resolution and the scrape
interval, and 88 once a pair); kept through a threshold or a math step, and
none after a reduce or a classic condition, which give numbers. A Loki query
is counted as numbers.

**Grafana's errors the history shows.** Unlike a failed query (section 1,
"Errors aren't replayed"), a condition that repeats labels and a step past
the limit are worked out from the history. At such an evaluation the
replay does as Grafana does by `execErrState`: `Alerting`, `OK` and
`KeepLast` by the code that does section 1's NoData of the same name;
`Error` makes no alert, as `--check-replay` leaves Grafana's error alerts
out of what fired. The rule's replay says at how many evaluations it was
in error, and why: "Grafana's evaluation errs at 37 evaluations: its
condition gives two results labelled {pod="a"}". In a comment on a pull
request, which more people read than the job's log, the why is Lapilli's
words for the kind of error ("its condition gives two results of the same
labels", "a step of its math is estimated at more than Grafana's memory
limit for one"), with no label of a series the rule read and no limit
serve was given; a pull request's backtest says so in its report too
(`docs/design/backtests.md`).

**Lapilli's own bound.** One evaluation's math, its steps together, makes
at most a tenth of `--max-samples` items (1,000,000 at the default), never
fewer than 100,000; groups compared and lookups count against it, so sets
made to defeat the index stop at the same point. Past it the rule isn't
replayed, and says at which step and evaluation, with each side's count
(`sse.ErrTooMany`, reworded). What outlives an evaluation is its alerts,
20,000 a rule's replay, as now.

**Tested.**
- A reference pairing written in the test from this section's bullets, each
  with each. `FuzzJoin` builds two sets from the fuzzer's bytes over three
  label names and three values, so subsets, no labels, one a side and
  repeats are common, and wants `Join` to give exactly the reference's
  series in its order, or the bound's error exactly past it. `test/fuzz.sh`
  finds it.
- Cases: one series a side with unrelated labels pairs, with no labels;
  equal counts that differ don't pair; `$A / $B` with `or vector(0)` on
  each side repeats labels and the evaluation errs; a step past a small
  `--grafana-math-limit` errs; each `execErrState`.
- Real Grafana, in `test/e2e/loki.sh`: one series a side with unrelated
  labels, firing; a condition that repeats labels, with `execErrState`
  `Alerting` and `OK`; their firings set beside Grafana's as the others'
  are, in the pull request's `Loki on real servers` job.
- `TestJoinBound` keeps its doubling sum and adds uneven label counts at
  10,000 a side, counted in comparisons, not time.
- The 0.75.5 entry's "Before upgrading" line is corrected: the bound was
  100,000 series a step.

**The metric's name in the labels.** A Prometheus series' `__name__` is
among its labels in Grafana's frame (verified in its Prometheus client:
`__name__=up, instance=..., job=...`), so its union pairs by it and its
check for a repeat sees it. The replay keeps it for the pairing, the math,
the reduces and the check for repeats, and so `{__name__=~"orders_failed|orders_slow"}`
is two results, not an Error, as in Grafana. Two consequences: `$A / $B`
with both raw selectors of different metrics and several series each pairs
nothing (as many labels that differ), as in Grafana, except the pair of one
series a side; and a series with its name against one from `rate()` (no
name) pairs, the one's labels containing the other's. The replay tells
its alerts apart by the name too, as Grafana's state cache does: two
results that differ only by name are two alerts, each with its own state,
in whatever order they come (one above a threshold fires though the other
sorts after it). The labels Lapilli writes for an alert leave `__name__`
out, as before, so two such alerts are written with the same labels, as
Grafana's Prometheus state history writes them.

**Left for later.** Lapilli's written alert labels leave `__name__` out
where Grafana's alert instance labels keep it for an unaggregated query
(unchanged by this branch). What it changes is small: `--check-replay`
compares the labels both sides have, so a real firing whose labels in
the history keep the name still agrees with the replay's; two alerts that differ only by name are one replayed firing
over their times, where Grafana counts two. Writing the name would change
the labels `lapilli serve` keeps for such a rule's firings, so that those
kept before an upgrade and those after would differ: it waits for a
reason that outweighs that.

**After review.** Grafana passes a number through a reduce, with only its
mode applied, whatever the reducer, `count` included
(`ReduceCommand.Execute`, `case mathexp.Number`): a reduce whose input is a
reduce, a classic condition or an instant query has no window and passes each
value through (`replaceNN` puts its number in place of NaN and infinities,
`dropNN` leaves such a value out). The window of a reduce is the widest range
query under it, down to a reduce or an instant query. This changes a `count`
over math of an instant query (the value, not 1), and a reduce over a reduce
(the value of the one below, not a reduce across the evaluations). A paired
reduce is worked out only at the evaluations its batch was asked for, never
at the steps between.

A reduce in `dropNN` mode that leaves a series no value (all its points NaN or
infinite) gives Grafana a result with no value for it, which
`stateFromVal(nil)` makes NoData for that series alone, beside the other
series' states, moved by the rule's `noDataState`. The replay carries it to
the states when the condition is the reduce, or a threshold directly over it
(`grafanaStates.evalSeries`: results and series with no value in one
evaluation; an evaluation with neither is NoData as a whole, as before). Not
carried: through math (`$D * 2` of a series with no value is one with none in
Grafana, which the replay's math doesn't hold), and a paired reduce in `dropNN`
mode, which is still refused.

## 7. A threshold's `unloadEvaluator` (hysteresis)

What Grafana 13.3.2 does, read from its source (tag `v13.3.2`:
`pkg/expr/threshold.go`, `pkg/expr/hysteresis.go`,
`pkg/services/ngalert/eval/eval.go`,
`pkg/services/ngalert/schedule/loaded_metrics_reader.go`):

- A threshold node whose `conditions[0].unloadEvaluator` is present and not
  null is a hysteresis command; null is the same as absent. The unload
  evaluator takes the forms the evaluator does (`gt`, `lt`, `gte`, `lte`,
  `within_range`, `outside_range`, and the `_included` forms), and is run
  inverted.
- It is allowed as the rule's condition alone. At any other node every
  evaluation of the rule fails with "recovery threshold '<ref>' is only
  allowed to be the alert condition".
- Before each evaluation Grafana takes the loaded set: the result
  fingerprints (the labels of an alert's result, without the rule's own
  labels) of the rule's alert instances in the Alerting or Pending state
  with an empty `StateReason`. A state with a reason (NoData, Error, "NoData,
  KeepLast", ...) isn't loaded, nor are Recovering, NoData and Normal.
- For each value of the input: if its labels are loaded, the result is the
  inverse of the unload evaluator (1 when it does not hold); otherwise it is
  the load evaluator. With nothing loaded every value takes the load
  evaluator. A value with no value stays without one; NaN fails the
  evaluator, so inverted it passes.

The replay (0.76): `rules.Threshold.Unload` holds the unload evaluator, read
where the evaluator is (a threshold with an unloadEvaluator that isn't the
condition makes the rule one that isn't replayed, with the error above, as a
condition that comes to a time series is). At each evaluation of the rule's
condition, `replay.condition` chooses by the alert of each value as the
states hold it before that evaluation (`grafanaStates.loaded`: Alerting or
Pending, `reason` empty), the same key the states are stepped by. In `values`
mode (near misses, which have no states) the threshold is the load evaluator
alone, as Grafana with nothing loaded; and a rule with an unloadEvaluator
isn't taken for one that fires on an event (`rules.EventWindow`), as a firing
it holds past its number isn't one event. What the replay can't know is a
loaded alert from before the states are worked out from (a day, and the
rule's `for` and `keepFiringFor`): one held by hysteresis from before that
begins as if nothing were loaded.

Checked against a real Grafana by `test/e2e/loki.sh` (`PmHysteresis`, in
every pull request that reaches the replay): a threshold above 80 that,
once firing, holds until below 40, over a triangle from 0 to 120 every 240s,
a function of the clock, so the first number alone would end each firing
at 160s of the cycle and the hysteresis ends it at 200s. The unit tests in
`internal/replay/hysteresis_test.go` hold the states it reads, with a
constructed history.

## 8. A query's `intervalFactor`

Read from `grafana-prometheus-datasource`, `pkg/promlib/models/query.go`, at
its tag `v13.3.2` (the Prometheus data source's plugin repository is tagged
with Grafana's versions; the file is the same on `main`; which plugin build Grafana 13.3.2
bundles wasn't found, so the tag is the nearest there is). `CalculatePrometheusInterval` takes the larger of the calculated
interval (the query's interval or `intervalMs`, with `maxDataPoints`) and
the safe interval (11,000 points), and, except when the query's interval is
`$__rate_interval` (which returns the rate interval as it is), multiplies it
by `intervalFactor`, 0 being 1. `Parse` hands that factored step to
`InterpolateVariables`, so `$__interval` and `$__interval_ms` in the
expression are the factored step; the rate interval is worked out from the
query's `intervalMs` (not the factored step) unless the query's interval is
`$__rate_interval`, where it is the step.

The replay (0.76): `resolutionOf` multiplies by the factor (`intervalFactorOf`:
a whole number, 0 or none is 1), and every use of a query's step takes that
one: the points a reduce or classic condition asks of the history
(`Ask.Res`), how many points a series has for the math's bound, and the
variables put into the text (`macros`). A factor that isn't a whole number,
is negative, or is past a million makes the rule one that isn't replayed.

After review: a step times its factor that overflows a duration (an
`interval` of 3h times 2^20) wraps in Grafana, and Prometheus then refuses
the step or asks at one nothing like the query's: such a rule is one that
isn't replayed (`resolutionOf` is 0), with the reason that Grafana's query
fails, as a Loki query's own step that is too fine is. Prometheus also
refuses a range of more than 11,000 points (`web/api/v1/api.go`, `end less
start over step`), and the step Grafana rounds the window over 11,000 to
(`gtime.RoundInterval`) can be the finer one: at an alert query's 1s and
43,200 points, a window of 11,001s to 16,500s asks 11,001 to 16,500 points,
and so do 22,001s to 38,500s, 55,001s to 82,500s, and longer ones (3.8 to
5.7 days, 7.6 to 11.5 days), and Grafana's query
fails at every evaluation (a window whose step rounded down is 11,000 or
less fails at some evaluations only, or none: see "Windows past 11,000
steps" below). A range query whose window over its step, rounded down, is over
11,000 is one that isn't replayed, for that reason; a window of 11,000s or
under, or one Grafana rounds up to 2s (from 16,501s), is. `roundInterval`
had two differences from `gtime.RoundInterval`, fixed: 10ms and under is
1ms, and a step over 42 days is 30 days up to two years.

**Windows past 11,000 steps.** Prometheus refuses a range when `end.Sub(start)
/ step > 11000` (`web/api/v1/api.go:1102` and `:1229`, v3.16.0), a floor of
two durations: from 11,001 steps. Grafana asks it a range with both ends
rounded down to the step (`AlignTimeRange`, `pkg/promlib/models/query.go`,
lines 325-326 and 510-514), so the range spans `floor(T/R) - floor((T-W)/R)`
steps: `ceil(W/R)` at some evaluations and `floor(W/R)` at the others, and
exactly `W/R` always where `R` divides `W`. With `W = k·R + y`, the range
spans `k + 1` steps exactly when `(T - to + utcOffsetSec) mod R < y`, `T`
being the evaluation and `to` the query's `relativeTimeRange.to`. Grafana
evaluates at whole multiples of its base interval since the epoch
(`[unified_alerting] base_interval`, 10s by default; `grafanaBaseInterval`),
so `T mod R` runs over the multiples of `g = gcd(10s, R)`, `R` in its exact
duration, and the smallest value reached is `(utcOffsetSec - to) mod g`,
taken non-negative. A window of `W >= 11001·R` fails at every evaluation, and
exactly 11000·`R` never. A window between them, `11000·R < W < 11001·R`,
fails at some evaluations only when that smallest value is under `y`
(`promReachesCeil`); when it is not, every evaluation spans 11,000 steps and
the query never fails (110,005s at 10s with `to` 1 is replayed, and with `to`
0 is not). A longer base interval that is a multiple of 10s has ticks that
are a subset of these, so the check refuses only rules some 10s tick fails.
The check is `floor(W/R) > 11000` for every evaluation and `ceil(W/R) > 11000`
with `promReachesCeil` for some, in integer durations (`promSteps`), with its
own message for a window that fails at some evaluations only ("between 11000
and 11001 points ... spans 11,001 steps, which it does at some evaluations");
the message of one that always fails is as it was.

A query with `instant` and `range` both set is run by Grafana as both
(`query.go:271-273` takes a range query whenever `range` is set or `instant`
isn't, and `querydata/request.go:151-170` runs both), and `addDataResponse`
(`:255-270`) fails the whole query when either fails. The replay asks it as
the instant query, with no window, but the bound is held to its range window
`from - to` at its step all the same, and the message says it is an instant
and a range query both. An `instant` query alone has no range query and is
held to nothing. The memory estimate counts a range of `ceil(W/R)` steps as
`ceil(W/R) + 1` points.
`TestPromStepsAlignedRange` works the aligned range at evaluations a
millisecond apart, at five offsets and `R` of 500ms, 1s, 1.964s, 2.5s and
11s, for windows of 11000·`R`, a millisecond over, half a step over, a step
less a millisecond over, and 11,001 steps and more: the counts are only the
floor and the ceiling, the same at every offset, and refused where
`promSteps` says. Grafana works `AlignTimeRange` in `float64`, exact where
the step is a multiple of 256ns (a whole second, 1.964s, 2.5s); one that
isn't (1.001s) can come out up to 128ns off, which a floor then takes a step
down at an evaluation: that isn't modelled, and the check holds to the exact
one.

**Loki holds the same bound the other way.** Loki refuses a range query when
`(End.Sub(Start) / Step) > 11000` (`pkg/loghttp/query.go:510`, v3.7.11, in
`ParseRangeQuery`), before its frontend aligns anything, and Grafana's Loki
data source sends the window's two ends as they are, the step in whole
milliseconds (`grafana-loki-datasource`, `pkg/loki/api.go:67-79`). So the
count is `floor(W/R)` at every evaluation, and a window of 11000·`R` and
under 11001·`R` passes: `lokiQuery`'s `span/q.res > lokiMaxPoints` is that
check, with no gap (`TestLokiPointsAtEveryEvaluation`). Grafana's own step
for a Loki window is the window over 11,000 rounded up to the millisecond,
so it never reaches the bound.

Checked against a real Grafana by `test/e2e/loki.sh` (`PmFactor`): a range
query of 60s with `intervalFactor: 20` over `(time() % 20 > bool 0) +
(time() % 240 < bool 120)`, reduced by max and above 0. At any step finer
than 20s the window holds a point off a multiple of 20s, whose value is at
least 1, and the rule always fires; at 20s the range's points fall on
multiples of 20s, where the value is 1 only in the first half of each 240s,
so it fires for part of each 240s.

The case found two things on its way. A reduce that doesn't count points
was asked at the scrape interval (or the step that divides it, the rule's
interval and the window, `AskStep`), on the ground that its points hold
every sample; where Grafana's step is the longer, as an `intervalFactor`,
an `interval` or a long window can make it, Grafana's points step over
samples, and a max of every sample can fire where Grafana's doesn't. Such
a reduce, and a classic condition's, is asked at Grafana's step then. And
on Grafana's step the subquery reached half a step back of the window,
which holds Grafana's points only when the evaluation is on the step's
grid: Grafana's range starts at the window's start rounded down, a point
earlier off it (an evaluation every 10s at a 20s step). At a step longer
than a second it reaches a step less a millisecond back, which holds just
Grafana's points on whole seconds, on the grid or off it, whether the
subquery leaves out its start (Prometheus 3) or not (Prometheus 2); a
reduce's oldest point (`diff`, `percent_diff`) alike. At 1s and less, where
evaluations on whole seconds are on the grid, the half step is kept.

## 9. A value of none

Grafana's math has a value that isn't a number: a `*float64` that is nil.
It is not NaN, and Grafana keeps the two apart. Read from Grafana 13.3.2
(`pkg/expr/mathexp`, `pkg/expr/commands.go`, `pkg/expr/threshold.go`,
`pkg/services/ngalert/eval/eval.go`):

- **Where it comes from.** A reduce in `dropNN` mode over a series it
  empties (every point NaN or infinite): its reducer gives NaN, which
  `DropNonNumber.MapOutput` makes nil. `last` over a series whose last point
  is nil. `null()`. Math over any of these.
- **Binary math** (`+ - * / % ** == != > >= < <= && ||`), number with
  number, series with number and series with series, point by point: nil
  when either side is nil (`biScalarNumber`, `biSeriesNumber`,
  `biSeriesSeries`, scalar with scalar).
- **Unary math** (`-`, `!`): nil stays nil (`unaryNumber`, `unarySeries`).
- **Functions** that take a number (`abs`, `log`, `round`, `ceil`, `floor`,
  `is_nan`, `is_inf`; `perFloat`): nil gives NaN, not nil. `is_null`: 1 for
  nil, 0 for anything else, NaN included. `is_number`: 0 for nil, NaN and
  infinities (`perNullableFloat`).
- **Threshold**: nil gives nil (`ThresholdCommand.Execute`), for a number
  and for each point of a series.
- **Reduce of a number** (no window): strict passes nil as nil; `dropNN`
  leaves the number out, as it leaves out NaN (it is gone, not NoData);
  `replaceNN` puts its number in place of it.
- **Reduce of a series**: strict `sum`, `mean`, `min`, `max` and `median`
  give NaN for a series with a nil point; `count` counts it; `last` gives
  the last point, nil when it is. `dropNN` drops nil points with NaN and
  infinities, and a result that is NaN is nil; `replaceNN` puts its number
  in place of both.
- **The condition**: a result with no value is NoData for that series
  alone (`stateFromVal(nil)`), beside the other series' states, moved by
  the rule's `noDataState`.

The replay keeps NaN and nil apart the same way, today it doesn't: a
series `dropNN` empties is carried to the states only when the condition
is that reduce or a threshold straight over it (the `lost` sets in
`replay.go`); through math it is lost, and the rule's states miss an alert
Grafana has. A rule of an error rate (`$errors / $requests` reduced in
`dropNN` mode, `$B > 0.05` as math) over a stretch with no requests is
NoData for that series in Grafana, which with `noDataState: Alerting`
fires, and the replay has it as no series at all. `is_null` is `is_nan` in
the replay, so `is_null` of NaN is 1 where Grafana's is 0. And a paired
reduce (Prometheus and Loki points together) in `dropNN` mode is refused,
for this reason; one of one kind is worked out on the steps.

**Design.** A value of none is `sse.None`, a NaN of a payload of its own
(`sse.IsNone` tests the bits), stored where any value is: an item's `V`
and a series' points. An item stays 40 bytes, a series' points stay
`float64`. Nothing relies on how the hardware carries a NaN's payload
through arithmetic: every place that computes on a value tests for none
first and says what Grafana says, and a NaN that comes out of arithmetic
is made `math.NaN()` where Grafana's is NaN, so a payload never comes back
by chance (`math.Abs` keeps a NaN's payload, for one). The places:

1. `internal/sse`: binary and unary math, numbers and series, and every
   function, as listed above; `null()` read and given as a scalar of none,
   if the reader doesn't take it today; `is_null` and `is_number` as
   Grafana's.
2. Threshold (`replay.go`, the `st.Threshold` case, and hysteresis: an
   unload evaluator over none gives none, as `Execute` evaluates each
   value through the same `eval`).
3. Reduce: of a number (`passNumber`) and of a series (`reduceMode` and
   the paired reduce, `pairedHolder.reduce`), as listed above.
4. The condition: an item of none is a series with no value
   (`grafanaStates.evalSeries`'s `noValue`), whatever made it; the `lost`
   sets go, the none in the items carrying what they carried.
5. Where a value is written (values mode, `--values`, the near misses, the
   MCP and JSON outputs): none is no value, written as JSON writes no
   value (`null`) or left out, as NaN is now, and never compared as a
   number: a near miss by value isn't one with no value.
6. Classic conditions read numbers that Grafana's classic condition
   reducers give; Grafana's classic reducers treat nil as their own
   (`count_non_null`, `last` of nil): kept as they are unless the reading
   of `pkg/expr/classic` shows a case the steps above change.

With the none carried, the paired reduce in `dropNN` mode is worked out
like any other mode, and the refusal goes; a reduce of one kind in
`dropNN` mode is worked out on Grafana's points too, not on the steps.

**Tests.** Per rule above, in `internal/sse` and `internal/replay`, each
against what Grafana's source says, and a rule of each kind through the
states: an error rate reduced in `dropNN` over a stretch of no requests,
`$B > 0.05` as math, `noDataState: Alerting`, firing for that series alone;
`is_null` of NaN and of none; a paired reduce in `dropNN` mode replayed.
Real Grafana in `test/e2e/loki.sh`: `PmNone` (a reduce in `dropNN` over
`x / x` of `x = vector(time() % 240 >= bool 120)`, 1 for half of each 240s
and NaN the other, over a minute's window, math `$B * 2 > 3`, which 1 never
passes, and `noDataState: Alerting`: it fires only where the window is all
NaN, by no value), `PmIsNull` (`is_null($B)` over a strict reduce of NaN:
never fires, where the replay's `is_null` of NaN would) and `LkNone` (the paired reduce over a
Prometheus and a Loki query in `dropNN` mode).

**As built.** As designed, with these differences. Grafana's source (the
`pkg/expr/mathexp` and `pkg/expr/classic` of the version read) won where it
and the design disagreed: a window of a reduce over a range query holds both
its ends, so a `dropNN` reduce over points `5-6` reads one more point than
over the replay's steps (`4-6`), and the design's "worked out on the steps"
for one kind is now "on Grafana's points" (`--grafana-points=false` keeps the
steps). `null()` was read already as a call; `nan()`, `inf()` and `infn()`
are read with it, as constants, as Grafana's. Binary math tests none before
the `||` and `&&` short circuits, as Grafana's nil test comes first. A
threshold of none is none through the unload evaluator too, while a NaN
fails the evaluator (0, and 1 inverted). Values mode leaves a none out, as it
did NaN. The near misses give a comparison of none as none (it is neither
yes nor no: `$B > 3 || $A > 5` with `$B` none and `$A` 10 isn't "holds either
way" for `$B`'s comparison). Classic conditions are unchanged: Grafana's classic reducers read
raw query series with their own `nilOrNaN`. Not carried: a reduce straight
over a Loki or a Prometheus range query in `dropNN` mode (it is folded into
the query asked of the history, which leaves a series with nothing out, not
none), and the `median` reducer, which section 10 replays. A reduce of
one kind that is a direct reduce on a moved grid is on points in `dropNN`
mode too (the exclusion of that mode is gone). `test/e2e/loki.sh` has the
three rules named above, none of them run at the time of writing.


**A reduce straight over a range query, in its mode.** The commonest
Grafana rule (a range query, a reduce, a threshold) asks Prometheus a
subquery for the reduce (`Ask.PromQL`: `max_over_time((q)[w:s])`), which
keeps none of the reduce's mode and differs from Grafana where the window
holds a NaN or an infinity, as an error rate does over a stretch of no
requests (0/0):

| Reducer and mode | Grafana | The subquery today |
|---|---|---|
| strict `max`, `min` | NaN when any point is NaN | the most or least of the others (`max_over_time` passes over NaN) |
| `dropNN` `count`, `sum` | of the finite points; 0 when there are none | NaN and infinities counted and summed |
| `dropNN` `mean`, `min`, `max`, `last` | of the finite points; none when there are none (NoData for that series) | NaN, or the infinity, or the most of the rest |
| `replaceNN` any | NaN and infinities replaced, then a NaN result replaced | as strict |

Strict `sum`, `mean`, `count` and `last` agree already. Each of the others
is asked as PromQL that gives Grafana's answer, in one query, so that
Prometheus still reduces near its data and the requests are as many as
now (`S` is the subquery range `Ask.PromQL` writes, `q` the query):

- **strict `max`, `min`**: `max_over_time((q)S) + 0 * (1 /
  min_over_time(((q) >= bool -Inf)S) - 1)`: the reducer, which passes over a
  NaN, and a term that is 0 for a window of numbers (the `min` of the
  points' `>= bool -Inf` is 1, and 1 / 1 - 1 is 0) and NaN for a window
  with a NaN (0, and 1 / 0 - 1 is +Inf, which times 0 is NaN); the query is
  evaluated twice. (A sum of the points that differ from themselves, `or`
  the reducer, was the first text, and evaluated it three times.)
- **`dropNN` `count`, `sum`**: `count_over_time(((q) + 0 > -Inf < +Inf)S) or
  count_over_time((q)S) * 0`: the finite points' count, and 0 for a series
  in the window with none (`+ 0` drops the name, so a filtered series is
  one series through the window).
- **`dropNN` `mean`, `min`, `max`**: `avg_over_time(((q) + 0 > -Inf <
  +Inf)S) or count_over_time((q)S) * NaN`: of the finite points, which are
  never NaN, and NaN for a series in the window with none, which the
  replay reads as none (the ask says so: a NaN answer of a `dropNN` ask
  is none). The query is evaluated twice.
- **`dropNN` `last`**: `F or last_over_time(F S) or last_over_time((q)S)`
  with `F = ((q) > -Inf < +Inf)`: no `+ 0`, so that the name stays, as a
  strict `last`'s does and as Grafana's frames have it (`or` matches without
  the name); the last number of the window, and for a series with none the
  window's last point, which isn't a number, and the replay reads a
  non-number answer of a `dropNN` `last` (a NaN or either infinity) as
  none. Three evaluations of the query.
- **`replaceNN` with `v`**: the reducer over `((q) + 0 > -Inf < +Inf) or
  timestamp(q) * 0 + v`: every point finite or `v` (`timestamp` gives a
  finite number for every sample, NaN's included), and a NaN result made
  `v` by the replay. (A sum of finite numbers past the float range is
  +Inf or -Inf, not NaN, in Grafana, and `MapOutput` keeps it; `reduceMode`
  keeps it, and so does the replay's reading of an answer.) A `replaceNN`
  `last` is asked as a strict `last` is, `(q) or last_over_time((q)S)`, with
  the name; its answer is the window's last point, which the replay reads as
  `v` where it isn't a number (NaN, or either infinity).

`median` is section 10's. A reduce on a moved grid
(`utcOffsetSec`) and one on Grafana's points (`--grafana-points`) are
worked out in Go already, in their mode. A Loki reduce is worked out in Go
from the window's points (`logReduce`), where a window with no finite point
in `dropNN` mode is to be none (a `mean`, `min`, `max`, `last`), not left
out, and 0 (a `count`, `sum`): today it is left out.

**Tests.** The PromQL of each row, read back by the PromQL reader
(`test/parsediff`'s, as the port reads), and run against Prometheus's own
engine (`promql` in tests, as `internal/replay` tests already run queries
where they do) over a series with NaN, infinities and numbers in a window,
each reducer and mode against what Grafana's reducers give
(`reduceMode` is the replay's copy of those). Real Grafana in
`test/e2e/loki.sh`: `PmStrictMaxNaN` (strict `max` over a window that holds
a NaN for part of each cycle: never fires where the subquery would) and
`PmDropNNDirect` (a `dropNN` `max` straight over `x / x`, firing by no value
where the window is all NaN).

**As built (a reduce straight over a range query, in its mode).** As
designed, with these differences, each read against Grafana 13.3.2's
`pkg/expr/mathexp/reduce.go` and `commands.go`. The source and the design
agree on every reducer and mode in the table (the engine test below has each
against its own copy of the source's reducers, over a window of numbers, NaN,
`+Inf` and `-Inf`, a window of NaN alone and one with no number left), so no
row of the table changed. What the design left open is written out as it was
built:

- `rules.Ask` has `Direct` (a Grafana reduce expression straight over a
  Prometheus range query, as against a classic condition's reducer, whose
  `max_over_time` is as it was), `Mode` and `Replace`. Strict `max` and `min`
  can't be told from a classic condition's by `Fn` alone, which is why
  `Direct` is a field and not read off the mode. A reduce falls back to a
  subquery from a moved grid (`Folded`) with the same fields.
- `sum` is the `count` row with `sum_over_time` in place of
  `count_over_time` over the finite points, and the same `* 0` for a window
  with none. Every reducer is the one named in place of `avg_over_time`.
- A `last` is asked as `last` always was, the query's own value at the
  evaluation, or else the window's last, with the metric's name: `replaceNN`
  as the strict text exactly, and `dropNN` as `F or last_over_time(F S) or
  last_over_time((q)S)`, `F = ((q) > -Inf < +Inf)`. The first build put
  `+ 0` in both (to be one form with the others) and so dropped the name,
  where a strict `last` has it, as Grafana's frames do: a `last` over
  `{__name__=~"m_a|m_b"}` failed with "vector cannot contain metrics with
  the same labelset", and math paired series Grafana's frames wouldn't. The
  other reducers keep their `+ 0`: their `_over_time` drops the name anyway.
  The design's `avg_over_time` form for `last` would have given up the
  newest number the strict `last` reads.
- Prometheus's work: strict `max` and `min` first evaluated the query three
  times (a sum of the points differing from themselves, `or` the reducer),
  and are now `max_over_time((q)S) + 0 * (1 / min_over_time(((q) >= bool
  -Inf)S) - 1)`, twice (`TestStrictMaxMinEvaluateTheQueryTwice` counts the
  selections; `TestDirectReduceOnPrometheusEngine` runs the text over every
  window against the oracle). `dropNN` is twice, but for `last`, three
  times; `replaceNN` twice, but for `last`, which is as it was. So an answer
  past Prometheus's `query.max-samples` comes sooner than the plain
  subquery's. The client asks a range again in halves when the server says
  it would load too many samples (`internal/prom`, `fetch` and `tooBig`),
  until a half is shorter than a step: more requests, not a failure, for a
  range longer than a step. At a single step (the range's start is its end)
  there is nothing to halve, and the server's refusal is the query's error.
- The replay reads a NaN answer of any `dropNN` ask as none, `sum` and
  `count` too (a sum of finite numbers past the float range is not NaN: it
  is +Inf or -Inf, which Grafana's `MapOutput` keeps, as `reduceMode` does:
  `TestReduceModeKeepsInfinityPastTheRange`), and of a `replaceNN` ask as
  its number. For a `last`, any non-number answer, an infinity as much as a
  NaN, is read so (none in `dropNN`, its number in `replaceNN`), as the
  last point of the window is what a `last` answers where it has no number.
  A Loki reduce gives none from `logReduceMany` for a window of
  points with none finite in `dropNN` mode (`mean`, `min`, `max`, `last`);
  `count` and `sum` were 0 already (`reduceMode` agreed with the source for
  every other cell), and a classic condition's reducers still leave the
  series out.
- The ask names Grafana's step and window as before (`Ask.window`), so a
  `Counts` ask is still at `Res`. `Plan` and the requests are one query an
  ask, as now (`TestDirectIsOneQueryAMode`). What read an ask's PromQL as
  text: the notification checks took the query under the fold with a pattern
  that read `max_over_time((q)[w])`, and now read the ask's own expression
  (`internal/content`); the port's checks, the rule comparison (which holds
  the mode and number from the rule's nodes) and `test/parsediff`'s gate
  (`Taken`, run on every row) take the new texts; a query a reduce is asked
  with is longer, three times its expression at most (`last` in `dropNN` mode); no bound on an ask's text was found (the 16 KiB of
  `ReadExpr` and the near misses is of what a rule wrote, not of an ask).
- Tests. `internal/rules`: each row's PromQL, pinned, and the mode read from
  a rule, for a subquery and for a fallback. `internal/replay`: a `dropNN`
  `max` over a window of NaN alone fires by no value for that series alone
  (`noDataState: Alerting`), a `replaceNN` one on its number, a strict `max`
  over a NaN not at all; `TestLogReduceMode` for the Loki cells; the plan and
  the requests of every row equal a strict `sum`'s. `test/parsediff`
  (`TestDirectReduceOnPrometheusEngine`): all 18 rows on Prometheus 3's
  engine against the oracle, none being NaN (for a `last`, a non-number) in
  the engine's answer for the `dropNN` rows, and `TestDirectLastKeepsTheName`:
  the whole label sets, `__name__` included, of a `last` in each mode
  against a strict `last`'s over two series that differ by name alone.
  Prometheus 2's subqueries, which hold their start, were not run. The two recordings with a strict `max` of `fv_spiky`
  (`testdata/grafana-13.3.*-scraped`) hold the new text as the key of the
  answer the old ones had (no NaN in the series, so all give the same
  answer): they were not recorded again. `test/e2e/loki.sh` has
  `PmStrictMaxNaN` and `PmDropNNDirect`, neither run at the time of writing.

## 10. The `median` reducer

Status: design. A Grafana reduce expression with the reducer `median` is
refused today (`reducer "median"`: `rules.reducers` doesn't hold it), so a
rule that reduces by median isn't backtested at all. A classic condition's
`median` is replayed already (`quantile_over_time(0.5, …)` over the
numbers, section 2).

**What Grafana does** (13.3.2, `pkg/expr/mathexp/reduce.go`, `Median`):
NaN when a point is nil or NaN, and NaN of no points; otherwise the points
sorted (`sort.Float64s`), the middle one of an odd count, and
`(a + b) / 2` of the two middle ones of an even count. Infinities are
numbers: they sort to the ends, and the middle of `-Inf` and `+Inf` is
NaN. In a mode it is as every other reducer: `dropNN` leaves out nil, NaN
and infinities first, and a NaN result (a window with no number left) is
none; `replaceNN` puts its number in place of them, and of a NaN result.

**What Prometheus does** (3.16.0, `promql/quantile.go`, `quantile`, which
`quantile_over_time` calls): the samples sorted with NaN first
(`vectorByValueHeap`), the rank `0.5 * (n - 1)`; an odd count gives the
middle sample itself (`weight == 0`), an even one `a * 0.5 + b * 0.5`.
That is `(a + b) / 2` for every pair of floats but two kinds: where
`a + b` overflows (Grafana's is an infinity, Prometheus's the finite
middle), and in the last bit where a half is
subnormal (below 2.2e-308). Scaling by 0.5 is exact otherwise, and
rounding commutes with it. `-Inf * 0.5 + Inf * 0.5` is NaN, as Grafana's.
A NaN in the window gives a number, not NaN (NaN sorts first): a strict
median needs the same guard a strict `max` has.

**Design.**

- `rules.reducers` gets `median`, asked as `quantile_over_time` (the name
  classic conditions already use, which `Ask.PromQL` writes with its `0.5,`
  argument).
- A reduce straight over a Prometheus range query, in its mode
  (`Ask.direct`), with `S` the subquery range and `F` and `P` as in
  section 9:
  - strict: `quantile_over_time(0.5, (q)S) + 0 * (1 / min_over_time(((q)
    >= bool -Inf)S) - 1)`, NaN exactly where a point is, as a strict `max`
    is; two evaluations of the query.
  - `dropNN`: `quantile_over_time(0.5, F S) or count_over_time((q)S) *
    NaN`, read as none where it is NaN, as a `dropNN` `mean` is.
  - `replaceNN`: `quantile_over_time(0.5, P S)`, a NaN result read as the
    number.
  Every text writes the `0.5,` argument: no form may come out as
  `quantile_over_time(F S)`.
- Everywhere else a reduce is worked out in Go (`reduce`, `reduceMode`):
  over math or a threshold at the replay's steps, on Grafana's points
  (`--grafana-points`), the paired reduce of both kinds, a reduce on a moved
  grid, and a Loki reduce (`logReduce`). `reduce("median", …)` is
  Grafana's `Median` line by line: NaN of none and of any NaN (none
  included: it is a NaN with a payload), sort, the middle or
  `(a + b) / 2`, `sse.Plain` on the way out. The modes need nothing more:
  `reduceMode` already maps the input and the output for any reducer.
- Nothing else names the reducers, or it is found and changed: every
  switch on a reduce's `Fn`, the rule comparison, the notification checks,
  the port's checks of an ask's PromQL, and what a page or a report writes
  of a rule's reducer.

**What it changes.** A rule that reduces by median is backtested where it
was refused. Prometheus evaluates its query twice for a strict or `dropNN`
median, as for a strict `max`. A median is asked at Grafana's step, `R`, as
a `count` and a `sum` are, and so for as many points: Grafana's median is
over its own points (1s by default), each sample held until the next, so a
sample counts as many times as the seconds it was the newest. Asked at the
scrape interval it counts once, and a series scraped each minute gives a
different middle over five minutes (a ramp: 3.5 against Grafana's 4; a spike
of three minutes of 10: 5 against 10, and a firing lost). Classic
conditions' `median` was asked at the scrape interval before this, and now
is at `R` too.

Only Prometheus 3.16.0 has the `weight == 0` line (checked: 2.53.0, 3.0.0 and
3.5.0 through 3.15.0 don't). Without it a strict median is NaN where
Grafana's isn't, in three cases: an odd count whose point just above the
middle is infinite (`Inf * 0`), `+Inf` in the middle, and a single `±Inf`
point. A classic condition's `median`, which asks over the numbers,
infinities included, has them too.

**Tests.** `internal/rules`: the three texts pinned; `median` read from a
rule straight over a Prometheus query, over math, and over a Loki query.
`internal/replay`: Grafana's median of an odd and an even count, of NaN,
none, `±Inf`, `-Inf` and `+Inf` in the middle, of no points, in each mode.
`test/parsediff`: three more rows of the engine test
(`TestDirectReduceOnPrometheusEngine`), against `Median` copied into its
oracle, on every window there and on one of an even count; and
`TestMedianAskedAtGrafanasStepOnPrometheusEngine`, a series scraped each
minute (a ramp, a spike of three minutes, a step) with a rule's own ask at a
1m scrape interval, in each mode and as a classic condition's, against
`Median` of the engine's 1s range query of the series. Real Grafana in
`test/e2e/loki.sh`: a strict median of a sawtooth, which fires where a
`mean` or a `max` wouldn't; a `dropNN` median over `x / x`, firing by no
value where the window is all NaN; and a median over a Loki range query.

**As built.** As designed. `rules.reducers` has `median` (`quantile_over_time`),
and `Ask.direct` writes the design's three texts through one `call` that puts
the `0.5, ` first wherever the function is `quantile_over_time`, so no form of
a direct ask comes out without it (`TestDirectReducePromQL` pins each text and
checks for the argument). `reduce` in `internal/replay` is Grafana's `Median`
line by line, with `sse.Plain` on the way out and the input not sorted in
place. Nothing else switches on a reducer's name: a Loki reduce, the paired
reduce, a reduce over math and the points path all go through `reduce` by
`Reduce.Fn` or `Ask.Fn`, so a median reaches them with nothing more; a reduce
on a moved grid keeps its ask (`Folded`), which is the median's own text; the
notification checks read a direct ask's own expression, and the pattern for
the folded text already held `quantile_over_time(0.5, ...)` for the classic
condition's median; the rule comparison and the port's gate take the text
(`test/parsediff` runs it); a classic condition's reducers, which name
`median` already, are untouched. The one change beyond the design is
`keeps` (`internal/rules/events.go`): a median of an instant query's one value
is the value, as a `mean`'s is, so it is listed with them. The engine test's
windows needed a stale sample to make an even count of points (a window of
the 13 steps has 13 samples otherwise). `-Inf * 0.5 + Inf * 0.5` is NaN in
Prometheus as the design says, and the test pins it (`inf-both-middle`). A
`replaceNN` median evaluates the query twice too (the points and the
`timestamp` that fills in the number), as every other `replaceNN` reducer does.
`test/e2e/loki.sh` has `PmMedian` (a sawtooth, a median
below 35, where a mean or a max don't fire), `PmMedianDropNN` and `LkMedian`,
none run at the time of writing, and `test/e2e/missed.sh` has `nodata_explain`,
which a failed Loki check calls to say what Grafana's NoData for a data
source query is.

The review that followed found the median asked at the scrape interval, as
`min` and `max` are, which differs from Grafana's where the series is scraped
more slowly than Grafana's points (section 2): a `Counts` ask now, in a direct
reduce (`grafanaGraph`, which a moved grid's `Folded` ask is built from) and
in a classic condition's. Those are every place a median's ask is built, and
its step is the query's, `R`, whatever the scrape interval.

The Go median sorts a copy of the window at each evaluation: about 170 µs
over a day's 8,641 points, against 8.5 µs for `max`, so a 30-day replay of a
median over a day's window costs seconds a series. Selecting the middle in
linear time is left.

## 11. A mean on Grafana's points

Status: built (As built, below). The author's call (2026-12-06, "권장대로
한다"): what is faithful by default, what is cheaper as an option.

**What differs today.** A mean is asked at the scrape interval `S` (section
2: "`avg` weighs each sample alike rather than by how long it held"), for a
classic condition's `avg` and for a reduce expression's `mean` straight over
a Prometheus range query. Grafana's mean is over its own points (1s by
default), where a sample counts as many times as the seconds it was the
newest, the window's oldest one partly. Over 60s, a series of `t % 10` is
4.43 on Grafana's 61 points and 2.31 on 13 points 5s apart; a 1m-scraped
ramp or spike under a 5m window differs by up to half a scrape's change. A
rule whose threshold falls between the two fires where the backtest says it
doesn't, or the other way. The median had the same cause and was asked at
Grafana's step in section 10; `min`, `max` and `last` are the same numbers
at `S` and stay there.

**Design.**

- A mean is asked at Grafana's step `R`, as `count`, `sum` and `median`
  are: the reduce expression's `mean` in every mode, and the classic
  condition's `avg`. An ask carries that it weighs its points (a field of
  its own beside `Counts`, as `Counts` also says how the answer is read).
- `--grafana-points=false` (the chart's `grafanaPoints: false`, `serve`'s
  flag) asks a mean at `S` as before: the option already says "on the
  replay's cheaper points, not Grafana's", and its help and the chart's
  comment say this too. `Graph.AtTheScrape` (which `Replaying.Apply` applies
  under the option, after `OnSteps`) takes the field off; `OnSteps` alone,
  the fallback past a bound, leaves a mean at `R`, as what passed the bound
  isn't the mean's ask. A median is always at `R`: at `S` its even counts are
  averaged, which isn't Grafana's at any scrape.
- Cost: a mean asks about `S / R` times the samples (60 at a 1m scrape and
  Grafana's 1s), as a `count` does. Past Prometheus's `query.max-samples`
  the client halves the range and asks again (`internal/prom`, `tooBig`);
  past Lapilli's bounds (`--max-samples`, the port's) a rule is worked out
  as the bounds say today, and the port counts what it asks. Read where a
  bound now refuses or shortens what it didn't, and say so.

**What the bounds do** (read for the build; the first three are unchanged):

- `--max-samples` and the bound on one evaluation's math count the
  samples of the answers the history gives, the evaluations' points of a
  range query, not the subquery steps the server works out inside an ask: a
  mean's answer is one point an evaluation as before, so what they refuse or
  shorten is the same. The same for `Plan`, which counts requests (an ask is a
  range query over the replay's evaluations, one request in its chunks).
- The server's own bound is met sooner: Prometheus's `query.max-samples`
  counts the points a subquery loads, `S / R` times as many (60 at a 1m
  scrape and Grafana's 1s), as for a `count`. The client halves the range
  and asks again when it is told so (`internal/prom`, `tooBig`), as it has
  for a `count`, so a mean over a window and series Prometheus refused to
  work out asked as one range is asked as more, shorter ones, and one that
  a single step of is too many fails as the rule's query failing, not as no
  data; `--grafana-points=false` asks as before.
- The port (`lapilli serve`'s backtest of a pull request's rule) counts each
  query it asks as the replay asks it: its text (`Graph.Expr` at
  `Rule.AskStep`) is held to a subquery of 11,000 points at most, so a mean
  is counted at `R`. A mean over a window Grafana asks at its step (at most
  11,000 steps, or its query fails and the rule isn't replayed) is taken as
  before. A window of more than 11000·`R` isn't asked of the port at all:
  Grafana's own range, both ends rounded down to its step, spans 11,001
  steps at some evaluations (for 121,005s at 11s, when `(T - to + utcOffsetSec)
  mod 11 <= 4`, which some 10s tick reaches whatever `to` and `utcOffsetSec`
  are, as `gcd(10s, 11s)` is 1s),
  which Prometheus refuses, and the parse-time check lists the rule as not
  replayed (section 8, "Windows past 11,000 steps"); before this it let such
  a window through, and the port refused it ("a subquery 11000 points") for
  a mean at Grafana's step alone, where at the scrape interval (15s) it was
  8,067 points and not refused. The port refuses no rule whose query Grafana
  answers: a window of exactly 11000·`R`, asked at `R` as a count, sum,
  median or mean, reaches at most 11000·`R` + `R`/2 back (`R` up to a
  second) or 11001·`R` less a millisecond (over a second), which is 11,000
  steps rounded down, so it is taken (`serve`'s
  `TestBacktestPortCountsAMeansPointsAtGrafanasStep`: `R` of 500ms, 1s,
  1.5s, 2.5s and 11s, `--grafana-points` on and off). The port's bound is
  unchanged. Its admission is by the
  requests planned (`Plan`, `fits`), and the planned count is the same; the
  requests made are not, past Prometheus's `query.max-samples`: the client
  halves the range and asks again, requests the plan doesn't count. For a day
  chunk and a 5m window at 1s, a 300-series mean needs about 52 million peak
  samples on Prometheus 3.16's engine (about 173,000 a series, in proportion
  to the series, to the window plus the chunk over `R`), past the default 50
  million for more than about 290 series of a classic `avg` or a `dropNN`
  mean (about 570 for a strict one), where at a 1m scrape it was more than
  11,000 to 17,000. A pull request's backtest admitted as fitting
  `--backtest-timeout` can so run past it, and the port reports that as the
  timeout with why (the message names the halved ranges and
  `--grafana-points=false`, the way back to fewer samples). The adaptive
  halving is kept: planning shorter chunks would multiply the requests of the
  usual rule of a few series. The limit and the figures are in
  `docs/limits.md`, the help of `--grafana-points` and the chart's comment.

**Tests.** `test/parsediff`: a mean's ask, `PromQL(scrape)` at a 1m scrape,
on Prometheus's engine over a 1m-scraped ramp, spike and step, against
Grafana's mean of the engine's own 1s range query, in each mode and for the
classic `avg`, failing before. `internal/rules`: the step of a mean's ask
at scrapes 0, 15s and 1m, and at `S` under `AtTheScrape`, where a median's stays
at `R`. Real Grafana in `test/e2e/loki.sh`: a mean straight over a
Prometheus range query whose points 5s apart (the step the e2e's 15s scrape
gives) and 1s apart fall either side of the threshold.

**As built.** As designed. `Ask.Weighs` (`internal/rules/classic.go`), beside
`Counts` and honoured by `Ask.window` the same way, is set for a reduce
expression's `mean` straight over a Prometheus range query (`grafanaGraph`,
every mode, and the `Folded` ask a moved grid falls back to, which copies it)
and for a classic condition's `avg`. `Counts` itself isn't set: it is read by
`Ask.window` and the parsed form of a rule and nothing else (checked), and
`AtTheScrape` has to take the one off and leave a median's, so they are two
fields. The parsed form writes `Weighs` only where it is set, so a rule on
points and the same rule on steps are two forms. `Graph.AtTheScrape` clones the asks
and takes `Weighs` off of every ask that has it and off of a `Folded`'s ask, so
the three asks a mean is built in (a direct one, a classic condition's, a
folded one) are asked at `S` as before; a median's asks have no `Weighs` and
stay at `R`. It doesn't rewrite `Queries`: `PromQL(0)` asks at `R` whether or
not an ask weighs, so the text is the same. `Graph.OnSteps` leaves `Weighs`
alone: the fallback past a bound (`internal/replay`, `condition`) keeps a
mean at `R`, and the option is `OnSteps().AtTheScrape()`, where the rule is
read with it (`Replaying.NoGrafanaPoints`) from the start, its scrape
intervals taken from both graphs. A mean on a moved grid is worked out in Go
on Grafana's points: its `Folded` ask, a subquery at `R`, is reached only
through `OnSteps`, so the test's points half of a moved grid reads that ask
without it being what the replay asks, and the half that means something is
the ask after `OnSteps`. The tests: `test/parsediff`
`TestMeanAskedAtGrafanasStepOnPrometheusEngine`, the median's test run for a
mean (a ramp, a spike of three minutes and a step of a series scraped each
minute, evaluated every minute and every 10s, in each mode and for the
classic `avg`, against Grafana's mean of the engine's 1s range query within
1e-9 for the mean alone, whose sum order differs in the last bits; the
median's is exact), which fails before; `internal/rules`
`TestMeanAskedAtTheQueryStepAndOnStepsAtTheScrape` (scrapes 0, 15s and 1m,
the step of each ask, on points, with the option and past a bound, with a
median, and a max at the scrape interval beside it); `internal/replay`
`TestMeanAskedAtGrafanasStepAndTheOptionAtTheScrape` (what the history is
asked, with and without the option) and
`TestMeanPastTheBoundStaysAtGrafanasStepAndTheOptionMovesIt` (a rule past a
bound keeps its mean at `R`, which failed before); `internal/serve`
`TestBacktestPortCountsAMeansPointsAtGrafanasStep`. The recordings of
grafana-13.3.1 and 13.3.2 held one mean's answer under the old ask
(`TestRealGrafana`, the classic `avg` of a NaN, over a function of the clock):
its key is replaced by the new ask's, worked out on Prometheus's own engine
(which gives the old key's recorded answer exactly, checked first), no other
key changed; the mean there is 1 whichever step, and the `cavg` rule of the
scraped recording falls on the same side of its threshold either way, so only
`PmMean` tells the two asks apart on a real Grafana. The `-scraped` recordings
have the new ask's answer already (`[1m500ms:1s]`, which the case of an
unknown scrape interval asks), and keep the old ask's (`[1m2s500ms:5s]`),
which nothing asks now. `test/e2e/loki.sh` has `PmMean`, not run at the time
of writing.

## 12. A group's fraction of a second

Status: built in 0.76 (steps 1 to 3 of the plan; the recordings are taken again
by the `measure` workflow). Replaces two "still to do"s of the roadmap's
Replay fidelity: a Loki group's fraction of a second, and instant queries an
evaluation for a short `--check-replay`.

### What is wrong now

Prometheus's rule manager, which Thanos Ruler, Mimir's ruler and Loki's ruler
run too, evaluates a group at `EvalTimestamp`: a multiple of the interval
plus the group's hash modulo the interval, in nanoseconds
(`rules/group.go`). That is a fraction of a second past a whole second,
and each rule is asked at that time: by Prometheus to the millisecond
(`timestamp.FromTime` floors), by Loki to the nanosecond. Lapilli places a
group to the second (section 5: `phaseOf` from `lastEvaluation`, and
`offset` from the hash, both truncated to seconds) and asks at the whole
second. So:

- **On Prometheus**, a sample stamped in the fraction, between the second
  and the group's time, is in what the rule read and not in the replay's,
  and a range's window is off by the fraction. At a 15s scrape and
  fractions spread over the second, about one evaluation in thirty sees
  another newest sample. It shows where a value crosses the threshold: the
  replay's firing starts or ends an evaluation away from the real one.
- **On Loki**, a line stamped in the fraction is counted an evaluation later
  than the ruler counted it. Log lines come at any time, so this happens at
  every burst's edges. The measurement and `test/e2e/loki.sh` stamp their
  lines past every group's fraction (the feed asks the ruler where they
  are), which hides it.
- **On Loki, the fraction can't be asked as things are.** Loki's frontend
  puts a range's points on multiples of its step since the epoch
  (`alignStartEnd`, loki.md). A placed group is asked at the greatest step
  dividing its step and its offset, and the points between are dropped
  (`lokiStep`, `lokiOnly` in `internal/prom`). That is 1s for an offset of
  whole seconds (60 points an evaluation of a 1m group), and 1ms for an
  offset with a fraction: about ten seconds of the range a request, 8,640
  requests a rule a day.

Per-evaluation instant queries were the roadmap's way round the last point
for a short `--check-replay`. They aren't built. `--check-replay` checks the
replay, and one that asked otherwise than the replay asks would check
something else. The replay itself asks at the fraction instead, at no more
requests than now.

### What changes

1. **A group's place, to the millisecond.**
   - From the hash (`offset` in `internal/rules/listing.go`): the hash
     modulo the interval floored to the millisecond, the time Prometheus
     asks at, not to the second. Which layout the server hashes with is
     still found by agreeing to the second (`agrees`). The API's
     `lastEvaluation` is the wall clock when the iteration started (in
     `group.go`, `start := time.Now()` and `setLastEvaluation(start)`), a
     little after the time it asks at, so it can't be matched closer.
   - From `lastEvaluation` (Loki, Thanos, Mimir, a server no layout agrees
     with): floored to the millisecond. It may be a millisecond past the
     time asked, by the ticker's lag (microseconds as a rule). The run
     says where a place comes from, as now.
   - `phaseOf` keeps its guard against nanoseconds past 2262. It takes
     `last.Unix() % interval` in seconds and adds `last.Nanosecond()`
     floored to the millisecond.
   - vmalert is unchanged: it asks at a multiple of the interval, or at
     `eval_offset` past one (section 5).
   - Grafana's rules are unchanged: Grafana evaluates at whole ticks of its
     10s base interval (section 8).
2. **Prometheus, Thanos and Mimir are asked at the fraction.** A range
   query's points are at its start and every step after, at any
   millisecond. `internal/prom` already asks a start with a fraction in
   milliseconds. A placed group's evaluations are its chunk's steps plus
   its place modulo the step (`placed`, `evaluations` in
   `internal/replay`), now in milliseconds.

   **VictoriaMetrics** is to be checked, from its source (v1.156.0,
   `app/vmselect`):
   - Does `query_range` round the start down to the step (`AdjustStartEnd`,
     for its cache)?
   - Does `nocache=1` stop it?

   If `nocache=1` stops it, an off-grid range is asked with `nocache=1`. If
   nothing stops it, a placed group on VictoriaMetrics is off its place
   today too, at whole seconds. It is then replayed on the steps' grid, and
   the run says so. The offset below can't serve PromQL: `time()` and the
   date functions read the step's time, not the evaluation's.
3. **Loki is asked on its grid, with an offset.** Take a placed Loki group
   whose evaluations fall at its steps plus p, with 0 < p < step.
   - It is asked at its step on Loki's own grid.
   - Every range in its expression is moved back by o = step − p: `[5m]`
     becomes `[5m] offset o`, and o is added to an offset already there.
   - The answer's point at t is the evaluation at t − o.
   - In LogQL, a range aggregation at t with `offset o` reads lines in
     (t − o − r, t − o]. That is what the ruler's instant query at t − o
     reads.
   - LogQL has no function of the time asked (`vector(s)` is s at any
     time), so nothing else in the expression moves.
   - It is one point an evaluation, where now it is up to sixty, so a placed
     Loki group costs fewer requests than today, and a fraction no more.
   - `lokiStep` and `lokiOnly` stay for what isn't rewritten.
   - Where the rewrite isn't made, the group is asked as today, at its
     place truncated to the second, and the run says so. That covers an
     expression the reader can't rewrite, and an offset that would pass
     what Loki parses.
   - `query_offset` and `--late` shift the time asked (`Rule.Lag`), as
     now. The offset is within that.
4. **Answers shared between rules.** Rules asked the same query at the same
   step and place share an answer, as now. Groups at different fractions
   no longer meet, so a query that two groups ask is asked twice. The plan
   (`Plan`, the backtest port's count) counts what is asked.

### What changes for rules replayed now

- **Placed groups:** every placed group on Prometheus, Thanos, Mimir and
  Loki is evaluated up to a second later than now, where it really is.
  A firing's start or end can move an evaluation at a crossing, and
  `--check-replay` agrees more. The CHANGELOG has this as Fixed for
  released versions, which placed groups to the second, and under
  "Before upgrading".
- **Placed Loki groups** ask one point an evaluation.
- **Recordings:** the recordings `prometheus-*` and `loki-*` ask otherwise.
  They are recorded again, at the pinned and the latest versions, by the
  `measure` workflow run on the branch.
- **The measurement feed** adds a stream stamped a millisecond past each
  second, inside every group's fraction over a millisecond, with a rule on
  it whose firing an on-the-second replay gets an evaluation late. The other
  streams stay past the fraction, as they are, so what they measure
  doesn't move.

### Tests

- **Unit:**
  - `phaseOf` and `offset` give milliseconds, and the 2262 guard holds;
  - a placed group's evaluations fall at milliseconds;
  - for the rewrite: ranges with and without an offset, `unwrap`, binary
    operations, `absent_over_time` and `vector`;
  - the points are moved back;
  - a group not rewritten is asked as today.

  Each test fails without its change.
- **`test/parsediff`:** a fuzzed LogQL expression, rewritten, is parsed by
  Loki 3.7.11's parser, and each of its ranges has the old offset plus o.
- **`test/e2e/loki.sh`:** the new stream and rule, against a real Loki
  ruler. It fails on `main` and passes with the change.
- **`test/e2e/compat.sh`** (Thanos, VictoriaMetrics) and the real-server
  Prometheus tests still pass.

### Plan

1. Places to the millisecond; Prometheus asks; the VictoriaMetrics
   question settled from its source.
2. The LogQL rewrite, Loki's asks, and `parsediff`.
3. The feed's stream, its rule, and `loki.sh`.
4. The branch pushed. `measure` is run on it at the pinned and the latest
   versions, and the `prometheus-*` and `loki-*` recordings are taken from
   the two runs. The `grafana-*` recordings don't change: Grafana's rules
   don't move.
5. The full checks, a review, and a pull request.

### As built

Checked against the sources named in the task, before it was built on; the
files are Prometheus v3.16.0, Loki v3.7.11 and VictoriaMetrics v1.156.0.

**The scheduler places a group at the nanosecond, and asks at it.**

- `Group.EvalTimestamp` (Prometheus `rules/group.go:422-445`): `offset` is
  `g.hash() % uint64(g.interval)` in nanoseconds (424), `adjNow` is the time
  less the offset (435), `base` the multiple of the interval at or before it
  (438), `next` is `base + offset` (441), and the time is
  `time.Unix(0, next)` (444). `run` waits for it at line 212. So the group's
  times are a multiple of the interval plus the hash modulo it, as the design
  says.
- The same time is what each rule is asked at. `DefaultEvalIterationFunc`
  (`rules/manager.go:86-116`) calls `g.Eval(ctx, evalTimestamp)` (109), which
  calls `rule.Eval(ctx, ruleQueryOffset, ts, ...)` (`group.go:538`), which
  asks `query(ctx, r.vector.String(), ts.Add(-queryOffset))`
  (`rules/alerting.go:389`): the nanosecond time less `query_offset`, none
  rounded. `EngineQueryFunc` passes it to `engine.NewInstantQuery(..., t)`
  (`manager.go:55`) and the engine reads it as `timeMilliseconds(s.Start)`
  (`promql/engine.go:1233-1235`, the nanoseconds over a million, so floored
  for any time after 1970), at 1284 for an instant query. The samples and
  `ALERTS` a rule writes carry `timestamp.FromTime(ts)`
  (`rules/alerting.go:250`, `:272`; `model/timestamp/timestamp.go:22-24`,
  `UnixMilli`). So Prometheus asks at the millisecond below the group's
  nanosecond time.
- `lastEvaluation` is not that time. `start := time.Now()` (`manager.go:89`)
  is taken when the iteration runs, and `g.setLastEvaluation(start)` (`:116`)
  is what the API says. The design placed both in `group.go`; they are in
  `manager.go` (the setter, `group.go:399-404`). The claim stands: it is the
  wall clock at the start of the iteration, a little after the time asked at,
  by the timer's lag, so it can't be matched closer than the millisecond
  below it and may be one past.

**Loki's ruler runs Prometheus's rule manager.** `pkg/ruler/compat.go:161`
calls `rules.NewManager(&rules.ManagerOptions{... QueryFunc: queryFn ...})`,
with `github.com/prometheus/prometheus` at
`v0.312.1-0.20260612131846-2ad3a8717015` (`go.mod:87`), not v3.16.0; the
same functions at that commit read the same (`EvalTimestamp` at
`group.go:422`, `start := time.Now()` at `manager.go:86`, `setLastEvaluation`
at `:94`). The query function (`compat.go:62-99`) hands the time `t` to the
evaluator: the local one builds `logql.NewLiteralParams(qs, now, now, 0, 0, ...)`
(`pkg/ruler/evaluator_local.go:43-47`), the remote one sends
`args.Set("time", ts.Format(time.RFC3339Nano))`
(`evaluator_remote.go:224`). So Loki asks at the nanosecond, not the
millisecond; the replay's place is the millisecond below, which is within a
millisecond of it, and a line stamped in that last millisecond is the limit
(the feed's edge stream is stamped at half the edge group's fraction past its
second, so it holds for any group, one at under a millisecond too).
The rules API's group `lastEvaluation` is `group.GetLastEvaluation()`
(`pkg/ruler/base/ruler.go:888`, `base/api.go:204`), the same wall clock.

**LogQL's `offset`.** The grammar (`pkg/logql/syntax/syntax.y:128-152`) has
`offsetExpr: OFFSET DURATION` (510-511) and gives each range at most one,
directly after `RANGE`: `selector RANGE offsetExpr`, `selector unwrapExpr
RANGE offsetExpr`, `selector pipelineExpr unwrapExpr RANGE offsetExpr`, and
`selector RANGE offsetExpr pipelineExpr [unwrapExpr]`, each also in
parentheses. It is a range's, not an expression's; there is no offset on a
vector aggregation or a binary operation, and none on a number or `vector(s)`.
What it means: the evaluator reads the lines from `q.Start() - Interval -
Offset` to `q.End() - Offset + 1ns` (`pkg/logql/evaluator.go:344-346`, and the
same at `:369`, `:1382`); the range vector iterator takes `start - offset` and
`end - offset` (`pkg/logql/range_vector.go:50-53`), takes each window as
`(rangeEnd - selRange, rangeEnd]` (`:108-109`, with `sample.Timestamp <= start`
dropped at `:157` and `> end` left for the next at `:152`) and stamps the
point at `current + offset` (`:195`). So a point at `t` is the lines in
`(t - o - r, t - o]`, which is what the ruler's instant query at `t - o`
reads, as the design says. LogQL has no function of the time asked
(`vector(s)` is `s` at any point), so only the ranges move.

**Loki's frontend aligns a range** (`pkg/querier/queryrange/splitters.go:308-319`,
`alignStartEnd`): the start is rounded down and the end up to a multiple of
the step in nanoseconds since the epoch, `start - start % step`. A range
whose start is on the grid is not changed, and this is what the rewrite
relies on.

**VictoriaMetrics, settled.** `queryRangeHandler`
(`app/vmselect/prometheus/prometheus.go:995-1011`) sets
`mayCache := !httputil.GetBool(r, "nocache")` (999) and calls
`promql.AdjustStartEnd(start, end, step)` only `if mayCache` (1010-1011).
`AdjustStartEnd` (`app/vmselect/promql/eval.go:78-100`) returns the range as
it is when `-search.disableCache` is set (79-82) or when the range has fewer
than `minTimeseriesPointsForTimeRounding`, 50, points (60, 85); otherwise
`alignStartEnd` rounds the start down to a multiple of the step
(`start -= start % step`, 106) and the end up, and drops the end by steps until
the number of points is what it was. So a range of 50 points or more, off the
step's grid, answered a range whose points are on the grid: every point at
another time than asked, silently, where a placed group was asked at its place
before (at the whole second, rounded again to the step). `GetTime` reads
`start` and `end` to the millisecond (`lib/httputil/time.go:17-31`), and nothing
else rounds. **`nocache=1` stops the rounding**: with it `AdjustStartEnd` isn't
called, and `mayCache` is false in the evaluation (`eval.go:199-215`).

So a range off the step's grid is asked with `nocache=1`
(`internal/prom/prom.go`, `queryRange`; `TestQueryRangeOffGridIsNotCached`).
Lapilli can't tell VictoriaMetrics from Prometheus, Thanos and Mimir by what it
asks: they all answer `/api/v1/query_range`, and the rules API of vmalert says
`concurrency` of its groups, not of the data source's. The argument is ignored
by the others (Prometheus's range handler reads the arguments it names with `FormValue`, `web/api/v1/api.go:1073-1095`, and Thanos and Mimir answer the same API), so it
is sent on every range off the grid, which are the placed groups'. A range on
the grid, and a Loki's, don't carry it. This is safe because the only effect
on VictoriaMetrics is its response cache for that request.

**What the replay does with the place.**

- `phaseOf` (`internal/rules/rules.go`) and `offset`
  (`internal/rules/listing.go`) give the millisecond: the hash's nanoseconds
  floored, and the seconds of `lastEvaluation` plus its nanoseconds floored
  to the millisecond, added as two numbers so the 2262 guard holds (a time
  of year 7000 is still placed). `Places` (Loki) uses `phaseOf`. `agrees` is
  still within a second; it tells a layout, and a group that has run is
  placed by the layout's own hash to the millisecond, not by its last
  evaluation.
- Each use of `Rule.Phase` was followed. `placed`, `gap` (and so `early`,
  `back`, `span`) and `evaluated` in `internal/replay` take nanoseconds and
  already handle a fraction: `gap` takes `int64(Phase) - lo.UnixNano()` modulo
  the interval, `evaluated` keeps the samples at `(t - phase) % every == 0`
  of the series the history answered, whose times are milliseconds; `sweep`
  asks `placed` for the same `off`; the history is asked from `a = c[0] + off`,
  at a millisecond, which `internal/prom` writes as seconds with three
  decimals (`queryRange`). `lapilli serve` keeps a phase only in `mcp.go`
  (it copies a rule's `Phase` into the version a proposal edits) and stores
  none in the ledger, so nothing it writes or compares moves. The listing's tag
  (`Listing.Tag`), which what serve keeps is under, hashes each group's place
  to the second still: a last evaluation's millisecond is the timer's lag,
  which differs from one evaluation to the next, and a tag that followed it
  would change at nearly every read of a listing (a first version of this
  did, and `TestServeListingChangeOnlyWhenPlacesDo` caught it). A group placed
  by its last evaluation keeps the millisecond it was first read at:
  `Listing.Sticky` and `StickyPlaces` (`internal/rules/listing.go`) put a
  group read again to within a millisecond of where it was, round the
  interval's end too (a held 59.999s and a read 0s), back at the place held
  (`StickyPlaces` takes the groups' intervals from the rules read), as `lapilli serve` reads the listings and the Loki ruler's places each
  minute (`setListing` and `extras`, `internal/serve/work.go`); a group that
  moved more is placed as read. The places go into the key serve's parsed
  rules are kept under (`parse`), so without it a millisecond across by the
  timer's lag parsed every rule again each minute
  (`TestServeLokiPlacesStickWithinAMillisecond`, `TestListingSticky`).
  `comparesweep.go` compares `Phase` for equality and is unchanged by it.
  The preflight's allow-list of the requests it sends (`internal/preflight`,
  `promQuery`) took the range query in four keys alone, and refused the
  `nocache=1` that a range off the step's grid now carries (the tests of
  `cmd/lapilli` caught that); it takes `nocache=1` and no other key.
- `AskedPhase(step)` (`internal/rules/logqlback.go`) is the place the replay
  asks at: `Phase`, except for a Loki rule that can't be asked off Loki's grid
  by moving its ranges back (`Rule.CannotBack`: its expression (below), a lag
  or a place that isn't whole milliseconds), or at a step that isn't whole
  milliseconds (where `lokiBack` can't rewrite), which is truncated to the
  second.
- **A rule's versions are asked at one place.** Two versions of one rule (a
  stint of a run where the rule changed, the two sides of `--compare`, the
  numbers of a sweep) evaluated at different times in one group would show a
  difference the edit didn't make. `rules.OnePlace` (`NewOnePlace`, `Of`) finds,
  by namespace, group and name (not the alert labels: an edit may change them,
  and the comparisons pair a rule by its name), the rules with a version that
  `CannotBack`, and sets `Rule.AtSecond` on every version of them, so that
  `AskedPhase` truncates all to the second. `replay.RunEach`, `PlanEach` and
  `Sweep` do it for the versions they are given, and `Replaying.AskInOnePlace`
  does it for the two sides a command or serve builds before it replays them
  (`placeFromAPI`, serve's backtest, the MCP compare, a change's backtest); a
  version that could have been moved is said, among the groups placed to the
  second, with "another version of the rule" as why, and a rule whose own
  expression can't be, placed by `Apply` from a ruler, with that reason
  (`TestVersionsOfALokiRuleAskedAtOnePlace`, `TestOnePlace`,
  `TestOnePlaceAcrossAnEditOfLabels`, `TestAskInOnePlaceSaysAnOwnExpression`,
  `TestVerdictSaysALokiRulerRuleAskedAtTheSecond`). For a pull request's or an
  agent's rules serve notes it to nowhere (`askedInOnePlace`), as it logs only
  its own groups (`sayUnplaced`). What can't be
  moved back is worked out once for an expression (`LogQLBackable` and
  `LogQLBack` keep what they found, bounded, and not an expression past
  `maxExpr`, whose key would be as long), not at every call of
  `AskedPhase`.

**The LogQL rewrite** (`rules.LogQLBack`, `internal/rules/logqlback.go`) works
on the text, not on `ParsedLogQL`'s form (a form to compare, with numbers as
`n:5`): `LogQLText` blanks the comments, every `[` outside a string, a comment
and a selector's braces is a range, and `offsetAfter` reads the offset after
it; the range is written again as `[r] offset Nms`, N the milliseconds of the
offset it had and `o` (in milliseconds, which Loki's lexer reads: `lex.go`
scans `15432ms`). The expression has to be read by `ParsedLogQL` first, so
a form the reader doesn't know (a Go-style `1.5s`, a `//` comment, a
log query) is refused with why; and what is made has to be read back by it,
with as many ranges, each offset the old plus `o`. The cases:

| expression | moved by `o` |
|---|---|
| one range | `[5m]` becomes `[5m] offset o` |
| a range with an offset | `[1m] offset 1h` becomes `offset 1h + o` |
| `unwrap`, before or after its filters | the offset follows the range, `... unwrap x [5m] offset o` |
| a pipeline, `bytes()` and `duration()` unwraps | the same |
| a binary operation | each side's ranges, each by `o` |
| `absent_over_time`, `label_replace`, a vector aggregation | the range inside |
| `vector(s)`, a number | nothing to move: unchanged, still asked as moved |
| a `[` in a string, a selector or a comment | not a range, left |
| `on`, `ignoring`, `group_left`, `group_right` (with or without labels) | each side's ranges, the matching as it is |
| a selector, with its pipeline and unwrap, in parentheses before its range | the offset follows the range, `({a="b"} \| json)[5m] offset o` |
| a log query, a `//` comment, a Go-style duration | refused: asked as before |
| an offset past a century, or not whole milliseconds | refused |

`internal/replay` (`lokiBack`) chooses `o` for the first evaluation's time
`x0` (less `Lag`, which is `query_offset` or `--late`): the distance up to the
next multiple of the step, in milliseconds, so the asked range starts on
Loki's grid and every point does (`start + o`, `end + o`, the same step); each
point at `t` is put at `t - o + lag`. A rule that isn't placed, or whose
`x0` is on the grid, is asked as it was. A rewrite that fails at ask time
(an offset that has grown past the limit) is asked as it was, off the grid,
which `internal/prom` answers by `lokiStep`, at a finer step: correct, and
dearer. Where the expression can't be moved at all, `AskedPhase` is the place
to the second, and `Replaying.Apply` says so with the groups that
asked this way, in the line where unplaced groups are said ("placed to the
second only ..."). `Plan` counts the same ranges (`ranges` calls
`lokiBack`), and a test (`TestPlacedLokiGroupToTheMillisecond`) holds Plan's
count to what `Run` asked.

The reader (`ParsedLogQL`) reads the vector matching of a binary operation
(`on (a)`, `ignoring (a)`, `group_left (x)`, `group_right`, after `bool`) and a
parenthesised selector before a range, as `syntax.y:128-148,394-450` has
them. Loki refuses a parenthesised operand straight after `group_left`, so a
`(` there is always its labels (`test/parsediff` found the reverse). The labels
are kept in the order written, which Loki prints; a form finer than Loki's
is no harm to what the reader says of two expressions. 60-second fuzzes of
`FuzzLogQLParsedSame`, `FuzzLogQLBack` and `FuzzLogQLPortGate` found nothing.

`test/parsediff` (`LogQLBackGate`, `FuzzLogQLBack`): Loki 3.7.11's parser
reads what is made, with as many ranges, each of the interval it had and the
offset it had plus `o`, and the rest of the AST (by `CanonLoki`, its offsets
put back) the same. A 60-second fuzz found nothing; the 543 seeds, 279 of
which are moved, pass.

**The feed and `loki.sh`.** The edge stream is stamped at half the edge group's
own fraction of a second past each second (`edgeStamp`: from the ruler's
`lastEvaluation` of the group `edge`, which the feed asks, and `loki.sh`'s push
asks every ten seconds; a millisecond until the group has run), the odd seconds
in `parity="odd"` and the even in `parity="even"`, for the first minute of
every two; the group `edge` (10s) has `EdgeOdd` and `EdgeEven` over `[1s]`. A
group at `E + f` (`E` whole) reads `(E + f - 1s, E + f]`, which holds the line
stamped `E + f/2` alone (that of `E + 1 + f/2` is after it, and that of
`E - 1 + f/2` before `E + f - 1s`), for an `f` of 2ms or more (under that, the
stamp is under a millisecond past the second, and a millisecond place can't be
told from the second: `loki.sh` skips the check, with a line saying so, and
`TestRealLoki` errors); a replay on the second reads `(E - 1s, E]`, the line of
`E - 1`. A 10s group's `E` all have the parity of `E = 10k + q`'s `q`, so the
ruler fires the stream of that parity and a replay on the second the other,
whichever `q` the group's hash gives, and `loki.sh` wants exactly one of the
two alike. On `main` the other rule fires only in the replay and the ruler's
only in the ruler; with the place to the millisecond each is alike. The rule
is in `rules.yaml` of the newest Loki recording (`edge.yaml`), which the
measurement provisions, so the next recording holds it. (A fixed millisecond
past the second, as a first version stamped it, was past a group that runs
earlier, one in a thousand.)

**A range off the grid refused with `nocache=1`.** An API that checks its
arguments, or a proxy before one, may answer HTTP 400 to `nocache=1`. The
client (`queryRange`, `internal/prom`) then asks the same range without it,
once, and keeps to that for the client (`noCacheRefused`); a proxy's own 400
(plain text, other JSON, a page) is taken for it as an API's is, as the second
ask tells the argument's refusal from the query's. A 400 of the query's own
isn't taken for it, as the same range without the argument fails too (the first
400 is the error); a second ask that fails otherwise (an overload, the deadline)
is the error, not the first 400 (`TestQueryRangeNoCacheRefusedByAProxy`,
`TestQueryRangeNoCacheRetryKeepsTheRealError`). The run says it once (`Counts.NoCacheRefused`: `lapilli verdict` on
stderr when it finishes, `lapilli serve` in its log): a VictoriaMetrics behind
such a proxy would round a placed group's range to the step
(`TestQueryRangeNoCacheRefused`).

**A Thanos query-frontend aligns the range.** `--query-range.align-range-with-step`
is on by default: the frontend rounds a range's start down to a multiple of the
step, which moves every point of a group placed off the grid onto it. What was
done: it is detected, not corrected. An answer to a range off the grid whose
points are all on it (and at least one point) can't be a range answered where it was asked (points are
at the start and whole steps after it), so the client counts it once
(`Counts.Aligned`, `noteAligned`) and the run says so, naming the flag that
stops it (`TestQueryRangeAlignedAnswerIsCounted`). The points aren't mapped to
the group's place: they are the evaluations at the grid, not at the place, and
the replay of that group isn't to be trusted, which the note says. Putting
them at the place would claim an evaluation the server didn't make. It is in
`docs/limits.md`.

**The recordings.** `period.json` of a recording taken with these asks says
`"places": "ms"`; `test/e2e/measure.sh` writes it for `prometheus-*` and
`loki-*`. `TestRealPrometheus` and `TestRealLoki` skip a recording without it,
saying "recorded before 0.76's millisecond places: record again", and
`TestRecordingsAreNotAllSkipped` fails when every recording of a kind is
skipped unless `recordingsStillOld` says they are. The four recordings
(`prometheus-3.5.0`, `prometheus-3.16.0`, `loki-3.7.9` and `loki-3.7.11`,
which takes the place of `loki-3.7.10`) were recorded again by the `measure`
workflow on this branch, at the pinned versions and the latest, so none is
skipped and the constant is false; `grafana-13.3.2-loki` was recorded again
with Loki 3.7.11 the same way. The `grafana-*` ones of Prometheus are as they
were and pass unchanged: Grafana's rules don't move. Each Loki recording has
the edge group, whose answers are the ruler's, at its place.


## 13. A `for` between two evaluations

Prometheus evaluates a group at its own times and nothing else: an alert
pending since one evaluation fires at the first evaluation at or past its
`for`, and one whose condition stopped resolves at the first evaluation at or
past its `keep_firing_for`. A `for` of 30s in a group evaluated every minute
is a minute's wait; 90s is two.

Until this, the replay took both as times. It asked the history from the
period's start less the `for` and `keep_firing_for` exactly, so where they
weren't a whole number of steps every evaluation of the rule fell between the
steps (with `for: 30s` at a 1m step, at each half minute), and it started a
firing `for` after the first sample, an evaluation or not. Now the replay
looks back by whole steps, each rounded up, and a firing starts at the first
evaluation at or past its `for` (`firing.FromSeries`), as `keep_firing_for`
already ended it. The replay had done so since 0.1.0 (`keep_firing_for`
since 0.15.0, which added it to the look-back); found by replaying public rule sets beside
`promtool test rules` over the same series (`test/replaydiff`), where
awesome-prometheus-alerts' `PostgresqlReplicationLag`, `for: 30s`, was
alerted otherwise than by Prometheus's ruler. A group placed within its
interval (section 5) keeps its place.

The look-back before the period is of evaluations too: a `for` and a
`keep_firing_for` are each rounded up to the group's interval where that is
longer than the step, and where the period starts between two evaluations,
the look-back starts from the one before it (before: rounded to steps, so an
alert firing before the period was seen from intervals into it). And the
period's start doesn't decide whether an alert had fired: a `for` met, and a
`keep_firing_for` held, are worked out at the evaluations themselves, those
before the period's too, and only the start reported is moved to the
period's (`trim`). Before, a firing couldn't start before the period, so one
whose condition had already stopped, held by `keep_firing_for`, never
started at all. Across versions of a rule, the `for` that counts is that of
the version in effect at the evaluation the alert would fire at.
