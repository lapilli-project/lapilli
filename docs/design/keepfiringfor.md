# A keep_firing_for backtested

Status: step 1 (`lapilli verdict`) and step 2 (`lapilli serve`) are built;
step 3 (`--sweep`, a pull request's `--sweep-changed`, and a proposal that
sets it) comes after.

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

Step 3, after:

- `--sweep RULE` gets a table of keeps beside its numbers and `for`s.
- A pull request that changes a rule's `keep_firing_for` alone is swept
  around it (`--sweep-changed`), as one that changes its number or `for` is.
- A proposal that sets a keep (`ledger.KindKeep`), on each way rules are
  changed.

## Not done, on purpose

- A keep for a rule that changed during the week: it has no one definition
  to try it on, as a longer `for` hasn't.
- A keep and a longer `for` tried together: each is suggested alone, and a
  sweep is where they meet.
- A keep longer than an hour, or worked out by a model: the steps are the
  values a person sets.
