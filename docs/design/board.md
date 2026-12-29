# The board: a week of alerts and incidents, first on the overview

Status: accepted, 2026-12-21. Follows [The web UI and lapilli.dev renewed](ui-renewal.md)
and [lapilli serve in fewer words](serve-fewer-words.md), whose tokens and
page model it keeps. The look was calmed and an hour made to open where it is
on 2026-12-22: glints, leaning shapes, the fall and an orange dawn read as a
toy, and a link that left the page read as nothing happening. Drawn flat, it
was dull: the light, the shadow and the sizes were kept.

Since [One week on one scale](one-scale.md) the board is under More on the
overview, closed unless an incident on it was missed after the week shown.

## The problem

The overview opens on eight cards of one weight. Nothing on the first
screen says where to look, and nothing shows what happened: when an
incident was, what fired around it, which nights were noisy. At 1440 px
"What to look at" starts at 742 px; on a phone the first screen is four
cards and a half, and "What to look at" is 1,392 px down.

## What it is

Stones on a pale ground, above everything else on the page: a row a day, the last
seven of them, a column an hour, a pebble where alerts fired.

- **A pebble** for each verdict the hour has: white, caught something;
  black, caught nothing; flat grey, not judged. What a quiet window
  excused is in the hour's words, and drawn, as a dashed outline, only
  where the hour has nothing else. Three sizes: 1 firing, 2 or 3, 4 or
  more. They are round, of one shape and lit from one side, with a
  short shadow: 10, 16 and 24 px across, so that the hours that rang most are
  seen first.
- **An incident** is one capsule through the hours it was on, its outline
  unbroken from the first hour to the last: blue for one caught, amber for
  one only noisy rules caught, solid red with a ✕ for one missed, drawn
  over the others.
- **The ground** is one surface with round corners. Hours of sleep (the
  settings', or the team's) are night, a pale grey; it turns to day and back
  over an hour's width, straight from one to the other, a sun and a moon over
  the two. Blue is left to the incidents caught. An hour with nothing is a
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

  Where the page's heading counts the same incidents missed, and names and
  links them, that sentence isn't said a second time: the line alone is.
  It is said when the heading's count is another, with some of last week's
  over before the seven days.

An hour with something in it is a button, and opens a pop-up by it: its day
and hour, its firings by verdict (or "No alert fired."), up to three
incidents that were on, the worse first, up to five rules that fired, the
most firings first, how many more there are of either, and the hour in the
alert history (`/firings?from=&to=`), each a link, with the team picked. It
is the browser's own popover: Escape, a press outside or its ✕ closes it. It
is by its hour where the browser has anchor positioning, and in the middle of
the window elsewhere; a browser with no popover has the table under the board,
whose hours are links. A bubble over the hour, on hover or focus, says its
day, hour, firings by verdict and incidents, which are its accessible name
too. A time the clocks
have twice is in the link with its offset. Incidents of a kind that meet are
one capsule; the hour says how many.

An hour that is over and empty is drawn as a dash, not known, before the
first backtest and, once the server is behind (as the overview's notice has
it), after what its last run read.

## What the board says to do

Stones on sand say when, and how much; they don't say what to do. Under
the board, three lines do: each a pattern the hours' firings make, what
it is, and the fix. A pattern is counted from the firings already read for
the board, a rule and a quarter of an hour at a time, and nothing else.

| Pattern | Found when | What it is | What to do |
|---|---|---|---|
| **The same rule, again and again** | one rule's firings, each within 90 minutes of the one before, 5 or more, over an hour or more | one problem: if most of them fired again soon after the last resolved (`refired`), one alert on and off | fix what fires it; until then, `keep_firing_for` holds it as one alert, or, where it isn't one alert firing again, its alerts grouped into one notification |
| **Many rules at once** | 30 minutes where three times the week's usual number of rules for 30 minutes fired, or more, and 3 or more; those that meet or touch are one; 5 firings or more | one problem's alerts: an incident's, where one was on then | one notification for it: grouped (`group_by`), or the rest inhibited by the rule nearest the cause (`inhibit_rules`); with no incident written down, write it down if it was one |
| **Every day at the same hour** | one rule firing in the same hour of the clock on 5 or more of the 7 days, of a rule judged; a rule's hours are one pattern ("00:00, 03:00, 06:00") | something scheduled: a job, or a check that alerts get through | a check, left out of judging (`judged: false`); a job, a quiet window over that hour |

- **Which three.** The patterns with the most firings first; one with more
  than half its firings in one shown above is left out. Three are shown, up
  to three more behind "Show 3 more patterns". A line above them says how
  many of the firings they hold: "Of 188 firings, 32 are in these
  patterns." What is in none is not made to fit one.
