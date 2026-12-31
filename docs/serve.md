# Keep judging

`lapilli serve` keeps a ledger. Every hour it replays the rules over the
hours since its last run, and the hour before that again for points that came
late, and records the firings and their stones. It reads the rules every
minute and records each change as a new version, so every hour is replayed
with the rules as they stood then, and it replays a change over the week
before it to show what the change would have done. Once a week it judges the
week before, works out longer `for`s for the noisy rules, a `keep_firing_for`
for the rules that fire again soon after resolving, and the rules that
nearly caught what nothing caught, and posts the report to Slack. An incident
written down after that, or in the week under way, has the rules that nearly
caught it worked out within the hour.

```sh
lapilli serve --rules alert-rules/ --prometheus http://prometheus:9090 --match service \
  --impact 'sum by (service) (rate(http_requests_total{code=~"5.."}[5m])) / sum by (service) (rate(http_requests_total[5m])) > 0.01'
# then http://localhost:8080
```

To look at the pages before connecting anything, `lapilli demo --serve`
serves a made-up week of a small shop's alerts, read-only, on this
machine alone ([Getting started](getting-started.md#see-it-first-on-sample-data)).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/serve-dashboard-dark.png">
  <img alt="The lapilli serve overview, with its pages in a sidebar: the week as its title; one band of five states: an incident missed, largest and in red, with its name, precision, noisy rules and people woken for nothing in amber, the backtest in green; and what to fix first, a row a rule with the week's firings drawn from Monday to Sunday over the incidents and the hours asleep: a rule whose longer for takes its firings from 41 to 9 in the backtest and still catches the 2 incidents it caught, with a button to propose it" src="../assets/serve-dashboard.png" width="820">
</picture>

## The web UI

A web UI opens on whether all is well: a sentence, with the incidents it
says were missed named under it, then four cards for last
week beside the week before (incidents missed, precision, noisy rules, and
the firings that woke people for nothing, or the time to catch where
notifications aren't counted) and one for the last backtest, each coloured
by its state. Under them, what to fix first, three cards and the rest under
"Show more": a longer `for` that would quiet a rule, with its backtest, what
it would miss and "Propose it"; an incident nothing caught; impact windows
to decide on. Then the board: the last 7 days, a row to a day and a cell to
an hour, each hour's alerts a pebble (light if they caught something, dark if
they caught nothing, bigger for more of them) and each incident a capsule
over its hours, red if it was missed. An hour opens what fired in it and the
incidents that were on, each a link; "Show as a table" gives the same
numbers in words. Under it, up to three patterns the firings make, each said
with what to do about it: a rule firing again and again, many rules firing
at once, a rule firing at the same hour every day; each marks its first hour
on the board and fades the rest while the pointer is on it. Once a change
to a rule has been measured, what it did comes next. The rest is folded
under "More": last week's other figures, where the noise is, rule by
week, the trend over twelve weeks, and open tasks and outcomes.
The board counts an incident on at any time in the 7 days, the
reports one that started in theirs. Beyond it, each rule over twelve weeks with its versions, the incidents and what caught
them, and each day's firings. People
write incidents down there, confirm or dismiss the windows `--impact` found,
or say a black stone was real; the stones are given again at once, for the
whole ledger, without asking Prometheus. The settings that only judge the
ledger again (`--lead`, `--match`, `--refire`, the noisy thresholds,
`--linked-only`, which has an incident that lists the alerts its tool
linked to it caught by those alone) can be changed there and tried on the
last week first; a change of `--linked-only` judges every firing again,
once. `--match-strict` is a flag the Settings page says is on or off:
given or taken away at a start, every firing is judged again with it.
`--record-by-week`, which judges a firing by its week's record, not its
day's, and keeps an impact signal's record from the first whole week after
its data begins, not the first whole day, is said there too, and judges
nothing again. So can the impact
signal,
`--impact` and `--impact-for`, by an admin, under Incident criteria, tried
on the last four weeks first: the windows it would find, and how the
verdict would change. Saved, it is read again over the last four weeks,
which are judged again, and keeps the record from then on, not of the
weeks it wasn't read over, nor of those before every metric it reads had
data. The service graph (`--depends`, `--depends-labels`, `--depends-depth` and
`--depends-direction`, which let an alert on a service an incident's service
calls catch it: [dependencies.md](dependencies.md#in-lapilli-serve)) is set
there too, by an admin, and tried on the last four weeks first: the catches it
would add, by rule, and how the verdict would change. The page lists the hours
it wasn't read for, why the last read failed and when a read over the last
four weeks is tried again. A named signal may give a lead of its own there, as
`--impact-lead NAME=DUR` and `lead:` in `--impact-file` do, and a rule
entry one for its rules, with `require:`, labels its rules' firings and
its signals' windows must both carry: a cause that fires an hour before
the errors is caught by them without a longer `--lead` for every rule,
and incidents written down keep `--lead` (docs/design/judging.md, item
1). A named signal taken away there, or left out by a start, judges no
one: its windows keep no rule's record, and only the rules no rule entry
names catch them; confirming one that was a real outage keeps the record
of its weeks (item 5). Beside it, Incident sources says where
incidents come from (written in Lapilli, each tool a job copies them in
from, the incidents file, the impact signal) and whether each is alive.
`/settings.yaml` gives the changes as Helm values to commit. Teams, quiet windows, reports and roles
can be declared in Git instead: `--config FILE` (`serve.config` in the
chart) is YAML of them, as the UI's forms make them, which the ledger is
kept holding as the file changes, without a restart; what it declares is
marked declared in the UI, which doesn't change it, and what it no longer
declares is the UI's again, or deleted with `--config-prune`, but a role,
taken away. A file is kept to only once it has been read the same twice
in a row, so one read half written changes nothing. An admin's
`/config.yaml` gives everything the ledger holds in that form, to commit
(docs/design/serveops.md). The Cleanup page (`/orphans`) lists the notes,
tasks,
comments and proposals of rules deleted or renamed, to move to the rule as
it is named now, or delete. The API gives `lapilli verdict --json`'s
report for any period (`/api/v1/report?from=&to=`), its firings as CSV
(`&format=csv`, those quiet windows excused and each rule's team among
them), and takes incidents
(`/api/v1/incidents`); `/metrics` gives `--metrics` over the last seven days,
so Prometheus scrapes it instead of a Pushgateway, and the chart has a
Grafana dashboard of them.

An incident's page says what caught it as the rules stood then, from the
ledger, and its near misses. "Backtest it with the rules in effect now" (an
editor's, or a team's editor's of an incident their team owns) asks the
other question: would the rules in effect now catch it, after rules changed
or a fix merged. It replays them as the runs replay them, over the
incident's own hours as `lapilli verdict --incident` does (from its start,
each rule looking back by its own `for`, to its end and a pad after, and no
later than now less `--settle`), judged against the ledger's incidents, record
and people's verdicts, and answers on the page: the rules that would catch
it and how long after it started, those that would fire only once it was
over, those that nearly would, how far each rule that would catch it could
change its `for` and its numbers and still catch it (its room, with little
room marked, and when every such rule has little, that it would be caught
barely: [Room in a catch](how-it-judges.md#room-in-a-catch)), and whether the rules now catch it as soon
as they did then, sooner or later by how much, or no longer. A rule that
couldn't be replayed is named, and when nothing replayed catches it, or
the rule that caught it then couldn't be replayed, the page says it isn't
known, never that it is lost or later. It is offered only for an incident
that is judged against (an impact window not yet confirmed isn't), started
after the runs began and before now less `--settle`, and no longer than
two weeks; one comparison runs at a time, so a second is told to try
again. The answer is shown in the response and kept nowhere.

### How much room the catches had, kept

What the backtest above says of the rules in effect now, the weekly digest
works out of the rules as they stood, for the week's catches, and keeps
(the first twenty incidents a rule that isn't noisy caught, the first five such
rules of each, as `lapilli verdict --room` looks at them: [Room in a
catch](how-it-judges.md#room-in-a-catch)). It is worked out beside the near
misses and what firings with no record were, in the time they leave of
`--timeout`, and again with the near misses for an incident written down after
the digest, or changed. A week with none kept (kept before this was, or worked
out again while `--rooms=false`), or kept cut short (the bounds, the time or a
question failing: a room worked out by its `for` alone is not kept, so its
catch is not called barely by it), is worked out whole, one week a round, the
latest first, after a backoff of an hour that doubles to a day; the near misses
are not worked out again for that. With `--rooms=false`, a week worked again
loses the rooms kept for it, so that they are never of incidents that have
changed since, and are worked out whole when rooms are on again. It is kept as the week's `rooms` result, which needs no
schema step, and shows in four places:

- **A rule's page**, beside the incidents it nearly caught: `Caught with
  little room: 2 of the 9 incidents it caught that were looked at`, each of
  the two with how far its `for` and its numbers could have gone, and `but
  10m misses` where a shorter change loses what a longer one keeps.
- **An incident's page**, under what caught it: "Room in the catch", as the
  rules stood then, beside the backtest's, which is of the rules now; and
  "Caught barely", in the warning colour (◐), when each rule that caught it
  that isn't noisy had little room.
- **The incidents list**, under the catch of an incident caught barely, quiet:
  `caught barely`.
- **The API and MCP**: `caught_barely` on an incident in `GET
  /api/v1/incidents` and MCP's `incidents` and `rule` (`caught`): true when
  each rule that caught it, the noisy ones apart, was looked at and had little
  room, false when one that was looked at had room, left out when that can't
  be said (none was looked at, or one that caught it wasn't, as one past the
  fifth rule of its incident, judged from Grafana's history or not replayed),
  and `rooms` in MCP's `rule`, in seconds as near misses are.

`--rooms=false` (the chart's `serve.rooms: false`) works none out and shows
none: the history is asked nothing for it, which matters for one paid by the
question.

A proposal's backtest looks at room too, while `--rooms` is on: of the first
twenty incidents the rule catches as proposed, the room of that rule as
proposed and as it is, within what is left of the backtest's time (`--timeout`;
under 10 seconds of it, none is looked at, and the page says so). The page shows
"Still caught, with little room now" under the backtest, in every language:
the incidents the rule still catches whose `for` one step longer, or a number a
fifth stricter, would now miss, and wouldn't have before, with every value (how
far the `for` or number could go: `for 30m → 40m at most`), and how many were
looked at. It is kept with the backtest, in its evidence, with no schema step; a
backtest kept before has none and shows none, and "Backtest again" works it
out again.

## The sidebar, search and filters

The overview says, first, whether all is well: a sentence and five cards
of the last whole week, each in its state (fine, to look at, missed or
failed, not known). Then what to fix first, three cards with the backtest
of the change each suggests and what it would miss, the board of the last
7 days, what earlier changes did, and the rest behind disclosures
([design](design/fix-first.md)).

The sidebar keeps Overview, Rules and Incidents in view and the other
pages behind More, in three groups (Monitoring: Goals, Alert history;
Improve: Tasks, Proposals, Outcomes, Quiet windows, Marked windows;
Administration: Summary, Teams, Roles, Data sources, Run history, Scheduled
reports, Activity log, Settings, Cleanup, as the reader's role has them), a
menu on a narrow screen, each with a breadcrumb and a bar to pick the team
and the period, which every link carries; a reader who edits one team sees
it first. The bar's search finds rules, incidents and teams, and opens the
one it finds. The rules and incidents lists are headed by what they find,
the rules grouped by state with what to do next and the missed incidents
first; an incident's page says why it was missed and what to change
([design/lists.md](design/lists.md)). The rules list gives each rule a badge on three axes (Noisy,
Caught nothing, No record, OK, Silent, Spare; Differs, Not replayed, Recorded only; keep, tune,
retire), filters by each, counted, and a search box that takes words of a
name and `is:noisy`, `noisy:episodes`, `is:unrecorded`, `severity:critical`, `status:tune`, `has:proposal`,
`label:team=pay`, `group:shop` and `team:pay`; each filter in effect is a
chip that takes it away, but a state picked by its link over the list, and the URL keeps them all; each rule's own labels
are chips too, each picking the rules with it
([docs/design/ui.md](design/ui.md)).

## Sources and the activity log

The Sources page (`/sources`) lists every source `serve` reads, as Argo
CD lists its applications: the rules where they are kept and what is read
beside them (a cloud's alarms, Loki's rules), Prometheus as the runs ask
it, the incidents, deploys and marked files, the impact signals, the
on-call schedules, and what jobs copy in; each with when it was last read
well, its last error (without the paths of `serve`'s files but to an
admin, and without a credential to anyone), the rules it gave, how far
behind it is, and a state: working, failing, quiet or waiting. A source
whose reads fail three times in a row, or that fails or goes quiet past
its bound, is down: the webhook and Slack are told once (`source.down`),
and once it has read well again for 15 minutes (`source.back`); one that
flaps is told of once, and again an hour after it was told back at the
soonest. `/api/v1/sources?all=true` gives the same.

The activity log (`/activity`, from Run history) lists every change made
through the UI, the API, `--config` and by Lapilli itself, 100 a page,
filtered by who, kind, team and period, and `/api/v1/activity` exports it
as JSON or CSV with the same filters (a cell a spreadsheet would take for
a formula starts with `'`). The roles given and taken are an admin's to
read, as on Run history. It is kept for `--keep-activity` (800 days
unless given, or `--keep` when longer; never less than `--keep`; 0 keeps
it all, as `--keep 0` does), past the firings it is about.

## Episodes

Beside its firings, each rule's are counted as **episodes**, one problem
however many alerts it is: its firings with the same values of the match
labels, overlapping or re-firing within `--refire`, parted at midnight in
`--tz` ([The numbers](numbers.md#episodes)). The rules list has an
Episodes column, and `noisy:episodes` picks the rules noisy by their
episodes, by the same thresholds as by firings; a rule's page says its
episodes, their precision, and when it is noisy by one and not the other
("Noisy by firings, not by episodes: 41 firings in 17 episodes"), and of
each of its latest firings the episode it is of; the overview's noisiest
rules their episodes; the digest each noisy rule's; `/api/v1/summary`,
MCP, the report, the CSV and `/metrics` theirs. Noisy by episodes decides
nothing: the badge, the suggestions and what a catch counts for stay by
firings. A ledger upgraded to this release, or opened in another `--tz`,
counts its episodes again a week at a time, the newest first, in the
leader's round: until it has, those weeks say their episodes aren't
counted yet. Goals take `episodes.total` and `episodes.precision`
([docs/design/goals.md](design/goals.md)).

## What people say of a firing

A person may say what Lapilli can't see (docs/design/judging.md, item 3).
On Alert history, a rule's latest firings and, through a link from each
rule that caught it, an incident's page: that a white firing is
**unrelated** to what it caught, a log rotation during an outage, which
turns that firing alone black, the incident caught by the other firings
alone or missed; and whether a firing **needed action**, yes or no, which
changes no stone and is counted. "Unrelated" is an editor's of every team
and an admin's, as it takes a catch from what may be another team's
incident; "needed action" a team's editor's too, of their team's rules,
whose write leaves "unrelated" as it is. Each part keeps who said it,
when, and a note. One who isn't an admin speaks of the last 14 days'
firings alone, and presses "This was real" on them alone; each person
makes 30 verdict writes an hour, a bulk answer of 100 firings counted as
one. A verdict is kept by its firing's alert and start, so a run that
starts the firing a step later, or a window read again under another key,
takes it along, marked to look at again: the overview counts those, and
the Cleanup page lists them. The summary gives each row's `people`, its
precision as Lapilli judged it among them, and `action.share` once 80%
of its firings are answered; goals take `action.share`, a week under 80%
answered missed, and `stones: lapilli` on a precision goal to hold it to
Lapilli's own stones; `/metrics` gives `lapilli_rule_action`; the digest
a line; `/api/v1/verdicts` reads and writes them, MCP reads them. Every
replay, a proposal's backtest, `compare`, a pull request's backtest, the
Settings page's tries and the digest's suggestions, carries them on both
sides, so a change can't look better on the firings people called
coincidences.

A link in each notification can open its firing at `/firing`, where the
person who got the alert answers while they still know: the templates to
paste and how the firing is found are in [firing-links.md](firing-links.md).
Opened before the run that records the firing, it keeps the answer to "did
this need someone to act?" and attaches it then (schema 038).

## Who a firing reached

Given `--alertmanager-config` (or `--grafana`), `lapilli serve` works out which
notifications the alert manager's routes send for the firings of each run's hours,
and which of them page someone, and keeps them for each firing (schema 035). They
are **worked out, not recorded**: where notifications really were recorded
(`--notifications-listen`), the recorded ones count and the worked-out ones are held to
them; where none were, the worked-out ones count; and every page and API that shows
a number of pages says which ("recorded", "worked out", or both). The **Notifications**
page, in the sidebar under Monitoring, lists each receiver with the notifications
worked out and those recorded, and how far they agree; the rule page has a Pages
section; the rules list and the overview's "Woken for nothing" count pages, not every
notification; the summary has `paged`; goals take `pages`, `pages.asleep` and
`pages.nothing`; a rule can be held to `N pages` a week; and
`/api/v1/report` gives them in the fields `lapilli verdict` gives. The flags are
`--notifications-worked-out=false`, `--external-labels`, `--silences` (read again each run) and
`--paging-receivers`, and the chart's `notifications` values pass them in both modes.
Hours whose work-out stopped, failed or couldn't read the configuration are not known,
never none: a week touching one says so, and the next rounds work them out again
(2 minutes a round in all, a piece that stopped waiting an hour, then two, doubling to a day);
so are hours with more than 100,000 silences (`--silences` and the recorder's) to take into account.
Hours recorded before the first worked out are known as recorded.
How it is worked out, what it is held to and its limits:
[Who a firing reached, worked out](notifications-worked-out.md#in-lapilli-serve).

## What was done about a firing

What people did when a rule fired ([docs/responses.md](responses.md), the
design in [docs/design/responses.md](design/responses.md)) shows once
`lapilli serve` has something to say of it: it keeps pages (`--responses
FILE`, read again each run, or `PUT /api/v1/responses/SOURCE?from=&to=` on
the jobs port with `--responses-token-file SOURCE=FILE`, which replaces
that source's pages sent in the period) or changes read from the history
(`--rollouts`), or rules are found noisy by what was done about their firings
(`--noisy-by useful`, where a person's "needed action" is one of the
answers). The deploys file alone shows none while rules are noisy by what
their firings caught: serve took `--deploys` before it took responses.

- **Alert history** has a Response column: "Rolled out 12:04", "Rolled back
  12:04", "Scaled 12:04" or "Deployed 12:04" with the change's labels, "Acknowledged",
  "Nobody acknowledged; resolved by its alert manager", "Routine change" (said
  to be chance, which isn't counted), and the page's id; nothing for a firing with
  no response. `?response=changed`, `acknowledged`, `unanswered`, `routine`
  or `none`, or the form's Response choice, picks by it; with no `day`, it
  opens on the last day with such a firing.
- **A rule's page** has Actionable beside Precision, in the same number
  format and `–` when no firing is known to be useful or not, with the
  counts of its firings by response; its latest firings are picked by
  response from the firings tab (`?tab=firings&response=unanswered`), each
  choice a link with its count.
- **The rules list** has an Actionable column and total, and can be put in
  order of it, the least actionable first.
- **The overview** has a tile, "Pages nobody answered": last week's count
  beside the week before's, fewer being better, linking to Alert history
  picked by `unanswered`.
- **Settings** has `noisy_by`, `caught` or `useful`. An admin tries it on
  the last week first, as the noisy thresholds are tried, which lists the
  rules whose state would change with their actionable share, and saves
  it the same way, kept with who changed it. By default it is `useful` once
  `--responses`, `--responses-token-file` or `--rollouts` is given, and
  `caught` otherwise. Where responses show, every page and number that says a
  rule is noisy asks the same test, the Settings value, by caught or by useful.
- The summary, goals, `/metrics`, the digest and MCP say it too
  ([docs/api.md](api.md), [docs/metrics.md](metrics.md)).

The pages by `PUT` are held to bounds, as the firings are. There is a token
for each source (`--responses-token-file pagerduty-prod=FILE`, once for each),
and it writes that source's pages and no other's: so a source can't write over
another's, nor over the `--responses` file's, which is the source `file` and
which no token names. When several sources have a page for a firing, the
file's is its page; among the others, the nearest to its start, as far apart
the source first in order. A write is JSON, `{"responses": [...]}`, 16 MiB at
most (the firings' bound, and the file's too), read a page at a time; its
period is 31 days at most; no page is sent more than an hour ahead of the
clock; at most 50 sources have pages; a source keeps 500,000 pages at most, and
200,000 sent in any one week (each source apart, so a week holds 50 times that
at most). Past any, the write is refused whole
(400) and nothing of it is kept. Pages are read by their firings' rules: at most
1,000 pages of a rule, from a firing's start on, are looked at for it. `--keep`
drops pages as it drops firings, and a page dated past the hour ahead is dropped
whenever the ledger is pruned. The changes read from the history that a run
couldn't read are kept as a span, which the next run reads once more (once: a
span that fails again is let go); until then a firing in it has no change
known, and is neither called changed nor not useful for want of one.

Firings written through `PUT /api/v1/firings/SOURCE` ([Firings recorded
elsewhere](serve-connecting.md#firings-recorded-elsewhere)) get no changes read from the
history, since a run, which reads them, didn't find those firings; the pages
and the deploys the ledger keeps are tied to them as to any firing. All of
it is in English, Korean, Japanese and Spanish.

## Rules judged by nothing

A rule entry may say `judged: false` in place of signals, in
`--impact-file` or on the Settings page: a watchdog, a capacity forecast,
a reminder. Its rules' firings are counted, never white nor black, in no
precision, never noisy, and catch nothing; the summary says them
`judged_by_nothing` (`not_judged`, its old name, beside it until the last 0.x
minor release), the rules list and the rule's page "Judged by nothing", and the
Goals page beside each goal how many firings an entry kept from being
judged. A file whose entries all say so needs no signal.

With no incident written down over the weeks shown, or the two before
their end, the pages call no rule noisy and show no precision, and say why
once. For a week like that, the weekly digest says, of each rule replayed
that fired as often as a noisy rule, what its firings were: how many went
well past its bound, the alerts that fired most and whose labels they have;
a rule's page shows it in place of a suggestion, the overview first among
what to look at. Teams own rules, and their firings are counted by the
team whose labels they have: a rule most of whose firings came from what
another team owns says so on its page, on that team's rules list and in
its digest.

## Alerts still firing

An alert on for `--long-firing` or longer (3d by default; 0 for none) at
the ledger's last run is shown whether or not it is judged: a rule judged
by nothing, or that fired with no incident written down, says nothing
otherwise, however long its alert stays on. The rules list marks its rule
"⧗ Firing 22d", with the labels of the alert on longest and since when
under its name, and lists it though no firing of it started in the weeks
shown; the Performance filter's "Still firing" (`perf=long`) picks them.
The rule's page lists its alerts still on, of any age, the longest on
first, twenty at most and how many more, those past `--long-firing`
marked; the overview's What to look at names three such rules and how many
more; the weekly digest says them in a section of its own, as `lapilli
verdict` does. How long is measured to the last run, from the alert's
latest start: one already on where the ledger begins says "or before" and
"or more". `--keep` doesn't prune a replayed alert still on, so its age
goes on. A rule whose condition reads no series, as a watchdog's, or that
is labelled `severity="none"`, is left out
([design/longfirings.md](design/longfirings.md)).

## Rules and proposals

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/serve-rules-dark.png">
  <img alt="The rules list filtered to the noisy rules over four weeks: a heading saying 11 of 32 rules are noisy, what that means under it, the filters with their counts, noisy picked, and a table with a row for each rule: a checkbox, its name with its team, how many weeks it has been noisy, its severity and its badges, its last two weeks by day, a stone a firing, its firings, its precision, and what to do next, such as a longer for with the firings before and after; the totals are under the table" src="../assets/serve-rules.png" width="820">
</picture>

With no change to suggest, what to do next is where to look, by the rule's
own record: it has something to check, it fires during deploys or again soon
after resolving, or it has caught nothing in weeks.

Many can be changed at once: rules picked on the list get a task each, a
team or a disposition, and firings picked are written down as real, each
as its own page would change it, with the same checks and a line each in
the changes log. Up to twenty rules picked can each be proposed a change
(a new `for`, the one suggested for it, retiring it), each the proposal
its own page would make, with its backtest, waiting for a person to
approve it. Each of the overview's numbers opens the list that makes
it, over the same week and team (the noisy rules, the incidents missed);
its weekly charts mark deploys and quiet windows. A day's firings, on
Alert history (`/firings`), are counted by the hour, and each firing's
labels are chips that pick the
firings with them; an incident's page draws when each rule fired around
it.

A rule's page has its badges, what to check about it and what can be done
at its top; five numbers over the period picked (precision, firings,
incidents caught, the notifications it sent, and how alike its backtest is
to what really fired), each beside as long a span before when the ledger
holds all of it; its last 84 days, a cell a day, marked where it changed,
where it fired during a deploy of what it is about and where a quiet
window was over it; and its sections in tabs: summary, firings, versions
(each beside the one before), proposals, number and for, and activity.

The Number and for tab (`?tab=sweep`) answers
[which number, which `for`?](backtest-questions.md#which-number-which-for)
for the rule on the page. Its team's editors press "Sweep it", and Lapilli
replays the rule as `lapilli verdict --sweep` does, with round numbers around
its own and `for`s from none to an hour, over the twelve weeks a proposal's
backtest takes (to now less `--settle`, or since the runs began; a Grafana
rule's as a cross of its own `for` with each number and its own numbers with
each `for`, said so on the tab with the replays it took; a box beside "Sweep
it" asks for every number with every `for`, and a condition with several
numbers has each moved alone; 50 replays at most), each pair judged against the ledger's incidents, the record around them and what people
said of its firings, with the last 7 days kept apart. Under the rows, a table
tries the rule's own number and `for` with each `keep_firing_for`, the rule's
own marked (none, with a note why, for a rule whose source has none to set).
One comparison runs at a
time, as for a proposal's backtest: asking while another runs is told to try
again in a minute, and a sweep that runs past `--timeout`, or 90 seconds (the
page has two minutes to answer), is refused, or, of a Grafana rule, answers
the rows judged so far and says how many pairs were left out. The
answer shows the rows no other beats, the rule as it is first, each with its
firings, black stones, the incidents about the rule it caught of how many and
how soon, and whether it holds, is the same or is worse on the last 7 days; and
says when fewer than 5 incidents are about the rule, so that what the rows
catch is too few to go by. It is shown in the answer and kept nowhere, and it
picks nothing. A row that differs from the rule as it is in its number, or its
`for`, has "Propose this", which makes the proposal a person would have made,
backtested and held for approval like any other; one that differs in both has a
button for each, since a proposal changes one thing and its own backtest, not
the sweep's row, is what is approved. Readers who aren't the team's editors see
the tab and who can use it. [MCP](mcp.md)'s `sweep` gives an agent the same,
every pair.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/serve-rule-dark.png">
  <img alt="A noisy rule's page over four weeks: its name and badges (noisy six weeks, to tune, expectation broken); its team, severity, for, group and runbook; one card with what to do first, a longer for that cuts a week's firings from 41 to 9 and still catches the 2 incidents it caught, a button to propose it, and the week's firings drawn from Monday to Sunday; its tabs; its numbers, precision in amber; and beside them the incidents it caught" src="../assets/serve-rule.png" width="820">
</picture>

A rule's page says the range its precision could be in (95%, the
[howsure.md](design/howsure.md) interval) beneath it, quietly, when fewer
than ten of its firings over the period shown could be judged; lists and
the overview don't, as a column of ranges is read past.

A proposal's page shows the change as a diff (unified or side by side, the
lines around it or the whole rule), its backtest as a table, now beside as
proposed, and under it, folded, the backtest week by week (each week's
firings, those that caught nothing and the incidents lost or gained, as
the rule is now beside as proposed, with how many of the whole weeks
caught nothing fewer; a rule added has no rule before it to set beside,
and a backtest kept before the weeks were has none), the approval, and what happened to it; the proposals and the
tasks have counted facets, as the rules do; a quiet window can be
previewed before it is saved (the rules it applies to, the firings of the
last four weeks it would have excused, when it falls next); `/manage`,
Administration, gathers the pages that set Lapilli up; and an action a
reader may not take
is shown disabled, with why.

## Measures and goals

What an operations team measures its alerts by is there too, week by week
and team by team (docs/design/noc.md): the share of critical firings that
caught something; firings that re-fired, the alert that did most, and the
whole weeks with one; firings during deploys of what they are about
(`--deploys`, from what `recipes/versions/argocd.sh` and `flux.sh` write:
a firing agreeing with a deploy on every label both have), shown apart,
with precision both ways; incidents and impact windows caught,
caught only by noisy rules or missed, and the lead of the first alert. An
incident that started before the ledger's first replayed time (a fresh
`--backfill 3d` given last month's incidents file) is none of those: no
rule could have fired for it, so it is shown apart, "before what was
replayed", and counted as missed nowhere (`unreplayed` in the summary).
The rules, a rule's page, the incidents and the overview show them, the digest
and reports tell them, and `/api/v1/summary` gives them, in a shape that
keeps its schema, to dashboards and other tools.

A team holds its alerting to goals, declared in `--config` under `goals:`,
or made on the Goals page (docs/design/goals.md): each a bound on one of the summary's numbers, for
everyone, a team, or each team (`team: "*"`):

```yaml
goals:
  - {name: critical-caught, measure: critical.share_caught, at_least: 0.8}
  - {name: none-missed, measure: incidents.missed, at_most: 0}
  - {name: paged, team: payments, measure: critical.firings, critical: [critical, page], at_most: 40}
```

On the Goals page, "Add a goal" makes one with the file's fields under the
file's names, checked as the file is, in your language, beside each field.
An admin makes any goal, everyone's, each team's (`*`) or a team's; an
editor makes a team's; a team's editors make their own team's alone (10 at
most, and the UI keeps 50, the last 10 for admins; the file's 50 are apart,
100 in all). A goal's name, a link to its page, is fixed once it is made;
its page has Edit and Delete for who may use them. A goal the file declares
has a `declared` badge and is changed in the file alone; made in the UI, it
stays when `--config` is not given, and a goal of the file's with the same
name and for the same whom takes it over. The goals that count severities as
critical use four different lists at most, in all. A goal that names no
`critical` counts those of `--critical-severities` (`critical` by default), as
the summary does. `GET /config.yaml` gives
the UI's goals as the file takes them.

Each whole week is met, missed or not known (with why: no record, nothing
to divide, a week the ledger holds only part of), never met for a week
nobody wrote anything down. It stays open until the runs are past its end
by the longest lead and a signal's `for`, and `--settle` after that, so
that no window a firing of its last minutes catches comes after it was
told: with the defaults and an impact signal, `goal.missed`, the tasks and
`/metrics` come at about 01:20 on Monday, and the digest, at 09:00, isn't
later. The Goals page shows each goal's twelve weeks;
the overview, the digest, reports and `/api/v1/summary` (`goals`) the
results; `/metrics` the last whole week's (`lapilli_goal_met`,
`lapilli_goal_known`, `lapilli_goal_value`, `lapilli_goal_weeks_met`), for
a team's own Prometheus to alert on. A goal missed is told
(`goal.missed`), and becomes a task with one press, or by itself with
`--goal-tasks`. A goal of `each: sale` is checked for each sale instead
(a marked window's kind, below), and `no_worse_than: before` sets a
sale's precision or median lead beside the four weeks before it:

```yaml
goals:
  - {name: sale-no-worse, each: sale, measure: precision, no_worse_than: before, by: 0.05}
  - {name: sale-none-missed, each: sale, measure: incidents.missed, at_most: 0}
```

## Rules held to expectations

A rule can be held to what is expected of it after it is deployed, as a
pull request's backtest holds it before (docs/design/expectations.md):
`--expect FILE` takes the expectations file `lapilli verdict --expect`
takes, read again every 15s and kept to once read the same twice in a
row, as `--config` is (the chart's `serve.expectations`, a ConfigMap).
One that can't be read is said on the status line, why to admins alone.
Rules kept only in Grafana or a ruler can be held under `expectations:`
in `--config`; a rule can carry its own budget in its annotation
`lapilli.dev/budget: "10/week, 2 asleep, 3 refires"`. An expectation names
its rules by `rule:`, `group:` or `labels:` (a selector, as
`--rules-select` takes, of the rule's own labels), and holds them to a
budget (`week`, `asleep`, `refires`; `pages` is worked out by `lapilli
verdict` alone, and is not known here), to incidents they must keep
catching (`catches`, `within`), or to scenarios they must pass
(`scenarios`, promtool's own test files, paths relative to the file that
declares them, inside its directory):

```yaml
expectations:
  - rule: ContainerRestarts
    budget: {week: 10, asleep: 2}
    catches:
      - {incident: INC-43, within: 5m}
    scenarios: [restarts.test.yaml]
  - labels: severity=page
    budget: {refires: 3}
```

### How expectations are checked

After each run the leader checks each rule over the week so far and the
twelve whole weeks before, by the ledger's weeks (Monday, in `--tz`): a
budget is broken in a week it went over, the week so far as soon as it
does, met in a whole week it didn't, and not known in a week the ledger
holds only part of, or, for a rule only copied in, a week no span of its
source's copies covers whole (before the first, in a gap, past the last); while people slept is by the rule's team's own hours,
or the server's. A catch is judged against the incident written down,
again on a new version of the rule by replaying it as it is over the
incident, a few a run; with no incident written down, or one a rule only
copied in has no copies to reach, it is not known. A budget needs no
record. A scenario is run with `--promtool PATH` against the rule's group
as the rules in effect have it, written to a file serve makes, the test
file's `rule_files` rewritten to name that file alone: promtool is started
directly, with no environment but its `TMPDIR`, in a process group of its
own killed whole at 30s, 64 KiB of what it says at most, and, on Linux,
`--promtool-memory` (256Mi unless given) of memory, and files of 256 MiB
at most (its RLIMIT_DATA and RLIMIT_FSIZE: a
rule's annotation template can ask promtool for gigabytes; promtool's
release, built without cgo, starts in less than 64Mi, while one built
with cgo maps 8 MiB more for each of its threads, so give it 512Mi; macOS
sets no cap), five a run, never while the ledger's writer is held, and
one at a time across serve, a run's and an agent's check alike (an
agent's waits within its check's time, and is not known, saying so, past
it), each kept as begun before it starts, and again only when promtool, the group or the
test file changed: one that never ended (serve killed as promtool took
its memory) isn't run again each term; one serve stopped itself, shutting
down or no longer the leader, is run again. It is met when promtool says
SUCCESS, broken when it says FAILED (what it said is kept, and shown), and
not known when it couldn't run (a time out, a crash, past its memory), the
test file can't be read, the rule isn't in Prometheus's format (a Grafana
rule, a Loki ruler's, a cloud's alarm), or serve has no `--promtool`.
Lapilli's image has no promtool: the chart's `serve.promtool.image` copies
it from an image that holds it (Prometheus's own) with an init container,
or `serve.promtool.path` names it in an image of your own, and
`serve.promtool.memory` caps each run; `serve.scenarios` puts the test
files beside `serve.expectations`. The scenarios a pull request's backtest
sends to `--backtest-listen` are never run: each is said as not run
through lapilli serve. A check holds 10,000 rules and expectations at
most, the file's and `--config`'s first: a rule's annotation past what is
left is not known, never stopping theirs. What is broken shows on the
rule's Expectations tab, each expectation with its weeks; in the
overview's What to look at, made a task with one press; on the rules list
(`expect=broken`, and `expect=none` for the rules held to nothing); in the
digest; in `/api/v1/expectations`, MCP's `rule` and `/metrics`
(`lapilli_expectations_held`, `lapilli_expectations_broken`,
`lapilli_rule_expectations_broken`). It is told (`expectation.broken`)
once a rule, an expectation and a week, and with `--expect-tasks` made a
task for the rule's team, once a rule, an expectation and a week, none
while one is open; a catch or a scenario is of one week (its incident's,
or when what it found was found), and one that moves to another week,
still broken, isn't told again, nor made a second task, its task kept on
its tab.

### Drafted expectations

Nobody writes expectations for rules that already page them, so serve
drafts them (docs/design/expectations.md, step 3). **From the history**: a
rule's Expectations tab shows what it is held to as it is now, the most it
fired in a whole week of the twelve before this one, while people slept
and re-fired, rounded up (1 to 9 as they are, 10 to 99 to the next 5, from
100 to two figures, never below 1: a rule that never fired is held to 1),
and the incidents it caught, each within its delay rounded up to a minute.
A team's rules', or every rule's, is a file to take
(`/expectations/draft.yaml?team=payments`), counted, never written by a
model: the same weeks give the same file. `lapilli verdict
--draft-expectations FILE` drafts one from the period it judges. **From an
agent**: MCP's `test_expectation` checks an expectations text, or a
rewrite of a rule, against the rule replayed over the twelve weeks, and
keeps nothing; given a rewrite that meets each expectation, losing no
catch, it answers with Markdown the agent or a person may post on the pull
request (Lapilli posts nothing). `propose_expectation` keeps an agent's
draft, checked, for a person to accept or drop on the rule's tab, as
`--mcp-propose` lets it ([Ask it from an agent](mcp.md)). A person keeps
the history's too, there. No one accepts a draft they proposed, or their
agent did; accepting is an approver's, in the browser, as approving a
proposal is (`--changes` on). With `--expect` and `--changes-recipe-token-file`,
an accepted draft with no scenario goes the git path: the expectations
file with it taken in is handed to the change recipes, which open a pull
request to `EXPECT`, the file in git `--expect` is made from
([recipes/changes](../recipes/changes/README.md), which the chart
runs with `serve.changes.pullRequests`). Otherwise accepting
keeps the decision, and the tab gives the YAML to put where the
expectations are declared: Lapilli doesn't write a ConfigMap or `--config`.
Drafts count with proposals toward a person's 20 an hour; ten wait for a
rule at most, and 1,000 are kept, the oldest decided let go first, never
one whose pull request is waiting for a recipe or open.

### Proposing a new rule

A rule not yet written can be proposed too, held to what it is to do
before anyone approves it (docs/design/expectations.md, step 5). **Propose
a new rule** on the proposals page (`/proposals/new`, an editor's), or an
agent with `propose`, kind `add`: one Prometheus alerting rule (`alert`,
`expr`, `for`, `keep_firing_for`, `labels`, `annotations`), named apart
from every rule; where it goes, among the places serve offers (a group of
a rule file under `--rules`, or a new group in it; a Grafana folder's
group, and the data source its query reads; a group of a ruler's namespace
`--changes-in` names, or a new group in it (Loki's, as `loki:NAMESPACE`); a
group of a Loki rule file under `--loki-rules`, or a new group in it, whose
rule is LogQL; CloudWatch's or Google Cloud's
`--alarms`, under a name `--changes-in` names there), and whom it tells,
of whom the rules there already tell: in Grafana, a contact point of its
group's rules, one of theirs where each of them names one, or none where
none does (Grafana's notification policies route it by its labels, as they
route those); in CloudWatch, an SNS topic, an OpsItem or an Incident
Manager response plan the alarms there take, never a Lambda function or an
automation; in Google Cloud, a notification channel the policies there
tell. A rule added to a rule file or a ruler names no one: its labels
route it through Alertmanager, as any rule's there do. And an expectations
text holding it by `rule: NAME`, one expectation at least; its labels are
plain text, its annotations may be templates. Lapilli reads the rule
strictly and writes it itself where it goes, replays it over the twelve
weeks with nothing beside it, and checks each expectation as
`test_expectation` does. No one approves it while one is broken, or its
backtest didn't replay it; not known is shown and never met. Approved, it
goes the way a change goes there (a pull request, Grafana's API, the
ruler's, the cloud's), checked again first; undone, the rule is deleted.
Once it is added, what it is held to goes where an accepted draft goes.

## Marked windows

Some weeks aren't like the others: a sale, a launch, a campaign. Marked
windows (docs/design/marked.md) name them, each of a kind a team chooses,
from a file (`--marked`), `--config`'s `marked:`, the Marked windows page,
or a PromQL expression that returns something while one is on (`--mark
sale=shop_sale_active == 1`). A firing that starts during one and agrees
with it is marked with its kind; nothing is excused, and every count is
read inside the kind and outside it: precision during sales beside the
four weeks before, the rules noisiest during them (`during:sale` on the
rules), and the incidents missed in each.

## Accessibility and languages

The UI is checked against WCAG 2.2 AA (axe-core over every page, and tests
for each page's structure, contrast and charts, whose numbers are in tables
too), and works at 320px and 200% zoom, with no script.

The UI speaks English, Spanish, Japanese and Korean: the browser's
language, or the one picked at the top of the page; `--lang` picks the
language of what `serve` posts to Slack and in its reports, the weekly
digest's report (its first lines, tables and notes) among them. Each language is
one file of translations, `internal/serve/i18n/LANG.json`; a test fails if a
text has none, so a new language can't be left half done. The Spanish and
Japanese were written with a machine's help, in the plain words SREs use, and
want a native speaker's review: corrections are welcome as pull requests.

## Moved to pages of their own

[Teams and reports](serve-teams.md):

- <a id="teams-quiet-windows-and-tasks"></a>[Teams, quiet windows and tasks](serve-teams.md#teams-quiet-windows-and-tasks)
- <a id="where-the-weekly-digest-goes"></a>[Where the weekly digest goes](serve-teams.md#where-the-weekly-digest-goes)
- <a id="teams-and-google-chat"></a>[Teams and Google Chat](serve-teams.md#teams-and-google-chat)
- <a id="reports-on-a-schedule"></a>[Reports on a schedule](serve-teams.md#reports-on-a-schedule)
- <a id="notices-to-a-webhook-and-slack"></a>[Notices to a webhook and Slack](serve-teams.md#notices-to-a-webhook-and-slack)
- <a id="who-is-told-what"></a>[Who is told what](serve-teams.md#who-is-told-what)
- <a id="signed-posts-to-the-webhook"></a>[Signed posts to the webhook](serve-teams.md#signed-posts-to-the-webhook)
- <a id="whether-lapilli-earns-its-keep"></a>[Whether Lapilli earns its keep](serve-teams.md#whether-lapilli-earns-its-keep)

[Running lapilli serve](serve-running.md):

- <a id="before-it-is-deployed"></a>[Before it is deployed](serve-running.md#before-it-is-deployed)
- <a id="installing-and-upgrading"></a>[Installing and upgrading](serve-running.md#installing-and-upgrading)
- <a id="what-the-ledger-keeps"></a>[What the ledger keeps](serve-running.md#what-the-ledger-keeps)
- <a id="sizing"></a>[Sizing](serve-running.md#sizing)
- <a id="the-ledger-in-postgres"></a>[The ledger in Postgres](serve-running.md#the-ledger-in-postgres)
- <a id="several-replicas"></a>[Several replicas](serve-running.md#several-replicas)
- <a id="signing-people-in"></a>[Signing people in](serve-running.md#signing-people-in)
- <a id="who-may-change-what"></a>[Who may change what](serve-running.md#who-may-change-what)
- <a id="service-accounts"></a>[Service accounts](serve-running.md#service-accounts)
- <a id="behind-a-proxy"></a>[Behind a proxy](serve-running.md#behind-a-proxy)

[Connecting lapilli serve](serve-connecting.md):

- <a id="pull-request-backtests"></a>[Pull request backtests](serve-connecting.md#pull-request-backtests)
- <a id="the-port-and-who-may-ask"></a>[The port and who may ask](serve-connecting.md#the-port-and-who-may-ask)
- <a id="the-queue-and-its-share-of-the-rate"></a>[The queue and its share of the rate](serve-connecting.md#the-queue-and-its-share-of-the-rate)
- <a id="what-a-pull-requests-rules-may-read"></a>[What a pull request's rules may read](serve-connecting.md#what-a-pull-requests-rules-may-read)
- <a id="what-the-comment-holds"></a>[What the comment holds](serve-connecting.md#what-the-comment-holds)
- <a id="new-relics-conditions"></a>[New Relic's conditions](serve-connecting.md#new-relics-conditions)
- <a id="datadogs-monitors"></a>[Datadog's monitors](serve-connecting.md#datadogs-monitors)
- <a id="firings-recorded-elsewhere"></a>[Firings recorded elsewhere](serve-connecting.md#firings-recorded-elsewhere)
- <a id="backtests-that-search-elasticsearch-or-opensearch"></a>[Backtests that search Elasticsearch or OpenSearch](serve-connecting.md#backtests-that-search-elasticsearch-or-opensearch)
- <a id="tasks-kept-in-step-with-a-tracker"></a>[Tasks kept in step with a tracker](serve-connecting.md#tasks-kept-in-step-with-a-tracker)
- <a id="copying-incidents-and-opening-pull-requests-from-the-chart"></a>[Copying incidents and opening pull requests from the chart](serve-connecting.md#copying-incidents-and-opening-pull-requests-from-the-chart)
