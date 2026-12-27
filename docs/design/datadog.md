# Replaying Datadog's metric monitors

Status: built (step 1, and step 2 in part). Datadog's metric monitors read
as rules and replayed against Datadog's own metric history, as PromQL rules
are replayed against a Prometheus-compatible API and a cloud's PromQL
alarms against that cloud's. It adds a kind of rule, a history the replay
reads and a state machine of Datadog's, and it changes how those monitors
are judged (from what they fired to what a replay says they would fire).
Under [GOVERNANCE.md](../../GOVERNANCE.md) it is therefore designed first.
With one maintainer it may be merged before its week is out, and this note
will say so. Its questions are at the end, answered.

What it says of Datadog was read on 2026-12-14 in Datadog's public
documentation and the Terraform provider's `datadog_monitor` page
(Sources). Where the documentation says nothing, the note says so; what only
a real account can settle was marked **(account)**, and on 2026-12-22 a trial
account settled most of it: what it showed is in "Checked on an account", and
where that differs from the text before it, that section holds. What it
says of Lapilli was read in the code at `5224cec7` (0.76.0).

## Why

A team that alerts from Datadog keeps its alerts as monitors. Today
Lapilli judges those only from their history: `recipes/firings/datadog.sh`
copies the monitor events Datadog keeps (`GET /api/v2/events`), and
`datadog.jq` turns each group's run from Warn or Alert to OK into a firing
with the monitor's ID as `alarm_id`. Such a team gets stones and precision,
and nothing else that rests on a replay:

- no proposals of a longer window or another threshold, and no sweeps;
- no near misses (an incident the monitor came close to catching);
- no `--compare`, and so no pull request backtests of a monitor kept in
  Terraform or in a file of the API's JSON;
- no `--check-replay`, since nothing is replayed to set beside the history.

