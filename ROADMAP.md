# Roadmap

Lapilli answers one question: which of your alerts are worth their page?
`lapilli verdict` answers it once, for a period; `lapilli serve` keeps
answering it, every hour, in a ledger with a dashboard. What follows is what
it doesn't do yet, area by area, with where it lives in the code. Each area
is a piece someone can take on and come to own; see
[MAINTAINERS.md](MAINTAINERS.md) for how owning an area works.

What comes first: the replay and `lapilli verdict`, with the pull request
backtests built on them. Everyone starts there, and a verdict wrong there
is wrong in every page after it, so a replay that differs from what really
fired is fixed before anything is added. What is large and will have to
be built anyway is built, not put off for being large. And where Lapilli
doesn't do something by default that someone may need, it is an option: a
flag that turns it on or off, or a value they can set.

The areas sort into a core and what is built on it. The core is the replay
and the verdict on it: [A first look](#a-first-look),
[Replay fidelity](#replay-fidelity), [What really fired](#what-really-fired),
[What to change](#what-to-change),
[Where rules and alarms come from](#where-rules-and-alarms-come-from),
[Clouds, checked for real](#clouds-checked-for-real),
[Pull request backtests](#pull-request-backtests) and
[Incidents in](#incidents-in). What is built on it is
[lapilli serve](#lapilli-serve) and [Changing rules](#changing-rules).
[Packaging and trust](#packaging-and-trust) covers both.

Some areas need what the current maintainer doesn't have: an AWS or Azure
account with a managed Prometheus, Loki alerts in real use, an incident
tool. If you do, you are the person this needs.

## Toward 1.0

1.0 is when what Lapilli keeps stops changing in a minor release. While
the version is 0.x, a minor release may change a flag or the API, its
changelog entry saying how (GOVERNANCE.md); the numbers past 0.99 are
0.100 and on, so 1.0 comes when what is below is done, not by counting.

What 1.0 keeps, through every 1.x:

- What [docs/numbers.md](docs/numbers.md#what-stays-the-same) lists (the
  report's fields, the metrics and their labels, the CSV's columns, the
  summary's and `--compare`'s schemas) changes only in a major release. A
  minor release may add to it, as now, said in the changelog.
- A command's flags, and serve's API ([docs/api.md](docs/api.md)), keep
  their names and meaning. One renamed is still taken under its old name
  until the next major release, a flag saying on stderr what it is now;
  one taken away goes only in a major release.
- The chart's values keep their names the same way.
- So do the inputs of the backtest action (`recipes/backtest/action.yml`,
  and the Marketplace action, which has the same) and the variables a
  recipe's header lists, and the keys of a repository in the watch's file
  (`serve.backtest.watch.repositories`, held in
  `cmd/lapilli/testdata/names/watch-keys.txt`): a job's file names them as a
  command line names a flag. One renamed is still read under its old name
  until the next major release, the job's log saying what it is now.
- A ledger a 1.x release wrote opens in every later 1.x, upgraded as it
  opens. What it holds that was recorded (the firings, incidents,
  notifications, notes, comments and what people set) is kept through each
  schema step; what is worked out from it may be worked out again. Going
  back to an earlier release after a schema step needs the copy kept
  before it, as now ([docs/upgrading.md](docs/upgrading.md)).

What comes before it, as it is what everyone starts from:

- **Newer servers.** The replay checked against the latest Prometheus,
  Grafana and Loki, not only the versions pinned here: their recordings
  taken with the `measure` workflow and kept in `internal/replay/testdata`
  beside the pinned ones, each real-server test passing on both
  ([Replay fidelity](#replay-fidelity)). Done for Prometheus 3.16.0,
  Grafana 13.3.2 and Loki 3.7.10 (0.72), Loki 3.7.11 (0.76), and
  Prometheus 3.17.0 and Grafana 13.4.0 (0.76); each newer release is
  measured so as it comes.
- **Pull request backtests through serve without a gap.** A rule serve
  doesn't run is backtested, not left out; and a Loki ruler's rules,
  Grafana's rules and cloud alarms are compared as parsed (what a pull
  request writes otherwise than serve's copy of a rule, its spacing, its
  quotes, its matchers' order, is still the rule), not by their
  text, as Prometheus's are: done in 0.72 ([Pull request
  backtests](#pull-request-backtests)).
- **Several replicas held by CI.** The kind e2e of three replicas
  (`e2e-replicas`) a required check ([lapilli serve](#lapilli-serve)):
  its downloads retried and Go's cache kept, and the test that failed it
  on a busy runner decided by locks, not time, done in 0.72; a required
  check on `main` since 2026-11-26.
- **The names looked at once more.** Every flag, API route, chart value,
  report field, action input and recipe variable read through as it will
  be kept; what 0.x left misnamed, or doing two things, renamed or split
  in the last 0.x minor releases, said in the changelog with what to do;
  and what takes a renamed flag, route or chart value under its old name:
  built in 0.72 ([Renamed names](docs/upgrading.md#renamed-names)), with
  the renames so far in it. The recipes' variables were read through for
  0.77 ([design/recipe-names.md](docs/design/recipe-names.md)): two renamed.
  What 0.x renamed with the old name beside the new (a report field, a
  metric, a key) goes in the last 0.x minor release, so 1.0 doesn't carry
  both: `settings.record_by_week` (beside `record_by`), `not_judged` (beside
  `judged_by_nothing`, in the report, the summary, the goals' `people` and
  MCP), preflight's `asked.by` key `on-call` (beside `on_call`), and the
  API's `since` and `until` (beside `from` and `to`, on `GET
  /api/v1/activity`) and `on` (beside `repeat_on`, in a window's and a marked
  window's bodies and in the marked file). A flag, route or chart value
  renamed stays taken under its old name through 1.x and goes in 2.0, as
  [Renamed names](docs/upgrading.md#renamed-names) says.

Until then minor releases go on at most twice a week, each with what was
merged since the last (GOVERNANCE.md); 1.0 is the release after the last
of these is done. What needs an account or people the maintainer doesn't
have (checking the clouds, the trackers, the incident tools and managed
Postgres for real, a review by people who use a screen reader, the
Homebrew tap) doesn't wait for 1.0 and doesn't hold it: each comes in a
1.x minor release as someone brings it.

## A first look

`cmd/lapilli`

`lapilli demo` (0.69) runs `lapilli verdict`'s own code over a sample
built in, a small shop's week, reading no Prometheus and sending nothing
([docs/design/demo.md](docs/design/demo.md)). `lapilli demo --serve`
(0.70) shows the same week in `lapilli serve`'s pages, by its own code,
read-only, on loopback alone, its clock pinned to the end of the sample's
week.

## Replay fidelity

`internal/rules`, `internal/sse`, `internal/replay`

A replay is only as useful as it is faithful: a rule that fired differently
from how it really did is the worst kind of wrong.

Built (0.25), measured against a real Grafana 13.3.1 and Prometheus 3.5.0
(and the latest: Grafana 13.3.2 and Prometheus 3.16.0 in 0.72, Grafana
13.4.0 and Prometheus 3.17.0 in 0.76),
and kept as test data ([docs/design/states.md](docs/design/states.md)):
Grafana's no data states and missing series, classic conditions with every
reducer, `query_offset`, a Grafana window ending before now, `--late`, and
groups placed where Prometheus places them, for rules read from its API,
and for rule files by the group of the same name the rules API lists, its
hash checked against the groups' own evaluations (0.72); a placed group
replayed from its last evaluation before the period, so a firing on at the
period's start is replayed as it fired (0.72); a threshold's
`unloadEvaluator` (hysteresis), a firing held until its value is past a
second number, judged as Grafana's hysteresis command judges it by the
alerts firing or pending before each evaluation, and a query's
`intervalFactor`, its step multiplied as Grafana's Prometheus data source
multiplies it, both read from Grafana's source and checked against a real
Grafana in `test/e2e/loki.sh` (0.76; [docs/design/states.md](docs/design/states.md),
7 and 8); and a reduce over math or a threshold of one kind's range queries
worked out on Grafana's points, each query at its own step, as the reduce over
both kinds is, not on the replay's steps (at 1s against a 10s replay, `count`
and `sum` came to a tenth of Grafana's, and `max` missed a spike between
steps), with `--grafana-points=false` for the old answer; a reduce straight
over a Prometheus range query with a `utcOffsetSec` its step doesn't divide,
on the grid the offset moves; and the math estimate for `--grafana-math-limit`
counting a range query's points at its step, both ends in, and 88 bytes a
point more where both sides are series (0.76,
[docs/design/loki.md](docs/design/loki.md); `test/e2e/loki.sh` has `PmMathSum`,
`PmMathCount` and `LkMathSum`). And the public rule sets people run, the
monitoring mixins and awesome-prometheus-alerts, pinned in `test/rulesets`:
their expressions against Prometheus's parser, their files through the rule
reader, and their alerting rules replayed over made-up series beside what
`promtool test rules` fires over the same (`test/replaydiff`, on each pull
request that changes the replay, and weekly with Prometheus's latest release), which found a `for` between two evaluations replayed otherwise than
Prometheus evaluates it ([docs/design/states.md](docs/design/states.md), 13). What stays on the replay's steps, not refused:
a step under a second and an offset Grafana fails the query on, for one kind
(a reduce in `dropNN` mode is on points too); and a rule past a bound, on one evaluation's math
(a tenth of `--max-samples`) or on a batch's answers (`--max-samples`, about
1,000 series at the default), worked out again on steps with a note beside it,
and left out of `--compare` where only one of its versions was. On points a
rule asks Prometheus or Loki about ten times the samples, which `serve`'s
backtest port counts. Still to do:

- The public rule sets' alerting rules that no series are made for: those
  that read native histograms, more than two days back, or whose values the
  generator's choices don't reach, listed by `test/replaydiff -v`. And
  Grafana's rules and LogQL's, which `promtool` doesn't run.
- Newer Grafana, Prometheus and Loki. What Grafana's expressions mean is
  written again here (`internal/sse`), not read from Grafana. Built: the
  real-server scripts in `test/e2e` take `PROMETHEUS_IMAGE`,
  `GRAFANA_IMAGE` and `LOKI_IMAGE` (and the Thanos and VictoriaMetrics
  ones), as do the chart's CronJob and the whole service on kind
  (`run.sh`, `service.sh`) for the first two, and `upstream.yml` runs them
  weekly against each one's latest image, so a change in how a server
  evaluates is found by a failing run before a user's `--check-replay`
  finds it. The measurements kept as test data are taken again at any
  version by `test/e2e/measure.sh` and the `measure` workflow (0.72), and
  kept for the pinned versions and the latest (Prometheus 3.17.0, Grafana
  13.4.0 and Loki 3.7.11, recorded by the workflow, every real-server test
  passing on both; 0.72 and 0.76). Still to do: the workflow is run by hand, a run being two hours and its recordings looked at
  before they are kept; and nothing opens the pull request that moves a
  pin, by choice so far (a workflow that could would need to write to the
  repository).
- Query errors. History can't say when a query failed, so a rule's error
  states aren't replayed: Grafana's error alerts are left out of what really
  fired, and `--check-replay` says how many; `serve` keeps no count of them.
  A Grafana rule whose condition comes to a time series, which errors at
  every evaluation, is listed as not replayed, with why (0.72).
- A query's history before the day before a period: a query that has
  returned nothing for longer is taken to have no history, not no data.
- Rules written in LogQL are built (0.28): a Loki ruler's, from its files
  or its API, and Grafana's on a Loki data source, through Grafana's data
  source proxy, measured against Loki 3.7.9 and Grafana 13.3.1 (and Loki
  3.7.11 and Grafana 13.4.0, 0.72 and 0.76)
  ([docs/design/loki.md](docs/design/loki.md)); classic conditions over
  Loki, and a Grafana rule reading Prometheus with a Loki query beside its
  condition, replayed whole (0.72), and a condition reading Prometheus and
  Loki together, and a Loki condition beside a Prometheus query, with each
  query asked of its own history, and a reduce over range queries of both
  kinds, whose points Grafana pairs by time at two steps (0.76: each query
  asked at its own step on its own grid, a batch of evaluations at a time,
  the points paired by time as Grafana pairs them, and the reduce taken over
  them), checked against a real Grafana and Loki in `test/e2e/loki.sh` and
  in those measurements. That reduce still isn't replayed when a query's
  step is under a second, with a log query or with no way to the Loki (a
  reduce in `dropNN` mode, and two Lokis in one condition, are replayed
  since: a value of none, and each query asked of its own data source, with
  `--grafana`; with one `--loki` two data sources are listed). A group's
  fraction of a second, which Prometheus asks at to the millisecond and Loki
  to the nanosecond, is replayed since 0.76: a placed group is evaluated at its place to
  the millisecond, and a placed Loki group is asked on Loki's grid with its
  ranges moved back by an offset, one point an evaluation, which also answers
  the instant queries an evaluation that a short `--check-replay` would have
  needed ([docs/design/states.md](docs/design/states.md), section 12). What is left of it: a
  Loki expression the reader can't move back is asked at its place to the
  second, as before, and a line stamped in the millisecond below the
  ruler's nanosecond is the limit. A Loki ruler's rules are
  changed as every other rule is: those read from its API through it, as
  Mimir's are, and the chart takes Loki's values, since 0.70
  ([docs/design/rulers.md](docs/design/rulers.md)), and those of its rule
  files by the git path, a new rule to either, since 0.72. Grafana's rules on
  Elasticsearch and OpenSearch are replayed by `lapilli verdict`, searched
  through Grafana, with `--grafana-searches`
  ([docs/design/grafanadatasources.md](docs/design/grafanadatasources.md));
  still to do: `lapilli serve` and backtests of them, and a sampled check of
  the replay against Grafana's own evaluation. SQL and the other data sources stay out: a
  database keeps no history of what a query returned (the design says why).
  Their rules, read with `--grafana`, are judged from Grafana's own alert
  state history instead, with no backtest
  ([docs/design/grafanajudged.md](docs/design/grafanajudged.md), 0.68),
  each change taken for the rule the history says it is of, by its uid or
  id, since 0.69.2, with the severity its labels say since 0.70; still to
  do: the rules' ids read from wherever Grafana lists them once its
  provisioning API, which its main branch marks deprecated, is gone; and
  those `--check-grafana`'s Grafana runs from files. A day past the reader's
  bounds is read again for each rule alone, and one of more firings than a
  write holds leaves out the rules with the most, so neither is a gap for
  every rule judged so.
- A reduce in `dropNN` mode that leaves a series no value is NoData for that
  series alone in Grafana, beside the others' states, and so is any result of
  none (Grafana's math keeps a nil value through its steps): carried through
  math, thresholds and the paired reduce, where it was only for the reduce
  or a threshold over it. A reduce straight over a Loki range query in
  `dropNN` mode leaves such a series no value too, and one straight over a
  Prometheus range query is asked in its mode, as PromQL that gives
  Grafana's answer ([docs/design/states.md](docs/design/states.md), 9). The
  `median` reducer is replayed as Grafana's, straight over a Prometheus range
  query as `quantile_over_time(0.5, ...)` in its mode and in Go elsewhere
  ([docs/design/states.md](docs/design/states.md), 10; built, 0.76). A
  `mean` straight over a Prometheus range query and a classic condition's
  `avg` are asked at Grafana's step, as a `count` and a `median` are, not at
  the scrape interval, which weighed each sample alike where Grafana's points
  weigh it by the seconds it was the newest; `--grafana-points=false` asks
  them as before ([docs/design/states.md](docs/design/states.md), 11).
- Metrics whose lateness varies. `--late` is one delay; a gap the live rule
  saw, filled in a minute later, isn't in history at all.
- A ruler started within an interval of a period's start: a placed group
  is replayed from its last evaluation before the period (0.72), which a
  ruler that had just started hadn't made yet. Lapilli doesn't know when a
  ruler started.
- How long before a period Grafana's alerts are worked out from: an hour, for
  `noDataState` other than `NoData`.
- The readers of PromQL checked against the histories'. Lapilli reads
  PromQL with readers of its own (the backtest port's checks, the rule
  comparison), not Prometheus's parser. `test/parsediff` fuzzes them against
  Prometheus 3.16.0's parser and MetricsQL's: what the port takes is read
  within its bounds by both, and two rules Lapilli reads as one are one AST
  to both; and the readers of LogQL against Loki 3.7.11's parser, the
  same two ways. Still to do: the same against each newer Prometheus and
  Loki.

## What really fired

`internal/verdict`, `cmd/lapilli`

`--check-replay` sets a replay beside what really fired, once, when asked.

- The same in `lapilli serve`, kept in the ledger, so a rule starting to differ
  shows on its page: built (0.21)
  ([docs/design/fidelity.md](docs/design/fidelity.md)). Still to do: the
  threshold a rule differs at, set from what real ledgers show.
- For Grafana's rules, what really fired is read from Grafana's own alert
  state history (0.50), in annotations or in Loki, where `GRAFANA_ALERTS`
  isn't written ([docs/design/grafanahistory.md](docs/design/grafanahistory.md)).
- Notifications as they were sent are built (0.20): Alertmanager's and
  Grafana's webhooks, SNS for Amazon Managed Service for Prometheus, Azure
  Monitor's action groups and Google Cloud's webhook channels, each on a path
  of its own ([docs/design/notifications.md](docs/design/notifications.md)).
  A cloud alarm's own notifications, every cloud alike (CloudWatch through
  SNS, Azure Monitor's other alerts, Google Cloud's other policies, OCI
  through Notifications), tied to the firings copied in, are taken since
  0.21 ([notifications.md](docs/design/notifications.md#a-clouds-own-alarms-notifications-v021)).
  Alertmanager's event recorder, every delivery, PagerDuty's and Slack's
  too, is taken since 0.27 ([docs/design/inputs.md](docs/design/inputs.md)),
  and its mutes, which say why a firing paged no one, since 0.67
  ([docs/design/mutes.md](docs/design/mutes.md)), counted in the digest
  and the reports since 0.68; its file and Kafka outputs, sent on by
  [recipes/events](recipes/events), since 0.70. Still to do: checking the
  SNS, Azure, Google Cloud and OCI paths against real accounts.

## What to change

`internal/source`, `internal/verdict`

A noisy rule gets a longer `for` that would quiet it, and a rule that fires
again soon after resolving a `keep_firing_for` (step 1 of
[docs/design/keepfiringfor.md](docs/design/keepfiringfor.md)); a rule that nearly caught
an incident nothing caught gets the shorter `for`, or the number short of its
threshold, that would have. With no incident written down, nothing is
noisy: a rule that fires as often says what its firings were (0.41). A
rule's number and `for` can be swept together over the period, the last 7
days kept apart to check on (`--sweep`), and one incident backtested on its
own, for a retro (`--incident`) (0.75.4,
[docs/design/backtestcases.md](docs/design/backtestcases.md)); both in
`lapilli serve` too, on a rule's page and an incident's, and over MCP
([docs/design/servequestions.md](docs/design/servequestions.md)). A Grafana
rule's number is swept as a cross: its own `for` with each number around its
own, and its own numbers with each `for`, each pair a replay of its own, or
over the whole grid when asked (`--sweep-grid`, the replays counted in the
report). A Grafana condition with more than one number has each swept around
its own, the others held, the report naming which each row moves.
- What a rule's firings were with no record is said of one bound, a
  range, and comparisons joined by `and`, `or` and `unless` (0.70), under
  PromQL arithmetic, under `!` or scaled in Grafana math, and beside a value
  under `or`: built
  ([docs/design/serve.md](docs/design/serve.md), "With no record: which
  conditions"). A comparison inside a function or an aggregation is still
  left unsaid.
- A `for` one event can't outlast is known of PromQL's counts of events
  (`increase`, `changes`, `resets`, `rate` of a counter) and of LogQL's
  `count_over_time`, `rate`, `bytes_over_time` and `bytes_rate` (0.70), and of
  Grafana's range queries and classic conditions joined by `and`, and LogQL's
  `rate` and `sum_over_time` of an unwrapped label: built. Classic conditions
  joined by `or`, and a level read from unwrapped values (`max_over_time`),
  are left unsaid.
- lapilli serve judges a firing by its day's record (0.72; `--record-by-week`
  keeps the week); lapilli verdict by the record at the firing's own time.
  They differ where an incident starts later in the firing's day, on
  the day an incident's two weeks end, and where an impact signal starts
  within a day ([docs/design/judging.md](docs/design/judging.md)); `lapilli
  verdict --record-by day` judges as serve does, and an impact signal's
  floor is by the day in both
  ([docs/design/samejudging.md](docs/design/samejudging.md)).

- Near misses by value for a Grafana math expression joining comparisons
  with `&&` or `||`, and for classic conditions, are built (0.25); so is a
  comparison under `!`, scaled, or in brackets under PromQL arithmetic. A
  comparison inside a function is still read only as a whole.
- Shifts read from where on-call schedules are kept: built (0.27)
  (`--on-call`, iCalendar feeds); monthly and yearly repeats, a feed's own
  `VTIMEZONE` and Windows zone names (0.70); `RDATE`'s dates, days and
  periods (0.71). Still to do: checking each tool's feed against a real
  account.

## Where rules and alarms come from

`internal/source`, `internal/rules`, `internal/cloud`

- Alarms kept in a cloud's own monitoring. Those written in PromQL are
  replayed (CloudWatch PromQL alarms, Google Cloud policies with a PromQL
  condition, Azure's Prometheus rule groups), and the others' history is
  judged through [recipes/firings](recipes/firings), one script a cloud;
  Datadog's monitors and New Relic's alert conditions the same way since
  0.67, from their events. Datadog's metric monitors of the plain query form,
  with `.rollup()` or `.fill()`, of arithmetic between such metrics, with
  `default_zero()` or not, and of a change too, and composites of them, are also replayed, from files by
  `lapilli verdict --datadog` and, read with `--alarms`, by `lapilli serve` too
  ([docs/design/datadog.md](docs/design/datadog.md), steps 1 and 2 in part),
  and New Relic's
  static NRQL conditions by `lapilli verdict` against New Relic's own data
  ([docs/design/newrelic.md](docs/design/newrelic.md), step 1).
  `lapilli serve` keeps that history, copied in a source at a time, past
  what the cloud keeps ([docs/design/recorded.md](docs/design/recorded.md)),
  and checks a PromQL alarm's replay against it (0.27), the history copied
  in standing in for `ALERTS`, CloudWatch's replay put together as the
  alarm as a whole. Still to do, every cloud alike (see
  [GOVERNANCE.md](GOVERNANCE.md)):
  - Datadog's monitors, the rest of step 2: pull request backtests and MCP,
    window proposals, and holding `datadog.sh` to the same list of sites.
  - Per-series history: CloudWatch keeps a contributor's moves for an alarm
    on several series (`AlarmContributorStateUpdate`), in a form its
    documentation doesn't show; OCI keeps only the alarm's.
- New Relic, after step 2's first part
  ([docs/design/newrelic.md](docs/design/newrelic.md)):
  `lapilli serve` reads and replays the conditions, the chart, `preflight`
  and the texts are built; still to do are pull request backtests, sweeps,
  near misses and `--room`, `evaluationType` and `closeCause`; then
  `NrAiSignal` as the replay's check, and sliding windows.
  Datadog's metric monitors replayed against its query API are a line of
  their own.
- Rule versions from git history are built (0.21): `--rules-history DIR`,
  written by [recipes/versions](recipes/versions) with `RENDER` for rules
  rendered from a chart, and the chart's `serve.rulesHistory`
  ([docs/design/history.md](docs/design/history.md)); the time a change was
  deployed, from Argo CD's or Flux's history, since 0.27 (`DEPLOYS`). Still
  to do: deploys in the chart's `serve.rulesHistory`, whose image has
  neither `curl` nor `jq`.

## Clouds, checked for real

`internal/cloud`, `test/e2e`

`--auth aws|azure|google` signs requests to Amazon Managed Service for
Prometheus, CloudWatch's PromQL API, Azure Monitor and Google Cloud Managed
Service for Prometheus.

- The Google path has been run against a real project.
- Thanos 0.42.5 (a sidecar and its query) and VictoriaMetrics 1.156.0,
  with vmalert 1.156.0: the CI job `e2e-compat` runs `lapilli verdict`
  and `--check-replay` against them, beside the Prometheus they read or
  are written by, and `--loaded-rules` on vmalert's rules. Mimir 3.2.4
  runs in `e2e-changes`.
- AWS and Azure are tested against SigV4 and token checks written apart from
  the SDKs, but not yet against a real workspace.
- CloudWatch PromQL alarms and Google Cloud PromQL policies are read from
  their documented shapes, and the firing recipes are tested against the
  clouds' documented answers with stand-ins for the CLIs; none of them yet
  against a real account. Two things the documentation doesn't show are
  guessed both ways: the key of the Azure CLI's skip token, and how the OCI
  CLI pages alarm history.
- Datadog's and New Relic's recipes and replays were each set beside one
  trial or free account's history, on 2026-12-22
  ([Datadog](docs/design/datadog.md#checked-on-an-account),
  [New Relic](docs/design/newrelic.md#checked-on-an-account)). No
  organisation's own monitors have been read.

A contributor with an account could run `lapilli verdict --check-replay`
there, report what differs, and keep a check that does it. It also needs
finding out which of these keep a series of what really fired: `ALERTS` is
documented for Amazon Managed Service for Prometheus, and not for the others
(vmalert writes it, and Thanos serves its Prometheus's, in `e2e-compat`).

## Pull request backtests

`internal/verdict` (`--markdown`), `recipes/backtest`, `recipes/watch`

A pull request that changes alert rules gets its backtest as a comment, on
GitHub, GitLab, Bitbucket (Cloud and Data Center), Azure DevOps, Gitea and
Gerrit alike (on Gerrit a message and a vote on a label, on Data Center
checked against a stand-in alone), and through an action on GitHub. The Markdown is checked by its structure in the tests,
and as Gitea renders it against a real Gitea in CI; GitHub's rendering was
checked by hand. A job can backtest through `lapilli serve` instead, with
no metric credential, judged by serve's record, by the ID token of GitHub
Actions, GitLab CI, Forgejo Actions or Bitbucket Pipelines, or a plain
token, which Azure Pipelines keeps; Grafana-managed and Loki rules too,
on the data sources serve's own rules read (0.63)
([docs/design/backtests.md](docs/design/backtests.md)). The rules changed
can be held to what is expected of them (`--expect`, 0.47): how often each
may fire, and the incidents it must keep catching
([docs/design/expectations.md](docs/design/expectations.md)). A job can
stop a merge: it fails when the change leaves an incident a rule caught
before it caught by no rule (`FAIL_MISSED`, `--fail-missed`) or breaks an
expectation, and sets a commit status on the pull request's head commit
(`STATUS`): commit statuses on every host (Bitbucket's build statuses,
Azure DevOps' pull request statuses), not GitHub check runs, for a branch
rule to require, pending while the job runs, so that a job that dies
never leaves a success. Through serve too since 0.70, which judges the
rules left alone by its record, compared as parsed PromQL since 0.71, and
a Grafana rule (its graph, not its text), a Loki ruler's LogQL and a
cloud's PromQL alarm as parsed since 0.72; and
in GitHub's merge queue (`merge_group`), on the merge group's head (0.71),
its report in the step's summary and a group built again taking the place
of the one waiting (0.72). A rule left alone that serve's record can't
settle, one serve doesn't run, or one its API leaves out what its file says
(a group's `query_offset`, which Prometheus's rules API doesn't report), is
replayed over the incidents that hang on it, within the lane's limit and
`--backtest-timeout`; an incident it can't settle, or the limit leaves, is
not known, said (`missed_limited`) (0.72). A recording rule a change makes
is written into the queries of the alerts that read it, on both sides, so
the backtest shows what the change would record, and an alert reading a
recording rule taken away reads nothing after it (0.75.3,
[docs/design/recordingrules.md](docs/design/recordingrules.md)). A
comparison can be cut by week (`--by-week`), to see whether a change does
the same each week (0.75.4), and swept around the rules it tunes
(`--sweep-changed`): a table of other round numbers and `for`s for each
rule whose number or `for` it moves, the rule before among the rows, also
in a pull request backtested through serve (`sweep`) and in MCP's `compare`
([docs/design/backtestcases.md](docs/design/backtestcases.md)). A backtest says how sure it is: `lapilli
serve` sets beside it how the changes it measured came out, and
`--intervals` gives a precision the range it could be in
([docs/design/howsure.md](docs/design/howsure.md)), and a pull request
backtested through serve takes both (`by_week`, `intervals`), as a
proposal's backtest keeps its weeks
([docs/design/servequestions.md](docs/design/servequestions.md)). And a
pull request can be backtested with no CI job: a watch beside serve lists
the open pull requests and runs the recipe for each new head, on GitHub,
Gitea and Forgejo, GitLab, Bitbucket Cloud and Azure DevOps (the chart's
`serve.backtest.watch`,
[docs/design/hooks.md](docs/design/hooks.md)), woken by the code host's
webhook through a doorbell of its own so that a push is seen within seconds
(`lapilli hooks`, the chart's `serve.backtest.hooks`), which also answers a
narrow chat command in Slack, Mattermost and Teams: a pull request's link
wakes its repository, a rule's name is answered with a link to serve's page.
Still to do:

- Should one entry of serve's port prove too narrow for a watch, a trust
  entry that pins several repositories (the design's step 5). GitHub's merge
  queue through the watch and the doorbell (step 4) is built (a repository's
  `QUEUES`), and awaits a real account.

- The doorbell and the chat command checked against real GitHub, GitLab,
  Gitea, Forgejo, Bitbucket, Azure DevOps, Slack, Mattermost and Teams
  accounts: each is written from its documentation and tested with
  stand-ins ([docs/limits.md](docs/limits.md)).

- A Grafana rule that reads a recording rule a change makes: its graph's
  queries are still replayed against what was recorded. A recording rule in
  LogQL, or kept in Grafana, can't be written into PromQL, and stays so.

- The recipes checked against real GitHub, GitLab, Bitbucket and Azure
  DevOps accounts: how each renders the comment, and takes the status,
  pending then final (GitLab's `running` set again over a job left
  running, which its reference doesn't say). Today each is tested against
  its API's documented answers, with a server standing in; Gitea against
  a real one. GitLab's merged results pipelines are tested (0.70), and its
  merge train pipelines (0.71), as its merge request pipelines' reference
  describes them: a merge of the source head, compared with its first
  parent; another commit is refused. GitHub's merge queue is tested
  against its event as its webhook reference writes it.

- Bitbucket Data Center and Gerrit
  ([docs/design/codehosts.md](docs/design/codehosts.md)): the recipes against
  a real Data Center server; Zuul's speculative merge taken as the change's
  commit; Bitbucket's merge queue, and a merge it may keep of a pull request;
  a `zuul` CI in serve's trust, once Zuul's tokens pin a repository.

The recipes run on other CI runners too: templates for Jenkins, CircleCI,
Buildkite, TeamCity, Google Cloud Build, AWS CodeBuild and Tekton, the
runners' own variables read where they say the pull request, and serve
taking Buildkite's and CircleCI's ID tokens
([docs/design/runners.md](docs/design/runners.md)). Still to do there:

- Identity tokens as one kind, Kubernetes', Google Cloud's and AWS's
  together, each identity kept for the backtest alone.
- Jenkins' ID tokens (the OIDC Provider plugin), once a real Jenkins shows
  a folder credential's, and TeamCity's, once JetBrains documents them.
- The recipes as a release asset, so that a job whose pipeline file a pull
  request can't change runs scripts it can't change either.
- Each runner's checkout, and Buildkite's and CircleCI's tokens, confirmed
  on real accounts, with a runner's head taken where it is.

## Incidents in

`internal/incident`, `internal/serve` (`POST /api/v1/incidents`)

Incidents come from a YAML file, from `--impact` windows, from the UI and API,
and through the [recipes](recipes/incidents) for PagerDuty, incident.io, Jira,
GitHub issues, Grafana IRM, Rootly, FireHydrant, ServiceNow, status pages
(Atlassian Statuspage, its manage and public APIs) and Compass's alerts. No
tool is built in and none is favoured.

- Signals of user impact, named, each with its own `for`, match and
  record (0.53 in verdict, 0.55 in serve, on the Settings page since
  0.58); a lead and `require:` of a signal's or a rule entry's own, and a
  person's verdict on one firing, kept apart from Lapilli's (0.63)
  ([docs/design/signals.md](docs/design/signals.md),
  [docs/design/judging.md](docs/design/judging.md)). `lapilli impact
  suggest` (0.67) says which stacks' metrics the history has, and the
  `--impact` to give ([docs/design/suggest.md](docs/design/suggest.md)).
  `lapilli serve` says a firing came after its incident ended, as verdict
  does, since 0.70. A tenant of the history's own (`--prometheus-tenant`),
  for a Mimir or a Cortex with no gateway, since 0.71.

- Recipes checked against real accounts. Today each is tested against its
  API's published schema, with a server standing in.
- Compass keeps alerts, not incidents; its recipe reads a closed alert's
  log for its close since 0.27. Compass doesn't document a close's words:
  checking them against a real account.
- The alerts an incident's tool linked to it judge it (0.67,
  [docs/design/links.md](docs/design/links.md)): the PagerDuty, incident.io
  and Rootly recipes copy them where an alert carries its `alertname` and
  labels, FireHydrant's and Jira Service Management's since 0.68, and near
  misses are looked for by the link too (0.68). Grafana IRM's APIs don't
  say which alerts an incident came from (links.md, "Grafana IRM"): its
  linked alerts are read once they do; its incidents are read by
  `QueryIncidentPreviews` since 0.71. `--linked-only` is a setting an admin
  changes on the Settings page since 0.72.

## lapilli serve

`internal/serve`, `internal/ledger`

- More languages: Spanish and Japanese are built (0.28), beside English and
  Korean, for the UI and what `--lang` posts. They were written with a
  machine's help and want a native speaker's review. Each language is one
  JSON file, `internal/serve/i18n/LANG.json`, and a test fails until every
  text has a translation: more are welcome.
- A link from a notification to its firing, where whoever got it answers
  ([docs/design/firinglinks.md](docs/design/firinglinks.md), steps 1 and
  2, an answer before the firing is recorded kept until it is). Still to
  do: a fingerprint in place of labels, if links' length is
  shown to matter; keeping the recipes checked against real accounts.
- Tasks kept in step with a tracker (0.22): a tasks token on the incidents
  port, and `recipes/trackers` for GitHub, GitLab, Jira and Linear
  ([docs/design/trackers.md](docs/design/trackers.md)); Azure Boards and
  Shortcut, and comments kept in step both ways, since 0.27
  ([docs/design/inputs.md](docs/design/inputs.md)); YouTrack and Jira Data
  Center, and comments' edits followed both ways, since 0.70. Still to do:
  deletions followed; checking the recipes against real accounts.
- Roles kept in the ledger, and a team's own editors (0.25,
  [docs/design/serveops.md](docs/design/serveops.md)): admins give an
  editor's role, of every team or of one; the flags stay the floor, and
  the UI never makes an admin or an approver. A team's editors give no
  role and write no incident, as decided: an incident judges every team's
  firings. Roles may end, and service accounts with tokens give a program
  its own way in
  ([docs/design/serviceaccounts.md](docs/design/serviceaccounts.md)).
- Quiet windows that repeat every month or by a cron expression, and a
  team's quiet windows (0.25, serveops.md).
- Declared configuration (`--config`, 0.44): teams, windows, goals,
  reports and roles in one file, kept to as it changes; routes of who is
  told what, a team as the boundary of change, the Sources page and the
  activity log (0.64).
- Goals (0.53; over a period, 0.57; made in the UI and the API beside
  those `--config` declares) and marked windows (0.53; in the UI, 0.57)
  ([docs/design/goals.md](docs/design/goals.md),
  [docs/design/marked.md](docs/design/marked.md)). Still to do: months and
  quarters as `each:`; weeks in a team's own zone;
  expressions for marked windows in the UI; deploys among their kinds;
  budgets inside a kind.
- `lapilli preflight` (0.53; what each identity may write, 0.60; the
  backtest lane, 0.62) says what serve will meet before it is deployed,
  and writes nothing ([docs/design/preflight.md](docs/design/preflight.md)).
  Each rule's expression asked once, behind `--queries` (0.72). Still to
  do: the same checks in serve, on the Settings page, once a day.
- Agents over MCP (0.13): they read what the pages show, backtest a change
  they propose, keep it as a proposal, and since 0.65 draft and test
  expectations ([docs/mcp.md](docs/mcp.md)); they never approve or apply.
- Reports people schedule themselves (0.22): daily, weekly, monthly or by a
  cron expression, for everyone or a team, to destinations named in files,
  with the sections they pick
  ([docs/design/reports.md](docs/design/reports.md)); the weekly digest set
  among them, in the UI and the API, the flags defining it until an admin
  does (0.25, serveops.md).
- What an alert says is checked (0.22): summaries, descriptions, runbook
  links, templates and severities, from every source's own fields, beside
  what the ledger measured of each rule, in `serve` and
  `lapilli verdict --check-content`
  ([docs/design/content.md](docs/design/content.md)); the range check by
  each job's own scrape interval, and Grafana's notification templates
  checked beside each rule (0.25, serveops.md); Alertmanager's templates,
  which a ruler's rules are sent with, from its configuration or Mimir's
  and Cortex's, and a range over a selector that names no job by the jobs
  its metric comes from (0.70); `--alertmanager-config` in the chart and in
  `lapilli preflight` (0.71); Grafana's rules sent to an outside
  Alertmanager, checked against its configuration (0.72).
- An accessibility review of the UI and its charts, to WCAG 2.2 AA, is
  built (0.28): axe-core over every page in a browser, and tests that hold
  each page's structure, its contrast and its charts' numbers in tables
  ([docs/design/access.md](docs/design/access.md)). Still to do: a review
  by people who use a screen reader day to day.

- The ledger in Postgres (0.34, [docs/design/postgres.md](docs/design/postgres.md)):
  `--ledger-url-file`, the same tables and statements as SQLite's, and
  `lapilli ledger copy`; and several replicas on it (0.36,
  [docs/design/replicas.md](docs/design/replicas.md)): a leader on a lease
  for what runs once, the caches told of other replicas' writes, each
  write's turn across them, notices claimed one at a time, the rate limits
  shared, and the chart's `serve.replicas`. Still to do: fewer round trips
  to the database where a page or a write still asks a row at a time
  (each request now asks one more, for the others' writes); and checking
  managed services
  (RDS, Cloud SQL, Azure Database) for real, a failover among them. The
  kind e2e of three replicas (`e2e-replicas`) is a required check (0.72):
  its rolling restart has passed on main since 0.70, and its setup's
  downloads are retried.

The performance budgets are part of the tests (`TestScale`,
`TestPagesScale`, `TestManyAtOnceScale` and the others), as counts, not
times: the statements a page or a write sends the ledger, the rows it
writes and the tables it reads, what a read allocates, and the work a
parser or router does. So a change that makes the ledger or a reader do
more fails CI on any runner, however slow; on Postgres too, by the
statements sent, in CI's job for it. The tests that keep to their own
ledger, files and stand-ins run in parallel, serve's (0.71) and the
command's (`cmd/lapilli/parallel_test.go`, 0.72).

## Packaging and trust

- **A listing on [Artifact Hub](https://artifacthub.io).** The chart is
  ready; the listing needs a repository registered there.
- Provenance as a release asset is built (0.28): the attestations'
  Sigstore bundles go with each release as `lapilli-vX.Y.Z.intoto.jsonl`,
  where OpenSSF Scorecard looks, and check offline (SECURITY.md).
- The [OpenSSF Best Practices](https://www.bestpractices.dev/projects/16891)
  badge, passing, is built (0.60); [SECURITY.md](SECURITY.md) says how.
- **A Homebrew tap.** It needs a public repository of its own
  (`homebrew-tap`), which the maintainer decides on; it waits for that.

## Changing rules

[docs/design/changes.md](docs/design/changes.md): proposals made from what
Lapilli finds, each with its backtest, approved by a person, and applied as a
pull request to where the rule is kept (by a recipe, for GitHub, GitLab,
Bitbucket, Gitea and Azure DevOps alike) or, for a rule kept nowhere else,
through the API that holds it. Built in steps, every source alike within
each:

1. Proposals, the git path and Grafana: built (0.22).
2. The managed Prometheus rulers: Mimir and Cortex, Amazon Managed Service
   for Prometheus, Azure's rule groups, through their APIs; Google Cloud's
   rule resources, Kubernetes resources, by the git path
   ([docs/design/rulers.md](docs/design/rulers.md)): built (0.23).
   Mimir's runs against a real Mimir in CI; Amazon's and Azure's against
   their documented answers only. Still to do, with an account: what an
   Amazon namespace's `data` reads as after `UPDATE_FAILED`, whether IAM
   grants `aps:PutRuleGroupsNamespace` on one namespace's ARN, whether
   Azure's `PUT` honours `If-Match` for a rule group, and what it adds to
   one it is given.
3. A cloud's own alarms: CloudWatch, Azure Monitor, Google Cloud Monitoring
   and OCI, read through each cloud's API and written there; a `for` and a
   threshold only where the alarm is PromQL and can be backtested; one
   that isn't retired as far as off; turning off and deleting waiting
   while a rule fires, on every path
   ([docs/design/alarms.md](docs/design/alarms.md)): built (0.24),
   against each cloud's documented answers only. Still to do, with an
   account: that CloudWatch answers `DescribeAlarms` and `PutMetricAlarm`
   in JSON 1.0 as its model says, which `PendingPeriod`s a PromQL alarm
   takes, whether CloudFormation's tags reach an alarm it makes, and that
   IAM allows the writes on alarm ARNs by prefix; whether Azure honours
   `If-Match` for a log search alert, and whether a PromQL metric alert's
   `scopes` is the workspace `--prometheus` queries; whether a Google or
   OCI alarm off is still evaluated; that OKE's workload identity reads
   alarms.
4. A new rule, proposed held to its expectations: built (0.65), with a
   team as the boundary of change, its approvers, where its rules are
   written and its freezes, in `--config` (0.64); to Loki's ruler and its
   rule files too (0.72). Not offered where the design says why: Azure's
   rule groups and alert rules, OCI's alarms, a new Grafana group, a new
   rule file.
5. A rendered rule: a `for` or a threshold written into the values a Helm
   chart reads, or into the patch or resource Kustomize takes it from, by
   the git path's recipes (`RENDER`)
   ([docs/design/rendered-changes.md](docs/design/rendered-changes.md)):
   built. Still to do: template text, adding a field Kustomize's files don't
   write, rules generated from SLO specs.

## Not planned

- **Changes without a person's approval.** Lapilli proposes changes to
  rules and applies one only once a person has approved it
  ([docs/design/changes.md](docs/design/changes.md)); an agent proposes,
  never applies.
- **Silencing alerts, or writing anything but alert rules and what they
  are held to.** No silences, no metrics written, nothing changed beyond
  the rules, and the expectations file, it was told it may change.
- **A Kubernetes controller.** `lapilli serve` reads files and APIs; it
  doesn't watch cluster resources, and changes nothing in a cluster: a rule
  resource is changed by a pull request.
- **Features for one cloud that the others can have but don't.**
- **A model of its own.** Lapilli measures; people and their agents
  decide. It speaks MCP so that an agent can ask it, and it sends nothing
  to one.
