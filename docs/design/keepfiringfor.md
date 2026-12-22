# A keep_firing_for backtested

Status: step 1 (`lapilli verdict`), step 2 (`lapilli serve`) and step 3
(`--sweep` and a pull request's `--sweep-changed`) are built. A proposal that
sets a keep is left for later.

## Why

A rule whose condition comes and goes around its number fires, resolves and
fires again: each time a new alert, a new page, for one problem. The usual
fix is not a longer `for`, which delays every page and still lets the
condition's dips end the alert, but `keep_firing_for`: once firing, the alert
stays firing until the condition has been gone that long, so the dips are
one alert. Prometheus has it since 2.42, Grafana's rules have it ("keep
firing for"), and a cloud's alarms have their own name for it (AWS's recovery
period, Azure's time to resolve).

Lapilli says how often a rule's firings came soon after the last one
resolved (`refired`), and the board says "keep_firing_for" for a run of them,
but nothing says which one, or what it would have done. The backtests try
numbers and `for`s only. And no one has the number to go by: of the 1,557
alerting rules of the public rule sets pinned in `test/rulesets`, none sets
`keep_firing_for`.

## What it is

For a rule whose firings mostly came soon after the last one resolved,
the period is replayed again with longer `keep_firing_for`s, and the shortest
that would have kept every catch the rule had, firing at most half as
often, is suggested, with what it costs: its alerts resolve that much later.

**Which rules.** A rule replayed, the only one of its name, with at least as
many firings as make a rule noisy (`noisy_at.firings`), more than half of
them refired (`refired` × 2 > `firings`), whose source can set it. Not a
noisy rule only: a rule that catches every incident and pages five times for
each is worth one too. Its source can't set it, and the rule is passed over,
when it is a Loki ruler's (Loki drops it), a Datadog monitor or a New Relic
condition (neither has one), a Google Cloud alerting policy (Google closes
an alert by the condition's evaluation interval, whatever the policy says),
or a rule resolved by hand (Azure's `autoResolved: false`).
`rules.Rule.KeepSettable` says which.

**Which values.** `verdict.KeepSteps`: 5m, 10m, 15m, 30m, 1h, those longer
than the rule's own `keep_firing_for` and at least one evaluation interval
(a keep shorter than the interval keeps nothing). None past an hour:
`refire` is an hour by default, and an alert held for longer is one that
doesn't resolve when it should.

**Which is suggested.** The shortest of them that, judged as the rule was
judged:

1. keeps every incident the rule caught caught by it (and, where the rules
   are found noisy by what was done about them, every firing marked useful:
   as a longer `for` must), and
2. fires at most half as often.

A firing merged into the one before it is no new page, and the judging
says so as it does for any firing on at an incident's start: a firing that
began before an incident by more than the lead caught nothing, it was on
anyway. So a keep that joins a run of firings into the first of them loses
the catch of a later firing of the run, when the incident began more than the
lead after the run did, and is not suggested. `later` stays 0 for the same
reason: a merged firing starts where its first part did, and never catches
later than that.

**What it costs.** Every alert of the rule resolves up to the keep later
than its condition stops: a resolved notification that much later, an
alert on the dashboards that much longer. The suggestion says it, as the
longer `for` says how much later a catch comes.

**How it is replayed.** `replay.WithKeepFiringFor`, beside `replay.WithFor`.
For a PromQL rule (Prometheus, Mimir, Thanos, VictoriaMetrics, a cloud's
PromQL alarm) the condition is asked once, from where the longest keep
needs it (a firing held by a keep from before the period is one the replay
must see begin), and the firings worked out of it for each keep: no more
queries than one replay. A Grafana rule's keep is in its states, and each
value is a replay of its own, as each `for` of a Grafana rule is.

## Where it is said

Step 1, `lapilli verdict`:

- The report's `keep_firing_for_suggestions`, beside `suggestions` (the
  longer `for`s), each with `rule`, `keep_firing_for_ns`,
  `new_keep_firing_for_ns`, `before`, `after`, `incidents` and `later_ns`.
  A list of its own, so `suggestions` keeps its meaning: a program that reads
  `new_for_ns` there reads what it did.
- The text: a table after the longer `for`s, "Rules that fired again soon
  after resolving, that a keep_firing_for would hold as one alert, still
  catching every incident they caught", with the rule, the keep
  (`0s → 30m`), the firings (`24 → 4`), the incidents, and how much later
  its alerts resolve. In English, Korean, Japanese and Spanish.
- `--redact` aliases the rules' names in it as in `suggestions`.
- Like the longer `for`s, one of the extras: within `--extras-timeout`, not
  with `--incident`, `--metrics` or `--csv`.

Step 2, `lapilli serve`:

- The weekly digest works them out with the longer `for`s, for the rules
  that stayed as they were all week, in the same `--timeout`, and keeps them
  as `keep_suggestions` results of the week.
- The digest says them after the longer `for`s, in the same section; the
  rules list and a rule's page say a rule's own under its longer `for`
  where there is one; MCP's `rules` (`keep_suggestion`) and the digest's
  JSON (`keep_firing_for_suggestions`) give them beside the longer `for`s.
- The board: a pattern of one rule firing again and again, most of it
  refired, says last week's backtest of a keep for that rule where there is
  one ("with keep_firing_for 0s → 30m it fired 24 → 4, still catching 2"), as
  a pile-up says a longer `for`, and only when the digest's result is of last
  week.
- The demo has none yet. `lapilli demo`'s week has no rule most of whose
  firings were refired: the closest, CheckoutLatencyP99, fired 14 times and
  refired 2. The board's crash loop in `serve`'s test fixture is a ledger
  seeded with firings, with no history to replay a keep over.

Step 3, the sweep:

- `--sweep RULE`, and serve's sweep (the rule's page and MCP's `sweep`, which
  share `replay.SweepRule`), try the rule with its own number and `for` and
  each `keep_firing_for`: its own, each of `verdict.KeepSteps` that is at
  least one evaluation (`replay.Every`) and not its own, and, with
  `--sweep-changed`, the one it had before the change.
  `replay.WithKeepFiringFor` replays them after the grid, within the same
  context: one more question to the history for a PromQL rule, a replay each
  for a Grafana rule.
- They are judged as the grid's pairs are, by the same `SweepPart`s (on the
  days chosen on and, when the last 7 days are kept apart, on those, with
  `checked_vs_now` against the rule's own keep), into `SweepReport.Keeps`
  (`keep_firing_for` in the JSON), shortest first, each a `SweepRow` with
  `keep_firing_for_ns` (absent for none), `now` on the rule's own and `before`
  on the keep before a change. They are a list of their own: not on the front,
  and the grid's rows, `max_pairs` and `left_out` are what they were. The
  judge counts them apart (`SweepJudge.AddKeep`): their own label sets and
  catches don't change which incidents are about the rule for the grid's
  rows, so those are byte for byte what they were without.
- A rule that isn't `KeepSettable`, and a Datadog monitor, has no rows and
  `keep_firing_for_why_not` says why (its source has no `keep_firing_for` to
  set; it is resolved by hand). Out of time the grid's report stands, and
  the why says the time ran out; a Grafana sweep that is `Partial` keeps the
  keeps judged so far (its own first, then the others), and says so.
- The text has a second table under the grid's, "With each keep_firing_for,
  its number and "for" as they are:", with KEEP_FIRING_FOR first and the
  grid's other columns but its number and `for`, which are the rule's own.
  `SweepTextIn` says it, and the line that says why there is none, in each
  language. Serve's sweep page has the same table.
- A pull request's `--sweep-changed` sweeps a rule whose `keep_firing_for`
  alone differs (`verdict.Tuning.Keep`, `BeforeKeep`) by its keeps alone:
  its number and `for` didn't move, so there is no grid, and the keep
  before the change is a row, marked. The table is in the comment as a
  grid's rows are, with KEEP_FIRING_FOR first, and the line under it names
  the keeps that do better than the change and hold (`keep_firing_for 30m`).
  It counts in `swept`, and in `better` by the comparison the grid uses.
  A rule whose keep changed together with its number or `for` is still not
  swept: the rule before, replayed with the rule after's keep, would not be
  the rule that was. A sweep of a rule that moved its number or `for` leaves
  the keeps out (`SweepInput.NoKeep`), so the comment and the report of
  such a change are as they were.
- Not counted in the 50 rules a backtest through serve replays: a keep
  sweep of a PromQL rule is one question to the history, and of a Grafana
  rule up to 6 replays.

## Left for later

- A proposal that sets a keep (`ledger.KindKeep`), across every way rules
  are changed: Git files, Grafana's API, cloud alarms, rendered charts, undo
  and outcomes. The sweep says which keep to try; making it a change is
  another design.

## Not done, on purpose

- A keep for a rule that changed during the week: it has no one definition
  to try it on, as a longer `for` hasn't.
- A keep and a longer `for` tried together: each is suggested alone, and a
  sweep is where they meet.
- A keep longer than an hour, or worked out by a model: the steps are the
  values a person sets.
