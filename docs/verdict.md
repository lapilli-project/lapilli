# Use `lapilli verdict`

```sh
# a week of your Grafana rules, against your own Prometheus
lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 --incidents incidents.yaml

# what Prometheus actually fired last month
lapilli verdict --alerts --prometheus http://prometheus:9090 --since 30d --incidents incidents.yaml

# a rule you are about to merge: would it have caught last quarter's incidents, and how often would it have paged?
lapilli verdict --rules new-rule.yaml --prometheus http://prometheus:9090 --since 90d --incidents incidents.yaml

# weekly, into node_exporter's textfile collector
lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 --incidents incidents.yaml \
  --metrics > lapilli.prom.tmp && mv lapilli.prom.tmp lapilli.prom
```

Which run answers which question (a retro, a number to pick, a change
week by week) is in [Which backtest for which question](backtest-questions.md).

## Reports as JSON, CSV and metrics

`--json` gives the whole report, every firing and its stone included;
`--csv` the firings alone, a row each (rule, severity, labels, start, end,
stone, the incidents it caught, re-fired), for a spreadsheet, a cell that
starts with `=`, `+`, `-` or `@` written with `'` before it so it isn't
run. [docs/numbers.md](numbers.md) defines every number, says how to
count each again from `--json` with jq, and lists the fields, columns and
metrics that keep their names. `--metrics` gives `lapilli_rule_firings`, `lapilli_rule_caught`,
`lapilli_rule_nothing`, `lapilli_rule_unjudged`, `lapilli_rule_refired`, `lapilli_rule_incidents`,
`lapilli_rule_incidents_first`, `lapilli_rule_incidents_alone` (by `rule`),
`lapilli_rule_nothing_by_hours` (by `rule` and `hours`: `asleep`,
`off_hours`, `at_work`), `lapilli_rule_episodes` and
`lapilli_rule_episodes_caught` (each rule's firings counted as
[episodes](numbers.md#episodes), and those caught), `lapilli_incidents`
(by `state` and `source`) and `lapilli_incident_detection_delay_seconds`.

Grafana's rules, from files or from `--grafana`, are all replayed against
one history, `--prometheus`, whatever PromQL data source they name (only
Loki's are asked of their own). With rules on several, `verdict` warns, and
[`preflight`](design/preflight.md)'s `rules.sources` says so: replay each
data source's rules in a run of their own, against its Prometheus (`--rule`
picks them by name).

## How little a precision rests on

A precision of 60% may be 3 firings of 5 or 300 of 500. `--intervals` gives
each precision in the report the range it could be in, with 95% confidence,
from how many firings were judged: `60% (23–88%)`. The range is the Wilson
score interval of the firings that caught something out of those judged,
which holds at the small counts alert rules have. In `--json` it is
`precision_interval`, with `low` and `high` from 0 to 1, on each rule; with
`--compare`, on each rule of each side, in the text and in `--markdown`
too. A rule with no firing judged has no precision and no range. It
changes no judgement: a rule is noisy by `--noisy-firings` and
`--noisy-precision` whatever its range. Without the flag, every output is
as it was. `--intervals` is refused with what shows no precision: `--sweep`,
`--incident`, `--csv`, `--metrics`, `--check-replay` and `--check-content`
(`--push` and `--slack-webhook-file` send the text report, with its
ranges, to Slack, and the metrics to a Pushgateway, which have none); `lapilli serve` doesn't take it,
and says the range on a proposal's page itself
([docs/design/howsure.md](design/howsure.md)).

## What people did about each firing

A firing that caught nothing written down may still have been worth the page,
and a page nobody answered was noise whatever happened. Three flags read what
was done:

```sh
lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
  --incidents incidents.yaml \
  --responses responses.yaml --rollouts --deploys deploys.yaml
```

`--responses FILE` is the pages the paging tool sent and whether a person
acknowledged each. `--rollouts` reads rollouts, rollbacks and scales from
kube-state-metrics in the same history, and `--rollout-match LABEL` names a
label whose value is a workload's name. `--deploys FILE` is the file
`lapilli serve` takes. Any of them gives each firing a response, and says
whether it was useful, and a RESPONSES table follows the rules. A rule is
then found noisy by `--noisy-by useful` when `--responses` or `--rollouts` is
given, unless `--noisy-by caught`; `--deploys` alone leaves it `caught`. They
need no `--incidents`. [What people did when a rule fired](responses.md)
says what each reads, how a response is decided, and what the report adds
(`--json`, `--csv`, `--metrics`, `--compare`, `--redact`).

## Who each firing reached

Given the alert manager's configuration, a report says who each firing reached:

```sh
lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
  --incidents incidents.yaml --alertmanager-config alertmanager.yml \
  --external-labels cluster=prod --silences silences.json
```

`--alertmanager-config` is the file (or Mimir's or Cortex's API) `--check-content`
reads; with `--grafana`, its notification policies, contact points and mute
timings are read too. `--external-labels NAME=VALUE` (repeatable) are the labels
Prometheus adds to each alert as it sends it, `--silences FILE` the silences
Alertmanager held, and `--paging-receivers REGEX` the receivers that page whatever
they send with. A NOTIFICATIONS table follows the rules, with each rule's
notifications, pages, pages for nothing and inhibited share; `--compare` starts
with the pages before and after. `--notifications-worked-out=false` leaves it all out. These
are worked out from the configuration, not recorded ([Who a firing reached, worked
out](notifications-worked-out.md)).

## Alerts on a dependency

`--depends PROMQL`, with `--depends-labels FROM,TO`, gives a graph of who
calls whom, read once from the history, so that an alert on a service an
incident's service calls (a database's, a queue's) catches it though their
`--match` labels differ; `--depends-match`, `--depends-depth`,
`--depends-direction` and `--depends-step` say which label names the
services, how many calls away count, in which direction, and how often the
graph is read. The catch is marked `(via checkout → payments-db)` and the
report says how many catches were so ([An alert on a dependency](dependencies.md)).

## Which number, which `for`

When a number or a `for` is in doubt, `--sweep RULE` tries others for one
alert rule over the period, asking the history once, or once more for each
`for` that looks back by a part of a step:

```sh
lapilli verdict --rules rules/ --prometheus http://prometheus:9090 \
  --incidents incidents.yaml --since 28d --sweep HighErrorRate
```

A change to a rule's number or `for` is swept beside the comparison with
`--compare … --sweep-changed` ([compare.md](compare.md#the-numbers-around-a-change)).

`RULE` is the rule's name, exactly. A name no rule has, or two rules have,
fails the run. It needs `--incidents` or `--impact`, as nothing is judged
without them, and `--rules` without `@TIME`, `--loaded-rules`, `--grafana`,
`--ruler` or `--loki-rules`: the rules as one version.

Each pair fires what `lapilli verdict` gives for the rule with that number and
`for`: it looks back from the period's start by that `for` and the rule's
`keep_firing_for`, on the steps that gives. `for`s whose look-backs are whole
numbers of steps share one question to the history; a `for` or a
`keep_firing_for` that is not (30s at a 1m step) makes one more. A Grafana
rule's `for`s are each replayed on their own.

It tries the rule's own `for` and those of 0, 1m, 2m, 5m, 10m, 15m, 30m and
1h that are a whole number of its evaluations. For a rule whose condition
compares a value with one number, it tries the rule's own, up to four round
numbers on the side that holds more, as far as [near misses](how-it-judges.md#near-misses)
look, and up to four on the other. A Grafana rule's number is read as a
threshold's, a classic condition's or a math expression's single number
(`$A > 5`) and tried as a cross, not the grid: its own `for` with each number,
and its own number with each `for`, each pair a replay of its own, within
`--timeout`; the report says the grid is a cross (`"grid": "cross"` in the
JSON). For any other rule only the `for` is tried, and the report says why: it
compares more than one number, its values can't be read, its number is on the
right of `unless`, or its number is 0.

`--sweep-grid` tries every number with every `for` of a Grafana rule too,
up to 9 numbers and 9 `for`s, 81 replays. The report says how many replays
the sweep took (`replays` in the JSON) and, of a cross, how many the whole
grid would (`grid_replays`).

A Grafana condition with more than one number is swept too: a threshold's
range, a math expression joining comparisons with `&&` or `||`, or classic
conditions. Each number is tried around its own with the others held as they
are, beside the `for`; numbers are not tried together. The report lists them,
and each row names the number it moves (`$B > 0.85`, or `avg(A) > 0.85`).
In the JSON, `numbers` lists them (`of`, `op`, `value`, `bound` as a proposal
names it, `place` in the condition, and `why_not` for one that isn't moved),
and each row has `number`, its value, and `moves`, which in `numbers` it
moved, from 1; a row that moves more than one, the rule before a change, has
`changed`. 4 numbers of a condition are moved; of the others, and of the parts
held, 4 are named and the rest counted (`numbers_more`, `held_more`). A part that has no number of its own to
move is listed as held, with why (`held`): a comparison with a value worked
out (`$B > $C`), one inside arithmetic other than a scaling, or a ref of an
earlier step that compares. A comparison under `!` or scaled (`($B > 1) *
100`) is a number like any other, listed after the plain ones, `!` turning its
comparison round. A range's end isn't tried past its other end, whether the
range is a threshold's, a classic condition's or comparisons of one value
joined by `&&` or `||` alone (not one written under `!` or a scaling), and a
threshold with a recovery threshold isn't tried
past it; the numbers tried are then spread over what is left.

Beside the grid, the rule with its own number and `for` is tried with each
`keep_firing_for`: its own, and each of 5m, 10m, 15m, 30m and 1h that is at
least one evaluation of the rule. Each is one more question to the history
for a Prometheus rule (a Grafana rule's is a replay each, after the grid,
within the same `--timeout`) and is judged as a pair of the grid is. The
text puts them in a table of their own after the grid's, shortest first,
the rule's own marked; the grid, its front and its rows are as they were
without it. `--json` has them as `keep_firing_for`, rows with
`keep_firing_for_ns` (absent for none) and `now`, and not on the front.
They aren't tried for a rule whose source has no `keep_firing_for` to set (a
Loki ruler's, a Datadog monitor, a New Relic condition, a Google Cloud
policy, one resolved by hand), and the report says why
(`keep_firing_for_why_not`); out of time, the grid's report stands and says
so there. A Grafana sweep that runs out of time among the keeps keeps those
judged so far.

Each pair of a number and a `for` is judged on its own, against every
incident: its firings, black stones, firings with no record, the incidents
about the rule it caught (the same incidents for every row: those an alert
of the rule could be about, by the labels of the series it returned, or the
alerts the incident lists, and any a row caught), and how long from their start its catches came
(the median). With a period of 14 days or more, the last 7 days are kept
apart. Rows are chosen on the days before them, and each says how it does
on the last 7 beside the rule as it is: `holds` (no more black stones, no
fewer incidents caught, one of them better), `same` or `worse`. With less
than 14 days, nothing is held back, and the report says to give `--since
14d` or more.

The text shows the rule as it is and the rows no other row beats on the
days chosen on, up to 12, those that catch most first. `--json` has every
pair. With fewer than 5 incidents about the rule on those days, the report
says what the rows catch is too few to go by: they differ by black stones
alone.

It picks nothing. A row better on the days before that holds on the last 7
is one to try in a pull request, backtested with `--compare`. It doesn't go
with `--compare`, `--alerts`, `--firings`, `--markdown`, `--csv`,
`--metrics`, `--expect`, `--draft-expectations`, `--push`,
`--slack-webhook-file`, `--rules-history`, `--check-replay`,
`--check-content` or `--redact`, and `lapilli serve` doesn't take it
([docs/design/backtestcases.md](design/backtestcases.md)).

## The same numbers as `lapilli serve`

A firing that caught nothing is judged only where the record was kept.
`lapilli verdict` asks at the firing's own time; `lapilli serve` asks of
the firing's day in `--tz` (its week with `--record-by-week`). So an
incident later the same day, the day an incident's two weeks end, and an
impact signal read from mid-day give two numbers for the same firings.
`--record-by day` (or `week`) judges as serve does, so that a number you
read in CI and one on serve's pages, or one you check by hand, are the
same:

```bash
lapilli verdict --rules rules/ --prometheus http://prometheus:9090 \
  --incidents incidents.yaml --tz Asia/Seoul --record-by day
```

With `--impact`, the signal keeps the record from the first whole day (or
week) after its data begins, as serve does, not from that sample's time.
The text report says it under its header, and `--json` has
`settings.record_by` (`"day"` or `"week"`; it is there only with the flag).
Without the flag a firing is judged at its own time and the report is as it
was. It goes with `--incidents` or `--impact`, and with `--compare`,
`--by-week`, `--incident`, `--sweep`, `--intervals` and every output
([design/samejudging.md](design/samejudging.md)).

## How it asks the history

A replay asks for each query a day at a time, once for every rule that needs
it, and runs `--parallel` (8) rules at once against each API it reads:
`--prometheus`, `--loki`, each of Grafana's data sources; a Grafana is asked
`--parallel` requests at once at most for all its data sources, as it answers
for them all, shared fairly: a data source that holds places doesn't take the
last one while another holds none that asked within ten seconds, and a place
given back goes to the one waiting that holds fewest, so a slow data source
can't keep the others waiting on its answers. A server reached by two names,
as `--loki` and as a Grafana data source, or as `--prometheus` and `--loki`,
is asked as two. An API that turns a request away for now is asked again
after a wait:

- after HTTP 5xx (not 501), or a connection it dropped or reset, 2, 4, 8
  and 16 seconds;
- after HTTP 429 (too many requests), or a 503, that says how long
  (`Retry-After`, in seconds or as a date), that long, between a second and
  two minutes, plus up to a quarter, as often as it says so;
- after a 429 that doesn't, 4, 8, 16, 32, 60 and 60 seconds, a minute and a
  half to three minutes in all, past the window of a quota by the minute.

429s and 5xx are counted apart. Each wait is less up to half, or more up to
a quarter, so that requests turned away together don't come back together.
A request is asked again for five minutes at most from when it was first
pushed back, by an answer or by a wait for its turn the API asked for: the
API's answers and the waits for a turn count, and a request whose turn
doesn't come by then is given up; one already asked is waited for. A wait
that would end past `--timeout`, the API's or a turn by `--max-rate`, isn't
waited for: the rule is left unfinished then, as the deadline would leave
it, and the run exits 1 saying to raise `--timeout`.

A 429, a 503 or a connection dropped also halves how many requests may go
to that API at once: half of those in flight lately, or of the limit, if
fewer, from 64, for the whole run, down to one, once a second at most; eight
at once, as `--parallel 8` has, are four after one push back. One more may
go for every ten seconds without a push back, asked or not, so `lapilli
serve`, back an hour later, asks as many at once as before. While an API said
to wait, nothing else is asked of it: a request waiting for its turn looks
again when it wakes. Behind one Grafana, each data source backs off of its
own, as Grafana passes on what each answers. `--max-rate N` asks each API N
requests a second at most, evenly spaced, for a quota known beforehand:
`--max-rate 0.5` for one of 30 a minute; a Grafana's data sources share it.
Runs at once that share a quota should each take their part of it. This is
the same for `--prometheus` and every cloud's `--auth`, for `--loki`, its
ruler included, and Grafana's data source proxy, and for `lapilli serve`,
which takes `--max-rate` too. `--max-samples N` (default 10,000,000) is the
most samples the answers to one read of a rule's query may hold in all, some
64 bytes each at the peak. A replay reads a day at a time, on days from
midnight UTC, so the bound is a day's: 1,440 samples a series at a minute,
some 6,900 series firing all day. Past it the rule isn't replayed, and the
reason says to read it at a longer `--step`, over a shorter `--since`, or with
a larger `--max-samples`. `--grafana-math-limit BYTES` (default 1073741824,
1 GiB, as Grafana 13.1's; 0 for none) is the most memory a step of a Grafana
rule's math is let, estimated as Grafana estimates it before the step's pairs
are made: past it the evaluation is Grafana's Error, and the rule's
`execErrState` says what that does. One evaluation's math is also held to a
tenth of `--max-samples` items, at least 100,000, which a rule that pairs
many series with a series of no labels can pass: it isn't replayed then. A
reduce over math or a threshold of one kind's range queries is worked out on
Grafana's points, and a rule that passes the bound there (one evaluation's
math, or the answers to a batch of ranges past `--max-samples`, about 1,000
series) is worked out again on the replay's steps, and says so beside the
rule; `--grafana-points=false` (the chart's `grafanaPoints: false`) works
every such reduce out on steps, as before 0.76, asking about a tenth of the
samples and far fewer requests, and a mean (a classic condition's avg, a
reduce's mean straight over a range query) at the scrape interval rather than
Grafana's step. What lapilli does without, the configuration
and the targets Prometheus is asked for, and where a Loki's ruler runs its
groups as `lapilli serve` reads it each minute, is asked once, within 30
seconds, not while the API said to wait, and its answers don't change how
the rest is asked (the configuration 2 MiB at most, the targets 32, as
each is parsed whole); `lapilli serve` keeps where the groups run as last read
when it can't be read.

## Keeping off the alerts' quota

`lapilli serve` pointed at the history the alerts are evaluated against can
keep off their quota ([docs/design/quota.md](design/quota.md)). Its
`/metrics` counts what each process asks of each API (`prometheus`, `loki`,
`grafana`): `lapilli_serve_history_requests_total` by the class of the
answer, the 429s, the requests asked again and the seconds waited, to set
beside the evaluator's own errors. Each of these is off by default:
`--yield-on-429` stops a run's requests to an API at its first 429, not
asked again, and what reads the history after the run that round (reviews
of changes, the digest, backtests, changes carried out, the replay check)
waits for a later one; the rules left are replayed first by a later run,
from where they were missed, and the runs go no further than a week past
the oldest of them, so none is given up (`--yield-for DUR`, a day at most,
leaves the API alone longer). `--guard EXPR` holds each run, and each day of
a catch-up, while a PromQL expression such as
`rate(prometheus_rule_evaluation_failures_total[5m]) > 0` returns anything
or can't be read; one refused as written fails the run. `--catch-up-hours
01:00-06:00` keeps a catch-up, more than a day behind (the first start's
`--backfill`, a run after being down that long), to those hours in `--tz`,
at `--catch-up-rate N` if given. A run that waits is kept in the run history
as held, with why, and `lapilli_serve_runs_held{reason}` says it.

## Progress while it runs

A run that takes longer than 15 seconds says on stderr, every 30 seconds,
how it is going; `--progress=false` keeps it quiet. A run the history
answered HTTP 429 says so at its end either way. stdout has the report
alone; the [backtest recipes](../recipes/backtest) copy stderr to the job's log
as it comes, and none of the progress to the comment. A comparison counts
replays: a rule changed is replayed before and after.

```
lapilli verdict: after 2m30s, 23 of 61 rules replayed, 412 requests to the history, 37 asked again after a wait, 35 answered HTTP 429
```

## When a query fails

A query fails one of two ways, and its rule's reason says which:

- `query failed: the history couldn't be read: ...`, a failure of the run:
  the history wasn't reached (a connection, a name, TLS), didn't let lapilli
  in (HTTP 401, 403, 407, credentials that couldn't be had), wasn't where it
  was said to be (404, a redirect to sign in, a page or JSON that isn't the
  API's, from a proxy or a gateway), or turned the query away to the end
  (408, 429, 5xx). Another run, or this one with its access mended, may
  replay the rule.
- `query failed: ...` otherwise, the history's answer to the query as
  written, which every run gets: refused in the API's own words (HTTP 400
  or 422: a parse error, an execution error), too large however short the
  range asked, not done (501), or an answer that can't be read.

A rule whose replay failed for the run (the history unread, or the time run
out) is named with why at the top of the report, as the rest of it leaves
the rule out, ten at most, and at its foot with the rules that can't be
replayed at all (a CloudWatch metric alarm, a rule paused, a query the API
refused as written). `--json` lists both in `unreplayed`, each with `failed`
true when its replay failed for the run and another run may replay it; in a
comparison, each with its side, `before` or `after`, but a rule alike in
both, replayed once for both, which has none. The exit stays 0, since what
was replayed holds, unless no rule was: a run in which every replay failed
exits 1, as it judges nothing (`--fail-nothing-replayed=false` exits 0
instead, and `--compare` is left as it was); `--fail-unreplayed` exits 1 for a
single rule that failed, for a check that a run that couldn't read the history shouldn't pass; so too for a rule whose
labels on each of its series are more than `--max-samples` lets a replay
hold (`too many labels on its series to replay`), which a rule's writer
could do to keep it out of a backtest unseen. It doesn't count a query
refused as written, which fails every run until the rule changes, nor a
Grafana rule replayed whose query outside its condition failed, which the
report notes below its table. A run cut short by `--timeout` exits 1 either
way. The API's text in a reason is cut to 300 bytes, without what doesn't
show, and without the token, the signature or the password lapilli sent,
should the API echo it back; `lapilli serve` keeps a reason without how often
its request was asked.

## Grafana rules on Elasticsearch and OpenSearch

With `--grafana-searches N`, a rule `--grafana` reads whose condition is on
an Elasticsearch or OpenSearch data source is replayed: each of its
evaluations is asked of Grafana's query API (`POST /api/ds/query`) over the
evaluation's own window, with the rule's stored query and what Grafana's
alert path adds to it, and the answer is reduced as Grafana reduces it. It
reads only, with the token `--grafana-token-file` holds (a Viewer's may
query); `--grafana` must be https, or a loopback address. It is off by
default, as each evaluation is a search of your cluster.

```bash
lapilli verdict --grafana https://grafana.example.com --grafana-token-file token \
  --grafana-searches 20000 --incidents incidents.yaml
```

- `N` is the most evaluations a run asks, and
  `--grafana-searches-per-rule` (11,520, eight days of a rule evaluated every
  minute: the default week and a day of look-back) the most of one rule. Rules are taken with the fewest first, then
  by name; one past a cap is left out whole. On Elasticsearch behind
  Grafana 12.2 or later, several evaluations go in one request.
  `lapilli preflight` takes `serve`'s flags: with `--grafana-searches N` it
  says over how many days each rule's backtest in `serve` would fit.
- What is asked beyond the rules' evaluations counts too. A data source's
  batched answers are checked against one evaluation asked alone, until one
  shows each had its own window; a batch that fails is asked again in halves;
  and where a rule would fire on a window with no document, the day before is
  searched, within what `--grafana-searches-per-rule` leaves that rule. A
  data source whose batch answers otherwise than alone is asked one
  evaluation a request.
- A data source is searched only when Grafana says it is Elasticsearch or
  OpenSearch, by its data source API and its frontend settings: never for
  what the rule's model says. A query's model may be 64 KiB at most.
- A rule left out, or whose search fails or answers past a bound, is judged
  from [Grafana's alert state history](#grafana-rules-judged-from-their-history),
  with why.
- A searched rule is marked "replayed in part": the replay reads what the
  index holds now, not what it held when Grafana asked. Documents indexed
  late or deleted since move it. Check against what fired first, with
  [`--check-replay`](check-replay.md).
- A window with no document before the query was seen to hold any can't be
  told from no history, and the report says so where a firing rests on it.
- Replayed: metric queries over a query string (Lucene), with the bucket
  aggregations and reducers Grafana takes. Not: ES|QL, raw DSL (Code mode),
  logs, raw data and raw documents, more than one visible metric, or a rule
  that reads PromQL or LogQL beside them. Each is listed with why.
- [`--compare`](compare.md#rules-on-elasticsearch-and-opensearch) searches
  them too, and [`lapilli serve`](serve-connecting.md#backtests-that-search-elasticsearch-or-opensearch)
  for the backtests asked of it.

## Grafana rules judged from their history

A rule `--grafana` holds that can't be replayed, its condition on MySQL,
Elasticsearch or OpenSearch (without `--grafana-searches`), InfluxDB, a cloud's monitoring or TestData, is judged from
what Grafana's own alert state history says it fired, read as
[`--check-replay`](check-replay.md) reads it: in annotations, Grafana's
default from 12.4 on, or in Loki, from a day before the period, with the
token `--grafana-token-file` holds (a Viewer's). Its stones, precision,
re-firings, hours and the incidents it caught are counted as any rule's.
It stays not replayed, with why, so it has no longer `for`, near miss or
`--compare`, and the report says so under its table; `--json` gives it
`source` `grafana`. Its labels are as the history keeps them, in
annotations a colon an underscore. Where the history can't be read, holds
nothing from before the period, or doesn't tell the rule apart (passed
over changes of it, or gives its title to another rule too), it is listed
as before, and stderr says why. `--grafana-history=false` lists them all
([docs/design/grafanajudged.md](design/grafanajudged.md)).

## Rules replayed and firings recorded in one report

A team whose alerts are partly rules and partly a cloud's own alarms that
can't be replayed can have one report. Give `--firings FILE`
([a cloud's own alarms](cloud-alarms.md)) beside `--rules`, `--loaded-rules`,
`--grafana`, `--ruler`, `--alarms` or `--loki-rules`: the recorded firings are
judged with the replayed ones, over the same period, against the same
incidents, and each recorded alarm is a rule of the report. An incident only
an alarm caught is caught, not missed. Such a rule is not replayed, as a
Grafana rule judged from its history isn't: no longer `for`, near misses or
`--compare` for it, and the report says so under its table; `--json` gives it
`source` `firings`. It is no rule that couldn't be replayed, so
`--fail-unreplayed` and `--fail-nothing-replayed` count only the rules
replayed: a run in which every replay failed exits 1 though the recorded
firings were judged, the report then judging only what was recorded. A rule's firings come from one place: a name both a rule replayed
and the file have is refused, exit 2, listing up to five of them.
`--firings-prefix STR` puts `STR` before every recorded name, to keep the
two apart on purpose (an incident's `alerts` then name a recorded rule as the report does, with the prefix: `cloud/X`, as the firings keep no name but that one, and with `--linked-only` an alert `X` links to no recorded rule); alone, with `--firings` and no rules replayed, it is refused, exit 2. `--firings` doesn't go with `--alerts` or `--compare`.

## One incident

"Would these rules have caught this incident, and how soon?" A retro asks
it of one incident, and so does a change to the rules.
`--incident ID` takes the incident with that `id` from `--incidents`; an id
the file doesn't have fails the run, naming the file.

```
lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
  --incidents incidents.yaml --incident INC-12
```

Without `--from`, `--to` and `--since`, the period is the incident and what
is around it: from its start less the longest lead (`--lead`, or a signal's
own) and an hour, to its end, or an hour after its start when no
end is written down, and an hour more, and no later than now; both ends on
`--step`. When a rule needs longer than that to fire, its longest `for` plus
the longest lag it has (`--late`, a group's `query_offset`) and a step
replaces the hour, so a rule that fires once the incident is over is still
replayed. With a period given, the incident must start in it, or the run fails.

Every incident in the file is still judged, so a firing about another
incident in the same hours isn't black for this one; only this one is
shown: when and for how long, its labels, the rules that caught it, each
with how long from its start (before it is negative, within the lead), and
marked as `linked`, loose or by the service graph as ever; the rules that
fired once it was over; the near misses for it, found as for any incident
nothing caught; with `--room`, the room of each rule that caught it, little room
marked ([Room in a catch](how-it-judges.md#room-in-a-catch)); and, when nothing caught it and a rule couldn't be
replayed, that whether one would have isn't known ("nothing in time" when a
rule fired once it was over, "nothing fired" when none did). No stones and
no `noisy` are shown: a rule's stones over a few hours say nothing of the
rule. The steps that look
at the rules over the period (a longer `for` for noisy rules, a `keep_firing_for`
for rules that fired again, firings with
no record, rules that read nothing) are skipped.

With `--compare`, each side's catches are shown, and one line for what the
change does to the incident: caught both ways, and the first catch how much
sooner or later; lost, with the rule that caught it before; gained; or
missed both ways, or that it isn't known when a side had a rule that
couldn't be replayed. `--fail-missed` fails when the change loses this
incident, not another in the same hours, and the line follows it: an
incident it counts as not known (a rule after the change couldn't be
replayed, a paused one among them) is "not known", never "lost".
A comparison has no near misses. When nothing that decides when a rule
fires differs, nothing is replayed: the incident is shown with "Nothing
that decides when a rule fires differs: it is caught as before, and nothing
was replayed.", and no catches.

`--json` gives `{"incident", "from", "to", "caught_by", "fired_after",
"near_misses", "not_known"}`; with `--compare`, `before` and `after`, each
`{"caught_by", "fired_after", "not_known"}`, and `change`, one of
`caught_both`, `lost`, `gained`, `missed_both` and `not_known`, with `sooner_ns` when it
is caught both ways: the first catch's delay before the change less its
delay after, so positive when it comes sooner. When nothing that decides
when a rule fires differs, it is `{"incident", "change": "unchanged",
"replayed": false}`: no period, no sides.

`--incident` gives text or `--json` only: `--markdown`, `--csv`, `--metrics`,
`--push`, `--slack-webhook-file`, `--draft-expectations`, `--expect` (with
`--expect-before` and `--fail-expectations`) and `--redact` are refused, as
are `--check-replay` and `--check-content`, `--changed-only` (a rule left
alone may catch the incident), and `--alertmanager-config`, `--work-hours`,
`--sleep-hours`, `--shifts`, `--on-call`, `--responses`, `--rollouts` and
`--deploys`, which count a period's firings and pages. `lapilli serve` doesn't take it.
`--impact` may be given too: its windows are judged as ever, but their ids
aren't known beforehand, so none can be picked.

## Rules kept in Terraform

Grafana alerting managed with the Grafana provider's `grafana_rule_group`
is read from the JSON Terraform writes once its values are resolved
(variables, modules and functions included), not from the HCL: `--rules`
takes it as it takes any rules, by what it holds. Of a saved plan:

```sh
terraform plan -refresh=false -out=tfplan && terraform show -json tfplan > rules.json
lapilli verdict --rules rules.json --prometheus http://prometheus:9090 --incidents incidents.yaml
```

or of the state, `terraform show -json > rules.json`. Every
`grafana_rule_group` in the root module and in its child modules is read,
as the Grafana provisioning file it describes: a rule is replayed, a
paused one is listed as paused, a recording rule is read as recorded. A
plan has the values the resources will have, so a group the plan destroys
isn't in it. A value Terraform can't know before it applies, such as a
`folder_uid` taken from a folder made in the same plan or a rule's `uid`,
is empty. `lapilli preflight` counts such rules as Grafana, from Terraform.
A pull request's backtest can render it: see
[recipes/backtest](../recipes/backtest/README.md#rules-rendered-from-terraform).

## New Relic's NRQL conditions

`lapilli verdict` replays an account's static NRQL alert conditions against
New Relic's own data ([design](design/newrelic.md)). It only reads: give the
user key a user whose role reads alerts and data.

```sh
lapilli verdict --newrelic 'https://api.newrelic.com/graphql?account=1234567' \
  --newrelic-key-file newrelic.key \
  --alarms 'newrelic=https://api.newrelic.com/graphql?account=1234567' \
  --incidents incidents.yaml
```

The account's NerdGraph is at `api.newrelic.com`, `api.eu.newrelic.com` or
`api.jp.newrelic.com`, and nowhere else is the key sent. Conditions are read
with `--alarms`, or from files with `--rules` and `--compare`: NerdGraph's
answer to `nrqlConditionsSearch`, or a Terraform plan's JSON
(`newrelic_nrql_alert_condition`, beside `grafana_rule_group`, as under
"Rules kept in Terraform"). Without `--newrelic` neither is read. Rules
written in PromQL in the same run need `--prometheus` as ever.

Each condition is one rule for each of its terms, told apart by `severity`
(`critical`, `warning`), and each firing is labelled with its facet values;
a value that isn't a string (a number, a boolean, null) has its type beside
it, in `NAME.nrql_type`. The label's name is the facet's `AS` name or the
attribute (a tag's, such as `tags.team`, in any quoting); a facet that is an
expression without `AS` (`cases(…)`, `if(…)`)
is `facet_1`, `facet_2` by its place in `FACET`. A condition whose signals and incidents together
pass `--max-samples` isn't replayed, and says so.
A facet that holds something private (an email address) becomes a label in
the report, as New Relic's own incidents carry it; `--redact` gives labels
aliases in a report shown outside.

What isn't replayed is listed with why, and judged from its history: anomaly
and outlier conditions, predictive thresholds, sliding windows, a query with
`SINCE`, `TIMESERIES`, a subquery and the like, a timeslice metric, another
account's data. `--firings`, written by `recipes/firings/newrelic.sh`, is
tied to the conditions by their ID: an incident of a condition replayed is
left out, the replay standing for it, and one of a condition not replayed is
judged as that condition's rule. `--check-replay --check-firings FILE` sets
each condition's replay beside what it really fired.

A replay says where it can't be exact: New Relic's data is read as it is
kept now, by each point's own time, so `--late` doesn't apply; loss of
signal is timed by the data, not by when it arrived; an answer holds 5,000
facets at most; and days past a documented retention aren't replayed (a
retention the account changed isn't seen: its missing days read as quiet).
An incident is dated by its data, as New Relic's own `openTime` and
`closeTime` are; New Relic told of it once its window and delay had passed.
On a free account the replay of 13 conditions agreed with every incident New
Relic opened, to the second: the
[design](design/newrelic.md#checked-on-an-account) says what that settled
and what it couldn't.

A condition costs some `86400 / window / 360` requests a day of the period,
whatever its facets, 4 for a one-minute window, at most `--newrelic-requests`
a minute (600). With `--compare` in CI, the pull request's conditions decide
how many requests a run makes, and nothing but `--timeout` caps the total: set
`--newrelic-requests` lower where the account's other users need the rest.

## Any Prometheus-compatible API

`--prometheus URL` takes any Prometheus-compatible API: Prometheus, Thanos,
Mimir, VictoriaMetrics, or a cloud's managed Prometheus. The CI job
`e2e-compat` (`test/e2e/compat.sh`) runs `lapilli verdict` and
`--check-replay` against Thanos 0.42.5, a sidecar and its query, and
VictoriaMetrics 1.156.0, with vmalert 1.156.0 evaluating the same rules
there: the same firings as against the Prometheus beside them, and every
firing alike with `ALERTS`. For `--loaded-rules` on vmalert, give
`--prometheus` the VictoriaMetrics that answers `/api/v1/rules` from it
(`-vmalert.proxyURL`). Its groups are replayed at the times vmalert asks
their rules at, a multiple of their interval or `eval_offset` past one,
not when it last started them; a group whose file sets `eval_alignment:
false`, which its API doesn't say, is replayed as if aligned.
`--prometheus-token-file` adds a token, sent as a bearer token; with
`--prometheus-user NAME` it is that user's password, sent with Basic
authentication, so no password goes in the URL. `--loki-user` and
`--ruler-user` do the same for `--loki-token-file` and
`--ruler-token-file`, the latter for `--alertmanager-config URL` too.
`lapilli serve`'s writes take `--changes-ruler-user` and
`--changes-loki-user`, the reads' user without them.

A server whose certificate a private CA signed is asked with
`--ca-file FILE`, the CA's certificates in PEM: trusted beside the
system's for the HTTPS requests lapilli makes (the history, Loki, a ruler,
Grafana, the webhooks posted to, `serve`'s OpenID Connect provider), except
those to the public hosts notification services sign from, when they go
without a proxy. It is read
once, at start, so restart `serve` after it changes. Postgres takes its
CA in its connection string (`sslrootcert`). No option skips the check.

A server that asks for a client certificate (mTLS) is given one with
`--client-cert-file FILE` and `--client-key-file FILE`, PEM files, the key
unencrypted. Both are read again for each new connection, so a rotated pair
is picked up, and the certificate is sent only to a server whose request it
answers (its CAs and signature schemes). It is for the HTTPS requests
`--ca-file` is for. Postgres takes its own in its connection string
(`sslcert`, `sslkey`).

A gateway before a server may want headers of its own.
`--header-file URL=NAME=FILE`, given once for each header, sends `NAME` with
`FILE`'s text on each request to `URL`'s origin (scheme, host and port) and
no other. `URL` must be the origin of a server a flag names, such as
`--prometheus`; its path is ignored, and it takes no query. The file is read
for each request. Cloudflare Access's service tokens, for one, are two
headers:

```sh
lapilli verdict ... --prometheus https://prometheus.example.com \
  --header-file https://prometheus.example.com=CF-Access-Client-Id=./access-id \
  --header-file https://prometheus.example.com=CF-Access-Client-Secret=./access-secret
```

The headers are added after a cloud's request is signed, and are not part of
the signature. `Authorization`, `X-Scope-OrgID` and the headers lapilli sets
itself can't be given. A value of 8 characters or more is taken out of what a
server answers before it is shown, as a token is.

For a cloud's,
`--auth` sends the credentials it wants, taken from those the machine or
pod already has (environment, workload identity, instance or managed
identity, the cloud's CLI):

| Managed Prometheus | `--prometheus` | `--auth` | Read permission |
|---|---|---|---|
| Amazon Managed Service for Prometheus | `https://aps-workspaces.REGION.amazonaws.com/workspaces/WORKSPACE` | `aws` (SigV4) | `aps:QueryMetrics` |
| Azure Monitor managed service for Prometheus | the workspace's query endpoint, `https://WORKSPACE.REGION.prometheus.monitor.azure.com` | `azure` | Monitoring Data Reader |
| Google Cloud Managed Service for Prometheus | `https://monitoring.googleapis.com/v1/projects/PROJECT/location/global/prometheus` | `google` | `roles/monitoring.viewer` |
| Amazon CloudWatch, its OpenTelemetry metrics | `https://monitoring.REGION.amazonaws.com` | `aws` (SigV4) | `cloudwatch:GetMetricData`, `cloudwatch:ListMetrics` |

Amazon's hosts are those of each of its partitions: `amazonaws.com` (the US
GovCloud's too), China's `amazonaws.com.cn` and the European Sovereign
Cloud's `amazonaws.eu`, with their dual-stack, FIPS and VPC endpoint hosts.
An Azure query endpoint under `prometheus.monitor.azure.cn` (China) or
`prometheus.monitor.azure.us` (US Government) gets a token of that cloud's
audience, and any other host the public cloud's. The European Sovereign
Cloud, Azure China and Azure Government paths are held to the SDKs' values
and not tried against a real account.

`--aws-region` names the region to sign for when the URL doesn't (a VPC
endpoint, say). `--google-project PROJECT` is short for Google Cloud's URL and
`--auth google`. Lapilli only reads from these.

Of these, the Google path has been run against a real project. The Amazon
and Azure paths are tested against SigV4 and token checks written apart from
the SDKs, not yet against a real workspace; the reading of CloudWatch's
PromQL alarms and Google Cloud's PromQL policies, and their firing recipes,
against their documentation's answers, not yet a real account.

CloudWatch answers PromQL over the metrics sent to its OpenTelemetry
endpoint, and over AWS's own metrics once their OpenTelemetry enrichment is
turned on. It answers at most 500 series a query and says so only in a
warning; Lapilli takes that as the query failing, so a rule replayed is never
one cut short. Its queries count against a daily allowance (100,000 series
and 300 million samples a day, by its documentation), so lower `--parallel`
and the period before replaying many rules over weeks. Google Cloud keeps
some of its services' metrics, Istio's and log-based metrics six weeks only,
and every point older than six weeks ten minutes apart, so a replay further
back than that is coarser there.

Oracle Cloud has no managed Prometheus to query: OCI Monitoring is queried in
its own language, MQL. On OKE, give `--prometheus` the Prometheus you run
there; it needs no `--auth`.

## Each cloud's own rules

Each cloud keeps the alert rules of its managed Prometheus, and its own
alarms written in PromQL, in a form of its own, and `--rules` reads each:

| Cloud | Rules | To read them |
|---|---|---|
| AWS | a rule groups namespace | the AWS CLI's `describe-rule-groups-namespace` answer, as is; `--loaded-rules --auth aws` (`aps:ListRules`); or every namespace, as written, with `--ruler https://aps.REGION.amazonaws.com/workspaces/ID --auth aws` |
| AWS | CloudWatch PromQL alarms | the AWS CLI's `describe-alarms` answer, as is. The pending period is `for`, the recovery period `keep_firing_for`. Its other alarms are listed as not replayed |
| Azure | `Microsoft.AlertsManagement/prometheusRuleGroups` | an ARM template, or the JSON the Azure CLI or REST API gives for rule groups; or every rule group in a subscription or resource group with `--ruler https://management.azure.com/subscriptions/SUB --auth azure`. Severity 0 to 4 becomes `severity=Sev0` to `Sev4`, and `timeToResolve` is how long an alert stays firing once its condition stops |
| Google Cloud | `Rules`, `ClusterRules`, `GlobalRules` (`monitoring.googleapis.com/v1`) | the resources, as files or from `kubectl get ... -o yaml` |
| Google Cloud | Cloud Monitoring alerting policies with a PromQL condition | `gcloud monitoring policies list`, in YAML or JSON, or the API's answer. The condition's `duration` is `for`, its `alertRule` the name; its severity becomes `severity=critical`, `error` or `warning`; an alert closes at the first evaluation at least the larger of 270 s and two evaluations after its condition last held, as Google Cloud closes them. Every policy's interval is a multiple of 30 s (30 s unless it says), so give `--step 30s`. Policies with other conditions are listed as not replayed |
| Oracle Cloud | no managed Prometheus | the rule files of the Prometheus you run |

Google Cloud evaluates `Rules` within their namespace and cluster, and
`ClusterRules` within their cluster; Azure, a rule group with a
`clusterName` within that cluster. Lapilli does the same where the resource
says how: every selector in a `Rules` expression gets its namespace as a
`namespace` matcher, and in an Azure rule group with a `clusterName`, that
as a `cluster` matcher. A Google Cloud cluster's name isn't in the
resource, so with several clusters in one project, add `cluster` matchers
to the expressions, or point `--prometheus` at that cluster's data alone.

Lapilli finds the selectors by reading the expression, with a metric's name
as Prometheus 3's lexer reads it: letters of any script, digits, `_`, `:` and
`.`, so `http.server.requests` and `Expresión` are each one name, and get
one matcher. A name with a character that isn't in that, or a label name with
one, is written in quotes, as `{"http.server.requests"}` does.
