# A cloud's own alarms

Alarms kept in a cloud's own monitoring are written in PromQL, where Lapilli
replays them like any rule (the tables in [How it judges](how-it-judges.md)), or in that cloud's own terms:
a CloudWatch metric alarm, an Azure Monitor metric or log search alert, a
Google Cloud threshold or log-based policy, every OCI Monitoring alarm (MQL).
Those can't be replayed, but what they fired can be judged.
[recipes/firings](../recipes/firings) has a small script for each cloud that
reads its alarm history and writes it as `--firings` takes it:

```sh
SINCE=2026-10-12T00:00:00Z recipes/firings/cloudwatch.sh > firings.tmp && mv firings.tmp firings.jsonl
lapilli verdict --firings firings.jsonl --since 28d --incidents incidents.yaml --match service
```

| Cloud | Script | Its history |
|---|---|---|
| AWS | `cloudwatch.sh` (`describe-alarm-history`) | 30 days |
| Azure | `azure-monitor.sh` (Azure Resource Graph) | 30 days |
| Google Cloud | `google-cloud.sh` (`projects.alerts.list`) | 13 months, closed alerts |
| Oracle Cloud | `oci.sh` (`get-alarm-history`) | 90 days |

To judge them with rules that are replayed, give the file beside the rules:

```sh
lapilli verdict --rules rules/ --prometheus http://prometheus:9090 \
  --firings firings.jsonl --since 28d --incidents incidents.yaml --match service
```

One report: an incident only a cloud's alarm caught is caught, and its alarms
are marked as recorded, not replayed. A name a rule and an alarm both have is
refused, `--firings: CheckoutErrors is also a rule replayed`; `--firings-prefix
cloud/` keeps them apart. See [Use `lapilli verdict`](verdict.md).

