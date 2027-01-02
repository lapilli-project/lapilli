# A designed look for lapilli serve and lapilli.dev

Status: proposed. One pass over both: the web UI of `lapilli serve` and
the site at lapilli.dev. What each page shows and does stays as it is;
how it looks, and where things sit on the page, change.

## Why

Three reviews of the web UI, one screen at a time, fixed what was wrong
on each screen. What is left comes from how the pages grew: a card gained
a sentence each time a number needed explaining, a page gained a section
each time there was more to show. The result works, and looks assembled
rather than designed:

- The overview is 3,764 px tall at 1440 px wide and 5,732 px on a phone,
  in eleven sections; three weekly charts and a weekly table show the
  same twelve weeks.
- A metric card holds a number, two to four sentences, an underlined link
  and a sparkline, each at a different height from its neighbour's.
- Scope controls (team, period) sit above the page title, and on the rules
  list three disclosures and a sentence come before the table, which
  starts halfway down the first screen.
- The rule page shows one kind of number two ways: five cards, then three
  bare numbers under them.
- A proposal's state is at the top and the decision (approve, make it a
  task, drop) at the bottom, 1,300 px down.
- Fifteen font sizes are in use (12, 12.24, 12.8, 12.96 and 13 px among
  them) and thirteen breakpoints.
- The sidebar lists nineteen pages at one weight.
- The site's front page says everything at once: eighteen feature cards,
  a forty-line report, four ways to install, and the call for maintainers,
  in one long scroll.

## What stays

- `lapilli serve` runs no scripts. Its Content-Security-Policy stays
  `default-src 'none'; style-src 'self'`: everything here is HTML and one
  stylesheet. Every new technique below works without a script and is
  progressive: a browser without it gets today's behaviour.
- Four languages. Korean and Spanish run longer than English; every layout
  is checked in all four.
- WCAG 2.2 AA as the target, and the tests that hold contrast, structure
  and focus (`internal/serve/a11y_test.go` and the others that read
  `static/lapilli.css`, `test/a11y`). A change that makes one fail changes
  the design, not the test, unless the test pins the old markup rather
  than a behaviour.
- The palette (cream and olive, the five status colours ok, warn, bad,
  info, unknown from v0.45.0) and Heebo. This is a better-made Lapilli,
  not a new brand.
