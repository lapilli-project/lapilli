# How much room a catch had

Status: accepted, built in the same pull request. It adds a flag to
`lapilli verdict` and lines to the backtest on an incident's page in
`lapilli serve`, so it is written down here under
[GOVERNANCE.md](../../GOVERNANCE.md). It is the other side of near misses
([how-it-judges.md](../how-it-judges.md#near-misses)) and keeps to the five
rules of [backtestcases.md](backtestcases.md#why).

## Why

Near misses say, of an incident nothing caught, how little a rule would
have had to change to catch it. Nothing says the other side: of an
incident a rule did catch, how much it could have changed and still caught
it. That is the question a person asks before tuning a rule for noise. A
rule fires too often; its `for` goes from 5m to 10m, or its number from
0.9 to 1.0, and a catch that cleared the old number by a hair is gone. The
report after the change says so, if anyone backtests it. Before anyone
changes anything, the catches that a small change would lose are the ones
to know about: an incident caught only barely is one a metric's drift, a
new dashboard's rounding, or a well-meant noise fix can lose.

`--sweep` answers it for one rule named in advance, over a grid. This
answers it for every rule that caught something, at once, and per
incident, so the fragile catches surface without anyone naming them.

## Room

**The room of a catch** (rule R caught incident I, as `CaughtBy` says):

- **By its `for`:** the longest `for`, in whole evaluations of R
  (`replay.Every`) and a week at most (`nearFor`), with which R would
  still have caught I. Of the stretches R's condition held about I (the
  firings of R with no `for`, `replay.Held`, as near misses ask), each
  fires with a `for` of d at its start plus d, if it still held then; it
  catches I if that is between I's start less R's lead
  (`Options.LeadFor`) and I's end (`EndOr(UnknownLen)`), and it is about
  I (`Options.AboutBy`). The longest such d over the stretches is checked
  as it would be: R replayed with it (`replay.Fired`), its first firing
  that catches I (`verdict.FirstCatch`), as `keep_firing_for` and the
  firing already on before (`firing.After`) decide. When that doesn't
  catch I, the way back to R's own `for` is halved, three times at most,
  and the longest that does is kept; R's own is known to.
- **By a number:** of R's numbers whose values can be read
  (`rules.Bound.Values`, not `Unless`, not 0, at most four:
  `nearBounds`), the strictest round number with which R would still have
  caught I, the others as they are. The values are read as near misses
  read them (`replay.Values`), and no question is asked beyond that. Each
  round number a value reached (`rules.Round` of each value that holds with
  R's own number, between the period's start and I's end), the strictest
  first, is fired from them with R's `for` and `keep_firing_for` from the
  period's start (`firing.FromSeries`, `firing.After`, as `firingWith`),
  and the first that catches I as `Catches` says is the most. At most 200
  are tried for a label set (the strictest hundred, and a hundred spread
  evenly over the rest), R's own last; none no stricter than the most
  another label set found, and 5,000 over all of them (`roomFirings`). `Reached` is what the value stayed
  past it for the `for` before that firing. The firing is exact, so the way
  back isn't halved. Of several label sets, the one with the most room is
  kept.

A stretch already holding where the history looked at begins isn't counted
by its `for`: it began earlier, when isn't known, and the replay that checks
it leaves it out. Each stretch's longest `for` is checked, the longest
first, four at most, before the way back from the longest is halved.

A number that can't be read this way (on the right of `unless`, a
Grafana range's) is replayed a fifth stricter, below. A rule with no number to read at all, even with no `for`, is looked at
by its `for`. A noisy one, one shared by name, one that
couldn't be replayed or that was judged from its history or what was
recorded, isn't looked at: what it caught is said to have room nobody
knows.

**Little room.** A catch has little room when a change Lapilli itself
would try would lose it:

- its `for` one step longer: the next of 5m, 10m, 15m, 30m, 1h, 2h above
  its own (the longer `for`s tried for a noisy rule), or twice its own past
  2h, would have missed I; or
- one of its numbers a fifth stricter (`NearBy`, the reach of near misses
  and of `--sweep`) would have: the strictest number that still catches
  is short of `b ± NearBy·|b|` on the side that holds less.

Little room is checked by replaying that one change, not read off the room
found: room isn't monotonic, and a shorter change can miss when a longer one
catches. The `for` takes one replay with the next step (in whole evaluations,
a week at most); a number is fired from the series already read with the
round number a fifth stricter, no new question. The row says `but 10m
misses` when the room found goes past a change that misses; `by_for` has
`next_ns` and `next_caught`, `by_number` `next` and `next_caught`. When that
change catches, the room is at least that far, so a row never says `none longer`
or `none stricter` beside a change that catches.

**Caught barely.** An incident is caught barely when each rule that caught
it, other than noisy rules, was looked at and has little room. One caught
also by a rule not looked at, or by one with room, isn't: it may well be
caught after a small change.

## Where it shows

- **`lapilli verdict --room`.** After near misses, the incidents caught
  barely, each with the rooms of the rules that caught it:

  ```
  Caught barely: each rule that caught these would have missed them with its "for" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter.
  INCIDENT  RULE           HELD             ROOM
  INC-12    HighErrorRate  reached 0.93     > 0.9 → 0.92 at most
  INC-12    HighErrorRate  9m from +1m      for 5m → 8m at most
  ```

  and a line with how many caught incidents were looked at and had room.
  `--json` has every room looked at (`rooms`) and whether the bounds or
  the time cut it short (`rooms_cut`). It is a step after the replays:
  `--extras-timeout` bounds it, and the progress line names it. Refused
  with `--sweep`, `--metrics`, `--csv` and `--extras-timeout 0`, none of
  which has the step; with `--compare` it is the comparison's own, below. `--redact` hides its
  incidents, rules and labels as it does near misses'.
- **`lapilli verdict --incident ID --room`.** When the incident was
  caught, the room of each rule that caught it, little room marked, in
  the one-incident report.
- **`lapilli serve`, an incident's page.** "Backtest it with the rules in
  effect now" says, of each rule that would catch it, how far its `for`
  and its numbers could go and still catch it, and marks little room. Its
  MCP tool (`incident`) returns the same rooms.

## In a comparison: still caught, with little room now

Status: accepted, built in its own pull request after the rest.
In the summary, `rooms` holds the counts (`looked`, `little_now`,
`little_before`, `cut`); the rows are the comparison's `rooms`.

A pull request that raises a number or lengthens a `for` to cut noise is
judged today by what it loses: an incident a rule caught before and no
rule catches after (`FAIL_MISSED`). One it keeps by a hair passes, and the
next such pull request loses it. The comparison says which incidents the
change keeps, but with little room now.

- **`lapilli verdict --compare … --room`**, `ROOM` in the recipes (the
  action's `room` input), `room` in a backtest asked of `lapilli serve`
  (a pull request's), and `room` in MCP's `compare`. Off unless asked, as
  `--by-week` and `--intervals` are.
- **Which catches.** Of the incidents a rule that differs (changed or
  added) catches after the change, the first twenty, five such rules for
  each, as in a report: the rooms of those rules after the change, worked
  out as `source.Rooms` works them out, on the after side's rules; and of
  the same rules before it, on the before side's, for the same incidents.
  A rule added has no room before. Rules left alone aren't looked at: the
  question is what the change did. Each side has the bounds of a report
  (2,000 questions), within `--timeout` (or the backtest's timeout in
  serve), and says when they ran out.
- **What it says.** A row for each incident and rule whose catch has
  little room after the change and didn't before (or had none to measure,
  added): its room before and after (`for 5m → 40m at most` →
  `for 10m → 12m at most`). Beside it, the other rules that aren't noisy
  and caught the incident after the change, of those replayed: with one,
  the incident is still caught after a small change to this rule. Then a
  line with how many were looked at, how many have little room now and
  how many had it before too. `--json` and the summary have `rooms`
  (`incident`, `rule`, `before`, `after`, `others`) and `rooms_cut`; the
  Markdown comment a section "Still caught, with little room now",
  folded past ten rows, as the others are.
- **Nothing fails on it.** `FAIL_MISSED` is about incidents lost; little
  room is a warning to read. A flag to fail on it is left for later, once
  people have seen what it flags.

## In `lapilli serve`, kept: a rule's page, an incident's, the list

Status: accepted, built in its own pull request after the rest.

The backtest on an incident's page says the room of the rules in effect
now, when someone asks. What the rules as they stood had is worked out
once a week, as near misses are, and kept, so a rule's page can say which
of its catches were narrow without anyone asking.

- **Worked out with the digest.** Where the digest works out a week's near
  misses (`source.NearMisses`, with the versions in effect, the week's
  incidents and the quiet windows that excuse), it works out the week's
  rooms (`source.Rooms`), in the time the near misses leave of the same
  `--timeout`, and keeps them as near misses are kept: a result for the
  week (`ReplaceResult(ctx, "rooms", …)`), worked out again when the week
  is, and when it is cut short, what was kept for the incidents it found
  nothing for stays. No schema step: the results table holds any kind.
- **`--rooms` (default true), the chart's `serve.rooms`.** Off, nothing
  is asked of the history for it and nothing is shown; for a history that
  is paid by the question.
- **A rule's page.** Beside the incidents it nearly caught, those it
  caught with little room: each incident, its room by `for` and by number,
  and "but 10m misses" where it says so; with a count, `Caught with little
  room: 2 of the 9 incidents it caught that were looked at`.
- **An incident's page.** Under its catches, "Room in the catch" as the
  rules stood, kept, beside the backtest's with the rules in effect now;
  "Caught barely" in the warning colour when every rule that caught it
  that isn't noisy has little room.
- **The incidents list.** A caught incident caught barely says so under
  its catch, quiet, as "nearly caught by" does for a missed one.
- **API and MCP.** An incident's `caught_barely` (true, false, or left
  out when not looked at) in `GET /api/v1/incidents` and MCP's
  `incidents`; a rule's `rooms` in MCP's `rule`.
- **In every language**, the warning colour and the symbols the statuses
  use (◐).

## In a proposal's backtest, failing a pull request on it, and numbers that can't be read

Status: accepted, built in one pull request with the incident of a retro
in a pull request's backtest ([servequestions.md](servequestions.md)).

- **A proposal's backtest in `lapilli serve`.** A proposal changes one
  rule's number or `for`, and a person approves it on its backtest. Its
  backtest works out the rooms of that rule after the change and before,
  for the incidents it catches after, as `--compare --room` does (the
  rule alone, `RoomOptions.Only`), within the proposal backtest's time,
  when `--rooms` is on. The page shows "Still caught, with little room
  now" under the backtest, as the comparison's text says it, with every
  value (the page is the team's editors' and viewers', who see the history
  already). Kept with the backtest as its other results are, with no
  schema step (a field of what is kept); a backtest kept before has none,
  and the page says nothing.
- **Failing a pull request on it.** `--fail-little-room` (with
  `--compare --room`), `FAIL_ROOM` in the recipes (the action's
  `fail-room` input), `fail_room` in a backtest asked of serve: exits 1, as
  `--fail-missed` does, when a row of "Still caught, with little room now"
  is there: a rule that differs keeps an incident, but a step further
  would lose it now and wouldn't have before. A row whose before side
  wasn't worked out doesn't fail, nor do rooms cut for time: what isn't
  known never fails a pull request, and the comment says which weren't
  worked out. Off unless asked, refused without `--room`.
- **Numbers that can't be read.** A number in a Grafana rule's condition
  (its threshold or math expression's), or on the right of `unless`, has
  no values to simulate on. Its room by number is replayed, as near misses
  replay such a number (`byValue`): the rule with that number a fifth
  stricter, caught or not, one replay per number and incident window,
  within the same 2,000 questions; `most` and `reached` are left out (no
  values were read), `next` and `next_caught` say it. The text reads
  `> 0.9: 1.08 misses` / `1.08 still catches`, as through serve.

## Bounds

Twenty caught incidents (the first in the report's order, as near
misses take the first twenty missed), five rules for each, 2,000
questions of the history, within the period, `--timeout` and
`--extras-timeout`; the report says when they ran out. A rule's
questions for the incidents of one window are asked once for all of
them (`windows`, as near misses group them).

## Weighed against

- **On by default, beside near misses.** Rule 3 of
  [backtestcases.md](backtestcases.md#why): the report without the flag
  is as it was. It also costs questions of the history as near misses do.
- **Every catch, not the barely caught incidents.** A rule with little
  room beside another with plenty still sees the incident caught after a
  tuning pass. The table is of the incidents a pass could lose; `--json`
  has every room for those who want per-rule.
- **A fixed share for the `for` too (a fifth longer).** People move a
  `for` in steps, not by a fifth; Lapilli's own noisy-rule suggestion
  tries those steps. A number is moved in small round steps, and a fifth
  is how far near misses and `--sweep` look.
- **Room in a pull request's backtest ("kept, with little room now").**
  Left for later at first, as `--compare` needed the step on its after
  side; built since
  ([In a comparison](#in-a-comparison-still-caught-with-little-room-now)).

## Left for later

- Nothing for now: room in a comparison, in `lapilli serve`, in a
  proposal's backtest and failing a pull request on it are built above.