Such a verdict has the stones, precision, what each rule adds and when the
firings came; not what needs a rule's condition: longer `for`s, near misses,
`--compare`. CloudWatch and OCI keep the history of an alarm as a whole, so
an alarm on forty instances is one firing while any of them is in alarm.
The scripts' README says what each counts. `lapilli serve` takes them as
they come and keeps them past what the cloud keeps: see
[Firings recorded elsewhere](serve-connecting.md#firings-recorded-elsewhere).

Read through the cloud's API with `--alarms SOURCE=URL` too, an alarm
Lapilli doesn't replay and its history copied in under `SOURCE` are one
rule in `lapilli serve`: judged under the alarm's name, with its page and
what it says. The recipes label each alert with the alarm's own ID
(`alarm_id`: its ARN, resource id, policy name or OCID), which ties the
two; a history without one ties by the name the recipe gives it, and one
whose severity changed by the severity the alarm has now. A name two
alarms read under one source share ties neither, nor a Google policy of
several conditions, PromQL ones too (its alerts don't say which opened
them). Its record is its history's, copied in over twelve weeks without a
gap up to now: copies that stopped longer ago than `--source-quiet` are no
record until they run again, nor are weeks they missed until those are
copied in (each write's period is kept); a job copying weekly needs
`--source-quiet 8d`, or retiring stays refused most of the week. While its
history at another severity fired within twelve weeks, it has none. With
none tied to it, it has no record: it isn't among the rules that never
fired, and retiring it isn't proposed.

## Other monitoring tools

Datadog's metric monitors can be replayed
([below](#datadogs-metric-monitors)), and so can New Relic's static NRQL
conditions, the rest of its conditions listed
([verdict.md](verdict.md#new-relics-nrql-conditions)). Datadog's monitors of
other products are listed with why, not replayed. What
any of them fired is judged the same way, from two more scripts in
[recipes/firings](../recipes/firings):

| Tool | Script | Its history |
|---|---|---|
| Datadog | `datadog.sh` (the Events API, the events monitors write) | 15 months |
| New Relic | `newrelic.sh` (`NrAiIncident` events, with NRQL through NerdGraph) | what the account keeps |

`lapilli serve` reads New Relic's conditions itself, with `--alarms
SOURCE=URL` (the account's NerdGraph URL, the same as `--newrelic`'s) and
`--newrelic-key-file`, every `--alarms-every`, and replays the static ones
in its runs. The history `newrelic.sh` writes, copied in under that source,
is tied to its condition by `alarm_id` and `severity`: a condition that
isn't replayed and its history are one rule, and one that is replayed is
judged by its replay, its history kept beside it for `--check-replay`. A
condition's sweep, near misses and change aren't there yet.

Each firing is one of a monitor's groups (Datadog), or one incident of a
condition (New Relic), from when it triggered until it recovered or closed,
labelled with its tags, its priority as `severity` and the monitor's or
condition's ID as `alarm_id`. Both read their keys from files and are
copied into `lapilli serve` by `put.sh`, as the clouds' are. Each
was run once on a real account; the scripts' README says what that showed
and what it leaves unknown.

## Datadog's metric monitors

`lapilli verdict --datadog URL` reads the metric monitors among `--rules`,
given as Datadog's monitor API answers them (one monitor, or the list) or as
the `datadog_monitor` resources of Terraform's JSON, and replays them against
Datadog's metric history. Without `--datadog` they aren't read, and nothing is
asked of Datadog. With `--alarms SOURCE=URL`, the same URL as `--datadog`'s,
it reads them from Datadog instead (`GET /api/v1/monitor`), and so does
`lapilli serve`, which replays them in its runs
([serve-connecting.md](serve-connecting.md#datadogs-monitors)).

```sh
lapilli verdict --datadog https://api.datadoghq.com \
  --datadog-api-key-file dd-api-key --datadog-app-key-file dd-app-key \
  --rules monitors.json --incidents incidents.yaml --since 28d
```

The URL is one of Datadog's sites (`datadoghq.com`, `us3.`, `us5.`,
`datadoghq.eu`, `ap1.`, `ap2.`, `uk1.`, `ddog-gov.com`, `us2.ddog-gov.com`,
each as `https://api.SITE`); keys are sent nowhere else, and read from files
only. The application key needs `metrics_read` and `timeseries_query`, and
`monitors_read` with `--alarms`.
Datadog keeps metrics 15 months. A run says before it asks anything how many
requests its replays make, their metrics' types included; the steps after them,
such as near misses, what fired with no record and `--room`, replay the period
again and ask as many again or more (`--extras-timeout 0` skips them, where the
run takes it). A rate limit of Datadog's that would hold a request more than
five minutes fails that rule, saying so. With no `--datadog-max-rate`, requests
go at half the rate limit Datadog's answers say (`X-RateLimit-Limit` and
`-Period`; a trial account's was 300 every 10 seconds, so 150), and at 600 an
hour where they say none. 50 monitors of different queries over 28 days are
some 1,550 requests: minutes at that account's limit, about two and a half
hours at 600 an hour, so give `--timeout` that much; monitors of one query
share their requests. A metric with groups that report seldom, every 20 seconds
or more alone, or less than once a minute beside others, is asked again for
those at ten seconds, about three times the requests in all. `--max-samples`
counts a monitor's groups as well as their points. With `lapilli serve`'s
`--yield-on-429`, a run yields to Datadog as to any history API.

With `--compare` in CI, the pull request's monitors decide how many requests a
run makes. They are paced as above, by default at half of a limit the whole
organisation shares. Nothing else caps the total, so an organisation that needs
more of it for other users of the API should set `--datadog-max-rate` lower and
bound the run with `--timeout` (10 minutes unless you say otherwise).

What is replayed is the plain form
`time_aggr(last_N):space_aggr:metric{tags} [by {keys}] operator number`, with
`avg`, `sum`, `min` or `max`, or of a distribution a percentile such as `p95`, `count` or
`count(v: v<=0.3)`, and `.as_count()` or `.as_rate()` and
`.rollup(avg, 60)` and `.fill(last, 60)` after the metric, or arithmetic of
such metrics and numbers with `+`, `-`, `*`, `/`, `default_zero()` and parentheses, such as an error rate, `sum(last_5m):sum:errors{*}.as_count() /
sum:hits{*}.as_count() * 100 > 5`, and `change()` or `pct_change()` of either,
such as `pct_change(avg(last_5m),1h_ago):avg:latency{*} > 50`. A distribution, or an `.as_rate()`,
over some long windows takes `.as_count()` or a `.rollup()`
([which](design/datadog.md#the-interval-of-a-window)). Any of it may
be as it was before, with `timeshift()`, `hour_before()`, `day_before()`,
`week_before()`, `month_before()` or a `calendar_shift()` of days or weeks, such as
`sum(last_10m):sum:hits{*}.as_count() / week_before(sum:hits{*}.as_count()) <
0.9`. A percentile of the window's values,
`percentile(last_5m):p95:latency{*} > 0.5`, is replayed against a number alone
([what of percentiles is](design/datadog.md#percentiles)). So are `top(…, 5, 'mean', 'desc')`,
`top5_max(…)`, `bottom10(…)` and such of one metric, also as it was before
([over which windows](design/datadog.md#the-top-groups)): **a group that is no longer among
them has no data**, so unless `on_missing_data` is `resolve` its firing goes on. Formulas (`variables`), `1mo_ago`, anomaly, outlier and forecast monitors, `moving_rollup()`, SLO
monitors and drafts are listed with why, not replayed. A composite, such as
`123 && !456`, is replayed when the monitors it names are read with it and
replayed ([which aren't](design/datadog.md#composites)). With `notify_by`, a
firing is of the groups alike in its keys, as Datadog notifies of them.

A firing is a group at Warn or Alert until OK, as `datadog.sh` counts it, so
`--check-replay --check-firings` sets the two beside each other, tied by the
monitor's ID. `--sweep` and near misses try the threshold a firing starts at
(`warning` when there is one), `--room` says how far that threshold could move
and still catch, `--compare` backtests an edit, and there are no longer `for`s:
a monitor has none. So a sweep is the threshold alone, and `--sweep-grid` adds nothing to
it: every number is already tried. `lapilli serve` sweeps them likewise, and
proposes no change to one. A `percentile()` has neither these nor `--room`: a
replay knows whether it was past its thresholds, not what it was.

This was set beside one trial account's monitors, on metrics made for it, and
[agreed but for what is known to differ](design/datadog.md#checked-on-an-account):
**a monitor under a downtime writes no events**, so what the replay fires then
isn't in its history, and a metric Datadog has never seen alerts some four
minutes late. The report says, of the monitors replayed, what is approximated:
the points a window holds (Datadog doesn't document what its evaluation reads),
the `avg` of them, `new_host_delay`.
`--check-replay` against your own monitors' events is how to learn how far
that goes for them. [docs/design/datadog.md](design/datadog.md) has the rest.
