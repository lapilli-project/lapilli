# The digest: what to do first, and its sections as data

Status: accepted, built in the same pull request. It changes what the
weekly digest of `lapilli serve` says and in what order, what
`digest.ready` carries, and the columns of the report's tables, so it is
written down here under [GOVERNANCE.md](../../GOVERNANCE.md). It builds on
[reports.md](reports.md), whose sections and `numbers` it reuses.

## Why

The weekly digest is where most people meet Lapilli: a chat post or a
mail, read once, often on a phone, often cut. Running it for a team over
weeks showed four things wrong with it.

1. **Firings not judged read as noise.** The rules table's `● NOTHING`
   column is a rule's black firings, and those count the firings that had
   no incident written down near them (`RuleResult.Unjudged`): counted,
   never judged. A week in which few incidents were written down, or a
   rule meant to fire all the time (a watchdog), reads as a week of
   firings that caught nothing. `PRECISION` leaves them out; the column
   beside it doesn't, and the column is what people read. The overview's
   weekly table, the alert history and `--by-week` already set them
   apart; the text didn't.
2. **The report isn't in `--lang`.** The lines `lapilli serve` adds are
   translated, but the report under them, `verdict.Text`, is English: its
   first line, its tables' heads, its notes.
3. **What to do comes last, or not at all.** The digest opens with its
   numbers and the long rules table; the incidents nothing caught and the
   rules that nearly caught them come at its end, where a receiver that
   keeps only the first few thousand characters cuts them. What the
   overview lists under What to look at, the impact windows waiting for a
   decision and the tasks overdue aren't in it, past a count.
4. **A receiver gets text and a few totals.** `digest.ready` carries the
   report as text and the week's totals; a receiver that wants to draw its
   own table, or a mail, can only cut the text. Its `suggestions` are the
   longer `for`s, so a receiver that says "0 suggestions" contradicts a
   text that names a rule that nearly caught an incident.

## 1. Not judged, apart from caught nothing

In every table of the text, `● NOTHING` counts the firings judged that
caught nothing: `Black - Unjudged`. Beside it, `? NOT JUDGED` counts the
firings counted but not judged, when any row has one; a table with none
has no such column, as today. A report in which nothing was judged
(`NoRecord`) leaves out `○ CAUGHT`, `● NOTHING` and `PRECISION`, as
`--compare` already does (`judgedColumns`): its first lines say why.

This holds wherever the text has the column:

- the rules table of `lapilli verdict` and of the digest;
- `--compare`'s tables, in text and in Markdown (the pull request comment),
  before → after;
- the near misses table's `● NOTHING`, before → after;
- the scheduled reports' `summary` line (caught something, caught
  nothing, not judged) and `noise` line (each noisy rule's firings that
  caught nothing, and those not judged, when any).

**The numbers keep their meaning.** In JSON, a rule's `black`, and
`nothing` in `digest.ready` and in a report's `summary` and `noise`, still
count the firings not judged, as [numbers.md](../numbers.md) says, so
`firings = caught + nothing` still holds for whoever sums them.
`unjudged` is written beside each where it was missing: at the top of
`digest.ready`, in `summary`'s `now` and `before`, and in each row of
`noise`. For Prometheus, `lapilli_rule_unjudged` is written beside
`lapilli_rule_nothing`. Changing what a field means would break a
receiver that sums them, and would need the field under a new name beside
the old one until the last 0.x minor release; adding one breaks nothing.

## 2. The report in `--lang`

`verdict.TextIn(w, r, loc, say)` writes the report with each of its texts
through `say`, a function from an English format and its arguments to the
text in a language; `verdict.Text` is `TextIn` with English
(`fmt.Sprintf`). `lapilli serve` passes its own `tr` in `--lang`, so the
digest, the reports and the pages that show the report's text speak one
language. The command line is unchanged: `lapilli verdict` has no
`--lang`, and its output is byte for byte what it was.

- Every sentence, heading, column head and note `Text` writes goes
  through `say`. A count's singular and plural are each a text of its
  own, chosen as today, so each language says them its own way.
- The signs stay as they are: `○`, `●`, `?`, `✗`, `!`, `→`. Rule names,
  incident titles, durations, times and flags are never translated.
- The words are the UI's ([ui.md](ui.md)): in Korean 정탐, 오탐, 미탐,
  노이즈 규칙, 판정 안 됨, 백테스트; never the stones.
- A test reads the texts given to `say` from the source of
  `internal/verdict` and fails on any that a catalog doesn't have, as the
  UI's texts do.

## 3. What to look at, first

