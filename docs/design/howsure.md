# How sure a backtest is

Status: accepted, built in the same pull request. It adds a flag to
`lapilli verdict` and fields to what `lapilli serve` shows beside a
backtest, so it is written down here under
[GOVERNANCE.md](../../GOVERNANCE.md). It builds on the outcomes page
([serve-teams.md](../serve-teams.md#whether-lapilli-earns-its-keep)) and the questions of
[backtestcases.md](backtestcases.md).

## Why

A backtest says what a change would have done over the history kept:
this many firings fewer, that incident caught sooner. Two things it says
nothing of are how far such a number has held before, and how little it
may rest on. A rule that fired five times as proposed, three of them
catching something, reads as 60% caught; five firings can't tell 60%
from 20% or from 90%. And a team that has carried out a dozen changes
through Lapilli has already measured how its backtests came out, on the
outcomes page, where nobody reviewing the thirteenth looks.

Both answers are measurements of the history and the ledger, and change
nothing: the five rules of [backtestcases.md](backtestcases.md#why) hold.
What `lapilli verdict` prints without the new flag is as it was.

## A backtest's track record, beside it

`lapilli serve` measures each reviewed change to a rule a week and more
after it is carried out (`effect.changes` of `/api/v1/outcomes`): what
replaying the week before said it would fire, scaled by how that week
compares with the four before, against what it fired since. It is
`as-predicted` within a quarter, or two firings a week; otherwise
`otherwise`. That count is the track record, and it is shown wherever
serve shows a new backtest:

- on a proposal's page, under its backtest: of the changes measured, how
  many came out as predicted, and of the others how many fired more than
  predicted and how many fewer; then the same for the proposal's own rule,
  when one of its changes was measured; linking to the outcomes page;
- in a pull request's comment, backtested through serve, one line at its
  end, and `track_record` in its report;
- in the `compare` tool of serve's MCP, `track_record` in what it answers.

The counts are the outcomes page's, worked out by the same code at the
same hour (`outcomes` is cached for the hour): one test wherever it is
asked. A change that is still `measuring`, `superseded`, `no-baseline`,
`added`, `removed`, `resumed` or `unreplayed` isn't counted. Whether an
`otherwise` fired more or fewer is kept on it (`off`: `more`, `fewer`) and
shown on the outcomes page too. With nothing measured, nothing is shown:
a line that says "none yet" on every backtest of a new deployment would
be read past by the time it says something.

It is the record of the replay of the week before each change, not of the
backtest beside it, which may span twelve weeks: the same replay over a
shorter span. It says how far this deployment's history and rules have
let a replay predict; it doesn't make the new number more or less right.

The comment carries counts only, never a rule's name or an incident: what
a pull request's readers see of the ledger is as it was.

`lapilli verdict --compare` has no ledger, and prints no track record.

## How little a precision rests on: `--intervals`

`lapilli verdict --intervals` gives each precision it prints the range
it could be in, with 95% confidence, from how many firings were judged:
the Wilson score interval of `white` of `judged`, which holds at the
small counts alert rules have (where a normal approximation gives
ranges below 0 or above 1). In the report's PRECISION column and in
`--compare`'s, as text and Markdown: `60% (23–88%)`. In `--json`,
`precision_interval` (`low`, `high`, shares from 0 to 1) on each rule of
the report and of each side of a comparison, only with the flag. A rule
with no firing judged has no precision and no interval, as before.

It is off unless asked for (rule 3): a report's columns are read by
scripts as well as people. It changes no judgement: a rule is noisy by
`--noisy-firings` and `--noisy-precision` as before, whatever its range.

On a proposal's page, where a person approves a change on its backtest,
the range is said without a flag when fewer than ten of the firings of the
version proposed over the backtest could be judged: a notice beside the
backtest's other warnings (a span under a week, no record) that says how
many of those caught something, and the range. A span partly recorded has
firings that couldn't be judged, and they aren't counted; a backtest kept
before the count was has none, and no notice. Ten is about where the
range narrows to half: a rule that catches 5 of 10 could catch anywhere
from 24% to 76%. With no record, the firings aren't judged and nothing is
said.

## Weighed against

- A range on the numbers of firings, as a Poisson interval. The backtest
  replays one history for both versions: their difference isn't a
  sample's. Whether a difference holds from week to week is what
  `--by-week` answers.
- Holding a change from approval while its range is wide. A deployment's
  first weeks have few firings, and a change approved on them is undone
  in one step. It is said, as a short span is, not held.
- A track record of the pull request backtests themselves. Their
  predictions span the period asked, not the week the outcomes measure
  against, and many are never merged: there is no "after" to measure.

## Left for later

- Nothing for now: ranges in serve's API, a rule's page and a pull
  request's backtest through serve are built
  ([servequestions.md](servequestions.md#ranges)).
