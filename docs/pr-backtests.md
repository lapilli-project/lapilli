# Pull request backtests in CI

On a pull request that changes alert rules, the backtest can comment its
report on the pull request, and edit that comment on each push: what fired
before the change and what fires after, rule by rule, over the period you
name. [recipes/backtest](../recipes/backtest) has a script for each code host,
GitHub, GitLab, Bitbucket Cloud and Data Center, Azure DevOps, Gitea (or
Forgejo) and Gerrit, one library under them; templates for running one on
[another CI](../recipes/backtest/README.md#on-other-ci-runners) (Jenkins,
CircleCI, Buildkite, TeamCity, Google Cloud Build, AWS CodeBuild, Tekton);
and, for GitHub Actions, an action:

```yaml
on:
  pull_request:
    paths: ['alerts/**']
permissions:
  contents: read
  pull-requests: write
jobs:
  backtest:
    if: github.event.pull_request.head.repo.full_name == github.repository # never a fork's
    runs-on: ubuntu-latest # one that can reach your Prometheus
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 2, persist-credentials: false}
      # Pinned by the commit of the release's tag, which a tag moved can't
      # change; the action installs that release of lapilli.
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
```

The same action is on GitHub Marketplace as `lapilli-project/backtest-action`,
pinned the same way (`uses: lapilli-project/backtest-action@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z`).

Each installs a pinned release, checked against its `SHA256SUMS` (the
action, the release it is at, which Dependabot keeps up to date with the
`uses:` line); reads the
rules of the pull request and of the commit it goes into, as files
(`paths`) or as a command renders them in each (`render: helm template
monitoring charts/monitoring`), and the incidents from the commit it goes
into, never the pull request's (`incidents`), and the times a PromQL
expression says users were hurt (`impact`, `match: service`); runs `lapilli verdict
--compare --changed-only --markdown`; and posts one comment, found again by
a hidden first line. When nothing that decides when a rule fires changed
and there is no comment yet, it posts none. When something fails, the comment says
what, and the job succeeds unless it is asked to fail. The comment ends with
the commit it is of (``Commit `0123456789ab`.``): one that names another than
the pull request's head was not written over, its gates and figures another
head's. The recipes' README
has each CI's job, and what to keep from pull requests from forks: their
rules become queries sent with your credentials, and a render command runs
what they hold.

