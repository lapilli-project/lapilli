# What answers the pointer

Status: accepted, 2026-12-21; the board itself was calmed on 2026-12-22
([board.md](board.md#motion)). lapilli.dev's motion
([small motions](site-scenes.md#small-motions)), said once for every page of
`lapilli serve`.

## The problem

On the board an hour answers the pointer. On every other page a row's
ground pales, a link's underline darkens, and nothing else moves: a chart's
bar, a rule's day, an incident's firing look like a picture of data, not
like something that can be read closer.

## Three rules

1. **What leads somewhere rises.** A card, a tile, a menu's icon: a few
   pixels, with a spring. What leads nowhere never lifts, so that a lift
   means "press here".
2. **What says something steps forward, and its neighbours step back.** A
   bar, a day, a firing under the pointer keeps its colour and grows a
   little in its own place; the others of its drawing fade. Its words are
   its `<title>`, as before.
3. **A legend picks out its kind.** An entry under the pointer keeps the
   marks it names and fades the rest, as on the board.

| Where | What |
|---|---|
| the sidebar and the phone's menu | the item's icon leans in with a spring; the mark at the top turns |
| every list (rules, incidents, alert history, tasks, proposals, runs, teams) | a bar in the accent opens down the left of the row; its ground pales, as before |
| the rules list | in the row, the twelve weeks' bars: the week under the pointer keeps its ink, the others fade |
| a rule's 84 days | the day grows upward from its foot, the others fade; its legend picks out a kind |
| alert history's hours | the same, an hour's bar; its legend too |
| an incident's timeline | the firing's stone swells, its line thickens; the other firings fade; its legend too |
| the weekly charts (overview, outcomes) | the week's column keeps its colours, the others fade; the legend picks out a kind |
| the heat map | the cell swells over its neighbours |
| tiles and cards that are links | they rise 3 px with their shadow, and the tile's sparkline draws its last point larger |
| Administration's cards | the icon gives a small turn |
| a stone in a table (○, ●) | nothing: it is text |
| a button | as now: it goes down when pressed |
| a row's details, the sidebar's folded group | its triangle leans the way it opens; a disclosure whose mark never turns stays as it is |
| a kind the legend names and the drawing has none of | the whole drawing fades: there are none |

## Bounds

- CSS alone, and no markup a reader hears: classes on legend entries, at
  most.
- Only where there is a pointer that hovers (`hover: hover` and `pointer:
  fine`), so that a tap leaves nothing lifted; what a card or a row that
  holds a link does, its link's focus does too.
- Motion inside `prefers-reduced-motion: no-preference`. Without it the
  fade and the accent's bar are still there, at once: they say something.
  What rises stays where it is.
- `translate`, `scale` and `rotate`, never a size or a margin: nothing
  beside it moves, no table's row changes height.
- Faded is .28 or more of a mark's own colour, and only while the pointer
  is there: nothing is unreadable at rest.
- `forced-colors`: the accent's bar is `Highlight`; the rest is as it was.
- Transitions, so that they turn round where they are; 120 to 260 ms.
