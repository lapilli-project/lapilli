# The backtest questions in lapilli serve

Status: accepted, built in the same pull request. It adds pages' actions,
MCP tools, API fields and fields of a pull request backtest's request to
`lapilli serve`, so it is written down here under
[GOVERNANCE.md](../../GOVERNANCE.md). It brings into serve what
[backtestcases.md](backtestcases.md) built for `lapilli verdict` (one
incident, the number and the `for`, week by week) and what
[howsure.md](howsure.md) left for later (ranges beyond a proposal's page).

## Why

`lapilli verdict --incident`, `--sweep`, `--by-week` and `--intervals`
answer four questions people ask of their alert rules. A team running
`lapilli serve` asks them where it already works: on an incident's page
after a retro, on a rule's page when its number is in doubt, on a
proposal's page and in a pull request's comment before a change goes in,
and through an agent over MCP. Today each means leaving serve for a
command line with serve's own history, incidents and record copied out by
hand, and nobody does.

The five rules of [backtestcases.md](backtestcases.md#why) hold here as
there: only questions about alert rules, the history kept, off unless
asked for, measuring and never writing a rule, no cloud's alone. And
serve's own: a replay runs with Lapilli's access, so one comparison runs
at a time (`s.comparing`; a person asking while one runs is told to try
again, a job waits), within `--timeout`, and only for those who may
already make one run (a team's editors on pages; MCP only with
`--mcp-compare` and its role, as `compare`).

Nothing here is kept in the ledger, and there is no schema change: what a
replay says is worked out again when asked, and what really fired stays
what is kept.

## One incident, on its page

An incident's page says what caught it as the rules stood then, from the
ledger, and its near misses. What it doesn't say is whether the rules in
effect now would catch it: rules changed since, a fix merged after a
retro.

- The page has "Backtest it with the rules in effect now" (`POST
  /incidents/{id}/backtest`, a team's editors, as backtesting a proposal
  again), shown when the incident counts and its hours are within what
  the ledger's runs replay (not before the runs began).
- It replays the rules in effect, as the runs replay them (`--late`,
  `--scrape-interval`, recording rules as runs read them), over the
  incident's hours as `lapilli verdict --incident` does: from its start,
  each rule looking back by its own `for`, to its end and `incidentPad`
  after, and no later than now less `--settle`. Judged against the
  ledger's incidents, record and people's verdicts over those hours
  (`replayCompared`'s inputs), so a firing about another incident of the
  same hours isn't black.
- The answer is `verdict.ViewIncident`'s: the rules that would catch it and
  how long after it started, those that would fire only once it was over,
  and those that nearly would (a shorter `for`, a nearer number). Beside
  it, from the ledger, the first catch then; the page says whether the
  rules now catch it, sooner or later by how much, or no longer. A rule
  that couldn't be replayed is said, and "not known" is said for the
  incident when the one that caught it then couldn't be.
- The answer is rendered in the response to the `POST` and not kept;
  asked again, it is replayed again.
- MCP: `incident` (under `--mcp-compare`): `{"id", "rule"?, "expr"?,
  "for"?}`. With only `id`, the view above; with a change to one rule (as
  `compare` takes it), `verdict.ViewIncidentChange`'s: whether the change
  catches it, and how much sooner, or that it isn't known.

## The number and the `for`, on a rule's page

- A rule's page has a tab, "Number and for" (`?tab=sweep`), with
  "Sweep it" (`POST /rules/{name}/sweep`, the rule's team's editors).
- It sweeps as `lapilli verdict --sweep` does (`SweepBound`, the `for`s of
  `sweepForOf`, `replay.Sweep` one question per grid, a Grafana rule's
  `for`s each replayed on its own, `verdict.SweepJudge` judging each pair
  as it fires), over the period a proposal's backtest takes (twelve weeks
  to now less `--settle`, or since the runs began), judged against the
  ledger's incidents, record and people's verdicts, the last 7 days held
  back, within `--timeout` and 90 seconds (it holds the one comparison,
  and the page has two minutes to answer). A rule serve doesn't replay, or
  can't, is said, as on its page.
- The tab shows the rows `SweepReport.Front` gives, the rule as it is
  first, each with its firings, black stones, incidents about the rule
  caught of how many, the median delay, and on the last 7 days whether it
  holds, is the same or worse; with fewer than 5 incidents about the rule,
  the note that what they catch is too few to go by. It picks nothing.
- A row that differs from the rule as it is in its number alone, or its
  `for` alone, has "Propose this", which makes the proposal a person would
  have made (`threshold` or `for`), backtested as every proposal is, and
  approved by a person. A row that differs in both has two, one for each,
  with a line that says each is backtested on its own: a proposal changes
  one thing, and its backtest, not the sweep's row, is what is approved.
- Rendered in the response, not kept.
- MCP: `sweep` (under `--mcp-compare`): `{"rule"}`, answering the
  `SweepReport` as `--json` gives it, every pair. An agent proposes a row
  with `propose`, for a person to approve.

## Week by week

- A pull request backtest's request takes `by_week` (the recipes'
  `BY_WEEK=1`): the comparison is cut by week (`Comparison.ByWeeks`) before
  the comment and the report are written, folded in the comment as
  `--markdown` folds it, `by_week` in the report. A serve that doesn't
  know the field refuses it as unknown; the recipes then send the request
  again without it and say so, as with `fail_missed`.
- A proposal's backtest keeps its rule's weeks (`weeks` in the backtest
  kept with the proposal, beside `before` and `after`): each week's
  firings, black stones and incidents lost or gained, before and after.
  The proposal's page shows them folded under the backtest with the
  tally (`weekTally`: fewer black stones in N of M whole weeks). A
  backtest kept before has none, and nothing is shown.
- MCP: `compare` takes `by_week`, answering `by_week` as the comparison's
  JSON has it.

## Ranges

[howsure.md](howsure.md) gave a precision its 95% Wilson range in
`lapilli verdict --intervals`, and on a proposal's page when fewer than
ten firings could be judged. In serve:

- The API: `precision_interval` (`low`, `high`) beside every `precision`
  of `/api/v1/summary`'s weeks, `/api/v1/rules` and `/api/v1/rules/{name}`,
  and so of MCP's `summary`, `rules` and `rule`; absent where there is no
  precision. A field added, as minor releases add them.
- Pages: a rule's page says the range beside its precision when fewer
  than ten of its firings over the weeks shown could be judged
  (`fewJudgedUnder`), quietly, as the proposal's page does. Lists and the
  overview don't: a column of ranges is read past.
- A pull request backtest's request takes `intervals` (the recipes'
  `INTERVALS=1`), as `--intervals` gives the comparison's precisions their
  ranges in the comment and `precision_interval` in the report. Off unless
  asked, as the CLI's.

## Weighed against

- Keeping an incident's or a sweep's backtest in the ledger, to show it
  again without replaying: a schema change for what can be worked out
  again, and what it says changes as the record and the verdicts do. A
  person asks once and reads it; an agent asks again.
- One proposal changing a rule's number and `for` at once, for a sweep's
  row: a new kind every source's change would have to write. Two
  proposals, each backtested, say the same, and either can be approved
  alone.
- Ranges in every list: a column of ranges beside every rule is noise for
  the rule whose precision rests on a hundred firings.
- A sweep of every rule at once, in a job: a replay of each rule's 81
  pairs every week, for a question asked of one rule at a time.

## Left for later

- A sweep in a pull request backtest (a rule's number in doubt in a pull
  request): the comment would need a table per rule.
- `--incident` against a pull request's change through serve (does the
  fix catch the incident of the retro): today `lapilli verdict --incident
  … --compare`, or MCP's `incident` with the change.
