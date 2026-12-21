# The board: a week of alerts and incidents, first on the overview

Status: accepted, 2026-12-21. Follows [The web UI and lapilli.dev renewed](ui-renewal.md)
and [lapilli serve in fewer words](serve-fewer-words.md), whose tokens and
page model it keeps.

## The problem

The overview opens on eight cards of one weight. Nothing on the first
screen says where to look, and nothing shows what happened: when an
incident was, what fired around it, which nights were noisy. At 1440 px
"What to look at" starts at 742 px; on a phone the first screen is four
cards and a half, and "What to look at" is 1,392 px down.

## What it is

Pebbles on sand, above everything else on the page: a row a day, the last
seven of them, a column an hour, a pebble where alerts fired.

- **A pebble** for each verdict the hour has: white, caught something;
  black, caught nothing; flat grey, not judged; one a quiet window excused
  is not drawn, and the hour's words say it. Three sizes: 1 firing, 2 or 3,
  4 or more. White and black have a glint and a shadow, and four outlines
  between them, so that a row reads as stones and not as a table's dots.
- **An incident** is one capsule through the hours it was on, its outline
  unbroken from the first hour to the last: blue for one caught, amber for
  one only noisy rules caught, solid red with a ✕ for one missed, drawn
  over the others.
- **The ground** is one surface with round corners. Hours of sleep (the
  settings', or the team's) are night; it turns to day and back over an
  hour's width, a sun and a moon over the two. An hour with nothing is a
  grain of sand; an hour to come, a fainter one. No grid, no frame: every
  line that stopped in the middle of something is gone. Hours no run
  backtested are "not known", never a quiet hour.
- **One sentence**, the page's largest words, and a line under it.

| The seven days | The sentence |
|---|---|
| some incident missed | "3 incidents missed" (a link to the incidents missed) |
| none missed, some caught only by noisy rules | "1 incident caught only by noisy rules" |
| all caught | "Every incident caught" |
| none written down | "No incident in these 7 days" |

  The line: "14 of 17 caught. Alerts fired 110 times: 21 caught
  something, 52 not judged." What is nought, or isn't so, is left out: no
  incidents, no first half; none not judged, no last. An incident no run
  backtested is counted as "not known", neither caught nor missed. Where
  every firing was excused, "No alert fired outside quiet windows."; where
  some hour isn't known, "No alert fired in the hours backtested."; and with
  the server behind, "No incident in the hours read so far".

  The sentence's count links to its incident, or, for more than one, to the
  incidents list of the same 7 days (`/incidents?days=7`), whatever the
  period in the page's URL.

An hour with something in it is a link: to the incident that was on (the
worse of several), or to the hour's firings (`/firings?from=&to=`), with the
team picked. A bubble over it says its day, hour, firings by
verdict and incidents, which are its accessible name too. A time the clocks
have twice is in the link with its offset. Incidents of a kind that meet are
one capsule; the hour says how many. An hour with nothing but excused
firings has a pebble's dashed outline.

An hour that is over and empty is drawn as a dash, not known, before the
first backtest and, once the server is behind (as the overview's notice has
it), after what its last run read.

## Motion

As lapilli.dev's ([small motions](site-scenes.md#small-motions)): CSS
alone, inside `prefers-reduced-motion: no-preference`, none that loops,
and nothing waits on it to be read or clicked.

| When | What | Why |
|---|---|---|
| the page opens | the pebbles fall, the first hours first, and land with a small bounce; the capsules open; the missed glow once. 1.8 s in all, the last pebble down by 1.1 s | lapilli are what a volcano lets fall; it reads left to right, as the week did |
| the page opens | the sentence's numbers count up, where `attr()` takes a type and `@property` is there; elsewhere they are simply there | they are counts |
| the pointer, or focus, on an hour | its pebbles lift and part, their shadow falls away, the ones beside lean off, the bubble pops, the day and the hour darken | a pebble picked up; it says which hour |
| a press | the pebble goes down | |
| the pointer on a legend's entry, the pointer or focus on the sentence's link | that kind stays and the rest fades | the sentence points at its evidence |

