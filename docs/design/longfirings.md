# Alerts still firing, judged or not

Status: accepted, the first phase built in the same pull request. It adds a
flag to `lapilli verdict` and `lapilli serve`, fields to `--json`,
`/api/v1/rules` and the MCP tools, and lines to the pages and the digest,
so it is written down here under [GOVERNANCE.md](../../GOVERNANCE.md). It
reads what the ledger keeps already: no schema step. Tasks and
notifications are a second phase ("Not done"). The questions at the
end were answered as proposed.

## Why

A firing is judged by the incidents written down around it
([how-it-judges.md](../how-it-judges.md#no-record-no-verdict)). A rule
whose entry says `judged: false` is never judged; one judged only against
incidents written down, as cause-side rules often are (a batch job
failing, a pipeline lagging), is judged only in the weeks someone wrote
one down. In the others its firings are "not judged", which is right:
Lapilli can't tell whether they mattered.

What that leaves out is the plainest fact about such a firing: it is still
on. In one deployment a batch job's failure alert stayed firing for three
weeks; another alert of the same rule, by another label set, had been on
for more than three weeks and still was. Nobody acted, because nothing
said so: the rules list counted one firing a week, not judged, and the
overview and the digest said nothing of it. Of the rules that fired over
twelve weeks there, nearly half were never judged at all.

An alert on for days is one of two things. It is right, and nobody is
acting on it; or it is wrong, and the rule should change. Either way a
person should look. That doesn't depend on a verdict, so it is shown
whether or not the firing is judged, beside the stones, not as one.

## What counts as long

`--long-firing DUR`, on `lapilli verdict` and `lapilli serve` alike: an
alert on that long or longer is "still firing". Three days (`3d`) by
default; `0` turns it off, and nothing below is shown: not the
Performance filter's "Still firing", nor its badge in the legend.

- **Why three days.** It outlasts a weekend, so an alert that fired on a
  Friday evening and is still on Monday morning is past it; and it is three
  runs of a daily job, so a batch failure that a day's retry would have
  cleared isn't called still firing on its first night. The case that
  started this was three weeks on; a day would list every slow-to-clear
  alert, a week would leave the first week of such an alert unsaid.
- **One bar for every rule.** Not by severity or rule entry, in this
  phase ("Not done").
- **A watchdog is left out.** A rule whose condition reads no series
  (`vector(1)`, `time() > 0`: `rules.Selectors` finds none) is meant to
  fire all the time; listing it would put a "Firing 400d" on every
  deployment that runs one. So is a rule labelled `severity="none"`,
  whatever it reads: kube-prometheus's convention for what is meant to be
  on, its Watchdog and its InfoInhibitor, which reads `ALERTS` and so a
  series. With no rule read, as `lapilli verdict --firings` alone, an alert
  labelled so is left out by its own label; in `lapilli serve`, a rule
  recorded from a source, which has no rule read, when every alert of it is
  (the labels its alerts share). Any other rule that is meant to stay on is
  listed: it says something true, and a rule that should be quiet for good
  is one to retire.

## How long an alert has been on

An alert is a rule and a label set: each is its own, and a rule with
several on is listed once per alert, the longest first.

- **From its latest start.** A firing is one alert's stretch on, as
  everywhere else: `keep_firing_for` holds it on past its condition, as
  Prometheus would; one that ends and fires again within `--refire` is a
  new firing, refired. How long an alert has been on is counted from the
  start of the firing still on, not from the first of a chain of refires:
  an alert that flaps is what refired and noisy count, and joining refires
  would make the age depend on `--refire`. Episodes, which group a label
  set's firings for counting, don't change it.
- **To the end of what was read, not the wall clock.** `lapilli verdict`
  measures to `--to`: an alert with no end there (or, of firings recorded
  elsewhere, an end after it) is still on, and its age is `--to` less its
  start. `lapilli serve` measures to the ledger's cursor, where the last
  run found firings up to: the ledger keeps an alert found on as one
  firing with no end, continued run after run from its first start, so its
  age grows by the hour, and is the same whenever a page is asked.
- **Where the history begins, not before.** A replay can't see before it
  starts. An alert on there, from before `--from` in `lapilli verdict`, or
  from at or before the ledger's first replayed time in `lapilli serve`,
  is said with "or before" and "or more" (`at_start` in JSON): its age is
  the least it has been on. Nothing guesses an earlier start. In `lapilli
  verdict` a firing that starts before `--from` within the replay's margin
  is said so too: the margin is the rule's, and the report doesn't tell
  its start from a recorded one there; the conservative word is the one
  used.
- **What ends it in serve.** The run that no longer finds the alert on
  ends it, as before; a rule taken out of the files has its alerts ended by
  the next run; a run that couldn't replay a rule keeps its alerts as they
  were, still on, as it does now; a recorded alert ends when its source
  says so. Pruning (`--keep`, 400 days by default) takes firings by their
  start, but not a replayed alert still on: the next run continues it from
  its start, as it does any, so its age doesn't start again. There are no
  more of those than alerts on, as a run ends each it no longer finds on.
  A recorded alert still on goes with the rest: only its source ends it,
  and a source that stopped writing, or that wrote one with no end into a
  period long past, would leave it on, and the ledger growing, for good;
  the recipes leave out an alarm already on where their period starts, so
  it isn't sent again from a later start. The record still begins where
  the prune left it (`Bounds`): the weeks before are not counted for the
  one firing kept. Past the prune, the runs that saw the kept alert start
  are gone with the rest, and its age is said with "or more".
- **Judged or not, excused or not.** A firing white, black, not judged,
  judged by nothing, or excused by a quiet window is listed alike: a quiet
  window says its firings catch nothing and count as nothing; an alert on
  for days through one is still on.

## Where it shows

`lapilli verdict`, text and `--json`:

```
1 rule never fired: Silent.

Still firing after 3d, whether judged or not:
  BatchFailed {job="export"} since 2026-10-25 00:00 or before, 7d or more
  PipelineLag {pipeline="orders"} since 2026-10-27 06:00, 4d 18h
```

- After the line of the rules that never fired, as what a reader looks at
  once the tables are read. Ten named, then "and N more"; `--json` has
  every one in `long_firings` (`rule`, `labels`, `start`, `age_ns`,
  `at_start`), the longest first, and `long_firing_ns`, the bar. Both are
  left out when none is still on so long, so a report that has none reads
  as it did. Labels are the alert's own, its `alertname` and `severity`
  left out, as `{k="v"}`; ages are whole days past a week (`22d`), days and
  hours past a day (`3d 4h`). Not in the CSV, the Markdown or the metrics.
- `--redact` aliases the rule and the labels as it does a firing's, and
  keeps the times and ages.
- The texts are said through the report's `say`, so the digest says them
  in `--lang`.

`lapilli serve`, as of the ledger's last run, whatever weeks a page shows:

- **The rules list.** A badge on the rule, "⧗ Firing 22d" (or "22d or
  more"), linking to its page's list, and under its name the labels of the
  alert on longest, since when, and how many more. A warn badge in the
  legend, with what it means. The Performance filter has "Still firing"
  (`perf=long`), beside "Noisy by episodes": a value a rule has besides its
  own performance; with `--long-firing 0` it is a value the filter doesn't
  know, left out as any such is, and every rule is listed. A rule with an
  alert still on is listed with the rest, not among those that didn't
  fire, though no firing of it started in the weeks shown, or it isn't in
  effect; its "Didn't fire" badge is left out beside "Firing 22d", which
  says more, and "Didn't fire" neither counts nor picks it.
- **The rule's page.** "Still firing" on its overview tab: every alert of
  it still on, of any age, twenty at most and how many more, each with
  since when, for how long and its own labels, those past the bar marked.
  Its badge is in the header, as in the list.
- **`GET /api/v1/rules`.** `LongFiring`, the bar; `StillFiring`, every
  alert on past it of the team's rules, the longest first, 500 at most,
  in the shape of `long_firings`; `StillFiringOf`, how many there are; on
  each line, `StillFiring`: `Alerts`, how many of its alerts, and
  `Longest`. The lines are the rules that fired in the weeks asked for, so
  a rule whose alert began before them, the usual case, has no line, and
  its alerts are in the top-level `StillFiring` alone. The MCP `rule` tool
  has `still_firing` on the rule, the same; the `rules` tool has it on each
  rule it lists, and beside them `still_firing`, the top-level list, a
  hundred at most, with `still_firing_total` and `long_firing_ns`.
- **What to look at.** On the overview, after the goals and the
  expectations broken, three rules still firing, the longest on first, each
  with its labels, since when, for how long, and "see why it is still on:
  fix what it says, or change the rule"; then "n more rules still firing",
  linking to `perf=long`. No task button: a task of this kind is the second
  phase.
- **The weekly digest.** The report's section, as `lapilli verdict` says
  it, of the team's rules for a team's digest; not again among its What to
  look at lines (the lines say each thing once), nor in its numbers. The
  lines its own sections say are left out before its list is cut to the
  overview's eight, so they take no place of a rule to tune or retire.

No new read per firing: the firings' partial index on those with no end
(`firings_open`, schema 002) gives the alerts on past the bar in one
statement, and a count past a limit in one more. A team's rules are picked
in both, beside the index, as one JSON list: before the limit, so that
another team's alerts on longer take no place of its own, and not through
the index of each rule's firings, which would read those that ended too.
The rules list, the API, the overview and the digest read 500 at most; a
rule's page, twenty.

## Not done

- **Tasks and notifications** (phase 2): a task kind for a rule still
  firing, made from What to look at, and a notice to the webhook or Slack
  when an alert passes the bar, once, as other notices are.
- **Per-rule bars**, by severity or a rule entry, and a way to say a rule
  is meant to stay on.
- **Alerts that were on for days and ended**: a count over the weeks shown,
  beside refired.
- **Refires joined into one long firing.**
- **Elsewhere**: `/metrics`, the CSV, the Markdown and the Prometheus
  output of `lapilli verdict`, `/api/v1/report` and the digest's numbers,
  a search word (`is:long`), the incidents' and firings' pages.

## Questions, answered

Decided as proposed, by the author, before it was built.

1. *Is three days the right default?* Yes: past a weekend and a daily
   job's retries, well under the case that started it. `0` turns it off.
2. *Judged and unjudged alike?* Yes. The unjudged are why it exists, and
   an alert on for days that caught an incident is as worth a look.
3. *Measured to what time?* To `--to`, and in serve to the ledger's
   cursor: what was read, the same whenever it is asked, and what the
   tests can hold with an injected clock. Not the wall clock.
4. *Refires joined into one?* No. Age is from the firing still on;
   flapping is what refired and noisy say, and joining would hang on
   `--refire`.
5. *An alert on where the history begins?* Said "or before" and "or
   more" (`at_start`), never given a start nobody saw.
6. *Watchdogs?* Left out when their condition reads no series, or they
   are labelled `severity="none"` (with no rule read, their alerts by
   their own label). Other rules meant to stay on are listed; a way to say
   so is left for later.
7. *Firings a quiet window excused?* Listed: the window excuses stones,
   and the alert is on all the same.
8. *A schema change?* None. The partial index on open firings answers it.
9. *Tasks and notifications now?* No: the second phase, once people have
   seen what it lists.
10. *Stable fields?* Not yet: `long_firings` and `long_firing_ns` are
    named in [numbers.md](../numbers.md#what-stays-the-same) among the
    fields that may change in a minor release.

## Tests

- `internal/verdict`: which firings are still on at the end and long
  enough, judged or not, one ended after the period's end, one already on
  at its start, a watchdog skipped, one recorded with `severity="none"`
  and `--long-firing 0` (`TestStillFiringOf`); the ages as said
  (`TestAge`); conditions that read no series (`TestAlwaysOn`); rules and
  alerts labelled `severity="none"` (`TestAlwaysOnBySeverity`); the text's
  section after the rules that never fired, ten named and how many more,
  and `--json` (`TestTextStillFiring`); redaction, by the canary of every
  field (`TestRedactEveryField`).
- `internal/ledger`: open firings past the bar to the cursor, the longest
  first, `at_start` at the first replayed time, one rule, rules skipped,
  some rules picked before a limit, and the count past it
  (`TestStillFiring`); read through `firings_open` whichever rules are
  picked, in either database (`TestStillFiringIndexed`); a prune that keeps
  a replayed alert still on and people's verdict of it, so that the next
  run continues it, drops a recorded one, and leaves the record beginning
  where it pruned (`TestPruneKeepsAlertsOn`).
- `internal/serve`, on a backfill with an alert on throughout and a
  watchdog, at the tests' fixed time: the rules list's row, badge, hint,
  `perf=long` and "Didn't fire"'s count, the rule's page, the API, the MCP
  `rules` tool over a week the alert began before, the overview's What to
  look at and the digest's section and list, and nothing with
  `--long-firing 0`, `perf=long` then left out (`TestStillFiringShown`);
  a team's five alerts beside another team's 600 on longer, on its list,
  the API, What to look at and its digest (`TestStillFiringOfATeam`); the
  digest's list cut after the lines its sections say are left out
  (`TestDigestLookCutKeepsItsLines`); seven hundred alerts on, past the
  cap, read by the rules list, a team's, the overview and a rule's page
  within the statements of `TestRulesListScale`; each language, and the
  accessibility check (`TestStillFiringInEachLanguage`).
- `cmd/lapilli`: the section and `--json` from firings recorded elsewhere,
  a watchdog and an InfoInhibitor labelled `severity="none"` left out,
  `--long-firing 36h`, `0`, and a value that isn't a duration
  (`TestVerdictLongFirings`); the help, in
  [commands.md](../commands.md).