The digest, for everyone and for each team, starts with what to do:

```
Lapilli  2026-11-30 00:00 → 2026-12-07 00:00 KST
108 firings, 0 incidents written down, 15 more found by --impact

What to look at:
- HighErrorRate fired 41 times with no incident written down: if they mattered, write them down; if not, fix what fires them. https://lapilli.example/rules/HighErrorRate
- Quiet DiskFillingUp: for 5m → 15m keeps the 2 incidents it caught. https://lapilli.example/rules/DiskFillingUp
Missed: INC-12 Checkout errors (2026-12-02 14:10), nearly caught by HighErrorRate (for 1m → 0s). https://lapilli.example/incidents/INC-12
Impact windows to decide: 15, the last four weeks. https://lapilli.example/incidents
Tasks: 3 open, 1 overdue, 2 done in the week. #12 Tune HighErrorRate (due 12-01, overdue) https://lapilli.example/tasks/12

Links: …
(the lines and the report as before)
```

- **What to look at** is the overview's What to look at, worked out by
  the same code, for whom the digest is for, as it stands when the digest
  is worked out: the two never differ. Eight items at most, as the page
  shows. Each is its text, what to do about it, and its page under
  `--external-url`. The items about an incident nothing caught and about
  the impact windows are left out of it here: the next two lines say them
  for the week, with more.
- **Missed** names the week's incidents no alert caught, the latest
  first, five at most and how many more, each with the rules that nearly
  caught it and the change that would have (the near misses kept), and
  its page.
- **Impact windows to decide** is the overview's count, over the last
  four weeks, when there are any, with the incidents page.
- **Tasks** is the line the digest had, with the overdue tasks and then
  the open ones last changed, five at most, each with its due day and its
  page.
- With nothing to look at, nothing missed, no window to decide and no
  task open, the block is one line: "Nothing to look at this week."
- Each line is cut at 300 characters, rule names and titles with an
  ellipsis, so the block stays within about twenty lines, and a receiver
  that keeps only the first few thousand characters keeps it whole.
- The lines that followed the first ones (links, goals, expectations,
  episodes, notifications, sources, outcomes) follow the block, and the
  report, its long tables last, follows them, as today. The tasks line
  isn't said twice.
- Scheduled reports get the block as the section `look`, which any report
  may hold; the weekly digest's sections start with it. A report's
  default sections don't change.

## 4. The sections as data

`digest.ready` gains `numbers`, as `report.ready` has it, with the same
shape for the same section:

- `look`: `items` (each `kind`, `rule`, `incident`, `text`, `do`,
  `window` and `url`, `url` empty without `--external-url`),
  `impact_windows_to_decide`, and `tasks` (`open`, `overdue`, `done`, and
  `items`, each `id`, `title`, `due`, `overdue` and `url`);
- `summary`, `noise` and `missed`, as a report's sections have them; each
  of `missed`'s incidents gains `near_misses` (each `rule` and `change`),
  and the section `near_misses`, how many rules nearly caught the
  incidents missed.

The fields `digest.ready` has today stay, with their meaning; `text` is
the text above. A receiver that draws its own mail, or an HTML table,
reads `numbers` and never cuts the text.

**Tables in a mail.** The text's tables line up in a font in which every
character is one column wide and a wide one (Korean, Japanese) two, as a
terminal's. A mail's or a page's font seldom keeps that, so a table pasted
there won't line up; [serve.md](../serve.md) says so, and to build from
`numbers` there. The text keeps its tables: it is also what a chat shows
in a code block.

## Not done

- No new flag. The digest isn't cut shorter than today's 256 KiB.
- No field changes its meaning.
- `lapilli verdict` stays English.

## Tests

- A rules table with judged and unjudged firings: `● NOTHING` and
  `? NOT JUDGED` add up to the firings not caught; no `? NOT JUDGED`
  column without unjudged firings; no `○`, `●` or precision column when
  nothing was judged; the same in `--compare`'s text and Markdown.
- The digest, the overview's weekly table and a report's `summary` give
  the same caught nothing and not judged for one ledger.
- `digest.ready`'s old fields are unchanged and `firings = caught +
  nothing` still holds; `unjudged` and `numbers` are there.
- Every text given to `say` is in every catalog; a Korean digest has none
  of the report's English heads left, and none of the stones.
- The digest's first block lists the overview's items for the same ledger,
  the week's incidents missed with their near misses, the windows to
  decide and the overdue tasks, and says "Nothing to look at this week."
  with none.
- The English output of `lapilli verdict` is unchanged but for the
  columns above.
