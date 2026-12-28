# What to fix first, and whether all is well

Status: accepted, 2026-12-22. Changes the overview's order of
[the board](board.md) and [the renewal](ui-renewal.md), and the "where a
kind is drawn" rule of [the web UI](ui.md#status-colours).

[One week on one scale](one-scale.md) changes the look of this first screen:
the status cards are one strip, the cards of What to fix first are rows of one
sheet with the week drawn in them, and the board is under More.

## The problem

What Lapilli knows that nothing else does is one line: with this "for", 41
firings would have been 9, and the 2 incidents the rule caught would still
be caught. On the overview it is grey text in the board's second card and
the third row of a table; on a rule's page it is 1,000 px down. The page is
3,436 px long at 1440 with 287 links, the menu has 19 pages of one weight,
nothing says at a glance whether all is well, and at 1920 px a fourth of the
window is empty margin. How much later the longer "for" catches an incident
is worked out and said on no page.

## The overview, top to bottom

1. **Status.** One sentence, then five cards, each in the colour of its
   state. A page of green cards is read as "nothing to do".
2. **What to fix first.** Three cards, the rest in a disclosure.
3. **The last 7 days**: the board, as it is, its sentence at `--fs-l`.
4. **After the change**: up to three rule changes measured, before,
   predicted and real, from what Outcomes has. Left out with none measured.
5. **More**: closed disclosures, one each: the other figures of the week
   (with the headline and what isn't about the status), where the noise is,
   the twelve weeks (charts and table), open tasks and outcomes.
6. The "Set up" line, last, but where nothing is judged yet, where it stays
   first.

Nothing said today is lost; a link to `#trend`, `#by-week`, `#week`,
`#so-far`, `#heat-h` or `#look-h` still lands: an id inside a closed
disclosure is opened by the browser when the fragment names it
(`hidden=until-found` is not needed for `<details>` in the browsers we
test; where it isn't, the disclosure's own summary carries the id).
Notices that say a number isn't known (no record, not backtested, run
failed or held, catching up) stay in view, under the status cards.

### Status cards

The four main tiles and one more, the backtest's own health. The tiles are
of the last whole week, and say so once, over them.

| Card | ok | warn | bad | unknown |
|---|---|---|---|---|
| Incidents missed | none, with a record kept | only noisy rules caught one | one or more missed, in the week or in the board's 7 days | no record; one whose week wasn't backtested and none missed |
| Precision | at the noisy line or over | under it | – | not known, or no firing |
| Noisy rules | 0 | 1 or more | – | not known |
| Woken for nothing | 0 | 1 or more | – | not known |
| Backtest | the last run read every rule, and isn't behind | some rules not backtested, held, or behind | failed, or none backtested | no run yet |

- A missed incident of the board's 7 days that isn't in the last whole week
  is said on the card in a line ("1 in the last 7 days"). Green cards with
  an incident missed yesterday would be a lie. With none missed in the week
  itself, that line is the card's state: "0, ✕ Missed" contradicts itself.
- **What Lapilli can't judge is never green.** As everywhere.
- The card's wash and edge are its kind's, its number the kind's text
  colour, and its state is said in a word with the kind's sign: ✓ fine,
  ⚠ to look at, ✕ missed / failed, ? not known. Colour is never alone. What
  is on the wash is ink, dim or the kind's own text (4.5:1, `TestContrast`);
  the change from the week before is dim there, its words saying better or
  worse. This is the one place, with the rule page's figures below, where a
  card is filled.
- One missed in the week, the sentence counts those since on the board too.
  Under it, the incidents it counts, each a link with when it
  began: the latest three, and how many more.
- A card is as high as what it says: Precision says what it is under in
  place of "To look at", and what it was judged against is said over the
  cards. Backtest has the hour of the last run large, or its day when that
  wasn't today, with the hour under it.
