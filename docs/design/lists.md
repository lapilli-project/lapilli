# Lists that are read at a glance, and an incident that says what to change

Status: accepted, 2026-12-22; "Every table", 2026-12-24. Changes the rules list, the incidents list and
an incident's page of [the web UI](ui.md), after
[what to fix first](fix-first.md).

## The problem

The rules list has eight columns of numbers of one weight, a sparkline 72 px
wide, a badge a row that says the same word eleven times, and a header 369 px
down. The incidents list starts at 477 px and says when an alert came in
words alone. An incident's page says why it was missed three times, in three
places, and has two filled buttons.

## The panel

One look for a list: a `.panel` (card, `--line` edge, 14 px corners,
`--shadow-1`) holding a `<table>` with fixed columns, rows about 60 px, a
quiet header, a line between rows. The row's name is ink, semibold, not
underlined until hovered or focused; what else is known of it is a small dim
line under it. The row's background answers the pointer. The name is the
row's link; the chevron at the end is a sign, hidden from a screen reader.

**It stays a table at every width** (ui.md, WebKit bug 257458): no `display`
but a table's on table, row or cell. On a phone (760 px and under) the
columns that don't fit are left out with `display: none`, and what they
showed is in the name's cell, in elements shown only there. The bars are not
sent twice: the phone's `<svg>` is a `<use>` of the cell's.

Bars grow once on load, transforms only, none with reduced motion.

## Every table

Every other table has the same look from the stylesheet alone, off its
markup, `<div class="scroll"><table>`, with no class to remember:

- **On the page it is a panel**, the `.scroll` its box. **In a card**, or a
  fold of one, it has no second box: it is drawn out by a cell's padding, so
  that its text starts on the line of the card's heading and a row under the
  pointer has air at both ends.
- The header is quiet (12 px, dim), the rows have a line between them alone,
  and cells are centred on their row, or read from the top once a
  `<details>` in the row is open.
- A row's header is in ink. One that links to what the row is about is the
  row's name: semibold, underlined when hovered or focused, its row 52 px or
  taller. Rows of numbers alone stay about 40 px. A task done or dropped has
  its name dim, as its row is.
- The columns' padding is as it was, so that a table that fitted a laptop's
  screen still does. On a phone a name's column is 104 px or wider: the
  table scrolls sooner, and a name isn't broken a few letters a line.
- The heat map and the change side by side keep their own look. What stacks
  on a phone (the proposals, a backtest) still does, inside its panel.

## The rules list

- **The heading is the finding**: "11 of 32 rules are noisy", the count in
  its kind's colour. The page's `<title>` and breadcrumb stay "Rules". It is
  of the team's rules in the period, whatever the filters pick. With no
  record: that precision isn't known, in the unknown kind. With none noisy
  and every rule that fired judged: "No rule is noisy", ok. With none noisy
  and some not judged, it says how many weren't, and isn't ok.
- **Groups.** In the default order the rows are in a section for each state,
  each with an `h2` (sign, name, how many in the list, a few words on what it
  means), a row group of one table in one panel ([one-scale.md](one-scale.md),
  "Rules"): noisy, not judged, nothing caught, ok, spare, didn't fire. The
  order is state, then noisiest first, and is made before the list
  is cut into pages. With a column's order chosen the rows are in one group
  with no heading, and the state is said in the line under the name.
- **Nothing twice over the list.** A state picked by its link over the list is
  said by the link: no chip says it again, nor, with no other filter than the
  team or an order, a count or "Clear all" ("all" beside it takes it away, and
  says how many there are). On Noisy's, the page's heading has said how many are, so
  what noisy means is under it, and the group's heading is for a screen
  reader alone. Another state's keeps its group's heading, as the page's is of
  the noisy ones whatever is picked. A link to nothing (0) is dim.
- **Columns**: pick, Rule, 12 weeks, Fired, Precision, What to do next.
  `cols=all` ("More columns", a link that keeps the filters, order and page)
  adds the rest of the numbers as they are today. The headers still sort.
- **Under the name**: the team, how many weeks noisy, then what the other
  badges say, in words with their sign: still firing, differs, not
  backtested, recorded, disposition, proposed, to check, expectation broken.
  Severity too. The notes and labels stay in the row's `<details>`.
- **Days, or 12 weeks**: with this week, four weeks or one week picked, two
  weeks of days, a stone a firing ([one-scale.md](one-scale.md), "Rules").
  With twelve weeks, "More columns" or a list cut to a marked kind or deploys,
  12 bars, 212 by 36. The weeks of the period are in full
  colour (what caught nothing: the warn mark in the noisy group, the stone
  grey in others), those before are pale; what caught something is blue, at
  the foot. **Each rule has its own scale**, the most of 10 and its busiest
  week, since on one scale a rule that fires twice a week is a line of
  nothing; How it works says so, and Fired is what rules are compared by.
