# lapilli serve in fewer words

Status: accepted, 2026-12-14. Follows [The web UI and lapilli.dev renewed](ui-renewal.md)
and [lapilli.dev in scenes](site-scenes.md).

## The problem

The renewal gave the pages one head, one set of cards and one sidebar. They
still open with paragraphs. Measured on the demo ledger at 1440 px, the
words outside tables, code and closed disclosures, and the paragraphs of
14 words or more shown at once:

| Page | Words | Long paragraphs | The longest, at the top |
|---|---:|---:|---|
| Goals | 382 | 6 | the empty state's explanation and an example of `--config` |
| Outcomes | 375 | 7 | 42 words on how a change is predicted, 34 on incidents |
| Overview | 357 | 4 | |
| A rule | 318 | 6 | |
| Settings | 215 | 6 | a 35-word lede |
| Quiet windows | 194 | 5 | the form to add one, open under the list |
| Marked windows | 178 | 4 | |
| Administration | 174 | 7 | eight cards of one or two sentences |
| Roles | 156 | 2 | two paragraphs of 72 and 71 words |
| Teams | 139 | 3 | 45 and 41 words |

Two causes: an explanation was written where the question came up, at the
top of the page, and a page that lets you add something shows the whole
form under its list.

## The rule

A page opens with its answer: the numbers, the list, the chart. Prose says
what the page is in one line; how it works is one click away, never gone.

- A page's lede: one sentence, at most 16 words. The rest moves into the
  page's "How it works" (made where there is none).
- Shown at once, outside "How it works": no paragraph over 25 words.
- A form to add something is on the page only when asked for: a
  `<details id="add" class="add" open>`, whose summary closes it. It is
  there by itself when the form comes back with an error, or when the page
  has nothing yet; otherwise the add button at the top is the one way to it,
  so the page doesn't say "Add a team" twice.
- An empty state: the page's icon, a title, one line, the action. An
  example of `--config` is a disclosure of its own.
- Nothing a page says is deleted: it moves, and the tests that read it
  still find it.

The ten pages above: their words shown at once at most 60% of today's.

## Icons

[Lucide](https://lucide.dev) 1.91.0 (ISC), the icons lapilli.dev uses,
embedded in the binary and written inline, so the Content-Security-Policy
stays `default-src 'none'; style-src 'self'`. Each is decorative
(`aria-hidden`); its words carry the meaning.

- **The sidebar:** each page its icon, the same one on its empty state and
  on its card under Administration.
- **Administration's cards:** the icon, the name, at most eight words, and
  what is wrong there.
- **Empty states:** the page's icon, larger, on a soft disc.

Status keeps its symbols and colours (ok, warn, bad, info, unknown).

## Motion

None on scroll: this is a tool used all day. A disclosure opens smoothly,
as it does now, and only for someone who hasn't asked for less motion.

## As built

Measured on the demo ledger at 1440 px, before (1571597b) and after, the
same way: the words a person reads at once in the page's main part, outside
tables, code, charts, form controls, closed disclosures and text for
screen readers alone. (The table above counted select options and hidden
text too, so its numbers are higher.)

| Page | Before | After | | Paragraphs over 25 words | Lede |
|---|---:|---:|---:|---|---|
| Goals (empty: its form open) | 224 | 179 | 80% | 2 → 0 | 11 |
| Outcomes | 374 | 271 | 72% | 3 → 0 | 18 → 15 |
| Overview | 349 | 320 | 92% | 0 | 9 |
| A rule | 299 | 299 | 100% | 1 → 0 | |
| Settings | 167 | 125 | 75% | 1 → 0 | 35 → 11 |
| Quiet windows | 179 | 51 | 28% | 1 → 0 | 14 |
| Marked windows (empty: its form open) | 165 | 132 | 80% | 1 → 0 | 18 → 15 |
| Administration | 170 | 110 | 65% | 0 | 16 → 8 |
| Roles | 152 | 38 | 25% | 2 → 0 | 68 → 11 |
| Teams | 133 | 38 | 29% | 2 → 0 | 44 → 13 |
| Cleanup | 81 | 27 | 33% | 1 → 0 | 68 → 11 |
| Tasks | 73 | 41 | 56% | 0 | 16 |

No page shows a paragraph over 25 words at once, and every lede is 16 words
or fewer. The 60% bar is met where the words were explanation: Quiet
windows, Roles, Teams, Cleanup, Tasks. It isn't where what is left labels
numbers or fields: the Overview's and a rule's cards and charts, which this
change leaves as they were; Outcomes' tiles; and Goals and Marked windows,
which on the demo ledger have nothing yet, so their form is open and its
labels and hints are most of the page. Cutting those would take away what a
number or a field means, which the rule doesn't ask.

An add button at the top of a page links to the page with its form open
(`?add=1#add`), in the team and weeks it is looked at for. A first build
kept the form on the page closed, its summary a second add button under the
list: with a short list both showed at once, so the form is left out until
it is asked for.

## Checks

- `go test ./internal/serve/`, the accessibility and golden tests included.
- Words and long paragraphs per page, before and after, on the demo ledger.
- Screenshots of the pages above at 1440 and 390, light and dark, in
  English and Korean.
