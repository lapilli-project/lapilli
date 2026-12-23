# How it judges

Each number below is defined as the code counts it, with how to count it
again yourself from the report, in [docs/numbers.md](numbers.md).

## Where firings come from

**Firings** come from one of three places:

- `--rules FILE`: replay alert rules against history, so it works on rules you
  just wrote and on history from before you had Lapilli. It reads Prometheus
  rule files, `PrometheusRule` resources, Grafana alerting provisioning files,
  Terraform's JSON of `grafana_rule_group`,
  each cloud's managed rule groups and its alarms written in PromQL (see
  below), ConfigMaps holding any of them, and directories of them, below them too; below the top, files that
  don't parse, such as a Helm chart's templates, are passed over. Grafana rules are evaluated the way
  Grafana evaluates them: each query fetched as PromQL, then reduce, threshold
  and math, where a comparison gives 1 or 0 and two sets of series pair up by
  their labels; classic conditions too, every reducer and evaluator, as
  Grafana's own code has them. What Grafana does when a query returns nothing
  (`noDataState`) and when one series of several goes is replayed with it,
  in Grafana's own states; query errors can't be
  ([docs/design/states.md](design/states.md)). `for`,
  `keep_firing_for`, a group's `interval` and `query_offset`, and a Grafana
  query's window that ends before now are honoured. `--rules FILE@TIME` gives
  the rules as they stood from a time on; see "Rules that changed" below.
- `--loaded-rules`: replay the alert rules the API at `--prometheus` has
  loaded, as `GET /api/v1/rules` lists them: Prometheus, Thanos, Mimir,
  vmalert, Amazon Managed Service for Prometheus. Each group is evaluated at
  the second of its interval it last ran at, as the API says, where
  Prometheus placed it. Groups read from files are placed the same way when
  the API lists a group of their name once ([limits](limits.md)); the
  period starts from each placed group's last evaluation before it, so a
  firing on at the start that ends before the group's first evaluation in
  the period isn't left out.
- `--grafana URL`: replay the alert rules a Grafana holds, made in its UI
  or not, read through its provisioning export API with the service account
  token in `--grafana-token-file`; and the scrape interval each data source
  says it has (`jsonData.timeInterval`), which Grafana puts
  `$__rate_interval` in with. A Viewer's token reads both.
- `--ruler URL`: replay the alert rules a managed Prometheus ruler holds,
  as written (the expression as it was written, not printed again), read
  through the API that writes them: a Mimir's or a Cortex's configuration
  API (`http://mimir:8080/prometheus/config/v1/rules`,
  `http://cortex:9009/api/v1/rules`), with a token in `--ruler-token-file`
  and, for one with tenants and no gateway, `--ruler-tenant`, which
  `--prometheus` is sent too unless `--prometheus-tenant` gives the
  history a tenant of its own; Amazon Managed
  Service for Prometheus's control plane
  (`https://aps.REGION.amazonaws.com/workspaces/ID`, with `--auth aws`); or
  Azure's Prometheus rule groups in a subscription or a resource group
  (`https://management.azure.com/subscriptions/SUB`, with `--auth azure`).
  Rules of one name in two namespaces are told apart by both:
  `ScrapeSlow [payments/shop]`, a `/` within either written `%2F`
  (`ScrapeSlow [alloy%2Fpayments/shop]`). A group the ruler gives in a form
  that can't be read (Mimir 3.2.4 writes an expression whose first line
  starts with spaces so) is passed over and logged, and the rest read.