- The sentence: with a bad card, what is bad ("1 incident missed"); else
  with a warn one, how many cards to look at ("2 of 5 to look at"); else with
  an unknown one, that not all is known; else "All is well", in the ok
  colour. "All is well" needs all five ok.
  A week known only in part (backtesting began in it, its last hours
  aren't read yet), or a team that owns no rule, leaves nothing of the week
  ok: what would be is unknown. So is what a team missed, over a missed
  incident no team owns, that week or since.
  The Backtest card speaks of the latest run that backtests the rules, not
  of a digest or a review after it, whose failure is a warning.
- The order: what is missed first, then the rest as above.
- Time to catch, which takes the place of Woken for nothing where sleep
  isn't set, has no state: no colour, and it isn't counted.

### A card of What to fix first

The items are those of What to look at, in their order, unchanged for the
digest, MCP and the API. A card has: the name, a link; what to do; the
numbers; the risk; one action.

- With a backtest (a longer "for", or a `keep_firing_for`): `41 → 9`, the
  span it was backtested over, and a heap of stones: one for each firing
  before, those gone as a dashed outline. Over 60, a stone is several, and
  the card says how many. The stones are `aria-hidden`; the numbers say it.
- The risk, always there with a backtest:
  - incidents caught and kept: "✓ still catches the 2 incidents it caught",
    and when the most any is caught later isn't 0, "⚠ up to 28m later"
    beside it, warn. **It was said nowhere.**
  - none caught in the span: "? it caught no incident then, so what this
    would miss isn't known", unknown. The one-line text of a suggestion
    ("still catching 0") says the same everywhere it is used: the rules
    list, the rule's page, the digest, the board, the CLI's report.
- Without one: the firings and the reason, as now, and stones only where
  the reason is a count of firings.
- An item of several lines leads with the backtest's; the others are listed
  in short under it.
- The action: "Propose it" for a "for" (the rule page's form and its
  conditions: read-only, editor, one proposal at a time), else the task's
  form, else the way to the rule. The task's form or its pill stands under
  the proposal's. The first card's is filled, the others outlined.
- "What to change", a disclosure: the rule's name and its line before and
  after, with the new line `user-select: all`, for those who run with no
  `--changes`. There is no copy button: no script.

## A rule's page

The same card, "What to do first", straight under the name, before the
facts and the tabs, on the Overview tab. The page's own actions go in a
closed disclosure, "Other actions", when that card has a proposal to
make; "Propose a change" is then outlined. Its figures take the status
colours where they have a state: Precision (warn under the noisy line with
enough firings to be called noisy, else ok), Backtest (warn when it
differs, else ok), each unknown when not known; the others none.

## The menu

Overview, Rules and Incidents, always in view, under no heading. The rest
under one disclosure, "More", in its three groups with their names, open
when the page shown is in it; its summary has the count of what waits
(tasks open and proposals to approve) and the ✕ of a failing source. On a
phone the menu is a list already asked for: everything is in view. The
breadcrumb of the three has no group. No page, name or URL is gone.

## The window

- The page fills the window beside the sidebar: no centred column. `main`
  has a gutter of `--sp-6` (`--sp-4` on a phone) and stops at 120rem,
  from the left; a line of text keeps its 46rem.
- The row of breadcrumb, search and account is a bar: the sidebar's
  ground, a hairline under it, edge to edge.
- From 100rem of window the three cards stand side by side, each a column
  (name, numbers, risk, action, their rows aligned by `subgrid`), so that
  the board starts on the first screen.
- Charts keep their aspect: three across, none higher than 260 px.

## Motion

None on load. The stones that would be gone are dashed outlines, before
beside after; the heap is a link to the firings it counts.

## Bounds

- No script, no inline style, no schema, no flag; the suggestions'
  results are read already.
- Four languages; WCAG 2.2 AA; no page wider than 320 px.
- New fields of `dashboard` are not in the API's answer unless documented.

## Checks

- Each cell of the status table, and each sentence (table test); "All is
  well" not said with a board's missed incident, a failed run, a run behind,
  or no record.
- A suggestion with 0 incidents, with a later catch, over 60 firings; a
  reader who may not propose; a proposal already open.
- The menu in each role; the ids above.
- axe and `layers` in 4 languages, light and dark; overflow at 320, 390,
  640, 960, 1100, 1280, 1440, 1920 and 2560.