A hover or a press is a transition, so it turns round where it is; the
fall and the glow are keyframes. An hour's box never moves, only what is
in it.

## What is counted

The seven days are today and the six before it, in the ledger's timezone,
from the first's midnight to now. Everything is judged as the page's other
numbers judge it: a firing's verdict by the record that judges its rule's
numbers, an incident's state against everyone's rules, a team picked taking
its rules and its incidents. The board's firings, caught, nothing and not
judged are those `GET /api/v1/report` gives for the same span, and a test
holds them to it. Impact windows nobody has decided aren't drawn unless
they count. An incident is counted if it was on in the seven days, so that
the sentence says what the board draws: one begun before them is drawn from
their first hour, its capsule open at that end, and counted; one with no end
lasts as the verdict takes it. (The report counts one by when it started.)

An hour is night when its middle is asleep by the settings (the team's,
for a team with hours of its own), taken over today's clock. No hours of
sleep set, no night.

## The page around it

Two parts, each with its own span, said in its heading, so that two counts
of incidents never stand side by side without saying of when:

1. **The last 7 days** (h1): the board, then "What to look at", three
   items and the rest in a disclosure.
2. **The week of DATE** (h2): the headline, the four main cards, the four
   smaller ones in a disclosure, "Where the noise is" with six rules and
   the rest in a disclosure, the twelve weeks, tasks and outcomes.

Nothing the page says today is deleted.

## Phone

Under 768 px the board turns: a column a day, an hour a row, 26 px each.
Narrowed instead, on a phone an hour would be 13 px wide, under the 24 px a target needs
(WCAG 2.5.8). The markup is the same list; the stylesheet places each hour
by its class on one axis or the other.

## Accessibility

- A list of seven days, each a list of its hours. A link before the board
  passes over it, and a table under it, in a disclosure, says the same.
- Never colour alone: white, black and grey pebbles differ in lightness,
  edge and glint; a missed incident has a ✕ in
  its first hour of each day, on the capsule's shoulder where a pebble has
  the hour. In forced colours the kinds differ by their outline.
- Every pebble's edge and every capsule's outline is 3.3:1 or more on
  each ground it can lie on (sand, sunrise, night, another capsule), in
  light and in dark; in dark a black pebble has a light rim for it.
- The bubble shows on focus too, and holds nothing the name doesn't.
- No script and no inline style, as the Content-Security-Policy has it.

## Bounds

At most 168 hours, whatever the number of firings: the ledger groups them
by rule, quarter of an hour and verdict in one read, kept until a firing
changes, and the page holds a link an hour. An hour is the ledger's
timezone's; one the clocks repeat holds both, and one they skip is empty,
a capsule going on through it. Where the clocks go back at a quarter to the
hour (Chatham), an hour comes in two parts, and its link opens what is
between them too.

## Weighed against

- **A dot a firing, or a mark at its minute.** On the demo's week, 160
  firings, they overlap; at ten times that they are a smear, and no target
  is 24 px.
- **The last whole week, as the cards have it.** Seldom what someone
  opening the page on a Thursday asks; on a Monday the week so far is
  empty.
- **A go board**, lines and flat stones. Drawn first: exact, and stiff. A
  band's top and bottom rules and the hours to come cut the surface where
  nothing ends.
- **A number on each stone.** Half the stones would have one. The size
  says enough, the link the rest.

## Measured on the design

The demo ledger, the product's stylesheet, before and after: 2,993 → 3,093
px at 1440, 4,842 → 4,859 px at 390, with the board added; axe (WCAG 2.2
AA and best practice) finds nothing at 1440 and 390, light and dark.

## Left for later

- What is firing now, said over the board only when what fires together
  has mostly been real before.
- The same board after a proposed change: the stones that would go.