With `lapilli serve`, a pull request can be backtested with no CI job at all
([Without a CI job](#without-a-ci-job)).

## The report

`--markdown` writes the report for a pull request or a merge request, at
most 64,000 bytes, under the 65,536 characters GitHub takes, cut short
with a note when longer:

```
[//]: # (lapilli-compare {"nothing_changed":false,"changed":1,"added":1,"removed":0,"same":42,"alike":0,"unreplayed":0,"recording_changed":0,"firings_before":148,"firings_after":42,"incidents_given":true,"incidents":3,"incidents_changed":1,"no_record":false})
### Lapilli backtest, 2026-10-26 00:00 → 2026-11-02 00:00 Asia/Seoul (+09:00)

Rules compared: **1 changed, 1 added, 0 taken away**, 42 the same.

| | Before | After |
|---|--:|--:|
| Firings | 148 | 42 |
| Severity `critical` | 125 | 16 |
| Severity `warning` | 23 | 26 |
| Incidents with no alert, of 3 | 1 | 0 |

#### Rules that differ

| Rule | Severity | Fired | ○ Caught | ● Nothing | Precision | Refired |
| --- | --- | --: | --: | --: | --: | --: |
| `ExportJob5xx` | `critical` | 118 → 9 | 0 → 0 | 118 → 9 | 0% → 0% | 41 → 2 |
| `DiskFillingUp` | – → `warning` | – → 3 | – → 1 | – → 2 | – → 33% | – → 0 |

#### Incidents caught differently

| Incident | Start | Before | After |
| --- | --- | --- | --- |
| `INC-43` `Batch stuck` | 2026-10-31 02:40 | ✗ nothing fired | `DiskFillingUp` +4m |
```

With the alert manager's configuration (`--alertmanager-config`, or `--grafana`
with its policies; a recipe passes it on as it passes any other flag), the
comment starts with the pages before and after, in bold under the heading:
**Pages 12 → 15 (worked out from the alert manager's configuration, not
recorded)**. A change that would ring more phones says so before it is merged.
The totals have a row for it, and the table of rules has a Paged column, before →
after, beside Refired. The pages are worked out by a model of Alertmanager's
routing, grouping, inhibition and silences, not recorded ([Who a firing reached,
worked out](notifications-worked-out.md)). With `--changed-only`, which the
recipes use, the pages are of the changed rules' firings alone, but the rules
left alone are not ignored: those whose labels could match the source of an
inhibition rule are replayed too, and counted in nothing, so that an inhibition by
them is worked out; where a route groups by something other than `alertname`
(so rules share a group), all of them are. What isn't known then is the rules left
alone that no inhibition rule and no shared group touch: they change nothing about
the changed rules' notifications, and their own pages aren't counted. The groups
count (`notifications.groups`) is of all the groups, those too.

The before side is worked out with the same configuration as the after side,
unless the change is to the configuration: `--alertmanager-config-before FILE`
works it out with the configuration as it was, and a change that moves a rule
from a Slack channel to PagerDuty then shows as the pages it adds. A recipe is
given the file's path with `ALERTMANAGER_CONFIG` and reads it from both commits,
passing the base's as `--alertmanager-config-before`. A backtest through
`lapilli serve` works the pages out as `lapilli serve` does, from its ledger's
firings, with the configuration serve was given.

When rules that differ couldn't be replayed, a line under the totals says
how many, as `unreplayed` counts them, since the numbers leave them out;
they are listed, with why, under the table. Those that differ but fire as
they did are folded in `<details>`.

## What counts as a change

A recording rule that differs is a change too, listed apart. The alerts
that read one, directly or through other recording rules, are replayed
with each side's recording rules written into their queries in place of
what was recorded: the rules in place before, those proposed after, so the
backtest shows what the change would record. An alert alike in both sets
that reads one is replayed on both sides for it, and counted apart from the
rules that differ (`by_recording`). Where a recording rule is taken away,
the alerts that read it are replayed after the change reading nothing.
Grafana's rules, and those that read a recording rule written in LogQL or
kept in Grafana, are still replayed against what was recorded, each listed
under the recording rule with why
([docs/design/recordingrules.md](design/recordingrules.md)). Recording rules are read wherever
Prometheus's groups are (files, a `PrometheusRule`, a ConfigMap, Google
Cloud's `Rules`, an Amazon rule groups namespace, a Mimir, Cortex or Loki
ruler's file), from an Azure rule group, alone or in an ARM template, and
from a Grafana provisioning file, where a recording rule (one with
`record`) is no alert rule. A cloud's own alarms record nothing.

A group's `labels` and `limit` are part of each of its rules, as
Prometheus 3 runs them: its alerts carry the group's labels under the
rule's own, and a change to either is a change to the rule. A limit isn't
replayed: past it, Prometheus drops all of a rule's alerts, which the
report says too. A rule's name, and in `lapilli serve` its versions,
history and proposals, are as they were before Lapilli read them: a rule
told apart from another of its name is told apart by its group and its own
labels. Not every server that takes Prometheus's groups applies these:
Prometheus 2 refuses a group's `labels`; Google Cloud's `Rules`,
`ClusterRules` and `GlobalRules` have neither field; and a Mimir, Cortex or
Amazon ruler may keep them without applying them, depending on its
version. Where they aren't applied, the replay's alerts carry labels the
real ones don't.

## The track record, at the end

A comment from lapilli serve ends with one line once any change to a rule has been measured:
"Track record of this deployment's backtests: 12 changes measured after they
were carried out, 9 fired as predicted, 2 more than predicted, 1 fewer." The
counts are those of the Outcomes page ([Whether Lapilli earns its
keep](serve-teams.md#whether-lapilli-earns-its-keep)), of every rule: no name, no
incident. Its JSON has them as `track_record` (`measured`, `as_predicted`,
`fired_more`, `fired_fewer`). The line is written whole or not at all, so a
comment cut short to keep under the limit stays valid. `lapilli verdict
--compare` has no ledger and writes none, and nothing is added to it.

## Names and errors in the comment

Rule
names, labels, incidents and the reasons a rule couldn't be replayed come
from whoever wrote the rules, and a pull request's author may be anyone:
each is written as a code span, in which no host reads Markdown, HTML, a
mention (`@user`, `@org/team`), a reference (`#123`) or a link, a `|`
escaped so it can't end a table's cell, a backtick in it making the span's
fence longer, and control and format characters (bidirectional overrides,
zero-width spaces), line separators and spaces other than the space shown
as `\u{...}`. A query that failed as the history couldn't be read (as
`--fail-unreplayed` counts it: anything but the history's answer to the
query as written) says only that in the Markdown, its whole reason going to
stderr, the job's log; what is left, the history's own words on a query it
refused, has where the history and the rules are read from taken out: the
`--prometheus`, `--loki`, `--grafana` and `--ruler` URLs, the user names
in them and their hosts, each as a whole word, any IP address and port,
the tenants and a `--google-project`.

## Stable output for tools

What a tool reads is stable:

- The report of `--json` and `/api/v1/report`, the columns of `--csv`, and
  the names and labels of `--metrics` and `/metrics`: those
  [docs/numbers.md](numbers.md) lists keep their names and meaning; a
  minor release that must change one says so in the changelog and writes
  the old beside the new for a release first.
- The first line of `--markdown` is a link reference definition, which no
  host shows, holding the summary as JSON; `--json` gives the same object
  as `"summary"`, beside the rest of the report, whose fields are as they
  were. Every field is always there, but `notifications`, which is there only
  when the notifications were worked out:

  | Field | |
  |---|---|
  | `nothing_changed` | nothing that decides when a rule fires differs, a recording rule included: nothing was replayed |
  | `changed`, `added`, `removed`, `same` | rules in both that differ, only in `--rules`, only in `--compare`, alike in both; neither `changed` nor `same` counts those of `recording_read` |
  | `alike` | rules that differ but, replayed on both sides, fire as often and catch as much as they did; not those of `recording_read`, whose like are folded apart |
  | `unreplayed` | rules that differ that couldn't be replayed, on one side or both, for any reason: those of `--json`'s `"unreplayed"` list with a side, each counted once |
  | `recording_changed` | recording rules that differ, listed as `"recording"`, each with the rules that read it replayed against what was recorded (`not_replayed`, with why: the first ten by rule, and `not_replayed_more` counts the rest; a rule that reads by a pattern of names is under every recording rule) |
  | `recording_read` | rules alike in both sets that read a recording rule that differs, replayed on both sides with the recording rules written into their queries: in `"rules"` with `by_recording`, and each rule replayed so, alike or not, with the recording rules in `recording` |
  | `recording_not_replayed` | rules that read a recording rule that differs replayed against what was recorded, as before: a Grafana rule, a recording rule in LogQL, kept in Grafana or scoped by an Azure rule group's cluster, a selector by a pattern of names, a recording rule that reads itself, a chain of them more than 32 deep, one that may come to a scalar or whose group has a limit, a query that would come to more than 16 KiB, or, through lapilli serve, one its bounds on a backtested rule refuse, or a rule alike in both sets past the 50 a backtest replays. Through lapilli serve a request with more than 20000 recording rules on a side, or more than 20000 alert rules that read a recording rule that differs, is refused. A summary without it (lapilli before 0.75.3) that has `recording_changed` above 0 fails the recipe's `FAIL_ON_ERROR` and `FAIL_MISSED` gates, which can't be held without it |
  | `firings_before`, `firings_after` | firings on each side; of the rules that differ alone with `--changed-only` |
  | `notifications` | left out unless `--alertmanager-config` (or `--grafana`) was given: `worked_out` (always true), `paged_before`, `paged_after`, `notified_before`, `notified_after`, the pages and the notifications the alert manager is worked out to have sent for the firings on each side |
  | `incidents_given` | incidents were given, `--incidents` or `--impact`; when false, nothing was judged: no firing caught anything, and `incidents` is 0. The firings were judged only when it is true and `no_record` false |
  | `incidents`, `incidents_changed` | incidents in the period, and those caught differently |
  | `no_record` | incidents were given, and none was on in the period or the two weeks before it (nor `--impact` read): nothing was judged, as without them |
  | `expected` | the rules that differ were held to expectations, `--expect`, or, with `--promtool` and nothing else changed, rules alike were held to scenarios whose test files the change edited |
  | `expectations_broken` | expectations the change broke: met by the rules in place (or of a rule it adds), broken by those proposed |
  | `expectations_already_broken` | expectations broken on both sides, which aren't the change's |
  | `unexpected` | rules the change adds that no expectation holds |
  | `scenarios_unrun` | scenarios of the rules that differ that couldn't be run after the change, `--promtool` given and the rule one promtool runs: the test file unreadable, a time out, a crash. They can't be judged, as a rule that couldn't be replayed can't; through lapilli serve, which runs none, always 0 |
  | `missed_checked` | the run looked for incidents a rule caught before the change that no rule catches after it, `--fail-missed`; through lapilli serve, when the job asked (`FAIL_MISSED`, `fail_missed`) |
  | `incidents_missed` | those it found, listed as `"missed"`; 0 when `missed_checked` is false |
  | `missed_not_known` | of the incidents a rule caught before the change, those no rule replayed catches after it while a rule after it couldn't be replayed (through lapilli serve, or a rule left alone that serve's record can't settle couldn't be replayed either): not known to be missed, failing nothing; 0 when `missed_checked` is false |
  | `missed_limited` | of `missed_not_known`, those left so because lapilli serve's replay of the rules left alone reached its limit; 0 when `missed_checked` is false, or none were |
  | `weeks` | with `--by-week` only (through lapilli serve, `BY_WEEK`, the request's `by_week`), left out else: the tally of the weekly cut over the whole weeks, `weeks`, `fewer_black`, `as_many_black`, `more_black`, `too_few`, `left_out` (rules that differ and couldn't be replayed, left out of the counts) and `lost_in` (the start of each week an incident is lost in); `--json` has the weeks themselves as `by_week` ([Week by week](compare.md#week-by-week)) |
  | `rooms` | with `--room` only (through lapilli serve, `ROOM`, the request's `room`), left out else: what it looked at, `looked` (incidents a rule that differs still catches, looked at for room), `little_now` (those with little room now), `little_before` (of those, the ones whose little room isn't new) and `cut` (the bounds or the time ran out) and `off` (lapilli serve works no room out, `--rooms=false`: none was looked at); `--json` has the rows as `rooms` and `rooms_cut` ([Still caught, with little room now](compare.md#still-caught-with-little-room-now)) |
  | `incident` | with `--incident` only (through lapilli serve, `INCIDENT`, the request's `incident`), left out else: `id`, `change` (`caught_both`, `lost`, `gained`, `missed_both` or `not_known`) and `sooner_ns` (caught both ways: how much sooner the first catch comes, negative for later; left out when `serve_caught` says a rule serve runs that the pull request doesn't hold caught it, which is named nowhere and given no delay; a pull request that holds a rule of a name serve runs takes that name out of serve's own rules there, so guessing names one at a time, within the entry's hourly quota, tells which of serve's rules caught an incident the change loses); `--json` has the view as `incident_change` |
  | `sweeps` | with `--sweep-changed` only (through lapilli serve, `SWEEP`, the request's `sweep`), left out else: `swept` (rules the change tunes that were swept), `better` (of them, those with a row better than the change that holds on the last 7 days), `more` (rules that tune and weren't swept) and `cut` (the bounds or the time ran out); `--json` has the tables as `sweeps`, `sweeps_more` and `sweeps_cut` ([The numbers around a change](compare.md#the-numbers-around-a-change)) |

- When nothing changed, `--markdown` writes that line and exactly:

  ```
  ### Lapilli backtest: nothing changed

  Nothing that decides when the 42 rules fire has changed: nothing to replay.
  ```

  but for a change that edited a scenario's test file (`--promtool`, its
  rule alike on both sides): then the Expectations section follows, as
  after the totals of a change, and `expected` is true.

- The exit status is `lapilli verdict`'s, as it was: 0 when the report is
  written, whether or not anything changed; 1 when it failed, or a rule's
  replay didn't finish within `--timeout` (the report is still written),
  or, with `--fail-unreplayed`, the history couldn't be read for one or
  its labels on its series were too many to replay, or, with
  `--fail-expectations`, the change broke an expectation (and with
  `--fail-no-expectation`, it added a rule none holds), or, with
  `--fail-missed`, it left an incident a rule caught before it caught by
  no rule after it; 2 when the flags are wrong. Nothing changing has no exit status of its
  own: a CI step takes anything but 0 as a failure, and a pull request that
  changes no rule isn't one. Read `nothing_changed`.

The header names the time zone of its times with each offset it took in
the period, `Asia/Seoul (+09:00)`, `Europe/Berlin (+01:00 → +02:00)`, or
`UTC` by any of its names: `--tz` gives one by its IANA name, and without
it, the machine's own is named as `TZ` or `/etc/localtime` says, through
every link. A zone file copied rather than linked has no name: its
abbreviations are said, `CEST (+02:00) → CET (+01:00)`.

## Week by week and ranges, in the comment

Four settings add to the comment what `lapilli verdict` adds with flags,
all off unless asked for, and the comment is byte for byte what it was
without them:

- `BY_WEEK=true` (the action's `by-week`): the comparison cut by week,
  folded under "Week by week", with the sentence saying whether black
  stones are fewer in each week (`--by-week`, [compare.md](compare.md#week-by-week));
  the report has the weeks as `by_week` and their tally as `weeks` of the
  summary. Through lapilli serve it is the request's `by_week`. Weeks are
  set side by side only with two whole weeks: give `since: 14d` (the
  action's default, `7d`, is one week).
- `ROOM=true` (the action's `room`): the comment also has "Still caught,
  with little room now": of the incidents a rule that differs still catches
  after the change, those with little room now that had none before, with how
  far the rule's `for` and its numbers could go and still catch them
  (`--room`, [compare.md](compare.md#still-caught-with-little-room-now)); the
  report has them as `rooms` and `rooms_cut`, their count as `rooms` of the
  summary. Nothing fails on it without `FAIL_ROOM`. It looks at the history again. Through lapilli
  serve it is the request's `room`, looked at last, within half of the
  backtest's time left after `FAIL_MISSED` has its (with under a minute of
  it, none, said as cut), and serve says of room only what the rule says: its
  `for` and numbers, the one step tried and whether a replay with it still
  caught the incident (`for 5m: 10m misses`, `> 0.9: 1.08 still catches`),
  never how far the history says it could go, what a value reached, or how
  long a stretch held: the report's `rooms` has `next_ns`, `next` and
  `next_caught` and `little` and none of `longest_ns`, `held_ns`, `from_ns`,
  `reached` or `most`. A `for` whose next step is past the 48 hours a request
  has isn't tried (`capped`, "none longer tried"): not little room. With
  `--rooms=false` serve looks at none, the comment says "Rooms are off in
  this serve" and the summary's `rooms` has `off`.
- `FAIL_ROOM=true` (the action's `fail-room`), with `ROOM`: the job fails when
  a row of "Still caught, with little room now" is there (`--fail-little-room`,
  [compare.md](compare.md#failing-on-it)), once the comment says so. A row
  whose room before wasn't worked out (a part of it that the side before,
  cut short, never worked out too) and rooms not looked at fail nothing. Through lapilli serve it is the request's `fail_room`, and the recipe
  decides from the report's `rooms.new`. A serve that doesn't know it fails
  the job, as a gate that can't be held does.
- `INCIDENT=ID` (the action's `incident`), with `INCIDENTS` (through lapilli
  serve, serve's own incident): the comment is of that incident's hours, with
  a section "ID with this change" ([compare.md](compare.md#one-incident-with-the-change)),
  and `FAIL_MISSED` fails the job when the change loses it. Serve answers for
  an incident within the days its entry backtests alone, and says "no such
  incident" in the same words for any other. It goes with none of `ROOM`,
  `SWEEP`, `BY_WEEK` and `INTERVALS`. Serve replays the rules that differ
  alone: the rules left alone are on both sides of the section as its record
  has them, each with how soon it caught the incident, or the section says only
  the catches of the rules that differ are shown, and nothing of the incident
  being missed both ways or caught as soon ([compare.md](compare.md#one-incident-with-the-change)).
  The comment and the report say nothing of other incidents in its hours, nor
  where they end. The request's `incident`; a serve that
  doesn't know it is not asked again without it.
- `SWEEP=true` (the action's `sweep`; `grid` for every number with every
  `for` of a Grafana rule): the comment also has "Around the
  changed rules": for each rule the change tunes (it moves its number, its
  `for` or both and nothing else of its condition), three at most, a folded
  table of other round numbers and `for`s with the rule before and the change
  marked, and whether a row better than the change holds on the last 7 days
  (`--sweep-changed`, [compare.md](compare.md#the-numbers-around-a-change)); the
  report has them as `sweeps`, `sweeps_more` and `sweeps_cut`, the counts as
  `sweeps` of the summary. It needs `INCIDENTS` or `IMPACT`, picks nothing
  and fails nothing. Through lapilli serve it is the request's `sweep`, made
  after `FAIL_MISSED` and `ROOM` have theirs, within half of the backtest's
  time left then (with under a minute of it, none, said as cut). The pairs
  of numbers and `for`s count toward the 50 rules a backtest replays, with
  the rules that differ: what they leave is shared among the rules swept, each
  keeping the pairs nearest its change (by steps of the number, then of the
  `for`), the change and the rule before always, and the comment says how many
  were left out; with no room for two pairs, none is swept, said as cut. Serve
  says of a row only counts judged from firings (firings, black stones,
  incidents caught and the median delay), which is what a rule firing or not
  tells, and no value the history answered.
- `INTERVALS=true` (the action's `intervals`): each precision has the 95%
  range it could be in beside it (`--intervals`), `precision_interval` in
  the report. Through lapilli serve it is the request's `intervals`.

A serve that doesn't know a field refuses the request as unknown; the
recipe then says so and sends it again without them. While replicas of two
releases run side by side, in a rollout, a request with one taken by a
newer replica can be run by an older leader, which can't read it back: the
backtest fails ("its request couldn't be read back"), as one with
`fail_missed` did, and a run once the rollout is done backtests it.

## Stopping a merge

A comment stops nothing. To stop a merge on what the backtest finds, have
the job fail on it, and require the job, or the commit status it sets, in
the branch's rules:

- `FAIL_MISSED=true` (the action's `fail-missed`), with `INCIDENTS` or
  `IMPACT`, or through lapilli serve, by its incidents: the job fails when the change leaves an incident a rule
  caught before it caught by no rule after it (`--fail-missed`,
  [compare.md](compare.md#an-incident-no-rule-catches-after-the-change)),
  and when a rule that differs couldn't be replayed, or an incident can't
  be told caught or missed (`missed_not_known`), as a gate that can't
  judge doesn't pass. A rule that reads a recording rule the change alters
  and couldn't be replayed with the change (`recording_not_replayed`)
  is not known too: it was replayed against what the recording rule
  recorded before. It needs no expectations file.
- `FAIL_ON_ERROR=true`: the job also fails when a rule that differs
  couldn't be replayed, and when a rule that reads a recording rule the
  change alters couldn't be replayed with the change
  (`recording_not_replayed`).
- `FAIL_ON_RECORDING=false` (the action's `fail-on-recording`, `true` by
  default) leaves that out of `FAIL_ON_ERROR` and `FAIL_MISSED`: a rule
  that reads a recording rule the change alters and couldn't be replayed
  with it, and a report that doesn't say (lapilli before 0.75.3), then
  fail neither. Left on, a pull request that changes a recording rule
  fails both gates whenever an alert rule reads a selector with no name
  (`{job="x"}`, taken to read any recorded name), a name by a pattern, or,
  through lapilli serve, whenever rules alike on both sides that read it
  pass the room the 50 rules a backtest replays leave. One would turn it
  off in a repository where such an alert is kept, or recording rules
  change often, and a person reads the comment's list of the rules
  replayed against what was recorded instead; the comment says so either
  way.
- `FAIL_ON_EXPECTATIONS=true` and `FAIL_NO_EXPECTATION=true`, with `EXPECT`:
  the job fails when the change breaks an expectation, or adds a rule none
  holds. Each gate fails the job on its own.
- `STATUS=true` (the action's `status`): the job also sets a commit status
  on the pull request's head commit, `lapilli/backtest`
  (`lapilli/backtest/KEY` with a `KEY` of its own), success or failure as
  the job ends, its description saying why, linking to the job; and
  pending while it runs, from when it has found the commits, so that a
  job that dies never leaves a success: ended by a signal, such as a
  cancel, or by an error of its own, it sets failure, saying so, and
  killed outright it leaves pending, which a branch rule doesn't take as
  passing. It is a
  commit status, not a GitHub check run: one API on every host, for a
  branch rule to require by its name. The comment is posted first,
  whatever the status, and the job's exit follows the run, not the
  status: a status the host refuses is said in the job's log, and fails
  the job only with `FAIL_ON_ERROR=true`.

### Where the status goes

The status goes on the commit the CI names as the pull request's head
(`STATUS_SHA` to give another), and only when that is the commit the
backtest read, or a parent of the merge the CI made of it; with neither,
`HEAD` when it isn't a merge. A required status is set only by a job
that runs: on a pull request that changes no rule, the job posts no
comment but sets the status, so run it on every pull request, without a
`paths:` filter, if the status is required. A fork's pull request, which
the job skips (below), gets none.

A status is a commit's and its name's, not a pull request's: the same
head, opened again as a pull request into a branch its author chose that
holds the change already, would be judged against that branch, and its
success would take the place of the failure the pull request into the
default branch left. Where the CI says the repository's default branch
(GitHub's and Gitea's event, `repository.default_branch`; GitLab's
`CI_DEFAULT_BRANCH`), a pull request into another branch sets
`lapilli/backtest (into BRANCH)` instead (`lapilli/backtest/KEY (into
BRANCH)` with a `KEY`), so a rule of a branch other than the default
needs that branch's name: `lapilli/backtest (into release/1.x)`, in place
of `lapilli/backtest`, which the same head's pull request into the
default branch sets, judged against the default, and which would meet the
rule still. One into the default is named `lapilli/backtest`, as before.
A rule of a pattern (`release/*`) asks one name of every branch it
matches, and none is each branch's own: give each such branch a rule of
its own, naming its status in full, and one to each branch made later.
And require each status by its name in full, never by a pattern of names
(Gitea's and Forgejo's `lapilli/backtest*`): a pull request's author
makes a name of `lapilli/backtest (into BRANCH)` by the branch they open
it into, which such a pattern would take. A branch whose name
holds more than letters, digits and `. _ / -`, or more than 200 of them,
gets no status. In an event of no pull request (GitHub's `push` or
`workflow_run`, Gitea's `push`, GitLab's branch pipeline), the CI says
the default branch alone: the branch is the job's `TARGET_BRANCH`, named
as the CI's would be, and a job that gives `TARGET` instead, or neither,
sets no status, as one of the default's name, judged against whatever
`TARGET` is, would stand for the default's pull requests. Bitbucket
Pipelines doesn't say the default branch, and its build status is a
commit's, of its key: there two pull requests of
one branch into two destinations set the same one, the last standing for
both. Azure DevOps' status is the pull request's own. Run the job only on
pull requests into the branches a rule protects, too (`branches:` below),
so that no other pull request's run sets a status of their names.

```yaml
on:
  pull_request:
    branches: [main] # the branches whose rules require the status
permissions:
  contents: read
  pull-requests: write
  statuses: write
jobs:
  backtest:
    if: github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 2, persist-credentials: false}
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          incidents: incidents.yaml
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
          fail-missed: true
          status: true
```

### Incidents from your incident tool

`incidents-from` runs one of the recipes in
[recipes/incidents](../recipes/incidents/README.md) from the action's own files
and judges by its incidents, with `incidents-token` (a secret) and
`incidents-env` for the recipe's settings, in one step: no step of your
own before it. `impact-file` gives named impact signals, `for`, `match` and
`lead` each, from a file in the commit the pull request goes into, as
`incidents` does. [The action's
README](../recipes/backtest/README.md#incidents-from-your-incident-tool) has
what runs, what the token is kept from, and what `incidents-env` takes.

### Each host's status and token

Each host sets it through its own API, and the token needs more than the
comment does:

| Host | Status | The token |
|---|---|---|
| GitHub | a commit status, `POST /repos/{owner}/{repo}/statuses/{sha}`, `pending` then `success` or `failure`, on the event's `pull_request.head.sha`, when the checkout is that commit or GitHub's merge of it (`GITHUB_SHA`): of another, such as the branch checked out by name after it moved, the run is refused, the job fails, and the status is a `failure` there saying so. In a merge queue's run, on `merge_group.head_sha`, the checkout. Into a branch other than `repository.default_branch`, named `lapilli/backtest (into BRANCH)` | GitHub Actions' `statuses: write`; a fine-grained token, commit statuses (write) |
| GitLab | a commit status, `POST /projects/:id/statuses/:sha`, `running` then `success` or `failed`, on the merge request's source commit, an external job of the pipeline when it is the pipeline's commit (in a merged results or merge train pipeline, it isn't); into a branch other than `CI_DEFAULT_BRANCH`, named `lapilli/backtest (into BRANCH)` | the Developer role (the comment's Reporter can't), scope `api` |
| Bitbucket Cloud | a build status, `POST /repositories/{workspace}/{repo_slug}/commit/{commit}/statuses/build`, `INPROGRESS` then `SUCCESSFUL` or `FAILED`, key `lapilli-backtest` (a key's status written over by the next, a pull request's into another destination too, as Pipelines doesn't say the default branch), its `refname` the pull request's source branch | the comment's pull requests (write): the reference asks the repository scope, which it implies |
| Gitea, Forgejo | a commit status, `POST /repos/{owner}/{repo}/statuses/{sha}`, `pending` then `success` or `failure`; in Actions, into a branch other than the event's `repository.default_branch`, named `lapilli/backtest (into BRANCH)` | `write:repository` beside the comment's scopes, and an account that may write to the repository |
| Azure DevOps | a pull request status, `POST .../pullRequests/{id}/statuses`, `pending` then `succeeded` or `failed`, genre `lapilli` and name `backtest`, on the iteration at the head commit (`GET .../iterations`): none when there is no such iteration, as one on the pull request alone would stay after a later push | a personal access token's Code (status), `vso.code_status`, or the build service's Contribute to pull requests (not checked against an account) |
| Bitbucket Data Center | a build status, `POST /rest/api/latest/projects/{project}/repos/{repo}/commits/{commit}/builds`, `INPROGRESS` then `SUCCESSFUL` or `FAILED`, key `lapilli-backtest`, or `lapilli-backtest (into BRANCH)` into a branch other than the default; to stop a merge, listed in the *Required builds* check | a repository HTTP access token with repository read; write where the server refuses it (not checked against a server) |
| Gerrit | a vote on `GERRIT_LABEL`, a label of Lapilli's own: -1 or +1, taken back while it runs | the account's vote on the label, by its group's access, beside Read |

Each is tested against its reference's documented answers, with a server
standing in; Gitea's and Gerrit's also in CI's runs against a real Gitea
and a real Gerrit (`test/e2e/backtest.sh`, `test/e2e/gerrit.sh`). Gerrit's
vote counts where the project's owner adds a submit requirement on the
label ([the recipes' README](../recipes/backtest/README.md#gerrit) has
it).

On Bitbucket Data Center the status is no gate against anyone who can read
the repository: posting one takes only that, under a key everyone knows, so a
reviewer must read the comment. There and on Gerrit, a status or vote the
server refuses fails the job whatever `FAIL_ON_ERROR` says.

### A merge queue

GitHub's merge queue checks each pull request it holds on a commit of its
own, a merge group's head (`merge_group.head_sha`): the branch the pull
requests go into, with the pull requests ahead in the queue and this one
on it. Its event names a base too, `merge_group.base_sha`, "the SHA of
the merge group's parent commit", its webhook reference says. A required
status is read on the head, and GitHub's Actions runs a workflow for the
group only on its own event, `merge_group`, beside `pull_request`. On that event, `github.sh` (and the
action) backtests the head against the base, both as the event says,
`INCIDENTS` and the expectations of the rules in place read from the
base; posts no comment, as no pull request is the run's, and writes the
report to the job's log instead, and to the step's summary, which the
run's page shows ([below](#the-report-in-the-steps-summary)); and with
`STATUS` sets the status on the
head, `lapilli/backtest`, or, of a queue into a branch other than the
default, `lapilli/backtest (into BRANCH)`, as a pull request's is named.
`FAIL_MISSED` and the expectations hold it as they hold a pull request:

```yaml
on:
  pull_request:
    branches: [main]
  merge_group:
    types: [checks_requested]
    branches: [main]
permissions:
  contents: read
  pull-requests: write
  statuses: write
jobs:
  backtest:
    # A merge group's event says no pull request: its run is never skipped.
    if: github.event_name == 'merge_group' || github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 0, persist-credentials: false}
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          incidents: incidents.yaml
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
          fail-missed: true
          status: true
```

What GitHub's run says is held to the queue's, and a run that isn't is
refused:

- The event must hold a `merge_group`, its `head_sha` and `base_sha` two
  commits' full hashes and its `base_ref` a branch's, `refs/heads/BRANCH`,
  of letters, digits and `. _ / -`, 255 at most, as serve takes one;
  `GITHUB_REF` must be the queue's ref for that branch, the event's
  `merge_group.head_ref`, `refs/heads/gh-readonly-queue/BRANCH/pr-N-SHA`;
  and `GITHUB_SHA` the group's head. Otherwise the job fails at once,
  setting no status, which the queue doesn't take as passing.
- The checkout must be the group's head, gates or not: a branch checked
  out by its name, or a pull request's head, is refused, the job fails,
  and its status is a failure on the head.
- The base must be an ancestor of the head in the clone, as the queue
  made the head on it. A group behind another, or of a queue that merges
  by rebasing, holds more than one commit over its base: `fetch-depth: 0`.
- `TARGET` (but `HEAD^1`, the action's default), `TARGET_BRANCH`,
  `STATUS_SHA` other than the head, and a `PR` other than the number the
  queue's ref names, would name another base or head: each fails the job,
  its status a failure on the head.

Keep "Only merge non-failing pull requests" on in the branch's merge
queue settings, GitHub's default, when the gate is required. GitHub
doesn't say what `merge_group.base_sha` is of a group queued behind
another: the branch's commit, so that the change judged holds the pull
requests ahead too, or the head of the group ahead, its parent commit, so
that each group is judged on what it adds alone. The recipe judges the
head against that base, whichever it is, and can't tell which it was
given. With the setting on, a pull request merges only once its own
group passed, either way. With it off, a pull request whose group failed
merges once a group behind it passes, and of the second reading, that
group was judged on a diff that didn't hold it.

Run the job on the queue's event without a `paths:` filter, which
`merge_group` doesn't take: a group whose rules didn't change passes,
saying so, and a group of a pull request the job didn't run on would
never get the status. The `if:` of a pull request's run, which keeps a
fork's out, doesn't hold for a group: its event names no pull request,
and a fork's pull request, once someone who may write to the repository
queued it, is run in the group in the repository's own context, with its
secrets and its ID token. Its workflow is the group's head's, which the
pull request may change, as a pull request's run is: have a code owner
review `.github/workflows/`.

**Without a CI job**, the watch can set the status on a group too
([Without a CI job](#without-a-ci-job)): name the queue's branches in a
repository's `QUEUES`. Each round it asks GitHub, with its own token, for the
queue's entries (their state, pull request, base and head commits, by
GraphQL) and
the refs the groups are made on (`gh-readonly-queue/BRANCH/`, by REST), and
for each group waiting for checks runs `github.sh` on its `merge_group` path,
as a CI job on that event runs it: the status goes on the group's head, named
as above, and no comment is posted. The head is the entry's `headCommit`,
fetched by the ref at that commit (a ref left from an earlier group of the
pull request, at another commit, is passed over), and the base the entry's
`baseCommit`, all as GitHub's API says them to the watch's own token, never what a webhook delivery says: a delivery only wakes the round.
The same checks hold (the head must be what the ref names, the base an
ancestor of it, or the status is a failure), `ONLY_RULES` leaves no group out,
and a fork's pull request in a group is backtested, as it is in the CI job.
Groups are started before pull requests, so that a busy round of pull
requests can't hold a group back until the queue removes it; a pull request
whose head is a listed group's head is left out (logged by number): the
group's run is the one. A refs answer with a page after the first (a `Link`
header with `rel="next"`) is a failed ask, never a page silently missed.
The queue's "Status check timeout" should be longer than `POLL` and
`SERVE_WAIT` together; the watch says in its log when it isn't. Don't run the
CI job on `merge_group` for a branch whose queue the watch backtests: they
would set one status twice. This was run on 2026-12-16 against a queue of a
repository made for it, with a person's token: a commit status counts as the
queue's required check, and groups behind another ran and merged. A GitHub
App's Merge queues (read) permission is still to confirm (docs/limits.md).

### The report in the step's summary

In GitHub Actions, `github.sh` (and the action) adds the report to the
step's summary, `GITHUB_STEP_SUMMARY`, which GitHub shows on the run's
page: of a merge queue's run, where no comment is posted, beside the copy
in the job's log; of a pull request's, beside its comment, and when no
comment is posted too (nothing that decides when a rule fires changed,
or the host refused it), so that the run's page says what its status
says. It is the comment as it would be posted, but its hidden first line:
the same Markdown, made safe as the comment is (what the pull request
holds in code spans, what went wrong in a fenced block, of serve's report
only the lines Lapilli writes), nothing added. The run's page is read by
whoever can read the repository, as the pull request is.

GitHub takes 1 MiB of a step's summary, and shows none of a step past
it. The comment is under 65,000 bytes; after what the step wrote there
before, the report goes in a block of its own, a blank line first, and
where the two would pass 1 MiB it isn't added, the job's log saying so.
A `GITHUB_STEP_SUMMARY` that isn't a file the job can read gets none.
Nothing else changes: a summary not written fails no job, and the status
is set as before. The other hosts' scripts write none.

### A merge train

A GitLab merge train's pipeline (`CI_MERGE_REQUEST_EVENT_TYPE` is
`merge_train`) runs on a merge commit, `CI_COMMIT_SHA`, of the source
branch's head (`CI_MERGE_REQUEST_SOURCE_BRANCH_SHA`) on the target branch
with the merge requests ahead in the train, GitLab's [merge request
pipelines' reference](https://docs.gitlab.com/ci/pipelines/merge_request_pipelines/)
says; its first parent is the commit the pipeline is based on, from which
a diff holds the merge request's changes alone (as its
`CI_MERGE_REQUEST_PIPELINE_BASE_SHA` is described). `gitlab.sh` compares
that merge with its first parent, `INCIDENTS` and the expectations of the
rules in place read from it, and sets the status on the source branch's
head, as in a merged results pipeline. It doesn't take
`CI_MERGE_REQUEST_TARGET_BRANCH_SHA` there, which the reference says of
merged results pipelines alone. A checkout that isn't that merge, or a
train's commit that isn't one of the source branch's head (its second
parent), is refused, gates or not, the job failing: the reference says
the base of that merge alone. A `TARGET` or `TARGET_BRANCH` the job gives
is taken as it is, as in a merge request's other pipelines.

## Through lapilli serve

A CI job can send a pull request's rules to `lapilli serve` instead of
running Lapilli itself: serve replays them with its own access to the
history, at its share of the rate, judges them by its record, and gives
back the same report, summary line and all, which the job posts as it
would its own, the lines Lapilli writes and no other ([serve-connecting.md](serve-connecting.md#pull-request-backtests); the design,
[design/backtests.md](design/backtests.md)). The job holds no credential
for the metrics, only a token that says which repository it runs for: the
CI's own ID token where it has one (GitHub Actions, GitLab CI, Forgejo
Actions, Bitbucket Pipelines, Buildkite, CircleCI), a plain token
elsewhere. In the recipes, it is `LAPILLI_SERVE`,
and on GitHub Actions the action's `serve-url` and `audience`, with
`id-token: write`:

```yaml
permissions:
  contents: read
  pull-requests: write
  id-token: write
jobs:
  backtest:
    if: github.event.pull_request.head.repo.full_name == github.repository # skips a fork's run; GitHub gives one no ID token
    runs-on: ubuntu-latest # needs no access to the metrics
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 2, persist-credentials: false}
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          serve-url: https://lapilli-ci.example.com
          audience: https://lapilli-ci.example.com
          since: 14d
```

The `if:` saves a fork's run the job; it keeps no one out, as the pull
request can change it. What keeps a fork out is GitHub giving a fork's
`pull_request` run no ID token, unless, on a private repository, "Send
write tokens to workflows from pull requests" is on: keep that setting off
([serve-connecting.md](serve-connecting.md#pull-request-backtests)). The trust entry's pins
don't: a fork's run in the repository carries the repository's own
`repository_id`.

A merge queue's run asks with a token whose `event_name` is
`merge_group` (its `ref` the queue's, `refs/heads/gh-readonly-queue/...`),
which an entry that pins `pull_request` doesn't take. Serve takes it only
of an entry that names it, one of its own beside the pull requests':

```yaml
trust:
  - name: alerts
    issuer: https://token.actions.githubusercontent.com
    audience: https://lapilli-ci.example.com
    claims: {repository_id: "123456789", event_name: pull_request}
  - name: alerts-queue
    issuer: https://token.actions.githubusercontent.com
    audience: https://lapilli-ci.example.com
    claims: {repository_id: "123456789", event_name: merge_group}
```

Name it only for a repository whose queue you want backtested: a group
holds the pull requests someone who may write to the repository queued, a
fork's among them, and its run gets an ID token in the repository's own
context, which a fork's `pull_request` run never does.

Serve reads the group's pull request from the token's `ref`, the queue's,
`refs/heads/gh-readonly-queue/BRANCH/pr-N-SHA`, signed by GitHub: N, and
the branch, are that ref's alone. A `pull_request` the job sends that
isn't N is refused, as a pull request's is against its
`refs/pull/N/merge`, and a `merge_group` token whose `ref` isn't a queue's
is refused as a token (401, serve's log saying why). The queue builds a
group again when one ahead of it fails or a pull request leaves the queue,
and its new run's backtest takes the place of the one of the same
repository, branch and pull request still waiting, answered as superseded,
as a pull request's newer commit takes the place of its own: only one of
another commit (the group's head the job sends), and of the same workflow
only one of an earlier run of it, by the token's `run_number`, which
GitHub numbers up with each new run of a workflow and keeps when a run is
run again. So two jobs of one run (a `key` each) never take each other's
place; nor does a group's job that asks late, having waited for a runner
while the queue built the group again, nor the earlier run run again, take
the newer group's; nor a run of another workflow. The job of the group let
go says so, and with a gate (`fail-missed`, `fail-on-expectations`,
`fail-no-expectation`, `fail-on-error`) fails, its status a failure on that
group's head: the head of a group the queue built again since, which it no
longer reads. A group's backtest never takes the place of a pull request's
own backtest of the same number, nor of a group of another pull request or
of another branch's queue, nor a pull request's newer commit of a group's;
a pull request's run of an earlier commit that asks late takes no newer
commit's place either.

The rules are read from git, and `render` run, in the job as before;
`expect` is read from both commits and held by serve, and the job's gate
(`fail-on-expectations`, `fail-no-expectation`) reads the summary line as it
reads Lapilli's. `fail-missed` holds the change to serve's incidents: the
rules that differ are judged by the backtest, the rules left alone by
serve's record of them, which rules caught each incident: a
catch counts only where the rule was then the rule it is after the change,
as parsed: a rule serve reads from Prometheus's rules API, which prints
its expression again (`sum by (a) (x)` for `sum(x) by (a)`, `5m` for
`300s`, its `for` in seconds), is the rule its file writes. Where the
record can't settle an incident (serve doesn't run the rule as the pull
request has it, its runs don't cover the incident's time, or a rule
written otherwise then caught it), serve replays the rules left alone
over that incident, with the lane's share of the rate and within its
limit: the incident is then caught, or missed (the job fails), or, where a
rule couldn't be replayed, a rule left alone fails the checks a rule that
differs passes (it isn't replayed, and the request isn't refused for it),
or the limit was reached (`missed_limited`: 500 rules left alone at most,
the requests it plans, the time), not known, which fails the step as a
gate that can't judge
([backtests.md](design/backtests.md#held-to-the-incidents-step-4)). An
incident a Grafana rule or a Loki ruler's rule caught, left alone, is
replayed where the record can't settle it, as any other. A rule file's group with no `interval` runs at Prometheus's
`evaluation_interval`, which serve reads from `/api/v1/status/config`
with `--loaded-rules`: where that isn't served (most managed services
don't serve it), or doesn't say it, or the rule is
vmalert's, the group is another than the one the rules API says, and its
rules are replayed as the file has them. Prometheus's rules API doesn't
say a group's `query_offset`, so serve's record of a rule read from it is
of the rule without one. A file group that gives one is another rule,
replayed with its offset; one that gives none is that rule, whatever
offset the group Prometheus ran had
([backtests.md](design/backtests.md#held-to-the-incidents-step-4)).
`status` works as without it. Serve runs no scenario a pull request's expectations name
(`scenarios:`, promtool test files): each is said as not run through
lapilli serve, and `promtool` is refused with `serve-url`; run `promtool
test rules` in a step of its own. Serve decides where the history is and what judges the
firings, so the settings for those (`prometheus-url`, `incidents`,
`impact`, `match`, `--lead`, `--from`, ...) are refused with it: of the
arguments, `--since` (whole days, 1 to 14), `--tz` and `--rules-select`
are sent. Grafana-managed rules in `paths`, and a Loki ruler's in
`loki-paths` (`LOKI_PATHS`), are backtested only on the data sources the
rules serve runs read already: any other is refused, naming none of
serve's.

Turning `--grafana-searches` on allows this: whoever may ask for a backtest
can learn how queries the rules in effect already ask would have fired at
other numbers (a threshold, a `for`), and nothing of other queries.

With `--grafana-searches N`, a Grafana rule on Elasticsearch or
OpenSearch is searched only when every search it asks is one a rule serve
runs asks already, alike in all the data source is sent (its uid and type,
the refId, the query, metrics, aggregations, time field, `intervalMs`) and in
its `relativeTimeRange`: a changed threshold, reducer, expression or `for`
is backtested; a changed or new query is left out on both sides, with why.
Backtest that one with
[`lapilli verdict --compare --grafana-searches`](verdict.md#grafana-rules-on-elasticsearch-and-opensearch)
in the job itself, with a token of the job's own. Both sides of a request
share `N` and `--grafana-searches-per-rule`; the period isn't shortened, so
a rule past a cap is left out, with the flag and the most whole days that
would fit (give fewer with `since`). No room or sweep is worked out for a
searched rule.

The comment's heading says it was judged by lapilli serve's
record, and reads differently where that record does: catches judged
against the incidents and impact windows serve keeps, firings by its days
(or weeks, with `--record-by-week`) and settings. The recipes' README has each CI's token, what is sent, and
what is refused ([Through lapilli
serve](../recipes/backtest/README.md#through-lapilli-serve)).

## Without a CI job

[recipes/watch](../recipes/watch) backtests pull requests that no CI job
starts: it runs beside `lapilli serve`, lists the open pull requests of the
repositories it is given, and runs the recipe's own script for each head it
hasn't backtested, through serve's backtest port (above). The comment and
the commit status are the ones a CI job writes. No file is added to the
repositories, and no runner is needed. It watches repositories on GitHub,
Gitea and Forgejo, GitLab, Bitbucket Cloud, and Azure DevOps.

**It backtests what the pull request itself changes, not the merge.** The
watch compares the pull request's head with the rules of the last commit it
shares with the branch it goes into (`git merge-base`). It never takes the
host's merge commit. So what the target branch changed since the pull
request left it isn't in the comparison, such as an expectation's budget,
and a push to the target starts no new backtest. A CI job that checks out
the merge (GitHub's default for `pull_request`, and the action above)
backtests the merge with the target as it then is. **To have a merge's
backtest, use the CI recipe.** Where a merge queue runs, use the CI recipe
on `merge_group` ([A merge queue](#a-merge-queue)), or name the queue's
branch in the repository's `QUEUES` (below) so that the watch sets the status
on the merge group's head; without either, don't require the watch's status
on that branch, as it sets none on a merge group.

It also differs from a CI job in these:

- **Forks' pull requests are never backtested**, and get no comment and no
  status.
- **Nothing a commit holds is run.** `RENDER`, `RENDER_PREPARE` and
  `PROMTOOL` are refused: rules rendered from a chart or Terraform keep the
  CI recipe.
- **Its settings are its own**, a file it is given (the chart's
  `repositories`), which a pull request can't change.
- **A head is asked again by pushing a commit.** There is no job to run
  again.

Have the watch or a CI job set `lapilli/backtest` on a repository, not both:
the later would stand. A `KEY` of its own keeps the two apart. A branch rule
that requires the status should require it from the watch's GitHub App, as
anyone who may push can set a status of any name.

To set it up, with the chart:

1. Turn serve's backtest port on (`serve.backtest`), with a plain token of
   the watch's own: a `token_file` entry of the trust file, its Secret in
   `serve.backtest.tokens`.
2. Make a GitHub App with Contents (read), Pull requests (write) and Commit
   statuses (write), no webhook, and install it on the repositories
   watched; add Merge queues (read) only for a watch with `QUEUES`. Put its
   private key in a Secret.
3. Turn the watch on:

```yaml
serve:
  backtest:
    enabled: true
    trust: {configMap: {name: lapilli-backtest-trust}}
    tokens: [{secretName: lapilli-watch-serve, key: token}]
    watch:
      enabled: true
      image: registry.example.com/tools/recipes:1.0 # sh, git, curl, jq, openssl
      clientId: Iv23liEXAMPLE
      installationId: "12345678"
      keySecret: {name: lapilli-watch-app}
      login: "lapilli-watch[bot]" # the App's account: SLUG[bot]
      serveTokenSecret: {name: lapilli-watch-serve}
      repositories:
        - {repository: example/monitoring, id: 123456789, PATHS: alerts, FAIL_MISSED: true}
        # and, for a branch whose merge queue the watch is to set the status of:
        - {repository: example/service, id: 123456790, PATHS: alerts, QUEUES: main}
```

```yaml
# trust.yaml, the ConfigMap's
trust:
  - name: watch
    token_file: /var/run/lapilli/backtest/tokens/lapilli-watch-serve/token
```

**On Bitbucket**, a commit status names no one who set it, so the watch
never takes one as its own: it keeps its own record of what it backtested,
and after that record is lost every open head is backtested once more,
editing the same comment, within serve's bounds on the watch's entry. The
chart's record lasts as long as the pod (its `emptyDir`); `ONCE=true` needs
a `WORK_DIR` that lasts. Anyone with write access can set a status of the
`lapilli-backtest` key on a head, as with the CI recipe; the watch's run of
that head sets its own status over it.

For another host, set `host` to `gitea` (and `env.GITEA_API`), `gitlab`,
`bitbucket` (and `env.BITBUCKET_USER_UUID`) or `azure-devops` (and `env.AZURE_DEVOPS_ORG_URL`), give its token in
`tokenSecret`, and name the repositories as
[the watch's README](../recipes/watch/README.md) says for that host. A
GitHub App alone mints short-lived tokens: each other host's token is a
long-lived secret, rotated by whoever made it.

Where you require the watch's status, note that `FAIL_ON_ERROR` is `true`
for the watch unless a repository says `false`, so that a backtest that
failed doesn't pass it. A repository with `QUEUES` can't say `false`: the
queue merges on a group's first success, so the watch refuses the file.

One watch is one asker of serve's port: its repositories share the 3
backtests of an entry that may wait and its `hourly` (30).
[recipes/watch/README.md](../recipes/watch/README.md) has every setting,
running it outside the chart, and what it keeps.

### The doorbell: a webhook that wakes the watch

The watch lists at each `POLL` (a minute, five on Bitbucket), so a push is
seen within that. With `lapilli hooks`, the code host's webhook rings a
doorbell instead: it says which repository to look at again, and the watch
lists that repository within seconds, as a round does. **A delivery is
believed for nothing but the repository's id.** No commit, branch, pull
request number, title or user it carries is read for what to backtest: the
watch asks the host with its own token, so a stolen webhook secret can make
the watch list a watched repository at most once in 10 seconds, and no more.
A delivery that is lost, or refused, costs time, `POLL`, never a wrong
status.

`lapilli hooks` is a Deployment of its own, with Lapilli's image, apart from
the watch's pod and from serve's: it is reached from the internet and holds
no token of the host's and connects to nothing (its NetworkPolicy has no
egress). It reads the watch's own `repositories` file for the ids it wakes
for, so the two can't drift, and answers only the watch's pod, on a port
that isn't exposed, which ids are waiting (`GET /wakes`, no authentication:
the NetworkPolicy keeps it to the watch's pod, which on a cluster whose
network doesn't enforce NetworkPolicy leaves it open to the cluster: someone
there could delay a wake to the next round and learn which watched
repositories had a delivery, not more). The watch asks every 2 seconds,
lists a repository named at most once in 10 seconds however many
deliveries came (one within 10 seconds of a list waits for the 10 seconds,
and isn't dropped), and not while the host's rate limit has it paused. With the doorbell
on, the chart sets `POLL` to 15 minutes unless `serve.backtest.watch.poll`
says otherwise: a round to catch what a delivery missed.

```yaml
serve:
  backtest:
    watch: {enabled: true, host: github, poll: ""} # as above
    hooks:
      enabled: true
      webhookSecret: {name: lapilli-hooks-webhook, key: secret} # the webhook's secret, 32 bytes to 4 KiB
      from: # the ingress controller's pods, as NetworkPolicy peers
        - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: ingress-nginx}}
      ingress:
        enabled: true
        className: nginx
        hosts: [lapilli-hooks.example.com]
        tls: [{secretName: lapilli-hooks-tls, hosts: [lapilli-hooks.example.com]}]
```

The doorbell is reached only through an Ingress with TLS (or a load
balancer in front that ends it: `ingress.loadBalancerEndsTLS`); its Services
are ClusterIPs, and the chart offers no LoadBalancer or NodePort for it.
Its URL is `https://HOST/v1/hooks`. Prometheus reaches its metrics through
`serve.networkPolicy.metricsFrom`.

**What the Ingress in front of it must do.** The doorbell reads a body only
5 seconds once it has a place (4 places for deliveries and, apart, 4 for
chat), so that someone who trickles a body can't hold the places for the
request's 20 seconds. Two things are the Ingress's, both said by the
controllers' own documentation (read on 2026-12-15, documentation only: no
controller of any of them was run for this):

- **Buffer a request's body before passing it on**, so that a slow sender
  holds the Ingress's connection and not a place of the doorbell's.
  ingress-nginx does by default (`proxy-request-buffering` is `on`, its
  [ConfigMap's options](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/configmap/)).
  Traefik needs its Buffering middleware, which "reads the entire request
  into memory (possibly buffering large requests into disk)" before it
  forwards it ([Traefik's Buffering middleware](https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/buffering/)).
  A controller built on Envoy (Contour, Envoy Gateway, Istio) needs Envoy's
  buffer filter, which "wait[s] for a fully buffered complete request"
  ([Envoy's buffer filter](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/buffer_filter)).
- **Let through a body of the most a host may send**, so that the doorbell,
  which answers one past 1 MiB with 202 and drops it (a host counts a
  refusal toward switching the webhook off), answers it and not the Ingress.
  From the documentation, not a real account's: GitHub's webhook payloads
  are "capped at 25 MB"
  ([GitHub's webhook events and payloads](https://docs.github.com/en/webhooks/webhook-events-and-payloads)), and
  GitLab's "maximum webhook payload size is 25 MB", a merge request
  description at most "~1 million characters / ~1 MB"
  ([GitLab's instance limits](https://docs.gitlab.com/administration/instance_limits/)). A
  description of about 1 MiB of line breaks is 2 bytes each in JSON, three
  copies in an update (`object_attributes` and, twice, `changes`), about
  6 MiB, more if GitLab escapes `<` as `\u003c`: a limit of 4 MiB would
  have the Ingress answer 413 for it. ingress-nginx's `proxy-body-size` is
  `1m` by default and answers 413 itself past it: set
  `nginx.ingress.kubernetes.io/proxy-body-size: 32m` in `ingress.annotations`
  ([ingress-nginx's annotations](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/annotations/));
  nginx buffers a body larger than its buffer to a file on disk, which is
  what keeps a slow sender off the doorbell's places, and why the limit
  shouldn't be larger than a host sends. Traefik's Buffering middleware has
  `maxRequestBodyBytes` (0, unlimited, by default; past it, 413): 33554432.
  Envoy's buffer filter has
  `max_request_bytes`, required (past it, 413)
  ([the filter's configuration](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/buffer/v3/buffer.proto)).

The doorbell keeps no limit by the sender's address: behind an Ingress every
request comes from the controller, and `X-Forwarded-For` is the sender's to
write. Where the Ingress can limit by the real client address (its own rate
limit), that is the place for it.

Set up the webhook on the host, to send JSON to that URL, with the secret in
the Secret above. What each host's documentation says (read on 2026-12-15;
**none of it has been run against a real account**, and what only one could
confirm is marked):

| Host | Where, and which events | What proves a delivery |
|---|---|---|
| GitHub | a GitHub App's webhook (one for every installation) or a repository's: content type `application/json`, event Pull requests | the secret: `X-Hub-Signature-256`. The SHA-1 `X-Hub-Signature` is never taken |
| GitLab | a project's webhook, or a group's (Premium and Ultimate, the group Owner's): Merge request events | the signing token (`whsec_`, base64; GitLab 19.0 behind a flag, 19.1 generally available): `webhook-signature` over the id, the timestamp and the body, the timestamp within 5 minutes of the doorbell's clock; or the older secret token, `X-Gitlab-Token`, which GitLab advises against for a new webhook |
| Gitea, Forgejo | a repository's webhook (their organisation and system webhooks weren't read), "Pull Request" and "Pull Request Synchronized". Which event a changed base sends isn't said: to confirm | the secret: `X-Gitea-Signature` and `X-Forgejo-Signature`, whichever are sent, all right. Optionally also the header you set, whole, in `authorizationSecret` (`Authorization`), checked first |
| Bitbucket Cloud | a repository's webhook, Pull Request: Created and Updated (that a push and a changed destination send "Updated": to confirm) | the secret: `X-Hub-Signature`, `sha256=` only |
| Azure DevOps | a project's Service hooks, a Web Hooks subscription each for "Pull request created" and "Pull request updated", filtered to the repository, resource details All (Minimal if an account shows it keeps the repository's id: to confirm), over HTTPS | basic authentication, no signature is offered: the Secret holds `USER:PASSWORD` |

A fork's pull request is dropped by the doorbell where the delivery says so
(GitHub and GitLab; Gitea, Forgejo and Bitbucket to confirm), so that anyone
who may open one on a public repository can't have the watch list the
repository every 10 seconds; the watch leaves a fork's out all the same.
Where a payload has no such field nothing is dropped, and the 10 seconds
hold. A delivery it can't verify is answered 401 and nothing is kept; one it
verified is answered 202 whether it was of a kind and a repository taken or
not (Azure DevOps puts a subscription on probation after another answer).
A delivery that finds all 4 places taken (`busy`), or whose body is past
1 MiB (`too_large`, never read further, nothing of it used), is dropped and
answered 202 too, where GitLab would count a refusal toward disabling the
webhook after four in a row and GitHub doesn't redeliver: the `POLL` round
finds the pull request. Azure DevOps alone is answered 503 with
`Retry-After: 1` for these two, and for a body cut by the 5-second read
deadline (which GitLab would count as a failure if it were a 400), which it
retries and counts as transient.
The log says a delivery's id as `delivery_header`, the sender's claim, where
no proof covers it (GitLab's signing token covers `webhook-id`, logged as
`delivery`).

**A GitHub merge queue's `merge_group` delivery** (event "Merge groups",
action `checks_requested`) wakes a repository whose entry has `QUEUES`, and
no other: nothing of it but the repository's id is read, and the watch asks
GitHub for the group ([A merge queue](#a-merge-queue)). Add the event to the
webhook only for such a repository.

### The chat command

With a chat tool's secret given, the doorbell also answers a command typed
in chat, **at once or not at all**: it posts nothing later and reads nothing
of serve's or the host's (it can reach neither). It is off for a tool until
that tool's Secret is named, and it asks serve's external URL
(`serve.externalURL`, or the ingress host it is worked out from) and, for
Gitea and Azure DevOps, `chat.webURL`.

Two things can be asked, in any tool, the same way:

- **`backtest LINK`**, a pull request's link under the host's web address:
  the repository is woken as a delivery wakes it (the watch's 10 seconds
  hold), and the answer says only that the watch was asked to look at pull
  request #N's repository again; the answer is the same whether the
  repository is watched or not. A head already backtested isn't run again:
  push a commit to ask again.
- **`rule NAME`**, or just the name: a link to serve's page for that rule,
  behind serve's own sign-in (the doorbell doesn't know serve's rules: the
  link is made whether the rule is there or not). A name that isn't letters,
  digits and `_ . : -` is answered with the link to serve's search page,
  with nothing of the name in it.

Anything else is answered with a fixed help text. No chat user is mapped to
serve's roles, and the command never approves or proposes a change, shows
the ledger, or runs a query: a person does that in serve, signed in.

| Tool | Route | How to set it up | The Secret holds | Who reads the answer |
|---|---|---|---|---|
| Slack | `POST /v1/chat/slack` | a slash command of an app of your own, its request URL the route | the app's signing secret (`chat.slack.signingSecret`) | only the user who typed it (`ephemeral`) |
| Mattermost | `POST /v1/chat/mattermost` | a custom slash command, method POST | the command's token, 26 characters (`chat.mattermost.tokenSecret`; the other secrets are 32 bytes to 4 KiB) | only the user who typed it (`ephemeral`) |
| Microsoft Teams | `POST /v1/chat/teams` | an outgoing webhook (public channels only), called by `@`-mentioning it | the webhook's security token, as Teams shows it (`chat.teams.tokenSecret`) | **the whole channel**: an outgoing webhook's answer appears in the same reply chain as the message; it holds nothing the asker didn't write and serve's address, but everyone in the channel reads it (that nothing narrows it: to confirm) |

Slack's app mentions and Teams' bots aren't taken: each answers later,
through the tool's API, which would need a route out of the pod and a token.
Answers are bounded: `chat.rate` a second in all (5 by default, 1 to 50) and
one a second for each chat user (a user's id is kept as it is, or as a short
hash of it where it is longer than 64 characters or outside `[0-9A-Za-z_.:@-]`,
as Teams' are), past which a fixed "busy" answer is given. Chat has 4 places of
its own for bodies, apart from the deliveries': a fifth request at once is
answered 200 with the fixed "busy" answer in the tool's own form (a 503 the
tool would show as an error) and counted in `lapilli_hooks_chat_busy_total`. A rule's link is
written in the tool's explicit link form (Slack `<URL|text>`, Mattermost and
Teams a Markdown link with the text in square brackets and the URL in parentheses), so that a trailing `.` or `:` of what was typed is not
taken from it.

```yaml
    hooks:
      chat:
        webURL: ""        # gitea and azure-devops: https://git.example.com, https://dev.azure.com/ORG
        slack: {signingSecret: {name: lapilli-hooks-slack, key: signing-secret}}
        mattermost: {tokenSecret: {name: lapilli-hooks-mattermost, key: token}}
        teams: {tokenSecret: {name: lapilli-hooks-teams, key: token}}
```

Outside the chart, `lapilli hooks -h` has the flags, and
[recipes/watch/README.md](../recipes/watch/README.md#the-doorbell) says what
the watch reads (`HOOKS_URL`).
