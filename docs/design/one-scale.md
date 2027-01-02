# One week on one scale

Status: accepted, 2026-12-29. Changes the look of `lapilli serve`: the
palette and the sidebar of [the renewal](ui-renewal.md), and the first screen
of [What to fix first](fix-first.md). What each page knows and does stays.

## The problem

- The five status cards are of one size. A missed incident, the one thing
  that can't wait, is as large as three amber cards beside it.
- What to fix, and the week that shows why, are two blocks a screen apart: a
  heap of stones with no time in it, then a board of hours with no rule in
  it. That a rule fires at 01:20 every night is in neither.
- Olive and cream are nobody's: the mark is navy, blue and coral.
- "read-only" is said several times on one screen.

## The palette

From the mark. Tokens keep their names; `lapilli.css` owns them.

| Token | Light | Dark |
|---|---|---|
| `--bg` / `--card` / `--panel` | `#f2f5f9` / `#fff` / `#e6ecf3` | `#0c1524` / `#131f33` / `#1b2942` |
| `--ink` / `--dim` | `#0d1d33` / `#4d5f78` | `#e9eff8` / `#a3b3c9` |
| `--line-ui` | `#75869d` | `#7487a1` |
| `--accent` / `--on-accent` | `#0a5fb4` / `#fff` | `#79bbf6` / `#071526` |
| `--accent-wash` / `--accent-soft` | `#d9e8f8` / `#e9f2fb` | `#17304f` / `#14273f` |
| `--ok` / `--ok-wash` | `#0a6349` / `#d8f0e5` | `#7fd8b2` / `#13352b` |
| `--warn` / `--warn-wash` | `#7a4900` / `#fcedc9` | `#f2c161` / `#392c13` |
| `--bad` / `--bad-wash` | `#bd2f12` / `#fdeae5` | `#ff9078` / `#3c1b17` |
| `--bad-fill` / `--on-bad-fill` (new) | `#bd2f12` / `#fff` | `#b83a1c` / `#fff` |
| `--rail` / `--on-rail` / `--rail-dim` / `--rail-on` (new) | `#0a2144` / `#fff` / `#b4c4dc` / `#1d3d6d` | `#061229` / `#fff` / `#b4c4dc` / `#17345f` |
| `--rail-line` / `--rail-warn` / `--rail-bad` (new) | `#6d86ab` / `#f2c161` / `#ff9078` | the same |

A value moves where `TestContrast` or `TestChartFillsApart` says so, never
the test. The other tokens (lines, chart fills, the board's sand and stones)
are taken to the same cool ground. Nothing in the stylesheet is olive or
cream after it. A stone that caught something is white in a blue ring, one
that caught nothing is navy; in the dark it is a mid slate with no rim
(`--stone-nothing`), so that it doesn't read as a ring.

lapilli.dev has the same tokens, copied into `site/_layouts/default.html`.
Its header, first screen and footer are the sidebar's navy, in light and in
dark: each is given the dark tokens, so that what is in it needs no rule of
its own, and the navy ends behind the first screen's picture, which stands
half on the page. Its stones are larger than serve's: there, in the dark and
on the navy, one that caught nothing stays black, in a grey rim.

## The sidebar

Navy in light and in dark. From the top: the mark and name; the search; the
menu; at the foot, once, read-only, and the language or who is signed in,
whose list opens upwards. On a wide screen the top bar is then the
breadcrumb of a deep page, and what the server is doing, alone; a page of the
menu starts with its title. The search page keeps its form in the page. On a
narrow screen the header, the menu and what they hold stay as they are, on
navy.

Rules says how many are noisy ("1 noisy", amber) and Incidents how many
were missed ("1 missed", coral), of the same week and the same team as the
overview's cards, and by the same judging; nothing where that is none or not
known. Counted once for each state of the ledger, week and team, not on
every page. More, its groups and its counts stay.

## The overview

1. **The title**: the week. "All is well", "2 of 5 to look at" and "Not all
   is known" stand beside it; with something bad the band says it, and the
   sentence is in the window's title and read out.
2. **The band**: the five states in one strip, no gaps. Incidents missed is
   first. With one missed it takes twice the width on `--bad-fill`, its number
   the page's largest, with the latest three incidents, each a link with when
   it began, and how many more; with none missed it is as wide as the rest. Each of
   the others: its sign and name, its number, and short lines, each part on its
   own (precision: under the line, then the change; what woke people: what is
   counted and the hours, then the change). The state's word is
   read out where the sign alone shows it. The sparklines go to "Last week's
   other figures", with the trends.
3. The notices that say what isn't known, as they are.
4. **What to fix first**: the sheet below.
5. **More**, closed: the items after three; the last 7 days, hour by hour (the
   board, as it is, with the patterns under it), open when an incident on it
   was missed since the week shown; after the change; and the rest as before.
   Every id lands where it did.

### The sheet

One card. Its first row is the days of the last whole week. Under it a row
for each of the first three items, in three columns: what (name, what to do,
the risk), the week, the action.

The week of a rule is a track: 0% is the week's first midnight, 100% its
last, by time that passed, so that a week the clocks change in is right.
Behind, the hours asleep, of the team picked or the settings', are shaded;
each incident on in the week is an upright band, blue where it was caught,
amber where only noisy rules did, coral with a dashed edge where it was
missed, grey where that isn't known. The same bands in each track: a stone
in a band is a stone in an incident.

- **With a backtest of this same week**: two tracks, "Now 14" and "After 2",
  one over the other, the second's number in the accent and larger. With one
  of another week the span is said, and one track is drawn, of this week.
- **Without**: one track and its number.
- **An incident missed**: a track of the bands alone, and when it began. Of
  an item with neither a rule nor an incident of this week, no track: its
  reason takes the column.
- Under the track, one line: the reason; and, where the rule makes one, the
  pattern the board looks for (every day at the same hour, one run of
  firings) with its link, found over the week drawn and said without the
  rule's name: "Fired every day, in the hour from 01:00." A row with a
  backtest says no daily pattern: the change is its message.
- While the rule's proposal isn't finished with, the row's filled button is
  "See proposal #1", then "Look at the rule": no "Propose it" turned off.

A stone is a firing, at its quarter of an hour. Two closer than 2.1% of the
week are stacked: the middle row, then above, then below. When a fourth row
would be needed, both of the item's tracks are drawn by four hours instead:
a stone for each kind in each four hours, in three sizes (1, 2 to 9, 10 or
more), none wider than a slot of a 600 px track, with no digits: each has its
count as its title, and a line under the track says what the sizes are. So
10,000 firings are at most 42 places, not a black bar.

A track is an inline SVG with no `viewBox`, its positions in per cent, so
that it stretches and its stones don't, with no `style` attribute (the
Content-Security-Policy has no inline style). It is one image, whose name
says the numbers; it links to the firings it draws. The legend has the kinds
the sheet has, and no others.