- **What each line says.** The rule (or how many rules), the times, how
  many firings: "IndexerCrashLooping fired 17 times, Fri 19:00 to Sat
  07:15." Then what it is, then what to do, in a sentence each. Where last
  week's backtest has a longer `for` for one of its rules, that too: "Last
  week's backtest: CheckoutLatencyP99 with for 2m → 30m fired 41 → 9, still
  catching 2." For a run most of which fired again soon after resolving, a
  `keep_firing_for` of last week's digest is said in its place: "Last
  week's backtest: IndexerCrashLooping with keep_firing_for 0s → 30m fired
  17 → 3, still catching 1." (A digest that hasn't run since leaves it out:
  an older week's is not last week's.) A pile-up's incident is the one it overlaps
  most, any team's, so that the line never says none was written down when
  another team's was. Each line links to what it says: the rule's firings
  over the span, the incident, the hour's firings; and, for a reader who may write,
  to what to do: the incident form filled in with the span, the quiet window
  form with the rule.
- **On the board.** Each shown pattern's first hour has its number, a pin
  over the hour; where another pattern's pin is there already, its next
  hour. The pointer on a line, or focus in it, keeps its hours and
  fades the rest, as a legend's entry does. The hours stay whole: an hour
  shared with other rules keeps all its stones.
- **Counted as the board counts.** Over the board's 7 days, of the team
  picked, without the firings a quiet window excused. The week's usual for
  30 minutes is the mean number of rules firing in each 30 minutes of the
  hours gone by, so that on a ledger busy all week a pile-up is a pile-up
  of it, not every half hour. A rule judged by nothing (`judged: false`)
  fires every day at its hour with nothing left to do, and isn't said.
- **No script.** The links and the classes are drawn by the server; the
  fading is `:has()`.

## Motion

Little, and nothing falls, turns or bounces: a page read every morning isn't
an entrance. CSS alone, inside `prefers-reduced-motion: no-preference`.

| When | What |
|---|---|
| the page opens | the stones and capsules fade in where they lie, the first hours first, in 0.4 s |
| the pointer, or focus, on an hour | its stones rise 2 px and their shadow deepens, the ones beside stay; the hour is shaded, its bubble fades in, its day and hour darken |
| an hour is opened | its pop-up fades in, and the hour keeps a ring while it is open |
| the pointer on a legend's entry, the pointer or focus on the sentence's link | that kind stays and the rest fades: the sentence points at its evidence |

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

The overview says, in this order ([fix-first.md](fix-first.md)): a sentence
and the status cards of the week of DATE; what to fix first; **the last 7
days** (the board); what the changes did; and under More, each in a closed
disclosure, the week's other figures with its headline, "Where the noise
is", the twelve weeks, tasks and outcomes. Each part says its own span in
its heading, so that two counts of incidents never stand side by side
without saying of when.

Nothing the page says is deleted.

## Phone

Under 768 px the board turns: a column a day, an hour a row, 26 px each.
Narrowed instead, on a phone an hour would be 13 px wide, under the 24 px
a target needs (WCAG 2.5.8). The markup is the same list; the stylesheet
places each hour by its class on one axis or the other.

## Accessibility

- A list of seven days, each a list of its hours. A link before the board
  passes over it, and a table under it, in a disclosure, says the same.
- Never colour alone: white, black and grey pebbles differ in lightness,
  and edge; a missed incident has a ✕ in its first hour of each day,
  on the capsule's shoulder where a pebble has the hour. In forced colours
  the kinds differ by their outline.
- Every pebble's edge and every capsule's outline is 3.3:1 or more on
  each ground it can lie on (day, night, between them, another capsule), in
  light and in dark; in dark a black pebble has a light rim for it.
- An hour is a button that says whether it is open; its pop-up is a dialog
  named by its hour, next in the order of focus, and closing it gives the
  focus back.
- The bubble shows on focus too, and holds nothing the name doesn't.
- No script and no inline style, as the Content-Security-Policy has it.

## Bounds

At most 168 hours, whatever the number of firings: the ledger groups them
by rule, quarter of an hour and verdict in one read, kept until a firing
changes, and the page holds a button and a pop-up an hour. An hour is the ledger's
timezone's; one the clocks repeat holds both, and one they skip is empty,
a capsule going on through it. Where the clocks go back at a quarter to the
hour (Chatham), an hour comes in two parts, and its link opens what is
between them too.

## Weighed against

- **A dot a firing, or a mark at its minute.** On the demo's week, 188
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
- The same board after a proposed change: the stones that would go. A
  suggestion keeps how many firings a longer `for` leaves, not which.