- `--alarms SOURCE=URL`: also read a cloud's own alarms through its API,
  beside any of the above or alone (repeatable): CloudWatch's
  (`https://monitoring.REGION.amazonaws.com`), Azure Monitor's alert rules
  in a subscription or resource group
  (`https://management.azure.com/subscriptions/SUB`), a Google Cloud
  project's alerting policies
  (`https://monitoring.googleapis.com/v3/projects/PROJECT/alertPolicies`),
  OCI Monitoring's alarms in a compartment
  (`https://telemetry.REGION.oraclecloud.com/20180401/alarms?compartmentId=OCID`).
  Each is read with its cloud's credentials, whatever `--auth` says.
  `SOURCE` names them, as their history is copied in; an alarm and a rule of
  one name are told apart by it: `HighCPU [cloudwatch-prod]`. PromQL
  alarms are replayed, the others listed (see
  [A cloud's own alarms](cloud-alarms.md)).
  `lapilli serve` reads them every `--alarms-every` (10m).
- `--alerts`: the `ALERTS` series Prometheus keeps for its own rules.
- `--firings FILE`: firings recorded elsewhere, one JSON object a line
  (`{"rule":"...","labels":{...},"start":"...","end":"..."}`), such as the
  history of a cloud's own alarms (see
  [A cloud's own alarms](cloud-alarms.md)), or a
  report's own `firings`, judged again: their `held_from` says when their
  condition held (see "An alert after the incident").

## Where incidents come from

**Incidents** come from a file, from a signal of user impact, or both:

```yaml
incidents:
  - id: INC-41
    title: Checkout errors
    start: 2026-10-28T12:01:00+09:00
    end: 2026-10-28T12:40:00+09:00   # optional; an hour when missing
    labels: {service: checkout}      # optional, for --match; [a, b] for several
    alerts:                          # optional: those its tool linked to it
      - {rule: CheckoutErrors, labels: {service: checkout}}
```

`--impact PROMQL` turns every window where the expression returns something,
for at least `--impact-for` (5m), into an incident too. An error-rate SLI works
well: the incidents nobody wrote down are often the ones no alert caught. Each
series is looked at on its own and its windows carry its labels, so with
`sum by (service) (...)` an incident says which services were hit; windows
that overlap are one incident listing all of them. In `lapilli serve` an
admin can also set `--impact` and `--impact-for` in the UI, on the Settings
page's Incident criteria, and try them on the last four weeks first (see
[Keep judging](serve.md)). The report says how long
each incident lasted, and, of those nothing caught that were found over
several series, each series' own window (`spans` in `--json`): an incident
that lasted ten minutes may be two services' windows of five and ten.

A team rarely has one signal of user harm. `lapilli verdict` and `lapilli
serve` take several, each named, with its own `for`, the labels its windows
are matched on, and whether reading it keeps the record
(docs/design/signals.md):

```sh
lapilli verdict --rules alerts/ --prometheus http://prometheus:9090 --match service --match team \
  --impact 'errors=sum by (service, team) (rate(http_requests_total{code=~"5.."}[5m])) / sum by (service, team) (rate(http_requests_total[5m])) > 0.05' \
  --impact 'probe=probe_success == 0' --impact-for probe=2m --impact-match probe=service \
  --impact 'payments=sum(rate(payments_succeeded_total[5m])) == 0' --impact-for payments=1m --impact-record payments=no
```

A probe's window and a 5xx window at the same time are two incidents, each
matched on its own labels, not one that keeps only the labels both have.
Each signal keeps the record of the firings it could have seen, those of
the values it has seen over the read, from where the data it reads begins:
what its selectors' series have had (each counted by its match labels, one
request a selector, two for one read through a range with none counted, a
5xx selector through the requests with any code),
and what it returned. So a 5xx share that returns something only while
users are hurt still sees every service it measured, and a probe added
last Thursday holds back the firings of the services it probes alone; a
firing no signal could have seen waits for the latest start of all.
`--impact-file` says the same in a file, and which rules are judged
against which signals: the latency rules against a latency signal alone,
a load balancer's "no backend" rule matched on `backend` alone (see
`lapilli verdict -h`). Named and unnamed `--impact` don't go together. In
`lapilli serve`, the runs read each signal on its own, one that fails
missed and read from there by a later run; each keeps its own start in
the ledger, a firing is judged by the signals tied to its alert, and the
summary, `/metrics`, MCP and the Incidents page say each signal's windows
apart, and a rule's page what its record waits for. The chart's
`impact` takes the file's `signals` and `rules` as a mapping. The Settings
page lists them; changing them there comes in a later release.

Impact as short as `--impact-for` can be shorter than a rule fires on: a
rule with `for: 5m` evaluated every minute fires once its condition held for
six minutes, so a burst of errors under a minute, which `rate(...[5m])` shows
for exactly five, reads as an incident it missed. When some rules judged
can't fire on impact as short as `--impact-for` (their `for` and one
evaluation; with no `for`, as long as their evaluations are apart; and how
late their metrics arrive, by `--late`, a group's `query_offset` or a
Grafana query's time range), the
report says how many, and what `--impact-for` they can catch
(`impact_short` in `--json`); the incidents are judged as any others.

## When a firing catches an incident

**A firing catches an incident** when it starts between `--lead` (15m) before
the incident and its end, and agrees with it on any `--match` labels both
carry: `--match service` keeps an alert about one service from catching an
incident in another just because they came at the same time. An incident that
lists several values agrees with any of them, and an alert without the label
(a database or a node) is not held to it. That catch is marked `(no service)`,
for `--match service` (`loose` in `--json`), and the report says after the
incidents table how many catches were so and by which rules, for such a rule
catches every service's incident and its precision shows it. With
`--match-strict` a firing that lacks a `--match` label the incident has doesn't
catch it; a rule that also fired with the label caught it as any other.
An alert that was already firing before that caught nothing: it was on
anyway. A firing that comes within `--refire` (1h) of the same alert resolving
is counted as refired.

**The alerts its tool linked.** An incident may list the alerts its tool
linked to it (`alerts`, which the PagerDuty, incident.io and Rootly recipes
write; [Incidents kept elsewhere](incidents.md)). A firing of one, its rule
the alert's (or that rule told apart from others of its name,
`HighErrorRate [severity=critical]`) and its labels agreeing with the
alert's on those both carry (one of the alert's it lacks, such as an
external label, passed over, as `--match` does),
catches the incident when it starts between `--lead` before it and its
end, whatever their labels say on `--match`: the link is better evidence
than the labels. The report marks the catch linked (`(linked)`, `linked`
in `--json`). Other firings still catch it by time and labels, unless
`--linked-only`: then an incident that lists alerts is caught by those
alone, and one that lists none as above. A firing it lists that came after
its end is its alert too late (below), labels or not. Which rules are
noisy and the record are worked out as ever; near misses are looked for by
the link too (below).

**Noisy rules.** A rule that fired 10 times or more in the period, with under
20% of its firings catching anything, fires whatever happens; when it lands on
an incident that is likely chance. Its catches are shown marked `(noisy)`, not
dropped, since a noisy rule can also fire for the right reason. An incident
caught only by noisy rules is reported as such, and its detection delay is
taken from the first rule that isn't noisy. `--noisy-firings` and
`--noisy-precision` move the line (the chart's `noisyFirings` and
`noisyPrecision`; in `lapilli serve` the Settings page too). A rule with
fewer firings than that, none of them caught anything, isn't noisy yet, and
`lapilli serve` badges it "Caught nothing", not "OK"; a rule's page says the
bar in effect beside its badge.

### A catch by dependency

