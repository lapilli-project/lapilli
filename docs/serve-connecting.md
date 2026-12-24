# Connecting lapilli serve

What `lapilli serve` works with: backtests for pull requests, New Relic's
conditions and Datadog's monitors, firings another system recorded, and a
tracker's tasks. What it does with the rules is in
[Keep judging](serve.md).

## Pull request backtests

A CI job can backtest a pull request's rules through serve, with serve's
access to the history and its record, and post the same comment
`lapilli verdict --compare --changed-only --markdown` writes: no metric
credential in CI, the incidents and impact windows serve keeps judging the
firings, and one quota for both (docs/design/backtests.md). Off unless
given:

```sh
lapilli serve --rules rules/ --prometheus http://prometheus:9090 --max-rate 2 \
  --backtest-listen :8084 --backtest-trust /etc/lapilli/backtest/trust.yaml
```

### The port and who may ask

The port takes `POST /v1/backtests`, and `GET` and `DELETE
/v1/backtests/{id}`, and nothing else (the API is in
[docs/design/backtests.md](design/backtests.md), "Flags and API").
[recipes/backtest](../recipes/backtest) sends it the rules in its serve
mode (`LAPILLI_SERVE`, and the action's `serve-url` and `audience`),
reads the report back, and posts it as its own. The trust
file says who may ask, each entry
a CI's issuer of ID tokens or a plain token, and is read at start: one
that can't be used stops serve from starting.

```yaml
trust:
  - name: alerts                 # what the log, /metrics and Run history call it
    issuer: https://token.actions.githubusercontent.com
    audience: https://lapilli-ci.example.com
    claims:                      # each exactly this, as a string
      repository_id: ["123456789"]
      event_name: pull_request
    days: 14                     # the most one of its backtests replays
    hourly: 30                   # backtests it may start in an hour
  - name: monitoring-gitlab
    issuer: https://gitlab.example.com
    ci: gitlab                   # known from the issuer for gitlab.com
    audience: https://lapilli-ci.example.com
    claims:
      project_id: "42"
      pipeline_source: merge_request_event
  - name: monitoring-bitbucket
    issuer: https://api.bitbucket.org/2.0/workspaces/example/pipelines-config/identity/oidc
    audience: https://lapilli-ci.example.com
    claims:                      # as Bitbucket writes them, in braces
      repositoryUuid: "{1a2b3c4d-2222-4333-8444-5555555555ee}"
      workspaceUuid: "{4b1d9c2e-7a3f-4e5b-8c6d-0e1f2a3b4c5d}"
  - name: monitoring-azure
    token_file: /etc/lapilli/backtest/azure-token   # 32 characters at least
```

- **An ID token** is checked as a bearer token of `--oidc-issuer` is: its
  signature, by a key of the issuer's (from its discovery document's JWKS
  at the issuer's own origin, or `jwks_url`), by an algorithm of a key
  pair, never `none` or HMAC, and an RSA key of 2048 to 4096 bits; `aud`
  the entry's `audience` and nothing beside it (but, of a Bitbucket
  entry's, its workspace's own, below); `exp` and `nbf`; `iat`
  within the last hour, whatever `exp` says; each claim pinned exactly,
  a string as it is, an integer by its decimal. `jti`, or with none (as
  Forgejo's) the hash of what it says as it was signed, never how it was
  written, starts one backtest, with the body it first came with: sent
  again, with that body or another, 409, its body unread and no key given
  again (two at once, the first not yet kept when the second was read: the
  same body is answered with the same backtest, 200, without its key).
- **The audience** is required, and should be the port's URL. GitHub's
  default (the repository owner's URL), Bitbucket's (a workspace's,
  `ari:cloud:bitbucket:...`), one at the issuer's own origin, `sigstore`,
  and the audiences of AWS STS, Microsoft Entra's token exchange and
  Google Cloud's workload identity federation are refused: a token made
  for one of them could be sent here, or one made here sent there.
- **Pins.** For GitHub Actions (`ci: github`, known from its issuer, an
  enterprise's on GitHub Enterprise Cloud, `.../<slug>`, and GitHub
  Enterprise Server's, `https://HOST/_services/token`), Forgejo Actions 16
  or later, whose tokens carry `repository_id` (`ci: forgejo`, known from
  an issuer ending in `/api/actions`), and GitLab CI (`ci: gitlab`, known
  for `https://gitlab.com`, given for a GitLab of one's own), the entry must pin the
  repository's id (`repository_id`, or GitLab's `project_id`), which may be
  a list, one of them enough; and the event, `event_name` (GitLab's
  `pipeline_source`), to `pull_request` or `push` (`merge_request_event`
  or `push`): another can run a fork's pull request in the repository's
  own context. GitHub's may be `merge_group` too, a merge queue's run,
  taken only of an entry that names it, one of its own beside the pull
  requests': a group holds what someone who may write to the repository
  queued, a fork's pull request among them, run with an ID token in the
  repository's own context ([pr-backtests.md](pr-backtests.md#a-merge-queue)). For Bitbucket Pipelines (`ci: bitbucket`, known from its
  issuer, a workspace's,
  `https://api.bitbucket.org/2.0/workspaces/WORKSPACE/pipelines-config/identity/oidc`),
  the entry pins `repositoryUuid`, which may be a list, and
  `workspaceUuid`, each lowercase in braces as Bitbucket writes them, and
  no event, as its tokens say none. Every other pin is one value,
  `repository_owner_id` among them, which narrows, never replaces, the
  repository's. An issuer known
  neither by its URL nor by `ci:` must pin `sub` and the event, one value
  each, or serve doesn't start; and under every issuer, an event pinned
  is one of those, never `pull_request_target`, `workflow_run` or
  `schedule`.
- **Forks.** A fork's pull request isn't backtested because its CI gives
  its run no token, not because of a pin: a run of a fork's pull request
  in the repository carries the repository's own `repository_id`, as a
  branch's does. GitHub gives a fork's `pull_request` run a read-only token
  and no ID token, unless, on a private repository, "Send write tokens to
  workflows from pull requests" is on: then a fork's run gets one no claim
  tells from the repository's own. Keep that setting off; a workflow's
  `if:` keeps no one out, as the pull request can change it. Forgejo's
  reference says `enable-openid-connect` "is disabled for `pull_request`
  events from forked repositories". GitLab names a fork's merge request by
  the fork's own project (`project_id`), which the entry doesn't pin.
  Bitbucket says "Pull requests from a forked repository don't trigger the
  pipeline"; a fork's own pipelines run in the fork, another
  `repositoryUuid`, and, in another workspace, under another issuer.
- **Bitbucket's audiences.** Bitbucket puts its workspace's own audience
  (`ari:cloud:bitbucket::workspace/UUID`) in every token, beside what the
  step asks for under `oidc: audiences:`. A Bitbucket entry takes a token
  naming its `audience` alone or beside that of the workspace it pins,
  and nothing else: never a third. Such a token is one any service that
  trusts the workspace's own audience takes too, so the step that asks
  for serve's audience asks for no other, and serve is reached over TLS;
  and the other services that trust the workspace (an AWS role made as
  Bitbucket's guide makes it, and the like) should trust an audience of
  their own, which the steps that need them ask for under `oidc:
  audiences:`, rather than the workspace's: a token serve is sent is then
  of no use to them.
  Its token has no `jti`: it is known by what it says, as Forgejo's is.
  It names no pull request, so a Bitbucket backtest takes no other's
  place.
- **A plain token**, for a CI with no ID token serve takes (Azure
  Pipelines, whose token is issued by the Microsoft Entra tenant, an
  issuer every app of it shares; Gitea; Jenkins), is read
  for each request, and refused while it is the same as
  another token serve takes. It is a long-lived secret: whoever holds it
  backtests as that entry until it is rotated.

### The queue and its share of the rate

The replica that leads runs the queue, one backtest at a time, beside the
runs and not in them, the oldest of the entry that started one least
lately first. While it runs one, its share of `--max-rate`
(`--backtest-share`, a quarter by default) is kept for it: the runs ask at
the rest, and the lane at its share, which nothing else takes, so the two
never pass the rate together; once it runs none, the runs have the whole
rate again. Without `--max-rate`, a quarter of `--parallel` at once, one
at least. A backtest that couldn't finish within `--backtest-timeout` at
its share is refused before it waits, saying how many requests it needs
and what period would fit. An entry's `hourly` is taken before the body is
read. What can be told without the body is refused before it is read: the
queue with no room for the entry, the reads full, the ledger not ready,
each its hour given back; and a token that started a backtest already
(409, whatever body it comes with: no key is given twice), which keeps its
hour (since 0.63.2), as its job has its backtest. Once the body is read, a
request refused keeps its hour: what it cost to read and check is what
`hourly` bounds. An entry has one body read at a time, two of all
entries at once, each within 5 seconds of its headers. 20 wait at most
(`--backtest-queue`), 3 of an entry, one of a pull request the token's
`ref` names (a newer commit's takes the place of the one waiting for the
same repository, by the repository's id as the token says it, since
0.69.2: renamed meanwhile, it is still itself; a number the job said takes
none's: GitLab's ID token names a merge request's
source branch, not its number, and Bitbucket's no pull request, so their
backtests don't take each other's place; a GitHub merge queue's group, by
its token's `ref`, the queue's, of the same repository, branch and pull
request, a group the queue built again, never a pull request's own; and
only one of another commit, and on GitHub, of the same workflow, of an
earlier run of it, by the token's `run_number`, so that two jobs of one
run never take each other's place, nor a run that asks late a newer
one's); past them, 429 with
`Retry-After`. One the leader stopped while running is run again by the
next, twice at most. A job reads its backtest by its id and key, told from
the keys each replica holds: those it queued, and the ledger's, listed one
at a time, a second apart at least. A pair known is read, whatever else
comes from the job's address, which behind an ingress is everyone's. A
pair not known waits up to 2 seconds for a listing begun after it came, so
that a backtest queued through another replica is found on its first poll,
and is a 404 if still not known; 20 of an address wait at once, one more
each second, and past them one is a 503 with `Retry-After` at once, and a
listing begun, so that the job's next poll finds its backtest. 4,096
addresses are kept so, and as many backtests' reads: past them, only
those whose waits are all back are let go, and while none can be, one not
kept is answered as one past its own (since 0.63.2; before, all were let
go at once). One that
guesses reads no backtest's row, and the ledger is listed a second apart
at least, however many guess. With replicas, the queue and each entry's
hour are the ledger's: any replica takes a backtest and answers for it.

### What a pull request's rules may read

What the pull request's PromQL can do: it runs as range queries, with
serve's access, so it can read whatever that access reads, a count at a
time in the firings the comment says. Give serve's history credential what
the rules need and no more. The port takes rules in Prometheus's format;
Grafana-managed rules, as `--rules` reads a provisioning file, only on the
data sources the rules serve runs read already: each of a rule's queries
names, by its uid exactly, a data source whose queries a rule in effect's
replay asks, and asks it as that rule does (PromQL of `--prometheus`, or
LogQL through `--grafana`'s data source proxy, or `--loki` without it),
never one of Grafana's own (`grafana`, `-- Mixed --`, `-- Dashboard --`),
so that a pull request makes serve read nothing with its credentials that
it doesn't read for its own rules; and a Loki ruler's rules, from a file
the job marks as one (`"loki": true`, the recipes' `LOKI_PATHS`), only
where serve has `--loki` and its rules in effect hold one, asked with
serve's tenant. A rule refused for what it reads is said to read "a data
source no rule in effect reads", whatever why, naming nothing of serve's.
50 that differ at most, a `for` or `keep_firing_for` of 48 hours and
a group interval of an hour at most; each selector one metric's, by its
name (`{job="api"}` and `{__name__=~"..."}` are refused, and so is a
selector named for a word of PromQL that is an operator or a modifier:
`or`, `and`, `unless`, `by`, `without`, `on`, `ignoring`, `group_left`,
`group_right`, `bool`, `offset`, `bitand`, `bitor`, `bitxor`, `atan2`,
`anchored`, `smoothed`, `inf`, `nan`); what a rule
reads back, its range and offset added to those of every subquery around
them and its group's `query_offset`, 8 days at most in all (`rate(x[1d] offset 7d)` fits,
`rate(x[7d] offset 7d)` doesn't); a subquery of 11,000 points at most, its
step written in it (`[1d:1m]`, not `[1d:]`: without one, Prometheus steps
at its evaluation interval, which Lapilli doesn't know, so the points
can't be counted; add the step); ranges and offsets written as durations;
and no `@`; no `info()`, which reads `target_info` beside what it names
(since 0.63.2); comments read past, as Prometheus does; PromQL that every
history `--prometheus` takes reads alike (since 0.63.2): outside its
strings, ASCII names, numbers and durations as Prometheus writes them,
operators and brackets alone, no `\r`, an `offset` or `@` right after a
selector, a range or a subquery, no `\` in a label's name in quotes, and
none of MetricsQL's own (`WITH`, `or` in a selector's braces,
`keep_metric_names`), which VictoriaMetrics would read past the bounds; each range query with a timeout of a minute; days 1 to
14, and the entry's `days`. A Grafana rule has 8 queries of data sources
and 16 queries and expressions at most, each query's `relativeTimeRange`
8 days back at most, and each query the replay asks held as a rule's, its
relativeTimeRange's end added to what it reads back, and for a data source
query a day more, as the replay asks it over the day before when it
returns nothing (since 0.63.2), and in PromQL a group's interval of 8
seconds at least, as that day is a subquery at it. A query in LogQL is
a metric query, never one of log lines; each stream selector names its
streams by a label matched with `=` to a value (`{app=~".+"}` alone is
refused); a range with its offset reaches 8 days back at most, with no
subquery and no `@`. The lane asks a Loki through a client of its own, at
its share of that Loki's rate, kept for it while a backtest asking that
Loki runs, and gives up on each request after a minute (since 0.63.2), as
a Prometheus is told to. What it learns comes a bit at a time, as a rule
fires or doesn't: an entry's `hourly` is what bounds how fast. Keep it as
low as the pull requests need; a day's cap, of the rules that differ
times the backtests, is the `hourly` times 24 times 50 at most. `hourly`
bounds what an entry costs the runs too: the share is kept for the lane
for the whole of each backtest, so one entry asking back to back can hold
serve's runs at three quarters of `--max-rate` (at the default share) for
as long as its backtests last, and a backtest whose queries hang keeps the
share while asking little, until `--backtest-timeout`. The lane asks a
quarter of `--parallel` at once: with a high `--max-rate` and a history
that answers slowly, it asks fewer a second than its share, and a
backtest the port counted as fitting in `--backtest-timeout` can run out
of it, which the comment says.

### What the comment holds

The comment's heading says lapilli serve's record judged it. It holds the
rules' names and labels as the pull request wrote them, the counts, and
the incidents the change catches differently, by their ids: their titles,
written in a tracker, only for an entry that says `incident_titles:
true`. With `by_week` in the request (the recipes' `BY_WEEK`) it also
holds the comparison cut by week, folded, and the JSON `by_week`; with
`intervals` (`INTERVALS`) each precision has its range, and the JSON
`precision_interval` ([pull request backtests](pr-backtests.md#week-by-week-and-ranges-in-the-comment)); with `room` (`ROOM`) it says which catches the change keeps with little room now, and the JSON has `rooms`: of each, the rule's own `for` and numbers, the one step tried and whether a replay with it still caught the incident, and nothing of how far the history says it could go (no value a series had, no label of one, no length of a stretch) ([compare.md](compare.md#still-caught-with-little-room-now)); with `fail_room` (`FAIL_ROOM`, with `room`) the recipe fails the job on a row of them that is new, and serve fails nothing; with `incident` (`INCIDENT`) the period is that one incident's hours (as `lapilli verdict --incident` takes them), only the rules that differ are replayed, the rules left alone being on both sides as serve's record has them (replayed where it can't settle the incident), with how soon each caught it, or, where that isn't known, only the catches of the rules that differ being shown and said so, and the comment has the section "ID with this change" and the JSON `incident_change` (nothing of other incidents in its hours, nor where they end): serve answers for an incident it counts, within the days the entry backtests, and says "lapilli serve has no such incident within the days this entry backtests" in the same words for any other, and it goes with none of `room`, `sweep`, `by_week` and `intervals`; with `sweep` (`SWEEP`) it sweeps the numbers around the rules the change tunes, three at most, a Grafana rule's every number with every `for` with `sweep_grid` (`SWEEP=grid`), and the JSON has `sweeps`: a table of counts judged from firings (firings, black stones, incidents caught, the median delay) for each, and no value the history answered. What room looks at counts toward the 50 rules a backtest replays too, with the rules that differ (a rule looked at counts one, and one more for each of its numbers, those it reads and those it replays, the dearer of its two versions), first, and what doesn't fit is left out and said as cut, in the comment and as `rooms_cut`, not as time; a `for` one step longer than the 48 hours a request has isn't tried, and is not little room. With `--rooms=false` a request's `room`, and MCP's `compare` with `room`, look at none and say so (`rooms.off`). The pairs a sweep tries count toward them, with the rules that differ and the room: the pairs nearest the change are kept, the change and the rule before always, the rest left out and said, and with no room for two pairs, or under a minute of the half of the time left after the incidents and the room, none is swept, said as cut ([compare.md](compare.md#the-numbers-around-a-change)). Once any change has been measured, it ends with a line of how many
came out as predicted, how many fired more and how many fewer (counts: no
rule, no incident; the JSON has them as `track_record`). No label of a series a rule read, no word of what the history
answered, nothing of where it is; the JSON leaves out each side's
incidents, the thresholds and hours it was judged by, and the impact
signals. The Run history page
lists each backtest (when, the entry, the repository, the rules that
differ, the requests, how long, how it ended; no rule's name), and
`/metrics` has `lapilli_serve_backtests_total{trust,result}` and
`lapilli_serve_backtests_waiting{trust}`. A backtest is kept a day after it
ends, 200 at most. In the chart, `serve.backtest`
([its README](../charts/lapilli/README.md)).

## New Relic's conditions

With `--alarms SOURCE=URL` of a New Relic account's NerdGraph (the URL
`--newrelic` has), `--newrelic URL` and `--newrelic-key-file FILE`, `lapilli
serve` reads the account's NRQL alert conditions every `--alarms-every` and
replays the static ones in its runs, as `lapilli verdict` does
([verdict.md](verdict.md#new-relics-nrql-conditions)). It needs no
`--prometheus` for them alone. A key file that is missing, or holds no key,
stops serve at its start; so does a URL that isn't NerdGraph's. Only
queries are sent, five at a time and at most `--newrelic-requests` a minute
(600 unless given), within `--timeout`. A condition's anomaly, outlier and
other kinds Lapilli doesn't replay are listed with why, and judged from
their history when it is copied in under the source (`newrelic.sh`, tied by
`alarm_id` and `severity`, as in [cloud-alarms.md](cloud-alarms.md)).

The pages, the board, the digest, `/metrics` and the API take these rules
as any replayed rule. Sweeps, near misses, the room of a catch, suggestions
and a change proposal for one say "Not yet for New Relic's conditions" and
send New Relic nothing; a condition is never written. In the chart:
`newrelic.url` and `newrelic.tokenSecret`.

## Datadog's monitors

With `--alarms SOURCE=https://api.SITE`, `--datadog` of the same site and its
key files (`--datadog-api-key-file` with `--datadog-app-key-file`, or
`--datadog-token-file`), `lapilli serve` reads the site's metric monitors
every `--alarms-every` and replays them in its runs, as `lapilli verdict`
does ([cloud-alarms.md](cloud-alarms.md#datadogs-metric-monitors)). It needs
no `--prometheus` for them alone, and takes one such source. The application
key needs `monitors_read` beside `metrics_read` and `timeseries_query`. A key
file that is missing, or holds no key, stops serve at its start; the files
are read again for each request, so a rotated key is picked up. Only reads are
sent: nothing is written to Datadog.

Of each monitor the ledger keeps what the replay reads (its ID, name, type,
query, message, tags, priority and the options that change how it is
evaluated), so who made it, its state and its downtimes are not kept, and
don't make a new version of the rules. A monitor that isn't replayed is one
rule with its history when that is copied in under the source (`datadog.sh`,
tied by `alarm_id`), which is then its record. One that is replayed is judged
by its replay.

The runs ask Datadog, for each replayed monitor, its query over the hours
replayed and the day before them, two requests, and two counts of how often its
groups report: four requests a run, so about 96 a day at `--every 1h`, and each metric's type once a day; one
with `.as_count()` or `.as_rate()` needs no counts, half of that. One of
arithmetic, or with `.fill()` or `default_zero()`, asks for each metric in it one request where
nothing is filled in, as with those, and two where it is, and at most as many again for the day read before the hours; so does one with
`.rollup()`, and one or two requests more where an interval may not be over at
an evaluation, as one of 5 minutes. `change()` and `pct_change()` read each
metric twice, now and as it was, so twice as many, and so does arithmetic of a
metric and its `week_before()` or another time shift. A `percentile()` asks for
three things and one for each of its thresholds, each in two requests, so 192 to
336 a day, and more with an evaluation delay that isn't whole minutes.
Monitors of one query share them, and a composite asks for nothing its monitors
don't, but where a metric reports seldom, whose points are read again for it. The list is read 100 monitors at a
time; a read that runs out of time goes on from there at the next. So 50 monitors are about 5,000 requests a day and 200 about 19,700,
or 820 an hour, which is more than the 600 an hour asked for while Datadog's
answers say no limit. `lapilli preflight` counts them for your monitors.

A firing goes on until the monitor recovers, however many runs ago it began: a
run takes the firings still on from the ledger. When Datadog is too slow for a
run to finish within `--timeout`, a run over days is cut to 6 hours at the
shortest where the other rules finish, and to `--every` where there are only
monitors. The monitors left over are replayed by a later run from where they
were missed, for up to a week; past that, the hours before are given up. When
that happens run after run, raise `--timeout`, or `--datadog-max-rate` as far
as the organisation's limit allows.

The pages, the board, the digest, `/metrics` and the API take these rules as
any replayed rule, sweeps of the threshold, near misses and the room of a
catch included (but not for a `percentile()`, whose values aren't known). Nothing proposes a change to a monitor, and one asked for is
refused: "Not yet for Datadog's monitors: a change to one is made in Datadog,
and its backtest isn't run." A pull request's backtest and MCP don't read
monitors yet, and monitors among `--rules` files are not read by serve. In the
chart: `datadog.url` with `datadog.keysSecret` or `datadog.tokenSecret`, and
`datadog.maxRate`.

## Firings recorded elsewhere

A cloud's own alarms that aren't written in PromQL can't be replayed, but
what they fired can be kept and judged with the rest. With
`--firings-token-file FILE`, the port `--jobs-listen` opens takes
firings too, from a job holding that token, its own: a token that may copy
incidents can't write firings, and the reverse, and neither may be the
notifications token, which alert managers keep in webhook URLs.

```sh
export SINCE=2026-11-08T00:00:00Z UNTIL=2026-11-09T00:00:00Z
recipes/firings/cloudwatch.sh > firings.jsonl &&
  LAPILLI_TOKEN_FILE=firings-token recipes/firings/put.sh http://lapilli:8082 cloudwatch-prod < firings.jsonl
```

`put.sh` sends them as `PUT /api/v1/firings/SOURCE?from=&to=`, one a line
as `--firings` reads them. The source is a name the job picks
(`cloudwatch-prod`, `azure-shared`), and the period replaces: the source's
firings that start in `[from, to)` are those sent, the way a run replaces
the firings that start in its period. Sent again as they are, nothing
changes and nothing is judged again, so a job can send the last day every
hour, and everything the cloud keeps every week, which ends the alarms that
were still on. A firing without an end is still on until one is sent with
its end. A write is 31 days, 16 MB and 100,000 firings at most, nothing in
it starts or ends more than an hour ahead of lapilli's clock, and names have
no character that doesn't show. The ledger keeps 50 sources, 5,000 rules
from each and 20,000 from all, and 500,000 alerts from each; alerts with no
firing left go with `--keep`. The token writes twenty periods at once, for a
first copy of what the cloud keeps, then one each five seconds. A write
judges again as far as a period past its period: an alert's next firing
after one that ran on longer is judged again when a write or a run reaches
it.

Such a rule is named as its source names it, and told apart when another
rule has the name (`checkout-5xx [cloudwatch-prod]`); a replayed rule that
comes later takes the name. Its firings are judged as any are, beside the
replayed rules: stones, precision, what it adds, incidents written down
later, teams, hours, quiet windows, tasks, the digests, `/metrics` and the
agent's reading tools. What needs a rule's condition stays with the
replayed ones: change reviews, longer `for`s, near misses, `compare`. Its
page says where it was recorded and why. The Run history page lists the
sources,
`/api/v1/sources` has them, and `/metrics` has
`lapilli_serve_source_last_timestamp_seconds{source}`, so an alert can say
when a job stopped copying. Lapilli says so itself, too: a source nothing has
been copied in from for `--source-quiet` (26 hours unless given; give a
weekly job's 8d) is told of once, to the webhook and, with `--notify-slack`,
to Slack. The weekly digest says which sources firings were copied in from,
how many each brought that week, and which has gone quiet.

Grafana's own history is copied in by `lapilli serve` itself. With
`--grafana`, each rule it holds that can't be replayed is judged from what
Grafana's alert state history says it fired (as
[`lapilli verdict`](verdict.md) judges it): each round, after the runs,
the history up to where they got is copied in under the source `grafana`,
a day a write, the `--settle` before each written again. The rule and its
history are one rule, under the rule's name, as a cloud's alarm read with
`--alarms` and its history are: its page says so, and its record is what
the copies cover. No job may write to `grafana`: the port refuses it. A
day the history can't be read for (refused, more than is read at once, or
no longer kept) is left a gap, logged, never taken for a quiet day, and
the copy goes on. A rule the history can't say all of (another rule of its
title, changes of it passed over, a firing a write can't hold) is left out
of the day alone: the other rules' day is written, and the rule has no
record for the period, on its page and wherever its record is read, also
once it is judged again;
`--grafana-history=false` turns it off
([docs/design/grafanajudged.md](design/grafanajudged.md)).

### Backtests that search Elasticsearch or OpenSearch

A rule judged from Grafana's history can't be backtested from it. With
`--grafana-searches N`, one on an Elasticsearch or OpenSearch data source
([what is replayed](verdict.md#grafana-rules-on-elasticsearch-and-opensearch))
is, when you or your agent ask: a sweep, a proposed threshold or `for`, the
backtest made again when it is approved, an incident's backtest, and a
[pull request's](pr-backtests.md#through-lapilli-serve). `--grafana` must be https or a
loopback address, and the token needs `datasources:query` (a Viewer's has
it). The runs never search, so the rule is judged from Grafana's history as
before, and its page says so.

- `N` is the most searches of one backtest, and
  `--grafana-searches-per-rule` (default 11,520) the most of one rule in it.
  Both sides of a comparison read the same answers.
- serve backtests up to twelve weeks. When that is more than the caps hold,
  the period is shortened to its last whole days, and the page and the API
  say to how many and by which flag. When not one day fits, it is refused
  with the numbers.
- A backtest whose search fails, or whose data source or Grafana's settings
  can't be read, is refused: nothing is proposed on it. An approved change is
  refused when its search fails too; when Grafana couldn't be read it waits
  for the next round, and its page, its history and the API say so.
- An incident's backtest searches the rules in effect over the incident's
  hours, and all share `N`. It takes first the rules that Grafana's history
  has a firing of that agrees with the incident, from the longest lead before
  it to its end. Then come the rules whose own labels agree with the
  incident's, then those whose labels say nothing, then those whose labels
  contradict it. Each group keeps the rules' order.
- One past a cap, or all of them when Grafana can't be read, is listed as not
  replayed, as without the flag. One whose search failed, or that the time
  ran out for, is too, and says so.
- It searches for about 12 seconds in all. `--grafana-searches-time` gives it
  from 1 to 60 seconds, never past `--timeout`. A sign-in proxy or an ingress
  in front may give up on a request sooner. One comparison runs at a time, so
  others wait or are refused meanwhile.
- The page and the agent's answer say how many rules were searched, how many
  weren't for each cap, and how many the time ran out for. No room is worked
  out for them. A rule that shares its name with another, alike in group and
  labels too, is left as it is: their firings couldn't be told apart. A
  backtest of an incident with a change still takes
  Prometheus rules alone.
- A pull request's backtest searches only what the rules in effect already
  search, and leaves a rule out rather than shorten the period
  ([pr-backtests.md](pr-backtests.md#through-lapilli-serve)).
- The bullets above on refusing and shortening are of a sweep and a proposal.
- The period ends where the copies of Grafana's history of the rule end, when
  that is up to a day before where it would end.
- Beside it: how many firings the replay of the rule as it is found, and how
  many Grafana's history has on at any time in the same period, when the
  history was copied in over all of it: not when the last copy is more than a
  day old. The replay reads what the index holds now.
- A new `for` is written as any Grafana rule's is, after approval and only if
  the rule is as it was backtested. A threshold of a Grafana rule is changed
  by a person, in Grafana.
- In the chart, `grafanaSearches`, `grafanaSearchesPerRule` and
  `serve.grafanaSearchesTime`.

With the firings token, `--rules` and `--prometheus` are optional: a team
with only cloud alarms runs `lapilli serve --jobs-listen :8082
--firings-token-file FILE`, nothing is replayed, and what comes in is
judged as it comes. `--impact` still needs `--prometheus`. In the chart,
`serve.firings.tokenSecret` names the Secret.

`lapilli serve -h` lists the rest: how often to run (`--every`), how far to
replay on the first start (`--backfill`, 28 days) and how long to keep
firings (`--keep`, 400 days).

## Tasks kept in step with a tracker

A task says who does what by when; the work is tracked where the team tracks
the rest. With `--tasks-token-file FILE`, the port `--jobs-listen` opens
lets a job holding that token, its own, read tasks and set their link and
status, and nothing else. [recipes/trackers](../recipes/trackers) has a script
for each of GitHub, GitLab, Jira Cloud, Jira Data Center, Linear, Azure Boards, Shortcut and YouTrack, alike: each run makes an issue
for each open task without one, with a link back to the task's page, and
puts the issue's URL on the task; then a task whose issue was closed is
closed, `done` or `dropped` as the issue was, and one closed that way is
opened again with its issue. With `CLOSE_ISSUES=true`, an issue whose task
someone closed in Lapilli is closed too, unless the issue changed since.
Only issues the script's own account made for a task are taken for it,
followed or closed, by the marker line the script ends them with: anyone
may write a task's marker in an issue, or in a task's text, and an editor
may link a task to any issue. Who closed a task, and when, comes from who
set its status (`status_by`, below), not from whoever last edited it. A
task the tracker refuses is said and skipped, and the run fails once the
rest are done; one whose issue was deleted is said and left as it is. A
GitHub App's or Actions' token can't say who it is: set `GITHUB_LOGIN`
(`NAME[bot]`). With `COMMENTS=true`, comments are kept in step too, both
ways, each once: people's comments on a task are posted to its issue,
quoted, and the issue's comments copied to the task, shown as the
tracker's, with the token's `GET` and `POST /api/v1/tasks/{id}/comments`;
an edit after that is followed, either way, by when each was last changed,
and a deletion isn't.

```sh
GITHUB_REPO=example/alerts GITHUB_TOKEN_FILE=gh-token \
  LAPILLI_TOKEN_FILE=tasks-token recipes/trackers/github.sh http://lapilli:8082
```

The job reads tasks with `GET /api/v1/tasks?linked=&status=&updated_after=&after=&limit=`
(`updated_after`, an RFC 3339 time, leaves out the tasks not changed since),
each with `status_by` and `status_at`: who set the status it has, and when,
as the changes kept say (a later edit of anything else doesn't count;
neither is given once the change that set it is pruned). A
link is an `https` URL of 2,048 characters at most, set once; the page
shows it with `rel="noopener noreferrer"`. The token can't make, delete or
retitle a task, read anything else, or hold the same value as another token.
What it writes is noted as `tasks-token` and isn't counted as anyone's use.
In the chart, `serve.trackers` names its Secret and, with `tracker`, runs the
script as a CronJob.

## Copying incidents and opening pull requests from the chart

The recipes that feed and act for `lapilli serve` are shell scripts, and
Lapilli's own image has no shell, so the chart runs them from an image you
give it: one with `sh`, `curl` and `jq`, and `git` for pull requests. The
scripts themselves come with the chart (`charts/lapilli/files/recipes`, a copy
a test keeps the same as `recipes/`), mounted read-only; the tokens are
Secrets you name, mounted as files.

- `serve.jobsAPI.copy`: one CronJob a job, each running a script of
  [recipes/incidents](../recipes/incidents/README.md) every 15 minutes and
  writing what it gives with `put.sh`, with the token in
  `serve.incidentsAPI.tokenSecret`; the tool's own token, or password, is
  mounted from the job's `tokenFiles`.
- `serve.changes.pullRequests`: one CronJob running the script of
  [recipes/changes](../recipes/changes/README.md) for your git host every
  5 minutes, with `serve.changes.recipeTokenSecret` to read the approved changes.

Both are off, and each is refused without `image`. With `serve.networkPolicy`
the chart lets these pods reach the jobs port, and that port alone; what
they reach outside the cluster, a tool's API or a git host, the chart doesn't
limit. The README's values show each.

An image for them, as an example to build yourself and pin by digest, not
one Lapilli publishes:

```dockerfile
FROM alpine@sha256:<the digest of the alpine you chose>
RUN apk add --no-cache curl jq git ca-certificates
USER 65532:65532
```

For rules rendered from a chart (the changes recipe's `RENDER`,
[Changing rules](changing-rules.md#rules-rendered-from-a-template)), the image
needs `lapilli`, and `helm` or `kubectl`, too.
