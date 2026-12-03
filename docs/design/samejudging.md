# Judging alike in lapilli serve and lapilli verdict

Status: accepted, built in the same pull request. It adds a flag to
`lapilli verdict` and changes when an impact signal starts keeping the
record in `lapilli serve`, so it is written down here under
[GOVERNANCE.md](../../GOVERNANCE.md). It follows "6. The record, by day"
of [judging.md](judging.md) and does two of what it left undone.

## Why

A firing that caught nothing is judged only where the record was kept.
`lapilli verdict` asks at the firing's own time; `lapilli serve` asks of
the firing's day in `--tz` (or its week, with `--record-by-week`). So the
same firings and incidents give two numbers, at the three edges
judging.md lists: an incident later the same day, the day an incident's
two weeks end, and an impact signal read from mid-day. A person who runs
`lapilli verdict` in CI and reads `lapilli serve`'s pages, or who checks a
number of serve's by hand, finds them apart and can't tell which is
wrong. Neither is: they are judged by different units, and there is no way
to ask the CLI for serve's.

And serve keeps the record by an impact signal only from the first whole
week after its selectors first had data (`ImpactData.Floor` by
`WeekOnOrAfter`): a signal whose data starts on a Wednesday leaves the
firings of that Thursday to Sunday unjudged, though every day of them was
read whole. With the record judged by the day since 0.72, the week is
wider than anything else needs.

## `lapilli verdict --record-by day|week`

- `--record-by day` judges each firing by the record of its day in `--tz`,
  `week` by its week from Monday, as `lapilli serve` judges by default and
  with `--record-by-week`: `verdict.Options.RecordUnit` set to the day or
  the week of `--tz` (`RecordDay` true for days), as serve sets it, so the
  code that judges is the one code. Without the flag, a firing is judged
  at its own time, as before: the report is as it was (rule 3 of
  [backtestcases.md](backtestcases.md#why)).
- With `--impact`, the impact signal's floor is taken the same way: from
  the first whole day (or week) after its selectors' latest first sample,
  as serve takes it, not that sample's time.
- The report says it: `settings.record_by` (`"day"` or `"week"`) in
  `--json`, only with the flag, and a line under the text report's header.
- It goes with `--compare`, `--by-week`, `--incident`, `--sweep`,
  `--intervals` and every output; with nothing to judge (no incidents and
  no `--impact`) it is refused as the other judging flags are.
- `TestVerdictAndServeJudgeAlike` gains the third edge, and asserts that
  with `--record-by day` (and `week` against `--record-by-week`) the two say
  the same of every firing in all three, in UTC and in Seoul.

## An impact signal's floor by the day

- In serve, `ImpactData.Floor` and a named signal's start are the first
  whole day (midnight in `--tz`) after the latest first sample of its
  selectors, `DayOnOrAfter`, not `WeekOnOrAfter`; with `--record-by-week`,
  the week, as now, so that a week is judged whole there.
- The floor kept in the ledger (`data.floor`, in the signal's `data`, and
  `since`, moved to it) is what serve worked out when it read the signal.
  It is worked out again from each selector's first sample, kept in the
  same `data`, by the rule above when serve's leader starts and finds a
  floor that the rule in effect would put elsewhere (`Ledger.ReworkFloors`),
  and written back in one transaction that reads it again first; no
  schema changes. `since` moves with it: forward to a later floor, and back
  to an earlier one only where it stood at the old floor, never before the
  data's start. A replica that starts later finds nothing to move. A ledger
  opened by an older release reads the floor it finds, a day's: the older
  release judges from that day, which is what the data says.
- It judges nothing again: stones don't depend on the record, which is read
  when a page or a report is asked. Numbers change only where firings fall
  between a signal's first day and the Monday after it: they were unjudged
  and are judged.

## Weighed against

- `lapilli serve` judging each firing at its own time: its tallies are
  kept by day and rule, and a page reads them, not the firings; judging
  every firing at its time is reading every firing for every page.
- `lapilli verdict` judging by the day by default: every number a script
  or a pull request's gate reads of it today would change. Off unless
  asked.
- The floor by the firing's own time in serve, as the CLI without the flag
  has it: a day partly read would be judged partly, against the day's
  tallies counted whole.

## Left for later

- An incident's own edges by the day in the CLI (an incident later the
  same day, the day its two weeks end) are what `--record-by day` gives:
  nothing else to build. serve has no "at the firing's time" to offer, and
  none is planned.