### Which firings the change would leave

The backtest of a suggestion replays the rule and judged each firing, then
kept only the count. The digest now keeps, with each suggestion, its firings
after the change by the quarter of an hour, by what each caught: at most 672
rows. It is in the ledger's result alone: not in `--json`, the API or the
digest. A result kept before this has none; the row then says both numbers,
and draws the first track alone, until the next digest.

### As built

- A firing's stone is at the middle of its quarter of an hour, so that one in
  the week's first or last quarter is whole.
- A stretch of the week no run has read is drawn with a dashed edge and is
  "not known" in the legend; a row's number is "–" where the whole week is.
- An incident's track has "Began" and the time beside it.
- What an item's line speaks of is in parentheses after it, and left out
  where "Began" says the same time beside the track.
- "of firings caught something" is read out alone in the precision cell, and
  the incidents missed say no "as the week before" under their names.
- What the week's precision is judged against stays, as a quiet line under
  the band. "Compared with the week before" stays with it.
- On a track narrower than about 560 px the grouped sizes are smaller still.
- "More" is a heading read out, not shown. The items after three end the
  sheet's section.
- Between 960 and 1200 px the band is four across with a missed incident on a
  row of its own.
- The track with the change is drawn only while the firings read now are
  those the change was tried on: as many, and as many caught, caught nothing
  and not judged. A quiet window, a verdict or an incident added since leaves
  one track, and both numbers said with their period.
- The legend names the zone of the hours asleep where it isn't the server's.
  In the view of all teams it is the server's hours that are shaded, though
  the tile may count by each team's.
- Bands of one kind that overlap, touch or are within two hours of one
  another are one band; kinds never join. A track's name says how many
  incidents of each kind are behind it. In forced colours each kind of band
  has its own line.

## The lists and the pages

The same scale, stones, bands and words on the pages the overview leads to.
A page's title is of one size everywhere, the overview's; what it finds ("2
are noisy") keeps its colour in it. What each page knows, its ids, its links
and what a reader may do stay.

### Rules

One card, one table, in place of a table for each state: its column heads
once, and each state a row over its rules (sign, name, count, what it means),
a row group with its heading. The rules that never fired are the last group,
their names in a line, closed when over ten. The sum is the table's last row.

- **Two weeks of days** takes the place of the twelve bars while the period
  is this week or four weeks: the two last whole weeks, or this week and the
  one before with this week or one week picked. A column a day, the weeks told apart by a
  heavier line and named over it; a firing a stone, up from the floor, what
  caught something lowest. A day of a rule with more than three draws that
  rule's row in the grouped form of the sheet: a stone for each kind, in the
  three sizes, its count its title. A day before the ledger held the rule's
  firings has a dashed floor. With twelve weeks picked, and in "More
  columns", the bars stay: they answer whether it was always so.
- Judged by the day tallies the page's numbers come from, so that a row's
  stones of a week add up to that week's count; read once for the page's
  rules, not for each.
- **The states** as a row of filters: all, noisy, fine, didn't fire. The
  others are beside them only where they count some or are picked; with none
  they are in "More filters", where every one is.
- What isn't judged for some of the firings is a quiet line under the table,
  with its why; the notice over the table stays where nothing is known (no
  record at all), as it changes what every row means.
- A state is said once: in its group's row, not again in the rule's line.

As built:

- "Didn't fire" says over how long, and its number is the group's own.
- A day of this week that hasn't begun is empty. A day before the first time
  backtested, or after the last run read, is dashed: of the ledger, not of
  one rule. A week none of whose days so far was read is "not known", not
  "0, part not known".
- A list cut to a marked kind, or to deploys, keeps the bars: the day tallies
  are of every firing.
- The legend under the table has what the rows draw, and with a row drawn by
  kind, what the three sizes are.
- The checkboxes of "More filters" have the states too.

### A rule

1. Its name, its state, and one line: team, severity, group, `for`, and when
   a rule is called noisy.
2. **The card**, on the first tab. With a change suggested: the change as a
   sentence with both numbers, the lines of the file, the sheet's two tracks
   at the card's width with the days over them, what it still catches and how
   much later, the legend, and the action, as the sheet's row has it (a
   proposal waiting first, "See proposal #1"). Without one: the week's track and
   its number, the pattern, and what there is to do. With firings nobody
   wrote an incident for: that card's words, and the track in it. It is drawn by
   the code of the sheet, of the same week, by the same rules for when After
   may stand beside Now.