- The site: `/cmd/lapilli/` (the `go install` path), the section ids in
  every language (`pages.yml` checks each translation has the English
  page's), and the facts on the page.

## References

- Linear, [How we redesigned the Linear UI (part II)](https://linear.app/now/how-we-redesigned-the-linear-ui)
  (2024) and its [UI refresh](https://linear.app/changelog/2026-03-12-ui-refresh)
  (2026). Borrowed: themes generated from a few variables (they went
  from 98 to three), headers, navigation and view controls made the same
  on every page, a sidebar one step dimmer so the content stands forward,
  a display cut for headings. Not borrowed: an app shell built on
  scripts, and the dark, glossy look many sites have copied from it.
- [incident.io](https://incident.io), the same people as Lapilli's users.
  Borrowed: the product itself in the first screen, and proof placed
  right after the promise. Not borrowed: logo walls and case-study videos;
  Lapilli has one maintainer and no customers to show, so its proof is a
  number it can stand behind (all 71 rules of a production Grafana
  replayed, and 177 firings of its noisiest rule found, the count its team
  had made by hand) and releases anyone can verify.
- WebKit, [Two lines of Cross-Document View Transitions code](https://webkit.org/?p=16967)
  (2025): `@view-transition { navigation: auto; }` crossfades one page
  into the next with no script, in Safari 18.2, Chrome 126 and Edge 126,
  and does nothing elsewhere.

Taken together: modern here means consistent, calm and exact, and made
with what the platform now does natively, not more decoration.

## Tokens (`internal/serve/static/lapilli.css`, owner)

`lapilli.css` owns the tokens. The site copies the `:root` values it uses
into `site/_layouts/default.html`, with a comment naming the source; when
one changes, both change in the same pull request.

Type, on a 4 px grid, sizes in `rem`:

| Token | Size | Line height | Use |
|---|---|---|---|
| `--fs-xs` | .75rem (12 px) | 1.35 | badges, chart axes, footnotes. Nothing smaller anywhere |
| `--fs-s` | .875rem (14 px) | 1.5 | body text, table cells, controls |
| `--fs-m` | 1rem (16 px) | 1.5 | lede, card titles |
| `--fs-l` | 1.25rem (20 px) | 1.35 | h3, summary sentence |
| `--fs-xl` | 1.5rem (24 px) | 1.25 | h2 |
| `--fs-2xl` | 1.875rem (30 px) | 1.15 | page title (h1), metric values |
| `--fs-3xl` | 2.25rem (36 px) | 1.1 | overview week title |

- Weights: 400 text, 500 labels and links in UI, 600 headings and metric
  values. Nothing at 700.
- Headings from `--fs-xl` up: `letter-spacing: -0.02em`. Group labels in
  capitals: `.06em`.
- Every number in a table, a card or a chart label:
  `font-variant-numeric: tabular-nums`.
- `text-wrap: balance` on h1 to h3, `text-wrap: pretty` on paragraphs.
- No other `font-size` values, except one with a comment saying what
  would break without it (the tables "fitted at a laptop's width" stay).

Space: `--sp-1` to `--sp-8` stay (4 to 32 px). Add `--sp-10` (2.5rem) and
`--sp-12` (3rem) for space between page sections.

Surfaces, one means each (border, or elevation, or fill; never two at
rest):

- Page: `--bg`. Sidebar: a new `--bg-nav`, one step dimmer than `--bg` in
  light and in dark, its inactive items in `--dim` and their hover in
  `--ink`, each pair holding AA contrast.
- Card: `--card` fill with a 1 px `--line-ui` border, no shadow at rest. A
  card that is a link lifts on hover: `--line-strong` border, `--shadow-1`,
  `translateY(-1px)`.
- Table: no outer border; rows apart by 1 px `--line`; the header row
  sticks (`position: sticky; top: 0`) on its own fill.
- Popover, menu, dialog: `--card` with `--shadow-2` and no border.

Motion, all inside `@media (prefers-reduced-motion: no-preference)`:

- `--dur-1: 120ms` (hover, press), `--dur-2: 180ms` (open, close),
  `--dur-3: 260ms` (page). `--ease: cubic-bezier(.2, .7, .2, 1)`.
- `@view-transition { navigation: auto; }`: pages crossfade; the sidebar
  and the top bar carry `view-transition-name` so they hold still while
  the content changes.
- Disclosures open smoothly where supported: `interpolate-size:
  allow-keywords` and a transition on `details::details-content`.

Breakpoints: three, in this order of preference: phone below 600 px,
tablet below 960 px, wide from 1200 px. Keep another only where a test or
a comment explains why.

Controls: one height (`--control-h`), one radius (`--r-control`), three
kinds of button: primary (accent fill), secondary (outline), quiet (text
only). One focus ring everywhere: 2 px `--accent` outline at 2 px offset
on `:focus-visible`. `accent-color: var(--accent)` for checkboxes and
radios. Links in running text are underlined (1 px, 3 px offset); links
that are a card, a row or a menu item are not, and underline on hover.

Badges: one shape (pill, `--fs-xs`, weight 500, 1 px border), and one
colour per meaning, taken from the five statuses: bad for a broken
expectation, warn for noisy or something to check, info for a proposal,
unknown for no record, and a neutral outline for hints that are actions
(`± tune`), not states.

## lapilli serve

### Every page: one page head

In this order, in the markup as on the screen (so focus order is reading
order):

1. The top bar as now: breadcrumbs, then search and language at the right.
2. The title row: the h1, its badges beside it, and at the right of the
   same row the page's scope (team, period). On a phone the scope wraps
   under the title.
3. One line under it, in `--dim`, saying what the page is for, if the page
   has one.
4. The page's actions, primary first.
5. The page's explanations ("How it works", "What the badges mean") as a
   row of small disclosure pills, closed. They stay `<details>`, so they
   read without CSS, but take one line together instead of one each.

### Metric cards

The overview's and the rule page's cards become one component with fixed
slots: label, value, change from before (an arrow and the status colour:
better ok, worse bad), sparkline (a fixed 32 px slot), and a note of at
most two lines. Cards in a row share their rows with `grid-template-rows:
subgrid`, so labels, values and sparklines line up across the row whatever
the text. A card's one link stretches over the whole card (a positioned
`::after`); the visible underlined link goes. A card with a second link
keeps that one above the stretched one.

On the rule page, the three bare numbers under the cards (episodes,
episodes that caught something, precision by episodes) become the second
line of the cards they belong to.

### Overview

From the top: title and scope; the summary sentence at `--fs-l`; the four
main cards and the four smaller ones; "What to look at"; "Where the noise
is". The three weekly charts become small multiples in one row (three
across from 1200 px, one under another below), and the "By week" table
goes into a closed disclosure under them. Open tasks and outcomes become
two link cards at the end. The "Set up" notice becomes a one-line callout
in the info colour, not a card. Aim: under 2,600 px at 1440, under 4,000 px
on a phone.

### Rules list

The filters, the disclosure pills and "pick rules to act on several at
once" fit in a toolbar of at most two lines; the table starts within
360 px of the title. The rule cell holds the name and at most two badges in
priority order (bad, warn, info); the suggestion (`→ "for" 2m → 30m …`)
stays as one line under the name, cut with an ellipsis, its whole text in
the details. Numbers are right-aligned. The "12 weeks" header says only
that; its scale goes into the badges' explanation.

### A proposal

The decision moves up: under the title and its line of facts, a bar with
the state and Approve, Make it a task and Drop. From 1200 px the page is
two columns: the change and its backtest on the left, the decision,
history and comments on the right, sticky. Below 1200 px the decision bar
comes first and the rest follows.

### Sidebar

On `--bg-nav`, one step dimmer. Monitoring and Improve stay open. The
nine pages under Administration go in a disclosure, open when the page
shown is one of them. Names and groups don't change (v0.46.0).

### Phone

Not the desktop made narrow. Metric cards go one to a row, label and value
on one line with the change at the right and the note under them; cards
size by their container (`container-type: inline-size`), not the window.
Charts and the weekly table close into disclosures.

### As built

Where the first version differs from the above:

- The overview is 3,121 px at 1440 (it was 3,764) and 5,217 px at 390 (it
  was 5,732), over the aim: "What to look at" and "Where the noise is" are
  the page's content and stay as they are.
- A rule's cell keeps every badge it has; at most two would hide what the
  tests require each row to say.
- A card says its change in words and the status colour, with no arrow:
  which way is better is the words', not the stylesheet's.
- A proposal's decision is a card, first, rather than a bar; from 1200 px
  it is the right-hand column, sticky. Dropping is a closed disclosure
  under it.
- On a phone the charts stay open; the weekly table is a disclosure at
  every width.
- Tables keep their header in place rather than sticky: a table that
  scrolls sideways in its box can't also hold its header to the page.

### Checks

- `go test ./internal/serve/` passes, the accessibility tests included.
- `test/screenshots/shots.sh --local` makes the docs' screenshots again
  (`assets/serve-*.png`).
- Before and after, the pages in the review (33 screens: 1440 light, 390,
  1440 dark), in English and Korean.

## lapilli.dev

### What it is for

A first-time visitor who is on call should feel, within the first screen,
that this is a carefully made tool that already understands the page that
woke them for nothing, and go to `lapilli demo`. The facts stay; fewer
words stand in their way. The stones are the only ornament. It is built
with today's CSS, no framework, in four languages.

### The journey

1. Recognition (the first screen): the question, and their own night in
   it. They feel understood.
2. Proof (right after): one number the project stands behind, said
   plainly. They feel it is real.
3. Understanding (the three questions): what Lapilli answers. They feel
   it is for them.
4. Seeing it (the report): a real report, stones coloured. They want to
   run it. This is the hinge.
5. Depth (serve, how it judges, where it works, what it starts from):
   they check it fits.
6. Trust, install, join: they act.

### Sections, top to bottom

The ids stay, and keep one order in all four languages.

1. **First screen.** The tag line (licence, latest release). The question
   as a display heading. The lede. Get started (primary), Read the docs,
   Help build it. The two install lines in a terminal block. The overview
   screenshot in a frame (12 px radius, hairline border, a soft layered
   shadow), light and dark as now. Anchor: incident.io's product-first
   hero.
2. **Proof.** The four facts (reads, runs, keeps, changes) as four short
   columns, then the check against a production Grafana with its numbers
   large: 71 rules, 177 firings, the same as the team's own count. No
   logos. Anchor: incident.io's proof after the promise, kept to what is
   true here.
3. **`#the-alert-fired-then-what`.** The three questions as three cards,
   each led by a stone (○ caught, ● nothing, ◐ a change).
4. **`#once-lapilli-verdict`.** The hinge (below). Then `--compare` and
   `--expect`, `--check-replay`, and `--check-content` with `--redact` as
   three short columns instead of three paragraphs.
5. **`#every-hour-lapilli-serve`.** The two screenshots, then the
   eighteen feature cards as four groups (see, record, act, run), each a
   tile with its features as a list of name and one line. The text of each
   feature stays; only the grouping and four group names are new.
6. **`#how-it-judges`.** The four definitions as a two-by-two grid, each
   with its stone.
7. **`#works-where-your-alerts-are`.** The paragraph, and the names it
   lists as a row of chips (names aren't translated).
8. **`#start-from-what-you-have`.** The six cards, restyled as the feature
   tiles are.
9. **`#built-to-be-trusted`.** The five points as a two-column checklist.
10. **`#help-build-it`.** The links as link cards; "the most useful report"
    as a callout.
11. **`#install`.** The four ways as four terminal cards, two by two.
12. **`#the-name`.** The Ovid lines, larger and centred, as the close.

### The hinge: the report

The forty-line report is where a visitor sees their own nights counted
(`● NOTHING 118`). It gets the most care: a terminal block with a quiet
title line (`lapilli verdict`, no window dots), the stones coloured (○ in
the ok colour, ● in ink), the noisiest row on a warn wash, and a caption:
one week of a small shop's alerts, and `lapilli demo` makes this on your
own machine. The first table shows; the rest of the report is in a
disclosure, "The whole report".

### Finish

- Tone: precise and calm. Nothing added contradicts that.
- Type: the h1 at `clamp(2.5rem, 1.6rem + 3.2vw, 4rem)`, line height 1.05,
  weight 600, `-0.03em`; h2 at `--fs-2xl` with a small kicker above it in
  capitals (`--fs-xs`, `.08em`, `--dim`); body at 1.0625rem, line height
  1.65, at most 68 characters wide. Three levels at least on every
  section.
- Space: sections `clamp(4rem, 8vw, 7.5rem)` apart; inside a section,
  `--sp-6`.
- Surfaces: one surface for the page. The serve half (sections 5 to 8) on
  a faint panel band so the product half reads as one. One gradient only:
  a faint olive wash behind the first screen
  (`color-mix(in oklch, var(--accent) 8%, transparent)`). Since
  [one-scale.md](one-scale.md) the first screen is navy, with no gradient.
- Motion: the same `@view-transition` as serve, here between the front
  page and the docs. Sections rise 12 px and fade in as they enter
  (`animation-timeline: view()`, under `@supports` and only without
  reduced motion). Cards lift 1 px on hover.
- Signature: a strip of stones under the heading of the first screen,
  twelve of them, most black and two white, a week's ledger at a glance;
  where scroll-driven animation is supported they settle in one by one as
  the page opens, and without it, or with reduced motion, they are simply
  there. The strip is decorative (`aria-hidden`). The same stones are the
  list markers and the section kickers' mark, and nothing else decorates
  the page.

### Checks

- The CI for the site (`pages.yml`): the ids in every language, axe on the
  built pages (`test/a11y/site.mjs`).
- Screenshots at 1440 and 390, light and dark, in English and Korean.

## Order

1. Tokens in `lapilli.css`, and their copy in the site.
2. serve: the page head, the metric card, the sidebar, then the overview,
   the rules list, the rule page, the proposal, the phone.
3. The site, section by section.
4. The docs' screenshots again, and the site's images.
