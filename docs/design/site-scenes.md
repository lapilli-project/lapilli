# lapilli.dev in scenes

Status: accepted, 2026-12-14. Follows [The web UI and lapilli.dev renewed](ui-renewal.md).

## The problem

The renewal gave the front page a look, but each part of it still reads like
the docs. Words on the English front page, by section, before this change:

| Section | Words |
|---|---:|
| hero | 99 |
| proof | 134 |
| The alert fired. Then what? | 144 |
| Once: `lapilli verdict` | 269 |
| Every hour: `lapilli serve` | 905 |
| How it judges | 244 |
| Works where your alerts are | 123 |
| Start from what you have | 217 |
| Built to be trusted | 256 |
| Help build it | 164 |
| Install | 78 |
| The name | 68 |
| **All** | **2,701** |

A visitor scrolls past screens of sentences and sees the product twice.

## The rule

Each section is a scene, and a scene says one thing. What carries it is a
picture: the product's own screens, the report as it prints, a diagram, or
an icon beside a few words. The sentences that explained it stay in the docs,
one link away.

- A scene's own text: at most 25 words, then cards.
- A card: a title and at most 16 words. A capability: a title of at most four words and a line of at most seven.
- The whole front page: at most 1,000 words in English. The serve scene: at most 260.
- Nothing is lost: what a scene stops saying is on the docs page it links to.
- Korean, Japanese and Spanish say the same, scene for scene, and keep their terms (in Korean 알림, 정탐률, 백테스트).

## The scenes

The section ids stay, so links into the page still land.

| # | Scene (id) | Says | Carried by |
|---|---|---|---|
| 1 | hero | Lapilli judges each firing against what went wrong | the twelve stones, the install lines, the overview in a window that flattens as it scrolls |
| 2 | `proof` | It works from what you have, and was checked on real alerts | four icon facts; 71 and 177 large |
| 3 | `the-alert-fired-then-what` | Three questions an alert leaves | three cards, a stone each |
| 4 | `once-lapilli-verdict` | One command gives the report | the report printing line by line; three flags as icon cards |
| 5 | `every-hour-lapilli-serve` | A ledger teams act on | a sticky tour: the rules list, a rule's page and a change with its backtest; then See, Record, Act, Run as icon grids |
| 6 | `how-it-judges` | A firing catches an incident when it starts shortly before or during it | a diagram: an incident drawn as a band, firings landing as stones |
| 7 | `works-where-your-alerts-are` | Any Prometheus-compatible API, and a cloud's own alarms | two rows of names that drift apart as the page scrolls |
| 8 | `start-from-what-you-have` | Nothing moves first | six icon tiles |
| 9 | `built-to-be-trusted` | It reads by default, and its releases are checked | five icon lines |
| 10 | `help-build-it` | One maintainer, looking for more | icon cards, the callout |
| 11 | `install` | Four ways in | four cards, an icon each |
| 12 | `the-name` | Why stones | Ovid, and the stones settling as the page ends |

The hinge is scene 5: the product seen working, one screen at a time.

## Pictures

- **Icons** are [Lucide](https://lucide.dev) 1.91.0, under the ISC License
  (some from Feather, under MIT), copied into `site/_includes/icons/` as
  inline SVG: no request, no script, colour from the text. Each shape has
  `pathLength="1"` so it can draw itself. The licence is served at
  `/LICENSE-Lucide.txt` and named in the footer, as Heebo's is.
- **The product's screens** are the screenshots `test/screenshots` takes
  from the demo ledger, light and dark. `serve-proposal.png` is new: the
  change and its backtest on a proposal's page, at twice the pixels.
- **The diagram** in scene 6 is drawn in SVG with no words in it, so it is
  one file for every language; a legend under it says what each mark is.

## Motion

Motion is in CSS only, inside `prefers-reduced-motion: no-preference` and
`@supports (animation-timeline: view())`. Without either, every element is
simply where it ends: nothing waits on motion to be seen. It follows the
scroll, so nothing moves by itself (WCAG 2.2.2).

| Where | What |
|---|---|
| hero | the stones settle; the overview tilts back to flat as it scrolls up |
| every icon | it draws itself as it comes into view: the one detail on every scene |
| cards, tiles, lines | each rises 12px into place as it comes into view |
| the report | its lines print one after another |
| the serve tour | on a wide screen, a screen stays in place while the steps scroll past it, each step bringing its own |
| the diagram | the incident's band opens, then the firings land and take their colour |
| the names | the two rows drift in opposite directions |
| the name | the stones settle into the line |

On a narrow screen, with less motion, or in a browser without scroll-driven
animation, the tour is a list: each step with its screen under it.

## As built

- Words on the front page: English 2,701 → 986 (the serve scene 905 → 200), Korean 2,193 → 875, Japanese 3,447 → 1,287, Spanish 3,094 → 1,133 (Japanese counted as characters over two).
- Every capability under See, Record, Act and Run links to the docs section that has what it no longer says.
- Without scroll-driven animation, a wide screen shows each tour step as a row: its words beside its screen.
- The diagram's black stone is the page's `--black`, grey in dark, as the stones under the first heading are.
- Page height at 1440 px wide, with less motion: 11,127 → 12,979 px; at 390: 17,715 → 15,696. Fewer words, more room around each scene.

## Checks

- `test/a11y/site.mjs`: WCAG 2.2 AA in light and dark, and nothing scrolls sideways at 320 CSS px.
- Screenshots of the front page at 1440 and 390 in all four languages, with and without motion.
- Words counted per scene against the budgets above.