3. The other actions in one closed line under the card, "Other actions", and
   why they are off said once in it.
4. The tabs. On the first: the figures as a list of name, number and what it
   is of, in place of five tiles, beside the incidents it caught, two columns
   from 1200 px; then the 84 days; the condition; what it says; the rest in
   the order it had. A figure's explanation stays behind its name.

### Incidents

1. The two filters and "Write an incident down" on one line; why it is off
   once, in the line.
2. One card. The incidents under a row for each week, newest first ("Week of
   2026-11-09: 3, 1 missed"). A row: the state's sign, the title, then its id,
   when and how long, in words with commas; the timeline as it is; the first
   alert. A missed one's line says the change that would have caught it, first.
3. The legend of the timeline under the card, of what is drawn alone.

As built: within a week the latest is first, missed or not. "How it works" is
under the card, beside the legend. A week of one incident, missed, says "1
incident, missed". On a phone the states are two to a row, so
that none is cut at the edge.

### An incident

1. Its title, its state, when, how long, its labels.
2. **One card**: what happened as a sentence ("No alert came. With for at 8m,
   OrdersQueueBacklog would have fired 10m after it began."), the timeline
   in the same card, under it what the change costs in that week, the lines of
   the file, and the action beside the sentence. An incident caught: which
   rule caught it first and how late, and the timeline. No coloured edge down
   one side of a card, here or anywhere: the state's sign and words say it.
3. More, as it is.

### What was left

`.scroll` of Quiet windows and Reports can be reached by keyboard (a name, a
role and a tab stop, only where it scrolls is not known without script: always).
Each filter of a list is at least 24 px either way.

## As built: a rule's page and an incident's

- The card's week is the last whole one, as the overview's, whatever
  period the page shows. A backtest of another week says both its numbers
  in the sentence and links its dates to that week's firings.
- Of a rule copied in or a cloud's alarm, the track is unread outside what
  its source's copies cover, every span of them, so that a gap between two
  is unread and nothing else; of one not backtested, all of it, "–".
- A week partly unread says the firings known of it, and that part of it
  isn't known.
- With a pattern found, its link is under the track, and the button to the
  rule's firings stays where the card asks to mark or look at them: nothing
  judged, or noisy.
- "Make it a task" is offered where it was: beside a suggested change, and
  over firings with no incident written down.
- With a proposal waiting the card has "See proposal #N" and no disabled
  "Propose it", whichever change is suggested, a `keep_firing_for` too.
- When an alert came is said in a sentence in words of its own where the
  language needs them (Korean), and in a cell or after a label as before.
- From 1200 px the action is beside the sentence; under it, after the week
  or the timeline, as it comes in the page, so that the order read and the
  order tabbed are one.

## Narrow

Under 1200 px the action goes under the track; under 960 px the row is one
column, the days' row is only their short names over each track, and the band
two across. 320 px has no sideways scroll. A date and its time never break
inside either: "11-03 02:00" breaks, if it must, at the space.

## Bounds

- No script, no inline style, no schema change, no flag.
- The sheet reads the week by the quarter of an hour, as the board does, and
  keeps it until firings change: no firing is read one by one.
- Four languages, WCAG 2.2 AA, light and dark, 320 to 2560 px.

## Checks

- A week with a clock change: midnight and the last hour are where they
  should be. A firing in the last quarter isn't cut.
- Stacking: 2, 3 and 4 at once; the grouped form's counts add up to the
  number beside it; both tracks change form together.
- After's stones add up to `After.Firings`; a result kept without them; one
  of another week.
- The menu's counts are the overview's, for all and for a team; unknown is
  no count, not 0.
- axe and overflow at 320, 390, 768, 960, 1024, 1200, 1440, 1920.

## Order

1. This palette, the sidebar and the overview.
2. The rules list (two weeks of days, a stone a firing), a rule's page (the
   sheet's row at its top) and the incidents; then the screenshots in the
   documentation.
