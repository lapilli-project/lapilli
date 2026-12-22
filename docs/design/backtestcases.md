# A backtest for each question

Status: accepted, built in the same pull request. Under
[GOVERNANCE.md](../../GOVERNANCE.md) it adds flags to `lapilli verdict`, so
it is written down here; with one maintainer, it was merged before its week
was out. It builds on the replay ([states.md](states.md)), the near misses
of [how-it-judges.md](../how-it-judges.md#near-misses) and the comparison
of [compare.md](../compare.md).

## Why

People backtest alert rules for more than one reason. Each week they look
at whether the rules earn their pages; before a pull request merges, at
what it changes; after an incident, at whether an alert caught it, and
what would have; when a number or a `for` is in doubt, at which one to
write; when a change looks good over a week, at whether it holds over the
next. `lapilli verdict` answers the first two well. The other three could
be pieced together from `--from`, `--to`, near misses and runs side by side,
and nobody would.

Lapilli answers one question: whether an alert rule earns its page,
judged against what really went wrong. An option it adds has to keep to
that:

1. It changes what a person reads about catching, missing, black stones
   or how soon: never a question about anything but alert rules.
2. It replays the history kept. Made-up data is promtool's scenarios
   alone (`--promtool`, [expectations.md](expectations.md)).
3. It is off unless asked for: the report without it is as it was.
4. It measures. A person picks and changes; nothing here writes a rule.
5. It is no cloud's alone.

So three options, each for one question, and a page that says which
backtest answers which question.

## One incident: `--incident ID`

"Would these rules have caught this incident, and how soon?" A retro
asks it of one incident, and the rules a fix proposes.

- `--incident ID` takes one incident written down in `--incidents`, by its
  `id`. An id not there fails the run, naming the file. A window
  `--impact` finds has no id a person knows beforehand, so it can't be
  picked; given too, its windows are judged as ever.
- Without `--from`, `--to` or `--since`, the period is the incident and
  around it: from its start less the longest lead (`--lead`, a signal's
  own) and an hour, down to a whole `--step`; to its end (an hour
  after its start when it has none) and an hour, or longer: when the rules
  are known, the longest `for` of any of them (every version, and both
  sides with `--compare`), the longest lag they have (`--late`, a group's
  `query_offset`, a Grafana query's time range) and one step, when that is
  more than an hour; up to a whole step, and no later than now. A rule
  whose condition held from the start and fires after its `for`, once the
  incident is over, is thus still replayed. The incident must start before
  that end, or the run fails at once. With a period given, the incident
  must start in it.
- Every incident read is judged, as ever, so a firing about another
  incident in the same hours isn't black for this one. What is shown is
  the one incident.
- The report: the incident (id, title, when, labels), the rules that
  caught it, each with how long from its start (`Catch.Delay`; before it
  is negative, within `--lead`), linked, loose or by the service graph as a
  catch says; the rules that fired once it was over (`FiredAfter`); the
  near misses for it, worked out as for any incident nothing caught; and,
  when nothing caught it while a rule couldn't be replayed, that whether
  one would have isn't known (`NotKnown`); that is worded "nothing in
  time" when a rule fired once it was over, "nothing fired" when none did.
  A rule's stones over a window of hours say nothing of the rule, so
  neither stones nor noisy are shown, in the text or the JSON.
- The incident is the one written down in the file, by its `id` and
  start; a window `--impact` found with the same id is never it.
- With `--compare`: each side's catches, and one line saying how the
  change moves it: caught both ways and how much sooner or later, caught
  before and not after (with the rule that did), caught after and not
  before, missed both ways; or, when a side had a rule that couldn't be
  replayed and nothing replayed caught the incident there, that it isn't
  known, saying which side. `--fail-missed` fails when the change loses
  this incident (by id and start), not another in the same hours, and says
  which; the line is the gate's decision, so an incident it counts as
  not known (a rule after the change couldn't be replayed, a paused one
  among them) is never "lost". A comparison has no near misses. When
  nothing that decides when a rule fires differs, nothing is replayed:
  the incident is shown with a line saying it is caught as before and
  nothing was replayed, and no catches are made up for it.
- Text and `--json` only: `--markdown`, `--csv`, `--metrics`, `--push`,
  `--slack-webhook-file`, `--draft-expectations`, `--expect`, `--redact`,
  `--changed-only` (a rule left alone may catch it), and what counts a
  period's firings and pages (`--alertmanager-config`, `--work-hours`,
  `--sleep-hours`, `--shifts`, `--on-call`, `--responses`, `--rollouts`,
  `--deploys`) are refused with it, each saying why (a report of one incident is read
  by the people at its retro; expectations hold rules over weeks). The
  steps after the replays that look at the rules over the period (a longer
  `for` for noisy rules, firings with no record, rules that read nothing)
  are skipped: only near misses are looked for.
- `lapilli serve` doesn't take it.

JSON: an object `{"incident": …, "from", "to", "caught_by", "fired_after",
"near_misses", "not_known"}`; with `--compare`, `"before"` and `"after"`,
each `{"caught_by", "fired_after", "not_known"}`, and `"change"`, one of
`caught_both`, `lost`, `gained`, `missed_both`, `not_known`, with `"sooner_ns"` the
first catch's delay before less after (positive: sooner after) when caught
both ways. When nothing that decides when a rule fires differs, `{"incident",
"change": "unchanged", "replayed": false}`: no period, no sides.

## The number and the `for`: `--sweep RULE`

"Which number, which `for`?" Near misses answer it for one incident and a
noisy rule's longer `for` for its black stones; a person choosing wants
both at once, over the period, and to know whether what looks best holds.

- `--sweep RULE` names one alert rule, exactly, of the rules replayed
  from one version (`--rules` without `@TIME`, `--loaded-rules`,
  `--grafana`, `--ruler`, `--loki-rules`). A name no rule has, or two
  rules have, fails the run. It needs incidents (`--incidents` or
  `--impact`): without them nothing is judged. Refused with `--compare`,
  `--alerts`, `--firings`, `--incident`, `--by-week`, `--markdown`,
  `--csv`, `--metrics`, `--expect`, `--draft-expectations`, `--push`,
  `--slack-webhook-file`; `lapilli serve` doesn't take it.
- The `for`s: the rule's own, and of 0, 1m, 2m, 5m, 10m, 15m, 30m and 1h
  those a whole number of the rule's evaluations (`replay.Every`).
- The `keep_firing_for`s: beside the grid, the rule with its own number and
  `for` and its own `keep_firing_for`, each of `verdict.KeepSteps` that is at
  least one evaluation and not its own, and, in `--sweep-changed`, the one
  it had before (`replay.WithKeepFiringFor`: one more question for a
  Prometheus rule, a replay each for a Grafana rule). Judged as the grid's
  pairs are, by the same `SweepPart`s, into `SweepReport.Keeps`; the grid's
  rows, front and counts don't depend on them (`SweepJudge.AddKeep` counts
  them apart). Not for a rule that isn't `KeepSettable`, nor with
  `NoKeep` (a comparison's sweep of a rule that moved its number or `for`).
  [keepfiringfor.md](keepfiringfor.md).
- The numbers: of a rule with one number its condition compares a value
  with whose values can be read (`rules.Bound`, `Values`, not `Unless`),
  that is a Prometheus or Loki rule (not Grafana's), and whose number
  isn't 0: its own, up to four round numbers on the side that holds more,
  out to `Bound.Furthest`, and up to four on the other, as far, in the
  same steps (`Bound.Sweep`). Otherwise only the `for` is swept, and the
  report says why the number isn't: it compares more than one number, its
  values can't be read, it is on the right of `unless`, a Grafana rule,
  its number is 0.
- One question to the history for every `for`: the rule asked with its loosest number, so the history returns
  every value any number swept would hold for, as `replay.Values` asks;
  each number keeps the samples it holds for (`Bound.Whole`). A replay
  looks back from the period's start by its `for` and `keep_firing_for`
  (and a placed group's interval), so a pair keeps the samples from its
  own look-back on, and fires them as `replay.Run` does (`fire`, `fireAt`,
  `stint.trim`). Every look-back is a whole number of steps (a `for` or
  `keep_firing_for` between two rounded up), so all are on one grid and one
  question answers them ([states.md](states.md), section 13). A pair is judged as it is fired
  and its firings let go of (`replay.Sweep`'s callback,
  `verdict.SweepJudge`), so one pair's are held at once. A Grafana rule's
  `for`s are each replayed on their own (`replay.WithFor`).
- Each pair is judged on its own, its firings against every incident
  (`verdict.Judge` of the one rule): firings, black stones, firings with
  no record; the incidents about the rule it caught and missed, the same set
  for every row: those `Options.About` says an alert of the rule could be
  about, by the label sets its firings carried (the rule's own labels when
  nothing fired) or the alerts the incident lists, and any a row caught; how long from their start its catches came.
- Held back: with a period of 14 days or more, the last 7 are kept apart.
  Rows are chosen on the days before them, and each row says how it does on
  the last 7 beside the rule as it is: `holds` with no more black stones,
  no fewer incidents caught and one of them better, `same`, or `worse`. A
  firing and an incident belong to the part they start in. Under 14 days,
  nothing is held back, and the report says to give `--since 14d` or
  more.
- The rows shown: the rule as it is, and those no other row beats on the
  days chosen on: as few black stones or fewer, as many incidents caught or
  more, and catches as soon or sooner, better in one. Up to 12, those that
  catch most first, then fewest black. `--json` has every pair.
- With fewer than 5 incidents about the rule on the days chosen on, the
  report says what they catch is too few to go by: rows differ by black
  stones alone.
- It picks nothing. The text ends: a row better on the days before that
  holds on the last 7 is one to try in a pull request, backtested with
  `--compare`.

JSON: `{"rule", "from", "to", "check_from", "number_swept", "why_not",
"op", "rows": [{"number", "for_ns", "now", "on_front", "chosen":
{"firings", "black", "no_record", "about", "caught", "delay_ns"},
"checked": {…}, "checked_vs_now"}]}`, `delay_ns` the median of the
catches' delays, absent with none; `checked` and `checked_vs_now` absent
when nothing is held back.

## Week by week: `--by-week`

"Does the change do the same each week?" A comparison over four weeks
adds them up, so one loud week can carry it, and a change that helps three
weeks and hurts the fourth reads as helping.

- `--by-week` goes with `--compare` alone (refused without it, and with
  `--incident` or `--sweep`).
- Weeks are counted back from the period's end. What is left at its start,
  under a week, is a row of its own, marked short, and left out of the
  tally.
- Each week, each side: the firings of the rules that differ (as
  `firings_before` and `firings_after` count, and those replayed for a
  recording rule), white, black and with no record, by when they start;
  and the incidents starting that week that the change loses and gains,
  from the comparison's incidents, decided as `--fail-missed` does
  (service-graph-only catches by `--depends-count-catches`; with
  `--fail-missed`, `Missed`, so a rule left alone that catches it
  counts). An incident not known (a rule that couldn't be replayed may
  have caught it) is neither lost nor gained, and not counted apart.
- A rule that differs and couldn't be replayed on one side or both is left
  out of the firings, as the rule table leaves it, and said under the
  weeks (`left_out`).
- The tally, over whole weeks: in how many weeks black stones are fewer
  after, as many, more (the firings when nothing is judged); weeks with
  under 3 firings of the rules that differ on both sides together (judged
  ones, white and black, when judged) are too few, counted apart; and the
  weeks an incident is lost.
- Weeks are named by dates, or with the time when a boundary isn't
  midnight in the zone shown. "The same way each week" when every week counted
  goes one way.
- Shown in the text after the summary, in `--markdown` as a folded table
  in the comment right after the totals (a cut comment loses its end),
  in `--json` as `by_week`. No replay more: it is the
  comparison's own firings, cut by week. Under two whole weeks it says
  there is one week, nothing to set side by side.

JSON: `"by_week": [{"from", "to", "short", "before": {"firings", "white",
"black", "no_record"}, "after": {…}, "incidents_lost",
"incidents_gained"}]` on the comparison, and in the summary `"weeks":
{"weeks", "fewer_black", "as_many_black", "more_black", "too_few",
"left_out", "lost_in"}`, left out without `--by-week`.

## The numbers around a change: `--compare … --sweep-changed`

Status: built.

A pull request that moves a rule's number or its `for` picked one; the
backtest says what that one does against the rule before. Whether a number
near it would do better, and whether that holds on the last week, is the
sweep's question, asked today only with `--sweep RULE` or on the rule's
page in `lapilli serve`, apart from the pull request. A reviewer wants it
beside the change.

- **`lapilli verdict --compare … --sweep-changed`**, `SWEEP` in the
  recipes (the action's `sweep` input), `sweep` in a backtest asked of
  `lapilli serve` (a pull request's), and `sweep` in MCP's `compare`. Off
  unless asked. Refused with `--sweep`, `--incident`, `--metrics`,
  `--csv`, and without incidents (nothing would be judged).
- **Which rules.** Of the rules the change changes, those that tune: the
  same condition but for its one number (`SweepBound` reads a bound on
  both sides, the same but its value), or the same condition with another
  `for`, or both. Not a rule whose expression changes otherwise, one added
  or taken away, or one that differs in anything else that changes how it fires or
  what its alerts carry (labels, its group's interval, query offset, limit or
  placement), or whose `keep_firing_for` changed together with its number or
  `for` (one that changed alone is swept by its keeps,
  [keepfiringfor.md](keepfiringfor.md)): there is nothing around it to sweep,
  and the rule before, replayed with the rule after's settings, would be a
  rule that never was. A rule whose number
  changed but whose number can't be swept (a Grafana rule, values that
  can't be read) isn't either: the rule before wouldn't be a row. At most
  three, the first by name; the report says how many more there were.
- **What is swept.** The rule after the change, as `--sweep` sweeps one
  rule (`SweepBound`, `Bound.Sweep`, `replay.SweepFors`, `replay.Sweep`,
  `verdict.SweepJudge`), over the comparison's period, judged against its
  incidents as the after side is, the last 7 days held back with 14 days or
  more. The rule's number and `for` before the change are added to the
  grid, so the rule before is a row (`before`) beside the change (`now`).
- **What it says.** For each rule a table ("Around HighErrorRate's
  change"): the rows the sweep's front gives, the rule before and the
  change always among them and marked, each with its firings, black stones,
  incidents about the rule caught of how many, the median delay, and on the
  last 7 days whether it holds, is the same or worse than the change. Then
  one line: a row better than the change on the days chosen on that holds
  on the last 7 (`> 0.95 for 5m`), or that no row near it does. With fewer
  than 5 incidents about the rule, the note that what they catch is too few
  to go by. In the Markdown comment, each table folded, after the rooms.
  It picks nothing and fails nothing.
- **JSON.** `sweeps`, a `SweepReport` for each rule as `--sweep --json`
  gives it, its rows marking `before`; `sweeps_more`, how many rules that
  tune weren't swept; `sweeps_cut` when time ran out. The summary has the
  count of rules swept and of those with a row that does better and holds
  (an addition).
- **Bounds.** Each sweep asks one question per grid, as `--sweep` does,
  within what is left of `--timeout` after the comparison. In `lapilli
  serve`, after holding the change to the incidents and after the rooms,
  within half of what is left (none with under a minute, said as cut); and
  each pair counts as a rule toward the 50 a backtest through serve
  replays, with the rules that differ: the pairs nearest the change (by
  steps of the number, then of the `for`) are swept and the rest left out
  and said, so a sweep learns no more of the history than a pull request
  that wrote those rules would, and an entry's day stays bounded as
  docs/serve.md says. MCP's `compare` (editors, `--mcp-compare`) sweeps the
  grid whole, as its `sweep` does.

## Sweeping a Grafana rule's number

Status: accepted, built with the rooms of numbers that can't be read
([room.md](room.md)).

A Grafana rule's number is in its threshold or math expression, and its
`for` in its states: each pair is a replay of its own (`replay.WithFor`
with the number set in the expression). So it sweeps a cross, not the
grid: its own `for` with each number `Bound.Sweep` gives around its own
(up to nine), and its own number with each `for` (as now), each a replay,
within `--timeout`; in `--sweep-changed`, the rule before's number and
`for` added as rows. The numbers are those of the one number its condition
compares, as `SweepBound` reads it from the expression (a classic
condition's or a threshold's single number, a math expression's
`$A > 5`); one with several is below, one with none sweeps its `for`
alone, saying why. The report says the grid is a cross.

## Grafana's grid

Status: built.

- **The cross stays the default.** It is what keeps a sweep's cost near a
  Prometheus rule's one or two questions: at most 17 replays for one number,
  where every pair is up to 81. `--sweep-grid` (serve: the request's
  `sweep_grid`, MCP's `grid` and `sweep_grid`, a box on the rule's page,
  `SWEEP=grid` in the recipes) asks for every number with every `for`. The
  report says the replays taken and, of a cross, those of the grid, so the
  cost is read before the grid is asked for.
- **The bounds are the ones there are.** `--timeout`; 90 seconds on the rule's
  page and over MCP's `sweep`; MCP's `compare`, what is left of its time; and
  through serve's backtest port each pair counts toward the 50 rules a
  backtest replays, so a grid replays no more than a cross would have been
  allowed: the pairs nearest the change are kept and the rest said as left
  out.
- **The rule's page and MCP's `sweep`** hold a Grafana rule's sweep to as
  many replays as a backtest through the port replays rules (50), the pairs
  nearest the rule as it is, and, when the 90 seconds run out, answer the
  rows judged so far, with the rest counted (`left_out`): the rule as it is
  is replayed first. Both say so. The cross is never cut by the count.
- **Several numbers.** A threshold's range, a math expression's comparisons
  joined by `&&` and `||`, and classic conditions have several. Each is tried
  around its own (`Bound.Sweep`) with the others held, beside the `for`: the
  cross is its own `for` with each, and its own numbers with each `for`; the
  grid each with each `for`. Numbers aren't moved together: that is the
  product of their lists, thousands of replays, and a row that moved two
  wouldn't say which did it. At most 4 are moved, so that the replays are
  bounded by the grid of four (297). Each row says which number
  it moves; the rule before a change, when the change moves several, is a row
  naming each. `--redact` names each by its place (`number 2`), as what it
  compares can name metrics.
- **What isn't moved alone, said.** A comparison with a value worked out
  (`$B > $C`, `$A > 2 * 5`), one inside arithmetic other than a scaling, and
  a ref of an earlier step that compares are held, each listed with why. A number 0
  has no round numbers around it. A range's end isn't tried past its other
  end: Grafana takes a classic condition's two either way round, so past it
  is another range, not a stricter one. Comparisons of one value that `&&`
  or `||` join into a range (`$B > 0.9 && $B < 0.99`) are ends of one too.
  Only comparisons reached by `&&` and `||` alone are: under `!` or a
  scaling the condition doesn't write how the two are joined (`!($B > 0.9 &&
  $B < 0.99)` is outside the range), so no range is read there, and each
  number is swept as any other, which can take one past the other.
  Where a limit leaves fewer steps than a sweep takes, the picks are spread
  over those left. A recovery threshold
  (`unloadEvaluator`) is held, and the alert's number isn't tried past it,
  as Grafana takes it on one side only. This is read from Grafana's
  documentation and source, not from a rule saved in a real Grafana.

## Which backtest for which question

A page, docs/backtest-questions.md, linked from the docs' index and from
verdict.md: the question, the command and its flags, what to read in the
report. Every week; before a merge; a new rule; after an incident; which
number or `for`; whether a change holds each week; metrics that arrive
late; pages at night; rules changed during the period; alerts reading
recording rules; Grafana's rules, Loki's and a cloud's alarms. And what
it won't answer, by the list above.

## Not done, on purpose

- What-if traffic ("twice the load"): made-up data, a simulator's
  question. A promtool scenario is where made-up series belong.
- A number or `for` worked out by a model, or anomaly detection: Lapilli
  has no model of its own (ROADMAP.md, Not planned).
- Applying a sweep's row: a person proposes it; a change goes through
  `--compare` and a pull request, or `lapilli serve`'s proposals.
- Backtesting anything but alert rules: a dashboard, an SLO report, any
  query.
- Stage against production: two runs with another `--prometheus`.

## Left for later

- Nothing for now: `--sweep` and `--incident` through serve and MCP, and
  `--by-week` in a pull request backtest through serve, are built
  ([servequestions.md](servequestions.md)), and a Grafana rule's number is
  swept above.