`--match service` also keeps the alerts that matter most from catching
anything: a database's, a queue's, a cache's. With `--depends`, a graph of
who calls whom ([An alert on a dependency](dependencies.md)), a firing that
doesn't catch an incident by its labels, because its value of the label
(`payments-db`) isn't the incident's (`checkout`), catches it by dependency
when it starts as any firing must (between `--lead` before the incident and
its end, and not already on before that); the incident's service called the
firing's, or called one that did, up to `--depends-depth` calls (1 by
default, 3 at most), over the edges that held from an hour before the
incident started to its end; and it agrees with the incident on every other
`--match` label both carry. That is a cause catching what it caused;
`--depends-direction both` also lets a firing on a caller catch an incident
in one it calls. The order holds: linked, then labels, then dependency. A
catch by dependency is a catch, marked `(via checkout → payments-db)` and
`dependency` in `--json`: it counts toward precision as any other, the noisy
test is as before, and near misses and "after its end" are looked for by it
too. The graph keeps no record: which firings are judged is as before, and
it never takes a catch away. The report says after the incidents table how
many catches were by dependency, by which rules, and how many edges the
graph had.

### A catch judged by a signal on a metric the rule reads too

An impact signal written with the query of an alert agrees with the alert
because both read one metric, so a wrong metric could make both wrong and
the catch still count as right. The report says, in a line after the rules'
table, and `lapilli serve` on a rule's page and in the weekly digest, how many
catches were judged only by windows of signals that read a metric the rule
reads too; it changes no stone and no number, and it can
miss some and say too much where an expression reads several metrics
([A signal that reads the alert's metric too](impact.md#a-signal-that-reads-the-alerts-metric-too),
[the fields](numbers.md#judged-by-a-signal-on-a-metric-the-rule-reads-too)).

## No record, no verdict

**No record, no verdict.** A firing that caught nothing caught nothing
written down. It is judged only when the record was kept at its time: an
incident (written down, or a window `--impact` found) was on at some time
in the two weeks before it, or it caught one. One with no end is taken to
last an hour, as long as it is caught for. Given `--impact`, the
signal is read from two weeks before the period, and keeps the record
from where the data of every selector it reads begins, whatever it finds:
it says whether users were hurt; the firings are judged against the
windows it finds in the period, as they were. A selector with no data
keeps none, and one whose data begins later holds the record back; but
one that only narrows another the expression reads is read whenever that
one is, so long as the label it narrows by is there
(`http_requests_total{code!=""}` for the 5xx of a service that served
none, beside all its requests). The report says from when it keeps the
record, when that is within the period.
Any other firing can't be told from one nobody wrote down: it is counted
(in FIRED, `black` and `? NOT JUDGED`), and not judged: it is in no precision, and makes
no rule noisy. A rule none of whose firings is judged has a precision of
`–`; a period none of whose firings is, says so once, and suggests no
longer `for`; one only some of whose are, says how many. `--json` has
`"no_record"` on the report and on each rule none of whose firings is
judged, and `"unjudged"` counts the rest. A rule replayed that fired as
often as a noisy rule with no record says instead what those firings were:
of a condition that counts events (below), each firing is an event it
counted, a count that went up; of another whose bounds decide it, how many
had the values its condition compares go well past the bounds that decided
them (by more than a fifth of each, for its `for`), not a flicker at an
edge: one bound, a range (`x > 1 and x < 5`), or comparisons joined by
`and`, `or` and `unless` (or, in Grafana, `&&` and `||`), in PromQL under
arithmetic too (`(x > 1) * 100`), in Grafana math under `!` or scaled
(`!($A > 1)` is `$A <= 1`; `($A > 1) * 100`), not a bound of nothing, nor a
range narrower than two fifths of its ends. Where a value beside them under
`or` holds the condition, or a part of it, without them (`rate(x[5m]) > 0.1
or vector(0)`, `(x > 1 or up) and z > 2`), it is left out of that replay, so
only the firings whose values went past are counted, and the line names the
bounds the value can stand in for, which the others needn't have come close
to. In Grafana
math a firing on NaN, which Grafana fires on, went past no bound
(docs/design/serve.md, "With no record: which conditions"); and the alerts
that fired most. Those happened; whether they mattered is for a
person to write down (`"unrecorded"` in `--json`). lapilli serve judges a
firing by its day instead (in `--tz`): a day whose record is kept, an
incident on in it or in the two weeks before it, or `--impact` read over
all of it, and, with a team picked, by the incidents the team owns. It
differs from `lapilli verdict` where an incident starts later the same day
as a firing, which keeps the day's record, and on the day an incident's two
weeks end, which is kept from its midnight, and, with `--impact`, on the
day the signal's record starts. `--record-by-week` judges by
the week, as serve did before 0.72. `lapilli verdict --record-by day|week`
judges by the day or the week as serve does, so that the two say the same
of every firing; without it, a firing is judged at its own time, as ever.

## What to change about a noisy rule

**What to change.** Each noisy rule replayed from `--rules` is replayed again
with a longer `for` (5m, 10m, 15m, 30m, 1h, 2h). The shortest that would have
caught every incident the rule caught, firing at most half as often, is
suggested. Rules with a `severity` label show it, and `--metrics` carries it.
A rule whose condition counts events is never suggested a `for` as long as
the range it counts them over: `increase`, `changes`, `resets` or `rate` of
a counter's range or a subquery of one, summed or maxed by some labels or
not, times or over numbers or not, compared with a number no event passes
and one event does (`increase(x[30m]) > 0.5`, `rate(x[10m]) * 300 > 0`).
`delta` is a gauge's; `idelta` and `irate` hold for about a scrape after an
event; and a counter of seconds or bytes, or a histogram's `_sum`, counts an
amount, not events: none of these is one. A Grafana rule is one when its
condition is a threshold of one number (`gt`, `gte`), a math expression
that is one comparison of a ref with a number, or classic conditions joined
by `and`, of its one data query's value, as it is or through reduces that
keep what one event does (`last`, `max`, `min`, `mean` or `median`), its
PromQL read as above. An instant query's event is held for the range counted,
a classic condition's reducer passed over. A range query's points one event
holds for as long again as the range queried (and a step, as Grafana starts
its range on one): `increase(x[1h])` asked over 30 minutes at a 1m step and
reduced by `last` holds one event for 1h31m at most, and only a `for` that
long is said to be one it can't outlast; `sum` too, and not `count` or a
difference, which aren't of an event. Not a rule that fires on no data
(`noDataState` `Alerting` or `KeepLast`), and a firing on no data is no
event. A rule written in LogQL
(a Loki ruler's, or a Grafana rule's one Loki query, read as above) is one when its value is `count_over_time`, `rate`,
`bytes_over_time` or `bytes_rate` of a stream's lines over a range, the
range after the pipeline, summed or maxed or not, times or over numbers or
not, compared with a number no line passes and one does: each line is an
event, and a line of `bytes_over_time` one byte at least
(`count_over_time({app="shop"} |= "error" [5m]) > 0`). A pipeline that
unwraps a label counts its values, not lines, so its firings aren't events;
but where it adds them up (`rate`, `sum_over_time`), compared above a number
that no line doesn't pass (`sum(rate({app="x"} | unwrap latency [5m])) > 2`),
one line holds it for the range at most, whatever its value: a `for` as long
is one it can't outlast. A `max_over_time` or `avg_over_time` of unwrapped
values reads a level, as PromQL's `max_over_time` of a gauge does, and isn't
said. After one restart, `increase(restarts[30m]) > 0.5` holds for
30 minutes at most: with `for: 1h`, one restart can never fire it, only
restarts that keep coming for an hour. The report says so of a rule whose
`for` is that long already: "Its for (1h) is as long as the 30m its
condition counts over, or longer: one event alone can never fire it; only
events that keep coming for 1h will."

**A keep_firing_for for a rule that fires again.** A rule whose firings mostly
came soon after the last one resolved (more than half of them `refired`, and
at least as many firings as make a rule noisy) is replayed again with a
`keep_firing_for` of 5m, 10m, 15m, 30m and 1h: those longer than its own and
than one evaluation. The shortest that would have caught every incident the
rule caught, firing at most half as often, is suggested; with
`--noisy-by useful` it keeps every useful firing too. The rule needn't be
noisy: one that catches every incident and pages five times for each is worth
one. A merged firing starts when the first of them did, so a keep is not
suggested where an incident began later in a run by more than the lead: the
alert was on anyway, and that catch is lost. The cost is that each alert of
the rule resolves up to the keep later than its condition stops. The report
lists them as `keep_firing_for_suggestions`, apart from `suggestions`, the
longer `for`s ([design](design/keepfiringfor.md)). A Loki ruler's rule, a
Datadog monitor, a New Relic condition, a Google Cloud alerting policy and a
rule resolved by hand (Azure's `autoResolved: false`) have no keep to set
and are passed over; so is a name shared by several rules.

## What people did

**What people did.** A firing that caught nothing written down can still have
been worth the page: someone rolled out a fix, or scaled the workload. And
one nobody acknowledged, that its alert manager resolved by itself, was noise
whatever happened. With `--responses`, `--rollouts` or `--deploys`, Lapilli
reads what was done, and gives each firing a response:

- **changed**: a rollout, rollback, scale or deploy of what the alert is about
  started while it fired;
- **acknowledged**: a person acknowledged its page, or resolved it;
- **unanswered**: nobody acknowledged its page, and its alert manager resolved
  it;
- **routine**: only changes that its target makes so often they were likely
  anyway;
- **none**: nothing is known.

Each firing is then **useful**, **not useful** or unknown: useful when it
caught an incident or was changed; not useful when it was unanswered, when
it was acknowledged and nothing changed, or when it is black and judged. A
rule's **actionable** share is its useful firings over those useful or not,
beside its precision. Stones don't change.

A rule is then noisy by what its firings caught (`--noisy-by caught`), or by
how few of them were useful (`--noisy-by useful`, the default once `--responses` or
`--rollouts` is given, not with `--deploys` alone). With `useful`, the longer `for` suggested keeps every useful
firing, and a rule with no record can be noisy from its responses alone. No
person's name is read. What each input is, and how a response is decided, is
in [What people did when a rule fired](responses.md); how each number is
counted is in [The numbers](numbers.md#what-people-did).

## Who a firing reached

**Who a firing reached.** A firing isn't a notification, and a notification isn't
a page. With the alert manager's configuration (`--alertmanager-config`, or
`--grafana` with its notification policies), Lapilli works out, for each firing,
which receivers it reached, in which notifications, which of them page someone,
and what muted it: an inhibition rule, a silence or a time interval. A rule that a
critical rule always inhibits then shows as inhibited, not as noisy and waking
someone; thirty rules grouped into one notification are one page; a rule that
stays on for eight hours with a `repeat_interval` of an hour sends eight notifications, and
on PagerDuty, Opsgenie, VictorOps or incident.io pages once: the repeats update the
open incident.

Each rule gets NOTIFIED and PAGED counts, the pages that went while people slept
and out of hours, and its **pages for nothing**: the pages of firings that caught
nothing, or, with `--responses`, that weren't useful. The text's out-of-hours
section then counts pages for nothing, saying so. `--compare` and a pull request's
backtest start with the pages before and after.

Stones don't change, and neither does anything else a report says: the report with
the notifications is the report without them, and these. And they are **worked out,
not recorded**: a model of what Alertmanager or Grafana would have done, from the
configuration, the silences you give (`--silences`) and the labels Prometheus adds
(`--external-labels`). A webhook is a message unless `--paging-receivers` says it
pages. `lapilli verdict` leaves out the model's two inputs for holding it to a
recording, so a flush is on its group's own clock to the second. What each flag
reads, what is not modelled, and how the model is checked is in
[Who a firing reached, worked out](notifications-worked-out.md); how each number is
counted is in [The numbers](numbers.md#notifications-worked-out).

## What a rule adds

**What a rule adds.** Precision doesn't say whether anyone would miss a rule:
one that is right every time, but always after another, adds nothing. Each
rule gets the incidents it caught, those it caught before any other rule, and
those no other rule caught; a noisy rule's catch doesn't count beside one by a
rule that isn't noisy. A rule that caught two incidents or more is called
spare when, for each, a rule that isn't noisy and can still fire caught it as
soon or sooner, at the same severity or above (`critical`, `warning`, `info`;
other severities only cover their own). Teams with other names give theirs
from the loudest, such as `--severity-order P1,P2,P3` (the chart's
`severityOrder`): that list is then the order, letter case aside, and one it
doesn't name, `critical` too, only covers its own. Of rules that caught it at the same
moment, the first by name stays, so every spare rule could go at once and each
incident would still be caught as soon. This is a question to ask, not a verdict:
it says only what happened in the period, and only among the rules that could be
replayed. With `--rule` or `--changed-only`, which judge some of the rules, only
how many incidents each caught is given.

## When firings came

**When they came.** A firing that caught nothing at three in the morning cost
more than one at three in the afternoon. The firings that caught nothing are
counted by when they started, in `--tz`: while people slept, off hours, or at
work. `--work-hours` (`mon-fri@08:00-18:00`) and `--sleep-hours`
(`22:00-08:00`) say when those are, or `none`. The defaults are close to
PagerDuty's, which also counts 21:00 to 22:00 as both; here each minute is one
or the other. Working hours may run past midnight, as a night shift's do
(`mon-fri@22:00-06:00`: the mornings after are worked). For a team on call in
shifts, or by turns across time zones, `--shifts` gives hours that take turns
instead: how long each turn is, when the first starts, and each turn's hours,
those it leaves out as above (`every=1w from=2026-11-02T09:00; tz=Asia/Seoul;
tz=Europe/Berlin sleep=23:00-07:00`, the pager changing hands on Mondays at
09:00). Turns of days or weeks change at the same time on the clock, the
clocks changing or not. The rules that woke people for nothing come first.

### Shifts from on-call schedules

**Shifts from on-call schedules.** Real rotas swap, override and skip.
PagerDuty, Opsgenie, Jira Service Management, Grafana OnCall and IRM, and a
shared Google Calendar each export a schedule as an iCalendar feed, whose
turns name people, not hours. `--on-call FILE` names the feeds and the
people in them with their hours, and `--shifts on-call=NAME` (or a team's
shifts in `lapilli serve`) counts each firing by the hours of whoever's turn
it came in; between turns, and for someone the file doesn't name, by the
hours given otherwise:

```yaml
schedules:
  - name: payments
    url_file: /secrets/payments-ics   # PagerDuty's webcal URL, its key in it
  - name: platform
    url: https://api.opsgenie.com/v2/schedules/platform.ics
    token_file: /secrets/opsgenie
    auth: genie                       # bearer (default), genie or basic
    who: '^(.+?) \(user\) is on call' # the person, out of each turn's title
people:
  - {name: Jane Doe, also: [jane@example.com, jdoe], tz: Asia/Seoul, sleep: '23:00-07:00'}
  - {name: Ali Kaya, also: [ali@example.com], tz: Europe/Istanbul}
```

A turn's person is an attendee's email that is someone's in the file, else
what `who` takes out of its title, or its title when that is someone's,
else the one attendee's email, else its title (a person added to the file
later, by any of these, is found in the turns kept before; a name is cut
to the ledger's 200 bytes). Two people in the file as an event's
attendees, or two events that start together, are said; a turn that starts
during another holds until it ends. An event that can't be read is passed
over and said, and the turns kept of whoever it names stay as they were.
Times are read in UTC, floating (the schedule's `tz`), or with a `TZID`:
an IANA name of a place, such as `Europe/Berlin`; else the feed's own
`VTIMEZONE` of that name, as Outlook and Exchange write one for `Pacific
Standard Time` (it wins over IANA's `EST`, a fixed -0500, when it keeps
summer time); else, with none, IANA's name or a Windows name by CLDR's
table. A zone's own rules are yearly, a day each year. A time the clocks
show twice is the first, as RFC 5545 has it. A time they skip is read by
the offset before (02:30 is 03:30), as RFC 5545 reads a `DTSTART`; a
repeat's day there is kept, and counted, where RFC 5545 (3.3.10) also
says it is ignored: Lapilli does so on purpose, as a turn dropped would
leave no one on call. Daily, weekly, monthly and yearly repeats are
expanded on the clock they are written on, so a weekly 09:00 turn stays
at 09:00 when the clocks change: with `INTERVAL`, `COUNT`, `UNTIL`,
`BYDAY` (numbered for monthly and yearly, as `1MO` or `-1FR`),
`BYMONTHDAY`, `BYMONTH`, `BYSETPOS` and `WKST`, a day a month doesn't have
skipped, with `EXDATE` and occurrences replaced by `RECURRENCE-ID`. The
dates `RDATE` adds are occurrences too, with or without an `RRULE`, as RFC
5545 has them: times (in UTC, floating, or with a `TZID`, read as
`DTSTART`'s), days, or periods (`VALUE=PERIOD`) of a time and its end or
its length, which give that occurrence its own end; each start once, and
`EXDATE` leaves any of them out, `DTSTART` too. What can't be read
(`BYWEEKNO`, `BYYEARDAY`, `BYHOUR`, a repeat more often than daily, a zone
none of these is; an `RDATE` of days beside a `DTSTART` of a time, which
doesn't say when in the day, or the other way round; a period of days, of
more than a year, or that doesn't end after it starts) is passed over and
said. A feed's URL holds its secret, so it is
read from its file, never shown or logged, fetched over https only, with
no redirect followed, 8 MB and 30 seconds at most. `lapilli serve` reads
each feed every `every` (30 minutes by default) and keeps the turns in its ledger past what the feed
looks back (PagerDuty a month, Grafana OnCall 15 days), and its Run
history page says when each was last read and whom its turns name that the
file
doesn't. A person's hours changed in the file count for every turn they
had.

## An alert after the incident

**An alert after the incident.** A black firing can be an incident's own
alert, come too late: its condition held in the incident, but its `for`
and how late its metrics arrive (`--late`, `query_offset`) ran past the
incident's end, and it fired once the incident was over, its labels
agreeing. It stays black, and the incident missed by its rule, as nothing
came in time; the report says so all the same. The incident's row names the
rule and how long after its end it fired (`✗ nothing in time; after its
end: LB5xx +3m`), and a line under the rules counts the black firings that
came after an incident, by rule (`late` of a rule, `fired_after` of an
incident, `after` of a firing in `--json`). When a firing's condition held
is its start, less the least `for` and lag of its rule as it stood in the
period: a rule with no `for`, on time, held only once it fired. It is worked
out from the rules replayed, with no step after the replays, so `--extras-timeout`
doesn't cut it. A firing says when its condition held (`held_from`), so a
report's firings, read back with `--firings`, say the same; firings from
elsewhere, with no `held_from`, came after nothing, and a `held_from` after
its firing's start is read as none. `lapilli serve` says it too (0.70),
worked out as its ledger is read, of the incidents that count, every one it
has, as its stones are given: `/api/v1/report`, the digest and the reports
it sends (`fired_after` of a missed incident), the Incidents page and an
incident's own, a rule's page (how many of its firings that caught nothing
came after one) and MCP (`fired_after`, `late`), its rules as they stood
over what is shown.

## Near misses

**What nearly caught it.** For an incident nothing caught, or only noisy rules
did, each rule replayed from `--rules`, as it stood then, is looked at about
then: one whose condition held, but not for its `for`, or only long enough to
fire after the incident was over, nearly caught it. The longest shorter `for`
that would have caught it is given, with when the rule would then have fired.
Of the rest, one whose condition compares a value with a number (`errors >
0.9`, `0.9 < errors`, or a Grafana threshold or math expression with one
number) nearly caught it when the value came within a fifth of the number, for
the rule's `for`: the round number short of what it reached that would have
caught it is given (`> 0.9 → 0.87`, in steps of a tenth of the number's
leading figure), with when the rule would then have fired. A condition with
several numbers, a Grafana range (`within_range`, `outside_range`) or PromQL
joining comparisons with `and`, `or` or `unless`, has each looked at, the
others as they are, and so has a comparison in brackets under PromQL
arithmetic (`(errors > 0.9) * 100`), by replaying the rule with nearer
numbers. The first comparison of an `and` or `unless` returns its
own values where the rest holds, so they are read as one comparison's are; for
any other, the rule is replayed with nearer round numbers, the furthest within
a fifth first and, when the rule fires during the incident with that, halving
the way back to the nearest that does (`rate(requests[5m]) > 10 → 8`). A
Grafana math expression joining comparisons with `&&` or `||` has each
looked at, read where the rest lets it decide (`$A > 0.9 → 0.87`), under
`!` as what it holds by (`!($A > 0.9)` is `$A <= 0.9`) or scaled
(`($A > 0.9) * 100`), and so
has each number of classic conditions, by the value its reducer gives
(`avg(A) > 5 → 4.5`); a classic range is replayed with nearer numbers. A comparison on the right of `unless`
kept the rule quiet, and its number moves the other way (`unless requests <
10 → 9`). For the first ten
tried, the report says how often the rule would have fired over the period
with that, and how often for nothing. A noisy rule, or one with a `for` longer
than a week, or with neither a `for` nor such a number, isn't looked at. It is
bounded: twenty incidents, five rules for each, 2,000 questions of the
history, within the period and `--timeout`; the report says when the time ran
out. The rules looked at for an incident are those whose labels agree with
it, as a firing's must to catch it; of one that lists the alerts its tool
linked to it, a rule it lists is looked at whatever `--match` says, a
stretch or a value of it nearly catching it where its labels agree with the
alert's, and with `--linked-only` only the rules it lists are.

**Rules that never fired** are named under the tables, ten at most (the rest
are in `--json`). Of those, a rule whose condition compares a value that had
no series at all in the period (a typo'd metric, a recording rule that isn't
in the history) is said apart, with the expression: it couldn't have fired
(`"no_data"` in `--json`). That is looked at after the replays, one question
to the history for each value, so `--extras-timeout 0` skips it, and
`--check-no-data=false` skips it alone, the other steps still running.

**Alerts still firing** at the end of the period that have been on for
`--long-firing` or longer (3d by default; 0 for none) are listed after
them, judged or not, the longest on first, ten at most (the rest are in
`--json`, `long_firings`): an alert on for days is right and nobody acts,
or wrong and should change, and a rule judged by nothing, or with no
incident written down, says neither. Each is its rule and labels, since
when and for how long (`PipelineLag {pipeline="orders"} since 2026-10-27
06:00, 4d 18h`); one already on where the period began says "or before"
and "or more" (`BatchFailed {job="export"} since 2026-10-25 00:00 or
before, 7d or more`), as the history read can't say when it began. A rule whose condition
reads no series, as a watchdog's `vector(1)`, is meant to fire all the
time, and is left out; so is one labelled `severity="none"`, as
kube-prometheus labels its Watchdog and its InfoInhibitor, and, of firings
recorded elsewhere with no rule read, an alert labelled so
([design/longfirings.md](design/longfirings.md)).

**The steps after the replays**, a longer `for` for the noisy rules, near
misses, room in a catch (with `--room`), what fired with no record, and whether the rules that never fired
read anything, ask the history again, and can take as
long as the replays did. The progress line says which step a run is at and
how far it is (`then looking for rules that nearly caught the incidents
nothing caught, 120 of at most 2000 questions`). `--extras-timeout DUR` lets them take
that long at most, and `--extras-timeout 0` skips them; the report says when they
were skipped or cut short (`extras` in `--json`). A rule whose value never came within a fifth says nothing here: what a
change further than that would do is for `--compare`.

**Rules that share a name**, in different groups or with different labels
(a warning and a critical one, say), are told apart:
`HighErrorRate [severity=critical]`, `DiskFull [node-alerts]`.

## Room in a catch

**What a catch could have survived.** Near misses say, of an incident nothing
caught, how little a rule would have had to change to catch it. Room says the
other side, of an incident a rule did catch: how much its `for` and its numbers
could have changed and still caught it. It is the question to ask before
tuning a rule for noise: a catch that cleared its number by a hair is the one
a small change loses. `lapilli verdict --room` asks it, after near misses, for
the first twenty incidents that a rule that isn't noisy caught, and for the
first five such rules of each.

By its `for`, the room is the longest `for` that would still have caught the
incident, in whole evaluations of the rule and a week at most. Of the
stretches the rule's condition held about the incident, each fires with a
`for` of d at its start plus d, if it still held then, and catches the
incident when that is between its lead before the incident and its end. Each
stretch's d is checked by replaying the rule with it, the longest first and
four at most; when none of them catches the incident, the way back from the
longest to the rule's own `for` is halved, three times at most
(`for 5m → 8m at most`).

By a number, the room is the strictest round number that would still have
caught it, the others as they are, for each number of the rule's condition
whose values can be read (at most four, as near misses read them, not one on
the right of `unless`, a Grafana range's, or one an operand of `and` or `or`
doesn't return the values of). The strictest round number is found by firing the values read, as the
replay fires them, with each round number the value reached (in steps of a
tenth of the number's leading figure), strictest first, at most 200 for each
label set (the strictest hundred, and a hundred spread evenly over the rest)
and 5,000 over all of them, none no stricter than the most another label set
found, with the rule's own always tried last; the first that catches the incident is
the most (`> 0.9 → 0.92 at most`), and what the value stayed past it for the
rule's `for` is what it reached (0.93). No question is asked for it, and the
way back is not halved: the firing is exact. A number whose values can't be
read has no stricter number to find: the rule with that number a fifth stricter
is replayed, caught or not, once for each number and window of incidents and
within the same 2,000 questions, and the row says only that step, as a rule says
it (`> 8: 9.6 misses`, `unless quiet > 5: 4 still catches`); `--json` has
`next` and `next_caught` with `"replayed": true`, and no `reached` or `most`.
A rule with no number at all is looked at by its `for` alone, even with none. A stretch
already holding where the history looked at begins isn't counted by its `for`:
it began earlier, when isn't known, and a replay from there leaves it out. A noisy rule, one that shares its name with another, one
that couldn't be replayed or was judged from its history isn't looked at: what
it caught has room nobody knows. When no stricter number, or no longer `for`,
would have caught it, the table says `> 5, none stricter` or `for 5m, none
longer`.

**Little room.** A catch has little room when a change Lapilli itself would
try would lose it: its `for` one step longer (the next of 5m, 10m, 15m, 30m,
1h and 2h above its own, or twice its own past 2h) would have missed the
incident, or one of its numbers a fifth stricter would have, the same fifth
near misses and `--sweep` look within. That one change is itself replayed (the
rule with that `for`, or with that number moved a fifth stricter, as the
others are checked), because room isn't always one way: a longer `for` or a
stricter number can catch an incident a shorter change misses, when another
pod's stretch or one that began before the lead takes the firing. When it
does, the row says so (`for 5m → 49m at most, but 10m misses`, `> 0.9 → 1.99 at
most, but 1.08 misses`), and `--json` has `next_ns` and `next` with
`next_caught`. 

**Caught barely.** An incident is caught barely when each rule that caught it,
other than noisy rules, was looked at and has little room. One caught also by
a rule that wasn't looked at, or by a rule with room, isn't: it may well be
caught after a small change. The report's "Caught barely" table lists these
incidents, each with the rooms of the rules that caught it, and says how many
caught incidents were looked at and how many were caught barely (`Of 3 caught
incidents looked at for room, 1 was caught barely.`). `--json` has
every room looked at (`rooms`, each with `by_for`, `by_number` and `little`)
and says when the bounds or the time cut the looking short (`rooms_cut`); a
report with no room found leaves `rooms` out, as one without `--room` does, and
`rooms_cut` and the text say that it was asked.
`--redact` hides the incidents, rules and labels as it does near misses'.
`lapilli verdict --incident ID --room` shows the room of each rule that caught
that incident, little room marked, and `lapilli serve` shows the same on an
incident's page, under "Backtest it with the rules in effect now", for the
rules in effect now; MCP's `incident` returns it. `lapilli serve` also works
the rooms out of the rules as they stood, once a week with the digest, and
keeps them, for a rule's page, an incident's and the incidents list
([serve.md](serve.md#how-much-room-the-catches-had-kept)); `--rooms=false`
leaves that out. A proposal's backtest there looks at the room of the rule it
changes, as `--compare --room` does, and shows the catches it keeps with little
room now under the backtest.

It is bounded: twenty caught incidents, five rules for each, 2,000 questions of
the history, within the period, `--timeout` and `--extras-timeout`; the report
says when they ran out. It is a step after the replays, so `--room` is refused
with `--sweep`, `--metrics`, `--csv` and `--extras-timeout 0`, none of which
has the step. Without `--room`, the report is as it was.

**In a comparison**, `lapilli verdict --compare --room` works out the room of
the rules that differ, after the change and before it, for the incidents a
changed or added rule still catches, and lists the catches that have little
room now and didn't before: the incidents a change to cut noise keeps by a
hair, which `--fail-missed` lets through. Within `--timeout`, as a comparison
has no `--extras-timeout`. Nothing fails on it
([compare.md](compare.md#still-caught-with-little-room-now)).

## Rules that changed

**Rules that changed.** Rules change: one is added after an incident, a
threshold is raised. Today's rules, replayed over last month, judge a month
that ran on other rules. Give each version with the time it took effect, and
each is replayed while it was in effect:

```sh
lapilli verdict --prometheus http://prometheus:9090 --since 30d --incidents incidents.yaml \
  --rules rules-before.yaml \
  --rules rules-v2.yaml@2026-10-12T14:00:00Z \
  --rules rules-v3.yaml@2026-10-21T09:30:00Z
```

Give every file in effect from a time with that time, and the rules in effect
before the first time without one. Where a version takes over, alerts carry
over the way they would have: Prometheus keeps a rule's alerts through a
reload when its group, name and labels stay the same, pending or firing, and
applies the new `for`; Grafana keeps them when the rule (same uid) is
unchanged, and resolves them and starts afresh when it was edited or paused.

### Versions from git and deploys

Rules kept in git give their versions. `recipes/versions/git.sh` writes them
as a directory that `--rules-history DIR` reads, one subdirectory a version,
named by when it took effect, holding the rule files as they stood then:

```sh
REPO=~/src/monitoring PATHS=alerts/ SINCE=2026-10-01 OUT=history recipes/versions/git.sh
lapilli verdict --rules-history history --prometheus http://prometheus:9090 --since 30d --incidents incidents.yaml
```

It is each version given as `--rules DIR@TIME`. The recipe takes each commit
on the branch that changed `PATHS` (a merge at the merge's time) and the
rules as they stood at `SINCE`; with `RENDER`, a command such as `helm
template`, it writes what that renders from each commit instead, for rules
rendered from a chart. A version's name is its commit's time, or, with
`DEPLOYS`, when it was deployed: `recipes/versions/argocd.sh` (an Argo CD
Application's sync history, from its API or `kubectl get application -o
json`) and `flux.sh` (a Flux Kustomization's history, 2.7 on, or a
HelmRelease's whose chart version ends `+SHA`) write the revisions deployed
and when, and the versions are the rules each deploy put in place, from the last
deploy at or before `SINCE`, a rollback too, never dated before its
commit. Commits deployed together are one version; one not deployed yet
isn't in effect. Failed reconciles aren't deploys. Argo CD keeps ten syncs and Flux five: run them
each time, with `DEPLOYS_KEEP` to keep what earlier runs saw. Any tool
can write such a directory, or a person by hand: a name is an RFC 3339 time,
`2026-10-12T14:00:00Z`, or `20261012T140000Z`.

`lapilli serve` takes the same directory, beside `--rules`, for what came
before its first start: its first backfill then replays each day with that
day's rules, rather than all of it with today's. A ledger with versions of
its own keeps them and passes the directory over, so the flag can stay. In
the chart, `serve.rulesHistory` clones the repository the rules are kept in
and runs the recipe in an init container on each start; when git can't be
reached, it leaves the directory empty rather than hold the pod up, and
`serve` starts with today's rules. A version that can't be read (no rules,
none `--rules-select` keeps, a file that doesn't parse) is passed over,
saying which, and the one before it stays in effect; a version from after
now, a commit dated ahead of the clock, is passed over, and so is the whole
directory once the ledger has versions of its own. A version is files: one
holding a link to outside it is refused. With `verdict`, `--rules` beside
`--rules-history` are the rules as they are now, the newest version.

Rules rendered from a chart are read out of the whole rendering: of what
`helm template` or `kustomize build` writes, only the documents of rules are
kept (ConfigMaps of rule files or Grafana provisioning files,
`PrometheusRule`s), and the rest, Deployments and Secrets, passed over and
counted. `--rules-select`, a label selector as `kubectl -l` takes one, keeps
only the labelled objects, such as the ConfigMaps Grafana's sidecar loads:

```sh
REPO=~/src/platform PATHS=charts/monitoring/ SINCE=2026-10-01 OUT=history \
  RENDER='helm template monitoring charts/monitoring' \
  RENDER_PREPARE='helm repo add grafana https://grafana.github.io/helm-charts >&2 && helm dependency build charts/monitoring' \
  recipes/versions/git.sh
lapilli verdict --rules-history history --rules-select grafana_alert=1 --prometheus http://prometheus:9090 --since 30d --incidents incidents.yaml
```

`RENDER` and `RENDER_PREPARE` are given only `PATH`, a `HOME` of their own,
`TMPDIR`, the locale, proxy and CA settings and Helm's own directories of
the environment: name what else a render needs, such as a private chart
registry's login, in `RENDER_ENV`, space-separated.

`RENDER_PREPARE` gives each commit what it lacks, such as dependencies older
commits don't vendor; `UNRENDERED=skip` passes over a commit that still
can't be rendered, saying which and why. `lapilli serve` given
`--rules-history` without `--rules` follows the directory: its newest version
is the rules in effect, and each version `recipes/versions/follow.sh` adds
for a new commit is recorded from the commit's time, the hours since then
replayed again. The chart does this with `serve.rulesHistory` and no
`rules.configMaps`, fetching the branch every five minutes.
