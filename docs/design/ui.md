# The web UI of `lapilli serve`

Status: phases 1 and 2 in v0.35.0; phase 3, a rule's page, in v0.37.0;
phase 4, the way to change things, in v0.38.0; phase 5, many at once and
ways in, in v0.39.0; the two items left after it (a proposal for the rules
picked, a rule's labels as chips on the list), with the rules table made to
fit a laptop's screen, in v0.40.0; first use (bundle 20), built,
unreleased; status colours (bundle 28), built, unreleased; plain controls
and fewer words (bundle 59), in 0.60.0 and 0.61.0; read-only lines, the
rules list under 1200 px and a rule's team said (bundle 62), built,
unreleased. This is how the
pages are put together: the status colours every page uses, the frame
every page has, the team and period carried from page to page, the
search, the rules list and its filters, a rule's page, the way to change
things (a proposal's page, the lists' facets, a quiet window's preview,
the Administration page), what can be done to many at once and the ways from a
number to what makes it, what a first-time reader would get stuck on, and
what is left.
[serve.md](serve.md) says what each page shows;
[access.md](access.md) how the pages meet WCAG 2.2 AA.

## What holds for every page

- **No script.** The Content-Security-Policy allows none, and no style
  either but the one stylesheet: no `<script>`, no `<style>`, no `style=`
  attribute. Everything is drawn on the server; what a script would do in
  another UI is a link, a GET or POST form, or a `<details>` here (see
  "Without a script" below).
- **Four languages.** Every text goes through `t` and is in
  `internal/serve/i18n/{es,ja,ko}.json`; `TestPagesInEachLanguage` fails on
  a text a page shows without one, and `TestFrameTextsTranslated` on a text
  a template or the frame names that the pages it renders don't show. The
  catalogs have no plurals of their own: a count of one has a text of its
  own where English says it apart ("1 line the same", "1 of 1 proposal").
  A text asked as one text with its count among its arguments (a template's
  `{{t "%d windows found"}}`) has its singular in `plural.go`: `tr` says it
  when the count is 1, and a text with two counts has a singular for each
  and both. `TestOneTextsComplete` holds that each singular is in every
  catalog and leaves no plural noun after a 1.
  In Korean and Japanese a person is named with an honorific (님, さん),
  Lapilli itself and a recipe without ("Lapilli 가 만듦").
- **WCAG 2.2 AA.** A sign (●, ≠, ⚠) is never alone: each badge has its name
  in words, the sign `aria-hidden`. Text is 4.5:1 and the edges of controls
  3:1 on every surface, in light and dark (`TestContrast` holds the
  stylesheet's tokens to it). At 320 CSS px and at 200% zoom no page scrolls
  sideways; a wide table scrolls in its own box. A field's label holds it
  within the page's width, and the bar's team list is no wider than the
  screen: a team's long name doesn't push the bar past 320 px.
- **What a page says.** A line is on a page because a reader decides by
  it, or would go wrong without it: what a number is of, a limit of the
  record, a risk, a permission, why something failed. What a number means
  and how it is worked out is behind a `<details>` (a number's "?", a
  notice's "Why"). What the page's title, headings, controls and states
  say already isn't said again: a first paragraph doesn't put the title
  in other words, a list doesn't say how to pick from it, an empty state
  is a line and the link or button there is to press. A limit of the
  record stays in view, once a page, in a line ("No incident written down
  for the week of 2026-10-26 or the two weeks before: precision isn't
  known, and no rule is called noisy."), its why behind "Why". Bundle 59
  took out what a real deployment's pages said that their reader knew
  already: the overview's ○ and ● (its legends and headers have them), the
  rules list's first paragraph (the bar, the sort and the count say it),
  the Precision chart's definition, and how to make a task where there is
  none. The line that says what the rules list's checkboxes do stays,
  shorter ("Pick rules to act on several at once."), under the list
  ([lists.md](lists.md)): until one is picked, the bar is hidden and the
  column shows no header, so without it nothing says what picking does.
- **Controls.** A field, a select and a button are one height (2.25rem)
  and one corner (8px); none is a pill. A pill is a status (a badge, a
  task's state) or a filter in effect (a chip), never a thing to press,
  though it may be a link to what it names (a task, a proposal). The
  page's main action is filled with the accent; one beside it is outlined;
  a way elsewhere is a link, underlined, with no arrow after it. An arrow
  is a span of time, between its ends, or the way through a list a page at
  a time (the firings' "Earlier →"). A select keeps its browser's own
  arrow, and nothing is drawn beside it; a `<details>`, its own marker, or
  one sign that stands for it (a number's "?", a row's "+N"). Cards have
  an edge, no shadow under it, so that a card in a card isn't two boxes
  and a shadow.
- **Bounds.** A page asked with a query of more than 8192 bytes is
  refused, 414, before anything is read for it. A search (`q=`, the bar's
  or the rules') of more than 500 characters is left out whole, and the
  page says so; of its words, the first 20 are used, and the rest named,
  "Left out: more than 20 words". A facet takes 20 values, a value given
  twice once. Several `q=` are one search, joined. What a page does with
  what it is asked doesn't grow past these.
- **A few at a time.** A page not kept already is worked out with seven
  others at most (`pageRenders`); another waits its turn up to ten
  seconds, then is answered 503, with `Retry-After`. The turn is held
  while the page is worked out and rendered, and given back before any of
  it goes to the network, so that readers who don't read hold none
  (`TestSlowReaders`); and while the page waits for the heavy turn (the
  settings tried over a week, a report's preview), given back and taken
  again once it has that one (`TestHeavyHoldsNoTurn`). A page is rendered
  whole into one buffer; one past what the page cache keeps (2 MB: the
  rules list at two thousand rules is 5.5) goes from that buffer to the
  response, not copied into the cache's besides, and has 30 seconds to
  go to the network, then the server gives it up; an API's answer as big
  keeps the server's two minutes. Only pages wait, a quiet window's
  preview among them (`TestPreviewTakesTurn`): the API, MCP, the health
  checks, the metrics and the ports that take notifications and copies
  don't. Forty-eight `/rules` at once, at two
  thousand rules, went from a peak of 1.4 GB of heap to 550 MB.

## Tokens

The stylesheet draws from five scales, defined at `:root` in
`lapilli.css`. A value that is not on a scale is a deliberate literal and
says why beside it.

- **Type** (`--fs-*`): `xs` .8rem (a badge, a legend, a caption under a
  number), `s` .9rem (the text of a table, a field, a button, a note: the
  working size), `m` 1rem (body, `h3`, a menu), `l` 1.2rem (a card's `h2`, a
  lead sentence), `xl` 1.4rem (a page's `h2`, the second tier's numbers),
  `2xl` 2rem (a number in a panel, a phone's title), `3xl` 2.25rem (a
  title, a tile's number). A chart's own words are in SVG units, not rem.
  Headings: `h1` 3xl/500, `h2` xl/500, `h3` m/600 (set apart by weight, not
  by size), a card's `h2` l.
- **Space** (`--sp-1` to `--sp-8`): .25rem to 2rem, a 4 px step. A gap, a
  margin or a padding is a step; a value between two steps is rounded to
  the nearer. Not tokens: hairlines under .2rem, a negative offset that
  cancels a neighbour's padding, a `calc()` that measures a column.
- **Corners** (`--r-*`): `control` 8px (a field, a button, a notice, code
  blocks, a menu), `card` 12px (a card, a tile, a panel, an empty state),
  `pill` (a tag, a chip), `xs` 4px (a swatch, inline code, a heat cell). A
  list that opens is a `card`, its rows `control`, .25rem in: the two
  corners share a centre.
- **Shadows**: `--shadow-1` for what is lifted a little (the skip link, a
  hovered name), `--shadow-2` for what floats over the page (a menu or a
  list that opens). A card has none. An inset ring or a bar drawn as a
  `box-shadow` (a picked row, a current tab) is a drawing, not a shadow.
- **Layers** (`--z-*`): what is over what, said once: the bar fixed at the
  foot, a list opened in the page (`menu`), the top bar with its own list
  (`top`), the header (`head`), the skip link (`skip`). A component's own
  order (the board's pebbles, capsules and bubbles) is under 10 and kept
  inside it by `isolation: isolate`. An element with a
  `view-transition-name` is a stacking context: a `z-index` inside it
  counts there alone, so it takes a layer itself
  (`TestLayersNamedForTransitions`). The top bar had none, and the page was
  drawn over the account's list; `layers` in `axe.mjs` opens every list and
  checks that nothing is over it and that it is inside the window.
- **Surfaces**: two paddings, roomy (`--sp-4`: card, tile, panel, strip,
  empty state, note, filter form, danger zone) and compact (`--sp-2
  --sp-3`: notice, code, the bulk bar, the second tier's tiles, a statbar).
  Two corners, as above. One rule each, near the top of the file.
- **Tags**: a count, a mark, a state, a label and a filter are one look
  (`.tag`, `.pill`, `.badge`, `.count`, `a.chip`, `span.chip`, a check's
  summary, "+N" of labels) in two sizes: small (`xs`, in a row or beside a
  name; badges, pills, tags, counts) and regular (`s`, picked or pressed:
  chips and the checks' summary), in the five status kinds. A chip keeps
  the control's colours (ink on the card, its edge 3:1), and the regular size wraps, so that a filter as long as what it filters by never takes a page sideways at 320 CSS px. A plain tag or count has no wash, so that the status "unknown" (the grey wash, a stronger edge) isn't taken for it.

Literals kept on purpose: the sizes the wide tables were fitted at
(`.85rem` and, in Spanish, `.77rem`, in the rules list, the heat map, the
weeks and the goals tables), a field's 16 px on a phone (Safari zooms in
under it), the header's and the bar's paddings on a phone (the title stays
in the first 160 CSS px and the team and period on one row at 320), a
table's 1.7 line height (a link in a cell is 24 CSS px tall).

## Status colours

What a state is reads at a glance, as it does in Argo CD: fine, needs a
look, broken, under way, or not known. Each state the UI draws is one of
five kinds, and the same kind on every page.

### The tokens

Each kind is three tokens of the stylesheet, in light and in dark: its
text colour (`--ok`), a wash (`--ok-wash`) and a line (`--ok-line`).

| Kind | What it means | Light: text, wash, line | Dark: text, wash, line | Sign |
|---|---|---|---|---|
| `ok` | fine, done, as predicted | `#0a6349`, `#d8f0e5`, `#2f8a68` | `#7fd8b2`, `#13352b`, `#468a6e` | ✓ |
| `warn` | needs a person's look: noisy, stale, waiting for approval, going nowhere | `#7a4900`, `#fcedc9`, `#a4741a` | `#f2c161`, `#392c13`, `#a07a2c` | ⚠︎ |
| `bad` | failed, missed, overdue, given up | `#bd2f12`, `#fdeae5`, `#cf5c46` | `#ff9078`, `#3c1b17`, `#c0624f` | ✕ (✗ for missed, as before) |
| `info` | under way, or in effect now | `--on-blue`, `--tint-blue`, `#5c86bd` | `--on-blue`, `--tint-blue`, `#5b7ea8` | ↻ under way, ● in effect |
| `unknown` | not known: no record, not judged | `--dim`, `--panel`, `--line-ui` | the same | ? or – |

A notice's sign leads it, in its text colour. Not known's, a "?", is drawn
in a ring there (bundle 69): bare at the start of a sentence it read as a
question mark left there, not as a sign as ✓, ⚠︎, ✕ and ↻ do. In a cell,
a badge or beside its word ("? not judged") it stays bare.

The ok green is a cool one, a teal-green as Argo CD's, told apart from
the blue of the accent. Each text colour is 4.5:1 or more on its wash,
the card, the background and the panel; ink, dim and the accent are 4.5:1
or more on each wash, as a notice's body is ink, its quiet words dim and
its links blue; each line, and a link's underline (`--line-ui`), is 3:1
or more on the card, the background and the wash. `TestContrast` holds
every one of these pairs, in light and dark, and resolves a token that
names another (`var(--x)`), so a change to the palette that breaks one
fails.

The palette is the mark's (docs/design/one-scale.md, "The palette"):
nothing in the stylesheet is olive or cream. Beyond the kinds, `--bad-fill`
and `--on-bad-fill` are a filled block that says something is bad, and the
sidebar has its own tokens, the same navy in light and dark: `--rail`,
`--on-rail`, `--rail-dim` (its quiet text), `--rail-on` (the page it is on),
`--rail-line` (a field's edge there), `--rail-warn` and `--rail-bad` (the
counts). `TestContrast` holds their pairs too.

A diff's `+` and `−` lines are `--ok` and `--bad`. The incidents chart's fills
(`--viz-good`, `--viz-warn`, `--viz-bad`: caught, only noisy rules,
missed) are the kinds' hues as chart fills, dark mode its own: light
`#198f68`, `#ae8809`, `#bc1523`, 3.95, 3.23 and 6.24:1 on the card; dark
`#2bab81`, `#c38822`, `#d14747`, 5.02, 4.76 and 3.26:1. Every pair of them
is 8 or more apart (ΔE in OKLab, ×100) under protanopia and deuteranopia
as Machado, Oliveira and Fernandes (2009) simulate them at full severity,
the closest 8.5 in each mode; caught and missed are apart in lightness
too (OKLab L 0.58 and 0.51 in light, 0.66 and 0.59 in dark), so that they
differ for those who see neither red nor green. `TestChartFillsApart`
works these out from the stylesheet, as the dataviz validator does; the
legend and the table below the chart say them too.

### Where a kind is drawn

On small surfaces alone, never a row or a page filled, and one kind of
card: a status card (the overview's first block, and a rule's Precision and
Backtest) has its state's wash and edge, its number and word in the text
colour, and the state said in a word with its sign, never by colour alone
([fix-first.md](fix-first.md)). The classes `k-ok`, `k-warn`, `k-bad` and
`k-unknown` draw those. Elsewhere a kind is a
class, `status-ok`, `status-warn`, `status-bad`, `status-info` or
`status-unknown`, which sets the kind's three colours on the element; what
it is on draws them:

- **A word, a cell, a sign**: the text colour (an overdue date, a run's
  error, the missed count in the table of the weeks, an incident's "Caught"
  cell, a tile's number, the overview's "Nothing to look at now").
- **A badge or a pill** (`.badge`, `.pill`): the text, the wash, and the
  line as its edge, its sign in its text. The shape is the badges' as
  before.
- **A notice** (`.notice`): a box of ink on the wash, a line of the kind
  4px wide down its left, its sign (`.sign`) first, in the text colour.
  What was a red box (`p.warn`, `div.warn`) is a notice of warn or bad, by
  what it says; the banners above every page (changes paused, the
  server's work, its error) are notices too.

The blue accent keeps what can be done (links, buttons, the focus ring,
the page a reader is on, a hint that suggests an action, "rules changed"
marks); the blue and the slate grey of the charts keep what caught
something and what didn't (stones, strips, timelines); the lavender ramp
keeps where the noise is, how much, not a status, with the quiet windows'
marks. The Noisy badge, which was lavender, is warn.

### The mapping

`statusKinds` (`internal/serve/statuskind.go`) is the kind of each state a
page draws from the ledger, by what it is a state of and its value; the
templates ask it (`status`), and a state it doesn't list is unknown. The
rest are written in the template that draws them.

| Kind | States |
|---|---|
| ok | a rule's `○ OK`, of a rule some of whose firings were judged; a proposal `✓ approved`, `● applied`; a task done; a rule to keep (`✓ keep`); a rule change "as predicted"; Outcomes' Runs tile, "all ran", the runs up to date; notifications, "Last sent from the outbox"; an incident caught (its "Caught" cell); the overview's "Nothing to look at now", the one empty state that says all is well (`allClear`); a change "better"; the incidents chart's caught; an incident source working (`✓ working`), and a source on the Sources page |
| warn | `● Noisy`; `≠ Differs`, `◌ Not replayed`; `⚠ n to check`; rules not replayed (Outcomes' tile, the Run history page's "Not replayed" cell, "no longer replayed"); a proposal `◷ awaiting approval`, stale (`⟳`, on the list and its page), one event alone can't fire it, made by an agent (its notice, its badge, its line on the list), a backtest that didn't finish, an earlier backtest's misses, closed as expired; changes paused (the banner, the Proposals page, Settings); the record gone quiet (Outcomes' tile and note, the overview's line); the overview's last run that replayed some of the rules and not all (`⚠ n of m rules couldn't be replayed`), and the Precision tile's week under the noisy line (`⚠ under the noisy line`, with its level); what `--config` declares that can't be kept, what was given back; teams whose names differ only in case; no one can approve; the digest or a report going nowhere, a report's place gone; notices waiting, or failed and to be tried again; the check's series empty; reports stopped; a report's or a quiet window's team removed; an incident caught only by noisy rules (`◐`); a rule change "not as predicted"; an incident source gone quiet (`⚠ quiet`), an impact signal a selector of which has no data (`⚠ no data`), or read and waiting to be read again (`⚠ no record`, and the criteria's notice), proposals a try of the incident criteria would hold |
| bad | a run's error, and the server's error banner, a failure to read a history source said first in plain words, and the overview's last run that replayed none of the rules (`✕`); `--config` that can't be used at all, or that the ledger couldn't be kept to; notices given up on; the digest failed; an on-call schedule's read failed; Outcomes' Runs tile, "n failed"; a task overdue; a proposal closed as failed, and its reason; a backtest that misses incidents; would have caught while it was off; an incident missed (`✗ nothing fired`, "Nothing fired."), the missed count of the table of the weeks; a search not understood; a change "worse"; an incident source failing (`✕ failing`, and why), a source failing or down on the Sources page, the incident criteria that failed to be read again, a try that couldn't read them |
| info | a proposal `↻ being applied`; `✎ Proposed`; a quiet window `● active now`; the server's work (`↻`); catching up on the overview; behind on Outcomes, and its Runs tile ("all ran") while it is; a rule change "measuring", "rule written"; `⇣ Recorded only`; a task open or doing, and the overview's link to one ("task #n"); a rule to tune (`± tune`); the reason of a proposal approved or applied (it waited while its rule fired); an incident source set up and not read yet (`↻ waiting`), the incident criteria waiting to be read again |
| unknown | `? No record`, the weeks' "no record" tag, a week no run replayed ("–" in its tiles, the charts and the table, its tag "not replayed", and the notice above the tiles); the notes of weeks with no record; "–"; a backtest with no record (`no_record`); a rule none of whose firings was judged (`? No record`; `ruleRow.PerfClass`); `– Silent`, `⧉ Spare`; a proposal undone, closed as refused, dropped or changed in review, and the reason of one refused; declared; a rule to retire (`⊘ retire`, struck through); a task dropped; a rule change superseded, without a week before it, taken away or replayed again; Outcomes' Runs tile before any run; an incident source not set up (`? not set up`), none written in four weeks; the impact signal with no Prometheus to read it from |
| no colour | what is left to do or not found, but isn't a verdict: "No proposals yet.", "No proposal waiting for approval is stale.", every other empty state; the Cleanup page, whose names are neither well nor wrong |

Three were left open, and are so: catching up is info, as Lapilli does it
by itself and nothing is for a person to do (behind, on Outcomes, the
same); a task doing is info with open, both under way, as lavender was the
noise's; and More's counts have no colour, as each is a number whose
word ("to approve", "open") is read out but not shown, so a colour there
would say a state alone. The two counts beside Rules and Incidents are said in
words ("1 noisy", "1 missed"), so they are amber and coral.

### Two rules

- **What Lapilli can't judge is never ok or bad.** No record, no verdict:
  a week, a rule or a backtest with no incident written down to judge its
  firings by is unknown, and a number of it is "–" in no colour. A rule
  none of whose firings was judged is "? No record", however few they
  were, in the Performance facet too, and its precision "–" beside it says
  why in words; seen from a team's pages, a rule of the team's is judged by
  the incidents the team owns, on its page as on the list. A headline number's change is
  better or worse only when both weeks were judged (`tile.Better`,
  `tile.Worse` stay false otherwise), and a no-record backtest's difference
  is a plain number or "–". A firing that caught nothing with no record to
  judge it by is never ● either, nor "caught nothing" as one judged:
  counted, not judged, it is "? not judged" wherever firings are drawn,
  counted or listed (the overview's weeks, chart and table, the rules
  list's ● column, a rule's numbers, strip and latest firings, a day's
  firings by the hour and one by one), each asked as the report asks it
  (`ledger.Ledger.FiringJudged`: its day's record, or its week's with
  `--record-by-week`, or the signals tied to it), so that no page calls black what the summary counts unjudged. The
  overview says why once, in a notice above its tiles when the last whole
  week has no record, with where incidents come from and where to write
  one down; the tiles it leaves unknown say only "not known: no record".
- **No change shown, no change said.** A change is one between the numbers
  as they are shown, on the overview's tiles, Outcomes' then and now and a
  rule's panel: two that show the same (1.2% and 0.8% both "1%") are "as
  the week before", or have no change at all ("no change" on a rule's
  panel), in no colour and with no word. Points are between the whole
  percents shown, rounded half to even as `%.0f` rounds them
  (`ptChange`); a count's change is the difference of the counts shown
  (`countChange`), never a share of the earlier one; a time is in the
  unit this week's is shown in, whole minutes from an hour on. So two
  numbers that differ never read "0 pt", "0" or "0s", nor "41s" beside
  "1h5m" (`TestNoChangeIsNeitherBetterNorWorse`). Outcomes' weeks set a
  change only once then was measured over a span.
- **A change reads one way.** Wherever a headline number is set beside an
  earlier one, its change is a direction word and an amount in the
  number's own unit, never a bare signed number, and the earlier number
  is said where the tile doesn't already show it: "Down 3 pt from 15% the
  week before", "Up 12 from 98 the week before", "Down 4m from 8m the
  week before" on the overview; Korean "전주 15%에서 3%p 감소", Japanese
  "先週の15%から3ポイント減少". A share changes in points ("pt", %p,
  ポイント, "p. p."), a count by the difference of the counts, a time by
  the difference of the times as shown (each cut to the unit it is shown
  in, whole minutes from an hour on, else seconds; "Up 10s from 59m50s"
  beside "1h0m"), unsigned. Outcomes' tiles already say "then
  X", so theirs is only "Down 3 pt"; Incidents missed shows counts ("2 of
  5"), so its change says the shares: "Up 15 pt from 25%". The direction is of the number;
  whether that is better or worse is said apart, in a word and a colour
  (below). A time to catch is shown without a plus ("4m"); a median
  below nothing, a firing before its incident began, keeps its minus and
  the tile says "before the incident began". A proposal's backtest table
  says its Difference column the same way ("Down 24", "no change", "Up 2,
  worse") (`TestChangeReadsOneWay`).
- **Colour never says a state alone.** Each kind has a word or a sign
  beside it: a badge its sign and name, a notice its sign and sentence, a
  cell its words or the column's. A quiet window in effect now says
  "active now"; an overdue task "overdue" (기한 지남); a headline number's
  change "better" or "worse", as a rule's panel says it.

`TestStatusKinds` renders the pages the accessibility checks do, with a
proposal in every state and the other states they lack added
(`statusStates`), and seven deployments beside them (nothing judged yet,
no record, nothing to look at, an incident only a noisy rule caught, rule
changes measured, notices sent and failed, changes paused:
`statusSites`). Each state of its table (`statusWant`) is named with the
pages it is on. On those pages it is found by its words, and every
element that says it is drawn in its kind, by its own class or the one
around it, so that a class left out fails as a kind changed does, and a
state not found fails; on every page, an element coloured that says it is
of its kind (`○ OK` of a rule with nothing judged, and "all ran" behind,
excepted, `statusAlso`). Every notice starts with its sign; "–" or no
record drawn ok or bad fails, and so does a rule none of whose firings was
judged drawn ok or bad, on the list or its page. `TestOutcomesRunsKind`
holds the Runs tile to ok, info and bad; `TestChartFillsApart` the chart's
fills. `TestA11yServe` serves `statusStates` too, so that axe checks each
kind's contrast in a browser, in light and dark.

## The frame

### The window

The page fills the window beside the sidebar, from the left, with no
centred column: a gutter of `--sp-6` (`--sp-4` on a phone), stopping at
120rem; a line of text keeps 46rem.

### The rows

On a screen 960 CSS px wide or more, what is global is in the sidebar, navy
in light and in dark, and the page has what is its own.

The sidebar, top to bottom: the mark and name; the search; the pages; and,
at its foot, once, "read-only" where no one is named and the reader may
change nothing, and the account (who is signed in) where someone is, else
the language, as a picker whose list opens upwards. The search's submit is
an icon in its field. The search page has no search in the sidebar, as its
form is in the page: there is one search landmark on a page.

The page, top to bottom:

1. **The top bar**: the breadcrumb of a deep page (an item's, such as a
   rule's) on the left, and what the server is doing on the right. A page of
   the menu starts with its title: the sidebar marks where the reader is,
   and the bar is left out where it would hold nothing.
2. **The status notices**, if there are any (below): they say what is wrong
   with what the page shows.
3. **The scope**, only the team and the period (`.bar .ctx`), left-aligned,
   directly over the title. A page with neither has no such row.
4. The title and the content.

There is one account menu (`details.picker.end.acct`), at the sidebar's
foot, and the language is a row of it, "Language", which opens to the links
(the one chosen `aria-current="true"`, each with `lang` and `hreflang`, and
"Browser's language"). Where someone is signed in, its summary is their
name and the menu holds their role, the Language row and Sign out. Where no
one is (no sign-in, or signed out), its summary is the language the page is
in, by its own name, with "Language" read out before it, and the menu is the
Language row, open. On a narrow screen the header, the menu and what they
hold are on the same navy: the language and the account are at the menu's
end, and the search is the header's link.

On the navy the focus ring is white, and the accent's inside a list or panel
of its own colour. A date is not broken at its hyphen: where a sentence or a heading holds one
that could wrap there, the template marks it as one word (`span.date`, by
`dated` and its helpers in `wbr.go`), so that a date and its time break, if
they must, at the space; the text is as it was, so what is copied is too.

### Status notices

The notices of the frame are lines a reader can act on, not log lines.

- **What the server is doing** is one quiet line at the top bar's right end,
  verb first and ending in an ellipsis ("↻ Sending the
  weekly digest…", "↻ Backtesting 2026-11-03 10:00 → 11:00…", with a
  percentage in place of the ellipsis while every firing is judged again).
  It was a full-width blue box on every page, with a fragment in it ("the
  weekly digest"). On a narrow screen there is no top bar beside the
  breadcrumb, so the same line is drawn beside the breadcrumb of a deep
  page, else in a row of its own under the header (it is in the page twice,
  as the sidebar is, and one is shown); a phone's first screen allows for
  what comes before the title (`fold-390`, which counts it).
- **On a narrow screen the frame's other notices are one chip**, in the
  header's row between the menu and the search: the worst kind's sign and
  how many ("✕ 2 problems", "✕ 1 problem", or "⚠ Changes are paused" where
  that is all), which opens them in full over the page as the menu does
  (`details.statuses-fold`, the page behind hidden while it is open). The
  notices are in the page twice, the full ones for a screen 960 px or wider
  and the chip's for a narrow one, and one is shown. Stacked they pushed a
  phone's title ~107 px down (overview 132 to 239); the chip leaves it where
  it was, and `fold-390` counts the frame's notices again, subtracting only
  a page's own (an agent's proposal).
- **An error** is a notice, `.notice.status-bad`, that says first what it
  means for the reader ("Lapilli hit a problem in incidents: what these
  pages show may be out of date until it is put right."), with a link to
  Data sources where it is a source's read, and the raw text behind a
  `<details class="why">` "The error". A read of a history source says
  what to check and at what address (`faultLead`); every other error has
  the general sentence, but a failure that changes nothing the pages show
  (the weekly digest, a scheduled report or a notice not sent) says what
  didn't happen: "The weekly digest wasn't sent. What these pages show is
  not affected." (`unnumberedLead`). An error was shown raw, "incidents: the incidents
  file: yaml: line 1: …", to everyone.
- **A data source that is down, or quiet past its bound,** is said on
  every page, whatever the reader is looking at, since the firings after it
  are missing from everything a page shows, said by what the source brings
  and nothing more: "The hourly runs haven't read Prometheus since
  2026-11-03 10:00 (over 4h): backtests and firings after it are missing.",
  "Nothing has come in from Alertmanager since … (over 4h): firings after it
  are missing.", or, for a source that is down, "… has been down since …:
  …", with a link to Data sources (not on that page, which leads with its
  own "What is wrong"). Prometheus, as the runs read it, is read as far as
  the latest run reached, not as far back as it began. Two are
  named, the others counted. The sidebar's Data sources item carries a ✕
  drawn as the Tasks and Proposals counts are, read as "1 failing". It is
  the state the Administration summary's data sources card and the Data
  sources page judge by (`judgeSource`), read once for the frame
  (`Server.health`), kept until the ledger, the reads or the minute change.
  A page asked by a stranger (an error, signed out) has none of it.

### The sidebar

Overview, Rules and Incidents are always in view, under no heading, and
their breadcrumb has no group. The rest are behind one disclosure, More,
open when the page shown is in it; its summary counts what waits (tasks
open, proposals to approve) and carries the ✕ of a failing data source.
The menu a narrow screen opens has them all in view. They are in three
groups, each named, never a link:

| Group | Pages |
|---|---|
| Monitoring | Goals `/goals`, Alert history `/firings` |
| Improve | Tasks `/tasks`, Proposals `/proposals`, Outcomes `/outcomes`, Quiet windows `/windows`, Marked windows `/marked` |
| Administration | Summary `/manage`, Teams `/teams`, Roles `/roles`, Data sources `/sources`, Run history `/runs`, Scheduled reports `/reports`, Activity log `/activity`, Settings `/settings`, Cleanup `/orphans` |

Beside Rules the menu says how many are noisy ("1 noisy", amber), and beside
Incidents how many were missed ("1 missed", coral): the last whole week's, of
the team in effect, judged as the overview's status cards are, so the two
agree. There is no count at none, or where it isn't known. They are said in
words, and are no part of More's counts. They are worked out once for each
state of the ledger, week and team (`Server.menu`, bounded), not once a page.

The groups answer three questions: what is happening (Monitoring), what to
do about it (Improve: the tasks and proposals, how the changes did, and the
two kinds of window a reader marks to quiet or to explain firings) and how
Lapilli itself is run (Administration). There was a fourth, Reporting
(Reports, Outcomes, Goals), which split what a reader acts on from what
they only read: Goals is read as the state of the whole, so it is
Monitoring's; Outcomes is read to see what the changes did, so it is
beside the tasks and proposals that made them; the reports are something
Lapilli does on a schedule, so they are Administration's, as Scheduled
reports. The two window pages are next to each other. The activity log
was in no menu and filed under Run history; it is an item of its own.
The notifications the alert manager sent are no item: they are a page
under Alert history, Sent notifications (below).

Groups and pages are named by nouns, what they hold, as Argo CD's and
Grafana's sidebars are. They were verbs (See, Fix, Report, Manage) and
coined words (Firings, Runs, Orphans), which read as a list of commands.
Proposals keeps its name: everything on its page and beside it says
proposal (a rule's Proposals tab, its "Proposed" badge, "%d of %d
proposals"), and a page called otherwise read worse beside them than the
word itself. Outcomes keeps its English name, as "Impact" stood beside
the impact windows on the same page; in Korean it is 변경 효과, beside
변경 제안, not 개선 효과 under a group of its own called 개선. Alert
history is 알림 이력 in Korean, as practitioners say 알림 for an alert that
fired (the copy sweep of 2026-11-30; see "Times, and Korean"). A page is
called what the sidebar calls it: its `<h1>` and `<title>` start with that
name, and its breadcrumb is that name (`TestPageNamedAsInTheSidebar`), but
the overview, headed by what it shows; Outcomes before anything is judged
is "Outcomes: nothing judged yet". So is what names a page elsewhere:
a cloud alarm's link to Run history, the failed digest's "the Run history
page says why", the overview's Outcomes card and the Administration
summary's cards. What a page holds keeps its
own words: a proposal, a firing, a run, the Runs tile on Outcomes, a rule's
Firings and Proposals tabs. The URLs, the API and MCP are as they were.

| Group or page | English | 한국어 | 日本語 | Español |
|---|---|---|---|---|
| group | Monitoring | 모니터링 | モニタリング | Supervisión |
| group | Improve | 개선 | 改善 | Mejoras |
| group, `/manage` | Administration | 관리 | 管理 | Administración |
| `/manage` | Summary | 관리 요약 | 管理の概要 | Resumen de administración |
| `/firings` | Alert history | 알림 이력 | アラート履歴 | Historial de alertas |
| `/outcomes` | Outcomes | 변경 효과 | 変更の効果 | Resultados |
| `/windows` | Quiet windows | 메인터넌스 윈도우 | メンテナンスウィンドウ | Ventanas de mantenimiento |
| `/marked` | Marked windows | 이벤트 구간 | イベント期間 | Ventanas marcadas |
| `/sources` | Data sources | 데이터 소스 | データソース | Fuentes de datos |
| `/runs` | Run history | 실행 이력 | 実行履歴 | Historial de ejecuciones |
| `/reports` | Scheduled reports | 정기 리포트 | 定期レポート | Informes programados |
| `/activity` | Activity log | 활동 기록 | アクティビティログ | Registro de actividad |
| `/orphans` | Cleanup | 연결이 끊긴 기록 | 整理対象 | Limpieza |
| `/notifications` | Sent notifications | 발송 기록 | 送信済みの通知 | Notificaciones enviadas |

"Summary" is a word the rule's page uses too (its summary line, and its
first tab), where Korean reads 요약; the sidebar's is catalogued apart
(`rule field|Summary`, `rule tab|Rule summary`), so each is said as it should
be in its place. The rule's first tab is named "Rule summary", so that the
sidebar's Summary (Administration) and it are two names for two pages.

Roles is listed for admins, who alone may open it. A group's name isn't a
link: the summary, `/manage`, is the first of Administration's pages,
where the group's pages are shown with what is wrong in each (below). Tasks has the open
tasks beside it, and Proposals those waiting for an approval, each the
team's in effect (picked, or the reader's own), as their lists have them,
or all teams': two counts the ledger gives once each time it changes
(`Server.waiting`: the open tasks by team, the proposals waiting by
rule, counted by the database), not once a page.

A group's name and its pages are told apart (bundle 69): the name is a
small dim label, with a line above it but the first's; its pages are in
ink, a step in from it, on a guide line, as a nested menu draws them. The
labels were dim and the pages dim too, a size apart, with the same step:
in Korean and Japanese, which have no capitals to set a label apart, they
read as one list. The menu a narrow screen opens draws them alike.

On a screen 960 CSS px wide or more, the sidebar stays on the left as the
page scrolls. Narrower, or zoomed in, the header is one row: the mark, the
menu and a search link. The menu is a `<details>` whose summary names the
page the reader is on ("Menu · Rules"), cut with an ellipsis where it is
long; opened, it is a panel over the page, under the header, scrolled
inside itself, not a list that pushes the page down. It ends with the
language, each a link, and who is signed in with the sign-out button, as
two plain lists, and the account picker is left out there, as it would say
them twice. The search link goes to the search page, whose form is the
page's own; the search page's form is shown there and no other at this
width, under the title (a phone's first screen says where it is before
it asks for typing), and the menu's label there is "Menu · Search".
The word beside the mark is read out, not shown, under 600 px. The
breadcrumb is shown only on the page of an item (a rule's), where the
menu's summary can't say where the reader is; elsewhere it is the summary.
The header stays put as the page scrolls only when the window is 480 CSS
px tall or more: a phone on its side, or a page zoomed to 400% (320 by 256
px), would have a bar over most of the page (WCAG 1.4.10), so there
nothing is fixed. Where it stays, what takes the focus, and where a link
to a part of a page lands, stops below it (WCAG 2.4.11), and the skip link
is over it. A `<details>` can't be open on one screen and closed on
another without a script, so the sidebar is drawn twice, as the menu (`nav
aria-label="Menu"`) and as the sidebar (`nav aria-label="Pages"`), and the
stylesheet shows one; the other is `display: none`, out of the
accessibility tree. The page the reader is on has `aria-current="page"`;
the page an item is of (Rules, on a rule's page), `aria-current="true"`.
The skip link is first, as before.

### Narrow screens and touch

Three breakpoints, and no others. Narrow is 959.98 px and under: the
sidebar is the menu, above. Touch is narrow, or a pointer that is a finger
(`pointer: coarse`). Phone is 640 px and under.

In touch, a field is 16 px: Safari zooms the page in on one that is
smaller, and doesn't zoom out. A control is 44 px tall (`--control-h`): a
button, a picker, a field, the menu's links, a rule's tabs, a period's
links. A filter chip is 32 px, a label's chip 28, a box to check 20 px
square; WCAG 2.5.8 asks 24 px. A sort link moves to the next line whole,
not broken in a word.

A tile is one link: its whole face opens its list, and nothing else in it
is pressed.

A wide table stays a table at phone width. Drawing its rows as cards would
lose the table for VoiceOver in Safari (WebKit bug 257458), so the name
column is frozen and the numbers scroll under it: the rules list's and the
firings' rule, the heatmap's rule, the weeks' date. The notes under a rule's
row stay in view and are no wider than the box, and no wider than the
table was without them. The heatmap, and a rule's 84 days, start at their
latest end, as the reader came for the latest.

Where the bar has a team and a period (the rules list, the incidents), the
period is a `<details class="picker period">` on a phone, 640 px and under,
shown as the team's is: its summary the current period, its list the same
links taken on one press, opening from its right edge, and closing the
team's (`name="bar-ctx"`). Both stay on one row at 320 px in every language,
and the team's name keeps the room that is left. A period alone (a rule's
page) keeps its links at every width, and wider than 640 px the links stay.

The account is at the sidebar's foot, on every page (an error too), one
`<details>` picker, its list opening upwards, as wide as the sidebar,
scrolling when long. Its summary is a round
mark (1.5rem, the accent's wash) then a label. Signed in, the mark is the first
letter of their name, upper-cased, and the label their name, "Signed in as" read
out before it; with no one named (a server that names people, and a request
with none, says "anonymous": that is no one), the mark is a globe and the label
the language in use, "Language:" read out before it. Opened, it says their role
(signed in), then has one row, "Language": a nested `<details>` whose summary
shows the language in use at its right, "Browser's language (English)" while none
is chosen, then "›" (or "⌄" when open). It holds every language by its own name
(`lang`, `hreflang`; the one chosen has `aria-current="true"`) and, first,
"Browser's language", which forgets the choice (`/lang?to=auto` deletes the
`lang` cookie): it is the current one while no language is chosen. Under them, a
quiet note says it is kept in this browser (a cookie). The row is open when no
one is signed in (it is all the menu holds) and closed when someone is; then
comes Sign out, a `POST /auth/logout` form, for a session. A quiet "read-only"
stands above the picker when no one is named and the server is read-only. The footer keeps
the version and the time zone.

### The mark

The sidebar's name, and a narrow screen's header's, is the logo's
micro-mark, 24 CSS px, beside the word: the link's name is "Lapilli", the
image's `alt` empty, its size given so that nothing moves as it loads. The
browser's tab has the same mark at 16 and 32 px (`mark-16.png`,
`mark-32.png`; the header's, `mark-48.png`, is for a screen of two pixels a
pixel). Under 48 px the mark is the logo's simplified one, never the whole
symbol scaled down, and it is drawn as it is: never recoloured, turned or
stretched. Its ring is navy, so in dark mode it stands on a light round
plate (`--mark-plate`). The README and the site have the horizontal
lockup, light and dark. The two circles drawn for it until bundle 59
(`icon.svg`) are gone. The logo's coral and teal are the mark's: no
status, link or chart is drawn in them, and ○ and ● stay the data's.

### Error pages

An error page (403, 404, 414, 500, 503), and the page after signing out, are
shown to whoever asked, a stranger refused too. They are the frame alone:
no count beside Tasks or Proposals, no team or period on any link, no
reader's own team, and no status line or version (a failed run's error
can name a host inside), so that a stranger reads nothing of the ledger
or of the server from them, nor whether the team the URL names is there
(`bare`).

A thing that isn't there says what it was, not that "no such incident"
(the one `ledger.ErrNotFound` every kind shares): "No rule named X. It may
have been renamed or deleted." with links to search for it, the rules and
Cleanup; "No task 999." with a link to Tasks; likewise a proposal, a quiet
window, a marked window, a report and an incident (`absentOf`, from the
first part of the address). The page keeps its 404, is headed "Not found",
and its breadcrumb is the list the thing would be in, then "Not found":
Monitoring › Rules › Not found. An address no page is at is the same page,
its breadcrumb "Not found" alone, under no group, in the frame, with links
to the overview and the search (every unknown route
is served so: the mux's catch-all), where Go's own answer was a bare line
with no frame. The API keeps its JSON.

A refusal (403) of someone signed in says whose the thing is, who can, and
where they were (`refusal`): "Only an editor of search, or an admin, can
change this." (the team a rule, task or proposal in the request belongs to,
as `owners` works it out, a silent rule's too), "Ask an editor of search:
sam, pat." and "Ask an admin: boss.", the names five at most, and links
"Back to where you were" (the form's `back`, else the page the browser came
from, a path on this server) and, for an admin, Roles, then the overview.
The names are not said to a stranger, nor to anyone no one signed in.

The account menu says what the reader may, as the writes allow it: "editor
of search" for a team's editor, "viewer, approver" for an approver who edits
nothing (`roleLabel`); it said "viewer" of both.

### What a team's editor is told

A disabled action is computed by the check its write uses, never by the
reader's role alone. A team's editor sees, on a rule of their team's, Propose
a change, Add a task and Edit the note as links, as `POST /proposals`,
`/tasks` and `/notes` let them; on another team's, all three disabled with
one sentence, "Only search's editors". "This was real" writes an incident
down, which no team owns: `POST /firings/{id}/real` is an editor's, so a
team's editor is told "Editors of every team only", where it said "Editors
only" beside a Save that worked (`offOf`, `everyTeamOnly`). The reason for
Drop it on a proposal of theirs reads "Whoever proposed it, an approver, or
an editor of every team, only". A rule that never fired has its team all
the same, by its name, its labels or its note (`owners`).

Where a reader goes back to after signing in is kept to 2048 bytes
(`maxNext`), as the sign-in's cookie holds it and a browser drops a cookie
past 4096: past that, the page without its query.

### Breadcrumbs

Every page starts with `<nav aria-label="Breadcrumb"><ol>`: the group, the
page, and the item, the last with `aria-current="page"`: Monitoring ›
Rules › LatencyP99; Improve › Proposals › #12. The group is never a link;
the page is, with the page context. A proposal's item is its `#id` alone,
the page's title its whole heading (`crumbed`). The Sent notifications page
is an item of Alert history: Monitoring › Alert history › Sent
notifications, with Alert history marked in the sidebar as the page it is of.

### The bar

The sidebar has the search (below) on every page but the search page, which
has it in the page. Under it, the pages that
show one team's or a period have the bar, its own row, which is the page's
scope and nothing else, the choices of them as links: the team (all teams,
or one) on the overview, the rules, the incidents, the tasks and the proposals; the period
(1, 4 or 12 weeks) on the rules, the incidents and a rule's page. The
overview has no period: its tiles are last week beside the week before, by
design. Each choice is the page for it, with the page's other parameters
as they were, and the group of them is named for what it chooses: "Team",
"Period", or "Team and period". A choice of one keeps the other only as
the reader asked for it: a team picked keeps the weeks asked for, or none,
so that the page's own period stands; a period picked keeps the team asked
for, or none, so that the reader's own stands. A rule's page is twelve
weeks unless asked, as it has always been, and its periods are the rule's
own page with the tab it shows, and nothing else it was asked. On a page that shows a period of its own other than a
rule's page's twelve weeks (the rules, the incidents: four unless asked),
the bar's search has its weeks, so that a rule it opens is over them.

The bar is a toolbar on the page itself, not a card round controls with
edges of their own (bundle 59): each choice's name before it, dim; the
search box's name, in the sidebar, read out alone (`.vh`), as its
placeholder and its button say what it is.

The team is picked on every page that shows one team's: since the design
review, the alert history (the firings of the rules the team owns, and, with
no day asked, its last day with firings), the quiet windows and the reports
(the team's own), the search (the rules and incidents it owns, and itself)
and the activity log (the team's changes) honour the bar's team, as the lists
do, where the bar offered no team on them while the sidebar's counts were the
team's, which showed every team's data under a team's name. Outcomes shows
every team's together, which its tiles and charts aren't split by: its bar
says so in text where the picker would be, "All teams (this page isn't per
team)", so that its team isn't read as one that was dropped (`barView.TeamAll`,
`allTeamsPages`). On a phone the search page's team picker and its search share
a row, and a deep page's bar sits closer under its breadcrumb, so that the
title stays within the first 160 CSS px (`fold-390`).

A pick is taken at once (bundle 69). The team and period were selects in
a GET form with a Show button, a second press after the pick, which read
as the pick not taken. The pages have no script (their
`Content-Security-Policy` allows none), and a select that sent itself as
it changed would take each arrow key through it as a choice (WCAG 3.2.2),
so the choices are links: the team's in a `<details>` that opens under
its name ("Team payments ▾"), over the page, as wide as its longest name
and the screen allow, scrolled past 60% of its height, the one in effect
`aria-current`; the period's side by side, 1, 4 and 12 weeks, the one in
effect `aria-current`. A link is taken by a press, and the page it opens
is the page for that choice. The search keeps its button: it takes typing.
The page's other parameters are written into each choice, so past 1 KiB
encoded (`barKeepBudget`) a choice carries the team, the weeks and, on a
rule's page, its tab alone: a query of junk isn't written out again for
every team (`TestBarKeepsALongQueryOnce`).

### One action first, and the shared parts

How a page speaks to a keyboard and a screen reader (the deep accessibility
audit): a table's rows are named by a `th scope="row" class="id"` (a rule, an
incident, a task, a team, a window, a report, a name in Cleanup), a table
with no heading above it has a visually hidden `caption` (one a heading names, right above it, takes `aria-labelledby` to the heading instead of repeating it), and a column of
actions has a visually hidden header ("Actions"). A repeated button says what
it is for in text a screen reader reads (`vh`): "This was real", "Save",
"Edit", "Move" and "Delete it" end with the row's name. A scroll box is
`tabindex="0" role="region"` only where it scrolls and holds nothing a
keyboard reaches by itself; one with links or buttons in it is reached
through them. A verdict is its sign (hidden from a screen reader) and its
words ("caught something", "caught nothing"), and a sparkline's label says
the same in words. A page's title says the tab and the state it is in
("Versions · Name", "Task #4 saved. · Tasks", "Error: ... · Tasks"), and a
notice a write came back with (`#notice`, `tabindex="-1"`, `autofocus`) is
the focus on load, with no script (except a write that came back to a firing's row, whose address ends in a fragment: a browser skips `autofocus` there, so that row says it itself and is washed by `tr:target`). A primary action that is off keeps its
place in the Tab order (`aria-disabled`, with why beside it): the main
action, Approve and a rule's "Propose a change" (`aria` in the `off` template); the rest of the quiet ones stay `disabled`. A required
field says "(required)" in its label; a form with several mistakes lists all of
them at once. A diff's lines are marked inserted or deleted (`ins`, `del`),
their numbers are drawn without a name, and the page's text follows the
browser's default size (`font: 100%`). The overview's heatmap draws the week's number in each cell that has one, in a
colour 4.5:1 on its shade, with an edge 3:1 on the page; in forced colours the
shades, the legend's keys, the current page, the selected segment and the
current tab are kept or drawn in system colours.

A page, or a section of one, leads with one action, and it alone is a
filled button; every other button is quiet (`button.quiet-button`,
`a.button.quiet`), a filter's Apply and a list's per-row actions too.

Deleting, taking a role away and dropping a proposal are apart, in a
`section.danger-zone` at the end of the item's page: a `details.confirm`
says what goes with it ("4 tasks, 2 of them open, are deleted with it"), a
box is ticked, which the server checks as well, and the button is
`button.danger`. Dropping a proposal asks why, as closing one does.

Numbers with their names are a `dl.stat-grid`, not a sentence: the unit
is in the name ("Pages while asleep"), and what qualifies a number is a
`<small>` under it ("since 2026-10-13"). An item's properties under its
title (a task's status, assignee, team, due date) are a `dl.props`, each
with its name. A list with nothing in it is the `empty` template: what it
would hold, and what to do.

A form sent with a mistake comes back with what was typed, the mistake
said at its field (`aria-invalid`, `aria-describedby`); a write that
worked lands with a `.notice.status-ok` that says what was saved. An
example of what a field takes is hint text under it, never a placeholder
in an empty field (a test fails on a `placeholder=` in the templates but a
search box's).

How it is done (`flowweb.go`, `templates/flow.html`). A form's handler
answers a mistake with `formFail`: the page the form was on is worked out
again as a GET, with the posted values and the mistakes in the request's
context (`formBack`), and written with status 400. The form's fields read
`.Back.Val` (what was typed, else what is kept), `.Back.Attr` (the field's
`aria-invalid` and `aria-describedby`, naming its hint and its mistake) and
`.Back.Note` (the hint and the mistake under it, `fnote`, each on a line
of its own); a mistake is a sentence, a capital and a full stop, as the
ledger's lower-case clause is made one (`sentence`); a notice at the
top of the form lists each field's mistake with a link to it, and one at the
top of the page says the first, with a link to the form, for a form far
down. A mistake is at the field the handler names, or the one a rule on the
ledger's refusal names (`fieldRule`); one that isn't the reader's to put
right (a refusal, a missing page) is answered as before. A write that
worked redirects with `?saved=WORD` or `WORD:N`, which the page says once
(`savedTexts`; a word that isn't one says nothing). A delete's box is
`ack=1`: without it the server answers 400 with the page, at its danger
zone, and deletes nothing. The box says what its action does ("I want to
delete this task and its comments", "I want to drop this proposal"), not
one line for all; an incident written in the UI is deleted from its own
page's danger zone like the rest.

Where a page has more than one form, the buttons are: the page's one
filled action; a section's own submit filled in its section; the rest quiet.
The header's "Add a ..." link is quiet, as it only goes to the form, whose
submit is the filled one.

An item with a page of its own (a task, a quiet window, a marked window, a
report) has a quiet "Edit" in its header, which opens its form on that page
(`?edit=1#edit`) in place of what reads at its top; a list's "Edit" goes
there. A team has no page: `/teams?edit=ID#edit` shows its form at the top.
A disabled "Edit" is the same quiet button, dashed, everywhere. An example
is a hint ("For example: ..."), never a placeholder.

### A page's main action

A page whose purpose includes adding something has it in its header, beside
the title, as a link to the form on the page, `#add` alone, which loads
nothing again: Incidents "Write one down", Tasks "Add a task", Quiet
windows "Add a quiet window", Teams "Add a team", Reports "Add a report".
Incidents' form is not on the page unless it was asked for with `add=1`
(or came back with mistakes): then it is a section, "Write one down", with a
Cancel link to the page without `add`. Its action is a link to `?add=1#add`, keeping
the page's other parameters (the bar's period links leave `add` out). A
reader who may not use it sees the button disabled, never hidden, with why
beside it, tied with `aria-describedby`:

| Why | Said |
|---|---|
| `--read-only` | Read-only: lapilli serve was started with --read-only |
| no roles, listening beyond loopback | Read-only: no one is given a role here |
| roles, and no one signed in | Read-only: no one is signed in |
| signed in, the role isn't enough | Editors only; Admins only (teams) |
| a team's editor, on another team's rule | Only search's editors (the owning team in `<bdi>`) |
| no destination for a report | Nowhere to send a report yet |
| an editor, and no team for a report | No team yet: an editor makes a team's report |

A team's editor may add their team's tasks, quiet windows and reports, and
no incident: the incidents' action is disabled for them, "Editors only".

The forms elsewhere on a page do the same (phase 4): where one is for those
who may change something, everyone else sees one button, disabled, naming
what it does, with why beside it, in place of the whole form (`off`, with
`offOf` for a role and `offTeam` for what is a team's, "Only search's
editors"; where several share a reason, the first says it and the rest are
the button alone, tied to it, `again`; a row's drawn quietly, `quiet`): a
quiet window's and a task's change, a team's (`?edit=`), the
settings' save, the switch that pauses changes (Admins only), a report's
change, an incident's (its change, whether it was real, a task about it),
a rule's (what to do first, its note, a fix to what it says, proposing a
change, a task about it) and a proposal's (below). Comments are as before.
The server checks every write as it did: a disabled button is never the
only check. Phase 5's are drawn so too, the overview's "Make it a task",
the firings' "These were real" and "This was real" and the rules list's
bar, and a rule's header, whose buttons disabled for one reason share it,
said after the last of them; `TestDisabledOneWay` holds every disabled
button on every page to it. A quiet button disabled looks as any disabled
one (`TestDisabledLooksDisabled`): until 0.40.1 its own look came after
the disabled one and drew it as one that could be pressed.

A form no one may send for now, not for who the reader is, is drawn
whole instead: a rule with a proposal not finished with takes no other
(`ledger.ErrProposed`), so to an editor its first step's "Propose it", the
Proposals tab's forms (a new "for", a threshold, what it says, retiring it)
and a fix to what it says are each drawn as they are, their fields and
buttons disabled, the buttons tied (`again`) to why, said once above them
in the words the ledger refuses with ("this rule has a proposal not yet
finished with: one at a time"), with a link to the one that waits; the
first step's single button says it beside itself. A viewer is told, as
before, that editors alone propose (`offOf`), with the same link. Once the
proposal is finished with, the forms are back (`TestFirstProposeWhileOneWaits`,
`TestProposeFormsWhileOneWaits`). A disabled field looks as a disabled
button does, dim words on the panel and a dashed edge, not as one to fill
(`TestDisabledFieldsLookIt`, and in a browser `disabled-look` in
`test/a11y/axe.mjs`). Since bundle 62 whoever may do none of a list's
things, for one reason, is told it once, not shown each disabled: the
rules list says it in a line in place of its bar ("Acting on several rules
at once — Editors only"), with no column of boxes to pick a rule by, and
What to look at in a line under its list ("Make it a task — Read-only: no
one is signed in"). A team's editor, who may do some of them, still sees
the rest disabled, each with why, so that it shows which. A checkbox stands before its words, on their first line's
baseline, in any form (`TestCheckboxOnItsLine`, `checkbox-line`).

### Empty states

One partial, `empty`, in three kinds, as Grafana has them:

- `first`: nothing judged yet; the first run is replaying the weeks before
  it. The overview and the rules. When the latest run failed, or replayed
  none of its rules, the overview says so above it, in bad ("Last run
  2026-11-27 16:31 couldn't replay its one rule: …", with the link to Run
  history), not only that the first run replays.
- `notfound`: what was asked for matches nothing. It says so, and gives the
  ways out: clear the filters; with a team picked, the same filters in all
  teams. The rules, and the search.
- `done`: nothing left to do. The overview's "What to look at": "Nothing to
  look at now.", the one that says all is well too, ok with its sign
  (`allClear`); the others ("No proposals yet.") in no colour.

### One filter pattern for every list

The rules, incidents, proposals, tasks, the alert history and the activity
log are filtered one way, under the title:

1. A row of the filters in effect, each a chip that takes it away
   ("Remove filter: Severity: critical"), how many are shown ("21 of 32
   rules"; "21 that fired, of 32 rules" where the rules that didn't fire are
   left out, as they are with no performance picked, and said in the fold
   at the end), and "Clear all", which is there only when a chip is
   (`filterrow`, `filters.html`). A list's order other than its default is
   a chip too, "Sorted by: Precision", so there is a way back to it. On the
   rules list a state picked by its link (2) is said by the link alone
   ([lists.md](lists.md), "Nothing twice over the list").
2. The few values a list is read by at once as links like the bar's
   segments (`ul.seg`, `instantfacets`): each the list picked by that
   value alone, with the other filters kept, "all" first, the one in force
   marked `aria-current`, counted where the count is known. On a phone, 640
   px and under, they are one row that scrolls sideways, not wrapped rows
   (the links are still reached by Tab; a shadow at the edge that has more
   says so). Rules:
   performance. Incidents: where they came from, the signal, how they were
   caught. Proposals: state, with "open" for the default three. Tasks:
   status. Alert history: those that caught nothing, the response.
3. Everything else, free text, labels, dates, many boxes, in one
   `<details>` "More filters" with one Apply, a quiet button
   (`pickmore`): the rules' search box and the facets that aren't links,
   with the marked windows as a facet of their own (a select, `window=during:sale`,
   which the page turns into `during=` or `outside=`); proposals' kind, way
   and maker; the alert history's day and rule; the activity log's who,
   kind and dates. What the links above pick is carried by the form as
   hidden fields.

The team is only ever the bar's: the activity log has no Team select of its
own, and its form carries `team=` as hidden context. A list's intro is one
line that says what to do; what it means is behind "How it works".

On the rules list the row of chips is right under the title, before the
notices and the badges' legend; when nothing matches, the empty state comes
before the notices; the two notices that say no incident was written down
are one.

## The page context

The team and the period are read from the URL once a request (`pageCtx`),
and every link from one page to another carries them, through pages that
don't use them, so they hold however the reader goes.

- `team=NAME` is that team's; `team=` with nothing after it is all teams,
  picked. A team no one has is all teams, as before.
- `weeks=1|4|12`; anything else is the page's own default (4).
- Links are made with the page's `Link`: `{{$.Link "/incidents"}}` (and
  `$.Rule NAME`, `$.Incident ID`) is the path with `team=` and `weeks=` as
  the URL had them, unless the path sets them; pairs after it set others,
  an empty value taking one out, but `team`, where it is all teams. Only
  pages are linked so: not `/static/`, `/auth/`, `/api/`, `/settings.yaml`
  or a form's POST target. A link to a rule's page from a page that shows
  a period of its own (`$.Rule`, `$.RuleAt NAME "#frag"`) has that page's
  weeks even when the URL hasn't them (`pageCtx.ofPage`): the rules list
  is four weeks unless asked and a rule's page twelve, so a row's numbers
  and the page it opens are over the same weeks. So do the overview's
  items that speak of four weeks. A form going to another page (the search), or
  a GET form of a page's own (the firings', settings' "Try them"), has
  them as hidden fields. The form that adds or changes a task is sent to
  `/tasks` with them in its URL, and the task's page it goes to after
  keeps them.
- A team picked keeps the quiet windows and reports that are for everyone
  (no team), labelled "All teams" in the list, beside the team's own.
- A rule's one-line bar on the tabs other than Summary counts notifications
  as the Summary's tile does: "kept only since DATE" with a dash when the
  record covers under half the weeks, "since DATE" beside the count when it
  starts after the weeks do.
- A link that adds a task about a rule names the rule's own team
  (`team=` when no team owns it), whatever the page's: the tasks page
  picks the team in its URL for the form, and the task is its owner's.
  One about an incident, which no team owns, `team=`.

### Periods, and what is not known

A period of `weeks=1|4|12` is calendar weeks, Monday to Monday, and the last
of them is the week in progress: 4 weeks is three whole weeks and this week
so far, 12 weeks eleven whole weeks and this week so far, and 1 week is this
week so far alone (on a Tuesday noon, 36 hours). The period's first link says
"This week", not "1 week", so that no one reads it as seven days. This is
the one definition everywhere, in the rules list, the incidents page, a
rule's page, the API's `weeks` and MCP's `rules` (whose `period` says the
`from` day and the `whole_weeks`). Each of those pages says it under its
title, with the day it starts ("3 whole weeks and this week so far, from
2026-10-12."), by one helper (`spanText`). The overview's focus week, the last
whole week, is another thing and is named as it was.

A page drilled to one week (`week=` on the rules list and the incidents
page) shows that week as the bar's selected period ("Week of 2026-10-26 ✕",
a link that leaves it); the period's links drop `week=`, as a choice of
period leaves it. A `week=` that is not one of the twelve whole weeks kept
(or is the week in progress) shows the period instead, and says so in a
notice.

Time the ledger knows nothing of is drawn as not known, never as a day with
no firing: Alert history's hours before the ledger began to hold firings
(dashed, as hours not yet come), a day wholly before it or wholly to come
(a notice; no link to a day past today), and a rule's strip days before the
ledger held that rule's firings. An hour or a day with firings in it is never
marked so, whatever it is before (a source copies firings from before a
replay began).

Alert history counts a day as the overview counts a week: "179 firings, 3 more
excused", the firings a quiet window excused beside, not among them.

A share is said by one helper (`shareText`): under half a percent, but not
none, is "<1%"; from 99.5% to, but not, all is ">99%"; under a bar it is
compared to (the noisy line) it is rounded down only where rounding as usual
would reach the line, so that 19.57% reads 19% beside "Under 20%", and 1.65% reads 2%; otherwise it is rounded. A count alone in
a cell or a tile is grouped in thousands in the language's own way (`numText`:
1,738; 1.738 in Spanish). The noisy bar is said where its badge is explained:
a number of firings in the period, under a share caught, whatever the period's
length.

The time to catch is said as a time before or after the incident began ("8m
before", "8m after"), and its change as later or earlier. The API's
`median_lead_seconds` is the lead: positive before the incident began.

A team's pages leave out the missed incidents no team owns; the overview and
the incidents page say how many there are, with a link to the teams. A team
that owns no rule yet says so on its overview and its rules list.

### The reader's own team

With no `team=` in the URL, a reader who edits one team, and only one,
sees that team's (`Server.myTeam`): granted a team's editor's role, and no
editor of every team, nor an admin. Everyone else sees all teams: an editor
or admin, an editor of two teams or more, a viewer, whoever isn't signed in.
The bar says the team is theirs ("payments (your team)"). Links don't carry
a team taken so, and the next page takes it again; picking all teams sends
`team=`, so a reader whose own team is taken can still see every team's.
Only the pages take it: `/api/v1/rules`, the other API and MCP take a team
only when asked.

## Search

The bar's search is `GET /search?q=`. It finds rules by name, incidents by
id or title, and teams by name, each part of `q` (words, or a phrase in
quotes) in the name, in any case: fifty of each kind at most, the closest
first (the same, then starting so, then anywhere), with how many were
found. The incidents are those of the twelve weeks kept, and any whose id
is `q`; the rules, those that fired in them and those in effect.

- One found, of every kind together, is opened (303) with the page context:
  a rule's page, an incident's, or a team's overview; but a rule or an
  incident named `.` or `..`, whose path a redirect would clean into
  another page's, is listed.
- Each word is looked for once (twenty at most, as everywhere), in names
  each lowered once. A search with no word, such as a lone quote, is none:
  the help, and nothing found.
- More rules than fifty found give a link to all of them on the rules
  page: the words as words there, quoted where one has a colon, and
  `team=`, so that the reader's own team isn't taken, and the page shows
  as many as were counted.
- A filter for the rules in `q` (`team:`, `severity:`, `is:`, `status:`,
  `has:`, `label:`, `group:`) makes it a search of the rules: 303 to the
  rules page, in its canonical form (below).
- None found says so, with links to all rules and all incidents. The
  search is over every team's unless `team=` is in the URL: a one-team
  editor's own team is no filter on it. With a team picked it says
  "Nothing found in payments." and links "Search all teams".

Every redirect is to a fixed path here (`/rules`, `/rules/NAME`,
`/incidents/ID`, `/`), its values escaped with `url.PathEscape` and
`url.Values`; nothing typed reaches a Location's host or path unescaped.

## The rules list

### Badges

Each rule has a badge on each of three axes, and what is under way:

| Axis | Badges |
|---|---|
| How it did, over the weeks shown (one of) | `● Noisy` ("Noisy, 3 wk" when it has been noisy weeks running), `? No record` (none of its firings judged, or as many unjudged as a noisy rule fires: no incident written down, or found by `--impact`, in the week or the two before it, each week judged by its own; the overview's panel lists only those firing as often as a noisy rule); `? Judged by nothing` in its place for a rule its entry judges by nothing, `judged: false`, [judging.md](judging.md), item 3; "Not judged" until bundle 66), `○ OK` (judged, and not noisy), `– Silent` (no firing in the weeks shown), `⧉ Spare` (another rule caught every incident it caught, as soon) |
| Its backtest, only when it can't be taken for granted | `≠ Differs` (its replay differed from what really fired over the last week checked), `◌ Not replayed`, `⇣ Recorded only` (copied in from where it fired; its condition unknown) |
| What people mean to do (its note's status) | `✓ keep`, `± tune`, `⊘ retire` |
| Under way | `✎ Proposed` (a change waits for approval), `⚠ n to check` (what its page lists to check, below) |

Noisy wins over Spare: a rule that is both is noisy first. A week with no
record is counted, not judged (docs/design/serve.md): over several weeks,
the list judges each by its own, and says once how many of those shown had
none; with none of them judged, that no precision is known and no rule is
called noisy, links to the incidents to write them down, and shows each
rule's precision as `–`. With a team picked, by the incidents the team
owns. The overview's precision and noisy rules are `–` for such a week,
where the noise is leaves its black stones out and says so, and "What to
look at" says it first, after the rules the last digest found firing with
no record (below). Differs is
looked up for a rule that didn't fire in the weeks shown too: one replayed
to nothing while it really fired is the case it is most for. A badge with a
reason (Not replayed, Recorded only) has it in its `title`; the rule's page
says it in words, a rule that never fired too. The badge partial, `badges`,
is shared with the rule's page. On the rules list one badge a row is loud:
how it did; in the list's own order a row is in the group of its state, and
the group's heading says it, in place of the badge (but "Judged by
nothing", which the heading doesn't say; [lists.md](lists.md)). The badges of the other axes (backtest trust, disposition, under
way, expectation) carry `q` and are drawn quieter there: smaller, no fill,
the status colour on the text and the edge (`.rules-main .badge.q`, the
tokens `TestContrast` holds), with the same signs, words, links and
`title`s; the legend draws them so too. The rule's page keeps them as they
were: there they are a header's, not a row's among thirty. Proposed and "to check" link to the rule's
proposals tab and to its list of what to check (`#checks`), in the period
the list shows. "n to check" counts the conditions its page lists, one
function working them out for both (`condsOf`): the list reads the
alarms' ties and the stale proposals once for every row. The Progress
facet's "Problems to check" (`has=facts`) still picks the rules with
problems of fact in what they say, and the legend says the badge counts
those with the rest. The suggestion (a
longer `for` that would quiet it) stays as one quiet line under the badges:
it is what to do.

Near the filters, "What the badges mean", a `<details>`, lists each badge,
its sign and its name as the facet names it, with a line on what it means,
facet by facet (`legendOf`, from the facets and `badgeMeans`).

A rule's team and severity are said under its name, not in columns of their
own: said twice, they made the table with every column wider than a laptop's
screen. The severity is the rule's own `severity` label as the rules in
effect have it, the ledger's where it has one (`row` sets it from the same
value the facet uses, as its page's header does); a rule with none says
none, and the facet stays.

### Filters

The facets are the one pattern above: Performance is a row of links over
the table, and the search box, the other facets (a checkbox for each value)
and the marked windows are one GET form in a `<details>` "More filters", the
context as hidden fields (team, weeks, order, and what the links pick), and
one quiet Apply. The panel beside the table from 1600 px, and the form that
was drawn twice, are gone: the table has the page's width at every size
(below, "The table fits a laptop's screen").

| Facet | Parameter | Values |
|---|---|---|
| Performance | `perf` | `noisy`, `unrecorded`, `ok`, `silent`, `spare` |
| Severity | `severity` | each the rules have; `none` for a rule without one. A value the same as one of theirs but for its case is theirs |
| Trust | `trust` | `differs`, `unreplayed`, `recorded` |
| Disposition | `status` | `keep`, `tune`, `retire`, `none` |
| Progress | `has` | `proposal`, `facts` |

Values of a facet are ORed, facets ANDed, and the search box and the team
always apply. Each value has a count: how many rules the list would show
with that value picked alone in its facet, and what the other facets pick
(`TestFacetCounts` checks it, on filters picked at random). A value with
none is shown, dimmed, and can still be picked.

A rule that didn't fire in the weeks shown is listed below the table, as
before, unless Performance picks Silent: then it is a row, its numbers
nought, so what Silent counts is what it shows. Those listed below are the
rules in effect that never fired in the twelve weeks kept, and those that
fired in them but not in the weeks shown, which the list before left out.
The filter row says how many rules are shown, of how many there are for the
team and the weeks: "14 of 63 rules".

Every filter in effect but a state its link says has a chip, a link to the same page without it,
named "Remove filter: Severity: critical": each value, the words, each
`label:` and `group:`, and the team, whose chip gives `team=`, all teams.
"Clear all" keeps the team and the weeks, and takes the order away. The
default order is the noisiest first; the other orders are the column
headers' (below). Each order's link is the same page in it, every filter
kept. A chip's
link, and an order's, are made from what the page read of its URL
(`rulesAsk`), with one thing changed, never from the URL itself: what the
page doesn't take, or left out, isn't in them. With no rule shown and
some listed below that didn't fire, the page says none of them fired, not
that none matches.

### A rule's labels

Each row has the labels `label:` picks the rule by as chips, under its name
and badges: the labels it fires with, its group's included, as the rules in
effect have them, or, of a rule recorded elsewhere, those all its alerts
have (`ruleMeta`), as the filter matches them; but its severity, which has
its column and its facet. Five a row, by name, the rest behind "+N", a
`<details>`. Each is `name=value` in `<bdi>`, a link to the list as it was
asked with `label:NAME=VALUE` in the search too, made from what the page
read of its URL (`rulesAsk`), as a filter chip's is: canonical, so no
redirect, and carrying no result of a bulk write. One in the search already
is drawn solid, and isn't a link; nor is one the search couldn't take,
the box reading what the link writes back as another filter, or none (a
value with a double quote, or with spaces after it, which the box takes
off; a name with "=", which it cuts the value at), or a search with its
twenty words, past 500 characters, or a page past 8192 bytes.
`TestRuleLabelChips` follows each link and holds what it shows to the rows
that had the chip, the value in any case, as the filter matches. At two
thousand rules of six labels each (`TestManyAtOnceScale`), the list worked
out afresh is 6.4 MB and 260 ms, 1.2 MB and 30 ms more than without them.

### The table fits a laptop's screen

On a real deployment (62 rules, Korean, long rule names and label values,
Chromium at 1440×900) the table was wider than its box, its last three
columns reachable only by scrolling it sideways. Measured by column, what
grew was a number's notes kept on one line (re-fired 257 px, during deploys
199, nothing 336 on the demo ledger), a name or a label value in one word
(599), a team's name (111) and the headers, and the facets beside the table
from 1200 px left it 758 px of a 1280 px screen and 850 of 1440. Now names
and label values wrap anywhere, a team's name between its words and after
its hyphens, a number's notes under it, a little smaller, a header between
its words, a little smaller (Korean's at its spaces, `keep-all`, not
between its syllables); the rule's column's floor is 10rem, not 16; the
cells are a little tighter; and the facets are beside the table from 1600
px, and, above it, side by side as they fit, so that a filter in effect,
which opens them, doesn't push the table a screen down. The table has 1008
px at 1280 and 1100 at 1440, and fits in each language with rules named as
long as a real set's and with the demo ledger's; at 320 px and at 200% zoom
it scrolls in its box. `TestA11yServe` has such rules (`longNamed`), and `test/a11y/axe.mjs`
checks the table is no wider than its box at 1280, 1440, 1600 and 1920 px,
in each language: against the stylesheet before, it found 96 (Spanish at
1280, 1096 px too wide).

On the same deployment at 1070 px, a number's notes under it, in a column
as narrow as its numbers and wrapped at each word, made a row up to
fifteen lines tall. Since bundle 59 a cell holds its number alone, and
what the numbers come with is a line under the row, each note saying what it is of, after the rule's name read out alone, so
that a screen reader knows whose they are ("re-fired: 20% of firings, 3 of 3 whole weeks", "caught nothing:
41 asleep, 35 off hours", "during deploys: precision 2% without them"),
after the for suggested, which was in the rule's cell. The line spans the
row from the rule's column, wraps between its notes, and is the row's: it
has no edge above it, and is shaded with it. The firings not judged, a note
under ● Nothing before, have a column of their own, "? Not judged", when
any of those shown have some, so that a 0 under ● isn't read as a rule
none of whose firings caught nothing. The firings asleep and off hours
of those that caught nothing count the ones not judged too, so a row
with some not judged says "caught nothing or not judged: 1 asleep, 0 off
hours". The sum's notes are a line under it alike, in the line's weight,
with no edge between them and the sum. The line is as wide as the row
and no wider (`width: 0; min-width: 100%`): on the deployment, a long
line widened the columns it spans, the numbers' among them, and left the
rule's at its floor (the demo at 1280 px: 323 px, 396 with the line out
of the sizing). A label chip breaks after its "=" (`<wbr>`), not inside a
word ("category=availabilit / y").

Narrower than 1200 CSS px the 12 weeks' column is narrower and the
precision has no gauge; a phone hides the 12 weeks, precision and next
step, and shows copies of them in the rule's cell, the table still a table
([lists.md](lists.md)).

### The columns, and those that sort

The list has the pick, Rule, 12 weeks, Fired, Precision and What to do
next. "More columns" (`cols=all`, kept by every link) adds ○ Caught, ●
Nothing, not judged, episodes, actionable, re-fired, during deploys
and incidents, and leaves out the precision's gauge; it fits a laptop's
screen, and scrolls sideways in its panel on a narrower one. A rule's team
and severity are under its name, and its label chips and notes are behind a
`<details>` in the rule's cell. The sums are a line under the list.

The headers of the columns are links that sort
(`sort=name|fired|precision|caught|nothing|episodes|refired|deploys|incidents|actionable`),
drawn as links before they are touched: a dotted underline and ↕, which the
arrow of the order in force replaces. With no order chosen the list is by
state, the noisiest first in each, grouped before it is cut into pages, and
no column has the arrow; an order makes one panel of it, and an order by a
column the list hides shows every column. Each starts where its numbers
matter most (the most first; the least precise, the least actionable and A
to Z first); the one in force has `aria-sort`, and its link reverses it
(`sort=-fired`). A rule with no number for the order (no judged firing, for
precision) is last either way. The filters, the team and the period stay in
every link, and the old orders keep their URLs. Each rule's 12-week bars
are on its own scale, the most of 10 firings and its busiest week, which How
it works says: the Fired column is what compares rules.

### The search box

Words are parts of a rule's name, in any case, each one in it; a phrase in
quotes is one, and is how to search for a name with a colon (`"job:rate5m"`).
Filters are written `key:value`, and `key:"a value"` when the value has
spaces (`label:"a=b c"`, `team:"a b"`):

| Filter | Is |
|---|---|
| `team:NAME` | the team |
| `severity:VALUE` | the severity facet |
| `is:noisy`, `is:unrecorded`, `is:ok`, `is:silent`, `is:spare` | Performance |
| `noisy:episodes` | Performance: noisy by its episodes ([judging.md](judging.md), item 2), `perf=noisy-episodes` |
| `is:differs`, `is:unreplayed`, `is:recorded` | Trust |
| `is:proposed`, `is:facts` | Progress |
| `status:keep\|tune\|retire\|none` | Disposition |
| `has:proposal\|facts` | Progress |
| `label:KEY=VALUE` | the label, as the rule fires with it (its group's included) |
| `group:NAME` | the rule's group |

**Canonical URLs.** A search with a filter a facet has, or `team:`, is sent
(303) to the URL with it as a parameter, and `q` keeps the words, `label:`
and `group:` (`/rules?q=is:noisy+err` → `/rules?perf=noisy&q=err`), so the
checkboxes always show what is in effect and unchecking one works. The
filters are moved from the whole search, and the twenty words are counted
in what stays in the box. A key the box doesn't take, a value its key
doesn't, or a team no one has stays in `q`, is left out of the filtering,
and is named in a message that lists the keys and values the box takes;
never an error page.

## A rule's page

`/rules/NAME`, in seven tabs. The first, the summary, leads with one card
(one-scale.md, "A rule"): the last whole week drawn as the overview's sheet
draws it, the change suggested or what there is to do, and the action; its
other actions are one closed line under it, "Other actions". Then its
figures, a line each of name, number and what it is of, beside the
incidents it caught from 1200 px; the 84 days; the condition; what it says;
and the rest. What every tab has at its top:

### The header

- The breadcrumb, Monitoring › Rules › NAME; the name, in `<bdi>`, as the `h1`,
  and the badges as the list has them, but "to check", which the header
  says in full.
- A line of what is known of it, each only when known: its team, its
  severity (the ledger's, or its labels'), its `for` as the rules in
  effect have it, its group, and its runbook: the one a person gave its
  note in Lapilli, or, without one, the one the rule names, said so,
  "Runbook, from the rule", with the host it goes to beside it.
- Three actions: "Propose a change" (the proposals tab's forms), "Add a
  task" (the tasks page's form, about it, for the team that owns it, `team=`
  for none), "Edit the note" (the summary's form, opened by `edit=note`;
  any other `edit=` is nothing). To a reader who may not, each is shown
  disabled, `aria-describedby` the reason; those disabled for one reason
  share the sentence that says it. Proposing is for editors; a team's
  editor adds the tasks and edits the notes of their team's rules, and is
  told whose editors may for another team's ("Only search's editors").
- "⚠ n to check", as Argo CD has an application's conditions: a
  `<details id="checks">` listing, each with a link to where it is
  explained, the problems of fact in what it says (to What it says), its
  replay differing from what really fired over the last week (to the
  firings tab's replay check), why it isn't replayed, or is in part (to
  its versions), that its record is copied in, a cloud's alarm's history
  or from elsewhere (to its latest firings), that an alarm has none (to
  Run history), and proposals made against a version of it no longer in effect
  (to its proposals). With none, there is no `<details>`. The rules
  list's badge counts the same (`condsOf`).

### The panel

Five numbers over the page's period, each a line: precision (and how many
of how many caught something), firings (and of them those that caught
nothing, and how many more a quiet window excused), incidents caught (and
those it nearly caught: the weeks' near misses, an incident once, as the
latest week that names it says), human cost (the notifications sent, and
of them those while people slept and off hours; in Korean 발송 부담), and
the backtest (the share of its firings alike in its replay and in what
really fired, of how many). Each label is a `<details>` "?" with a
sentence that says what it is. A number with nothing to say is "–":
precision without a firing, notifications not kept, a backtest not
checked; never 0%. Notifications are kept only from when they were first
recorded (`NotifiedSince`), which may be after the period began: then the
count is said with since when ("144 notifications ... since 2026-10-13"), on the
panel, its "?", the Firings tab's paragraph and the rules list's notes; and
where they cover under half of the period it is "–", "kept only since
2026-10-13", never a count of a quarter of the weeks beside twelve weeks'
other numbers (`notifiedCover`).

Each line is the name, the number and what it is of; under 600 px the
number stands at the name's right and the words under both. A number with a
state has its colour, and no wash. A number's words wrap between them,
Korean's at its spaces (`keep-all`), so that 정탐 1건 isn't broken before 건.

The period is the rules list's: the weeks from the Monday 1, 4 or 12 weeks
back, to now, and the page says it: "The last 4 weeks, from 2026-10-12."
Beside each number is its change from the span before it, as long as the
period, to the second, and ending where it starts: `[from − (now − from),
from)`. A replay's check is a whole day's, so the backtest is set beside
as many whole days before as the period has checked. A number is set
beside that span only when what it comes from holds all of it, and none
of it was pruned (`--keep`): for a rule it replays, the replay's runs from
its start on; for one recorded elsewhere, its source's copies without a
gap (`Coverage`) from the span's start, and still coming, not quiet past
`--source-quiet`: a copy that stopped would read as a rule grown quieter;
for a cloud's alarm, its history from when its tie says, and its source's
copies likewise; the notifications from the first kept (they come as they
are sent, so a receiver that stops sending isn't told from a quiet rule), and only in the pages (the twelve
weeks shown), whatever the replay holds. Precision is set beside only
when the rule fired in both. A change is said as the overview's is,
a direction and an amount ("Up 3 pt", "Down 2", "no change"), without
what it was, which the panel's line says it is beside; a change better
or worse says so in words as well as colour ("Up 1 pt, better"). The
firings' change is told, never
called better or worse (bundle 59): more firings may be an alert that
really went off more. The period's line says how they changed only when
one is set beside.

### The strip

The last 84 days, a cell a day, drawn on the server as an SVG, each day
with a `<title>` of its numbers: caught something (a cell with a hole, as
○), caught nothing, judged (solid, as ●), caught nothing with no record to
judge it by and none judged (pale, in the outline of nothing: "not judged:
no record", named in the legend only when a day has it), excused only
(dashed), no firing (low). The table of the days has the not judged apart
from ● Nothing when some day has one (`ledger.Ledger.RuleSpansJudged`). Above the cells, marks: a diamond where the rule changed (a new
version of it, or it taken away or put back); a triangle on a day it fired
during a deploy of what it is about, as the ledger judged each of its
firings (the days' tally, `ledger.RuleDeploys`: no deploy is read or
matched against labels for the page); and a bar over each day a quiet
window was over it: a day a window excused one of its firings, the
ledger's own say, and a day a window covers that applies to the rule by
its own name, team and labels, as the rules in effect have them, or, for
one recorded elsewhere, the labels all its alerts have
(`ledger.Window.Applies`, the window's match without its time).

A window that doesn't apply is passed over before its repeats are worked
out. One by a schedule (every month, or cron) is walked back from the
strip's last day, so it costs its repeats and one lookup back; past four
repeats a day, it is a lookup a day. One every day or week covers what
`Covers` says of each repeat: from its start, and from the start of the
first day of its period, by the ledger's own day starts (`Midnight`),
which aren't the hour before where the clocks skip midnight
(America/Santiago, 2026-09-06). `TestWindowDays` sets the days marked
beside `Covers` in UTC and four zones whose clocks change over the strip.
A date the pages read (`/firings?day=`, a window's until, a task's due,
the summary's from and to) is the ledger's day likewise (`dateDay`).

The legend names each kind of cell and the marks the strip has, a sign
and words; the same numbers are a table, a day a row, in a `<details>`
under it. The days a rule fired during a deploy, and how often, are on
its page for every reader who may read the rule, as the firings tab's
"During deploys" already was: when a team deploys is nothing kept from
them.

The days, and the span before the period, are one read of the rule's
daily tallies (`RuleSpans`, by the days' index, the span's start a cut of
its own); its days during deploys and its quiet windows, one read each.
At two thousand rules and twelve weeks of firings, a rule's page takes
about 60 ms, each tab and period alike (`TestRulesListScale`). Against 480
yearly windows by cron that match nothing, 440 daily windows for it with
labels it hasn't, or 50,000 deploys, it took 161, 77 and 169 ms; it takes
3, 3 and 1 ms, and 6 ms against 480 yearly windows that apply to it.

The header, the panel and the strip are worked out for the HTML page
alone, and the versions' diffs on the versions tab alone: MCP's rule tool
reads the rest, and says what it said. The page is cached by what it
reads of its query, `tab`, `weeks`, `team` and `edit`, in one order
(`ruleQuery`): another parameter, or another order, is the same page, not
worked out again, and isn't said back on it.

### People's verdicts

A firing's line on Alert history, and on a rule's latest firings (a
column, "What people said"), says what people said of it
([judging.md](judging.md), item 3): a white one has "Unrelated" behind a
disclosure, with a note, for an editor of every team or an admin; one so
made black says "Black: unrelated to INC-12, by NAME on DATE", the note
after it in `<bdi>`, with Undo; one whose verdict moved says why, as a
warning; and "needed action", two toggle buttons, "Needed" and "Not needed", each
`aria-pressed` and naming the firing for a screen reader; pressing the one
pressed clears the answer. They are for whoever may answer it (a team's
editor of its rule's team too), and the answer is shown to everyone else. Its stone says `● said unrelated`. "This
was real" isn't offered on a firing said unrelated. The bulk bar answers
needed action for the firings picked, white ones among them. Every form
carries the firing's series and start. An incident's timeline links each
rule that caught it to its firings that day ("Mark unrelated"). The overview's "What to look
at" counts the verdicts to look at again, and links the Cleanup page,
which lists them. A rule's panel says, beside its precision, the
precision as Lapilli judged it when people's word moved it, and its
answers; a rule judged by nothing says "Judged by nothing, as rule entry
#N says" in place of "No record". The Goals page says beside a goal what people moved
of its last whole week.

### The tabs

`?tab=`, a query parameter, as a rule's name may hold a `/`: links in a
`nav` named "This rule", each carrying the page context, the one shown
`aria-current`, with a count where it means something. The tabs' names
are texts of their own, in the context "rule tab" (`trIn`, kept as `rule
tab|Firings`), so that they are translated apart from the sidebar's pages
of the same words.

| Tab | Count | Sections |
|---|---|---|
| Summary (no `tab=`) | | What to do first (the suggestion, "Propose it", "Make it a task"), About this rule (its team, disposition, runbook, note, and the form to change them), Incidents it caught (what it adds to the others, spare or not), What it says (the content check, and the forms that propose a fix) |
| `firings` | its firings over the period | Latest firings (and all of them by day), Refired (by week, and its alerts that re-fired most, over the period), Notifications (by receiver, repeats), While people slept and off hours, During deploys, The replay beside what really fired (over the period, and the last firings found only one way) |
| `versions` | its versions | the table, and each of the latest twenty versions beside the one before it, line by line by their longest common run: its expression, `for`, `keep_firing_for`, and a label a line, its value quoted; a side past 400 lines is shown whole, after the one before. Copied, a diff is its lines alone |
| `proposals` | those not finished with | its proposals, the forms to propose a change (open, not in a `<details>`), the changes reviewed |
| `activity` | its tasks and comments | its tasks (and a link to add one), comments (`#comments`) |

A `tab=` that isn't one of these is the summary, and the page never says
what it was. Links to where a section was before it was a tab still land:
`#says` is on the summary; `#proposals` and `#refired` are, on the
summary, a line shown only when a link goes to it (`:target`), linking to
the tab. The links the pages make go to the tab (`?tab=proposals#proposals`);
a notice of a comment on a rule links to `?tab=activity#comments`, and one
that a rule's replay differs to `/rules?trust=differs`.
`TestRuleSectionsKept` holds every text the page had before its tabs to
some tab, and each section to its own.

They are drawn as tabs (bundle 59): words in a row on a line, the one shown
in ink with the accent's bar under it, the others dim; no pill. The rules
list's orders and the overview's marks, links in a sentence, keep their
underline, but the one in effect, which has the bar.

### The demo ledger

`TestDemoServe` (`internal/serve/demo_test.go`) serves, at
`LAPILLI_DEMO_SERVE`, a ledger of twelve weeks of three teams' alerts
(checkout, platform, search), made from a fixed clock and seed: noisy rules
and precise ones, a spare one, one whose replay differs, some that never
fire, incidents caught, missed and caught only by noisy rules, deploys, a
weekly quiet window, a proposal to approve, tasks, comments, and versions
of the rules over time. What people kept in it is dated in its own weeks,
so its pages are the same however late it is made. Every team, rule,
label value and person in it is one it declares (`demoTeams`,
`demoRules`, `demoPods`, `demoIncidents`, `demoPeople`), and
`TestDemoLedger` holds it to that, and to what its screenshots show.
Like `TestA11yServe`, it listens on loopback alone (everyone is an admin
on it), refusing any other address before it makes anything, and stops
on SIGINT or SIGTERM, its ledger taken away. It answers `/demo-ready`,
which `test/screenshots/shots.sh` waits for before it takes the README's
screenshots, in the Playwright image `axe.sh` uses, or with `--local`
with Node and the browser of the same version; on any exit the script
stops the server and removes what it made.

## The way to change things

Phase 4: a proposal's page, the lists' facets beside the rules', a quiet
window's preview, and the Administration page.

### A diff in its options

A proposal's change and a rule's versions are shown by one component
(`diffweb.go`), its options as links: `?diff=unified|split` and
`?context=3|all`, unified and three lines by default, anything else the
default and never said back. Unified is a `pre`, a line a span with its
sign (`-`, `+`, a space), so that copied it is its lines alone; the lines
the same more than three from a change are one row, "⋯ 12 lines the same".
Side by side is a table headed with its two sides ("Now", "As proposed";
on the versions tab "The version before", "This version"), a run taken out
set beside the run put in after it, line by line, each line's sign in its
cell, the table scrolling in its own box. The line diff is the versions
tab's, by the longest common run, a side past 400 lines shown whole. A
rule's page is cached by the options on its versions tab alone
(`ruleQuery`).

### A proposal's page

A backtest in which neither version fired over its span can't tell what a
`for` or threshold change does: its page says so in place of a table of
zeros, and approving it is held (by a person, by `Promote`, through any
path) until a backtest that fired: "Backtest again" is offered on it, as
on a stale one, for once the rule has fired. One that fired over under a week is
told so above its table, as a pattern by the day or the hour may not show
in it, and is approved on as it is: a deployment's first week has no
longer span.

`/proposals/{id}`, in Argo CD's order for a change (its diff, its sync's
dry run, its history), with the backtest in the dry run's place:

- **The header**: `#id` and what it changes in words, "Errors's for,
  2m → 15m" (a threshold from what to what, turning a rule off, deleting
  it, what it says, undoing #n), as the `h1`, its values in `<bdi>`, each
  one line, and each from what the proposal keeps apart, never read out of
  the rule's text, whose lines a group's name holding a line break (which
  0.34.1's rule keeps, as it keeps a description's) could make look like a
  `for`: the new `for` from its edit, the old one from the rule it was
  proposed against, as the rules in effect when it was made (or the
  latest) have it by its hash, and, with neither, the new one alone
  ("Errors's for, to 15m"); a threshold's from its edit; its
  state as a badge, a sign and a word: ◷ awaiting approval, ✓ approved,
  ↻ being applied (checked again and waiting for a recipe, sent and not
  yet read back, its pull request open, merged and not yet read back),
  ● applied, ↶ undone, ⊘ closed (refused, failed, dropped, changed in
  review); its rule; who made it, an agent marked so; its way (a pull
  request; Grafana's, a ruler's or a cloud's API; or for a person to
  make); when. Breadcrumb Improve › Proposals › #id.
- **The change**: the rule as it is and as proposed, in the diff's
  options, a side past 400 lines shown whole, after the other, and said
  so, as the versions tab does; for the git path, the file as the pull request changes it, in a
  `<details>`; for one with no path, the pull request's description to
  copy.
- **The backtest**: a table, now beside as proposed, from the evidence the
  proposal kept when it was made: fired, caught something, the incidents
  one misses that the other catches, the incidents caught later, each with
  its difference signed and, where better or worse, said so in words;
fired is a number alone, as on a rule's page (bundle 62): a change may
mean to fire more, to catch what it missed. The
  evidence holds which incidents are caught later, not by how much, so
  that is the last row: no time is made up. One that misses an incident
  the rule catches now has a warning above the table naming it. Retiring a
  rule shows its record over the weeks it carries as a table instead; a
  fix to what a rule says has nothing to backtest, and says so. Since the
  release after 0.41.0, a backtest whose period had no incident written
  down to judge its firings by (`no_record`, kept with it, or worked out
  from the ledger for one made before) says so once above the table, that
  its firings are counted, not judged, and fewer aren't better, nor more
  worse; its firings' difference is a number with no word or colour
  (`moved.Plain`), and what was caught or missed is "–", with no incident
  named. A `for` one event can't outlast, as proposed, is worked out when
  the page is read, whatever lapilli made it (changes.md, "Read when
  shown").
- **Stale**: one waiting for approval whose backtest was replayed or
  judged otherwise than this lapilli does (`verdict.Semantics`), or
  whose period's record changed since, says so at the top, "It is stale,
  so it isn't approved until it is backtested again:" and why, with a
  link to its backtest, where an editor has "Backtest again" (a form of
  its own, with what it does: replayed with this lapilli over the twelve
  weeks to now, the backtest replaced kept in the history, the approvals
  given to it withdrawn), and anyone else the button disabled with why.
  Approving it is shown disabled to an approver, "Held until it is
  backtested again: it is stale". One whose rule changed since says so as
  before. Every incident a backtest of it named as missed and this one
  doesn't is said under its table, "An earlier backtest of it, before it
  was backtested again, said that as proposed it misses:".
- **An undo's page** says it puts back the rule as it was before the
  change it undoes, linked, and, when an agent proposed that change, for
  whom. Its backtest is that change's, read the other way, "With #n"
  beside "After undoing it": undone, it misses what the change gained and
  catches what the change lost, with the warning when it misses an
  incident the change catches; the incidents the change caught later are
  caught sooner. An undo keeps of the change only its edit (where it was
  written, what of the rule it touched), never its words, where it came
  from or its backtest, which aren't the asker's and say what the change
  did; an undo made before, which kept them whole, is shown so too, and
  its pull request's description likewise.
- **The approval**: approvals n of m (an undo, one of one: approved by the
  approver who asks); who approved, when; the form, with a box "I have read
  the backtest" ("the change and its evidence" without one), `required` in
  the form and checked by the server, an approval without it refused, 400.
  To a reader who may not approve, the button disabled with why: Approvers
  only, You proposed this, Your agent proposed this, You approved it,
  Read-only, Changes are off, a change for a person to make, or, to an
  approver signed in by a bearer token as an API client is (an
  oauth2-proxy's on the `Authorization` header among them), approve from
  a browser signed in with a session: a form is taken from a session
  alone, so the page is kept apart for a bearer token. Who may
  approve is as it was. Each reason is what the handler allows: dropping
  one waiting for approval or approved is an editor's or an approver's
  ("Editors and approvers only"), one ready an approver's or an admin's
  ("Approvers and admins only"), closing an admin's, making it a task an
  editor's.
- **History**: what happened to it, in order, each with who and when:
  made (by an agent, for whom), each approval (k of m), approved or waiting
  again as `--approvals` changed, each state it moved to (with the pull
  request's link, or why it was refused or failed), an approved change
  waiting while its rule fires ("waits: it fires now", with why), an undo
  asked for, linked to it, a backtest run again ("Backtested again by bo,
  with lapilli v0.42.0", "Backtested again by an agent, for bo", or by
  Lapilli; the backtest it replaced from when to when, with its firings
  and the incidents it missed, caught and caught later; whose approvals
  were withdrawn). Its making and approvals are
  the proposal's own; the rest are the ledger's changes whose `what` is
  the proposal's (`ProposalSteps`, an additive read by the changes' index
  on `what`),
  those older than `--keep` gone, and said so. A step is told by the
  fields its change keeps, never by its text: waiting while the rule fires
  is kept as a move from approved to approved, "proposal #N approved" as
  an approval is, but with the proposal's state where an approval has how
  many approved of how many. A reason is said under the step that gave it,
  not again under each after it, which keep it. The steps are in the
  order the ledger kept them, by the changes' ids (replicas' clocks set
  their times to the second), the latest 100 of them, with "older steps
  aren't shown" when there are more. An applied change's ends with "Ask to undo
  it": undoing is a proposal of its own, approved by the approver who asks
  as they ask, checked again and carried out the same way, which the page
  says; it is what `/proposals/{id}/undo` has done since v0.22.0, and the
  one exception to `--approvals`, as changes.md has had it since. Asking
  is that approval, so it takes the same box ticked, `required` and
  checked by the server, refused, 400, without it. On a Grafana rule the
  page says undoing puts back the whole rule as it was before the change,
  annotations edited in Grafana since too, and the undo's page says it
  again.

Dropping, closing (an admin's, with a reason), making it a task and asking
for an undo are shown disabled with why where the reader may not.

The Approval section comes after the change and its backtest, in the page's
order and so for a keyboard and a screen reader, and from 1200 px stands at
their right, in view. Narrower, one waiting for approval has a line over the
change: the approvals so far, its firings and those that caught something,
now and as proposed, what it would miss or catch later, and a link down to
the Approval section. A backtest that can't tell, or didn't finish, is
said so there in place of its numbers.

The actions are in the Approval section: approve (the one filled button),
"Make it a task", and the undo's. Dropping a proposal is apart, in a danger
zone at the end of the page, as closing is: both ask why (400 characters at
most, kept in the proposal's history) and a box, and the server refuses
without them (400, the page back at the zone, what was said kept). "Backtest
again" is quiet. Comments on a proposal use the comments' store as tasks'
do (`on=proposal`, the key its id; a team's editors comment on those of
their rules): no schema change. The change is drawn with line numbers in
the margin (pseudo-content, so that a copy is its lines alone), the lines
taken out and put in tinted in the status colours across the diff, and the
two switches as segmented controls (`ul.seg`). Its first line names the rule
and, in parentheses, its group, and no parentheses when it has none. Below
40rem the backtest is a row for each measure, "Fired 21 → 1, down 20", and
the list a card for each proposal, its state in view.

The page is cached by what it reads of its query, its diff's options, the
team and the weeks, in one order (`proposalQuery`), as a rule's page is:
another parameter, an option it doesn't take, or another order is the
same page, worked out and kept once.

### The proposals list

Facets with counts, as the rules list's, in the one filter pattern ("One
filter pattern for every list"): the state is a row of links ("all", "open",
then each state, counted; `pickFacet.instant`, the "open" link
`defLabel`), the other facets one GET form in "More filters" with one
Apply, which carries the state's picks as hidden fields, a chip for each
filter in effect under the title with "n of m proposals" and "Clear all",
and the team in the bar (`team=`, a team's editor's own team taken as on
the other pages); a proposal's team is its rule's.

| Facet | Parameter | Values |
|---|---|---|
| State | `state` | `proposed`, `approved`, `doing` (being applied), `applied`, `undone`, `closed`; `open` is the first three, and a state of its own (`refused`, `opened`, …) is offered as it is once asked |
| Kind | `kind` | `for`, `threshold`, `disable`, `delete`, `says`, `undo` |
| Way | `path` | `git`, `grafana`, `ruler`, `alarm`, `none` |
| Made by | `by` | `person`, `agent`, `lapilli` |

`id=` (repeatable, twenty at most, each a positive number; anything else is
left out) picks the proposals named alone, as a bulk proposal's result
links to them: the database picks them before the facets count, as it does
the team's (`ledger.ProposalPick.IDs`, `ProposalCountsOf`, additive reads),
each is a chip, "Proposals: #12", and the form and the other chips keep
them; "Clear filters" takes them away. None of them there says so, "None of the proposals picked is
here.", with Clear, not that there are none.

`stale=1` picks those waiting for approval that are stale (backtested by
another version, their period's record changed since, or their rule changed
since), worked out as they are read: the 10,000 waiting moved last are
read, with their evidence, and counted for the facets in Go, as the database
would (`staleLines`, `countLines`). It is a flag (`pickFacet.flag`): no
checkboxes, a chip, "Proposals: stale", carried by the form and the other
links as `id=` is; none stale says so, "No proposal waiting for approval is
stale.". A row waiting to be backtested again has a badge under its state,
"⟳ stale: backtest it again", and the list links to `stale=1`, "Show the
stale ones alone", when one it shows is stale. A row of a new `for` one
event can't outlast says so under its change.

Unless `state=` is given, the open ones, as the list was, those waiting for
approval first. The form sends `state=all` with what is ticked, so none
ticked is all of them; `?state=all`, `?state=applied` and `?state=refused`
mean what they meant, and a state there is no such of (`?state=bogus`)
shows none, as it did. The database picks the list, its states, kinds,
ways and makers in the query, in brief (`ProposalList`: no document, only
the evidence of an undo, a new `for` and one waiting for approval, how many
approved), and counts the facets with
`GROUP BY` (`ProposalCounts`), both additive reads: every proposal is
counted however many there are, and newer ones, dropped by the thousand,
never push an older one waiting for approval off the list. A team's are
those of its rules, named to the database 2,000 at a time. It shows 200,
saying so past them. Each count is how many the list would
show with the value picked alone in its facet and what the others pick
(`TestProposalsFacets` checks it, on filters picked at random).

A row says what it changed from its own columns: an undo, "undoing #12" (the
list's query reads which change it follows, `ProposalHead.Follows`, where it
said "#0"); a new `for`, "2m → 15m", the old value from the rule it was made
against when that is in effect, else from the `-for:` line of its diff, which
an applied or closed change keeps (`diffFor`), where it read `"for" → 15m`.

### The tasks

Their status is a facet with counts, a row of links (open, which is open and
being done, done, dropped, and "all", `status=all`, as the proposals'),
with no form, the team kept. `?status=done`, `dropped` and `all` mean
what they meant, and any other, `doing` among them, is the open ones, as
it was. The counts
are the team's tasks in each status, in one read (`TasksByStatus`), and
the page says how many of them it shows.

The list reads title and status first, then the due date, then the kind,
what it is about, the team and the assignee, so that a phone's width shows
the first three. A task to write something is "write a runbook" when it is
about a rule and "write a rule" when it isn't (`taskKind`).

A task's page: under the title, `dl.props` (status, kind, rule, incident,
team, assignee, due, made by). One step forward is the filled button:
"Start" (open), "Done" (being done), "Reopen" (done or dropped); the status
is not in the form that changes the task, which keeps it as it is. The
comments keep their place, "Comment" quiet. At the end, a danger zone: a
quiet "Drop" (it stays, off the open ones, and Reopen brings it back) and
the delete, which says how many comments go with it and asks for the box.
"Edit" in the header opens the form in place of the properties
(`?edit=1#edit`).

### A quiet window's preview

The form to add a quiet window, and the one to change one, have a Preview
button: the same POST to `/windows`, with `preview=1` (and
`formaction="/windows#preview"`, so that the page lands on it), checked as
saving is (the role, a team's editor's teams, the same site, the window's
own checks, shared with `PutWindow`, and the limits on how many windows
the ledger and a team keep, for a new one and for one a team's editor
moves to another of their teams: `windowsLeft`, `movedLeft`), so that a
preview that passes is a window saving keeps, and writing nothing
(`PreviewWindow`). The page comes back, `no-store`, with the form as the
window would be kept (what was typed put in again, escaped) and, above it:

- the rules it applies to: by their own names, team and labels, as the
  rules in effect have them, and those whose firings it would have
  excused, each with how many, 50 at most, the rest counted;
- how many firings that caught nothing over the last four weeks it would
  have excused, its repeats worked out once for the span as judging does
  (`ledger.Excusing`), and of them those another window excused already:
  over the latest 20,000 firings of the four weeks, in one read, said so
  when there are more;
- when it falls in the next four weeks: each repeat that starts in them,
  31 at most, as judging covers it (`Window.Falls`, from `Covers`'s own
  rule), not by the calendar alone. A repeat every day or week is covered
  from the start of the day it falls on, and where the clocks skip
  midnight (America/Santiago, America/Havana) a repeat set at midnight
  falls, by the calendar, at 23:00 the day before, which `Covers` doesn't
  take for it: the preview lists it from that day's first time, or not at
  all when it is over by then, as judging will excuse firings. `Covers`
  isn't changed in this release. `TestWindowFallsAsCovered` holds what is
  listed to `Covers`, minute by minute, in UTC and those two zones.

Preview is the form's first button, so that Enter in a field writes
nothing.

### Incident criteria

A firing is judged by whether it caught an incident: one written down,
copied in from a tool, read from the incidents file, or a window where the
impact signal (`--impact`, a PromQL expression that returns something
while users are hurt) returned something for at least `--impact-for`. The
impact signal is the cheapest way to verdicts with no incident written
down by hand, so an admin sets it on the Settings page, in a tab of its
own, "Incident criteria" (인시던트 기준), after the judging settings: the
expression in a text area (영향 지표, the impact signal) and `--impact-for`,
each with what serve was started with, who changed it and when, and "back
to the start", as the judging settings are (`criteriaSettable`, kept in
the same `settings` table). Empty, or `off`, turns it off; with no
`--prometheus`, there is nothing to read it from, and the section says so,
its save drawn off. The UI may change what the command line or the chart's
`impact` value gave, as it may the judging settings: `settings.yaml` gives
both, `impact:` and `--impact-for` among `extraArgs`, to commit.

Saving one (`POST /settings/impact`, an admin's, the same site) checks it
first, refusing with the field's own sentence: as PromQL as Lapilli reads
it (`rules.Scope`: strings, selectors, ranges and brackets closed; Lapilli
has no PromQL parser of its own), 4,096 characters at most as the field
counts them, no character that doesn't show, no range or subquery over a
day nor one not written as a duration, no subquery stepping by less than
a minute, 32 selectors at most, `--impact-for` from the step to a day. Then a new criterion (another
expression, or another `--impact-for`) is read in full over the span a try
reads, as a try reads it, unless a try did within half an hour:
Prometheus's parser has the last word, and what can't be read within 90
seconds and `--max-samples` saves nothing, said why. Saved, the replica
that leads reads it again over the last four weeks (`impactAgain`, serve.md
"The impact criterion"), and judges them again; until then the record is
the ledger's, by the one before, and none once a run reads the new one
(a floor, which the section says, warn), and the page says it waits, or,
failed, why and when it is tried again, and the ways past it (a higher
`--timeout` or `--max-samples`, a narrower expression, or the signal off
for a run and on again, which keeps a record from that run on): said
only when a read again will happen (`againPlan`), not of a new ledger
whose runs read it from their first.
A save that changes the criterion counts the read again among the
saver's reads.
The section says from when the record is kept, and where the data of each
selector the criterion reads begins (from a time, since one or before, or
none): one that begins later than the others is named, as it holds the
record back; one with none at all keeps no record, said as a warning.

"Try it on the last four weeks" is a GET of the same form
(`/settings?impact-try=1&impact=…&impact-for=…#impact-tried`, on the criteria tab, its query
long enough for an expression the field takes), an admin's and from this
site's page or typed (`Sec-Fetch-Site` same-origin or none, as an
approval is; a client that says nothing is refused), checked as saving
is, that writes nothing. Over the span saving would read again (from the
Monday four weeks before the cursor's week, or where the runs began), it
shows, below the form as typed:

- the windows the expression finds, 50 at most, the rest counted, with
  start, end, length and labels, and whether each would count. A window
  merges every series it overlaps, with every value of the labels they all
  have: its labels are summed up by name (`labelsum`), as on an incident's
  page, a name with one value as `name=value`, one with more as how many
  and the first three, and, when any is cut, every `name=value` behind a
  details, one a line, 200 at most and how many more. Whether it would
  count: not when an
  incident written down covers it ("no: written down as INC-1"), or a
  decision about a window found before holds for it as reading it again
  would keep it ("no: dismissed before");
- where the data of each selector begins over the span, and from when the
  signal would keep the record: "has data from …; the weeks before it keep
  no record by it", or, a selector with none, that it would keep none;
- the verdict in effect and with it, judged alike (`verdict.Judge` over
  the span's firings, quiet windows' aside, with the incidents that keep
  its record): the weeks before the span the record is kept of now, which
  it would keep by incidents alone; weeks with a record, incidents judged
  against and of them impact windows, firings judged and with no record,
  precision, noisy rules, incidents missed; a measure that changes, in
  bold;
- the proposals waiting for approval saving it would hold until they are
  backtested again, as proposalsNow will once it is read again, 10 named,
  the rest counted: judged against the windows of another criterion
  (`staleImpact`), or their backtest's weeks would have a record where
  they had none, or none where they had one;
- that nothing was saved, and that, saved, the overview's weekly panels
  the digest works out (the longer `for`s it suggests, the rules that
  fired as often as a noisy one with no record) catch up at the next
  digest: they are worked out by replaying the rules, and aren't worked
  out again on a save.

Tried, the criterion the ledger holds all along (the runs', no read again
due) changes nothing, and the try says so: the verdict with it is the one
in effect, and no proposal is held. What it couldn't read (Prometheus's
error, a check's) is said in the section, the form kept as typed. A try
reads Prometheus over five weeks at most, within 90 seconds and
`--max-samples`, in the heavy turn (one at a time, 100,000 firings at
most, said in its own words past them), twelve an admin an hour with the
saves that read (in the ledger with replicas); the page is kept until the
ledger changes, so asking for it again reads nothing again. Its windows'
labels are those of the series Prometheus gives Lapilli: an admin's to
read (serve.md, "Security").

With named impact signals ([signals.md](signals.md), "Step 3, as
built"), the section is by signal: a row each (영향 지표), with its
`for`, the labels it is matched on, from when it keeps the record, and
what serve was started with of its name, or that it was added here, who
changed it and when; those serve was started with that an admin took
away, each to give back. Below the table, each signal's expression, what
serve was started with when it differs, where the data of its selectors
begins and whether a read again waits; for an admin, its form (to change
it or rename it in place, `POST /settings/signals`), "Read it again over
the last four weeks" (`POST /settings/signals/again`), "Take it away" and
"back to the start"; "Add a named impact signal"; and the rule entries
(규칙 항목) as one list, the UI's in place of the start's as a whole, a
YAML text area as `--impact-file`'s `rules` (`POST /settings/impact-rules`).
Each form's try (`/settings?signal-try=1&…#signals-tried`, on the signals tab, or
`rules-try=1&rules=…`) is the incident criteria's, by signal: each
signal's windows in effect and with the change, those it reads listed,
and the verdict in effect and with all of them. With no named signal, the
form for the one with no name is as above, and an admin sees "Add a named
impact signal" below it: the first one saved makes the one with no name
the signal `impact`.

### Incident sources

Below it, "Incident sources" (인시던트 소스): where the incidents firings
are judged against come from, a row each, with its state in the status
colours (and its word), when it last wrote or was read, how many incidents
it gave in four weeks, and what it is:

- Written in Lapilli: on the Incidents page, through the API, an impact
  window confirmed, a firing said to be real; the latest, by its start;
  `– none in four weeks` (unknown) when none;
- each source a tool's job copies in through the incidents port, by its
  ids' prefix as the recipes give them (`PD-` PagerDuty, `GH-` GitHub, a
  Jira project's key): when it last wrote, unchanged or not
  (`ledger.NoteReceived`, kept aside once in ten minutes by a replica),
  `⚠ quiet` after two days with nothing ("is its job still running?"),
  listed first, so that one is never among those past the list (20); past
  the 64 the ledger keeps, the others together; a ledger from before
  shows when one of its incidents last changed. Set up and with nothing
  yet, `↻ waiting`; not set up, `? not set up`, with a link to the
  recipes;
- the incidents file: last read, or `✕ failing` with why, its path an
  admin's to read, here and in the status banner of every page;
- the impact signal: last read by a run (or read again), the windows found
  in four weeks, and where each selector's data begins, of the criterion
  the record is kept by, when it is the one in effect; `↻ waiting` until
  it is read with the criterion in effect, `⚠ quiet` when not read for two
  runs and more, `⚠ no data` when a selector it reads has none (no record
  is kept by it), `⚠ no record` when the runs read it and it waits to be
  read again (a floor), or failing with Prometheus's error; off,
  `? not set up`. With named signals, a row each in its place, the same
  states, `✕ failing` too when a run missed it, and from when each keeps
  the record ([signals.md](signals.md), "Step 3, as built").

The record gone quiet (no incident written down in two weeks, Outcomes'
rule) is said above the table, warn. No token is shown; the port and the
token's file, and the incidents file's path, to an admin alone. So is the
path of every file and directory serve was started with (`--deploys`,
`--marked`, `--config`, `--rules`, the ledger, each token's and webhook's
file), and where it leads, should it be a link: an error reading one says
it by what it is to anyone else, in the status banner, here, and the run
history (`/runs`, `/api/v1/runs`, the Overview's last run), where it is
said whole, never inside a word, and the Settings page and
`/api/v1/settings` name `--config` by its flag. Why the ledger's Postgres
can't be reached says where it is and, as its server answers, the user
and the database: anyone but an admin reads that it can't be reached, in
the banner and on a page that failed for it. The
Incidents page links to the section. What the replica that leads saw (last
reads, failures) is in its published status, for the others' pages.

The Cleanup page lists, below the rules' names, the tasks and comments
kept on impact windows read again that nothing found covers now (a task
or a comment moves to the window found that covers most of the one it was
on): each window's key, its tasks linked, its comments counted.

### Sources, and the activity log

`/sources`, Data sources in Administration: every source `serve` reads,
a row each (its name, and the flag it is given by; where it is read, for
an admin), with its kind, its state in the incident sources' words and
colours (`✓ working`, `✕ failing`, `⚠ quiet`, `↻ waiting`, `source/…`), `✕
down` beside it once it is down by its bounds (told or not), the reads in a row that failed, when
it was last read well, the rules it gave, how far behind it is and how
long its last read took, and its last error, as Run history says a run's.
A line above the table counts them by state, each source once, by its
worst (down, then the rest), so that the counts add up to the sources; below it, links to the
incident sources on the Settings page (its Status tab) and to Run history. The status
banner's failure, when it is a source's read, links here, and so does Run
history. A source that is down is said on every page too (above, "Status
notices"). Its words in Korean are 데이터 소스 (the incident sources' are
인시던트 소스), and 다운 for down.

`/activity` is an item of Administration of its own (the breadcrumb
Administration › Activity log), after Scheduled reports. A GET form filters it, with no script, in "More filters" with one
Apply: who, a kind (a select, the roles only for an admin), since and
until (date fields); there is no Team select, the team is the bar's, and
the form carries `team=` as hidden context. The filters in effect are chips
with "Clear all" under the title, the team staying the page's, as every
link carries it. Below it, the export
with the same filters, CSV and JSON. The table: when, who, the kind, what
changed, and its before and after in a `<details>`, its `<pre>` wrapped
at the cell's width; "Older" goes on from the page's last change, "The
newest" back to the first. Korean: 활동 기록; a kind is the noun the
sidebar uses for its page where there is one (변경 제안, 메인터넌스 윈도우,
이벤트 구간; 연결이 끊긴 기록 정리 for Cleanup, which names the work where the
page names what is left), 사람의 판정 for a verdict.

### Administration pages: labels, hints and words

Settings, Scheduled reports, Quiet windows, Sources, Run history, the
Activity log, Goals and Outcomes say what a thing is before how it is
written.

- A field has a human label ("Lead time before an incident"), its flag
  small after it (`code.flag`), a one-line hint under it (`.field-hint`,
  tied with `aria-describedby`), and what serve was started with. A
  setting that is on or off is a select, never free text.
- Settings is one page of tabs, as a rule's page is (`nav.ruletabs`, a
  link and a page load each, `?tab=`, `aria-current="page"` on the current
  one, the first when none is asked): Matching (`matching`), Noise
  (`noise`), Incident criteria (`criteria`), Service graph (`graph`),
  Changes to the rules (`changes`), Status (`status`). When the deployment
  names impact signals, Impact signals (`signals`) is the third tab in
  place of Incident criteria, with the criteria's heading and sentence
  above the table, as there is no one criterion with no name left to
  change; an address of either finds the one there is. The service graph
  has a tab when the criteria do. A tab shows its section alone, with its
  one line, under the title "Settings". What a try is of is on the tab
  that asked for it, whatever `?tab=` says (`try=1` on Matching or Noise,
  by the fields it carries, `impact-try=1` on the criteria,
  `signal-try=1` and `rules-try=1` on the signals, `depends-try=1` on the
  graph); the forms of Matching and Noise carry a hidden `tab` for it. A
  save lands on its tab (`/settings?tab=noise&saved=settings`), and a form
  that came back, with what was typed, is its tab too. Each form's button
  says what it saves ("Save the noise settings"). What can't be changed on
  the page, the incident sources, the flags serve was started with, the
  declared configuration, is under one Status tab, at the end; the
  notifications and routes are a tab of their own, "Notification channels". A sentence is never in a badge: "judged again"
  is a `.notice`, above the tabs, as it is of every tab. On a phone the
  tabs (a rule's too) are one row that scrolls sideways, as the quick
  filters do, and starts with the current tab in view. Another page that
  says something of a part links to its tab: the incident sources and the
  declared configuration are on Status
  (`/settings?tab=status#incident-sources`), the notifications on theirs
  (`/settings?tab=notifications`); Status keeps a line that points there,
  where the notifications were. An old `/settings#x` with no
  `tab=` opens the first tab, as the server never sees an anchor.
- Scheduled reports: a State column of pills (On, Off, Not sent, with why
  under it), When in words ("Tuesdays at 10:00, the week before", worked
  out by `reportWords`) with the syntax small under it, and Holds as
  names, folded past four; in the form, Holds is a checklist with a line
  on each section, and the syntax is a hint under When and Span. A
  report's page is a `dl.props`.
- Quiet windows: the schedule in words and where the window is now
  (`windowWhenOf`: "Every Saturday 01:00–03:00", "Active now, until
  03:00", "Next: Sat 11-07 01:00", "Ended 2026-10-31"), in the list and
  on the page. A window's page counts what it excused in a `dl.stat-grid`
  before the firings, 15 at first and the rest in a `<details>`. The
  preview says regular repeats in a line ("Daily 10:00–11:00, 28 times,
  11-04 → 12-01", `previewSummary`) with every occurrence behind a
  `<details>`. Syntax help is a hint under its field.
- Sources: what is wrong leads, as a notice listing each down, failing or
  quiet source with its reason ("Prometheus: nothing since 11-03 00:00,
  past its 4h bound"); the table lists those first, and shows no "behind"
  or "last error" a source that is down has nothing to say with. Run
  history's runs have a How it ended column, as the pull request
  backtests have. The activity log's rows link to the rule, task,
  proposal, window, report, team or incident they are about, and say
  "saved" where the ledger's text says "kept".
- Goals and Outcomes open with one line on what the page is for; what a
  number means, and how it is worked out, is under "How it works".

### The Administration summary

`/manage`, Summary, the first item of Administration: a card for each of
the group's other pages, in the sidebar's order and under the names it
gives them (`TestManageHasSources` holds the two together): Teams, Roles
(admins only, as in the sidebar), Data sources (bad, "A source is failing
or down.", when one is), Run history, Scheduled reports (their recipients
and the weekly digest), Activity log, Settings and Cleanup. Each has a
line on what it is for and, where cheap, a fact (how many teams, how many
sources, how many reports, how far the firings are in). The Settings card
holds the notification channels (below, "First use"): a link, "Notification
channels", where notices go and whether they went, and, where the
notifications are worked out, a link to Sent notifications. When `--config`
can't be used, the Settings card says so. Its one line says what the
reader does here: pick a part to look after.

### Sent notifications

`/notifications`, where the notifications are worked out: the notifications
the alert manager sent, for each receiver, beside those worked out from its
configuration. It was a page of Monitoring called Notifications, which read
as the notices Lapilli sends; it is called by what it holds, Sent
notifications (발송 기록), and it is under Alert history, which is the page
of what fired. Its one line says what the reader does there (see what was
sent, beside what is worked out); how it is worked out is behind "How it
works". The sidebar has no item for it; its way in is the link in the
Administration summary's Settings card.

### What `--config` declares

A team, a quiet window, a report or a role that `--config` declares
(serveops.md, "Declared configuration") is changed in the file alone. The
Teams, Quiet windows, Reports and Roles pages, and a window's and a
report's own, mark it with a badge, "declared", beside its name, as a
rule's badges are drawn. Each action on it is drawn with the `off`
template, never hidden: on a list, the row's "Change" or "Take it away"
is the button disabled, tied (`again`) to one sentence above the table,
"Declared in config — change it in values"; on its own page, or its form
asked for (`/teams?edit=ID`, `/reports?edit=ID`), "Change it" disabled
with that sentence beside it, in place of the form and its delete. A
reader who couldn't change it anyway sees the sentence, as a line, and
none of the buttons. The server refuses the write all the same, every
path, with 409.

The Settings page has a section on its Status tab, "Declared configuration": where the file
is, that a file is kept to once it is read the same twice in a row, what
becomes of what it no longer declares (`--config-prune`, a role taken
away), when a new file was read once and waits for its second read, when
the ledger was last kept to it and the start of its hash, and what of the
file can't be used or kept: to an admin, why, with its line, in the
reader's language; to anyone else, the line and the kind alone ("line 23:
a role that can't be kept"), as why can name who holds a role. The Run history
page says it the same way. Without `--config`, the section says nothing is
declared. What a leader without `--config` gave back of what a file
declared, which the next file lets go unless it declares it again, is
listed, to an admin (kind, name and team), with how many to anyone, how to
keep one (a role deleted and given again), and, an admin's, "Keep as the
UI's" for each and "Keep them all as the UI's", drawn off for anyone else.
A ledger write that failed, a file read once, and files read for minutes
none of them twice in a row are each said, with when. Beside `settings.yaml`, `config.yaml` (an
admin's) gives everything as `--config` takes it. The Teams page lists
teams a ledger kept from before whose names differ only in letter case,
to be renamed.

### Cleanup

Each row's "Move" is quiet, and so is its "Delete it", a link to
`?delete=NAME#danger`, which adds a danger zone at the end of the page: the
note, the tasks (and how many are open) and the comments that go, the box,
and the button. `POST /orphans/delete` refuses without the box (400, the
page back at the zone). A move that can't be comes back with what was typed
in the row and the mistake under it.

`/orphans`, Cleanup, under Administration: a rule deleted or renamed leaves its note, its
tasks, the comments on it and its proposals not finished with under a
name no rule in effect has, which no list shows. Argo CD lists resources
no application owns as orphaned; this lists the names the ledger keeps
something of that the latest version of the rules doesn't have, in byte
order, a hundred a page ("1 to 100 of 3,000 names"), with what each kept:
whether a note, its tasks and how many are open, its comments, and its
proposals, each linked. An editor moves what a name kept to a rule in
effect, typed or picked from a `<datalist>` of the rules in effect (2,000
at most: past them, typed), for a rename (`POST /orphans/move`), or
deletes it (`POST /orphans/delete`); each is noted in the activity log,
by who did it. Moved, its tasks and comments are the rule's; its note too,
or, when the rule has one, what the rule's leaves empty is filled from
it. Its proposals stay, each made against the rule as it was: they are
listed with their links, to be dropped on their pages, and a name that
keeps nothing else says so. `/proposals?stale=1` doesn't list them: it
lists those waiting for approval that are stale for any reason, a rule
changed or a backtest from another lapilli among them, and not those
approved or being applied. A name in effect isn't moved, nor to a name
none has (400), nor one over 500 bytes or with a character that doesn't
show (400), nor one the ledger keeps nothing of (404). A viewer sees the
buttons disabled, why said once above the table. The rules in effect are
the latest version `lapilli serve` read, as `--rules-select` and `--rule`
narrow it, and the page says so: a rule they leave out is listed too.
With no version recorded (`--alerts`, firings copied in alone, or none
read yet), the page says it can't tell.

The names are read one at a time, in order, from the four tables at once
(`ledger.KeptNames`): each counted, the page's kept, the rest let go; the
page's are then counted (`ledger.KeptOf`, four reads of a hundred names).
At 4,000 rules in effect and 3,000 names gone (`TestOrphansScale`), the
page allocates some 30 MB, the 4,000 names in effect the most of it. 
### What they cost

At two thousand rules, four weeks of their firings (84,000) and a thousand
proposals (`TestChangePagesScale`), worked out afresh: the proposals list
takes 20 to 45 ms, a proposal's page 15 to 25 ms (one whose rule is 600
lines a side, shown whole, too), a quiet window's preview 35 to 80 ms
(every day, once over the four weeks, by cron), the tasks and the Administration
page about a millisecond.

What a proposal says when it is read costs, at a thousand rules that count
events and a thousand proposals of a longer `for`, two thirds waiting
(`TestProposalsNowScale`, worked out afresh, the median of seven, on a
laptop): the proposals list 14.5 ms (12.6 before), with every state 13.6
(11.7), `stale=1` 16 ms, its 667 waiting read and judged, and the API's
list 12.6 ms (3.8), which now reads the rules in effect for whether each
is stale, as the list did already. The record of the backtests' periods is
one read of the incidents around them all, and a `for_outlasts` is worked
out once a proposal. Cold, with nothing worked out before, and two hundred
proposals each made against a version of the rules of its own, 1,200
rules each (`TestProposalsColdScale`): applied, the list of every state
takes 20 ms and 21 MB, and the API's 12 ms (a second and 1.4 GB, each,
before a finished proposal said what it kept); waiting, 107 ms and 68 MB,
four older versions parsed a read, the rest worked out by the reads
after.

## Many at once, and ways in

Phase 5: bulk writes on the rules list and the firings, a firing's labels
as filters and its day by the hour, the overview's tiles and charts as ways
to what makes their numbers, and an incident's timeline.

### Bulk writes

The rules list's table is a POST form to `/rules/bulk` (the facets are a
GET form of their own, beside it, not around it): a checkbox a row, its
accessible name the rule's, and a bar, "With the rules picked": Make a task
for each, a team and Set the team, a disposition and Set the disposition,
each its own button (`do=task|team|status`). For one who may use it, a line
over the table says what picking does, and the bar, after the table, is
shown once a rule is picked, at the foot of the window, over the page (`:has`), so that the
list starts near the top and nothing in it moves under the pointer; the
page is scrolled, and padded at its foot, by the bar's tallest, so that
what takes the focus is never under it (WCAG 2.4.11); beside the sidebar it starts at the sidebar's edge (15rem), so that it hides none of its links, and
the Pick column's head has a link to it, seen when focused, only while one is picked; one
who may not sees the bar where it was, disabled, with why, and so does a
browser without `:has`. There is
no "pick every row": that takes a script. The firings have the same for
what caught nothing, "These were real", a form of its own above the table
whose checkboxes join it by `form=`, so that each row's own "This was
real" form stays as it was, outside it.

Each item is the write the same form makes for one, in turn, with every
check it has: a task as a rule's "Add a task" makes it (`Tune NAME`, kind
tune, the rule's team; `ledger.PutTask`, which refuses a team's editor
another team's), a note as the rule's note form keeps it, its other fields
as they are, read just before it is written, as the form shows it just
before it is sent (`ruleInScope`, `ledger.NoteOf`, then `ledger.PutNote`,
which refuses a team's editor a rule's team changed), an incident as the firing's own "This was
real" writes it (`realOne`). So the changes log has a line for each, by
whom, as one by one would, and a refusal is counted, not written: a
team's editor's rules of another team are "not your team's", and a
team's editor's "Set the team", which only editors may, "refused: editors
only", each rule, their own team's too; what the
ledger refuses for what it is (an `ErrInvalid`, as Put's checks are: a
firing longer than an incident may be, 31 days, which the single button
answers 400), "refused"; a firing that has caught something by its turn
(an incident written from one picked before it covers it), "had caught
something already". A rule is picked by its name, the spaces around it
taken off before the picks are made unique, and a rule with a task to
tune it still open, or being done, has one already: it is counted so,
and none is made. Those go on to the next. An error of another kind (the
writers' turn waited for too long, a database that stopped answering, a
lead lost) would be the same for the rest: it is counted "failed",
logged once as an error page logs it, and the write stops there, and ends
on the list it came from, which says how many weren't tried ("1 failed:
try again; stopped there: 96 not tried"), never on an error page.
`TestBulkRules` sets each beside the same writes made one at a time on a
twin ledger: the same notes, the same tasks, the same lines in the
changes log, for an editor, an admin and a team's editor;
`TestBulkKeepsNotes` holds a note's text and runbook as they were, and
`TestBulkNoteReadEach` one changed while the rules before it were
written; `TestBulkPartial` makes an item fail.

A firing is written down as real in one write of the ledger's
(`ledger.Real`), by the single button and the bulk form alike: the firing
read again in it, and nothing written when it has caught something by
then, or an incident written here from it is there already (its title,
times and labels); a write of nothing is rolled back, not counted, so
what pages keep, and other replicas, stand. Two at once, by one person or
two, write one incident, and tell of it once: `TestRealOnce` posts a hundred four times at once,
beside each firing's own button, on SQLite, and on Postgres with
`LAPILLI_TEST_POSTGRES`; it wrote 107 to 110 incidents before.

A request takes 100 at most, each once, however often it is picked; past
that it is refused whole, 400. The writes are the same doors: same-site
POSTs (a cross-site one is refused before the handler), `--read-only`,
the role (`teamWrite` for the rules, `write` for the firings). The form
names the list it came from (`back`), which is gone back to only if it is
that list's path (`safeBack`, then the path checked), with what was done
in its query, `bulk=task&done=3&theirs=2&failed=1`, with the team and
the period it was looked at for: the page says it once, in a
`role="status"` line, read within bounds (counts of 0 to 100, a kind it
knows; anything else says nothing), and none of the links or forms the
page makes carry it on, the language links (which name the page
query-escaped), the bar's form and a comment's way back among them
(`unsaid`). A link can still be made to say a result that wasn't, as any
text in a URL can be: to whoever opens that link alone, on their own
screen, and it changes nothing. The bar is disabled for whoever may not
use it, with why (`aria-describedby`); a team's editor's "Set the team"
is, "Editors only", as moving a rule into or out of a team is an
editor's, and refused when it is sent all the same.

Enter in a form presses its first button (implicit submission): from a
row's checkbox, that would be a write for every row picked. Each bulk
form's first button is a disabled one, `hidden`, so that Enter does
nothing, and no one sees it, nor does a screen reader say it; each
action is a button pressed (`TestBulkNoEnter`).

Since the design review the bar is quiet: no filled button, since the
page's action is the list; the legend counts what is picked, "Picked: 2",
by a CSS counter over the boxes ticked (the bar is after the table, so the
counter has run), the buttons are not numbered, as a counter can't be in a
label; and the write with most reach, "Propose for each", is last, after
the task, the disposition and the team. The alert history's bar is the
same, hidden until a firing is picked, and has three buttons for whether it
needed action ("Needed action", "Needed no action", "Clear the answer")
first, and "Mark the picked as real", which writes incidents, last.

What a bulk write did is a `.notice` of the worst kind present, bad if
anything failed, warn if anything was refused, left or not tried, ok if
all was done, with a list under its first line, failures first, one line
a kind, each naming the rules it concerns (`bulkResult.Lines`): the
first eight of each kind, "and 3 more" past them, carried in the URL as
`failed_rules=` and the like, read within bounds (no more than the kind
counts, short, no control characters; else the whole result is dropped).

An alert history row's controls, "This was real", whether it needed action
and "Unrelated", are one group on a line (`.said-ctl`), wrapping where the
column is narrow.

### A proposal for the rules picked

The bar has, beside the writes, "Propose for each": a select of what, a new
`for` (as the rule's proposals tab's form, the `for` typed), the `for`
suggested for each (as its summary's "Propose it"), or retiring each (as
its proposals tab's form: turned off where it is kept so that it can be,
deleted where it can't be, and, off already, deleted once it has been off
four weeks); the new `for`; and Propose (`do=propose`). A threshold and a
fix to what a rule says, each a rule's own, are on its page alone. Each
rule picked gets the proposal its page's form would make, made by the
reader, through the same doors as `POST /proposals`: an editor's (a team's
editor's are counted, each, "refused: editors only", as the single form
refuses them); its evidence as that form gives it, from the suggestion
where the digest has one, spare where it is over the weeks the list showed
(1, 4 or 12, as the rule's page opened from the list says); read again,
written where it is kept and backtested as one is (`propose`), under the
heavy turn, taken and given back for each as `POST /proposals` takes it;
one unfinished proposal a rule; twenty an hour a person, counted as one by
one. Retiring is decided by `propose`, after it has checked the reader may
propose, from the rule as it reads it again: turned off where it can be
and isn't, deleted otherwise (`kindRetire`, MCP's `retire` the same). What
a rule's page reads for its forms (the suggestions, the spare rules), and
the rules in effect, are read once for the request, under a page's turn,
given back before any proposal waits for the heavy turn: a name no rule in
effect has is refused as not in effect, and one two alike have as
`propose` refuses it, without `propose` reading the rules for each (each
read parses every rule, and a refusal before the rules are read again
costs no try). A reader past the hour's twenty, or their tries, is refused
every rule before any of it is read. At most
twenty rules a request, refused whole past them, 400, as are a `for` that
isn't one or a kind it doesn't offer; a server with no rules of its own is
refused whole, and its bar says why; nothing picked says so first, and
reads nothing. Nothing changes until someone approves each on its page, as
one made on its rule's page is.

What is refused for what the rule is is counted by why: a proposal not
finished with already, that `for` already, no `for` suggested, not replayed
(no backtest could check it), not in effect here, and anything else,
"propose each from its page to see why". `proposeWhy` says, of every text
`propose` and what it calls refuse with, which it is, and
`TestProposeWhyKept` walks them in the source and fails on one it doesn't
say. What would be the same for every rule left stops there: the hour's
twenty made, or the reader's tries (below) used, each rule left counted so
and none read; what is the server's or the request's (nothing replayed yet,
the rules not read yet, another comparison running, a database that
stopped answering), counted failed, the rest "not tried", as the bulk
writes do. A reader past the twenty, or their tries, is refused before
waiting for the heavy turn, the single form too.

**A request's time.** A bulk proposal starts no rule after twenty seconds
(`proposeTime`), and a rule's wait for the heavy turn ends then too: the
rest are "not tried: the time for one request was up, pick them again". The
answer so comes back within what a proxy in front commonly gives a request
(30 seconds for some load balancers' backends, 60 for some ingresses),
which past it closes the request, and the reader would see an error for
what was made. A rule started just before then takes what it takes: its
backtest within `--timeout`, against Prometheus as long as that asks. A
single proposal's backtest is bounded the same way and no more: where a
proxy's timeout is shorter than `--timeout`, raise it for `POST /proposals`
and `POST /rules/bulk`, or lower `--timeout`. The answer's write deadline is
moved on before each rule, past the server's two minutes
(`TestBulkProposeWritesBack`). A request that ends (a proxy's timeout, the
reader gone, the server stopping) keeps what was made and is logged, with
how many.

**Tries.** A refusal after the rules are read again (it has that `for`
already, it isn't replayed, its history is too short to retire it) costs
that read, of Grafana, a ruler or a cloud's alarms among them, and isn't a
proposal the ledger counts. So a reader asks for 60 proposals an hour at
most that read the rules again, made or refused, three times the twenty
they may make (`triesAnHour`, kept in memory, a replica's own). A try is
counted when the rules are read again, not for a refusal before (a rule
not in effect, one waiting already). The agents acting for a person have
60 of their own, apart from theirs: where no one is named (no roles on
loopback, `--everyone-admin`) every person is "anonymous", and an agent
asking again and again would otherwise lock every person out for an hour,
with nothing in the ledger to show for it; people who share a name share
their tries, as they share the twenty. Past them the single form answers
429, and a bulk proposal counts every rule left so. Lapilli's own are bounded apart. At
four thousand rules, a bulk retire of twenty by a reader who has made the
hour's twenty took 504 ms and 641 MB, each rule parsed whole twice; it
takes 15 ms and 12 MB; one of twenty names no rule has, by an editor with
every try left, took 489 ms and 640 MB, and takes 36 ms and 42 MB, the
rules in effect read once (`TestBulkProposeAtLimitScale`,
`TestBulkProposeAbsentOneRead`). A proposal past the
twenty answers 429, whichever check finds it, the ledger's write among
them.

**The result.** The list gone back to says it once, with a link to the
proposals made, the proposals list with their `id=`. `made=` in the
result's query is read within bounds (twenty at most, as many as `done=`, a
bulk proposal's), and what it says was proposed is counted from it, read
again: those that are the reader's, made in Lapilli, not by an agent; any
other is left out, and a result that claimed some and has none of theirs
says nothing. So a link made to say "20 proposed" says what the reader
proposed. Neither is carried on by any link or form.

At two thousand rules, against the tests' stand-in history, a proposal for
twenty took 1.3 s.

`TestBulkPropose` sets each kind beside the same rules posted one at a
time, each from the form its own page gives, on a twin ledger: the same
proposals kept (rule, kind, way, who, what it was and is proposed to be,
the diff, the document, the evidence and its backtest), the same lines in
the changes log; `TestBulkProposeOff` the same for Grafana's rules, turned
off; `TestBulkProposeSpareOverWeeks` a rule spare over four weeks and not
twelve, from lists of each; `TestAgentRetires` MCP's retire;
`TestBulkProposeLimit` and `TestProposeLimitRace` the hour's twenty;
`TestProposeTries` the tries; `TestBulkProposeTurns` the page's turn and the
heavy turn; `TestBulkProposeTimeUp` the request's time, and a request that
ended; `TestBulkProposeRefused`, `TestBulkProposeBar` and
`TestBulkProposeNothingPicked` who may, why not, and nothing picked.

### The firings: labels, and the day by the hour

Each firing's labels are chips, `name=value` in `<bdi>`, each a link to the
same day's firings with that label too (`label=name=value`, repeatable,
all of them, five at most, a name of 128 bytes and a value of 256 as the
ledger keeps them); a label already picked is drawn solid and isn't a
link; with five picked, none adds one. Those picked are chips in "Filters
in effect", each taking its label away, and the form's hidden fields; the
days before and after, and the next page, keep them, and the rule and
"only ● nothing" (which the day links used to drop). A label that isn't
one is left out and not said back; past five, the page says some were.
With labels picked, the page looks through the day's latest 20,000
firings for them, and says so when there were more.

The chips are under the firing's rule's name, in a row, as the rules list
has a rule's, not in a column of their own. A firing's own labels come
first, five of them, and the rest behind "+N"; those its rule gives each of
its firings alike, as the rules in effect have them, or, of a rule recorded
elsewhere, those all its alerts have, are behind a details, "4 rule labels".
A label whose value isn't its rule's is the firing's own. On a real
deployment (130 rules, Korean, Chromium at 1440×900) a firing had five to
eight labels, one a hint a sentence long, and the column of them, 227 px,
stacked them one under another, in pills a word wide that broke a name
inside its word: a row was 137 to 267 px tall, where one with its rule's
labels behind a details is 83. The rule's cell's floor, 18rem from 641 px,
was set on a `td` the cell no longer was (a `th`, since #230), and never
held: the rule's name wrapped at 165 px. With it, the table fits its box at
1280 px (1008 of 1008), which, with the labels' column, it didn't
(1009 on the demo ledger).
`TestFiringRuleLabels` holds which are shown and which behind each details.

A rule's page lists its latest firings with each one's own labels only, as
the chips of Alert history, and says so over the table: the rule's repeated
on every row, severity, team and a hint a sentence long, and hid the labels
that tell one firing from another. A chip is kept whole where it fits and
broken after its "=" where it doesn't. The start, which heads its row, is on
one line: th.id broke it at its space and hyphens from #230 (a setting's
runs too). On a day, the start and end are the time alone, as the date is
the page's and repeated on every row; one that began the day before, or
ended the day after, keeps its date. On a range and on a rule's page, the
start keeps its date and an end on its day is the time alone, which gives
the labels the room the date took: at 1280 px, with the firings
`ruleLabelled` writes, a rule's rows are 55 to 93 px tall, not 92 to 141, no
label broken, and Alert history's, of a day or a range, 83 to 123, not 83
to 161. Screen
readers keep the full start. "Action" is 4 px from its buttons and 16 px
from the control before it (it was 8 from each), so it reads as theirs.

Over the table, the day's firings by the hour of the clock each started
in: 24 cells, from where the ledger's day starts (on a day whose midnight
the clocks skip, America/Santiago 2026-09-06, from 01:00), each counting
the firings the page lists, all of them, not only the hundred shown:
caught something hollow (○), caught nothing solid (●), excused dashed,
stacked from the foot. The same as a table in a `<details>`, which says of
an hour the clocks skipped "not this day" and of one they went back over
"twice". Without labels, it is one read of the day's firings counted by
the database, by the quarter of an hour (in UTC) each started in, the
caught and the excused apart (`ledger.FiringStarts`): every zone is a
whole number of quarters off UTC, so each quarter falls in one hour of
the clock; 96 rows a day, however many fired, and no labels read.
`TestHourStrip` sets it beside the ledger's firings, by the date on the
clock, in UTC, Seoul, Santiago (a skipped midnight, a repeated hour),
Berlin, New York, Kathmandu, Kolkata and Lord Howe (half an hour on), to
the second.

### The overview's ways in

What to look at is under the tiles, before the charts (bundle 59): a
reader came to it after three charts, two screens down at 1070 px. Each is
a line, what and why, with its button or its task beside them as they
fit. A tile's link says where it goes, with no arrow after it. Refired's
change is told, never called better or worse, as Firings' and During
deploys' are: more re-fires may be an alert that really went off again, a
pod restarting say, which the record can't tell from noise. A chart with
nothing to draw, Precision by week with no week judged, is a line saying
so and the way to the table, not an empty grid: "?" in the unknown
status when weeks had firings and none was judged, no status when none
fired. The tile of firings while people slept, when it can't say whether
they caught anything, says when people sleep alone ("10 came while people
slept (22:00–08:00 in Asia/Tokyo)"), not that they caught nothing
(bundle 62).

Each tile links to the list that makes its number, with the same team,
over the tiles' week, last week: `week=DATE` on the rules and the
incidents is a whole week of the twelve kept, over (a date in it is its
Monday; another date, or this week, is no week, and the list is over its
period). The list says so in its lede and has a chip for it, and the
filters' form keeps it as a hidden field, so that Apply stays in the week;
the chip takes it away. Precision,
Firings and Woken for nothing go to the rules over the week; Noisy rules
to `perf=noisy`; Refired and During deploys to the order by each; the
incidents missed and caught to the incidents, `state=missed|caught`
(`state=` takes caught, noisy or missed, each a link with its count, the
counts and the median lead of every one). An incident's Caught cell names
the rule its state and lead rest on: of one caught, the first rule to
catch it that wasn't noisy that week; of one caught only by noisy rules,
the first of those. A noisy rule that caught it before is said apart,
beneath, so that it doesn't read as the catch (until 0.58.0 the cell named
the first of all, beside another rule's lead); its page marks each rule
that caught it and was noisy that week. The rules list ends with a row
of what the rules shown come to: firings, caught, nothing (and asleep, off
hours, and the notifications for nothing while people slept, once
notifications are kept), precision, re-fires, during deploys.

"Woken for nothing", once notifications are kept, counts notifications,
by the week each came in, not firings: the overview and the rules list
both count from one table, by week and by rule, worked out once for a
generation of the ledger (`wokenBy`). So the list counts each rule's, of
the team's rules, and a rule with some is listed though no firing of it
started in the week (one at 23:59:30 the Sunday before, notified at
00:00:30; a long one begun the week before, notified again), its row
saying how many. A week over before the first notification was kept says
"–" there, as the tile does, not 0. With a team picked, the overview
judges its incidents against everyone's rules, as the incidents page
does: one caught only by another team's noisy rule is caught only by a
noisy rule on both. `TestDrillDown` holds each tile to what its list comes
to, for all teams and each, with notifications kept and without.

The firings and incidents charts mark, besides the weeks the rules
changed, the weeks with firings during deploys (a triangle) and the weeks
a quiet window was over (a bar): one excused a firing of the team's, or
one of the team's or everyone's (any team's, for all teams; one of a team
removed, none) covers some time of the week, up to now in the week under
way (a window due later in it marks nothing yet), as `windowDays` works it
out for a rule's strip; for a team, a window that applies to some rule of
the team's, by its name, team and labels (`Window.Applies`), as a rule's
strip has it. Each kind has a link to hide it and show it again
(`marks=deploys,windows`, both when not given, `none` for neither; a value
it doesn't take is none); the legend names the marks shown; the table of
the weeks says the same, a tag a mark. "What to look at" is as it was, and
its "Make it a task" is disabled, with why, for whoever may not: a team's
editor makes tasks of their team's rules, and none about an incident.

The table of the weeks fits its box on a laptop's screen. Its first
column, the week with its marks' tags kept on one line, grew to 422 px in
English and 598 in Spanish on the test pages, and Spanish's headers alone
were wider than the box (1133 px of 1100). Now the week's date is kept
whole and its tags go under it as they fit, the headers wrap between their
words (Korean's at its spaces), a little smaller, and the cells are as
close as the rules list's. `test/a11y/axe.mjs` checks it as it checks the
rules list's, at 1280, 1440, 1600 and 1920 px in each language: against
the stylesheet before, it found 47 (Spanish at 1280, 721 px too wide).

### The overview's hierarchy, and what it doesn't know

The overview reads from the top as a person decides: the lede, a headline,
four tiles, the rest of the tiles, what to look at, the charts.

- **A headline**, under the lede, only when the last whole week is judged
  and has noisy rules: one sentence, its numbers bold, in no colour ("7
  noisy rules made 172 of the week's 179 firings; 1 incident missed."). The
  noisy rules' firings are summed from the tallies the tiles use; the
  incidents clause is left out when none was missed; a rule, a firing and
  an incident are singular when there is one (`headline`). It doesn't say
  what the title does.
- **Two tiers of tiles.** Precision, Incidents missed, Noisy rules and
  Woken for nothing (Time to catch where notifications aren't kept) lead,
  as before. The rest follow in a row of their own, drawn smaller (value
  and sparkline), with the same links and deltas, in the order they had.
  Four to a row from 56rem, as many as fit before it; at 320 px no page
  scrolls sideways.
- **Precision's level, not only its change.** A week's precision under
  the noisy line (`--noisy-precision`, as configured: the same bar that
  calls a rule noisy) says so under its change, in warn with its sign and
  words ("⚠ under the noisy line, 20%"), so that the worst number isn't the
  quietest. A precision not known says nothing of its level.
- **What to look at, by rule.** Actions about one rule are one item, at
  the place of the rule's first: the rule's name is the link, each action's
  text and detail a line under it (each line keeps its own link), and one
  task control to the item: the form of the first action that may make a
  task, in the form its kind has, or a pill for each that already has a
  task. A rule with one action is a line as before; actions with no rule
  (an incident, impact windows, rules never fired, a goal) stay as they
  are. The page shows eight items, not eight lines. Disabled-with-why is
  as it was, once to an item. An expectation's "held by" names its
  selector in `<code>`: `rule: CheckoutLatencyP99` doesn't read as prose.
- **No hole in the cards**: with an odd number of cards, the last is as
  wide as the grid.

What no run replayed is not zero. `ledger.ReplayedFrom` is the earliest
period a run that didn't fail replayed from, or one that failed when a
later run that didn't fail started after it and reached back to it: a run
that couldn't replay a rule keeps it missed, and the next run replays it
from there as long as that is within `MissedFor` (7 days) of its end, though
each run records only its own period, so a first backfill that failed
entirely and a run an hour later that succeeded count from the backfill's
start (a later one than a week after, from its own). "No run replayed" is
said only when replaying was tried (`ledger.ReplayTried`: a backfill or
hourly run over a period is recorded, failed or not): with none at all
(firings only copied in, `--firings-token-file`, or `--impact` alone), a
week is drawn as it was, 0 being 0, and an incident nothing caught is
missed, not "not known"; after a replay that failed everywhere, every
incident nothing caught is not known (`Incident.Unreplayed`), none being
before what was replayed.

- a week that ended before it, or any week when replaying was tried and no
  run replayed, with no firing in it, is "not replayed": its tiles are "–" with "not replayed"
  under them, its columns in the charts hold a "–" and no bar, its row in
  the table is "–" in one cell under its tag "not replayed", and one
  notice in the unknown status says it above the tiles ("Lapilli replays
  from 2026-11-25: the week of 2026-11-16 was before it, so nothing in it
  is known."); a week replayed from in its middle says it is known from
  then on only. A week with firings in it was replayed, or its firings
  copied in, and is drawn as it was.
- The lede says when the last run, of those that replay the rules,
  replayed none of them (bad, with a link to Run history: "Last run …
  replayed none of the 3 rules: why", one rule "couldn't replay its one
  rule") or some ("⚠ 1 of 3 rules couldn't be replayed", warn). It is the
  run's `Failed` against the rules in effect, said in place of the run's
  own error when it replayed none. A run whose every rule failed (its
  query, or its time) is recorded as failed (`replayedNone`: "replayed
  none of the 3 rules: why"), its rules kept to replay again as before, so
  that nothing takes its hours for replayed: not `ReplayedFrom`, not the
  Sources page's history source ("working"), not Outcomes' runs. The
  banner says it too, after the run, "replaying the rules": with the
  history read once more (`vector(1)`), so that a history that doesn't
  answer is said in plain words as below, else the run's why. Only the
  rules asked count: those never sent as a query (unsupported, no query, a
  Grafana rule judged from its own history, a cloud alarm in its own terms)
  can't fail and count neither way, so one doesn't hide a Prometheus that is
  down, and a rule the history refused as written (HTTP 400 or 422, too
  many labels) isn't the history not answering: a run whose every rule was
  refused so is no failed run, and the history isn't down for it. The run
  replayed none when at least one rule was asked and each asked rule failed
  with the history unread or its time out (`rules.ReplayFailed`), not
  yielded to the API. Before this, its `error` was empty, and a Prometheus
  that was down from the first run on left the weeks before it reading as
  replayed, nought. There is no migration: a run recorded before this whose
  every rule failed has `error` empty and still counts as replayed; this
  holds for runs from this version on.
- "Never fired" is said over the time replayed: "n rules never fired since
  2026-09-22" when that is later than the twelve weeks begin, "in twelve
  weeks" when not, a rule at a time for one; with under four weeks of it, or
  when the latest run replayed none of the rules, it isn't said, and a rule
  the latest run couldn't replay is left out. The rules list's line under
  its table says the same ("since", and the singular), and lists them
  whatever the span.
- A failure to read the history is said first in plain words: the address
  as given (without a password), what failed (connection refused, host not
  found, no answer in time, HTTP 401 or 403, the certificate, or only that
  it couldn't be read) and the flag to check, as code (`--prometheus`,
  or `--loki`, `--ruler`, `--grafana` for what read those). It is told from
  the error's own type where it is set (`faultOf`), never from its text, and
  only for the failure of a request: an error with a `*url.Error` (the HTTP
  client's: refused, a name, a timeout, TLS all come wrapped in one) or a
  `*prom.APIError` (an HTTP status answered) in its chain. A bare refusal,
  name or deadline is not classified, as a Postgres ledger's connect timeout
  wraps `context.DeadlineExceeded`. Only the stages that read a history
  source are asked: a run's own failure ("a run": ALERTS with `--alerts`,
  `--impact`, the history), the replay's, the impact signal's, the marked
  windows' expressions read again, Grafana's history; not keeping the impact
  signals, deploys or the marked windows (a ledger write or a file). The
  address is the Sources page's, for an admin alone: to a reader below admin
  the lead names the flag, "the address given to `--prometheus`", and in
  place of the error it holds the one line "An admin sees the error.", the
  error holding the request's URL; an admin has both. The address is shown
  without its user, query and fragment, and with a token in its path taken
  out. The error itself stays behind "The error", and the link to Sources.
- The task control of What to look at: which disabled control says why, and
  which ones point at it (`aria-describedby`), is worked out over the items
  shown, after the grouping and the cut (`sayWhys`), over each item's
  disabled action alone: a reason said by an action that isn't shown, or
  has no control, is said by no one.

### An incident's timeline

An incident's page draws it on a time axis from `--lead` before it to
`--lead` after it ends (with no end, as long as the verdict takes one,
`UnknownLen`): its span shaded, and a row for each rule that caught it,
then each that nearly caught it (the near misses the page lists, a diamond
where it would have fired), then each that was on around it, by when it
first was, its firings drawn from their starts, the stone a circle at the
start: hollow, solid, dashed. Twenty rules at most, fifty firings each,
the rest counted; the firings read once, those on in the span, started in
it or before and not ended by its start, a day back, the earliest first,
5,000 at most (`ledger.FiringsOn`): those that caught it are read before
any that came after them, and those over before the span don't count
against the 5,000. A span of no length (`--lead 0`, and an incident that
ended as it started) draws all at its start; one that crosses midnight
says the date with each time. The rows are a table, a rule's name in a
row header and its firings an SVG on the shared axis; the same numbers,
and when each firing started, are a table in a `<details>` under it.

### A missed incident ends in something to do

A missed incident that a rule nearly caught leads with the proposal, the one
filled action: "Propose "for" 3m on SearchErrors", a link to the rule's
Proposals tab with the form begun (`?tab=proposals&for=3m&incident=INC-110`,
read by `ruleQuery`; the form keeps "near miss" and the incident, as its
suggestion does), or, for a threshold, the tab as it is, whose threshold
form is begun already; and, quieter, the task, "Add a task: make
SearchErrors catch it", made for the rule's team, not for none. A rule that
never fired has its team (`owners`). The rule's page says by name what it
nearly caught: "1 nearly caught: INC-110, with for 3m". A reader who may
not sees both disabled, with the reason (`offTeam`), and a team's editor
may on a rule of their team's (`teamProposes`) and on an incident their team
owns (`ownsIncident`), where it was an editor's alone.

Where nothing fired and nothing nearly did, the page leads with "Propose a
rule that catches INC-105", to `/proposals/new?incident=INC-105`, the form
begun with what it is held to (a catch of the incident within five minutes)
and why, and lists the rules about it that didn't fire (`candidates`): those
with an alert that carries its labels on the names that match rules to
incidents (`ledger.RulesWithLabels`), those that set one of its values
themselves, and those whose name or query says it (a rule for DNS, for an
incident of service dns); eight at most, then how many more.

### A backtest that read nothing

A backtest in which neither version fired doesn't say so as fact when the
ledger has firings of the rule over its span (`CountRuleFirings`): the metrics
history read returned nothing for the expression, so it says that, with how
many the ledger has, and to check the data source's retention. The next step
is Backtest again, to an editor or a team's; an approver who can't is told
who can, "An editor of every team, or of search, can backtest it again".

### The monitoring pages after the design review

What changed on the overview, a rule's page, an incident's page, Alert
history and Marked windows; where it differs from what is above, this is
how they are.

**The overview** is titled by the week it is about ("Week of 2026-10-26"),
and its lede is one line: compared with the week before, and, once a card
draws one, that the trends cover 12 weeks. The headline sentence comes first after it, then the tiles (the
four, then the rest, smaller), then one small line of how far to trust
them: the backtest's agreement with what fired, the last run and its
history. Then What to look at, the heatmap, the trend (the charts), the
weeks as a table, and last the open tasks, the goals and the outcomes.

- What to look at is a table: What (one link: the rule, or an incident, a
  goal), Why (plain text, with the time it speaks of under it: "week of
  10-26", "4 weeks", "backtest 10-26 → 11-02"), the suggested action, and
  the task (the pill, or "Make it a task"). Several rows may be of one
  rule; the item has one task control, and one What cell (`rowspan`, the
  rule's name, linking its page) over its rows, whose Why never says the
  rule's name again (`expectReason`). The third chart, alone in its row,
  is no larger than its siblings (its width is capped, so that its height
  and axis labels are theirs).
- The week still going is drawn apart in every chart: its columns lighter
  and dashed, its point on the precision line hollow and joined by a
  dashed step, and a legend entry, "so far, 2 of 7 days". The heatmap
  leaves it out of the shades (its scale is the whole weeks'), draws it
  dashed, and on a phone leaves its column off, so that it starts at the
  last whole week. The data label of the precision chart is on the last
  whole week.
- The precision chart's axis reaches the noisy line, drawn and named. A
  tile's sparkline is drawn from three whole weeks known in a row; with
  fewer there is none, and the card's change says it in words. It starts at
  zero (times before an incident began keep their below), so 5 to 7 isn't a
  doubling. Caught is blue in every chart and legend; missed is ✕.
- A "Set up" card heads the page while a step is open: the teams the rules'
  labels suggest and none made (to Teams), no incident from any source (to
  the incident sources), the weekly digest on and going nowhere (to
  Settings). Each goes when done, the card with the last.

**A rule's page** has the tabs right under the header (name, badges,
actions, what is known of it, what to check). The panel, the episodes and
the 84 days belong to the Summary; every other tab has one line of its
numbers: Fired, Precision, Caught, Notifications. The Summary opens with
"What it is": the expression, `for` and `keep_firing_for` of the version in
effect (the threshold is in the expression). The header's badges are the
list's, a broken expectation among them, and the Expectations tab's count
is red when one is broken. A precision under the noisy line says so under
its number, and its change isn't called better, whatever way it went. One
filled button: "Propose a change" (on the Proposals tab, the form's);
the rest are quiet. The definition of an episode is behind a "?", and a
rule owned by its name's pattern says so, the pattern behind a "The
pattern". The Firings tab's numbers are stat grids, each with its unit
in its name: "Notifications while asleep" (what was sent) beside
"Firings while asleep" (what fired). The qualifier of the notification
counts, since when they are counted, is a `<small>` under the first.

**An incident's page** has its verdict beside its name, as the list says it
(✓ caught, ◐ only noisy rules caught it, ✕ missed). A missed incident a
rule nearly caught has, as its one filled action, a task to make that rule
catch it (there is no link that starts a proposal with the change: the
proposal forms are posted); the near miss's words are beside it. The
timeline has the card's whole width, an axis ticked every 5 minutes to 24
hours (the least that gives eight or fewer) with the incident's start and
end marked and said, and shows its window when nothing fired. The list
says how an incident was caught once: the rule, a link, and how long
before or after it (no Lead column), and the sentence over it no longer
repeats the counts the filters carry.

**Alert history** says in one line what the page is for, and keeps how it
works behind "How it works". Its hour chart has a scale (0 and the most in
an hour), and an hour that hasn't come is a dashed box, not a quiet hour's
short bar. A rule's name breaks where its words begin (`wbr`), never in
the middle of one. Not done: a "Last 24 hours" beside the day picker; the
page, its hour chart (by the clock hour of one day) and its links are of a
day, and a span would change all three.

**Marked windows** says what it is for in a line, how it works behind "How
it works", and, with none, is the `empty` state with its one action, the
form folded behind it as Incidents' is (`add=1` opens it). An occurrence's
start and end are one column, so the table fits beside the sidebar at
1,280 px.

## First use

Bundle 20, from a real deployment used as a first-time reader would: 62
rules saying whose each is in a `team` label of four values, no team in the
ledger, no incident, one admin, and nowhere to send a notice. Each page
below said nothing of what was missing, or said it so that the reader
couldn't act on it. The blocks are templates of their own
(`templates/firstuse.html`), drawn by the pages they are on.

### The first week

The overview leads with the last whole week. When it is mostly before the
first backtest, so that more than half of it is not known and the week under
way has something, a line says what is known first, above the notices of what
isn't: "This week so far (2 of 7 days): 3 firings, 1 incident missed."
(`soFarText`). The tiles, as before, are the whole week's, and say what is not
known.

### Teams the rules' labels suggest

The Teams page lists, under "Teams these rules' labels suggest"
(`#suggested`), each value of a label `--team-labels` names (`team`,
`owner`, `squad` unless given; label names, eight at most; the chart's
`serve.teamLabels`) on the rules no team owns, as `key=value` in `<bdi>`,
with how many of them it would own (`suggestTeams`). Always from the rules
in effect and those recorded elsewhere, with the labels `owners` matches
them by (a rule's own over its group's); nothing is kept.

- Only the rules no team owns, by a note, a name pattern or labels, are
  counted. Each goes to the first team made, by name, whose label it has;
  one that would own nothing isn't suggested. The counts are worked out
  over every value before the fifty (`maxSuggested`) with the most are
  kept and the rest counted.
- A value under two of those labels is one team, by the label named first.
  A value longer than a team's name (64 bytes) is counted, before anything
  is made of it, and left out.
- "Make these teams" makes a value into a team only when nothing says
  not to, and each line it doesn't make says why: a team of its name is
  there, in any case (giving it the label owns these rules only when it
  owns by that label alone or by none, as a team owns the rules with all
  of its labels; otherwise the page says to name it in the rules' notes),
  with a link to change it for an admin; its label is on rules another
  team owns now, which a team made of it, first by name, would take with
  their editors, windows and digest; or it isn't a plain lowercase name
  (`^[a-z0-9][a-z0-9._-]{0,62}$`): `pаyments`, its а Cyrillic, beside
  `payments`, or `Web` beside `web`, reads as another team's, and is made
  by hand.
- "Make these teams" is a POST to `/teams/suggested`, an admin's on the
  server (`s.admin`) and from the same site, as every form. It works the
  suggestions out again, and makes those it says it makes as the team form
  does (its name the value, its labels the label), passing over one whose
  name, in any case, is a team's in the teams read in the request, not in
  the owners kept for the ledger's generation, which another request or a
  replica behind may have made meanwhile (`teams.name`'s UNIQUE is in
  case; one in any case is the schema's, for bundle 22). The page it goes
  back to names the teams made, by their ids in its query (`made`, fifty
  at most), those alone that are there and the reader made or changed in
  the last ten minutes (a team keeps who changed it last and when, not who
  made it), as a bulk proposal's result does: a link can't make it say
  more. Anyone else sees the button disabled, with why (`off`, "Admins
  only").

With no team at all, the rules list says, under its lede, why its Team
column is empty, with a link to the teams suggested, or to the form to add
one when none is; only when it has a table, not before the first run.

### Why a rule is a team's

A rule's "About this rule" says how its team was found, after whose it is:
by its note; its name matching a team's pattern (the team and the pattern
named); its labels having a team's (the labels named); or that no team's
name pattern or labels match it, with the link above when there is no team.
`ownWalk` finds it as `owners` does, the note, then the patterns, then the
labels, each team in name order; `TestTeamsSuggestedAsOwnersWould` holds it
to `owners` for every rule. The rules list's Team cell says it too, under
the team's name, dim, in a few words: from its note, from its name's
pattern, from its labels (bundle 62), with the team's pattern in the
cell's `title` when it is from the pattern. Until then it said nothing of it: the reason didn't fit the
table at 1280 px, and a visually hidden one would have told a screen
reader what no one else is told. A word fits, and a row's rule cell is two
lines or more, its name and its badges, so the second line in the team's
costs the row nothing.

### Who may approve

The Roles page's approver row says who may approve a change in effect
(`approversIn`): those `--approvers` names, or the admins, named, as
`--approvers` isn't given; or no one, as changes are off, lapilli serve is
read-only, or neither list is given. It said "(the admins)" before,
changes on or off.

A proposal waiting for approval says who may approve it, in its approval
panel (`mayApproveOf`). To an admin, who reads the flags on the Roles page,
with the flags: those, but the one it was made by or for (an agent's
proposal is the person's it acted for) and those who approved it, named.
When fewer are left than the approvals it needs, and none of them may be
anyone (a group, a domain, everyone, or a name with neither `user:` nor
`group:`, which `listed` takes for a group of that name too), it says so as
a warning, and what to change: "No one may approve it: only the admins
approve, as --approvers isn't given, and the only admin is the one it was
made by or for. Give --approvers to name who else may."

Anyone else who is signed in is told whom to ask, by name, with no flag:
"Waiting for an approver: ana, kim" (`mayApprove.Names`, five at most, then
"and N more"; groups and domains as the flag writes them). It is who to ask,
which an admin alone used to read. Showing the names of the approvers, and of
the admins, to every signed-in reader is intended: the deeper audit asked
for it, as a reader refused is to be told whom to ask. A reader who may
approve it is left out of the names and told "You can approve it.", with
"Others who can: ana, kim" after it when there are others (`mayApprove.You`). When no one can, it says why and what an
admin does, where it was "an admin sees why on the Roles page" and the Roles
page said nothing of it (and was a 403 to the editor who read it): "No one
can approve this yet: no approvers and no admins are named. An admin names
them with --approvers or --admins", or, when those who may made it or
approved it already, "No one else can approve this yet ... An admin names
more approvers with --approvers." A reader no one signed in (who isn't an admin, so is told no names) reads the reasons when none can, and otherwise only "Who
may approve it: an approver other than the one it was made by or for". With
changes off, the disabled Approve says so already, and nothing more is
said. Who may approve is as it was (`approver`).

The same reason is said where an admin looks first: the overview's Set up
card ("No one can approve a change yet: name approvers", a link to Roles for
an admin) while `--changes` is on and neither `--approvers` nor `--admins`
names anyone, and the Roles card of the Administration summary. The Roles
page says how an approver is named, as the UI gives an editor's role only
and never an approver's: in `--approvers` (the chart's `changes.approvers`),
with a link to the docs.

An approver comments on the proposals they may approve (`commentWrite`),
with no editor's role: the box was hidden, with no reason, from them. The
sidebar's "N to approve" counts only what the reader may approve
(`toApprove`): nothing to a viewer, to a reader no one signed in, or to
the one who proposed it, and not what they approved already. A team's
approvers count their team's.

### Where notices go

The Administration page has a Notifications card, and the Settings page a tab of
its own, "Notification channels" (`/settings?tab=notifications`), just before Status
(which keeps a quiet line with the old `#notifications` anchor, linking to the tab).
Both say where what happens is told (the webhook,
Slack, or nowhere), how many places reports can go to by name and how many
teams have a digest of their own, when the weekly digest goes ("Mondays
09:00", "매주 월요일 09:00": `weeklyText`) and to how many places that are
there, set by the flags or on the Reports page, how many reports are on,
when the outbox last sent a notice, how many notices made in the last
day failed their last try and wait to be tried again, of the latest 1,000
waiting a place has (`ledger.FailedCounted`; past those, "More than 1000
notices wait to be sent", not a count it didn't read), and, apart, how
many made in the last day were given up on, after ten tries, of the
latest 1,000 given up: given up on are next tried never, and read with
the rest they came first, so that a place given up on long ago hid the
day's failures. The digest posts to Slack itself, not through the outbox:
the last week posted (`digest-posted`, set by a post alone; a week passed
over, while the digest is off or newly set, sets `digest-sent` alone, and
a ledger that knows only that says "went to Slack or was passed over")
and a later week whose digest failed, worked out or posted (a digest
run's error, `ledger.LastFailed`), are read from the ledger, the same on
every replica and after a restart (`digestPosted`). Counts and kinds,
never a URL. The weekly digest on with nowhere to go, its last post
to Slack failed, a report on whose places are all gone, and failures are
each a sentence with a sign (a notice, warn; bad for a digest that failed
and notices given up on), never a colour alone: in full on
the Settings page, with the way out (for a digest the flags set, the
flags or the Reports page, as it never goes to a `--report-dest` by
itself; for one set there, another place there); in a line on the card
("The weekly digest goes nowhere.").

Under it, the routes in force (`notifyroutes.html`), as `--config`'s
`notify:` declares them and this replica read it: each route's kinds,
teams, labels, destinations and whether it goes on, then the default, in a
table, read-only, with "Declared in --config, under notify:, and changed
there, not here", as declared teams and windows say it since bundle 22,
and no form. A file read once and waiting is said; one that can't be used,
with why and its line to an admin, its line alone to anyone else, and,
none read since the start, that what happens is told as without routes;
each destination the routes name that this replica's flags don't give,
left out here, with its line, to anyone (ten, and how many more).
The events that went where no route sent them are a sentence with a sign
(bad). Then each destination an event goes to: its name and flag, whether
it has words of its own, JSON or a line, when a notice was last sent to
it, how many wait (of the latest 1,000), how many of the last day's failed
and were given up on (`ledger.Standing` of that place alone), and why the
latest still unsent failed (`ledger.LastError`, read as `Standing` reads,
1,001 rows at most), its files' paths taken out, to an admin; anyone else
reads "failed: an admin sees why". Without routes, the webhook and Slack,
where what happens goes. A destination gone, whose notices still wait or
were given up on and that no flag gives any more, is a row of its own,
with a sign (bad), by its name alone. The card says, in a line each,
routes that can't be used, routes that name a destination not given, and
events no route sent.

It is read from the flags, the reports, the runs and the outbox
(`ledger.Standing`: a place's last send by the outbox's index on its place
and when each was sent; its waiting notices and its given up by the same
index, each a range of it read backward from its end, ordered by when each
was sent and when it is next tried, 1,001 rows at most, however many
there are, which `EXPLAIN` holds to on SQLite and on Postgres: ordered by
the next try alone, Postgres read and sorted them all), nothing kept for
it. A notice sent is written
aside, emptying no page kept, so these two
pages are worked out for each request (`freshPage`, `Cache-Control:
no-store`), the Settings page but when it tries settings on the last week,
or the incident criteria on the last four: a try is kept as any page is,
so that asking for it again reads Prometheus no more.

### The firings, a day with some

`/firings` with no `day=` opens the last day with firings in the twelve
weeks the pages show, of the rule and of those that caught nothing when
asked (`lastFiringDay`: one firing read, the latest), and says once that it
is "the last day with firings"; with none, today, and says so. The labels
picked aren't looked for in choosing it. With `day=`, and the links and
canonical URLs, as before.

### Times, and Korean

A time a page shows (`dur`, `shownDur`) is rounded as a person reads one:
under a tenth of a second to the millisecond, under a minute to a tenth of
a second ("The last run took 3.4s."), longer to the second; a rule's `for`,
whole minutes, is as it was. The API and MCP answer as they did.

The Korean texts say 정탐 (○), 오탐 (●) and 면제, never the stones the
English names them by (돌, 흰 돌, 검은 돌); `TestKoreanSaysNoStones` fails
on one, read as a noun with what Korean puts after it (돌이면, 돌까지,
돌처럼, 돌이지만, 돌은요, 돌(○)), and not on the verbs that hold the
syllable (돌아가기, 되돌리기, 돌 수, 돌 때).

Since bundle 59 Korean says 정탐 and 오탐 wherever English says caught
something and caught nothing (a chart's legend and name, a cell's title, a
note), not 무언가를 잡음 and 아무것도 못 잡음; 백테스트 for a replay, as a
rule's panel says it and as Korean DevOps does, not 재생, so that the
overview's check of the replay and a rule's Backtest are one word; 자는
시간 오탐 for Woken for nothing, not 괜히 깨운 알림, which said people were
woken in vain where only the hours are known; 검토 대상 for What to look at,
연결이 끊긴 기록 for Cleanup, which holds what is left of rules no longer in
effect and of impact windows. 오탐 is the ● stone's name, a verdict: where
a count may hold firings not judged (the hours asleep and off hours of
the firings that caught nothing, a rule's notifications for them, a
backtest's prediction), Korean says what they are, 인시던트를 탐지하지 못한
알림, and the rules list's line says "caught nothing or not judged" for a
rule with some not judged. The Korean is 해요체 throughout; bundle 59 says
less in it, not otherwise, as a page in another register beside the rest
would read worse than either. What to look at's lines, and the lines
that ask whether a feed still runs, say what to check, not ask it ("중요했다면
기록하세요", "기록이 이어지는지 확인하세요"). `TestKoreanTerms` fails on the
words it replaced.

The author decided on 2026-11-30 that Korean says what practitioners
say: 알림 for a firing, an alert that fired (알림 이력, 알림 179건,
"울렸어요"; 반복 알림 for a re-fire; 알림 묶음 for an episode), and 발송
for a notification, one the alert manager or Lapilli sends (발송 144건,
발송 기록, 발송 채널, 발송 부담, 자는 시간 발송), not 발화, which no one
on call says, and not 알림 for both, which read two things on one screen.
An incident no alert caught is 미탐 and one caught 탐지 (탐지하던 3건은
그대로), never 놓친, 놓침 or 놓쳤; a firing that caught something is 정탐
and one that caught nothing 오탐, as before. The data sources Lapilli reads
are 데이터 소스, an incident's are 인시던트 소스, and 출처 is left for where a
thing came from (a column "From", a deploy's origin). Sentences end in
해요, never 합니다; labels, column headers and tiles are plain nouns, and a
button is a verb ("먼저 지난 1주로 시험해 보기"). A particle follows a Latin
word or code without a space (Prometheus를, lapilli serve를). A reason
Lapilli stored as English ("it stopped firing, and was carried out then")
is translated when it is shown, through the catalog (`stepReason`).
`TestKoreanTerms` fails on 발화, 놓친, 놓침, 놓쳤, 합니다, a 출처 that isn't
a provenance, and a space before a particle.

On 2026-12-21 every Korean text was read again for words that read as a
translation or as no one on call says them, and 216 changed. What is
counted is 집계해요, not 세요, which reads as a request ("따로 세요"); a whole
week is 완료된 주, not 온전한 주; For whom is 대상, not 누구 몫; set beside is
비교하다, not 맞춰 보다, 나란히 놓다 or 견주다; a silence is 사일런스, as
Alertmanager's users say it, not 침묵, and a firing it muted 발송 안 됨, not
안 부름; a data source that went quiet is 수신 없음, not 조용함; a label is
라벨 everywhere, not 레이블. `TestKoreanTerms` fails on the ones it replaced.

After 0.60.0 on the same deployment, Korean says 규칙 for a rule
everywhere, not 룰 (the digests and the reports said both); 룰러 stays, the
ruler's name. 자는 시간 오탐 for what woke people for nothing, in the
digests too, not 자는 동안 깨운 or 헛알림. What to look at's line for no
record says when and what to do, not why again: the notice above it says
why.

Since bundle 63 English, Japanese and Spanish say it so too: What to
look at's lines and a feed's line say what to check ("if they mattered,
write them down; if not, fix what fires them", "check its job is still
running"), not ask it; `TestLookSaysWhatToCheck` fails on a question
mark in any language.

A flag's name stays in a sentence that tells whoever runs serve what to
set (why changes are off, where a notice is set up, what the trust file
is): there the flag is what they will type. It leaves a label of the data:
an impact window of the unnamed signal is "user impact" on the pages and
in the MCP tools, which read what the pages show, and "found from user
impact" in the incidents list, not "(--impact)" and "found by --impact";
the API gives the title as it was kept ("user impact (--impact)"), the
command line's report as it was. Where a page has only the title at hand
(a rule's changes reviewed, a marked window's incidents, the Settings
trial), `incTitle` says it so, as `shown` says the incident confirmed of
a window, which keeps the window's title. A form filled with the shown
title (confirm, Change it) sent back unchanged keeps the incident's own
(`sameTitle`).

Since bundle 64 Korean doesn't say 원장 for the ledger, a name for how
Lapilli keeps what it keeps, which a reader needn't learn: 기록 (아직 기록된
알림이 없어요), or Lapilli, or nothing, where a limit is the reader's own
(메인터넌스 윈도우는 %d개까지 둘 수 있어요); 기준 시간대 for the ledger's
time zone. A marked window is 이벤트 구간 everywhere, as the menu says, not
표시 구간; a rule retired is 폐기, as the triage says, not 정리(retire).
A report's section of the hours asleep is 자는 시간 오탐, as the overview's
tile. `TestKoreanTerms` fails on 원장, 표시 구간 and 깨움. English keeps ledger:
docs/glossary.md defines replay (the rules run over history) apart from
backtest (a replay of a change), and the flags and the docs say them so;
the pages, in each language, say backtest for both (the copy sweep of
2026-11-30), and name a verdict in words, caught something, caught nothing,
excused, not judged, not by a stone's colour: the Stone column is "Verdict",
and no sentence says a firing turns black or is neither white nor black.
What stays are code names (`stones:` in a goal, `White`, `Black`) and the
four reasons `internal/verdict` words for the command line too, which say
replay. A count that can be one has its own text (`trCount`: "1 firing",
"1 more incident no alert caught"), as the form lists did.

A flag's name in a sentence is code (`codeFlags`, in `tbdi`, which with no
arguments gives the translation as `t` does, its verbs as they are): in Heebo two
hyphens read as one dash, and `--config` is typed as it is. A template's
sentence with a flag is `tbdi`, as are the texts a page gets from Go (an
empty list's, Administration's cards', a feed's, a disabled button's
why); `TestFlagsAsCode` reads every page the tests serve, and a first-time
user's, in each language. A form's syntax (a repeating window, a report's
schedule, a marked window's kind) is behind "How to write it" under it.
Since bundle 67 a text a page shows as it was said, a refusal, serve's
status line, a source's last failure, sets its flags as code too
(`flagsAsCode`); a flag's name after `/` or `=`, in a URL's path or
query, stays text (`TestRefusalFlagsAsCode`). A sentence naming a flag is said
with `tbdi`, which sets it as code, never with `t`, whose text the
template escapes as it is: eight of the routes', the boundaries' of change
and the activity log's said `--config` and `--keep-activity` as text
before bundle 67, and `TestSentencesSetFlagsAsCode` fails on one. An
argument given as `flagsAsCode`'s is kept as it is, in a `<bdi>`: why
`--config`'s routes can't be used, and a destination they name that no
flag gives.

The Sources page fits a laptop's 1,280 px in each language, as the rules
list does: a source's path or URL wraps in its row header, its kind keeps
its words, and its last error breaks anywhere; under 1,280 px the table
scrolls in its box. A table's caption reads from the start, as the
heading of what is under it, a little apart from the table before it, and
a row's own header is lined as its row.

Since bundle 65 Korean says 알림 묶음 for an episode (같은 라벨의 알림이
겹치거나 하루 안에 다시 울리면 한 묶음), not 에피소드, a word whoever is on
call doesn't use of alerts; 판정 제외 for a rule entry's `judged: false`,
not 판정 안 함, a letter from 판정 안 됨, a firing with no record to judge
it by (Japanese 判定対象外 beside 判定なし, Spanish "Fuera del juicio"
beside "sin juzgar", which differed by a capital alone). A button's name in
a sentence is in quotes (“실제 문제였음”으로), as a badge's is; who said a
firing was unrelated to what reads 무관: INC-111 (dana, …), with no particle
after a value whose sound Korean can't know (INC-111와). A line of what
people moved says only the parts that moved, a rule's panel's ("0건이
정탐이 됐어요" no more) and the Goals page's (`peopleMovedText`,
`TestMovedSaysWhatMoved`), its parts joined as the language lists things
(`joinList`: Japanese with 、). `TestKoreanTerms` fails on 에피소드 and 판정
안 함; `TestJudgedApart` on the two said alike in any language, or in each
other's words: since bundle 66 English says "Judged by nothing" of a rule
entry's `judged: false`, as the settings' table of entries does, not "Not
judged", a capital and a sign from "? Not judged" (no record). Its
firings say so too: a stone "? judged by nothing", not "? not judged"
with "no record to judge it by"; a rule's strip's legend "judged by
nothing", the day's and the overview's "not judged: no record, or judged
by nothing" where an entry says `judged: false`; and the day's strip reads
its starts by rule then (`FiringStartsBy`), where it drew them as caught
nothing. Since bundle 67 a rule judged by nothing counts them so in its
panel and its strip's days ("N judged by nothing"), and the digest's line
of notifications sent says "or were judged by nothing", not "no incident
written down to judge them by", where only an entry kept them from being
judged (`unjudgedWhy`, `TestDigestSaysWhyUnjudged`).

`TestA11yServe` serves a first-time user's deployment under `/first`
(`firstUseServer`: labelled rules and no team, changes on and the only
admin's proposal waiting, nowhere to send a notice, a report going
nowhere), so that `test/a11y/axe.mjs` checks these pages too;
`TestFirstUseAccessible` holds them to what `TestPagesAccessible` holds
every page to.

## Without a script

| Elsewhere | Here |
|---|---|
| tabs | links, one URL each (`?weeks=`, `?sort=`, `?tab=`) |
| a panel that opens | a `<details>`, or a page of its own |
| a tooltip that defines a number | a `<details>` "?" beside its label |
| a form a button elsewhere opens | a link with a parameter that opens it (`edit=note`) |
| a menu that opens | a `<details>`, drawn twice where a wide screen keeps it open |
| filters that apply as they are ticked | a GET form with Apply; the result is a URL to keep and share |
| a chip's ✕ | a link to the URL without it |
| a search that opens the one result | a 303 |
| a disabled button with a tooltip | the button disabled, why beside it in words |
| a dry run before saving | a Preview button on the same POST, which writes nothing |
| a box that enables a button | `required`, and checked again by the server |
| a diff view's toggles | links, `?diff=` and `?context=` |
| rows picked, then an action | a checkbox a row in one POST form, a button an action; each row's own write in turn; Enter presses a disabled button first |
| a toast saying what was done | the page gone back to says it once, from its query |
| annotations toggled on a chart | a link to the same page with `marks=` |

### In other browsers

`test/a11y/axe.mjs` reads every page in Chromium. Bundle 63 read the
pages that have fields in WebKit (Safari's engine) and Firefox too, light
and dark, at 1,280, 1,070 and 320 CSS px: no page wider than the screen in
any. Two differences were fixed:

- Safari keeps a native select at 27 px whatever its `min-height`, beside
  36 px buttons, and a field's padding put it at 37.5 px in every engine.
  A one-line field and a select are now `height: var(--control-h)`,
  borders in, so the bar's controls are one height in all three, the
  select still the browser's own, its one arrow.
- In the firings list, a label's chips break anywhere, so the table gave
  them the least width it could beside a rule's long name: 47 px, a chip
  one letter a line, a row 1,129 px tall. The labels column is now at
  least 12 rem, a rule's name breaks where it must as the rules list's
  does, and a chip's value may start a line after its `=`; and a Korean
  button breaks between its words, where Safari broke "실제 문제였음" a
  syllable a line. The row is 91 px in each.

### People's verdicts, in a row

Steps 1 to 4 of docs/design/judging.md (0.63.0) gave each row of the
firings list and of a rule's firings what people said of the firing:
"Unrelated", "Undo", and "needed action" as a select and a button. In a
cell with no width of its own they stood a line each, the select's label
on a line of its own: a row 179 px tall at 1,280 px where bundle 63 left
it at 91, 331 with a note, a rule's name broken a letter from its end, and
"● 무관 판정 재발화" a syllable a line. Bundle 65:

- The column is "What people said", at least 12 rem. "needed action" is
  one line, its two toggle buttons saying the answer by which is pressed
  (these were a select that said "Action: yes" or "Action: –" with a Save);
  the other forms a line each. The stone's words break between words,
  Korean's too, and "paged no one" may take two lines: the Notified
  column is a number's. A row is 96 px at 1,280 px in each language, 171
  to 194 with a note; a rule's firings, 55. The table fits its box at
  1,280 px in Korean and English, and within 16 px in the others.
- The bulk bar's "needed action" starts on "pick one", `required`, and
  "These were real" goes without it (`formnovalidate`). It started on
  yes, so that a press marked every firing picked as needing action; its
  "none", which clears the answers, read as "needed action: none", and is
  "clear the answer". A bulk answer sent with no choice writes nothing
  (`TestBulkAnswerPicked`). The bulk bar's answer is three buttons now, not a
  select with "Save for those picked".
- The Episodes column fits where the tables did before it: a number's
  cells in the rules list a little tighter (1,070 px), the heatmap's
  totals' headers wrapping and a rule's name cut at 11 rem under 1,280
  px (1,200 px). Spanish didn't fit there before it; since bundle 66 its
  headers are a little smaller (.8 rem), single long words that can't
  break (Redisparos, Episodios), and the rules list fits from 1,280 px,
  the heatmap from 1,200; under 1,280 the rules list still scrolls in its
  box (ACCESSIBILITY.md). Hyphenated, `hyphens: auto` broke every header
  at every syllable, five lines tall, and gave the rule's column the room.
- `a11yServer` has people's verdicts (`peopleSay`: Errors' white
  firings on search said unrelated and answered no, one not white
  answered yes and moved, to look at again) and the episodes counted, so
  that `TestPagesAccessible` reads their forms, words and columns on
  every change, and `test/a11y/axe.sh` when it is run by hand; it was,
  in Chromium and WebKit, 4 languages, light and dark, at 1,280 and 320
  px: no violation.
- The bulk select's `required` is the browser's: what it says when nothing
  is picked is in the browser's language, not the page's, as every
  `required` field in serve is ("Without a script"); a message of the
  page's own needs a script. The select's first option says "pick one" in
  the page's language, and the server refuses in it too.

## Real content and real screens

The pages are held to a deployment as large and as oddly named as a real one
can be: `stress_test.go` builds one (1,200 rules, some named at 150
characters in one word or in Korean, 50 teams, one named at 64 characters,
incidents titled with a URL, 150 comments on a rule, a large diff), and
`TestStressServe` serves it for the browser checks (`LAPILLI_STRESS_SERVE`).
What it settled:

- **What people name is theirs, and may be any length.** A name is in
  `<bdi>`, which may break anywhere when it has to (`overflow-wrap:
  anywhere`); the breadcrumb, a fact and a chip may shrink (`min-width: 0`),
  and the breadcrumb's last item, the page's own name, is one line with an
  ellipsis (the title under it has all of it). A rule's name, in the rules
  list and as a title, has a place to break at each word of it (`wbr`:
  camel case, `_ . - : /`), the rule's column keeps 10rem and the team's
  is capped at 10rem.
- **Korean breaks at its spaces, everywhere.** `:lang(ko)` is `keep-all`
  at the root, not a patch on each component; Japanese is `auto-phrase`
  where the browser has it. A date in a title is one word (`.date`), and
  titles and labels are balanced, so a last line isn't a word or a digit.
- **No page is without a limit.** The rules list is a hundred rules a page
  (the most one bulk write takes), `page=` in its links only for the
  pages, its sort applied before the cut, its sums and the columns those
  of the whole list; a change of filter, order or period starts at the
  first page, and a bulk write goes back to the page it came from. A
  thread shows its latest twenty comments, the older behind a line that
  counts them. The bar's team picker, past twelve teams, lists All teams,
  the team in effect and the reader's own, the rest behind "n more teams".
- **The quick filters are one row that scrolls where they don't fit**, from
  a phone to 1,100 px, the current one in view where the browser knows
  `scroll-initial-target`; where it doesn't, each is a button of its own,
  which wraps as buttons do.
- **What is picked is seen.** A picked row has a wash and a line at its
  start. The bar for them is a wrapper (`div.bulk-bar`) that holds the background, the ring, the corner and, picked, the fixed position, with a
  transparent `fieldset` inside it that names the group and has the
  legend (a fieldset that held them drew its background from the middle of its legend), a ring in place of a
  border, and is in the page, not fixed, in a window under 480 px tall.
  Nothing between the boxes and the bar may be a container
  (`container-type`): its counters would be its own, and the bar would say
  0.
- **A drawing's words are 11 CSS px and more.** The incident timeline's axis
  is 360 units wide and never drawn narrower (its box scrolls), the hour
  chart's scale is HTML beside it, the overview's charts draw their words
  larger as the window narrows (and, where two cards a row make a chart
  small, from 641 CSS px, by the card's width), and the axis has five ticks, not eight,
  where each says a date.
- **A diff's wrapped line hangs under its text**, not under its numbers.

## What is left

Nothing of what the phases set out: the last two (the overview's table of
the weeks on a laptop's screen, a rule's header drawn by the `off`
template) went out in 0.40.1. The rules list's Team cell, the last of first
use, says how its team was found since bundle 62. New work starts from
ROADMAP.md.

Weighed and not done, in bundle 63:

- **Choosing the rules list's columns.** Without a script it is a form
  and a parameter on every link the list makes, for a list whose rows are
  71 to 97 px at 1,070 px since bundle 62; each rule's page has every
  number. It waits for someone who asks for it.
- **A register other than 해요체 in Korean.** As "Times, and Korean" says:
  a page in another register beside the rest would read worse than
  either, and the whole UI in another is a change for its readers to ask
  for.
- **Listening with a screen reader.** axe and the tests hold the pages to
  what a screen reader needs (a name for each control, a caption or a
  heading for each table, `aria-current`, text for each state); a person
  listening is still the check left to do, and the accessibility statement
  asks whoever meets a barrier to say so.

### On-call and triage flows (deep audit)

- Alert history takes a stretch of time as well as a day: `range=24h`, `range=night` (the asleep hours, the picked team's or the server's, that ended most recently; in progress ones run to now) and `range=digest` (since the week of the last posted digest ended), or `from` and `to` (`2026-11-02T22:00`, in the UI's zone, 14 days at most). The hour strip, the counts and every link carry the range; `day=` works as before. A range's strip is exactly as wide as its hours (a cell each, counted from the first whole hour by the hours that have passed, so a night the clocks go back has both 01:00 hours, the second named by its zone), and says its first hour at its left end, the one in the middle at its middle and its last at its right end, each under its own bar. Hours that were over before the ledger began to hold firings are drawn as not known, as a day's are, and a range wholly before it says so in a notice; the title gives both ends with their days. The overview's "Woken for nothing" tile links to `/firings?woken=1&from=&to=`: the firings that caught nothing and that a notification told of while people slept, by the same hours as the tile. The weekly digest holds links to the rules, the alert history and the overview of its week under `--external-url`.
- A row's verdict forms go back to the list, at the row (`#firing-ID`), with a `saved` notice (`saved=verdict`, `verdict-undone`, `real` or `real-already`, and `sfiring`, the firing's id; for `real`, `sref`, the incident written, with a View link). The words are the ledger's, never the query's: the firing's rule and start are read from it, the incident is looked up, and a firing or incident that isn't there says nothing. The notice is drawn in the row's cell with the verdict (`role="status"`), not at the top of the page; the row is washed and ringed by `tr:target` (a system colour in forced colours); where the table scrolls sideways (under 1,200 CSS px) the first cell says it again, hidden from assistive technology. The page's title says it too. The row's header (`th`) is the rule's name and, for a screen reader, its start; the controls are in the verdict's cell, where rows are as tall as they were (95 px at 1,280, 111 at 390).
- A quiet window excuses firings in Lapilli's numbers; it doesn't silence alerts. The windows page, its form and its preview say so. A rule's page and a firing's row open the form filled in: `/windows?for_rule=&for_team=&for_label=#add`. A preview of a repeating window that starts after the four weeks began runs its repeats backward over them.
- A task made from a suggestion's button (`suggested=1`) isn't made when one is open for what it is about: the reader lands on a `task-exists` notice with a link. A rule's page lists its open tasks. The assignee offers the names the ledger knows (flags, roles, past changes) and takes any text; the list has "Mine" and a due-date order. A rule's team goes to the task form as `for_team`, not as the page's `team`.
- The activity log says a change as a sentence (`changeSaid`), the data below it without empty times.
