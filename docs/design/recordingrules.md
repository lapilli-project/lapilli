# A recording rule a change makes, replayed

Status: accepted, built in the same pull request. Under
[GOVERNANCE.md](../../GOVERNANCE.md) this changes how a firing is judged in
a comparison, so it is written down here; with one maintainer, it was
merged before its week was out. The companion to
[backtests.md](backtests.md), whose pull request backtests it changes, and
to [states.md](states.md), whose replay it builds on.

## Why

A replay reads the history. A recording rule writes its series into that
history as it runs, so an alert that reads one is replayed against what the
recording rule in place recorded. Until now a comparison (`--compare`, a
pull request backtest, through `lapilli serve` too) listed a recording rule
that differs apart, and said that the alerts reading it were replayed
against what was recorded, not what the change would record
(`recording_changed`). For such a change the backtest was the rules in
place, twice.

That leaves out the changes where it matters most. An SLO's burn-rate
alerts read recording rules, as Sloth and Pyrra write them: a change to the
error ratio, a window or a label is a change to the recording rules, and
the alerts are alike in text. A recording rule taken away silences every
alert that reads it, and a pull request backtest said nothing of it.

Prometheus doesn't record for the past (its documentation says so, and
backfilling with `promtool tsdb create-blocks-from rules` writes blocks to
a TSDB, which a backtest can't do to a history others read). vmalert's
replay mode evaluates rules over a past range and writes what they record
to remote storage, which Lapilli doesn't do either: it writes nothing to a
history.

## What is replayed

The recording rules that differ between the two sets are found by their
record: a name differs when the recording rules that record it differ
(`changed`), or only one set has one (`added`, `removed`). A recording rule
that reads one of those, directly or through others, differs too, as what
it records changes with it.

Each alert rule that reads one of those names is replayed, on each side,
with that side's recording rules written into its query in place of the
series they recorded: the rules in place before, the rules proposed after.
Both sides are written so, never one from the history and the other from
the query, so a difference between what Prometheus recorded and what the
query works out shows on neither side and changes nothing compared. A rule
alike in both sets that reads one is replayed on both sides for it, and
counted apart from the rules that differ (`by_recording`); a rule the
change also edits is replayed so on each side as well.

On a side where no recording rule records a name, the rule reads the
history as it is: before the change, a name a recording rule is added for
(what was there, if anything); after it, nothing, for a name whose every
recording rule the change takes away or turns off, as nothing will record
it. An alert that reads a name the change no longer records is replayed
firing on nothing, and `--fail-missed` fails on the incident it caught.

## How a read is written

A recording rule records each series of its query's result at each
evaluation, under its record as the metric's name, with its labels over
the result's. In an alert's query, its record is written as that query
(its comments blanked) with the name and labels set by `label_replace`;
several recording rules of one name on a side are joined with `or`. The
selector's matchers are kept by marking the series that match with a label
of Lapilli's own (`lapilli_match`) and keeping, or dropping with
`unless`, the series that have it, then taking the mark off. The four
reads, each checked against what Prometheus 3.5.0 recorded with `promtool
test rules`, the values alike:

| Read | Written |
|---|---|
| `r{job="api"}` | the query, its matches kept |
| `r{job!="web"}` | the query, its matches dropped (`unless`) |
| `r{job="api"}[10m]` | a subquery over it, `[10m:I]`, I the recording rule's interval |
| `r offset 10m`, `r @ t` | `last_over_time` of a subquery over it, `[I:I] offset 10m` |

A selector that names it by `__name__="r"` is read the same way. A range
already a subquery (`r[10m:30s]`) keeps its own step. Around these:

- A group slower than Prometheus's five-minute lookback leaves gaps
  between what it records: an instant read of one is
  `last_over_time` of a subquery over the last five minutes, `[5m:I]`,
  and an offset or `@` read looks back no further either.
- `absent(r{job="api"})` and `absent_over_time(...)` are given the labels
  Prometheus takes from the selector's `=` matchers (none for a label
  named by two matchers), as it gives none to a query.
- A read right after `group_left` or `group_right` with no list is
  written without an opening parenthesis, which would read as the list.
- `$` in a recording rule's labels is written `$$`, as `label_replace`
  expands it.
- A Google Cloud `Rules` object's recording rules are scoped to its
  namespace as its alert rules are, and labelled with it, as Google's
  operator does.

## Where it differs from what Prometheus records

Prometheus evaluates a recording rule at its group's times, and an alert
reads what it last recorded. The query written in the alert's is worked
out at the alert's own evaluation, which is up to the recording rule's
interval later than what Prometheus would read: a firing can start up to
that interval sooner. A subquery's steps are whole multiples of its step
since the epoch, not a group's place within its interval
([states.md](states.md)). Both sides are written alike, so neither moves a
comparison; each is said in [limits.md](../limits.md).

A group without an interval is taken to run every `--step`, as the replay
takes it.

## What isn't written so

Each of these is replayed against what was recorded, as before, on both
sides, and listed under the recording rule it reads with why
(`not_replayed`):

- A Grafana rule. Its queries are a graph Lapilli builds more on
  ([states.md](states.md)); writing a recording rule into it is still to
  do.
- An alert in LogQL, a Loki ruler's.
- A recording rule in LogQL, read from a Loki ruler's file, or one of
  Grafana's: what it records can't be written into PromQL.
- A selector that reads a name by a pattern (`{__name__=~"job:.+"}`) that
  matches one of them.
- A recording rule that reads itself, through others or not.
- A query that would come to more than Lapilli reads of one (16 KiB).
- A chain of recording rules more than 32 deep.
- A recording rule whose query may come to a scalar (`scalar(` anywhere
  but as the whole query), or whose group has a limit, past which
  Prometheus records nothing.
- A recording rule an Azure rule group scopes by its cluster: what Azure
  puts on what it records isn't known.
- A read Lapilli can't tell the end of (`r offset (5*60)`), or a recording
  rule that doesn't read as PromQL.
- Through `lapilli serve`, a query that the bounds on a backtested rule
  refuse ([backtests.md](backtests.md)): what serve reads is what the
  written query names, its ranges and its offsets. And a rule alike in
  both sets past the 50 rules a backtest replays, counting those that
  differ first: the backtest goes on without it. Serve writes the queries
  at most twice a backtest, the second time leaving out every rule the
  first refused.

## In the report

- Each rule that differs has `recording`: the recording rules it was
  replayed through. `by_recording` marks one alike in both sets, there
  only for them.
- Each recording rule that differs has `not_replayed`: the rules that read
  it replayed against what was recorded, with why.
- The summary counts `recording_read`, the rules alike in both sets
  replayed for a recording rule that differs, apart from `changed`, and
  `recording_not_replayed`. `same` no longer counts the rules replayed for
  one. `recording_changed` and `nothing_changed` are as they were.

## Bounds

Writing a query in another is bounded as reading one is: 16 KiB at most,
checked as it is written, and a chain of recording rules 32 deep at most,
checked before it is followed. Which names differ is found in one pass
over what each recording rule reads, and each name's query is written once
a side and reused at every read of it. Nothing else is asked of
the history than the queries written, at the steps the replay asks.
