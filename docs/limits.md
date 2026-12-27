# What it doesn't do yet

## Replaying and judging

- Terraform is read as the JSON `terraform show -json` writes of a plan or
  a state, never as HCL, and only its `grafana_rule_group` resources and,
  with `--datadog`, its `datadog_monitor` resources: not
  other resources (contact points, notification policies, folders), nor a
  rule group a plan destroys, nor a value Terraform can't know before it
  applies. A rule read from it can't be changed by a proposal: the change
  is made where the HCL is
  ([verdict.md](verdict.md#rules-kept-in-terraform)).

- Queries to data sources that are neither PromQL nor LogQL (SQL, InfluxDB,
  a cloud's own logs) can't be replayed (a Grafana data source type whose
  queries are PromQL and that Lapilli doesn't know is named with
  `--grafana-promql-types`), but for Grafana's rules on
  Elasticsearch and OpenSearch, which `lapilli verdict` replays with
  `--grafana-searches`
  ([verdict.md](verdict.md#grafana-rules-on-elasticsearch-and-opensearch)):
  not ES|QL, raw DSL, logs or document queries, nor more than one visible
  metric, nor a rule that reads PromQL or LogQL beside them. `lapilli serve`
  searches them only for a backtest asked of it, never in its runs, and for a
  pull request's backtest only what its rules in effect search already
  ([serve-connecting.md](serve-connecting.md#backtests-that-search-elasticsearch-or-opensearch)).
  A Grafana that ignores each query's
  own range in a batch is told by its answers differing from one evaluation
  asked alone; data alike in every window can't show it, and gives the same
  answer either way. Read with `--grafana`, a rule that
  isn't replayed is judged from what Grafana's own alert state
  history says it fired, with no longer `for`, near misses, room or backtests,
  its labels as the history keeps them; read from files, or where the
  history can't be read or doesn't tell it apart, it is listed with the
  reason ([docs/design/grafanajudged.md](design/grafanajudged.md)). Where
  the history of every rule is more than is read at once, each such rule is
  read by its own changes alone, and one whose own is more than that, or
  whose firings in a day (with the other rules') are more than a write holds
  (100,000), is left out alone: listed by `verdict`, with no record of that
  day in `serve`, while the others are judged. A rule read alone doesn't see
  a Loki line without `ruleUID` under its title. A Loki
  ruler's group runs a fraction of a
  second past a second, which the replay evaluates on: a log line written in
  that fraction is counted an evaluation later.
- What a rule's condition doesn't settle is left unsaid rather than guessed
  ([how-it-judges.md](how-it-judges.md)). A comparison inside a function or
  an aggregation (`sum((x > 1))`, `abs(x > 1)`) is read only as part of a
  value, as a function can make one series of several; and, in Grafana math,
  one that is added to, divided into or multiplied by another value
  (`($A > 1) + 1`, `($A > 1) * $B`), which no longer holds where the
  comparison does, or scaled twice (`(($A > 1) * 2) * 3`), as two numbers can
  come to 0 where one can't. Of a value beside bounds under `or` with `on` or
  `ignoring`, nothing is said of the firings, as taking it out could let
  through labels the rule never had. A `for` is not said to be one that one
  event can't outlast through a `max_over_time` or `avg_over_time` of
  unwrapped values, or classic conditions joined by `or`, or through a classic
  condition whose reducer counts points or takes a difference, or whose query
  is an instant and a range query at once: what such a condition reads then
  isn't known.
- A rule whose `for` got longer between two versions (`--rules FILE@TIME`,
  rules from git) keeps a firing alert firing: Prometheus 3.17 puts it back
  to pending when it loads the longer `for`, until it has been active that
  long, and the replay knows when a version was committed or dated, not when
  it was loaded.
- How long a rule's `for` or `keep_firing_for` held an alert from before the
  period is found by looking back that far before it, and no further: an
  alert kept firing since before then by one `keep_firing_for` after
  another, through conditions that came and went, is seen from the last of
  them that look back reaches, which a `for` may not be met by.
- Query errors aren't replayed: history can't say when a query failed.
  `--check-replay` says how many of Grafana's error alerts it left out of
  what really fired. The errors history does show are: a Grafana rule's
  condition that gives two results of the same labels, and a math step past
  `--grafana-math-limit` (Grafana's 1 GiB), are replayed as the rule's
  `execErrState` says, and the rule says how many evaluations erred. The
  limit's estimate is Grafana 13.1's (labels' bytes and 500 a pair): a
  Grafana at 13.0 or before has none, `--grafana-math-limit 0`.
- The math of one evaluation of a Grafana rule, its steps together, is held
  to a tenth of `--max-samples` items (1,000,000 at the default, never
  fewer than 100,000), counting the pairs made and the lookups it takes to
  find them. A query that gives a series with no labels beside many with
  labels doubles at each term, and past the bound the rule isn't replayed:
  it says at which step and evaluation, with each side's count. A reduce over
  math or a threshold of one kind's range queries is worked out on Grafana's
  points, a point each second of a window at Grafana's 1s, so about 800 series
  through one math step over ten minutes pass the bound at the default, and
  about 1,000 series (a batch asks about 10,000 points a series and a
  window) pass `--max-samples` in the answers to one batch of ranges: such a
  rule is worked out again on the replay's steps, which asks 1,440 points a series, as
  before 0.76, and says so (`--grafana-points=false` does it for every one);
  raise `--max-samples`, not `--step`, to keep it on points; one over Prometheus and
  Loki together has no steps, and isn't replayed past the bound.
- A mean asked at Grafana's step (a classic condition's `avg`, a reduce's
  `mean` straight over a Prometheus range query) needs Prometheus to hold
  about twice the series times (the day chunk plus the window) over Grafana's
  step in samples at the peak: about 173,000 a series for a day chunk and a
  5m window at 1s (52 million peak samples measured on Prometheus 3.16 for
  300 series), where at a 1m scrape it was about 2,900. Past Prometheus's
  default `query.max-samples` of 50 million that is a classic `avg`, or a
  `dropNN` mean, of more than about 290 series (about 570 for a strict one),
  where at a 1m scrape it was more than 11,000 to 17,000. The range is then
  halved and asked again (`internal/prom`), more requests than the ones
  planned, so a backtest in `lapilli serve` admitted as fitting
  `--backtest-timeout` can still run past it, and says so when it does. The
  figure grows with the series and with the window over Grafana's step, and
  shrinks with a shorter chunk. `--grafana-points=false` asks the mean at the
  scrape interval again, the samples that many times fewer.
- A query that has returned nothing for over a day, or never in the
  history there is, is taken to have no history, not no data: such a
  Grafana rule is replayed as quiet, where Grafana may have sent NoData.
- A group without an `interval` is evaluated every `--step` (1m): the
  global `evaluation_interval` isn't in rule files, nor is the global
  `rule_query_offset`. An interval that isn't a whole number of steps is
  evaluated every step. Prometheus places a group within its interval by a
  hash of its name and the path it loaded the file from, which a file
  doesn't say. `--loaded-rules` knows where. For a group read from a file,
  Lapilli asks the history's rules API (and `--loki`'s, for a Loki ruler's
  file) once for the group of that name, and places it as the server does,
  by the path the API gives, at the interval the API says where the file
  gives none; a name the API lists twice or not at all, and an API that
  isn't served leave
  the group on the steps' grid, which the run says, with why: a firing
  from such a group can start up to an interval sooner or later than it
  did. A group placed within its interval is replayed from its last
  evaluation before the period, so a firing on when the period starts
  that ends before the group's first evaluation in it is replayed too,
  from the period's start.
- A group placed within its interval is asked at its place to the
  millisecond, where the server asked (Prometheus asks at the millisecond
  below its nanosecond time, Loki at the nanosecond: within a millisecond).
  A Loki group's range is asked on Loki's grid with every LogQL range moved
  back by an offset, which `on`, `ignoring`, `group_left`, `group_right` and a
  parenthesised selector don't stop; a Go-style duration (`1.5s`), a `//`
  comment, a lag or a step that isn't whole milliseconds do, and then the
  group, and every version of the rule (the two sides of a comparison, a
  rule's stints, a sweep's numbers), is asked at its place to the second, as
  the run says (a rule whose own expression can't be moved back too, read from
  a ruler or a file; the versions of a rule are paired by namespace, group and
  name, so an edit of its labels doesn't part them). A range off the step's
  grid carries `nocache=1`, which a VictoriaMetrics would otherwise round to
  the step; an API, or a proxy before one, that answers HTTP 400 to it (whatever
  the body) is asked without it from then on, and the run says so once (in
  `lapilli serve`'s log at INFO, as a managed Prometheus refuses it at every
  start and nothing is wrong), as a VictoriaMetrics behind it would then
  round the range.
- A Thanos query-frontend rounds a range's start down to the step by default
  (`--query-range.align-range-with-step`), which puts every point of a group
  placed off the grid on it: the points are the evaluations at the grid, not
  at the group's place. Lapilli notices an answer whose points are all on the
  grid for a range that starts off it and says so once; it doesn't put the
  points where the group ran, and the replay of those groups isn't to be
  trusted. Ask the frontend for `--query-range.align-range-with-step=false`,
  or ask Thanos Query, which doesn't align, directly.
- Grafana reduces a query's points as far apart as its `intervalMs` (1s by
  default) or more over a long window; lapilli asks for them so for
  `count`, `count_non_null` and `sum`, and for the rest at
  `--scrape-interval`, or else at the shortest interval the series they
  read are scraped at, as `/api/v1/status/config` and `/api/v1/targets`
  say, or, where neither is served (Mimir, Thanos, a managed Prometheus),
  at Grafana's 1s, which costs the server fifteen times and more the work:
  give `--scrape-interval` there. At the scrape interval, the step is cut
  to one that divides the rule's interval and the window too, so a sample
  is seen at the first evaluation after it, as Grafana sees it (a rule
  every 10s on series scraped every 15s is asked every 5s).
- Grafana's rules are all replayed against one history, `--prometheus`,
  whatever PromQL data source their queries name, from files and with
  `--grafana` alike: with several, `verdict` warns and `preflight` says so
  (`rules.sources`), and a rule on another Prometheus than that one is
  judged by the wrong history. Replay each data source's rules in a run of
  their own, against its Prometheus (`--rule` picks them by name).
- A Grafana rule's query on another data source than its condition's (a
  SQL query whose values an annotation shows; a Loki query too when it is a
  log query, or Lapilli has no way to that Loki: a Loki one is otherwise
  asked, through Grafana's data source proxy) isn't replayed: when it
  returns nothing, Grafana takes the rule as having no data, which the
  replay can't see, and the rule is marked "replayed in part".
- A Grafana rule whose condition comes to a time series (a threshold or math
  straight on a range query, Prometheus's or Loki's) isn't replayed: Grafana's
  evaluation errors ("looks like time series data, only reduced data can be
  alerted on") whenever its queries return something, and errors can't be
  replayed. A reduce or a classic condition over the query, or an instant
  query, is replayed. A query with `instant` and `range` both set is
  backtested by its instant answer, while Grafana runs both and puts their
  answers together, and fails the query when either fails: its range query is
  held to Prometheus's 11,000 points, so a window past that at its step is
  listed as not replayed.
- `--sweep` tries other numbers only for a rule whose condition compares a
  value with one number, not 0. A Grafana rule's is tried as a cross, not
  the grid, as its `for` is in its states and each pair is a replay of its
  own: its own `for` with each number, and its own numbers with each `for`,
  at most 9 numbers and 9 `for`s (17 replays), each a question to the history
  of its own; `--sweep-grid` tries every number with every `for`, up to 81
  (`--sweep-changed` adds the number and the `for` before the change). Its
  `keep_firing_for`s are tried beside them, one replay each for a Grafana
  rule (6 more) that the counts above don't have, and one more question to
  the history for another; `--sweep-changed` tries them for a rule whose
  `keep_firing_for` alone changed, not for one that moved its number or `for`.
  A change to its `keep_firing_for` together with its number or `for` isn't
  swept.
- A Grafana condition with several numbers has each moved alone, the others
  held: they are never moved together, and only 4 are moved (41 replays, or
  297 with `--sweep-grid`, at most; through serve's rule page and MCP's
  `sweep`, 50, the nearest the rule as it is, and out of time the rows judged
  so far, the rest said as left out). A part with no number of its
  own (`$B > $C`, one in arithmetic other than a scaling, a ref of an earlier
  step) is held, said. Two comparisons written under `!` or a scaling aren't
  read as a range, so a sweep can take one past the other. A Prometheus or Loki condition with more than one number sweeps
  its `for` alone.
- Replays see the history as it is now. `--late DUR` replays as if metrics
  arrived DUR after their time, but a delay that varies can't be read from
  history: a rule that resolved and fired again while the latest points
  were missing is replayed as one firing. Rules on a cloud's own monitoring
  are marked "replayed in part" until `--late` covers them.
- Rules alike in name, group and labels are counted together, and so are
  firings read with `--alerts` or `--firings`, which carry no group.
- A firing catches an incident by time and labels, or by the alerts the
  incident's tool linked to it, where a recipe copied them: PagerDuty's,
  incident.io's and Rootly's, and only those alerts that carry their
  `alertname` and labels. A linked alert's label the replayed firing
  doesn't carry is passed over, so one that told the firings of a rule
  apart only by it (two Prometheus replicas' external labels) links them
  both.
- Incidents are only what the tool wrote down. A status page often carries
  only what was worth telling customers, and its public API gives the 50 most
  recent incidents (and those still open) and no more. The ServiceNow and status page recipes were
  written from each tool's documentation, not checked against a real account,
  and write no linked alerts.

## In lapilli serve

- `lapilli serve` runs as one replica on a ledger file, or as several on
  one Postgres database, one of them leading (docs/design/replicas.md).
  Who is who comes
  from its sign-in (an OpenID Connect provider, or a sign-in in front), and
  roles from the flags and the ones admins give; it doesn't sign people out
  at the provider, or refresh a session past `--session-max-age`. A version of the rules is in effect from when it saw
  it, up to `--watch` (1m) later, and for a mounted ConfigMap a minute or so
  more; the rules before its first start are taken to be those it found
  then, unless `--rules-history` says how they were. It gives a firing its
  stones against every incident it has, so a firing just before a week
  starts can catch an incident in that week, where
  `lapilli verdict` over that week alone sees only the week's firings.
- It counts firings, and the notifications they became only where the alert
  manager sends them to `--notifications-listen`, or, from Alertmanager 0.33.0 on,
  its event recorder tells of them. Alertmanager's routing, grouping,
  inhibition and silences, and a Grafana notification policy, are read from
  their configuration by `lapilli verdict` alone (`--alertmanager-config`,
  `--grafana`), which works out who each firing reached; the numbers are
  worked out, not recorded, and what the model leaves out is listed in
  [Who a firing reached, worked out](notifications-worked-out.md). `lapilli
  serve` works them out too, for each run's hours, from the ledger's firings,
  beside the notifications it records; where only the model's numbers exist, a
  firing that paged no one says why, by what muted it. The recorder's mutes say
  when a silence or an inhibition kept a firing from a notification, and are
  kept; a firing routed nowhere still can't say so, and 0.33 and 0.34 name the
  alerts a notification says were muted by a hash alone, so only their own
  mute events say which.

- A notification's link ([firing-links.md](firing-links.md)) finds a
  firing by the alert's labels and start. One Lapilli's replay doesn't
  have, or starts more than two evaluations away, isn't found, and one not
  replayed yet isn't found until the next run. Until then "needed action"
  alone is kept: not "unrelated" or "This was real", which need the firing
  judged, and only from a link with `start=`: nothing from a group's link
  (`at=`), a cloud alarm's or one with no time, nor for a start more than
  five minutes ahead. A kept answer is attached only to a firing it ties
  exactly, and lapses when the run after the one that should have recorded
  it has gone by. A link sets 1,000 of a rule's firings beside its labels at
  most, and lists none past that. A cloud's fixed link doesn't say which of
  an alarm's firings it is about.

## Cloud alarms and other tools

- Alarms kept in a cloud's own monitoring are replayed only where they are
  written in PromQL (CloudWatch PromQL alarms, Google Cloud policies with a
  PromQL condition, Azure's Prometheus rule groups). The rest are judged from
  their history, with `--firings` or copied into `lapilli serve`, and have
  no change reviews, longer `for`s, near misses or room.
- Datadog's metric monitors are replayed by `lapilli verdict --datadog` and by
  `lapilli serve` (those it reads with `--alarms`, one source), not by a pull
  request's recipe or MCP, with no proposals of a change and no writes to
  Datadog. Only the plain query form is replayed, with `.as_count()` or
  `.as_rate()` or neither, `.rollup()`, `.fill()`, arithmetic and
  `default_zero()` of such metrics and numbers, `change()`, `pct_change()`
  and time shifts such as `week_before()` up to 31 days back, `top()` and its kin of one
  metric over up to 30 minutes (but for 13, 14 and 21 to 24), or an hour by `mean`,
  with a `.rollup()` or of an `.as_count()` (with a time shift, of a minute or more and
  over 30 minutes at most), and percentiles of
  distributions (a `percentile()` against a number alone, with no sweep, near
  misses or room; a `calendar_shift()` is read as
  24 hours a day, an hour off for a while after a time zone's clocks change), and how many
  values one had, `count:` and `count(v: v<=0.3):`; and composites of such
  monitors, read together, whose firings may be two minutes apart from Datadog's, and which don't fire
  while one of those monitors has had no data for a day, as Datadog's don't. Each
  monitor is evaluated at a second of the minute that Datadog doesn't say, and
  a replay on whole minutes: a firing may start
  or end a minute apart, and a short one, of a window of a minute or two that
  holds a part of a group's first or last minute, may be missed. An answer with two series whose tags come to
  the same labels fails the rule, as they can't be told apart. With
  `--compare`, a pull request's monitors decide how many requests a run makes:
  they are paced by `--datadog-max-rate`, by default half the rate limit
  Datadog's answers say, and only `--timeout` bounds the total, so set the rate
  lower where the organisation needs more of that limit. The replay was set
  beside one trial account's monitors, on metrics made for it, on 2026-12-22
  ([design](design/datadog.md#checked-on-an-account)). What points an
  evaluation reads isn't documented, so `avg` over a window is approximated, as
  is `new_host_delay`. The `sum` over a day of a group that pauses goes by which of its
  intervals Datadog's API still says were filled in
  ([design](design/datadog.md#the-interval-of-a-window)), and may be one too high for a
  pause where it no longer does. Downtimes, mutes and a person resolving a group aren't
  replayed (**a monitor under a downtime writes no events, so what the replay
  fires then isn't in its history**), and a group that stops reporting while
  firing stays firing unless its `on_missing_data` ends it, and the report says
  so: Datadog drops it from the
  monitor after 24 hours without data, or sooner for monitors with many groups,
  which wrote a recovery on that account for a monitor with `notify_by: ["*"]`
  alone
  ([cloud-alarms.md](cloud-alarms.md#datadogs-metric-monitors)).
- New Relic's static NRQL conditions are replayed by `lapilli verdict`
  ([verdict.md](verdict.md#new-relics-nrql-conditions)); anomaly and outlier
  conditions, predictive thresholds, sliding windows, the queries that can't
  be asked over the past and another account's data are listed, with why,
  and judged from their history, written by `recipes/firings/newrelic.sh`.
  A replay reads the data as New Relic keeps it now, by each point's own
  time, so it isn't what New Relic evaluated when points came late. `lapilli
  serve` reads and replays them too (`--alarms SOURCE=URL` with `--newrelic`
  and `--newrelic-key-file`); sweeps, near misses, the room of a catch,
  suggestions, change proposals and pull request backtests don't take these
  conditions yet, and the pages say so. With `--compare`, a pull request's
  conditions decide how many requests a run makes: they are paced by
  `--newrelic-requests`, by default 600 a minute, a fifth of what an account
  has, and only `--timeout` bounds the total.
- A condition's signals and incidents are held until its replay ends: at the
  default `--max-samples` one can still hold on the order of 1 GB of firings,
  and a lower `--max-samples` bounds it.
- Datadog's other monitors aren't read as rules at all: they are judged from
  their history only, as a cloud's alarms that aren't PromQL are, written by
  `recipes/firings/datadog.sh`.
- The recipes are checked against the answers each tool's documentation
  shows, not against real accounts, but for Datadog's and New Relic's: each, with
  its replay, was set beside one trial or free account's history once, on
  2026-12-22 ([Datadog](design/datadog.md#checked-on-an-account),
  [New Relic](design/newrelic.md#checked-on-an-account)).
- A CloudWatch PromQL alarm and a Google Cloud PromQL policy keep no series
  of what they fired: their replay is checked against their history only
  where it is copied in (or given with `--check-firings`), and CloudWatch's
  only as the alarm as a whole.

## Changes and pull requests

- An alert that reads a recording rule a change makes is replayed with that
  recording rule's query written into its own, on both sides of the
  comparison ([docs/design/recordingrules.md](design/recordingrules.md)).
  The query is worked out at the alert's own evaluation, where Prometheus
  reads what the recording rule last recorded, up to its interval earlier:
  a firing can start up to that interval sooner, before and after alike. A
  range over it is a subquery whose steps fall on whole multiples of the
  recording rule's interval since the epoch, not where its group is placed;
  so is a read of a group slower than five minutes, which Prometheus reads
  with gaps.
  A Grafana rule that reads one, and an alert reading a recording rule
  written in LogQL or kept in Grafana, are replayed against what was
  recorded, said under the recording rule.
- Changes are carried out on four paths: a pull request where the rule is
  kept in git, Grafana's API, a managed Prometheus ruler's API (Mimir,
  Cortex, Amazon's, Azure's), and a cloud's own alarms' API (CloudWatch,
  Azure Monitor, Google Cloud Monitoring, OCI Monitoring), none of the
  clouds' run against an account yet. An alarm that isn't PromQL gets no
  `for` or threshold from Lapilli (nothing could backtest it), and is
  never deleted from here. Which tool made an alarm isn't asked of a
  cloud's deployment records: its tags and `--changes-in` decide. A
  Grafana rule's threshold is changed by a person, in Grafana. Google Cloud's `Rules` resources are
  Kubernetes resources, changed by the git path. Nothing on a Mimir's or a
  Cortex's group says which tool keeps it, and no ruler has a condition on a
  write: a write landing between Lapilli's read and its own is found when
  the change is read back, and fails.
- Pull request backtests are checked end to end against a real Gitea and,
  for Gerrit, a real Gerrit 3.14 (in CI, not a required check); the recipes
  for GitHub, GitLab, Bitbucket Cloud and Azure DevOps against stand-ins for
  their APIs, as they document them, and `bitbucket-dc.sh` against a stand-in
  built from Atlassian's API descriptions (9.4, 9.5, 10.2 and 11.0), not
  against a real server. What only a real Data Center can confirm, and what
  the recipe does meanwhile: whether a token with repository read may comment
  and set statuses (a refusal is said in the job's log); which account a
  project or repository token comments as (`BITBUCKET_DC_USER_ID`, from the
  first comment); whether `INPROGRESS`, or no status, stops a merge under the
  required builds check (never `SUCCESSFUL` unless the job ends well); the
  characters a build status key may hold, the spaces, parentheses and `:` of
  `(into BRANCH)` (a refusal is said in the log); whether the marker line is
  hidden and how the tables show (the marker is found either way); the pull
  request page's link and the activities' order (the highest comment id is
  taken). Only the 11.0 description says an activity's comment fields
  (`commentAction`, `comment`); the recipe reads them as every version's.
  Gerrit's: how a report looks in its web UI, Gerrit Trigger's and Zuul's
  checkouts, Zuul's speculative merge (not taken as the change), and that no
  `copyCondition` carries the label's vote to another patch set (the
  recipe can't read it) aren't checked.
  Bitbucket Data Center has no ID token for serve: a plain one. Opening
  approved changes (`recipes/changes`) on Data Center is checked against the
  same kind of stand-in: whether a token needs repository write, and which
  account a project or repository token is (`BITBUCKET_DC_USER_ID`, else a
  pull request is taken as the recipe's own only once another is refused),
  aren't confirmed. On Gerrit it runs in CI against a real Gerrit; a
  proposal's `Change-Id` is made with the account's token, and a change of
  that `Change-Id` owned by another account, open or closed, makes the
  proposal fail, said on its page. A lookup that misses a change right after
  a run that stopped between pushing and telling Lapilli could follow a
  person's patch set with the recipe's own. A backtest's comment stops no
  merge by itself: a job stops one when it fails (`FAIL_MISSED`, an
  expectation broken) and sets a commit status (`STATUS`) a branch rule
  requires, GitHub's merge queue's (`merge_group`) on the merge group's
  head; never a GitHub check run ([pr-backtests.md](pr-backtests.md)).
  A GitLab merge train's pipeline is backtested only on a merge commit of
  the source branch's head, as GitLab's reference says it is: another is
  refused.
- The pull request watch ([recipes/watch](../recipes/watch))
  compares a pull request's head with its merge-base on the branch it goes
  into, never the host's merge: what the branch changed since isn't in the
  comparison, and a push to it starts no new backtest. It never backtests a
  fork's pull request, renders no rules, sets a status on a merge queue's
  group only where a repository names the branch in `QUEUES` (below), and
  hasn't been run against a real account.
- The doorbell (`lapilli hooks`, `serve.backtest.hooks`) and its chat command
  are written from each tool's and code host's documentation, read on
  2026-12-15, and tested with stand-ins: none has been run against a real
  GitHub, GitLab, Gitea or Forgejo, Bitbucket Cloud, Azure DevOps, Slack,
  Mattermost or Teams account. What only an account can confirm is marked
  in [pr-backtests.md](pr-backtests.md#the-doorbell-a-webhook-that-wakes-the-watch):
  the payload field that names a fork on Gitea, Forgejo and Bitbucket, the
  event a changed base sends on Gitea, Forgejo, Bitbucket and Azure DevOps,
  Azure DevOps' repository id with its resource details, Teams' answer
  being shown to the whole channel, and how Teams sends a link. A delivery
  that proves wrong costs time (`POLL`), never a wrong status. A wake lost
  (the doorbell restarted, the watch's ask failed) is a round late. A
  GitHub merge queue's `merge_group` delivery wakes a repository that has
  `QUEUES`. On a cluster
  whose network doesn't enforce NetworkPolicy, `/wakes` is open to the
  cluster: someone there could delay a wake to the next round and learn
  which watched repositories had a delivery.
- The watch's merge queue (`QUEUES`, GitHub only) is written from GitHub's
  documentation, read on 2026-12-15, tested with a stand-in, and run on
  2026-12-16 against a queue of a public repository made for it, with a
  person's token (not an App's), the watch beside `lapilli serve` and a
  Prometheus. Seen there: a commit status the watch set counts as the
  queue's required check (three groups backtested and merged at once); an
  entry's `headCommit` is its ref's commit at every position, and its
  `baseCommit` the group ahead's head (the branch's commit for the first),
  the sha in the ref's name and the parent of the group's commit; a pull
  request taken out of the queue has its ref deleted, and queued again on
  the same base gets a ref of the same name at a new commit;
  `checkResponseTimeout` is answered in seconds, not the minutes GitHub's
  reference says; and `matching-refs` answered 120 refs at once, with no
  `Link` header. Anyone who may push can make a branch under
  `gh-readonly-queue/` (by `git push` and by REST), but not move a queued
  group's: the watch takes, of the refs at an entry's head, GitHub's, named
  for the entry's base, and a ref someone made for a queued pull request,
  at another commit, didn't keep that group from running. Refs of no entry
  are left after a merge, as one more public queue had them on 2026-12-15.
  Still to confirm: that GraphQL's `mergeQueue` is read with an App's Merge
  queues (read) permission, and the doorbell's `merge_group` delivery (only
  a wake). The watch still reads the first answer of `matching-refs` only,
  an answer with a `Link` header whose `rel="next"` a failed ask. A pull request whose head is a listed group's head is left out
  of the watch's pull requests (counted, logged by number), never the group:
  leaving the group out would let a pusher stall the queue. The Ingress's
  `proxy-body-size` advice (32m, above the 25 MB GitHub and GitLab document)
  is from their documentation and not run against a real Ingress.
  The watch judges a group's head against the entry's `baseCommit`: if GitHub
  means another base, the change judged is more or fewer pull requests than
  a CI job's, never another history, and with "Only merge non-failing pull
  requests" on a pull request merges only once its own group passed. The
  watch backtests a fork's pull request in a group, as the CI recipe does
  once someone who may merge queued it. A group the queue removes (a
  timeout, a dequeue) isn't read from the `destroyed` event: its run is
  cancelled once its ref has been gone from two lists in a row.
- On other CI runners, pull request backtests are tested end to end on a
  real Jenkins with the Gitea plugin alone. Buildkite, CircleCI, TeamCity,
  Google Cloud Build, AWS CodeBuild and Tekton, Jenkins' other branch
  sources, and Buildkite's and CircleCI's ID tokens are written from their
  documentation and tested with stand-ins, not on real accounts. Jenkins'
  own ID tokens, TeamCity's, and the identity tokens of a cloud's or a
  Kubernetes cluster aren't taken by `lapilli serve`: a plain token there
  ([docs/design/runners.md](design/runners.md)).
- A pull request is opened only for a file in the repository that is the
  document Lapilli read. A rule file mounted from a ConfigMap whose manifest
  is what git holds, rules rendered from a chart without the recipe's
  `RENDER`, and rules read back from a cluster get a diff for a person
  instead.
- With `RENDER`, a `for` or a threshold alone is written for a rendered rule,
  where its template reads it as one values key (no functions, no subchart
  templates, no `index`), and only for a rule `lapilli serve` read as a
  document: one read with `--loaded-rules` is for a person. A `for` written as text in a template is written
  only with `RENDER_TEMPLATES`, when a line that is `for:` and that one
  duration sets it (not a variable, a helper, a value or a flow mapping),
  and not in a subchart. A threshold in a template is never written.
- With Kustomize (`RENDER_PATCHES`), a place is written only when it alone
  changes what is built; nothing is added (no key, no patch); a rule file
  packed by `configMapGenerator` isn't written through the render, as its
  name hash changes; and a file with YAML aliases, or with more than 20
  places that write the field, isn't read.
- Only the environments the recipe is given (`RENDER`, or `RENDER_1` and on)
  are rendered and compared. An environment you didn't give that reads the
  same file changes too, its rule of the same name included, without being
  seen or listed.
- A rule held as data in values (`toYaml`) is written only when one mapping
  reads as it renders, and only if it writes the field itself. `dig` is
  traced only where the chart's templates are in the repository: not in a
  chart `RENDER` pulls, or a subchart.