docs/limits.md ("Cloud alarms and other tools") and ROADMAP.md ("Where
rules and alarms come from") say so. docs/cloud-alarms.md ("Other
monitoring tools") says `--alarms` doesn't read Datadog. Datadog keeps the
metric history a monitor evaluates (15 months of it, Sources), and its
query API answers range queries. So the monitors whose evaluation is
documented can be replayed the way cloud alarms in PromQL are.

That is only worth doing if the replay fires when Datadog fired. A replay
that differs from what really fired is worse than none. This note
therefore says, for each part of a monitor's evaluation, whether step 1
reproduces it as documented, approximates it (and how the report says
so), or doesn't replay the monitor at all.

## What it reads

### Which monitors

The monitor API's `type` names the kind (Sources, "Create a monitor").
Metric, anomaly, forecast, outlier and integration monitors are all
`query alert`, and older metric monitors are `metric alert`. So `type`
alone doesn't say which can be replayed: the query decides.

| Monitor | Step 1 |
|---|---|
| `metric alert`, `query alert` whose query is of the plain form below | replayed |
| `query alert` with `anomalies()`, `outliers()`, `forecast()` | not replayed: Datadog's own models, not documented to the point of being computed again |
| `query alert` with anything step 1 refuses (next section) | not replayed, with its reason |
| `composite` of monitors that are read with it and replayed | replayed from their states ([Composites](#composites)); of any other, not replayed, with which one |
| `slo alert` | not replayed: built on an SLO's own budget |
| `service check`, `process alert`, `event alert`, `event-v2 alert`, `log alert`, `trace-analytics alert`, `rum alert`, `audit alert`, `ci-pipelines alert`, `ci-tests alert`, `error-tracking alert`, `database-monitoring alert`, `network-performance alert`, `network-path alert`, `synthetics alert`, `cost alert`, `data-quality alert`, `data-jobs alert`, `llm-observability alert` | not replayed: other products' query engines, not metric history |
| a monitor with `draft_status: draft` | not replayed: a draft doesn't notify (Sources, "Create a monitor") |

A monitor that isn't replayed is still judged from its history, as today:
the firings `datadog.sh` copies stand for it, and it is a rule with
`Unsupported` set, listed as not replayed with its reason. Every monitor
is tied to its history by monitor ID, since `datadog.jq` labels each
firing `alarm_id` with it:

- one that isn't replayed, in `lapilli serve` (step 2), as `--alarms`
  ties a cloud alarm to its copied history (`ledger.TieKey`,
  docs/cloud-alarms.md);
- one that is replayed, for `--check-replay` (below).
  `verdict.AlarmHistory` (internal/verdict/alarmcheck.go) ties by ID
  today only for rules read through `--alarms` (`r.Namespace != ""`, with
  the ID in `r.Source`). A monitor always carries its ID, from the API's
  JSON and from Terraform's state, so the tie takes `Monitor.ID` wherever
  the monitor was read from.

A monitor planned in Terraform and not yet made has no ID. It has no
history either, and is tied to nothing.

### Where monitors are read from

Three places, each giving the same `rules.Monitor`:

1. **A file of the API's JSON**, given to `--rules` as any rule file is:
   the answer of `GET /api/v1/monitor` (a JSON list of monitors), or one
   monitor as `GET /api/v1/monitor/{monitor_id}` answers. The fields read
   are `id`, `name`, `type`, `query`, `message`, `tags`, `priority`,
   `multi`, `draft_status` and `options` (below). Others, `overall_state`
   and `modified` among them, are left out, as a cloud alarm's state
   fields are (`Definition` in internal/source/alarms.go). This is step 1.
2. **Terraform's JSON**, `terraform show -json` of a plan or of state, as
   Grafana's `grafana_rule_group` is read today (internal/rules/terraform.go:
   `isTerraform`, `terraformRules`). A
   `datadog_monitor` resource gives `name`, `type`, `query`, `message`,
   `priority` (a string), `tags`, `monitor_thresholds` (a block whose
   values are strings that "must be a number"), `evaluation_delay`,
   `new_group_delay`, `new_host_delay`, `no_data_timeframe`,
   `notify_no_data`, `on_missing_data`, `require_full_window`,
   `timeout_h`, `notify_by`, `scheduling_options`, `variables` and
   `draft_status`. State also has `id`. The rule's `Address` is the
   resource's address, as for a Grafana group, and is what a monitor
   without an ID is told apart by. This is step 1.
3. **The API**, through `--alarms SOURCE=https://api.SITE`: `GET
   /api/v1/monitor` with `id_offset`, the last ID read, and `page_size=100`
   (Sources, "Get all monitors"; without paging every monitor comes in one
   answer, with no bound). By `page`, a monitor deleted while the list is read
   would move another onto a page already read. On a real account the answer
   comes in the order of the IDs, after the one given. It needs `monitors_read`. Reading this way is what lets
   `lapilli serve` keep monitors up to date and tie each to its history,
   as cloud alarms are. This is step 2.

Terraform and the API disagree on one default. `require_full_window` is
`false` by default in the API ("Monitor API options") and `true` in the
provider's documentation. A Terraform monitor whose JSON doesn't give the
value is refused rather than given either default **(account: whether
`terraform show -json` always writes it)**. A value unknown in a plan
(`after_unknown`, such as a query built from another resource) is refused
too, as for `grafana_rule_group`.

## The query, as step 1 reads it

The monitor API documents a metric monitor's query (Sources, "Create a
monitor", "Metric Alert Query"):

```
time_aggr(time_window):space_aggr:metric{tags} [by {key}] operator #
```

- `time_aggr`: `avg`, `sum`, `max`, `min`, `change`, `pct_change`
- `time_window`: `last_#m` (1 to 10080), `last_#h` (1 to 168), `last_1d`,
  `last_1w`
- `space_aggr`: `avg`, `sum`, `min`, `max`
- `tags`: one or more, comma-separated, or `*`
- `key`: a tag key; one alert for each of its values (multi alert)
- `operator`: `<`, `<=`, `>`, `>=`, `==`, `!=`
- `#`: an integer or decimal threshold

For example `avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 90`.

Step 1 parses that form and nothing else. It has a small grammar of its
own in internal/rules/datadog.go, not a general Datadog query parser:

- `time_aggr` is one of `avg`, `sum`, `min`, `max`;
- the window is `last_` and a number in the documented range, with `m`,
  `h`, `d` (1 only) or `w` (1 only), and its unit is kept, since the
  full-window rule goes by it (below);
- `space_aggr` is one of `avg`, `sum`, `min`, `max`;
- the metric name is letters, digits, `_` and `.`, at most 200 bytes;
- the scope between `{ }` is kept as text and sent back to Datadog as it
  is. Lapilli never evaluates tag filters itself (`*`, `key:value`,
  `!key:value`, wildcards, boolean filters), so it can't evaluate them
  differently. It is bounded (1,024 bytes, no `{`, `}` or control
  characters, parentheses balanced) and otherwise opaque;
- `by {k1,k2}` lists tag keys, each of letters, digits, `_`, `-`, `.` and
  `/`, 32 at most;
- the operator and threshold, and the threshold equal to
  `options.thresholds.critical`. The API refuses a monitor where they
  differ, and so does the replay, of one from a file.

Since then `.as_count()` and `.as_rate()` are read ("Counts and rates",
below), and arithmetic of such metrics and numbers, with `+`, `-`, `*`, `/`
and parentheses ("Arithmetic", below): 16 metrics and 32 levels at most, their
`by` keys among one another's, as the API has it. So is one `.rollup()` on each
metric ("Rollups", below), and `change()` or `pct_change()` of any of these
("Changes", below), and `.fill()` on a metric and `default_zero()` around one or
around arithmetic ("Fills and zeros", below), and `timeshift()`, `week_before()`
and such around any of these ("Time shifts", below). A percentile, such as
`p95:`, is a `space_aggr` too, and `percentile` a `time_aggr` of one
("Percentiles", below), as are `count:` and `count(v: v<=10):` ("Counts of a
distribution", below), and `top()` and its short names take one metric ("The top
groups", below).

Refused in step 1, each with its reason as the rule's `Unsupported`:

| In the query | Why not in step 1 |
|---|---|
| `moving_rollup(...)`, `rollup(...)` as a function, a second `.rollup()` | a window of its own over the intervals, or a rollup of a rollup; neither was tried; later |
| other functions (`abs`, `log2`, `per_second`, `diff`, `ewma_*`, ...) | each changes the series or no data in its own way; later, one at a time |
| `anomalies`, `outliers`, `forecast` | Datadog's models; not replayed |
| `threshold` with `critical_query` (dynamic), relative thresholds | in preview; a threshold computed from history daily at midnight UTC ("Configure Monitors"); later |
| `variables` (formula queries: `formula("a / b")...`, documented for a metric monitor with a relative threshold alone, and refused by the account's API), `scheduling_options.custom_schedule`, `scheduling_options.evaluation_window` (cumulative windows) | a different query engine, or evaluations on a calendar; later |

## How Datadog evaluates a metric monitor, and what step 1 does

Each part below gives what the documentation says, then what step 1 does.
**Exact** means as the documentation describes, given the points the
replay reads. **Approximated** means close, and the report says so.

### When it evaluates

Every minute for a window under 24 hours, every 10 minutes from 24 to 48
hours, and every 30 minutes for 48 hours or more ("Configure Monitors",
"Evaluation frequency"). On which second of the minute an evaluation runs
isn't documented; on an account each monitor had its own, and kept it.

Step 1 evaluates at that frequency, on whole minutes (and on whole 10 and
30 minutes) of the UNIX epoch. *Approximated*: a firing may start up to
one evaluation apart from Datadog's, and a window's edges may be off by
the same seconds. `rules.Rule.GroupEvery` returns the monitor's frequency,
so `replay.Every` and `evaluated` place its evaluations as they do a
rule's group interval.

### The window and its aggregation

At each evaluation, Datadog aggregates the points in the window with
`time_aggr` and compares the result with the thresholds ("Metric Monitor",
"Monitor aggregators"):

- `avg` is the average of the window's points;
- `max` alerts if any point crosses (for `>`);
- `min` alerts if every point crosses;
- `sum` is the sum of the points' values.

"For monitors that alert when below the threshold, the max and min
behavior is reversed." The query's literal `max(...) < N` (every point
below) gives this by itself, so step 1 computes the function as written
and compares.

Step 1 holds each group's points for the window and computes the
aggregate as a sliding window (a running sum for `avg` and `sum`, a
monotonic queue for `min` and `max`). The aggregate is *exact* for `max`,
`min` and `sum` over the points the replay reads, and *approximated* for
`avg` (next section).

### The points a window holds

This is the biggest risk to fidelity. The documentation doesn't say at
what granularity a monitor's evaluation reads its metric:

- The full-window check splits the window into buckets of 1 minute (a
  window written in minutes), 10 minutes (hours), 1 hour (days) or 4 hours
  (months). Those buckets are for deciding whether the window is full,
  not for the value ("Metric Monitor", "Data window").
- The arithmetic guide says that with a one-minute window "the numerator
  and denominator represent time buckets on the order of a few seconds".
- The Agent collects "every 15-20 seconds" ("Querying").
- The API's default rollup by timeframe goes from 1 second (a minute) to
  a day (a year). An explicit interval is allowed up to 1,500 points a
  series, "one point per minute over a day" ("Rollup").

So step 1 doesn't try to read the points Datadog's evaluator reads. It
reads the metric at an interval where `max`, `min` and `sum` come out the
same, and says that `avg` is approximated:

- It rolls the inner query up by the monitor's own `time_aggr`: a
  `max(...)` monitor by `max`, `min(...)` by `min`, `sum(...)` by `sum` and
  `avg(...)` by `avg`. The rollup is of the query as a whole, over its
  points every 10 seconds: `rollup(avg:m{*} by {k}.rollup(avg, 10),
  'max', 60)` ("Checked on an account" says why). Over a
  window made of whole
  intervals, the max of the intervals' maxima is the max of the points,
  and the same holds for min and sum. For `avg`, the mean of the
  intervals' means weighs an interval of three points like one of four,
  so it is *approximated*.
- `I` is 60 seconds for a window under 24 hours. That is the evaluation
  frequency, so the window's edges fall on the intervals'. It is 10
  minutes for 24 hours or more, a divisor of both 10 and 30 minutes. An
  `evaluation_delay` that isn't a whole number of `I` makes `I` the
  greatest common divisor of the two. A delay that isn't a whole number of
  10 seconds is first rounded down to one, and the rule is marked
  approximated: below 10 seconds Datadog fills in between its points, and a
  `sum` came to twice the metric's.
  `--datadog-step` (10s, 20s, 30s or 60s) sets a finer `I` for those
  who want to compare. The request count grows with it.
- Groups that hold several sources (a service's metric `by {service}`
  across hosts) depend on whether Datadog space-aggregates before or after
  it aggregates in time. For a monitor's evaluation that isn't documented;
  on an account it was space first. A group of one source (a host's metric
  `by {host}`) doesn't depend on it.

Each replayed monitor carries a new `rules.UnseenPoints` ("points") in
`Rule.Unseen`, beside `UnseenLate`, which a cloud's rule already carries.
The report's "replayed in part" says: "a Datadog monitor, replayed on its
metric at the interval the replay asks, with the window's aggregate over
those intervals; Datadog doesn't document the points its own evaluation
reads." `--check-replay` against `datadog.sh`'s history is how a team
learns how far that goes for its own monitors (below).

### `require_full_window`

When true, the window is "full" if its first bucket has a point and no
more than three buckets have none, with the bucket sizes above. If it
isn't full, "the evaluation is canceled and the monitor state is
unchanged" ("Metric Monitor", "Data window"). The default is false in the
API.

Step 1 does exactly that. The bucket goes by how long the window is, however it is
written: on 2026-12-28 an account counted `last_60m` as it did `last_1h`, in buckets of
10 minutes, and 61 to 105 minutes too, and 20 to 59 minutes in buckets of a minute, from
the window's start and with three empty at most: that is which of up to 146 groups that
fell silent once had a full window, for each of 18 monitors. Windows of a day or more
written in minutes or hours weren't tried; they are taken to go by hours as `last_1d`
does. The documentation's example has 12 buckets for `2h`.
`I` divides every bucket size, so a bucket is empty exactly when none of
its intervals has a point. *Exact* over the points read.

### `evaluation_delay`

With a delay of 900 seconds, a `last_5m` window evaluated at 7:00 reads
6:40 to 6:45 ("Configure Monitors", "Evaluation delay"). The maximum is
86,400 seconds. Step 1 shifts each window back by the delay. *Exact*.

### `new_group_delay` and `new_host_delay`

`new_group_delay` delays evaluating a new group, "which has not been seen
in the last 24 hours", by N seconds. It applies to multi alert only
("Configure Monitors", "New group delay"). The documentation gives 60 as
its default, but a monitor made through the API without one has none: on an
account it alerted on a new group at its next evaluation.
`new_host_delay` is deprecated, defaults to 300, and is "time ... to allow
a host to boot" ("Monitor API options").

Step 1 reads a day before the period, as it must anyway for the first
windows. A group whose first point comes after 24 hours without one isn't
evaluated until the delay has passed. That is *exact* for
`new_group_delay`, if "seen" means "had a point". For `new_host_delay`, a
host's start isn't in the metric history, so step 1 applies it as a group
delay to groups keyed by `host`. That is *approximated*, and the report
says so. The API answers `new_host_delay: 300` for monitors that never set
it.

### Thresholds and recovery

`critical` is required. `warning`, `critical_recovery` and
`warning_recovery` are optional. Without a recovery threshold, a monitor
recovers once the condition no longer holds. With one, it recovers only
once the recovery condition holds: `>` recovers at `<=` the recovery
threshold, `>=` at `<`, `<` at `>=` and `<=` at `>` ("Recovery
thresholds").

Step 1 keeps a state per group (OK, Warn, Alert, No Data):

- OK → Alert when the critical condition holds, else OK → Warn when the
  warning condition holds;
- Warn → Alert when the critical condition holds;
- Warn → OK when the warning recovery condition holds (the warning
  condition no longer holding, without a warning recovery);
- Alert → OK or Warn when the critical recovery condition holds (the
  critical condition no longer holding, without a critical recovery):
  Warn if the warning condition still holds.

These are *exact* as documented, with one exception. Coming down from
Alert past the critical recovery, into a value between the warning
threshold and the warning recovery threshold, isn't documented. Step 1
holds the group in Warn until the warning recovery condition holds, as an
account did. The firing doesn't change either way unless
the group would reach OK.

### No data

For an evaluation that returns no points, a metric monitor without a
custom schedule has `notify_no_data` and `no_data_timeframe`. The
timeframe defaults to twice the window ("Create a monitor"). The no-data
choices are "Evaluate as zero / Show last known status", "Show NO DATA",
"Show NO DATA and notify" and "Show OK". "Count queries default to
Evaluate as zero, other query types default to Show last known status"
("Configure Monitors", "No data"). `on_missing_data` is said there to
apply to a metric monitor only with `scheduling_options.custom_schedule`,
which step 1 refuses, but it did on an account without one ("Counts and
rates").

An evaluation with no point is replayed by the monitor's `on_missing_data`:

| `on_missing_data` | a group's state |
|---|---|
| none given, or `default` for any query but a count's | kept |
| none given, with `default_zero()` in the query ("Fills and zeros", below) | OK, as `resolve` |
| `default` for `.as_count()`, `.as_rate()` or a metric whose type is `count` | that of a value of 0 |
| `resolve` | OK, which ends a firing |
| `show_no_data`, `show_and_notify_no_data` | No Data |

With `notify_no_data`, a group with no points for `no_data_timeframe` goes to
No Data. No Data doesn't end a firing: `datadog.jq` passes over its events, so
the history reads a run from Alert through No Data to OK as one firing, and so
does the replay. An account sent "No Data" as an `error` event, and another
`error` for a group in Alert again when its data came back.

A group that went to No Data from Alert keeps no memory of it: at its next
points, a value between the critical threshold and the critical recovery
takes it to OK (or Warn, past the warning threshold), not back to Alert, so
the firing ends there. What Datadog's evaluation does isn't documented
**(account)**.

### Simple alert and multi alert

A query with `by {...}` is multi alert, one group for each set of the
keys' values. Without it, it is simple alert, one group. "`N/A` groups are
not included in monitors, so tag keys must have a value" ("Metric
Monitor"). Step 1 asks the query with its `by`, takes each answer series
as a group, and leaves out a series that doesn't give every key a value (the API answers one as `key:N/A`). A monitor
whose `multi` field disagrees with its query is refused.

### Renotify

`renotify_interval` sends the notification again while a group stays in
the chosen states ("Notifications", "Renotify"). It isn't a firing.
`datadog.jq` counts a second `error` or `warn` event within a run as
nothing, and the replay ignores renotify. *Exact*.

### How an alert closes

- **Recovery**, as above. *Exact*.
- **Auto resolve** (`timeout_h`, 0 to 24): only once data stops, "from a
  triggered state". A monitor that auto-resolved and doesn't meet the
  recovery condition at its next evaluation triggers again ("Configure
  Monitors", "Auto resolve"). Step 1 sends a group with no points for
  `timeout_h` to OK, and evaluates it afresh at its next point. *Exact* as
  documented.
- **Group retention**: a group without data is dropped after 24 hours, or
  sooner with dynamic retention for monitors of many groups, by a rule
  that isn't documented ("Configure Monitors", "Group retention time").
  Whether dropping a group writes an `ok` event isn't documented: an account
  wrote one of a monitor with `notify_by: ["*"]`, 24 hours and 11 minutes after
  the data stopped, and none of its others. The
  replay ends a firing only at OK, as `datadog.jq` does, so one whose
  group was dropped has no end in either. Dynamic retention isn't
  replayed. *Approximated* for monitors whose groups come and go
  **(account)**. A group that isn't firing and has had no point for 24
  hours is let go of, as it is new again at its next point anyway. A firing
  one is held firing, until it reports again or the period ends, as the
  history leaves a run with no `ok` open: after 24 hours of silence it is
  kept as where its firing began and how far it is held, not a sample an
  evaluation. The report marks the monitor: Datadog drops the group at 24
  hours or sooner.
- **Resolved by a person** (the Resolve button): the group goes to OK,
  and if it still alerts it alerts again at the next evaluation ("Monitor
  Status Page (Legacy)"). This is a person's act, so the replay doesn't
  have it. The history then shows two firings where the replay has one,
  and `--check-replay` counts the difference.
- **A monitor edited**: whether its groups keep their state across an edit
  isn't documented. As for every rule, Lapilli replays the edited monitor
  as a new version started afresh (`replay.Run`'s stints).
- **Downtimes and mutes** aren't replayed, as silences aren't
  ([mutes.md](mutes.md)). A monitor under a downtime writes no events, so
  the replay has firings its history doesn't.

## Asking the history

### Which endpoint

| | `GET /api/v1/query` | `POST /api/v2/query/timeseries` |
|---|---|---|
| Asks | `from`, `to` in seconds, `query` in the URL | `from` (inclusive), `to` (exclusive) in ms, `interval` in ms, `queries`, `formulas` in a JSON body |
| Answers | series, each with `interval` (ms between points), `pointlist`, `scope`, `tag_set` | `series` (`group_tags`, `query_index`, `unit`), `times`, `values` |
| Datadog says | "Datadog recommends using the v2 ... endpoint" | `interval` "may be overridden by a larger interval if the query would result in too many points" |
| Needs | `timeseries_query` | `timeseries_query` |

Step 1 uses v2. It is the one Datadog recommends, it takes the interval
as a field, and the query goes in a body, never in a URL, which proxies
log. One query a request, `data_source: "metrics"`, no formula: the
monitor's own query without its window and threshold, with the rollup
above. For example
`rollup(avg:system.cpu.user{env:prod} by {host}.rollup(avg, 10), 'avg',
60)` with `interval: 60000`.

The answer's interval isn't stated in v2, so step 1 checks `times`. Each
step between them must be the interval asked. An answer that comes back
coarser is asked again for half the range, as `prom.Client` does with an
answer too large. At the floor (one hour), the rule fails as
`rules.HistoryUnread`: "Datadog answered at 5m where 1m was asked".
Neither the v2 page nor the rollup page says whether old data keeps its
full resolution, so this check also covers that **(account)**. A null in
`values` is an interval with no point, not zero.

### Retention, and the 1,500 points

Metrics are kept 15 months ("Data Retention Periods"). A period whose
first window (with the day read before it) starts earlier than 15 months
ago is refused, saying so, rather than read as no data, which would send
every group to No Data or its last state. A request is at most 1,440
intervals (a day at 60 seconds, ten days at 10 minutes), under the 1,500
points "Rollup" names, or 8,640 at 10 seconds, a day, for a group that
reports seldom and for arithmetic. An account answered 43,200; the spacing check above catches
one that doesn't.

### Requests and memory, against the rate limit

The rate limit page today gives no numbers, only the headers
`X-RateLimit-Limit`, `-Period`, `-Remaining`, `-Reset` and `-Name` ("Rate
Limits"). The same page in 2021 said: "The rate limit for the Query a
Timeseries API call is 1600 per hour per organization. This can be
extended on demand." (Sources, the archived page). 1,600 an hour is the
only documented figure, so it is the figure used here.

A monitor costs, for its query, one request a day for a window under 24
hours at 60 seconds, and one per ten days for a window of 24 hours or
more. A run adds one day before its period (two weeks for `last_1w`),
once, two requests of how often its groups report, and one metric metadata
request per distinct metric. A `percentile()` costs three requests and one for
each of its thresholds in place of its query ("Percentiles", below). A metric with groups that report seldom
("Metrics that report seldom") costs about three times as many. Requests that
are the same query over the same day are asked once and shared
(internal/replay/shared.go's `request` key: the query, range and step).
Monitors that differ only in their thresholds, which is common, share
theirs. With `--datadog-step 30s` a monitor costs two requests a day
instead of one.

| Monitors (under 24h windows) | Days | Requests | At 600/hour | At 1,600/hour |
|---|---|---|---|---|
| 50 | 28 | 1,550 | 2.6 h | 58 min |
| 200 | 28 | 6,200 | 10.3 h | 3.9 h |
| 200 | 7 | 2,000 | 3.3 h | 1.3 h |
| 1,000 | 7 | 10,000 | 16.7 h | 6.3 h |

`lapilli serve`'s hourly runs ask, of each replayed monitor, its query over
the hours replayed and two counts of points (none of these with `.as_count()` or
`.as_rate()`), the query in two requests, as the day before is read too: 96 a day, and each
metric's type once a day. The list is a page of 100 monitors every
`--alarms-every` (144 a day at 10 minutes). Monitors of one query share.

| Monitors (under 24h windows) | Requests a day | An hour |
|---|---|---|
| 50 | about 5,000 | 208 |
| 200 | about 19,700 | 820 |
| 1,000 | about 98,400 | 4,100 |

That is slow for a first run over many monitors and many days. Step 1
keeps it inside the limit and says how long it will take:

- `--datadog-max-rate N`, requests an hour. Without it the pace is half the
  limit Datadog's answers say, so dashboards' and other tools' API use keeps
  the rest, and 600 an hour until one says it. A rate given goes
  through `prom.Limiter` and its `Pace`, as `--max-rate` does for a
  Prometheus; without one the client spaces its own requests.
- Any answer that gives `X-RateLimit-Remaining` and `X-RateLimit-Reset`
  slows the pace to what remains, and a 429 waits for `Retry-After` or
  `X-RateLimit-Reset`, up to `prom.Limiter`'s cap. An account's
  answers gave 300 requests every 10 seconds.
- Before asking, `lapilli verdict` writes on stderr how many requests
  and, given `--datadog-max-rate`, how long the run will take.
- `lapilli serve` (step 2) asks only the days not yet replayed:
  1 request per monitor per day (1,000 monitors is about 42 an hour).

v2 takes several queries in one request. Whether each counts toward the
1,500 points, and whether such a request counts once against the limit,
isn't documented. Batching monitors into one request waits for an account
**(account)**.

Memory: a group's day at 60 seconds is 1,440 samples. At the 64 bytes a
sample `--max-samples` counts, that is 92 KB. A monitor of 1,000 hosts
holds 92 MB while its day is replayed. `--max-samples` (10 million by
default) bounds what one rule's read may hold, as for a Prometheus rule,
and past it the rule isn't replayed, as one whose query failed. A
window of 24 hours or more holds its window too. At 10 minutes, `last_1w`
is 1,008 samples a group. The state per group is a few words.

### Bounds on what Datadog answers

The answer is read as it comes, with internal/prom/answer.go's bounds:
256 MiB once decompressed, 50,000 series and 5 million samples an answer,
and series' labels to 128 MiB. Past them it is an answer too large, and a
shorter range is asked. Group tags become labels held as serve holds a
firing's: 32 at most, a name of 128 bytes, a value of 256, 4 KB in all,
none with a character that doesn't show. A series beyond those, or a
value that isn't a number or null, fails the read. Nothing in it is
guessed.

So do two series of one answer whose tags come to the same labels (they
differ in a bare tag, or in a key given two values, neither of which is a
label): which one is the monitor's group can't be told, and their points
together are neither's. No Datadog account was seen to answer so.

## Onto Lapilli's model

### A rule

A monitor becomes a `rules.Rule` with a new field, `Monitor *Monitor`: the
parsed query (time aggregation, window and its unit, space aggregation,
metric, scope, `by` keys, operator), the four thresholds, the options
step 1 reads, the ID, the priority and the type. `Cloud` is `"datadog"`.
`Expr` stays empty.

Lapilli branches on whether `r.Graph` is nil in 104 places, most of them
taking a rule without one for PromQL. With `Expr` empty, none of them can
read Datadog's grammar as PromQL. They pass a monitor over as a rule with
no expression, and each place a monitor needs is a case of its own
(Steps). The Grafana `Graph`
isn't reused: its states (internal/replay/states.go's `grafanaStates`)
are Grafana's, with Pending, `for` and keep-firing, and a monitor has
none of those.

- **Name**: the monitor's `name`, its template variables left as written,
  as `datadog.jq` takes `templated_name`, cut as `rulename` cuts it.
  `Group` is empty. Datadog lets two monitors share a name. Those are
  named with their ID beside it (`name [monitor 123]`), with the name
  kept in `Alert`, as internal/source names rules of one name read from
  several places. Their history is tied by ID, so it follows.
- **Identity**: by ID. `replay.identity` (which a rule's versions are
  tied by) and the pairing `--compare` does by Key use `"datadog\x00" +
  ID`, or `Address` for a monitor planned in Terraform and not yet made.
  `Digest` is a hash of everything the replay reads (query, thresholds,
  options read), so `Key` changes when any of it changes and `--compare`
  sees an edited monitor as changed. `Parsed` (internal/rules/parsed.go)
  and `parsedKind` get a case for it, whose kind is `datadog`, never
  equal to a PromQL rule's.
- **Labels**: `severity` is `P1` to `P5` from `priority`, as `datadog.jq`
  writes it, and none without a priority. Each `key:value` monitor tag
  becomes a label. The firing's labels are the group's tags first, then the
  monitor's where the group's don't say, as `datadog.jq` orders them. `fire`
  today copies a rule's labels over its series' (`firing.FromSeries`), so
  for a monitor it passes them under. `alarm_id` isn't a rule label: the
  replay is the monitor's own, and `AlarmHistory` takes `alarm_id` off the
  history.
- **What it says**: `message` is `Says.Description`, as a cloud alarm's
  one description is (`rules.OneDescription`), with no template engine
  named (`Says.Template` ""). Content checks (internal/content) then read
  it and its links as text and don't render them. Datadog's `{{...}}`
  variables aren't Go templates.

### Severity

The priority is the monitor's, not the state's. A firing is from Warn or
Alert until OK, as `datadog.jq` counts it, so a replay and its history
agree. Whether a firing reached Alert or only Warn isn't kept in step 1;
see Questions.

### `for`, and the window

A monitor has no `for`, and no pending state. The window is the closest
knob, but only for two shapes, where it is exactly "held all through the
window":

- `min(last_N) > T` (or `>=`): every point in the window above `T`;
- `max(last_N) < T` (or `<=`): every point below.

For those, a longer window means what a longer `for` means, at the
replay's points. For `max(...) > T` a longer window holds the alert
longer after the value drops, as `keep_firing_for` does, and starts no
later. For `avg` and `sum` a longer window changes the value compared,
which is another rule rather than a wait.

Step 1 offers no window proposals. `replay.WithFor` returns none for a
monitor, and the report's line where a rule's `for` proposals go says:
"a Datadog monitor has no for; its window is the closest setting (step 2,
for min above and max below)". Step 2 offers "window" proposals for those
two shapes only, from the same state machine, which takes a window as a
parameter from step 1 on.

### Thresholds: sweeps and near misses

`rules.Rule.Bounds` (internal/rules/bound.go) gets a case for a monitor.
Its one bound is the threshold a firing starts at: `warning` when it has
one, `critical` otherwise, with the query's operator. `BoundsDecide` is
true. `Compares` names it "warning" or "critical". `WithBound` sets it and
moves its recovery threshold by the same amount, keeping the gap a person
set. It moves `critical` and the query's number together, and changes
`Digest`, so a new number is another rule, as `WithBound` does for a
Grafana rule. `ValueOf` gives the monitor with the threshold at the
bound's `Furthest`, and `replay.Values` gets, through `condition` with
`values` true, the window's aggregate per group at each evaluation. Near
misses (`rules.NearBy`, 20%) and sweeps (`Bound.Sweep`) then work as they
do for a PromQL comparison. Changing `critical` alone, when a `warning`
exists, changes no firing, so it isn't swept.

### `--compare` and pull request backtests

With monitors in Terraform's JSON or in files of the API's JSON,
`lapilli verdict --compare` works as for any rule file. Rules alike on
both sides (by `Key`) are replayed once. A monitor whose `Digest` changed
is replayed on both sides.

Pull request backtests are step 2. The backtest recipe takes Terraform's
JSON as rules, but cuts it to its `grafana_rule_group` resources first
(`rule_groups_only` in recipes/backtest/lib.sh), so it has to keep
`datadog_monitor` too. The action needs the `--datadog` flags as inputs,
which join the 1.x compatibility promise (`cmd/lapilli/testdata/names/`).
A monitor kept only in Datadog has no pull request, and its backtests are
serve's questions (step 2).

### `--check-replay`

`--check-replay --check-firings FILE` with the firings `datadog.sh`
writes. `verdict.AlarmHistory` ties each by `alarm_id` to the monitor of
that ID (`Monitor.ID`), and `verdict.ReplayedAlarm` takes a rule with a
`Monitor` as replayed
(`r.Cloud != "" && (r.Expr != "" || r.Monitor != nil) && r.Unsupported == ""`).
`verdict.CheckReplay` then sets the replay beside the history, group by
group, as it does a cloud's PromQL alarm. The history is per group, not of
the monitor as a whole, so monitors aren't in `WholeAlarms`. `NoHistory`
applies: without `--check-firings`, a replayed monitor isn't checked.
This check is how a team learns what the approximations above cost on its
own monitors. It is the measurement step 1 rests on.

## Changing monitors (a later step)

A person approving a new threshold could, as for a cloud's alarms
([alarms.md](alarms.md)), have Lapilli write it through `PUT
/api/v1/monitor/{monitor_id}` ("Edit a monitor", needing `monitors_write`)
for a monitor kept nowhere else, touching only the thresholds and never
deleting. This note proposes **no writes yet**, for these reasons:

- **Fidelity first.** A proposal is only as good as the replay it rests
  on, and step 1's has been set beside one trial account's monitors alone.
  Writes should wait until `--check-replay` has been run on an
  organisation's own.
- **Who else keeps it isn't visible.** The provider's page documents no
  tag or field it leaves on a monitor. So, as for AWS and Azure in
  alarms.md, only `--changes-in` and a `--changes-managed` tag the
  operator names could keep Terraform's monitors out.
- **The window is query text.** Changing it means rewriting `query`, and
  `query`'s number must agree with `critical`. A threshold write would
  have to change both in one request and read them back.
- **Retiring isn't open.** Turning a monitor off in Datadog is muting it,
  which is silencing, and ROADMAP "Not planned" rules that out. Deleting
  is never done.

When it is opened, it is a step of its own: thresholds only (and their
recoveries with them), on monitors `--changes-in datadog:ID` or a name
prefix names, through the edit endpoint with only `query` and
`options.thresholds` sent. That is **(account)**: whether a partial
`options` keeps the fields it omits isn't documented. It is read back and
compared, after a person approved it, as every other write.

## Security

What Lapilli does grows by this: it reads Datadog's metrics and monitors
with keys an operator gives it. It is held so:

- **Keys only from files.** `--datadog-api-key-file` and
  `--datadog-app-key-file` (sent as `DD-API-KEY` and
  `DD-APPLICATION-KEY`), or `--datadog-token-file`, a personal or service
  access token sent as `Authorization: Bearer`. Access tokens "do not need
  an API key" ("API and Application Keys"), and the v2 page's examples
  send them so. Each file is one line of `[A-Za-z0-9._~+/=-]`, at most
  512 bytes, as `datadog.sh` reads them. A key is never in argv, a log,
  an error or the report. Its file is read again for each request, so a
  rotated key is picked up, as `--prometheus-token-file`'s is
  (`source.Prometheus`). The keys are sent only to the `--datadog` host,
  and no redirect is followed (as `Alarms.Call`).
- **The least the keys need**: `timeseries_query` for history,
  `metrics_read` for a metric's type, and in step 2 `monitors_read` for
  `--alarms`. A scoped application key with only those is what the docs
  say to make. Nothing writes.
- **The site is an allowlist.** `--datadog` is `https://api.` and one of the
  sites Datadog lists today ("Getting Started with Datadog Sites"):
  `datadoghq.com`, `us3.datadoghq.com`, `us5.datadoghq.com`, `datadoghq.eu`,
  `ap1.datadoghq.com`, `ap2.datadoghq.com`, `uk1.datadoghq.com`,
  `ddog-gov.com`, `us2.ddog-gov.com`, UK1 and US2-FED included. It takes no
  path, port, user, query or fragment. Another host is refused with the
  list. A new site is a one-line change and a release. Tests replace the
  transport, as internal/alarmtest's stand-ins do; no flag takes another
  host or plain HTTP. (`datadog.sh` takes any site of the right shape, and
  `DATADOG_API` for a loopback test. Holding the recipe to the same list is
  a question below.)
- **What Datadog answers is untrusted.** The answer bounds above. A
  monitor's query is parsed by step 1's grammar and nothing else, and its
  metric and scope go back only inside a JSON body, never into a URL, a
  shell or a log line. A monitor's name, tags and message are held to
  serve's bounds on rules and labels, and written only escaped. A list of
  monitors is at most 16 MiB a page, 1,000 pages (step 2) and 100,000
  monitors, and a query at most 4 KiB.
- **Preflight** (internal/preflight/allow.go, docs/design/preflight.md)
  adds, for `--datadog`:
  - `POST https://api.SITE/api/v2/query/timeseries`, with a body check:
    `data.type` `timeseries_request`, one query of `data_source`
    `metrics`, no formula, `from` before `to` within the period and its
    lead day;
  - `GET https://api.SITE/api/v1/metrics/{metric_name}`, the name of
    step 1's metric characters;
  - in step 2, for an `--alarms` of Datadog, `GET
    https://api.SITE/api/v1/monitor` with `id_offset` and `page_size=100`
    only.

  `allowCredentials` lets `DD-API-KEY`, `DD-APPLICATION-KEY` or
  `Authorization` go to that host only.

## What stays out

- Monitors of every type but metric, the query forms step 1 refuses, and
  Datadog's anomaly, outlier and forecast models (above). They are judged
  from their history.
- Downtimes, mutes and renotification: what a monitor sent, not when it
  fired ([mutes.md](mutes.md), [routing.md](routing.md)).
- Writing anything to Datadog (above), and anything ROADMAP's "Not
  planned" rules out. Nothing here is for one vendor that the others
  couldn't have. It is the same replay and verdict, reading a vendor's
  own rules and history as Lapilli reads four clouds'. Datadog's part is
  a reader and a client, tested against a stand-in, as GOVERNANCE.md
  asks of a particular tool's integration.

## Alternatives

- **Translating a monitor to PromQL** and replaying it against a
  Prometheus: the history isn't in a Prometheus, and a translation would
  be a second thing to be wrong.
- **`GET /api/v1/query`**: it says the interval it answered at, which v2
  doesn't. But Datadog recommends v2, and v1 puts the query in a URL.
  Step 1 checks v2's spacing instead.
- **An exact `avg`** from `.rollup(sum, I)` and `.rollup(count, I)`
  asked together. That is exact for a group of one source. For several
  sources it is exact only if Datadog aggregates in time before space.
  It needs two queries a request, whose cost isn't documented. It is left
  until `--check-replay` shows `avg`'s approximation matters.
- **Asking at Datadog's API default rollup**: it changes with the range
  asked (2 seconds for five minutes, 5 minutes for a day), so a replay
  would read the same monitor differently by how its days were cut.

## Tests

No Datadog runs locally, so step 1 is tested against a stand-in written
from the documentation, as internal/alarmtest's are, and the tests say
so.

- **The grammar**: a table of every accepted form and every refused one
  with its reason. The documentation's examples are included. A fuzz test
  of the query parser joins the weekly fuzzing.
- **Monitor documents**: the API's list and single monitor, a draft, a
  `query alert` with `anomalies()`, thresholds that disagree with the
  query, `multi` that disagrees with `by`. Terraform's plan and state with
  `datadog_monitor` in a module, string thresholds, an unknown query, and
  `require_full_window` absent.
- **The state machine**, one test for each documented example:
  - the aggregators guide's ten minutes at 3:10 for `avg`, `max` (both
    thresholds), `min` and `sum`;
  - the four full-window cases of a `2h` window;
  - the 900-second delay at 7:00 reading 6:40 to 6:45;
  - the recovery table's four operators;
  - auto resolve and its trigger again;
  - `new_group_delay` on a group unseen for 24 hours and on one seen 23
    hours before;
  - No Data under `notify_no_data` and `no_data_timeframe`, and Warn ↔
    Alert inside one firing.
- **The history**: the stand-in answers v2 at the interval asked, and
  coarser when told to. Hostile answers too: too large, gzipped bombs,
  nulls, strings for numbers, 33 tags, `times` out of order. The test
  checks each is refused or asked again, with the heap weighed as
  internal/prom's hostile tests weigh it.
- **Keys and site**: a key file with two lines, a space or 513 bytes; a
  site off the list, with a path, a port or `http`. None of these is sent,
  and none of the errors holds the key.
- **The tie**: the replay's firings and `datadog.jq`'s, run on the same
  stand-in monitor, have the same rule name and labels, and
  `AlarmHistory` ties them by `alarm_id`
  (internal/firing/vendor_recipes_test.go's Datadog case extended).
- **The cost**: a stand-in counts requests for 50 monitors over 28 days.
  It must equal the table's formula, and shared queries must be asked
  once.
- **Goldens** made with `TZ=UTC` pass with `TZ=Asia/Seoul`. No test
  bounds wall-clock time.

## As built (step 1)

Where the code differs from the above, or adds to it:

- Monitors are read only with `--datadog`: without it a file of them holds no
  rules and Terraform's `datadog_monitor` resources are passed over, so a run
  without the flag is as it was.
- `require_full_window` with a window in weeks is refused: Datadog documents
  no bucket size for weeks.
- Besides `UnseenPoints`, a monitor is marked for `new_host_delay` and for an
  evaluation delay rounded to the points.
  These texts are in the report, so they have Korean, Japanese and Spanish
  translations.
- The aggregators guide's example counts both 3:00 and 3:10, eleven points; a
  replay's window holds the ten intervals before the evaluation. The guide's
  four states come out the same. Which Datadog's evaluation does is for a real
  account.
- A group's tags named `alarm_id` are dropped, as `datadog.jq` drops them.
- The request count said before a run is the replays'. The steps after them
  (near misses, `--room`) ask Datadog again, past it.
- `--room` looks at a monitor's threshold only, never a longer `for`.
- `--check-content` doesn't go with `--datadog`.
- `--max-samples` counts a monitor's groups, each by its labels' size, beside
  their points and the evaluations they fire at.
- A rate limit reset past the five minutes a request waits gives the request
  up, and the rule isn't replayed.
- Datadog's requests are counted as an API of their own (`datadog`), not as
  Prometheus's. `--yield-on-429` is serve's, which takes no `--datadog`.
- Unrecorded firings of a monitor are told of its threshold and window, never
  of a "for".

## As built (step 2, so far)

Built: `--alarms` of kind `datadog` in `serve`, `verdict` and `preflight`,
ties by ID, the chart's values, preflight's allowlist and estimate, and the
page strings in en, ko, ja and es. Not built: pull request backtests (the
recipe and the action's inputs), MCP, window proposals and `datadog.sh`'s
site list. No schema change.

Where the code differs from "Step 2" below, or adds to it:

- A document kept holds only what `monitorRule` reads
  (`rules.MonitorDefinition`); the rest never leaves the client.
- A version kept is read as monitors by its document's namespace, with no
  flag to say so.
- One Datadog source at most, at `--datadog`'s site. `serve` reads no
  monitors among `--rules` files.
- A metric's type is kept a day and an error not at all, as serve's one
  client lives as long as it does.
- Sweeps of the threshold, near misses and the room of a catch are there.
  Every change to a monitor is refused, and no page offers one.
- `--yield-on-429` applies to Datadog's requests, but `/metrics`'
  `lapilli_serve_history_*` don't list them.

## Steps

### Step 1: `lapilli verdict` replays metric monitors from files

The smallest part useful on its own: a team with its monitors in
Terraform, or a file of the API's JSON, gets a replay, precision, sweeps,
near misses, `--compare` on the command line and `--check-replay`. It
doesn't need serve. It
is a few thousand lines with tests (about 1,500 of code and 2,000 of
tests).

1. **internal/rules/datadog.go** (new): `Monitor`, the grammar
   (`parseMonitorQuery`), the API's monitor documents (`isMonitors`, a case
   in `parseDocRec`) and `monitorRule`, which sets `Name`, `Cloud`,
   `Monitor`, `Labels`, `Says`, `Digest` and `Unsupported`.
2. **internal/rules/terraform.go**: `terraformRules` turns a
   `datadog_monitor` into the API's monitor document, setting `Address`.
3. **internal/rules**: `Rule.Monitor`, and cases for a monitor in
   `parsedKind`, `Parsed`, `GroupEvery` (the evaluation frequency),
   `Unseen` (`UnseenPoints`), `Bounds`, `BoundsDecide`, `Compares`,
   `ValueOf` and `WithBound`.
4. **internal/datadog** (new): `Site` (the allowlist), the key files, a
   `Client` whose `QueryRange` implements `replay.History` over v2 (one
   query a request, a day of 1,440 intervals, the spacing check,
   `prom.Series` from `group_tags`), `MetricType`, and
   `prom.Limiter`/`Pace` with the rate headers. Its requests go through
   `egress.Wrap`.
5. **internal/replay/monitor.go** (new): the state machine and the
   window's aggregates, used by `condition` for a rule with a `Monitor` (a
   branch beside Grafana's). It returns the Warn-or-Alert series at the
   evaluation times, which `fire` makes firings of, with `for` and
   keep-firing at 0 and the labels passed under. `historyFor` sends a
   monitor to the Datadog history (`WithDatadog`, as `WithLogs`).
   `WithFor` returns none, and `identity` ties versions by ID. `Held` and
   `Values` follow.
6. **internal/verdict**: `ReplayedAlarm` and `AlarmHistory` as above. The
   report's "replayed in part" text for `UnseenPoints` goes in render.go,
   beside `UnseenLate`'s. The line where a monitor's `for` proposals would
   go says why there are none.
7. **cmd/lapilli**: `--datadog URL`, `--datadog-api-key-file`,
   `--datadog-app-key-file`, `--datadog-token-file`, `--datadog-max-rate`
   (600) and `--datadog-step` (none: by the window), in verdict's help and
   docs/commands.md. They only apply when given. Nothing changes for anyone
   not using them.
8. **Docs**: docs/cloud-alarms.md's "Other monitoring tools" becomes
   "Datadog's metric monitors", with what is exact and what is
   approximated. Also docs/limits.md, ROADMAP.md ("Where rules and alarms
   come from"; "Clouds, checked for real" says it is checked against
   documentation only), CHANGELOG's [Unreleased], recipes/firings/README.md,
   and this note's Status.

No schema change and no UI string: step 1 is the CLI's.

### Step 2: serve, preflight and the action

`--alarms SOURCE=https://api.SITE` of kind `datadog` (`AlarmsKind`,
`Alarms.Docs`, one document per monitor, `--alarms-every`); serve's ties
by ID for monitors it doesn't replay (`ledger.TieKey`); the chart's
values; preflight's allowlist; pull request backtests (the backtest
recipe's `rule_groups_only` and `TerraformRulesOnly`, which serve keeps a
plan through, keeping of a `datadog_monitor` only what is read of it (step 1
keeps none: serve replays no monitor, and a monitor's values hold its
message), and the action's
inputs); window proposals for
`min` above and `max` below; MCP. New UI strings get en, ko, ja and es
entries. A schema change, if the ledger needs one, takes the next number.

A run reads about a day before what it replays, which isn't enough to know that
a group silent, or short of its recovery threshold, for longer is still
firing: only OK ends a firing. So a run starts from the firings the ledger has
on at its first evaluation (`replay.WithFiring`), each given to the group whose
labels come to the firing's.

### Step 3: more of the query

`.as_count()`, `.as_rate()`, count metrics and `notify_by` are done ("Counts
and rates", below), arithmetic ("Arithmetic", below), `.rollup()`
("Rollups", below), `change` and `pct_change` ("Changes", below), and `fill` and
`default_zero` ("Fills and zeros", below), composites of replayed monitors
("Composites", below), time shifts ("Time shifts", below), percentiles
("Percentiles", below), `top` ("The top groups", below), and `count:` and
`count(v: v<=10):` of a distribution ("Counts of a distribution", below). Formulas
(`variables`) aren't: a metric monitor's
are documented with a relative threshold alone, the trial account's API refused
the documentation's own example, and a ratio made in Datadog's editor is stored
as the plain form in its examples. Each comes with what `--check-replay` on a real account
showed.

### Step 4: writes, if the maintainer opens them

As "Changing monitors" above.

## Questions for the maintainer

All answered on 2026-12-14: every proposed answer was accepted as written.

1. **A firing is Warn or Alert until OK**, as `datadog.jq` counts it, so
   a replay and its history agree. The swept threshold is the one a firing
   starts at (`warning` when set). *Decided: yes.* Counting Alert only
   would need the same option in the recipe (`error` events only) and the
   replay. It is a later option, off by default.
2. **The interval**: 60 seconds under a 24-hour window and 10 minutes at
   or over it, with the rollup's aggregator matching the monitor's, and
   `--datadog-step` for finer. *Decided: yes.* Finer costs requests
   without being any more documented.
3. **Released checked against documentation only?** *Decided: yes.* Say
   so in docs/limits.md and ROADMAP's "Clouds, checked for real", as the
   Datadog recipe is today. Before step 2 goes into serve, run
   `--check-replay` on a real account and write in this note what it
   found.
4. **Count metrics**: step 1 asks each metric's type
   (`GET /api/v1/metrics/{metric_name}`, `metrics_read`) and refuses
   `count`, because an empty window's meaning isn't settled for them.
   *Decided: yes.* The other choice, trusting `.as_count()` alone, would
   replay a count metric queried without it as a gauge, which may end its
   alerts where Datadog doesn't.
5. **`new_host_delay`** applied as a group delay to `host` groups, marked
   approximated, rather than refusing every monitor that carries the
   deprecated default. *Decided: approximate.*
6. **Window proposals** only for `min` above and `max` below, and only in
   step 2. *Decided: yes.*
7. **Writes**: none until the replay is checked on a real account. Then
   thresholds only, through `--changes-in`, never the window, never mute,
   never delete. *Decided: yes.*
8. **The site list**: the nine Datadog lists today, UK1 and US2-FED
   included. Hold `datadog.sh` to the same list in step 2 (it takes any
   site of the right shape now). *Decided: yes*, keeping `DATADOG_API`
   for a loopback test as now. Step 1 leaves the recipe as it is.
9. **`--datadog-max-rate` 600 an hour** by default, under half the only
   documented figure (1,600, from 2021). *Decided: yes*, with the run's
   request count and time said before it starts. Since 2026-12-22 the
   default is half of what the answers' own headers say: an account's was
   300 every 10 seconds, 180 times the documented figure's half.

## Checked on an account

On 2026-12-22 a trial account (US1) was given 100 minutes of custom metrics
on a schedule, most every 10 seconds, and 27 monitors to evaluate them:
`avg`, `max`, `min` and `sum`, a warning, both recovery thresholds, "below",
No Data, `require_full_window`, `evaluation_delay`, `timeout_h`,
`new_group_delay`, groups by host, groups of two sources, a downtime, count
metrics, `notify_by`, and sources that report slowly or stop.
`recipes/firings/datadog.sh` copied what fired, and `lapilli verdict
--check-replay` set the replay beside it: of the 21 monitors it
replays, 16 fired alike, one fired in neither, and four differed, for two
reasons, both below: 9 firings under a downtime were only in the replay, and
6 on metrics new to Datadog started two and a half to four minutes later in
the history. The other 96 firings agreed. The six
monitors not replayed were two on a count, one with `notify_by: ["*"]` and
three on a metric that reports every 4 minutes, which are replayed since and
agree (next section).

It took these changes:

- **A group's sources are brought together first**, every 10 seconds, and
  then the window is aggregated. The replay had each source's own maximum
  first, and fired where two sources peaked in turn.
- **What Datadog fills in**: see "Metrics that report seldom", below.
- **`N/A` groups**, of points without the tag, are left out, as the
  documentation says. The API answers them as `key:N/A`, which the replay
  took for a group.
- **No new group delay when the monitor sets none** (above).
- **A No Data event isn't a firing**: its status is `error`, as an alert's,
  and `datadog.sh` took it for one. It is told by
  `monitor.transition.destination_state`.
- **A monitor of no priority** has `monitor.priority` 0, and so no severity.
- **The pace** is half the limit the answers' headers say.

What else it showed:

- Each monitor is evaluated every minute at a second of its own.
- With both recovery thresholds, a group coming down from Alert goes to Warn
  until the warning recovery holds, as the replay had it.
- **A monitor under a downtime writes no events**, so what it fired then is
  only in the replay.
- **A metric the account has never seen** alerted late, its first alert 215
  to 256 seconds after its first point. A new group of a metric already
  there didn't. The replay fires at once, so a metric's first minutes
  differ.
- `new_host_delay: 300` held a new host back 300 seconds, as the replay
  does.
What it didn't: dynamic retention, groups of several keys, windows of a day or
more, how long old data keeps its resolution, and any monitor on an
integration's or an agent's own metrics.

### Metrics that report seldom

On 2026-12-23 the same account was given gauges that report every 2 to 9
minutes, alone and beside one that reports every 10 seconds, with monitors at
many thresholds, whose events say the value as each was crossed. The replay
fired as they did: 83 of 83, and 25 of the values are a test
(`TestMonitorSlowAsRecorded`).

What Datadog does:

- **A group has a value wherever any group of the query has a point**: on the
  straight line from its own last point to its next, or its last value where
  there is no next, for 300 seconds after its own point and no longer.
  Before its first point it has none. So what a group comes to depends on
  the groups beside it: a source that sent 0, 0 and 90 averaged 30 alone, and
  less beside others.
- **An evaluation reads the same**, points outside its window among those the
  line is drawn to: a `max(last_1m)` with none of the group's points in its
  window recovered at 25, on the line from 90 down to 0. A full window counts
  what is filled in.
- **It knows about a minute past its own time**: events are written some 75
  seconds after the time they give, and a point 49 seconds after an
  evaluation's time was known to it, one 109 seconds after wasn't. Where the
  next point isn't known, the last value is held.
- An interval over 10 seconds is filled in at every 10 seconds in it, whether
  or not any group has a point then. A 0 before a 100 came as 12.5 at 60
  seconds, and the `sum` of a source alone, 90 every 4 minutes, as 484.
- `.fill(null)` answers a group's own points alone, but then its sources
  aren't filled in either before they are brought together.
- An answer's times leave out an interval in which no group has a point, so
  a metric that reports every 4 minutes looks like an answer at 4 minutes.
  With `default_zero` every interval is answered, and the two are told
  apart.
- One answer held 43,200 intervals; a request here asks 10,000 at most.

What the replay does with it:

- An answer whose times are further apart than was asked is checked once with
  `default_zero`, for that range and the later ones: refused when the interval
  itself is coarser, as before, and read when the metric is only slow.
- How often the groups report, each and together, is asked first, two
  requests for up to a month: in how many of 5 minutes' 10 second intervals
  there was a point (of an hour's, for a window of a day or more).
- Where the groups together have a point every 10 seconds, an interval holds
  what an evaluation reads, but for a group that reports less often than once
  a minute, whose next point isn't known yet. Where they don't, it doesn't
  for a group with a point in half of the 10 second intervals or fewer, nor,
  for a `sum`, for one with any missing. While that is so of a group, and
  where it paused (5 minutes with half the points of those beside, or none),
  it is read at 10 seconds, from 10 minutes before to 10 after, with what is
  filled in and without: two requests a day from the first such stretch of any
  group to the last, more where the answer would hold more than half of
  `--max-samples`. Each
  evaluation then reads what was known a minute after it. A window of days
  over many such groups holds more points than it did, and meets
  `--max-samples` sooner.
- Each 5 minutes is judged by itself and those beside it, so a firing comes out
  the same whatever period is replayed. Judged by how many slow hours a whole
  period had, as at first, a group back after a 12 minute pause recovered at
  14:14 in a replay of two hours and at 14:10 in one of a day; the account said
  14:13. A pause of a minute or two may go unseen, and where groups are read at
  both, an `avg` weighs a minute as the six intervals it is of.
- For a window of a day or more, read every 10 minutes, only a group with no
  point in a quarter of those is asked again, but for a `sum`: the window's
  edges are little of it.

### Counts and rates

On 2026-12-23 the account was given counts and a rate, steady, in bursts, as
single events and stopping, with 21 monitors, among them five of groups by
two keys under `notify_by` (`TestMonitorNotifyByAsRecorded`).

- **`.as_count()` and `.as_rate()` have nothing filled in**: a group has its own
  points alone, and what is added up is those in the window. So neither has
  to be asked how often a group reports. The API takes `.as_count()` with `sum`
  alone.
- **A count asked with neither is filled in as a gauge is**, for 300 seconds.
  Two monitors of one count, with and without `.as_count()`, recovered five
  minutes apart.
- **A window with no point keeps the last state, for counts too**, unless
  `on_missing_data` says otherwise. The documentation has a count's come to
  zero: a monitor made through the API without the option doesn't.
- **`on_missing_data` works without a custom schedule**, on 25 more monitors
  whose groups stopped for four minutes: `resolve` ended a firing at the first
  evaluation with no point, `default` had a count's window be 0 (which starts a
  firing of `<` and ends one of `>`) and left a gauge as it was, and with the
  two of No Data it went on until data came back. Not asked: a metric whose type
  is `rate` with neither `.as_count()` nor `.as_rate()`, replayed as a gauge.
- **A full window** (`require_full_window`) is one of counts however few they
  are: one event in five minutes was enough. One of `.as_rate()` isn't: with one
  point left of two its firing went on, by the rule a gauge's follows.
- `.as_count()` of a gauge adds up its points, and of a rate its values times
  its interval.
- **`notify_by`**: groups alike in its keys fire as one, from the first to fire
  to the last to recover, and an event names those keys' tags alone, or with
  `["*"]` none. The API refuses a list of all the query's keys.

Each monitor is evaluated at a second of the minute of its own, which nothing
says beforehand; its events do. With the data moved so that a replay's
evaluations fall on it, every firing of the 34 monitors compared is the
account's to the minute (`TestMonitorCountsAsRecorded`,
`TestMonitorMissingAsRecorded`). `lapilli verdict` evaluates on whole minutes,
and so did worse where data starts or stops on one, as the experiment's did: a
window that holds a part of the last minute, and is below a threshold for it,
isn't seen. Of 41 firings of counts below 5 over one minute, 17 were,
and 3 were the replay's alone. Of 63 of
the first experiment, most over five minutes, 62 were.

What the replay takes from it: a query's `.as_count()` or `.as_rate()` is asked
with `.fill(null)`, with no counts of points before it; the firings of groups
alike under `notify_by` are one's; and near misses and room take, of such
groups, the value nearest to firing at each evaluation. An `avg` of
`.as_rate()` is asked at 10 seconds, or the interval of its window where that is
longer ("The interval of a window", below), whatever `--datadog-step`, as minutes with fewer points would weigh as much as others: more points against
`--max-samples`. A firing the runs before
found on is gone on with by whichever of its groups hasn't recovered: one
silent for longer than a run reads isn't known.

### Arithmetic

On 2026-12-24 the account was given counts and gauges whose groups each lose
one side of an arithmetic for a while, both, or never have it, and 145 monitors
on them, of ratios, differences, sums and shares (`100 - a / b * 100`), whose
events say the value as each threshold was crossed. With the data moved to each
monitor's second, a replay's firings are the account's to the minute in 144
(`TestMonitorArithmeticAsRecorded`); the other was evaluated a second after a
point it didn't have yet.
`lapilli verdict`, on whole minutes and through the API, had the firings of 634
of the 664 groups within a minute of the account's: 10 of the others alerted
again after No Data, which is one firing in a replay, and the rest had a window
that held a part of the minute their data changed in.

What Datadog does:

- **With `.as_count()` on any of the metrics, each metric's window is
  aggregated by itself, and the arithmetic is of what they come to**, whatever
  the others are: the sum of errors over the sum of requests, not the mean of
  each moment's ratio. "as_count() in Monitor Evaluations" says so of `sum`. An
  `avg`, `max` or `min` of a ratio of counts, where the API takes one, is that of
  each metric's window too, and not of the ratio.
- **Otherwise it is worked out every 10 seconds, and the window's aggregator is
  over that.** A gauge, or a count asked with neither, is filled in at every time
  any of the metrics has a point, for 300 seconds after its own last.
- **Counts and rates that are missing are 0, when the arithmetic is of nothing
  else.** A service that never had an error has an error rate of 0, and one
  whose errors stop comes down to it. Before its first point a group isn't
  there. Once every metric with its every key has stopped, it has no data where
  there is `.as_count()`, and otherwise stays at 0 while other groups report,
  which `resolve` doesn't end; the replay has it so until the group is dropped,
  at 24 hours.
- **With a gauge among them, a group that lacks any of them has no data**: no
  evaluation, or `on_missing_data`. Zeros aren't filled in then, for the counts
  either.
- **But a metric no group has a value of in the window is 0 for every group**, a
  gauge too: `a - b` where no `b` reports is `a`.
- **`x / 0` neither starts a firing nor ends one**, with `resolve` too. **`0 / 0`
  is no data**, which `resolve` ends a firing at. With `default` every metric is
  0, and what comes of that is evaluated: a sum's 0, while a ratio's `0 / 0`
  leaves a firing as it was.
- **The API** refuses metrics grouped by keys that aren't among one another's,
  and takes `sum:e{*} by {node} / sum:h{*}`, each node's share of the whole.

What the replay does with it: it asks each metric by itself, once however often
it is written, and works out the rest. That is at every 10 seconds whatever
`--datadog-step` says, but for a `sum`, `max` or `min` of `.as_count()` with
nothing filled in, and a metric that is filled in has its own points asked as a
second request: up to two requests a metric for each day of the period and the
day before it, and more where a day of its groups would hold more than half of
`--max-samples`. So it can say what a request of the arithmetic as a whole
couldn't: which side is missing.

Not asked: `default` with a gauge among counts, replayed as leaving a firing as it
was; and numbers past what the account's API was tried with, such as `%` and
`**`, which are refused.

### Rollups

On 2026-12-24 the account was given metrics that rise by one every 10 seconds,
each group a minute behind the one before, and 202 monitors on them with
`.rollup()`, so that a threshold was crossed at each minute by another group,
whose event says the value it was crossed at. Of 1,028 such values, of monitors
of one metric, 1,012 are what the first six rules below make of the points sent;
the other 16 are what the rules for `.as_rate()` and for filling in add.

What Datadog does:

- **The intervals are on the clock**, as its documentation says: one of 300
  seconds begins at :00, :05 and so on, whatever the window.
- **The window is of whole minutes.** Its end, after `evaluation_delay`, is
  brought down to the minute, and an evaluation reads the intervals that begin
  in it. A second either way made values of the two experiments come out wrong.
- **One that isn't over is read as it is so far**, of the points up to some 55
  seconds after the evaluation. So the sum of a `.rollup(sum, 300)` over the
  last 5 minutes falls at each new interval, and a monitor that fires below a
  threshold may fire at that. `evaluation_delay` moves the window, but doesn't
  leave out a point known by then.
- **The window's aggregator is over the intervals**, each of them one value: an
  `avg` of `.rollup(avg, 60)` isn't weighed by how many points a minute had.
- **An interval longer than the window** has a value in as many evaluations as
  the window is long, and then none until the next begins: no evaluation, or
  `on_missing_data`.
- **Each source is rolled up by itself**, and the space aggregator is over what
  they come to: of two sources with peaks at different times, `max` is the mean
  of the two maxima.
- **A gauge is filled in by the interval**, where another group has one, up to
  300 seconds after its own last began. A count or rate isn't, and an interval
  with none of its points isn't there: with `resolve` a firing ends then.
- **`.as_count()` and `.rollup()` are the same either way round.** With
  `.as_rate()`, a `sum` is divided by as much of the interval as has passed, and
  an `avg` by all of it, so `.as_rate().rollup(avg, 60)` is a sixth of the rate
  where points come every 10 seconds.
- **`.rollup(avg)` picks its interval by the window**: that of "The interval of a
  window" (below), and 10 seconds at least. `.rollup(60)` is `avg`.
- **`require_full_window` waits** until the first interval that begins in the
  window is there, or one in the window's first bucket; one as long as the window
  is always enough.

What the replay does with it: it asks each metric with its `.rollup()` as it is
written, each interval once, a filled-in one's own points as a second request,
and, where an interval may not be over, its points every 10 seconds as a third,
with a fourth for a gauge whose sources have to be filled in beside one another
(an `avg`, `max` or `min` under another space aggregator). `timeout_h`,
`no_data_timeframe` and `new_group_delay` go by the points in the intervals, not
by when those began.
A metric without one beside it in arithmetic is of the same window. What it says
is checked against the two experiments (`TestMonitorRollupAsRecorded`), and
against working every evaluation out again (`TestMonitorRollupEvaluated`).
`lapilli verdict`, through the API, had the firings of 829 of the 862 groups
within a minute of the account's: 17 of the others are of windows of a day or a
week, evaluated at other minutes, and 16 of an interval that isn't over.

Where it may differ:

- An account evaluates at some second of the minute, and the replay takes the
  points of the half minute: of an interval that isn't over, a firing may start
  or end a minute apart, and a value close to the threshold may cross it at one
  and not the other.
- Of an interval that isn't over, a group's sources are brought together every
  10 seconds, before it is rolled up. A `max` or `min` of several isn't quite the
  account's until it is over; nor is a `sum` or `count` under a space aggregator
  other than `sum`, or a count's `avg`, where the sources report at different
  times or in different numbers.
- `.as_rate()` with `max`, `min` or `count` on an interval that isn't over is
  divided by all of it, as `avg` is; that wasn't tried.

Refused, each with why: an interval that isn't a whole number of 10 seconds,
whose window came out otherwise; and `daily`, `weekly` and other calendar forms.

### Changes

On 2026-12-24 the account had 345 monitors with `change()` or `pct_change()`, on
gauges, counts and rates whose groups rise, begin, stop, pause, are 0 or
negative, or were there an hour before alone. Most of an hour of history was
sent first, so that there was something to compare with.

What Datadog does:

- **`last_5m` and `5m_ago` are the same**: the window is compared with itself so
  long before, and both are the window an evaluation of the metric reads.
- **`change` is what it is less what it was, and `pct_change` that over what it
  was, times 100**, with its sign: from -200 to -190 is -5%.
- **With `.as_count()` each window is aggregated by itself and the two are
  compared; otherwise they are compared every 10 seconds, and the window's
  aggregator is over that** ("Arithmetic", above, the same way). So the `max` of
  a `change` is the largest rise, not the rise of the maximum, and the `avg` of a
  `pct_change` the mean of each moment's.
- **Arithmetic and `.rollup()` are inside it**: they are worked out for each time,
  then compared.
- **A count or a rate that wasn't there before is 0 then, and one that isn't
  there now is 0 now**: a new group's `change` is all of it, one that stopped has
  minus what it was, and one that was there before alone is evaluated too. With
  neither it has no data. What it was counts as data: `timeout_h` didn't end the
  firing of a group with nothing of its own for over an hour while it was there
  before.
- **A gauge needs both.** A new group has no value until it is as old as the
  comparison, and one that stopped has none, though it was there before.
- **But where no group at all was there before, a gauge's was 0**: a metric's
  first groups change by all they are. That ends once any group has a point up to
  a minute after the earlier window.
- **A `pct_change` from 0 is a division by zero**, and neither starts a firing nor
  ends one; from 0 to 0 it is no data.
- **Where a comparison isn't a whole number of a `.rollup()`'s intervals, no
  interval of now has one of then to be compared with**, as they begin at other
  times. So a gauge never has a value, but for a metric whose every group is new:
  `change(avg(last_5m),1m_ago):….rollup(avg, 300)` is taken by the API and never
  alerts. A count or a rate is 0 where it has none: the `max` of its `change` is
  what it is, the `min` minus what it was, the `avg` about 0, and a `pct_change`
  is -100. A replay has it so.

What the replay does with it: it reads each metric a second time, as it was, and
evaluates the two as arithmetic. Of the monitors, 238 are replayed to the minute
from what was sent (`TestMonitorChangeAsRecorded`), with the points moved to each
one's second. Left out are those that did nothing, those of the whole without
groups, an interval of 5 minutes that wasn't over, one whose value was its
threshold, one evaluated two seconds after a point it didn't have yet, those that alerted
where the history sent begins, and two of a count with `.rollup(sum, 300)` and
`7m_ago`, which for a minute in five had nothing of before: why isn't known, and a
replay doesn't. `TestMonitorArithmeticEvaluated` works
every evaluation out again.
`lapilli verdict`, through the API, had the firings of 2,031 of 2,219 groups
within a minute of the account's. The others are for the most part values that
step or jump within the minute, which an account reads at its own second, and
alerts where the history sent begins.

Not tried: a comparison of a day or more, taken as 24 hours and as 7 days
whatever the clocks do; and `no_data_timeframe` and `new_group_delay`, which take
what a group was as data too.

Refused: `1mo_ago`, as how long a month is wasn't tried; more than 31 days; and
`change(percentile(...))` ("Percentiles", below).

### Fills and zeros

On 2026-12-24 the account had 557 monitors with `.fill()` or `default_zero()`, or
neither beside them, on gauges, counts and rates whose groups report every 10
seconds or every few minutes, begin, pause, or had stopped from 3 to 48 minutes
before.

What Datadog does with `.fill(how, seconds)`:

- **It says how a group is filled in where others have a point and it has none,
  which a gauge or a plain count is anyway**: with none it is as `.fill(linear,
  300)`. `last` holds the last value, `null` fills nothing in, and `zero` is 0,
  each for so many seconds after the group's own point, 300 where it isn't said.
- **A rate or a count with `.as_count()` is filled in only where it says so.**
- **`.fill(zero)` on an `avg:` fills nothing in**, whatever the metric's type. On a
  `sum:`, `min:` or `max:` it is 0.
- It is after the metric, on either side of `.as_rate()`, `.as_count()` and
  `.rollup()`, whose intervals it then fills in. Of two, the last is taken.
- A group's own sources are filled in the same way before they are brought
  together, which is Datadog's to do in its answer.

And with `default_zero()`:

- **It has a value at every interval, 0 where what is in it has none**: after the
  five minutes a gauge is filled in for, at once for a rate, before a group's
  first point, and where it divides by zero.
- **The interval goes by the window** ("The interval of a window", below): a second to
  4 minutes, 2 from 5 to 12, 5 to 24, 10 to 49, and longer from 50 on. So the `sum` of a gauge at 50 over
  5 minutes is 7,500, not 1,500, and `default_zero(avg:….fill(null))` of points
  every 10 seconds averages a fifth of them. Where all of it is of rates it is 10
  seconds at least, and where all has a `.rollup()` that one's; beside a metric with
  neither, a rate or a `.rollup()` has a value at its own times alone.
- **A group is there while it has a value, filled in or not, from five minutes
  before its window**, and then is gone: a gauge with `avg(last_5m)` is 0 from 10
  minutes after its last point and has no data at 15. A metric that never reported
  has no group, so it doesn't alert.
- **When a group is gone its firing ends**, where the monitor says nothing of
  missing data, unlike any other monitor's. With `show_no_data` it is No Data, and
  with `default` it stays as it was.
- **`X + default_zero(Y)` is there only for the groups both have**, if X is a gauge,
  and `default_zero(X) + default_zero(Y)` for those either has.
- **With `.as_count()` it changes nothing**: each window is aggregated by itself,
  and one with no point in it is no data, not 0.
- `require_full_window` holds from a group's first point, as there is a value all
  through.

What the replay does with it: the metric is asked as it is written, with its
`.fill()`, and `default_zero()` is worked out here, at Datadog's interval. Of the
monitors, 459 are replayed to the minute from what was sent
(`TestMonitorFillAsRecorded`), and the values their events gave were the replay's,
within what 10 seconds of points come to.
Left out are those that did nothing, those of the whole without groups, those of a
group of two sources, windows of 6 hours and more, `.as_rate()` of a gauge, those
of groups gone before the monitor was made, a few whose value was about their
threshold, and four that alerted on a new group in the minute before its first
point, which a replay does at the next. `TestMonitorZerosEvaluated` works every
evaluation out again. `lapilli verdict`, through the API, had the firings of 2,468
of 2,640 groups within a minute of the account's. The others are for the most
part values that cross their threshold within the minute, windows of a day, whose
alerts weren't seen, and groups gone before the monitor was made.

Refused, each with why: a limit of over 600 seconds, the most documented;
`fill(…, last)` as a function, which the API refuses too; `default_zero()` of a
metric with `.as_count()` beside one without; one whose value goes by an interval
that isn't known, as that of two different `.rollup()`s; and one of a
`.rollup()` in a `change()` that isn't a whole number of its intervals back, which
wasn't tried.

Not tried, and what a replay does: with `notify_no_data` and no `on_missing_data`
a firing goes on when its group is gone, as without `default_zero()`; zeros count
as data for `timeout_h`; and in `X + default_zero(Y)` a full window is one X fills.

### Time shifts

On 2026-12-24 the account had 434 monitors with `timeshift()`, `hour_before()`,
`day_before()` or `week_before()`: those of "Changes", above, written as `Q -
timeshift(Q)` and `Q / timeshift(Q)`, and what a `change()` can't say. Its query
API was asked for the same metrics shifted and as they were.

What Datadog does:

- **`timeshift(Q, -300)` is Q as it was 300 seconds before**, `hour_before()` an
  hour and `day_before()` 24 hours, and so is a `calendar_shift()` of `"-1d"` in
  UTC, Seoul and New York on days whose clocks don't change: the same values at
  times so much later. `week_before()` and a `calendar_shift()` of `"-1w"` are 7 days
  and `month_before()` is 28, as documented (below). Shifts in one another add up.
- **`Q - timeshift(Q)` is `change()`, and `Q / timeshift(Q)` the ratio
  `pct_change()` is of**, in all of "Changes": a count that wasn't there is 0, a
  gauge needs both but where no group at all was there before, and a shift that
  isn't a whole number of a `.rollup()`'s intervals leaves a gauge nothing.
- **With a shift around all of it, a group is there when it was**: one that began
  at 3:00 is new at 8:00 to `timeshift(Q, -300)`, for `new_group_delay` and
  `no_data_timeframe` too, and one that has stopped goes on for 5 minutes.
- **`default_zero()` is the same inside a shift and around it**, and has a group at
  0 up to a minute before its first shifted point, as that is known by then: a
  monitor that alerts below a number does so for a moment on a group that begins.
- The API takes a shift of any number of seconds, forward too, and refuses
  `.rollup()`, `.fill()` and `.as_count()` after one, which go inside.

What the replay does with it: each metric in a shift is read as it was, and
evaluated as what a `change()` compares with is. Of the monitors, 299 are
replayed to the minute from what was sent (`TestMonitorTimeshiftAsRecorded`).
Left out are those that did nothing, those of the whole without groups, those with
an hour's ramps, whose value came to the threshold or stepped within the minute, of
a group gone before the monitor was made, or that alerted on a group of a
`default_zero()` that isn't shifted in the minute before its first point ("Fills
and zeros", above), and the refused. `TestMonitorArithmeticEvaluated` and
`TestMonitorZerosEvaluated` work every evaluation out again. `lapilli verdict`,
through the API, had the firings of 4,035 of 4,277 groups within a minute of the
account's. The others are for the most part values that step or cross their
threshold within the minute, alerts where the history sent begins, and groups that
went to No Data, which ends no firing here ("No data", above). With
`new_group_delay` the account alerted at the second evaluation after the delay, a
minute after the replay.

On 2026-12-26 it had 117 more on `week_before()`, `month_before()`, `calendar_shift()`
of `"-1w"` and `"-7d"`, and `timeshift()` as long, of a metric and a count given values
of 7 and 28 days before by Datadog's historical metrics ingestion. All 735 values its
plain ones alerted and recovered with are those of just so long before, and none of
the forms was refused in a replay. `lapilli verdict` had the firings of 599 of 646
groups within a minute of the account's, the others mostly of values that cross their
threshold within it, and 52 of 53 of the monitors evaluated near a whole ten seconds
are replayed to the minute (`TestMonitorWeekBeforeAsRecorded`; the other's value was at
its threshold).

Not tried: a `calendar_shift()` over a change of
clocks, which a replay reads as 24 hours a day. In a time zone that has one, it
may be an hour off for as many days after it as the shift is long.

Refused, each with why: a shift forward; one that isn't a whole number of 10
seconds, the finest a replay reads; more than 31 days in all, a `change()`'s
among them; a `calendar_shift()` of months; and a `default_zero()` of a
`.rollup()` shifted by other than a whole number of its intervals, which wasn't
tried.

### Percentiles

On 2026-12-25 the account had 274 monitors on a distribution whose percentiles
were enabled, of three nodes with ten low values in most ten seconds and a hundred
high ones in one of six, and others that begin, stop, pause or report every two
minutes. The values rose all along, so a percentile of the window's values, one of
its ten seconds' and one of its minutes' came to far apart numbers.

What Datadog does:

- **`percentile(last_5m):p95:…` is of all the values in the window**, not of the
  percentiles of its parts, whatever `.rollup()` it has.
- **`avg(last_5m):p95:…` is the average of the ten seconds' percentiles**, and
  `sum`, `min` and `max` are of them likewise: with these values an average of 115
  where `percentile()` had 594. With `.rollup(avg, 60)` they are of the minutes'.
- **Nothing is filled in for a distribution**, whatever it is asked for, and with
  `.fill(linear)` either: `avg:` and `max:` of one too. A replay filled them in as a
  gauge's for five minutes, and had a group that stopped go on that long.
- `percentile()` is evaluated whether the window is full or not, with
  `require_full_window` too.
- **A percentile is its bin's number.** Values are counted in bins 1/64 apart, so
  669 is answered as 672.99, but never past the most and the least there are. Of n
  values it is that of rank `floor(p/100 * (n-1))`, from 0.
- A percentile, and `count(v: v<=T)`, are there from when percentiles were enabled
  for the metric on, and its `count:`, `avg:` and `max:` from before.

A percentile of a window that moves on by a minute can't be had of what its minutes
came to, a `.rollup(avg, 300)` begins on the clock (a `timeshift()` around it moves
its times and not its intervals), and a request for each evaluation would be 1,440 a
day. But counts add up: with n values of which `count(v: v<=T)` are at most T, the
percentile's rank says which side of T it is. So a replay asks, at whole minutes,
how many values there were, the most and the least of them, and how many weren't
past each of the monitor's thresholds: four to seven requests for each day of data,
the day before the period among them. With an evaluation delay that isn't whole
minutes they are of its common divisor with one, so of 10 seconds up to six times as
many. Of 3,136
comparisons with what the API answered for the same windows, at thresholds over, at
and under 0, all agreed.

What a `percentile()` came to isn't known that way, only what it was past. So one is
replayed against a number alone, and has no sweep, near misses or room.

Of the monitors, 149 are replayed to the minute from the values sent
(`TestMonitorPercentileAsRecorded`). Left out are those that did nothing, those of
the whole without groups, and those refused. `TestMonitorPercentileEvaluated` works
every evaluation out again from the values. `lapilli verdict`, through the API, had
the firings of 480 of 493 groups within a minute of the account's; the others are
at the first or last minute of what was sent.

Refused, each with why:

- `percentile()` with arithmetic, `change()` or a time shift, with `==` or `!=`, or
  over a day or more;
- `avg`, `sum`, `min` or `max` of a percentile over more than 10 minutes: an hour's
  average wasn't of ten seconds' percentiles, nor of 20, 30 or 60 seconds', and what
  else it is of isn't known;
- a percentile with a `.rollup()` of more than a minute, whose last interval isn't
  over at an evaluation;
- a percentile with `.fill()`, `.as_count()` or `.as_rate()`, which weren't tried;
- `default_zero()` around a distribution without `.as_count()`: the account had
  groups at 0 before their first point and long after their last.

### Counts of a distribution

On 2026-12-26 the account had 964 monitors on distributions: on `count:`, how many
values there were, on `count(v: v<=10):`, how many of them were at most 10, and on
`sum:`, `avg:`, `min:` and `max:`, over nearly 80 lengths of window. The values were of
seven nodes with up to 46 each ten seconds, one of which stops, one begins, one
reports every two minutes, and one has none at most 10 for minutes.

What Datadog does:

- **Both are what each ten seconds had**, added up over a group's sources.
  `count(v: ...)` is 0 where there were values and none of them counts, and neither
  has a value where there were none.
- The API takes `<=`, `<`, `>`, `>=`, `==` and `=` with a number on either side of `v`,
  and not `!=`, two conditions, a unit, or a number that begins with its point.
- **The points are further apart over a longer window**, and `.as_rate()` divides by
  how far apart Datadog reads them ("The interval of a window", below). So a steady 24
  values each ten seconds are 24 a second to `avg(last_1m):count:....as_rate()`, 12 to
  that of 5 minutes and 2.4 to that of half an hour; and `avg(last_1h):count:...` is 48.
  A point is all of its interval's values: added up, or the most, the least or the
  average of them.
- **`.as_rate()` leaves an `avg:`, `min:` or `max:` as it is.**
- With `.rollup()`, `count:` and `sum:` are aggregated from their ten seconds'
  points, so `.rollup(avg, 60)` is a sixth of `.rollup(sum, 60)`. **A `count(v: ...)`
  is added up whatever the `.rollup()` says**, `max` and `count` too.
- **`.fill(zero)` fills nothing in**, as no other `.fill()` does, of any aggregation.
- With `on_missing_data: default` a window with no values is 0 for `count:`,
  `count(v: ...)` and `sum:`, as a count's is, and leaves an `avg:`, `min:` or `max:` as
  it was.

What the replay does with it: a metric that is a distribution is asked with a
`.rollup()` of its window's interval where that is over 10 seconds, and its rate read
by ten seconds is multiplied by ten over what Datadog divides by.

Of the monitors, 360 are replayed to the minute from the values sent
(`TestMonitorCountOfValuesAsRecorded`), and `TestMonitorCountOfValuesEvaluated` works
every evaluation out again. Left out are 61 that did nothing, two without groups,
those made only to read a value off, eight of a `.rollup(sum, 300)`, whose last
interval goes by the second of the evaluation, the two refused below, and 44 that
differed: by a minute, or a firing or a gap of a minute or so at a value about its
threshold, or in the first two minutes. Through the API, `lapilli verdict` had the
firings of 1,532 of 1,661 groups of the counts within a minute of the account's, and
of 499 of 513 of the windows of 50 minutes and more and the rates, of which 248 of
469 were before.

Refused, each with why:

- what "The interval of a window" (below) has refused;
- `count:` and `count(v: ...)` of a metric that isn't a distribution, which wasn't tried;
- `top()` of a `count(v: ...)` without `.as_count()`: which groups were among the top
  followed no rule that was found. That of `count:` did, as a distribution's `max:`.

### The interval of a window

On 2026-12-26 the account had some 1,300 more monitors, on counts, rates and gauges whose
metadata gives an interval of 10 to 300 seconds, or none, over 5 minutes to 36 hours.
Their nodes reported every ten seconds to every two minutes, or now and then, and one
of them began and one paused.

**Datadog picks an interval for each window**, counted on the clock: the longest of 1,
2, 5, 10, 20 and 30 seconds, 1, 2, 5, 10, 20 and 30 minutes, and 1, 2 and 4 hours that
there are 150 of in the window, and a second under 5 minutes.

| Window | Interval |
| --- | --- |
| 1 to 4 minutes | 1 second |
| 5 to 12 minutes | 2 seconds |
| 13 to 24 minutes | 5 seconds |
| 25 to 49 minutes | 10 seconds |
| 50 to 74 minutes | 20 seconds |
| 75 to 149 minutes | 30 seconds |
| 150 to 299 minutes | a minute |
| 300 to 749 minutes | 2 minutes |
| 750 to 1,499 minutes, a day among them | 5 minutes |
| 1,500 to 2,999 minutes, two days among them | 10 minutes |
| 3,000 to 4,499 minutes | 20 minutes |
| 4,500 to 8,999 minutes | 30 minutes |
| 9,000 minutes to a week, and up to 12.5 days | an hour |

On 2026-12-27 some 90 more monitors had windows of 731 minutes to 30 days, on both sides
of each change: the most a rate came to in any interval, of each of eight or nine
groups, is that of the interval above and of no other. The longest took 2 hours from
18,000 minutes and 4 from 36,000, which a replay doesn't get to, as it takes windows of
up to a week. A `.rollup(sum)` that names no interval had the same one over the 22
windows it was tried on, 10 seconds being its least.

357 more were on groups silent for 10 minutes to an hour: sums, averages and the most of
a count, a gauge and a distribution over a day to 25 days, with a `.fill()`, a
`default_zero()` and beside one another. **An interval of 10 minutes or more isn't filled
in**, as it begins over 300 seconds after the one before: all 2,754 values of those
windows are what that makes of the points sent. Over a day, whose intervals are those 300
seconds, 47 of 459 differed: one interval of a silence was filled in at one time and not
a few minutes later.

So on 2026-12-28 146 groups fell silent once, at every fifth minute, for 5 minutes to an
hour or for good, under some 600 monitors made at different times over ten hours.

- **An interval of 5 minutes stays filled in for an hour**: where it began an hour before
  the one the evaluation is in, or later, as each works those out again. The hour is
  counted from the evaluation, not from the end of a window that ends before, by an
  `evaluation_delay` or a `timeshift()` of 15 minutes to an hour. It is the same
  for a count and a gauge, with `.fill(last)`, a `default_zero()`, arithmetic, and a
  `.rollup()` of 5 minutes over any window. A `.fill(zero)` was only tried in a `sum`,
  where a 0 doesn't show, and is taken to do the same. Intervals of a minute or two stay filled in,
  over a day too.
- **A full window counts what is filled in while it is**: over 90 minutes that ended
  an hour before, a group silent for 40 minutes had one by a query whose intervals had
  all just been filled in, and not by one that had kept none.
- **What is older is as it was kept**, by the query, a piece at a time: what came to be an
  hour old between two evaluations. An interval is filled in there from the one before it,
  if that is in the same piece. Over less than a day a piece is one interval, and none
  stays filled in. Over a day, evaluated every 10 minutes, it is two, and every other one
  does: which goes by the minute the monitor is evaluated at. A query asked for the first
  time has them all filled in, but for one or two where a piece of some hours begins.
- **The API answers what was kept** for a monitor's query: the same intervals, for each of
  three monitors that differed in the minute they were made.

So a replay fills in the last hour's; over less than a day none before that, and over a
day those the API answers with. Of 952 comparisons of which groups were over a threshold,
through the API, 914 were as the account's, from 209. The others are of an evaluation
within 40 seconds of an interval's end, which may be read as one before it, and of an
`avg` on the line between two intervals of unlike numbers of points. How long the API
keeps those intervals after the window isn't known: it filled them all in for a query it
had none for, and a replay then has a `sum` over a day an interval's worth too high for
about half of the pauses. A `.fill()` with a limit of its own isn't covered by this: with
900 seconds an older pause had two or three intervals filled in.

- **`.as_rate()` of a count or a rate** is, of each interval, all that was sent in it
  over the interval. The interval is the window's, or the one in the metric's metadata
  (`statsd_interval`) where that is longer; a point is of ten seconds at least, and is
  still divided by the interval. So a count sent with no interval, 24 each ten seconds,
  is 24 a second over a minute, 12 over 5 minutes and 2.4 over half an hour, and one
  whose metadata says 10 is 2.4 over each. The interval that isn't over is over as much
  of it as has passed.
- **With a `.fill()`** a rate is filled in once for each of those intervals.
- **A rate whose metadata gives no interval** is the average of each interval, filled
  in as a gauge is.
- **`.as_rate()` leaves a gauge as it is**, filled in too.
- **Any other query of a count, a rate or a gauge** has a point for each interval, of
  the group's own in it by the window's aggregator: their average for an `avg`, their
  sum for a `sum`. **One point is filled in for each interval it has none in** and
  another group has. So the `sum` over an hour of a gauge that reports each minute is
  of 180 points, not of 360, and the `avg` over 4 hours weighs each minute the same
  however many points it has.
- **Arithmetic is of those points**, each metric brought to the interval first: an
  `avg` of `a / b` is the average of each interval's average of `a` over that of `b`. A
  distribution there, and a rate, is each interval's sum whatever the aggregator. A
  group is filled in where any group of any metric of the query has a point.
- **Counts and rates alone are 0 where a group has none**, in every interval any group
  of any of them is there: for a group that has just begun, in those before it too.
- **A `timeshift()` or a `change()` moves the intervals**, counted on the clock where
  they were. Where that isn't by a whole number of them the two have no interval in
  common: counts and rates are 0 beside each other, and a gauge has no data.
- **A `default_zero()`** is 0 in each interval without a value, the one that isn't over
  among them.

What the replay does with it: the metric's metadata, which it asked for its type, says
the interval. Where it is over 10 seconds a metric is asked with a `.rollup()` of it,
and replayed as one that has it in its query; a rate where it isn't is asked at 10
seconds and multiplied by ten over what Datadog divides by. The `max` and `min` of a
metric alone come to the same without, but for what is filled in as the window begins,
and are asked at 10 seconds as before. So is a query with a `.rollup()` of its own on
one metric and none on another.

An interval that isn't over is of its points, which are read every 10 seconds for all of
the period. A window of a day or more has none of 5, 10 or 30 minutes, as it is
evaluated at whole 10 or 30 minutes, and one of 20 minutes or an hour is read in halves:
four weeks of a gauge's `avg` over a week take 9 requests, and over a day 14. The points
are read there too with a `timeout_h` or a `new_group_delay` of over a minute, which go by
when they were, and for an `avg` in a `.rollup()` of more than two evaluations: some 100
requests. An account
evaluates each such monitor at a minute of its own, every 10 or 30, so what there is
then of an interval that isn't over isn't in the replay's.

Of 300 monitors on a count, one with no interval and a gauge, 262 are replayed to the
minute from the values sent (`TestMonitorPaceAsRecorded`), and `TestMonitorPaceEvaluated`
works every evaluation out again. The other 38 are of 5 hours, whose two minutes on the
clock can't be moved to the second of an evaluation, or differ by a minute in when a
group that had just begun first fired. 258 more were made hours after the last of the
values, so that what each came to doesn't go by when it was evaluated: with a `.fill()`,
a `default_zero()`, a `timeshift()`, a `change()`, times 1, and beside another metric.
The replay is within 0.3% of the account for all of the values of those over 3 and 6
hours (`TestMonitorPaceCameTo`), but for two groups of a gauge's `avg` over 6 hours,
which the test's Datadog fills in otherwise than the API, whose own answer is the
account's. What 144 monitors on a `.fill()` and on a rate with no interval alerted with
first is, by the rules above, 1,146 of 1,152 values. Through the API, `lapilli verdict`
had the firings of 3,756 of 3,806 groups within a minute of the account's where the
metadata gave 10 seconds or nothing, and before 3,466 of 3,854; of longer intervals
1,088 of 1,118, and before 496 of 649.

Of the windows of a day to a week, `TestMonitorPaceDaysCameTo` has the values the account
gave, but for those of the silent groups over a day, and `TestMonitorPaceOverDays` works
every evaluation out again. Through the API, with a threshold 0.2% under and over what
one of its groups came to, each of 180 queries over more than a day had the same groups
firing as the account's values say, all 360 times.

One monitor recorded before ("Time shifts") was replayed a minute late with this, and is
left out of its test: over a minute, 0.16 a second against 0.2, where the account had
the interval that had begun 7 seconds before as 1.14 a second and not 0.8.

Refused, each with why:

- an `.as_rate()` of a metric sent less often than its window is long;
- without `.as_count()`, metrics that are read at different intervals, where one is over
  10 seconds: two rates whose metadata differ, or a distribution beside a `.rollup()`;
- a `default_zero()` of what was a time before that isn't a whole number of intervals.

A metric whose metadata says more than 10 seconds is refused where it has to be asked at
a finer interval than that, as Datadog answers it no finer: but for its `.as_rate()`, over
windows whose interval is shorter, any query over 750 minutes to a day, and one over
longer that has its points read (above). An
`.as_rate()` of one sent each 3 minutes or less often is refused so too.

### The top groups

On 2026-12-25 the account had 827 monitors, most of them with `top()` or a short
name of it, on groups whose order changes: eight of plain levels, then twelve of
random ones, two of which report every 70 seconds. With a threshold everything is
past and `on_missing_data: resolve`, a group's firings are when it is among the top,
so each evaluation shows which are.

What Datadog does:

- **The groups are ranked at each evaluation, by the values of its window** and
  nothing before it. `mean`, `max`, `min`, `last`, `sum`, `area` and `l2norm` are of
  the metric's values, whatever the monitor's own aggregation; `area` came out as
  `sum` does.
- **Those values are of the line between a group's points**, filled in for 5 minutes,
  at the intervals of a `default_zero()` ("Fills and zeros", above): 1 second over a
  minute, 2 over 5, 5 over 15 and 10 over 30. Over an hour they are averages of 20
  seconds. A `.fill()` says how they are filled in, and with `.as_rate()`,
  `.fill(null)` or a distribution's `max:` they are a group's own points.
- With `.rollup()` they are what the intervals that begin in the window come to, an
  empty one on the line between those beside it; with `.as_count()` a group's rank is
  by the window's total, whichever of the seven is asked for: over 30 minutes and an
  hour in 149 of 150 evaluations.
- **A group that isn't among them has no data.** By default its firing goes on, with
  `resolve` it ends, and in arithmetic around a `top()` it has no value: `top(X) +
  top(Y)` is of the groups among both. Counts are no other: with `on_missing_data:
  default` a group of theirs that stops is 0 without a `top()`, and has no data with
  one, even where it has room for more groups.
- **A group is new when it first comes among them**, whenever its data began: with
  `new_group_delay` it alerts at the first evaluation more than that after. It isn't
  new again when it comes back. That gave the groups in 293 of 300 evaluations.
- **Of a metric at another time the groups are ranked by more than the window**. On
  2026-12-26 the account had 514 more monitors, of shifts of a minute to an hour over
  1 to 30 minutes. A `top(timeshift(Q, -N), …)` ranks by the shifted values from 5
  minutes before the window to a minute after it, 10 seconds apart whatever the window:
  that gave the groups in 1,844 of 1,850 evaluations by `mean`, 195 of 195 by `max`,
  and 59 to 64 of 64 by each other way.
- A `timeshift(top(Q, …), -N)` ranks by the same stretch, at the window's own interval,
  where N is a minute or more longer than the window. A shorter one leaves what the
  window and the time before have in common: from N after the window's start to a minute
  after its end. That gave 58 to 65 of 64 or 65, the fewest where it leaves a minute
  alone.
- With a `.rollup()` that stretch begins on a whole minute, and has the intervals that
  begin up to a minute after the second of the evaluation: 55 to 64 of 64, and 65 of 65. With
  `.as_count()` it is the window's total still: 55 to 64 of 64, and 61 to 64 with the
  window moved by up to 10 seconds.
- A `top()` beside a shifted metric, such as `top(Q) / week_before(Q)`, ranks as one
  alone does.
- `top5()` is `top(…, 5, 'mean', 'desc')`, `bottom5_max()` is `top(…, 5, 'max',
  'asc')`, and `norm` is `l2norm`; 5, 10, 15 and 20 have such names.

By these rules, at the second each monitor was evaluated at, the groups were those
the account had in 654 of 660 evaluations of the first monitors, and of each later
form that is replayed in 53 to 55 of 55 or 43 to 45 of 45, but for the `max` of a
rate, in 41 of 45. Those looked at were of groups that came to nearly the same, or of
a peak at the window's edge.

A replay asks what it does for the metric alone, and ranks every group of it at each
evaluation. Of groups that come to the same it takes the first by their tags: which
Datadog takes isn't known. `timeout_h` counts from when a group last was among them,
which wasn't tried. One out of them for a day while its metric goes on is taken to be
as one without data that long: still firing, if it was, and the report says so.

Of the monitors, 175 are replayed to the minute from the values sent
(`TestMonitorTopAsRecorded`). Left out are those evaluated more than three seconds
before a whole ten, which a replay brings them to; those with groups that come to
the same; those of a 5 minute `.rollup()`, which go by the second of the evaluation
("Rollups", above); a few with two groups seconds from changing places; and, with
the default for missing data, those a group fires in from before the monitor was
made. `TestMonitorTopEvaluated` works every ranking out again from the points. So are 181 of
213 of those at another time (`TestMonitorTopShiftedAsRecorded`,
`TestMonitorTopShiftedEvaluated`). The other 32 had another group in some of their
evaluations, 68 of the 2,676 of all 213: a second's value, a minute's, or the last
interval of 20 seconds, went by the second they were evaluated at.

`lapilli verdict`, through the API, had the groups these rules give in all 1,280
evaluations of twelve forms, worked out on whole minutes, where a replay evaluates.
The account evaluates at a second of its own, and which groups are among the top can
change within it: with values that jump from minute to minute a firing of the
account's may not be in a replay, or be in it as another group's.

Refused, each with why:

- `top()` of arithmetic: ranked by the values from 5 minutes before the window to a
  minute after it, but only 45 to 55 of 55 evaluations came out so, the fewest for a
  division;
- `top()` of a metric at another time where the shift is less than a minute, there is
  one both in the `top()` and around it, or the window is over 30 minutes, which
  weren't tried, or for too few evaluations; and with a `.rollup()` that doesn't divide
  a minute and the shift: of 5 minutes, no stretch gave more than 29 of 64;
- `change()` of a `top()`: over a minute the groups were those among the top now, but
  over 5 minutes in only 9 of 42;
- `top()` beside the average of a distribution, itself a sum over a count, which came
  out in 37 to 40 of 45, of percentiles, which wasn't tried, or beside a
  `default_zero()`;
- `top()` in arithmetic of counts or rates, a number's too, where a group with none
  may have 0;
- over 13, 14 and 21 to 24 minutes, a metric with no `.rollup()`: at what interval its
  values are isn't known;
- over an hour, `max` and the rest without a `.rollup()` (`max` came out in 41 of
  55), and longer windows: totals of counts over 2 and 4 hours came out in 47 and 45
  of 50, and nothing else was tried.

### Composites

A composite's query is monitors' IDs with `&&`, `||`, `!` and parentheses. A
replay works out what each of those monitors went through, group by group, and
brings the states together; it shares their answers from Datadog, but for
the finer reads of groups that report seldom, which it makes again. The documentation ("Composite Monitor") gives the operators and
that groups are matched by their tags' values. The rest was seen on a trial
account on 2026-12-24: 184 composites of 26 monitors, over 27 minutes and ten,
their states read every few seconds and their events afterwards. The rules
below give each state read, and each event but 36 of 2,344, all of the case
that is refused.

- **States.** Alert is over Warn, over No Data, over OK: `&&` is the lesser of
  the two, `||` the greater. `!` of Alert or Warn is OK and of OK is Alert. **`!`
  of No Data is OK**, where the documentation says No Data. A monitor's options
  for missing data count only through its state.
- **No Data.** A composite without `notify_no_data` keeps its last state at No
  Data, and one with it goes to No Data. Neither is a recovery, so a firing goes
  on until OK, as any monitor's does here.
- **Groups.** They are brought together two sides at a time, as the query is
  read (`!`, then `&&`, then `||`). The result has the left side's groups and
  tags, or the right side's when the left has none. A group of the right side
  goes with one of the left when all its tags' values are among the left one's,
  whatever the keys; a group with no match is left out.
- **Never matched.** With one key on the left and no groups on the right, as in
  `by_host && overall`, Datadog matches nothing and the composite never alerts.
  `overall && by_host` does. Such a composite isn't replayed, and the reason says
  which monitor has to come first.
- **No data at all.** A monitor that never had data, or had none for a day, has
  no groups at Datadog, even one not grouped by anything, and a composite of it
  stays at No Data: `firing || never` didn't alert, nor `firing && !never`, with
  any option for missing data (seen of one that never had data; one two days
  without shows the same state, with no groups). So it is here, until its data comes. A firing
  composite one of whose monitors lets go of the group goes on by the state it
  had last, which wasn't looked at on an account.
- **Not known.** Where the right side has more keys than the left, or several of
  its groups match one of the left, Datadog goes by one of them, mostly the last
  by name but not always. These aren't replayed.
- **When.** A composite is evaluated each minute, at a second of its own, on its
  monitors' states 60 seconds before. The replay has every evaluation on the
  whole minute, so it takes a state two minutes on, about half a minute late on
  the average. Replayed from the account's metrics, made to cross their
  thresholds every few minutes, 1,117 of 1,273 groups had the account's firings
  over 27 minutes, each beginning and end within two minutes; over the ten
  minutes, where states changed every minute or two, 239 of 349 did. The others
  are of states that lasted or overlapped a minute or two: a firing that short
  may be missed, or split.

Up to 32 monitors are taken (Datadog documents 10, and took 11). Datadog refuses a
composite of composites, and so does Lapilli. A composite has no threshold, so
there is no sweep, near miss or room for it: its monitors have theirs. A changed
monitor makes a changed composite in `--compare`. In Terraform a composite names
its monitors by ID, which a plan doesn't know before they are created: it is read
from a state, or the API. Not looked at: monitors of windows of a day or more in a
composite, and downtimes. One with a `timeout_h` of its own isn't replayed.

## Sources

All read on 2026-12-14. None was checked against an account.

- Metric monitor: aggregations, the window, the data window and its
  buckets, `N/A` groups, max and min reversed below a threshold:
  https://docs.datadoghq.com/monitors/types/metric/
- Configure Monitors: evaluation frequency, thresholds, no data, auto
  resolve, group retention, new group delay, evaluation delay:
  https://docs.datadoghq.com/monitors/configuration/
- Monitor API options (defaults of `require_full_window`,
  `new_group_delay`, `new_host_delay`, `notify_no_data`,
  `no_data_timeframe`, `timeout_h`, `on_missing_data`):
  https://docs.datadoghq.com/monitors/guide/monitor_api_options/
- Recovery thresholds:
  https://docs.datadoghq.com/monitors/guide/recovery-thresholds/
- Monitor aggregators (the 3:10 examples):
  https://docs.datadoghq.com/monitors/guide/monitor_aggregators/
- as_count() in monitor evaluations:
  https://docs.datadoghq.com/monitors/guide/as-count-in-monitor-evaluations/
- Monitor arithmetic and sparse metrics:
  https://docs.datadoghq.com/monitors/guide/monitor-arithmetic-and-sparse-metrics/
- Change alert monitors:
  https://docs.datadoghq.com/monitors/types/change-alert/
- Notifications, renotify: https://docs.datadoghq.com/monitors/notify/
- Monitor status page (Resolve):
  https://docs.datadoghq.com/monitors/status/status_page/ and
  https://docs.datadoghq.com/monitors/manage/status/
- Time shifts (`timeshift`, `week_before` as 7 days, `month_before` as 28,
  `calendar_shift`), read on 2026-12-24:
  https://docs.datadoghq.com/dashboards/functions/timeshift/
- Rollup (API default intervals, 1,500 points, rollups in monitors):
  https://docs.datadoghq.com/dashboards/functions/rollup/
- Querying (the Agent's 15-20 seconds):
  https://docs.datadoghq.com/dashboards/querying/
- Monitors API, Create a monitor (types, the metric alert query, options,
  thresholds, `draft_status`):
  https://docs.datadoghq.com/api/latest/monitors/create-a-monitor/
- Get all monitors (`id_offset`, `page_size`, `monitors_read`):
  https://docs.datadoghq.com/api/latest/monitors/get-all-monitors/
- Edit a monitor (`monitors_write`):
  https://docs.datadoghq.com/api/latest/monitors/edit-a-monitor/
- Query timeseries points, v1:
  https://docs.datadoghq.com/api/latest/metrics/query-timeseries-points/
- Query timeseries data across multiple products, v2:
  https://docs.datadoghq.com/api/latest/metrics/query-timeseries-data-across-multiple-products/
- Get metric metadata (`type`, `metrics_read`):
  https://docs.datadoghq.com/api/latest/metrics/get-metric-metadata/
- Rate limits, today (headers only):
  https://docs.datadoghq.com/api/latest/rate-limits/ and as archived on
  2021-04-23, with 1,600 an hour for "Query a Timeseries":
  http://web.archive.org/web/20210423110317/https://docs.datadoghq.com/api/latest/rate-limits/
- Data retention periods (metrics, 15 months):
  https://docs.datadoghq.com/data_security/data_retention_periods/
- Datadog sites and their API hosts:
  https://docs.datadoghq.com/getting_started/site/ and
  https://docs.datadoghq.com/api/latest/metrics/
- API and application keys, access tokens:
  https://docs.datadoghq.com/account_management/api-app-keys/
- The Terraform provider's `datadog_monitor` (`monitor_thresholds`,
  `require_full_window` default `true`):
  https://registry.terraform.io/providers/DataDog/datadog/latest/docs/resources/monitor,
  as `docs/resources/monitor.md` in
  https://github.com/DataDog/terraform-provider-datadog (master)