- **Widths**: from 1440 px the trend, the count and the gauge are at their
  full width. Under it they are narrower and the gauge is left out, and
  under 1100 px the trend is narrower again, so that "What to do next" has
  120 px or more wherever it is shown beside the sidebar; `axe.mjs` measures
  it from 960 px (`next-col`).
- **Precision**: the number and a gauge. Not known is "–" and no gauge.
- **What to do next**: only what is worked out: the `for` or
  `keep_firing_for` suggested with its firings before and after, linking to
  the rule's proposal form; or its proposal waiting, linking to that. With
  neither, where to look, in words with no ground, by the first of the
  rule's own facts that says: more than half its firings came after their
  incident was over; more than half of what caught nothing during deploys; more than
  half fired again soon after resolving; things to check on its page (the
  badge then isn't said too); spare; nothing caught in four weeks or more
  that were judged in full ("Is it still needed?"); else its Number and for
  tab, or, of a New Relic condition, which isn't swept, its firings. A list
  kept to a marked kind, or to what is outside it, leaves out what speaks of
  whole weeks. A noisy rule always has
  one; a rule that isn't, only for the facts that aren't about noise. Why no
  change is suggested isn't kept, so it says that none is, never that one
  was tried.
- The sum is the table's last row. Picking and the bulk bar are as today:
  one form around the table.

## The incidents list

- The heading: "1 of 4 incidents was missed", in bad; none missed and all
  judged, ok; caught only by noisy rules, warn; some not judged, said.
- Under a row for each week, the latest first, each week saying how many and
  how many of them were missed ([one-scale.md](one-scale.md), "Incidents");
  the period and filters are as before.
- Columns: state (a square with the sign, its word for a screen reader), the
  incident (title; under it id, start, how long), **when an alert came** (the
  incident a shaded span, the first alert's bar from when it fired to when it
  resolved), first alert ("3m after it started", the rule under it; or
  "Missed", with the change that would have caught it).
- Each row's own scale: its start at 25% and its end at 90% of the cell, an
  alert further before than that drawn from the edge. An incident with no
  end written down has no right edge. The words say the times.
- A missed one with a near miss has a dashed bar for as long as the
  condition really held (`From`, `Held`), never to the incident's end.
- The ends of the first alerts are read in one query for the page, not one a
  row. No schema change. An end not known is drawn to the edge, and says so.

## An incident's page

1. The heading, its state, when, how long, labels.
2. **One card**, the overview's fix card:
   - missed, with a near miss: "Why it was missed, and what to change". The
     change; why nothing fired; when it would have fired; the week's firings
     before and after (`NearMiss.Before`, `After`), as stones, and how many
     of the after caught nothing; the one filled button "Propose it", and
     "Make a task" as text; the line to change in a `<details>`. With
     `After` nil: "how many more firings it would bring isn't known", in the
     unknown kind. By its value: the same with the threshold, and the
     button that goes to the rule's form. More near misses are in a
     `<details>`;
   - missed, no near miss: that none of the rules looked at came near, only
     once near misses were worked out for it, else that they weren't; the
     rules about it that didn't fire, and "Propose a rule that catches it";
   - caught: "Caught", how soon, by which rule; that nothing needs changing,
     unless it was caught barely, which is a warning with what little room
     there was, or its room wasn't worked out, which is said; every catch in a `<details>`;
   - caught only by noisy rules: warn, linking to the rule;
   - not judged, before what was backtested, covered, dismissed: what is said
     today, in the unknown kind.
   A change its rule has already (its "for" now as short or shorter, or no
   rule of the name in effect) is said to be so, and not offered.
   A reader who may not act sees the button off and why, as today.
3. **When the rules fired**: a panel, one unbroken shaded span through all
   rows, a bar a firing, "3m after" over the one that caught it. A
   rule noisy that week is paler and says so under its name. A near miss is
   dashed for as long as the condition held.
4. **More**: a panel of closed `<details>`: backtest with the rules now (open
   when it has an answer), tasks (how many), comments (how many), impact
   signal, change it. "Was it real?" is a decision, and stays in view above.

Every fragment linked today (`#backtest`, `#timeline`, `#signal`, a
comment's) still lands on what it named, in view.

## The firings of an hour

The hour's page, where a stone of the overview's board goes, draws its bars
by the hour as wide as the page: one hour is one block a screen high. The
chart keeps its height whatever the width, a bar is 48 px wide at most, and
a span with one bar draws no chart: the count says it.
