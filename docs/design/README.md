# Design notes

Each note says what a part does, what it deliberately doesn't, what was
weighed against it, and what is left. A larger change starts as one
([GOVERNANCE.md](../../GOVERNANCE.md)). They are long; read the one for the
part you are changing. What a user needs is in [docs](../README.md), not
here.

## Judging and the replay

- [states.md](states.md): replaying what happens around a rule's condition
  (no data, missing series, `for`, a group's place in time)
- [fidelity.md](fidelity.md): the replay beside what really fired, kept
- [judging.md](judging.md): a lead per signal, episodes beside firings, a
  person's verdict on one firing, rows by label
- [signals.md](signals.md): impact signals, each named, with its own `for`,
  `match` and start
- [suggest.md](suggest.md): `lapilli impact suggest`
- [links.md](links.md): incidents judged by the alerts their tool linked
- [firinglinks.md](firinglinks.md): a link in each notification to its
  firing, where whoever got the alert says whether it needed action
- [responses.md](responses.md): what people did when a rule fired (pages
  acknowledged or not, changes on its target), and rules found noisy by it
- [dependencies.md](dependencies.md): an alert on a dependency catches
  its dependents' incidents, by the service graph the history keeps
- [ownmetric.md](ownmetric.md): catches judged only by an impact signal on
  the rule's own metric, said in `lapilli verdict`
- [recordingrules.md](recordingrules.md): a recording rule a change makes,
  written into the alerts that read it on both sides of a comparison
- [backtestcases.md](backtestcases.md): a backtest for each question: one
  incident, the number and the `for`, a change week by week
- [room.md](room.md): how much room a catch had: the longest `for` and
  the strictest number that would still have caught an incident, and the
  incidents caught barely (`--room`)
- [howsure.md](howsure.md): how sure a backtest is: its track record
  beside it in `lapilli serve`, and `--intervals` on precision
- [longfirings.md](longfirings.md): alerts still firing after
  `--long-firing`, shown whether or not they are judged
- [samejudging.md](samejudging.md): judging alike in `lapilli serve` and
  `lapilli verdict`: `--record-by day|week`, and an impact signal's floor
  by the day
- [servequestions.md](servequestions.md): the backtest questions in
  `lapilli serve`: one incident on its page, a rule's number and `for` on
  its page, week by week and ranges in proposals, pull requests and MCP
- [loki.md](loki.md): rules written in LogQL
- [grafanahistory.md](grafanahistory.md): what Grafana's rules really
  fired, from Grafana's own history
- [grafanajudged.md](grafanajudged.md): Grafana's rules that can't be
  replayed, judged from that history
- [grafanadatasources.md](grafanadatasources.md): Grafana's rules on
  Elasticsearch and OpenSearch, replayed through Grafana's query API
- [newrelic.md](newrelic.md): New Relic's NRQL alert conditions, replayed
  against New Relic's own data
- [history.md](history.md): rule versions from before the ledger began
- [quota.md](quota.md): sharing the history with the alerts that read it
- [content.md](content.md): what an alert says, checked
- [marked.md](marked.md): marked windows, shown and never excused
- [mutes.md](mutes.md): why a firing paged no one
- [routing.md](routing.md): who a firing reached, the alert manager's
  routing worked out and held to what it really sent

## What comes in

- [inputs.md](inputs.md): deliveries, on-call schedules, deploys, a cloud
  alarm's history, trackers' comments
- [recorded.md](recorded.md): firings recorded elsewhere, in the ledger
- [notifications.md](notifications.md): notifications as they were sent
- [datadog.md](datadog.md): Datadog's metric monitors, read as rules and
  replayed against Datadog's metric history (proposed)

## Changing rules, and checking a change

- [changes.md](changes.md): changing rules, with a person's approval
- [rollback.md](rollback.md): taking a change back when it misses an
  incident the rule as it was would have caught, approved with the change
  (accepted, its first step built)
- [rendered-changes.md](rendered-changes.md): changing rules rendered from a
  chart's template and values (proposed)
- [rulers.md](rulers.md): a managed Prometheus ruler's rules
- [alarms.md](alarms.md): a cloud's own alarms
- [backtests.md](backtests.md): pull request backtests through serve
- [runners.md](runners.md): pull request backtests on CI runners that
  aren't the code host's own, Jenkins first, and their ID tokens through
  serve (proposed)
- [codehosts.md](codehosts.md): backtests and changes on Bitbucket Data
  Center and Gerrit (proposed)
- [hooks.md](hooks.md): pull request backtests no CI job starts, and a
  chat command weighed (proposed)
- [expectations.md](expectations.md): what a rule was tested to do, kept
  and held to
- [recipe-names.md](recipe-names.md): the recipes' variables read through
  before 1.0, two renamed and read under their old names (proposed)
- [goals.md](goals.md): what an operations team holds its alerting to

## `lapilli serve`

- [serve.md](serve.md): a ledger of verdicts
- [work.md](work.md): what people keep in the ledger
- [ui.md](ui.md): the web UI
- [ui-renewal.md](ui-renewal.md): a designed look for the web UI and
  lapilli.dev (proposed)
- [site-scenes.md](site-scenes.md): lapilli.dev in scenes, with icons, the product's screens and motion on scroll
- [serve-fewer-words.md](serve-fewer-words.md): the web UI in fewer words, with icons
- [noc.md](noc.md): what an operations team asks of its alerts
- [reports.md](reports.md): reports people schedule themselves
- [digest.md](digest.md): the digest: what to do first, and its sections
  as data
- [trackers.md](trackers.md): tasks kept in step with a tracker
- [signin.md](signin.md): signing in
- [serveops.md](serveops.md): serve, run by the people who use it
- [postgres.md](postgres.md): the ledger in Postgres
- [replicas.md](replicas.md): replicas on one Postgres ledger
- [preflight.md](preflight.md): `lapilli preflight`
- [access.md](access.md): more languages, an accessible UI, provenance
  beside a release

## A first look

- [demo.md](demo.md): `lapilli demo`
