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
  <img alt="The lapilli serve overview, with its pages in a sidebar: a heading saying one incident was missed, with its name under it; four cards for last week beside the week before and one for the last backtest, each coloured by its state: incidents missed in red, precision, noisy rules and people woken for nothing in amber, the backtest in green; and what to fix first: a rule whose longer for takes its firings from 41 to 9 in the backtest and still catches the 2 incidents it caught, with a button to propose it" src="../assets/serve-dashboard.png" width="820">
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
elsewhere](#firings-recorded-elsewhere)) get no changes read from the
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
  <img alt="The rules list filtered to the noisy rules over four weeks: a heading saying 11 of 32 rules are noisy, what that means under it, the filters with their counts, noisy picked, and a table with a row for each rule: a checkbox, its name with its team, how many weeks it has been noisy, its severity and its badges, its 12 weeks as bars, its firings, its precision, and what to do next, such as a longer for with the firings before and after; the totals are under the table" src="../assets/serve-rules.png" width="820">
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
  <img alt="A noisy rule's page over four weeks: its name and badges (noisy six weeks, to tune, expectation broken); what to do first, a longer for that takes its firings from 41 to 9 and still catches the 2 incidents it caught, with a button to propose it; its team, severity, for, group and runbook; its tabs; five numbers, precision in amber and the backtest in green; and the start of its last 84 days as a strip of cells" src="../assets/serve-rule.png" width="820">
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

## What the ledger keeps

The ledger is one SQLite file (`--ledger DIR`), or a Postgres database
(`--ledger-url-file FILE`, below). It keeps each firing's stones
and each rule's by day and by week, so reading twelve weeks costs what
reading one does, and a change gives stones and responses again to the
firings of what it was made to (its workload's, or those a deploy's labels
fit) in its week, and those on when it came, a firing at a time, not
to every firing near it. The tests hold it to budgets over twelve weeks of 200,000 firings: an
hourly run within two seconds, and each page to a few statements a rule,
never one a firing.
`LAPILLI_SCALE=10 go test ./internal/ledger ./internal/serve -run Scale -v`
measures it with two million, on your own machine.

### Sizing

How much disk the ledger takes and how much memory serve needs, measured
with SQLite and with Postgres, by how many rules there are, how many
firings a week and how many weeks are kept. The ledger was written as
hourly runs write it, a week at a time, and measured after weeks 1, 4 and
12 of the same ledger (1 and 4 at a million firings a week); serve was
then started on it, in a process of its own, and asked for what a visit
asks for: the overview, the rules over twelve weeks, a rule's page over
twelve weeks and a week's report, each worked out afresh.

SQLite:

| Rules | Firings a week | Weeks kept | Firings kept | Ledger on disk | Bytes a firing | Heap at rest | Heap at most while reading | Process memory at most |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 100 | 10,000 | 1 | 10,000 | 3 MB | 255 | 8 MB | 20 MB | 95 MB |
| 100 | 10,000 | 4 | 40,000 | 7 MB | 179 | 8 MB | 22 MB | 100 MB |
| 100 | 10,000 | 12 | 120,000 | 16 MB | 134 | 8 MB | 27 MB | 103 MB |
| 100 | 100,000 | 1 | 100,000 | 14 MB | 136 | 9 MB | 26 MB | 106 MB |
| 100 | 100,000 | 4 | 400,000 | 42 MB | 104 | 8 MB | 27 MB | 104 MB |
| 100 | 100,000 | 12 | 1,200,000 | 117 MB | 97 | 8 MB | 26 MB | 104 MB |
| 100 | 1,000,000 | 1 | 1,000,000 | 101 MB | 101 | 8 MB | 27 MB | 108 MB |
| 100 | 1,000,000 | 4 | 4,000,000 | 393 MB | 98 | 8 MB | 26 MB | 108 MB |
| 1,000 | 10,000 | 1 | 10,000 | 3 MB | 304 | 8 MB | 42 MB | 121 MB |
| 1,000 | 10,000 | 4 | 40,000 | 10 MB | 256 | 8 MB | 51 MB | 130 MB |
| 1,000 | 10,000 | 12 | 120,000 | 28 MB | 237 | 8 MB | 53 MB | 131 MB |
| 1,000 | 100,000 | 1 | 100,000 | 22 MB | 216 | 8 MB | 44 MB | 125 MB |
| 1,000 | 100,000 | 4 | 400,000 | 70 MB | 175 | 8 MB | 46 MB | 127 MB |
| 1,000 | 100,000 | 12 | 1,200,000 | 161 MB | 134 | 8 MB | 51 MB | 140 MB |
| 1,000 | 1,000,000 | 1 | 1,000,000 | 137 MB | 137 | 8 MB | 48 MB | 138 MB |
| 1,000 | 1,000,000 | 4 | 4,000,000 | 433 MB | 108 | 8 MB | 49 MB | 138 MB |

Postgres:

| Rules | Firings a week | Weeks kept | Firings kept | Ledger on disk | Bytes a firing | Heap at rest | Heap at most while reading | Process memory at most |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 100 | 10,000 | 1 | 10,000 | 7 MB | 747 | 8 MB | 20 MB | 95 MB |
| 100 | 10,000 | 4 | 40,000 | 21 MB | 513 | 8 MB | 23 MB | 99 MB |
| 100 | 10,000 | 12 | 120,000 | 49 MB | 405 | 8 MB | 27 MB | 101 MB |
| 100 | 100,000 | 1 | 100,000 | 42 MB | 420 | 8 MB | 27 MB | 101 MB |
| 100 | 100,000 | 4 | 400,000 | 143 MB | 357 | 9 MB | 27 MB | 102 MB |
| 100 | 100,000 | 12 | 1,200,000 | 412 MB | 342 | 9 MB | 27 MB | 103 MB |
| 100 | 1,000,000 | 1 | 1,000,000 | 327 MB | 326 | 8 MB | 27 MB | 102 MB |
| 100 | 1,000,000 | 4 | 4,000,000 | 1,267 MB | 316 | 8 MB | 26 MB | 103 MB |
| 1,000 | 10,000 | 1 | 10,000 | 10 MB | 973 | 8 MB | 43 MB | 121 MB |
| 1,000 | 10,000 | 4 | 40,000 | 40 MB | 1,001 | 8 MB | 50 MB | 128 MB |
| 1,000 | 10,000 | 12 | 120,000 | 96 MB | 798 | 8 MB | 54 MB | 130 MB |
| 1,000 | 100,000 | 1 | 100,000 | 58 MB | 575 | 9 MB | 53 MB | 129 MB |
| 1,000 | 100,000 | 4 | 400,000 | 202 MB | 504 | 8 MB | 48 MB | 125 MB |
| 1,000 | 100,000 | 12 | 1,200,000 | 507 MB | 422 | 8 MB | 52 MB | 133 MB |
| 1,000 | 1,000,000 | 1 | 1,000,000 | 377 MB | 377 | 8 MB | 48 MB | 133 MB |
| 1,000 | 1,000,000 | 4 | 4,000,000 | 1,322 MB | 330 | 8 MB | 58 MB | 143 MB |

Measured on GitHub's `ubuntu-latest` runner (Ubuntu 26.04, amd64), Go
1.26.11, with Postgres 18.6 in a service container on the same runner, at
commit `60e1f1d1`, by `.github/workflows/sizing.yml` run by hand with
`big`. The SQLite ledger is its file with its WAL, after the checkpoint,
and was not vacuumed (serve doesn't vacuum it either; SQLite reuses the
pages rows leave). The Postgres ledger is its schema's tables with their
indexes and TOAST (`pg_total_relation_size`); the server's own files (its
WAL, the catalogs, other databases) are not in it. Each hourly run writes
the rows of the days and the week it falls in again, which leaves the old
ones dead until the table is vacuumed: a server's autovacuum does it in
the hour between two runs, but the test writes a week in seconds, so it
runs `VACUUM` (not `VACUUM FULL`) on the tables itself after each run.
Without it, a thousand rules at 10,000 firings a week took 54 MB at one
week, not 10. Autovacuum's defaults wait until about a fifth of a table's
rows are dead, so a server's tables may hold up to about that much more
than these (computed, not measured); with autovacuum off they keep
growing.

Heap is Go's heap in use, after a garbage collection at rest, and the most
sampled while the pages were read, above the 28 MB the test binary held
before serve opened the ledger; it counts garbage not yet collected, so a
`GOMEMLIMIT` holds it lower. Process memory is the process's peak resident
set (`VmHWM`), which holds that binary and, on SQLite, SQLite's page
cache: a pod's `resources.limits.memory` counts it, not the heap alone. A
Postgres server's own memory isn't in it. The firings are spread evenly
over the rules, each with a `service` of six, a `pod` of 50 and a
`severity`, and 40 incidents a week: a ledger of more labels, or longer
ones, takes more a firing.

What grows the ledger is the firings kept: on SQLite the bytes a firing
fall from about 250 to 100 as the weeks pile up, since a rule's rows for
each day and week are spread over more firings. A thousand rules cost more
a firing than a hundred: at 12 weeks, 37 bytes more at 100,000 firings a
week (134 against 97) and 103 more at 10,000 (237 against 134). Postgres
takes about three times SQLite's a firing: at 12 weeks and 100,000 a week
342 bytes against 97, and 422 against 134; at a million a week and 4 weeks
316 against 98, and 330 against 108. Incidents (40 a week here) are in the
sizes above; tasks, comments and teams were not written, and are rows of
people's own, not of each firing. The heap at the most grows with the
rules, not with the firings kept: 20 to 27 MB at a hundred rules and 42 to
58 at a thousand, on every row of either ledger, four weeks of a million
firings a week included (26 and 49 MB on SQLite, 26 and 58 on Postgres).
The process memory at the most was 95 to 143 MB on every row.

How long it keeps: `--keep` (default 400 days) drops firings older than
that, and `--keep-activity` (default 800 days, never less than `--keep`)
the activity log's; `--keep 0` keeps everything. The grid stops at 12
weeks, and at 4 at a million firings a week; past that, the default's 400
days (57 weeks) included, the disk is computed from the bytes a firing of
the longest row, not measured. At 100,000 firings a week the 400 days hold
about 5.7 million firings: some 0.55 to 0.76 GB on SQLite (97 to 134
bytes), 1.9 to 2.4 GB on Postgres (342 to 422). At a million a week they
hold about 57 million: some 5.6 to 6.2 GB on SQLite (98 to 108 bytes), 18
to 19 GB on Postgres (316 to 330).

The replay's own memory is on top of this, and is what `lapilli preflight`
estimates ([above](#before-it-is-deployed)): what it says a run takes is
not in the numbers here. To set the chart, from the nearest row:
`serve.ledger.size` (SQLite's volume) is the weeks kept times a week's
firings times the bytes a firing, and half as much again for growth (the
default `2Gi` holds about 10 million firings at 135 bytes with the half to
spare, computed), and room for a copy of the ledger, which an upgrade of its
schema keeps on the same volume (`--ledger-copies`, 1 by default: the copies plus one times the
ledger, and a quarter more, while it is upgraded); a Postgres ledger (`serve.ledger.postgres`) is sized the
same way from its own table, with autovacuum's fifth on top.
`resources.requests.memory` is the process memory above, and
`resources.limits.memory` that and what `lapilli preflight` says a run
takes. The chart's defaults (a request of `256Mi`, a limit of `1Gi`) are
above the process memory of every row here, without a run's replay.

Reproduce it, on your machine (SQLite, without the million a week: about
nine to eleven minutes, and the ledgers under `TMPDIR`, deleted as each is
measured, the largest 161 MB):

```sh
LAPILLI_SIZING=1 LAPILLI_SIZING_OUT=sizing.md \
  go test ./internal/serve -run '^TestSizing$' -v -timeout 60m
```

`LAPILLI_SIZING_BIG=1` adds the million a week (the largest ledger then
433 MB on SQLite), and `LAPILLI_TEST_POSTGRES=postgres://...` measures
Postgres ledgers instead, each in a schema of its own made and dropped in
the database it names. The tables above are the workflow's: `gh workflow
run sizing.yml -f big=true` took about an hour for SQLite and 45 minutes
for Postgres on the runner.

## Teams, quiet windows and tasks

It isn't only to look at. Teams own rules (by a note, a name pattern, or
labels, in that order: a team that owns by labels can't take a rule another
team's pattern names) and incidents, so the dashboard, the rules and the tasks can be shown for
one team. Rules that say whose they are in a label (`team`, `owner`,
`squad`, or those `--team-labels` names) make their teams with one press:
the Teams page suggests one for each value on rules no team owns, and a
rule's page says how its team was found. A rule keeps a note: its team, whether to keep, tune or retire
it, its runbook. A quiet window (a deploy, maintenance, a load test)
excuses the firings in it that caught nothing, so expected noise doesn't
weigh on a rule's precision. A suggestion on the dashboard becomes a task
with a press, with a team, an assignee, a due date, a status and a link
to the issue in your tracker, and rules, incidents and tasks take
comments. A quiet window can repeat every day or every week, for a
nightly batch or a weekly release; every month, on a day (`15`), the last
(`last`) or a weekday of the month (`first sat`), for maintenance; or by a
cron expression (`0 2 * * 6`), hourly at most. Its start and end are its
first repeat, which must be one of its schedule's times, and each repeat is
shorter than the time between two; daylight saving is counted on the
calendar, as the reports' is. A quiet window can also be a team's: it
excuses only the firings of rules the team owns, and its page names the
team of each firing it excused. A team can keep its own working hours,
hours asleep and time zone, or its shifts (on the teams page, or
`work_hours`, `sleep_hours`, `tz` and `shifts` in the teams API): its rules'
firings that caught nothing are counted asleep and off hours by those, every
other rule's by `--work-hours`, `--sleep-hours`, `--tz` and `--shifts`. All of it is in the same ledger,
through the UI or the API; see [docs/design/work.md](design/work.md).

## Where the weekly digest goes

The weekly digest can go where each team reads it. `--team-digest TEAM=FILE`
posts a team its own rules and incidents, to the Slack-style incoming webhook
whose URL is in the file, and a team nothing happened to hears nothing.
`--notify-webhook-file` gets `digest.ready`, for everyone and for each team, with
the numbers as JSON and the report as `text`, for any chat or script to pass on.
`firings` is `caught` and `nothing` together, the firings not judged in
`nothing` as they always were, and `unjudged` says how many of them there
were: the text says those apart from the firings that caught nothing.
`text` is the report as written, from rule names and incident titles others
wrote, so escape it for where it goes; `slack_text` is it as the Slack digest
posts it, with mentions and links escaped, whatever `--chat-format` says. The other fields that name things
(`noisy_rules`, `spare_rules`, `sources`, `notifications.most_for_nothing`,
`notifications.by_receiver`) are as written too: escape them as well. What
is escaped in what Lapilli posts to a Slack-style webhook goes by its chat's
format ([below](#teams-and-google-chat)); with the default, `slack`, only
Slack's markup is escaped (`<!channel>`, `<@U…>`, `<URL|text>`): a chat that
takes it and reads markup of its own, such as Mattermost or Rocket.Chat,
may read a mention (`@channel`, `@all`, `@here`) or a Markdown link (text in
brackets, a URL after it in parentheses) in a rule's name or an incident's
title as one, notifying a channel or linking elsewhere. Post there through
something that escapes it for that chat.
Over twelve weeks, the digest also names the rules that are spare. With any
catch judged only by an impact signal that reads a metric the rule reads too
([impact](impact.md#a-signal-that-reads-the-alerts-metric-too)), it says so in
a line with the lines about precision, in `--lang`, a team's over its own
rules, and `white_own_metric` is a field of `digest.ready`; with none, it is
as it was.

The text starts, after the report's first lines, with what to do
([design](design/digest.md)): the overview's What to look at
for whom the digest is for (eight items at most, less those about incidents
no alert caught and about impact windows), then `Missed:` for each of the
week's incidents no alert caught (five at most, the latest first, each with
the rules that nearly caught it and the change that would have), `Impact
windows to decide:` over the last four weeks, and `Tasks:` with the overdue
ones and then the open ones last changed, five at most. With none of them it
is one line, "Nothing to look at this week." The pages are linked under
`--external-url`. Each line is cut at 300 characters, with an ellipsis in the
rule name or title.

`digest.ready` also carries `numbers`, which has what a section of a report
has, for the week: `look` (`items`, each with `kind`, `rule`, `incident`,
`text`, `do`, `window` and `url`, empty without `--external-url`;
`impact_windows_to_decide`; `tasks`, with `open`, `overdue`, `done` and
`items`, each with `id`, `title`, `due`, `overdue` and `url`), `summary` (the
week before it is the one before), `noise`, and `missed` (each incident with
`near_misses`, each a `rule` and its `change`; `near_misses` counts the rules
that nearly caught them; ten incidents at most, `more` when there are more).
The text's tables line up only in a fixed-width font in which a wide
character (Korean, Japanese) is two columns, as a terminal's: a mail or a
page that pastes them won't line up, so build those from `numbers`. Fields
that name things are as written, as above.

## Teams and Google Chat

`--chat-format [NAME=]FORMAT` (repeatable) says what a Slack-style
destination's chat takes: `slack`, the default; `teams`, a Microsoft Teams
Workflows webhook, sent an Adaptive Card; or `google-chat`, a Google Chat
space's webhook. `FORMAT` alone is for every Slack-style destination, and
`NAME=FORMAT` for one, over that, in whatever order: `slack`
(`--slack-webhook-file`), `team:TEAM` (`--team-digest`) or a `--report-dest`'s
name. The webhooks that take JSON (`--notify-webhook-file`, `--webhook-dest`)
have none. In the chart, `report.chatFormat` and `serve.chatFormats`
(`{team:payments: teams}`). `lapilli verdict --chat-format FORMAT` says it
for its report.

```sh
lapilli serve … --slack-webhook-file /run/secrets/chat --chat-format google-chat \
  --team-digest payments=/run/secrets/payments --chat-format team:payments=teams
```

In a Teams card, a report and a line are shown as written, with no Markdown
read, a report in a fixed-width font; a link is a line of its own. In Google
Chat, a report is in a code block, and a zero-width space follows each `<`
of a name from outside, so that it mentions no one and links nowhere;
`*`, `_` and `~` in a name may still show as formatting. A template is the
chat's markup, as the admin wrote it: Markdown in a Teams card, Google
Chat's own in Google Chat, with each field's value escaped for it. A post is
cut, ending `…`, to what the chat takes (27,000 bytes in Teams, 31,000 in
Google Chat); Google Chat takes about one message a second in a space, and a
post it refuses is tried again, as any is.

These formats are checked against the vendors' documentation and test
servers, not yet against a real Teams or Google Chat space.

## Reports on a schedule

Reports go on schedules people set themselves, on the Reports page or with
`/api/v1/reports`: `daily@09:00`, `weekly mon@09:00`, `monthly 1@09:00` (or
`last`), or a cron expression such as `0 9 * * 1-5`, hourly at most, in the
ledger's zone or the team's. A preset covers the day, the week from Monday or
the month before it; a cron expression, the time since the one before, or a
span given with it (`24h`, `7d`). A report is for everyone or one team, and
holds the sections picked: `look` (the digest's first block: what to look
at, the incidents no alert caught and the impact windows and tasks),
`summary` (beside the span before; its `nothing` counts the firings not
judged, `unjudged` says how many of them there were), `noise` (and what
turned noisy; each rule's `nothing` and `unjudged` likewise), `missed`,
`woken`, `notifications`, `replay`, `sources`,
`tasks`, `content`, for a week or longer, `suggestions`, and `firings`
(below). `suggestions` says the longer `for`s and, after them, the
`keep_firing_for`s of the week; its numbers have them as `suggestions` and
`keep_firing_for_suggestions`. It goes to
destinations by name, never a URL typed in a page: `--report-dest NAME=FILE`
(repeatable, a Slack-style incoming webhook; in the chart,
`serve.reports.destinations`), `slack`, `team:NAME`, and `webhook`, which gets
`report.ready` with each section's numbers as JSON and the text as `text` and
`slack_text`; the fields that name things are as written, so escape them as
`digest.ready`'s. Each report is sent once for each span, through the outbox,
when the ledger has the span, or with what there is, saying so, once it fell
due six hours ago or half the time to the one before, whichever is less;
after a restart, only the last one due, and only while less time has passed
since it fell due than between it and the one before. A time daylight saving
skips falls due when the clocks jump; a repeated time, the first time.
Admins make and change reports; everyone sees them and a preview of each.
A team's editors, and editors, make a team's, sent to the team's own
destination (`team:NAME`).

`firings` lists the span's firings one by one, for a receiver that makes
something of its own of each: a review item for each alert that keeps
coming back, say. In `report.ready`, `numbers.firings` is `items`, the
firings that started in the span, each as `/api/v1/report`'s `firings[]`
has it ([fields](numbers.md#the-reports-fields)) with its rule's `severity`
and `team` as the CSV's columns have them, in order of their start, then of
their rule; `total`, how many there were; and `truncated`, true when it
lists only the first of them. It lists 5,000 at most, and `items` is 1 MiB
of JSON at most, whichever comes first: receivers often cap what a post
may carry at a few MiB, and a post one refuses is tried again, ten times
over about eight hours, then not at all, so `report.ready` keeps well under
that. A team's report lists its own rules' firings alone, judged by the
incidents it owns. Its line in the text says only how many, and how many
it lists when it was cut; the rules' names and the labels in `items` are as
written, so escape them as `digest.ready`'s.

The weekly digest is shown first among them. The flags define it until an
admin changes it on the Reports page or with `PUT /api/v1/reports/digest`
(`{"schedule": "weekly tue@10:00", "dests": ["slack", "ops"], "enabled":
true}`): from then on the ledger does, `--digest` isn't used (the log says
so at start), and the flags only name where it can go, now any destination,
a `--report-dest` too. It stays weekly, of the week from Monday, and its
suggestions are worked out at its time whether it is sent or not. A rule
changed within the week is given none that week; the others are. A week
sent isn't sent again, before or after the change, to old destinations or
new; a week that falls due while it is off is passed over; and moving its
day never sends an older week. `DELETE /api/v1/reports/digest`, or "Back to
the flags", gives it back to the flags; see
[docs/design/reports.md](design/reports.md) and
[docs/design/serveops.md](design/serveops.md).

## Notices to a webhook and Slack

What happens (a task made, assigned, done or overdue, an incident written
down, a quiet window kept, a comment) can be told to a webhook, as JSON,
with `--notify-webhook-file`, and to Slack, as a line in `--lang`, with
`--notify-slack`. A tracker, a chat or a script takes the webhook; with
`--notify-webhook-secret-file`, each post to it is signed, so the receiver
can tell it came from this Lapilli
([Signed posts to the webhook](#signed-posts-to-the-webhook)). To keep
tasks in step with issues in GitHub, GitLab, Jira (Cloud or Data Center),
Linear, Azure Boards, Shortcut or YouTrack, run the
tracker's script in [recipes/trackers](../recipes/trackers) every few minutes
with `--tasks-token-file` (below). Notices are written in the
same transaction as what they tell of and sent after, so a receiver that
is down holds nothing up and misses nothing it comes back for.

## Whether Lapilli earns its keep

Whether Lapilli itself earns its keep is on the Outcomes page (`/outcomes`),
worked out
from the same ledger. Each change to the rules it reviewed is measured: the
replay of the week before was its prediction, and the four weeks either
side are what came of it, as firings a week, incidents caught, firings
fewer since than at the rule's rate before (a rule written counts as
more), and whether it came out as predicted: within a quarter, or two
firings a week, of what the replay said, scaled by how the week before it
compares with the weeks before it. One that didn't says which way: it fired
more than predicted, or fewer (`off`: `more` or `fewer` in the API). Beside them: the weeks before
`lapilli serve` began and the latest (precision, firings and ● a week,
incidents missed); whether the record is kept up (two weeks without an
incident written down is flagged, since every firing then reads as ●;
impact windows to decide; failed runs; rules not replayed); and whether it
is used (edits and by how many people,
suggestions acted on, tasks done). The overview sums it up, the digest has
a line of it, `/api/v1/outcomes` has it as JSON, and `/metrics` has
`lapilli_serve_firings_avoided`, `lapilli_serve_rule_changes`,
`lapilli_serve_incident_last_timestamp_seconds` and `lapilli_serve_edits`,
so an alert can say when the record goes quiet. Nothing is sent anywhere,
and reading a page isn't counted.

The count of changes measured, as predicted, and not (more, or fewer) is a
track record of how far a replay here has held, and it is shown beside each
new backtest. On a proposal's page, under its backtest, it is one quiet
line, then another for the proposal's own rule when a change to it was
measured, linking to the Outcomes page. A pull request's comment ends with
one line, and `compare` of the MCP answers with it. It is the outcomes'
own count, worked out by the same code for the same hour, and is left out
while nothing has been measured. It says how far this deployment's history
and rules have let a replay predict the week before a change; it doesn't
make the new backtest's numbers more or less right.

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

## Signing people in

It listens on `127.0.0.1:8080`. To serve it at a URL people open, sign them
in, one way of three ([docs/design/signin.md](design/signin.md)):

- `--oidc-issuer`, `--oidc-client-id` and `--oidc-client-secret-file`:
  lapilli signs people in itself with any OpenID Connect provider, as
  Grafana and Argo CD do, and keeps a session in a signed cookie;
  `POST /auth/logout` ends it. Register `--external-url`'s `/auth/callback`
  as the client's redirect URI. An API client or an agent sends an ID token
  the provider gave this client as a bearer token, or, with no person
  behind it, a service account's token (below).
- `--proxy-jwt google-iap`, `aws-alb` or `jwks`: the JWT a sign-in in front
  signs (Google Cloud's Identity-Aware Proxy, an AWS Application Load
  Balancer's sign-in, oauth2-proxy and the rest), checked against its keys
  on every request.
- `--user-header`: the plain header a proxy that signs people in sets, so
  changes are recorded under it; the proxy must then be the only way in.

With the first two, every page and API call but the health checks needs
someone signed in, and only those a role names come in: an identity
provider signs in whoever it knows, which for a public one (Google's for
any account, GitLab.com, GitHub through Dex, a multi-tenant Entra ID app)
is anyone. `--viewers` names who may look; `--editors` and `--admins` who
may change. `--user-claim` (`email`) and `--groups-claim` (`groups`) name
the person and their groups, and `--oidc-hosted-domains` checks Google's
Workspace domain. `--read-only` takes no changes. With `--editors` and
`--admins`, people or groups (`--groups-header`, `--groups-claim`), only
editors may write and only admins may change the settings and the teams;
the rest may only look. Lists take `*@DOMAIN`, everyone whose name ends in
`@DOMAIN`, and `*`, everyone signed in, which with a sign-in of lapilli's
own gives a role only once `--viewers` says who comes in. Write
`user:NAME` or `group:NAME` where someone could pick a name that is a
group's. A name that begins `sa:` is no person's: it is a service account's
(below). Sessions are signed with `--session-key-file`'s key, or one made
for the process; with an http `--external-url` (this machine only), give
it a name of its own under `.localhost`, as cookies aren't kept to a
port.

## Who may change what

With no roles, who may change what depends on where it listens. On
loopback alone (`127.0.0.1`, `localhost`, the default), everyone who
reaches it is an admin: that is this machine's users. Beyond it (`:8080`,
as the chart listens, a pod's address), everyone may only look, since every
pod or machine that shares its network can reach it; give roles behind the
proxy, or `--everyone-admin` to let everyone change anything anyway. The
log says at start which applies. (Before 0.28.1, everyone was an admin
wherever it listened.) With `--oidc-issuer` or `--proxy-jwt`, loopback
makes no one an admin: everyone signed in may only look until roles say
otherwise, and `--everyone-admin` is refused.

With `--admins`, admins can also give roles on the Roles page (from the
Teams page) or with `/api/v1/roles`, kept in the ledger: an editor's, of
every team or of one, to `user:NAME` or `group:NAME`. A team's editors
change that team's tasks, quiet windows and reports, notes on the rules it
owns, and comments on what is its, and nothing of another team's or of
everyone's; the ledger checks each in the write. The UI never makes an
admin or an approver, and can't take away a role the flags give: those stay
`--admins`, `--editors` and `--approvers`. An approver may also comment
on the proposals they may approve, with no editor's role. Only admins see who
holds a role. A team removed takes its editors with it. A team's name is unique in
any letter case. With `--config`, the roles it declares (`grants`) are
taken away there alone.

A role given in the UI or the API may end: give it an end date on the Roles
page, or `expires` (RFC 3339) to `POST /api/v1/roles`. Past it the role is
not applied, and the Roles page lists it as ended until an admin takes it
away. The date's own day is the role's last. In `--config`, `until:` beside
`user:` or `group:` does the same (a day, `2026-12-31`, or a time); a file
whose `until:` doesn't parse is refused whole, as the rest of its mistakes
are. The roles the flags give don't end.

### Service accounts

A CI job, a script or an agent with no person behind it signs in with a
service account's token. A service account is a name of its own, `sa:NAME`
(lower-case letters, digits and `-`, up to 64), with a role: a viewer, or
an editor of every team or of one, as a role given in the UI is. It is never
an admin or an approver. It may end, and then none of its tokens is taken.
Admins make them on the Roles page or with `/api/v1/service-accounts`
([docs/api.md](api.md#service-accounts)), only with `--admins` and a
sign-in that names people (the same as roles given in the UI).

A token is `lapilli_sa_` and 52 characters. It is shown once, when an admin
makes it, on a page that is not kept; Lapilli keeps its SHA-256 and its last
four characters, to tell it apart in a list, never the token. It ends in 7,
30, 90 or 365 days (90 unless another is chosen), or never; the Roles page
says who made it, when it was last used (at most once a minute is written)
and when it was taken back. A token taken back, or ended, is refused from
the next request on every replica.

```
curl -H "Authorization: Bearer lapilli_sa_..." https://lapilli.example.com/api/v1/me
```

A token is told by its prefix before anything is read as an ID token, with
`--oidc-issuer` (where it takes the place of an ID token as the bearer, and
`--oidc-bearer=false` doesn't refuse it), `--proxy-jwt` and `--user-header`.
A token that isn't one the ledger holds, has ended or was taken back, or is
of an account that ended or was removed, is refused with 401 and
`WWW-Authenticate: Bearer error="invalid_token"` with one of a few fixed
descriptions, never what the token held. Where roles aren't kept, it is
refused too, with a description that says service accounts aren't on. A
request that a sign-in in front also names someone in (`--user-header`,
`--groups-header`, the JWT of `--proxy-jwt`) and that carries a token is
refused with 400: two identities, and no way to tell which it is. A machine
let through an Identity-Aware Proxy or a load balancer as its own identity
needs no token: give that identity a role as anyone's.

What a token may do is what its account's role may, as for a person, but:

- it never approves or undoes a change;
- what it proposes (through MCP, or the API) is kept under `sa:NAME`, counts
  against the account's own proposals an hour, and can't be approved by the
  person who made the token it came with;
- it never sees the Roles page, or who holds a role.

A team removed takes the service accounts of its own, and their tokens,
with it. The activity log notes each account and token made and taken away,
under the admin who did it, and what an account writes under `sa:NAME`.
`--config` declares none: a file holds no secret, and a token made from one
would be one.

`--proposals-expire 30d` closes a proposal nobody approved within thirty
days as expired, so its rule can have another; off by default.

## Behind a proxy

With `--user-header`, the proxy must be the only way in. The chart's
`serve.networkPolicy` lets in only the proxy (or the ingress controller,
the Gateway, the load balancer in front), and Prometheus only to
`/metrics` on a port of its own (`--metrics-listen`). With
`serve.userHeader`, the chart refuses to go without it. The chart serves
the UI at a URL with `serve.service` (a LoadBalancer or NodePort),
`serve.ingress` or `serve.httpRoute` (Gateway API), and `serve.signIn`;
its README has each cloud's load balancer. A proposal's backtest takes up
to `--timeout`; a proposal for many rules starts none after twenty seconds
and says which weren't tried. Where the proxy in front gives a request less
than `--timeout` (30 seconds by default for some load balancers' backends),
raise it for `POST /proposals` and `POST /rules/bulk`, or lower
`--timeout`.

Posts from other sites are refused, and the pages run no scripts. Only host
names it is reached by are answered, so a page elsewhere can't point a name
of its own at it (DNS rebinding):

- an address, `localhost`, and names under `.svc`, `.cluster.local` or
  `.internal`;
- the name in `--external-url`;
- what `--allowed-hosts` adds, such as the name a proxy passes on.

Others get 421.

## Installing and upgrading

In the chart, `mode: serve` runs it as one replica with the ledger on a
PersistentVolumeClaim, behind a ClusterIP Service:

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
kubectl -n monitoring port-forward svc/lapilli 8080
```

A release that changes the ledger's schema upgrades the ledger as it
starts, and the releases before can't open it after. A SQLite ledger is
copied first, on its volume (`--ledger-copies`), to go back to; a Postgres
ledger isn't, so back the database up before such an upgrade
([Going back after a schema upgrade](../charts/lapilli/README.md#going-back-after-a-schema-upgrade)).

The log goes to stderr as text lines. `--log-format=json` (chart:
`serve.logFormat: json`) writes one JSON object a line instead, with `time`,
`level`, `severity` (`DEBUG`, `INFO`, `WARNING` or `ERROR`, the words Google
Cloud's log reads), `message` and then the line's own attributes, so that a
log collector that reads JSON tells INFO from WARN. net/http's own errors are
lines of the log in either format. A line written before the log starts (a
wrong flag, a renamed flag's notice, a failure to start) is plain text on
stderr, as is a crash.

## Before it is deployed

`lapilli preflight` takes serve's flags, as serve reads them, and says
what serve will meet, before it is deployed: whether it reads the rules
and how many it can replay, whether it reaches the history and signs in to
it, whether Grafana's token reads what serve reads, what the files and the
tokens hold, the ledger it would open, and how many requests an hourly
run, the backfill and what is asked beside them will make, how long they
take under `--max-rate`, over how many nights of `--catch-up-hours`, and
how much memory to give the pod (docs/design/preflight.md). Each item is
ok, a problem or unknown, with why, and for a problem what to change:

```sh
lapilli preflight --rules alert-rules/ --prometheus http://prometheus:9090 \
  --max-rate 0.5 --catch-up-hours 01:00-06:00 --catch-up-rate 0.5
```

```
lapilli preflight: 12 items: 10 ok, 0 problems, 2 unknown; 4 requests asked
ok       rules.read          203 alert rules (Prometheus), 40 recording rules, from --rules
ok       rules.replayable    203 can be replayed
ok       history.reach       [--prometheus] answered vector(1) in 38ms, with no credentials
unknown  history.alerts      no firing alert in the last day, or no ALERTS kept: memory is the caps'
                             bound
...
ok       ledger.sqlite       a new ledger: serve makes it, at schema 019
Estimates
ok       hourly run          about 253 requests a run, the most 430, 6,054 a day: at --max-rate 0.5
                             a run takes 8m at least, the most 14m; once caught up, with what is
                             asked beside them, 14% of --max-rate
ok       backfill            12,040 requests over 28d, 28 pieces of a day at most, the most 430: at
                             least 6h41m at 0.5 a second
                             why: each day's in 14m at most, within --timeout 50m
ok       nights              2 nights at least, in 01:00-06:00 at 0.5 a second, 9,000 of the
                             backfill's requests a night
ok       memory              no firing read: at most 5.2 GB, the caps' bound (8 x 10,000,000 x 64
                             bytes, beside 64 MB of caches), which --parallel and --max-samples
                             set: the most a run can take, not what one takes, which is worked
                             out from a day of the history's alerts when it has any
```

Memory is the item to read twice. `lapilli preflight --offline` reads no
firing, so it gives the caps' bound: `--parallel` times `--max-samples`
times 64 bytes, beside the caches. That is the most a run can take, not an
estimate of what it will. Run `lapilli preflight` against the history for
what the rules take, and set the chart's `resources` from it (its defaults
are a request of 256Mi and a limit of 1Gi, under the bound at the default caps).

It writes nothing and replays nothing, held by the code: every request it
sends goes through an allowlist that refuses any other before it is sent
(the history's `vector(1)` and a day's count of ALERTS; the rules, the data
sources and the notifications Grafana is read for; the sign-in's discovery
and keys; the clouds' credentials; and, with `--changes`, what a token or a
cloud's identity may write: Grafana's list of the token's actions, IAM's
policy simulator, Cloud Resource Manager's `testIamPermissions`, Azure's
permissions, deny assignments and locks, OCI's policies), the ledger is
read through a probe that
opens SQLite read-only and Postgres in read-only transactions, and no rule,
`--impact` nor `--guard` is evaluated. What the clouds' credential chains
do of their own is outside the allowlist: Google's metadata server (and
whether it is there, off Google Cloud), the Azure CLI (which may write its
token cache), OCI's instance and resource principals and OKE's workload
identity (its auth service's POST among them), and the processes AWS's
`credential_process` and Google's executable credentials start. What it prints is redacted as a
pull request's backtest comment is. It exits 0 with no problem, 1 with
one (or an unknown, with `--fail-unknown`), 2 when the flags are wrong;
`--json` gives the report with ids and fields that stay the same
(docs/numbers.md). Run it where serve runs, with its service account and
volume, as a Job or `kubectl run` of the image; in CI, `--offline` asks
nothing, reads no secret's file nor `--ledger-url-file`, and works out what
needs no credential: the flags, the rule files, `--config` and the
estimates of requests and time. With `--changes`, it asks what
`--changes-grafana-token-file`'s token and each `--changes-*` identity may
write, of an API that says so without anything being written
(`grafana.write`, `changes.aws`, `changes.azure`, `changes.google`,
`changes.oci`): AWS's needs `iam:SimulatePrincipalPolicy` on the role's own
ARN, Azure's `Microsoft.Authorization/permissions/read`,
`denyAssignments/read` and `locks/read`, and OCI's that the user may
inspect groups, users, compartments and policies in the tenancy, or the
item is unknown; an OCI policy with a condition is never counted as a
grant. A Mimir's or a Cortex's `rules:write` can't be known without
writing: unknown. With `--backtest-listen` ([below](#pull-request-backtests)),
it reads `--backtest-trust` as serve reads it at start and says what serve
does with it (`backtest.trust`: the entries by their names, CIs and the
claims they pin, never what a claim is pinned to; or why serve stops), asks
each issuer the file names for its discovery document and keys, once, as a
token's first check would (`backtest.issuers`; GETs of those alone, the
keys at the issuer's own origin or the entry's `jwks_url`), and estimates
the lane: the hourly runs timed at `--max-rate` less `--backtest-share`
too, as while a backtest runs, and how many requests a backtest, and how
many days of ten of the rules changed, fit in `--backtest-timeout`
(`estimate.backtests`). The trust file needs no credential, and is read
with `--offline` too; a plain token's file isn't, then.

## The ledger in Postgres

A SQLite file is one disk's. To keep the ledger where you keep the rest, with
its backups, point in time recovery and failover, give `lapilli serve` a
Postgres database, 15 or later (docs/design/postgres.md):

```sh
umask 077   # the file only you can read
cat >ledger-url <<'URL'
postgres://lapilli:PASSWORD@db.example:5432/lapilli?sslmode=verify-full
URL
lapilli ledger copy --ledger lapilli-ledger --to-url-file ledger-url   # once, with serve stopped
lapilli serve --ledger-url-file ledger-url --rules rules/ --prometheus http://prometheus:9090
```

The connection string is read from the file, as pgx reads one, and said
nowhere: not in a flag, a log, an error, a page, `/metrics` or an answer to
an agent. To another machine, say `sslmode=verify-full`: a string that says no
`sslmode`, or pgx's default `prefer`, which checks no certificate and falls
back to none, is refused at start; `require` or `disable` is taken at its word,
and serve warns. Give the database to the ledger's role alone (`REVOKE CONNECT
... FROM PUBLIC`). Every page, report and answer is what the
SQLite ledger gives from the same writes, and the tests run on both.
`lapilli ledger copy` copies a ledger into an empty one, a SQLite ledger
into Postgres or one back, in one transaction, and reads both back to
check; it is refused while serve holds the ledger. In the chart,
`serve.ledger.postgres.secret` names the Secret holding the string, and no
PersistentVolumeClaim is made.

## Several replicas

On a Postgres ledger, `lapilli serve` runs as several replicas
(docs/design/replicas.md). One leads, on a lease the database keeps, and
runs what must run once: the runs and the backfill, the jobs, the digest
and the reports, the outbox, changes carried out, the rules watched, the
on-call feeds. Every replica serves the UI, the API, MCP, sign-in and the
ports that take alerts and incidents, and writes what it is sent. A
follower takes the lease within some 17 seconds of the leader being killed
or cut off (15 s measured, the leader `SIGKILL`ed), within 2 when it
stops; the old leader stops first, by its own clock, and what it would
still write as the leader is refused in the database. Notices are claimed
one at a time, so two leaders for a moment send none twice. A write on one
replica shows on the next request to any other. In the chart:

```sh
helm upgrade lapilli ... --set serve.ledger.postgres.secret.name=lapilli-ledger --set serve.replicas=3
```

They roll one at a time, with a PodDisruptionBudget; `/readyz` and
`lapilli_serve_leader` say which pod leads. More than one replica needs
Postgres: the chart refuses `serve.replicas` above 1 on a SQLite ledger,
and a sign-in of lapilli's own needs the session key from a Secret of your
own, which every pod mounts. From 0.35 or before, upgrade with one
replica first: its pod holds the ledger alone, and refuses new ones until
it stops.

A pod told to stop gives the lease up at once, and with `--shutdown-delay`
(the chart's `serve.shutdownDelaySeconds`, 5 s with more than one replica)
answers on every port for that long, `/readyz` answering 503, while the
Service's endpoints and a load balancer learn it is going; then it lets
the requests under way finish, 10 s at most. A request whose time runs
out, or that a ledger lost ends, is answered 503, to be asked again.

## Pull request backtests

A CI job can backtest a pull request's rules through serve, with serve's
access to the history and its record, and post the same comment
`lapilli verdict --compare --changed-only --markdown` writes: no metric
credential in CI, the incidents and impact windows serve keeps judging the
firings, and one quota for both (docs/design/backtests.md). Off unless
given:

```sh
lapilli serve --rules rules/ --prometheus http://prometheus:9090 --max-rate 2 \
  --backtest-listen :8084 --backtest-trust /etc/lapilli/backtest/trust.yaml
```

### The port and who may ask

The port takes `POST /v1/backtests`, and `GET` and `DELETE
/v1/backtests/{id}`, and nothing else (the API is in
[docs/design/backtests.md](design/backtests.md), "Flags and API").
[recipes/backtest](../recipes/backtest) sends it the rules in its serve
mode (`LAPILLI_SERVE`, and the action's `serve-url` and `audience`),
reads the report back, and posts it as its own. The trust
file says who may ask, each entry
a CI's issuer of ID tokens or a plain token, and is read at start: one
that can't be used stops serve from starting.

```yaml
trust:
  - name: alerts                 # what the log, /metrics and Run history call it
    issuer: https://token.actions.githubusercontent.com
    audience: https://lapilli-ci.example.com
    claims:                      # each exactly this, as a string
      repository_id: ["123456789"]
      event_name: pull_request
    days: 14                     # the most one of its backtests replays
    hourly: 30                   # backtests it may start in an hour
  - name: monitoring-gitlab
    issuer: https://gitlab.example.com
    ci: gitlab                   # known from the issuer for gitlab.com
    audience: https://lapilli-ci.example.com
    claims:
      project_id: "42"
      pipeline_source: merge_request_event
  - name: monitoring-bitbucket
    issuer: https://api.bitbucket.org/2.0/workspaces/example/pipelines-config/identity/oidc
    audience: https://lapilli-ci.example.com
    claims:                      # as Bitbucket writes them, in braces
      repositoryUuid: "{1a2b3c4d-2222-4333-8444-5555555555ee}"
      workspaceUuid: "{4b1d9c2e-7a3f-4e5b-8c6d-0e1f2a3b4c5d}"
  - name: monitoring-azure
    token_file: /etc/lapilli/backtest/azure-token   # 32 characters at least
```

- **An ID token** is checked as a bearer token of `--oidc-issuer` is: its
  signature, by a key of the issuer's (from its discovery document's JWKS
  at the issuer's own origin, or `jwks_url`), by an algorithm of a key
  pair, never `none` or HMAC, and an RSA key of 2048 to 4096 bits; `aud`
  the entry's `audience` and nothing beside it (but, of a Bitbucket
  entry's, its workspace's own, below); `exp` and `nbf`; `iat`
  within the last hour, whatever `exp` says; each claim pinned exactly,
  a string as it is, an integer by its decimal. `jti`, or with none (as
  Forgejo's) the hash of what it says as it was signed, never how it was
  written, starts one backtest, with the body it first came with: sent
  again, with that body or another, 409, its body unread and no key given
  again (two at once, the first not yet kept when the second was read: the
  same body is answered with the same backtest, 200, without its key).
- **The audience** is required, and should be the port's URL. GitHub's
  default (the repository owner's URL), Bitbucket's (a workspace's,
  `ari:cloud:bitbucket:...`), one at the issuer's own origin, `sigstore`,
  and the audiences of AWS STS, Microsoft Entra's token exchange and
  Google Cloud's workload identity federation are refused: a token made
  for one of them could be sent here, or one made here sent there.
- **Pins.** For GitHub Actions (`ci: github`, known from its issuer, an
  enterprise's on GitHub Enterprise Cloud, `.../<slug>`, and GitHub
  Enterprise Server's, `https://HOST/_services/token`), Forgejo Actions 16
  or later, whose tokens carry `repository_id` (`ci: forgejo`, known from
  an issuer ending in `/api/actions`), and GitLab CI (`ci: gitlab`, known
  for `https://gitlab.com`, given for a GitLab of one's own), the entry must pin the
  repository's id (`repository_id`, or GitLab's `project_id`), which may be
  a list, one of them enough; and the event, `event_name` (GitLab's
  `pipeline_source`), to `pull_request` or `push` (`merge_request_event`
  or `push`): another can run a fork's pull request in the repository's
  own context. GitHub's may be `merge_group` too, a merge queue's run,
  taken only of an entry that names it, one of its own beside the pull
  requests': a group holds what someone who may write to the repository
  queued, a fork's pull request among them, run with an ID token in the
  repository's own context ([pr-backtests.md](pr-backtests.md#a-merge-queue)). For Bitbucket Pipelines (`ci: bitbucket`, known from its
  issuer, a workspace's,
  `https://api.bitbucket.org/2.0/workspaces/WORKSPACE/pipelines-config/identity/oidc`),
  the entry pins `repositoryUuid`, which may be a list, and
  `workspaceUuid`, each lowercase in braces as Bitbucket writes them, and
  no event, as its tokens say none. Every other pin is one value,
  `repository_owner_id` among them, which narrows, never replaces, the
  repository's. An issuer known
  neither by its URL nor by `ci:` must pin `sub` and the event, one value
  each, or serve doesn't start; and under every issuer, an event pinned
  is one of those, never `pull_request_target`, `workflow_run` or
  `schedule`.
- **Forks.** A fork's pull request isn't backtested because its CI gives
  its run no token, not because of a pin: a run of a fork's pull request
  in the repository carries the repository's own `repository_id`, as a
  branch's does. GitHub gives a fork's `pull_request` run a read-only token
  and no ID token, unless, on a private repository, "Send write tokens to
  workflows from pull requests" is on: then a fork's run gets one no claim
  tells from the repository's own. Keep that setting off; a workflow's
  `if:` keeps no one out, as the pull request can change it. Forgejo's
  reference says `enable-openid-connect` "is disabled for `pull_request`
  events from forked repositories". GitLab names a fork's merge request by
  the fork's own project (`project_id`), which the entry doesn't pin.
  Bitbucket says "Pull requests from a forked repository don't trigger the
  pipeline"; a fork's own pipelines run in the fork, another
  `repositoryUuid`, and, in another workspace, under another issuer.
- **Bitbucket's audiences.** Bitbucket puts its workspace's own audience
  (`ari:cloud:bitbucket::workspace/UUID`) in every token, beside what the
  step asks for under `oidc: audiences:`. A Bitbucket entry takes a token
  naming its `audience` alone or beside that of the workspace it pins,
  and nothing else: never a third. Such a token is one any service that
  trusts the workspace's own audience takes too, so the step that asks
  for serve's audience asks for no other, and serve is reached over TLS;
  and the other services that trust the workspace (an AWS role made as
  Bitbucket's guide makes it, and the like) should trust an audience of
  their own, which the steps that need them ask for under `oidc:
  audiences:`, rather than the workspace's: a token serve is sent is then
  of no use to them.
  Its token has no `jti`: it is known by what it says, as Forgejo's is.
  It names no pull request, so a Bitbucket backtest takes no other's
  place.
- **A plain token**, for a CI with no ID token serve takes (Azure
  Pipelines, whose token is issued by the Microsoft Entra tenant, an
  issuer every app of it shares; Gitea; Jenkins), is read
  for each request, and refused while it is the same as
  another token serve takes. It is a long-lived secret: whoever holds it
  backtests as that entry until it is rotated.

### The queue and its share of the rate

The replica that leads runs the queue, one backtest at a time, beside the
runs and not in them, the oldest of the entry that started one least
lately first. While it runs one, its share of `--max-rate`
(`--backtest-share`, a quarter by default) is kept for it: the runs ask at
the rest, and the lane at its share, which nothing else takes, so the two
never pass the rate together; once it runs none, the runs have the whole
rate again. Without `--max-rate`, a quarter of `--parallel` at once, one
at least. A backtest that couldn't finish within `--backtest-timeout` at
its share is refused before it waits, saying how many requests it needs
and what period would fit. An entry's `hourly` is taken before the body is
read. What can be told without the body is refused before it is read: the
queue with no room for the entry, the reads full, the ledger not ready,
each its hour given back; and a token that started a backtest already
(409, whatever body it comes with: no key is given twice), which keeps its
hour (since 0.63.2), as its job has its backtest. Once the body is read, a
request refused keeps its hour: what it cost to read and check is what
`hourly` bounds. An entry has one body read at a time, two of all
entries at once, each within 5 seconds of its headers. 20 wait at most
(`--backtest-queue`), 3 of an entry, one of a pull request the token's
`ref` names (a newer commit's takes the place of the one waiting for the
same repository, by the repository's id as the token says it, since
0.69.2: renamed meanwhile, it is still itself; a number the job said takes
none's: GitLab's ID token names a merge request's
source branch, not its number, and Bitbucket's no pull request, so their
backtests don't take each other's place; a GitHub merge queue's group, by
its token's `ref`, the queue's, of the same repository, branch and pull
request, a group the queue built again, never a pull request's own; and
only one of another commit, and on GitHub, of the same workflow, of an
earlier run of it, by the token's `run_number`, so that two jobs of one
run never take each other's place, nor a run that asks late a newer
one's); past them, 429 with
`Retry-After`. One the leader stopped while running is run again by the
next, twice at most. A job reads its backtest by its id and key, told from
the keys each replica holds: those it queued, and the ledger's, listed one
at a time, a second apart at least. A pair known is read, whatever else
comes from the job's address, which behind an ingress is everyone's. A
pair not known waits up to 2 seconds for a listing begun after it came, so
that a backtest queued through another replica is found on its first poll,
and is a 404 if still not known; 20 of an address wait at once, one more
each second, and past them one is a 503 with `Retry-After` at once, and a
listing begun, so that the job's next poll finds its backtest. 4,096
addresses are kept so, and as many backtests' reads: past them, only
those whose waits are all back are let go, and while none can be, one not
kept is answered as one past its own (since 0.63.2; before, all were let
go at once). One that
guesses reads no backtest's row, and the ledger is listed a second apart
at least, however many guess. With replicas, the queue and each entry's
hour are the ledger's: any replica takes a backtest and answers for it.

### What a pull request's rules may read

What the pull request's PromQL can do: it runs as range queries, with
serve's access, so it can read whatever that access reads, a count at a
time in the firings the comment says. Give serve's history credential what
the rules need and no more. The port takes rules in Prometheus's format;
Grafana-managed rules, as `--rules` reads a provisioning file, only on the
data sources the rules serve runs read already: each of a rule's queries
names, by its uid exactly, a data source whose queries a rule in effect's
replay asks, and asks it as that rule does (PromQL of `--prometheus`, or
LogQL through `--grafana`'s data source proxy, or `--loki` without it),
never one of Grafana's own (`grafana`, `-- Mixed --`, `-- Dashboard --`),
so that a pull request makes serve read nothing with its credentials that
it doesn't read for its own rules; and a Loki ruler's rules, from a file
the job marks as one (`"loki": true`, the recipes' `LOKI_PATHS`), only
where serve has `--loki` and its rules in effect hold one, asked with
serve's tenant. A rule refused for what it reads is said to read "a data
source no rule in effect reads", whatever why, naming nothing of serve's.
50 that differ at most, a `for` or `keep_firing_for` of 48 hours and
a group interval of an hour at most; each selector one metric's, by its
name (`{job="api"}` and `{__name__=~"..."}` are refused, and so is a
selector named for a word of PromQL that is an operator or a modifier:
`or`, `and`, `unless`, `by`, `without`, `on`, `ignoring`, `group_left`,
`group_right`, `bool`, `offset`, `bitand`, `bitor`, `bitxor`, `atan2`,
`anchored`, `smoothed`, `inf`, `nan`); what a rule
reads back, its range and offset added to those of every subquery around
them and its group's `query_offset`, 8 days at most in all (`rate(x[1d] offset 7d)` fits,
`rate(x[7d] offset 7d)` doesn't); a subquery of 11,000 points at most, its
step written in it (`[1d:1m]`, not `[1d:]`: without one, Prometheus steps
at its evaluation interval, which Lapilli doesn't know, so the points
can't be counted; add the step); ranges and offsets written as durations;
and no `@`; no `info()`, which reads `target_info` beside what it names
(since 0.63.2); comments read past, as Prometheus does; PromQL that every
history `--prometheus` takes reads alike (since 0.63.2): outside its
strings, ASCII names, numbers and durations as Prometheus writes them,
operators and brackets alone, no `\r`, an `offset` or `@` right after a
selector, a range or a subquery, no `\` in a label's name in quotes, and
none of MetricsQL's own (`WITH`, `or` in a selector's braces,
`keep_metric_names`), which VictoriaMetrics would read past the bounds; each range query with a timeout of a minute; days 1 to
14, and the entry's `days`. A Grafana rule has 8 queries of data sources
and 16 queries and expressions at most, each query's `relativeTimeRange`
8 days back at most, and each query the replay asks held as a rule's, its
relativeTimeRange's end added to what it reads back, and for a data source
query a day more, as the replay asks it over the day before when it
returns nothing (since 0.63.2), and in PromQL a group's interval of 8
seconds at least, as that day is a subquery at it. A query in LogQL is
a metric query, never one of log lines; each stream selector names its
streams by a label matched with `=` to a value (`{app=~".+"}` alone is
refused); a range with its offset reaches 8 days back at most, with no
subquery and no `@`. The lane asks a Loki through a client of its own, at
its share of that Loki's rate, kept for it while a backtest asking that
Loki runs, and gives up on each request after a minute (since 0.63.2), as
a Prometheus is told to. What it learns comes a bit at a time, as a rule
fires or doesn't: an entry's `hourly` is what bounds how fast. Keep it as
low as the pull requests need; a day's cap, of the rules that differ
times the backtests, is the `hourly` times 24 times 50 at most. `hourly`
bounds what an entry costs the runs too: the share is kept for the lane
for the whole of each backtest, so one entry asking back to back can hold
serve's runs at three quarters of `--max-rate` (at the default share) for
as long as its backtests last, and a backtest whose queries hang keeps the
share while asking little, until `--backtest-timeout`. The lane asks a
quarter of `--parallel` at once: with a high `--max-rate` and a history
that answers slowly, it asks fewer a second than its share, and a
backtest the port counted as fitting in `--backtest-timeout` can run out
of it, which the comment says.

### What the comment holds

The comment's heading says lapilli serve's record judged it. It holds the
rules' names and labels as the pull request wrote them, the counts, and
the incidents the change catches differently, by their ids: their titles,
written in a tracker, only for an entry that says `incident_titles:
true`. With `by_week` in the request (the recipes' `BY_WEEK`) it also
holds the comparison cut by week, folded, and the JSON `by_week`; with
`intervals` (`INTERVALS`) each precision has its range, and the JSON
`precision_interval` ([pull request backtests](pr-backtests.md#week-by-week-and-ranges-in-the-comment)); with `room` (`ROOM`) it says which catches the change keeps with little room now, and the JSON has `rooms`: of each, the rule's own `for` and numbers, the one step tried and whether a replay with it still caught the incident, and nothing of how far the history says it could go (no value a series had, no label of one, no length of a stretch) ([compare.md](compare.md#still-caught-with-little-room-now)); with `fail_room` (`FAIL_ROOM`, with `room`) the recipe fails the job on a row of them that is new, and serve fails nothing; with `incident` (`INCIDENT`) the period is that one incident's hours (as `lapilli verdict --incident` takes them), only the rules that differ are replayed, the rules left alone being on both sides as serve's record has them (replayed where it can't settle the incident), with how soon each caught it, or, where that isn't known, only the catches of the rules that differ being shown and said so, and the comment has the section "ID with this change" and the JSON `incident_change` (nothing of other incidents in its hours, nor where they end): serve answers for an incident it counts, within the days the entry backtests, and says "lapilli serve has no such incident within the days this entry backtests" in the same words for any other, and it goes with none of `room`, `sweep`, `by_week` and `intervals`; with `sweep` (`SWEEP`) it sweeps the numbers around the rules the change tunes, three at most, a Grafana rule's every number with every `for` with `sweep_grid` (`SWEEP=grid`), and the JSON has `sweeps`: a table of counts judged from firings (firings, black stones, incidents caught, the median delay) for each, and no value the history answered. What room looks at counts toward the 50 rules a backtest replays too, with the rules that differ (a rule looked at counts one, and one more for each of its numbers, those it reads and those it replays, the dearer of its two versions), first, and what doesn't fit is left out and said as cut, in the comment and as `rooms_cut`, not as time; a `for` one step longer than the 48 hours a request has isn't tried, and is not little room. With `--rooms=false` a request's `room`, and MCP's `compare` with `room`, look at none and say so (`rooms.off`). The pairs a sweep tries count toward them, with the rules that differ and the room: the pairs nearest the change are kept, the change and the rule before always, the rest left out and said, and with no room for two pairs, or under a minute of the half of the time left after the incidents and the room, none is swept, said as cut ([compare.md](compare.md#the-numbers-around-a-change)). Once any change has been measured, it ends with a line of how many
came out as predicted, how many fired more and how many fewer (counts: no
rule, no incident; the JSON has them as `track_record`). No label of a series a rule read, no word of what the history
answered, nothing of where it is; the JSON leaves out each side's
incidents, the thresholds and hours it was judged by, and the impact
signals. The Run history page
lists each backtest (when, the entry, the repository, the rules that
differ, the requests, how long, how it ended; no rule's name), and
`/metrics` has `lapilli_serve_backtests_total{trust,result}` and
`lapilli_serve_backtests_waiting{trust}`. A backtest is kept a day after it
ends, 200 at most. In the chart, `serve.backtest`
([its README](../charts/lapilli/README.md)).

## New Relic's conditions

With `--alarms SOURCE=URL` of a New Relic account's NerdGraph (the URL
`--newrelic` has), `--newrelic URL` and `--newrelic-key-file FILE`, `lapilli
serve` reads the account's NRQL alert conditions every `--alarms-every` and
replays the static ones in its runs, as `lapilli verdict` does
([verdict.md](verdict.md#new-relics-nrql-conditions)). It needs no
`--prometheus` for them alone. A key file that is missing, or holds no key,
stops serve at its start; so does a URL that isn't NerdGraph's. Only
queries are sent, five at a time and at most `--newrelic-requests` a minute
(600 unless given), within `--timeout`. A condition's anomaly, outlier and
other kinds Lapilli doesn't replay are listed with why, and judged from
their history when it is copied in under the source (`newrelic.sh`, tied by
`alarm_id` and `severity`, as in [cloud-alarms.md](cloud-alarms.md)).

The pages, the board, the digest, `/metrics` and the API take these rules
as any replayed rule. Sweeps, near misses, the room of a catch, suggestions
and a change proposal for one say "Not yet for New Relic's conditions" and
send New Relic nothing; a condition is never written. In the chart:
`newrelic.url` and `newrelic.tokenSecret`.

## Datadog's monitors

With `--alarms SOURCE=https://api.SITE`, `--datadog` of the same site and its
key files (`--datadog-api-key-file` with `--datadog-app-key-file`, or
`--datadog-token-file`), `lapilli serve` reads the site's metric monitors
every `--alarms-every` and replays them in its runs, as `lapilli verdict`
does ([cloud-alarms.md](cloud-alarms.md#datadogs-metric-monitors)). It needs
no `--prometheus` for them alone, and takes one such source. The application
key needs `monitors_read` beside `metrics_read` and `timeseries_query`. A key
file that is missing, or holds no key, stops serve at its start; the files
are read again for each request, so a rotated key is picked up. Only reads are
sent: nothing is written to Datadog.

Of each monitor the ledger keeps what the replay reads (its ID, name, type,
query, message, tags, priority and the options that change how it is
evaluated), so who made it, its state and its downtimes are not kept, and
don't make a new version of the rules. A monitor that isn't replayed is one
rule with its history when that is copied in under the source (`datadog.sh`,
tied by `alarm_id`), which is then its record. One that is replayed is judged
by its replay.

The runs ask Datadog, for each replayed monitor, its query over the hours
replayed and two counts of how often its groups report: three requests
a run, so about 72 a day at `--every 1h`, and each metric's type once a day; one
with `.as_count()` or `.as_rate()` needs no counts, a third of that. One of
arithmetic, or with `.fill()` or `default_zero()`, asks for each metric in it one request where
nothing is filled in, as with those, and two where it is, and at most as many again for the day read before the hours; so does one with
`.rollup()`, and one or two requests more where an interval may not be over at
an evaluation, as one of 5 minutes. `change()` and `pct_change()` read each
metric twice, now and as it was, so twice as many, and so does arithmetic of a
metric and its `week_before()` or another time shift.
Monitors of one query share them, and a composite asks for nothing its monitors
don't, but where a metric reports seldom, whose points are read again for it. The list is read 100 monitors at a
time; a read that runs out of time goes on from there at the next. So 50 monitors are about 3,700 requests a day and 200 about 14,900,
or 620 an hour, which is more than the 600 an hour asked for while Datadog's
answers say no limit. `lapilli preflight` counts them for your monitors.

A firing goes on until the monitor recovers, however many runs ago it began: a
run takes the firings still on from the ledger. When Datadog is too slow for a
run to finish within `--timeout`, a run over days is cut to 6 hours at the
shortest where the other rules finish, and to `--every` where there are only
monitors. The monitors left over are replayed by a later run from where they
were missed, for up to a week; past that, the hours before are given up. When
that happens run after run, raise `--timeout`, or `--datadog-max-rate` as far
as the organisation's limit allows.

The pages, the board, the digest, `/metrics` and the API take these rules as
any replayed rule, sweeps of the threshold, near misses and the room of a
catch included. Nothing proposes a change to a monitor, and one asked for is
refused: "Not yet for Datadog's monitors: a change to one is made in Datadog,
and its backtest isn't run." A pull request's backtest and MCP don't read
monitors yet, and monitors among `--rules` files are not read by serve. In the
chart: `datadog.url` with `datadog.keysSecret` or `datadog.tokenSecret`, and
`datadog.maxRate`.

## Firings recorded elsewhere

A cloud's own alarms that aren't written in PromQL can't be replayed, but
what they fired can be kept and judged with the rest. With
`--firings-token-file FILE`, the port `--jobs-listen` opens takes
firings too, from a job holding that token, its own: a token that may copy
incidents can't write firings, and the reverse, and neither may be the
notifications token, which alert managers keep in webhook URLs.

```sh
export SINCE=2026-11-08T00:00:00Z UNTIL=2026-11-09T00:00:00Z
recipes/firings/cloudwatch.sh > firings.jsonl &&
  LAPILLI_TOKEN_FILE=firings-token recipes/firings/put.sh http://lapilli:8082 cloudwatch-prod < firings.jsonl
```

`put.sh` sends them as `PUT /api/v1/firings/SOURCE?from=&to=`, one a line
as `--firings` reads them. The source is a name the job picks
(`cloudwatch-prod`, `azure-shared`), and the period replaces: the source's
firings that start in `[from, to)` are those sent, the way a run replaces
the firings that start in its period. Sent again as they are, nothing
changes and nothing is judged again, so a job can send the last day every
hour, and everything the cloud keeps every week, which ends the alarms that
were still on. A firing without an end is still on until one is sent with
its end. A write is 31 days, 16 MB and 100,000 firings at most, nothing in
it starts or ends more than an hour ahead of lapilli's clock, and names have
no character that doesn't show. The ledger keeps 50 sources, 5,000 rules
from each and 20,000 from all, and 500,000 alerts from each; alerts with no
firing left go with `--keep`. The token writes twenty periods at once, for a
first copy of what the cloud keeps, then one each five seconds. A write
judges again as far as a period past its period: an alert's next firing
after one that ran on longer is judged again when a write or a run reaches
it.

Such a rule is named as its source names it, and told apart when another
rule has the name (`checkout-5xx [cloudwatch-prod]`); a replayed rule that
comes later takes the name. Its firings are judged as any are, beside the
replayed rules: stones, precision, what it adds, incidents written down
later, teams, hours, quiet windows, tasks, the digests, `/metrics` and the
agent's reading tools. What needs a rule's condition stays with the
replayed ones: change reviews, longer `for`s, near misses, `compare`. Its
page says where it was recorded and why. The Run history page lists the
sources,
`/api/v1/sources` has them, and `/metrics` has
`lapilli_serve_source_last_timestamp_seconds{source}`, so an alert can say
when a job stopped copying. Lapilli says so itself, too: a source nothing has
been copied in from for `--source-quiet` (26 hours unless given; give a
weekly job's 8d) is told of once, to the webhook and, with `--notify-slack`,
to Slack. The weekly digest says which sources firings were copied in from,
how many each brought that week, and which has gone quiet.

Grafana's own history is copied in by `lapilli serve` itself. With
`--grafana`, each rule it holds that can't be replayed is judged from what
Grafana's alert state history says it fired (as
[`lapilli verdict`](verdict.md) judges it): each round, after the runs,
the history up to where they got is copied in under the source `grafana`,
a day a write, the `--settle` before each written again. The rule and its
history are one rule, under the rule's name, as a cloud's alarm read with
`--alarms` and its history are: its page says so, and its record is what
the copies cover. No job may write to `grafana`: the port refuses it. A
day the history can't be read for (refused, more than is read at once, or
no longer kept) is left a gap, logged, never taken for a quiet day, and
the copy goes on. A rule the history can't say all of (another rule of its
title, changes of it passed over, a firing a write can't hold) is left out
of the day alone: the other rules' day is written, and the rule has no
record for the period, on its page and wherever its record is read, also
once it is judged again;
`--grafana-history=false` turns it off
([docs/design/grafanajudged.md](design/grafanajudged.md)).

### Backtests that search Elasticsearch or OpenSearch

A rule judged from Grafana's history can't be backtested from it. With
`--grafana-searches N`, one on an Elasticsearch or OpenSearch data source
([what is replayed](verdict.md#grafana-rules-on-elasticsearch-and-opensearch))
is, when you or your agent ask: a sweep, a proposed threshold or `for`, the
backtest made again when it is approved, an incident's backtest, and a
[pull request's](pr-backtests.md#through-lapilli-serve). `--grafana` must be https or a
loopback address, and the token needs `datasources:query` (a Viewer's has
it). The runs never search, so the rule is judged from Grafana's history as
before, and its page says so.

- `N` is the most searches of one backtest, and
  `--grafana-searches-per-rule` (default 11,520) the most of one rule in it.
  Both sides of a comparison read the same answers.
- serve backtests up to twelve weeks. When that is more than the caps hold,
  the period is shortened to its last whole days, and the page and the API
  say to how many and by which flag. When not one day fits, it is refused
  with the numbers.
- A backtest whose search fails, or whose data source or Grafana's settings
  can't be read, is refused: nothing is proposed on it. An approved change is
  refused when its search fails too; when Grafana couldn't be read it waits
  for the next round, and its page, its history and the API say so.
- An incident's backtest searches the rules in effect over the incident's
  hours, and all share `N`. It takes first the rules that Grafana's history
  has a firing of that agrees with the incident, from the longest lead before
  it to its end. Then come the rules whose own labels agree with the
  incident's, then those whose labels say nothing, then those whose labels
  contradict it. Each group keeps the rules' order.
- One past a cap, or all of them when Grafana can't be read, is listed as not
  replayed, as without the flag. One whose search failed, or that the time
  ran out for, is too, and says so.
- It searches for about 12 seconds in all. `--grafana-searches-time` gives it
  from 1 to 60 seconds, never past `--timeout`. A sign-in proxy or an ingress
  in front may give up on a request sooner. One comparison runs at a time, so
  others wait or are refused meanwhile.
- The page and the agent's answer say how many rules were searched, how many
  weren't for each cap, and how many the time ran out for. No room is worked
  out for them. A rule that shares its name with another, alike in group and
  labels too, is left as it is: their firings couldn't be told apart. A
  backtest of an incident with a change still takes
  Prometheus rules alone.
- A pull request's backtest searches only what the rules in effect already
  search, and leaves a rule out rather than shorten the period
  ([pr-backtests.md](pr-backtests.md#through-lapilli-serve)).
- The bullets above on refusing and shortening are of a sweep and a proposal.
- The period ends where the copies of Grafana's history of the rule end, when
  that is up to a day before where it would end.
- Beside it: how many firings the replay of the rule as it is found, and how
  many Grafana's history has on at any time in the same period, when the
  history was copied in over all of it: not when the last copy is more than a
  day old. The replay reads what the index holds now.
- A new `for` is written as any Grafana rule's is, after approval and only if
  the rule is as it was backtested. A threshold of a Grafana rule is changed
  by a person, in Grafana.
- In the chart, `grafanaSearches`, `grafanaSearchesPerRule` and
  `serve.grafanaSearchesTime`.

With the firings token, `--rules` and `--prometheus` are optional: a team
with only cloud alarms runs `lapilli serve --jobs-listen :8082
--firings-token-file FILE`, nothing is replayed, and what comes in is
judged as it comes. `--impact` still needs `--prometheus`. In the chart,
`serve.firings.tokenSecret` names the Secret.

`lapilli serve -h` lists the rest: how often to run (`--every`), how far to
replay on the first start (`--backfill`, 28 days) and how long to keep
firings (`--keep`, 400 days).

## Tasks kept in step with a tracker

A task says who does what by when; the work is tracked where the team tracks
the rest. With `--tasks-token-file FILE`, the port `--jobs-listen` opens
lets a job holding that token, its own, read tasks and set their link and
status, and nothing else. [recipes/trackers](../recipes/trackers) has a script
for each of GitHub, GitLab, Jira Cloud, Jira Data Center, Linear, Azure Boards, Shortcut and YouTrack, alike: each run makes an issue
for each open task without one, with a link back to the task's page, and
puts the issue's URL on the task; then a task whose issue was closed is
closed, `done` or `dropped` as the issue was, and one closed that way is
opened again with its issue. With `CLOSE_ISSUES=true`, an issue whose task
someone closed in Lapilli is closed too, unless the issue changed since.
Only issues the script's own account made for a task are taken for it,
followed or closed, by the marker line the script ends them with: anyone
may write a task's marker in an issue, or in a task's text, and an editor
may link a task to any issue. Who closed a task, and when, comes from who
set its status (`status_by`, below), not from whoever last edited it. A
task the tracker refuses is said and skipped, and the run fails once the
rest are done; one whose issue was deleted is said and left as it is. A
GitHub App's or Actions' token can't say who it is: set `GITHUB_LOGIN`
(`NAME[bot]`). With `COMMENTS=true`, comments are kept in step too, both
ways, each once: people's comments on a task are posted to its issue,
quoted, and the issue's comments copied to the task, shown as the
tracker's, with the token's `GET` and `POST /api/v1/tasks/{id}/comments`;
an edit after that is followed, either way, by when each was last changed,
and a deletion isn't.

```sh
GITHUB_REPO=example/alerts GITHUB_TOKEN_FILE=gh-token \
  LAPILLI_TOKEN_FILE=tasks-token recipes/trackers/github.sh http://lapilli:8082
```

The job reads tasks with `GET /api/v1/tasks?linked=&status=&updated_after=&after=&limit=`
(`updated_after`, an RFC 3339 time, leaves out the tasks not changed since),
each with `status_by` and `status_at`: who set the status it has, and when,
as the changes kept say (a later edit of anything else doesn't count;
neither is given once the change that set it is pruned). A
link is an `https` URL of 2,048 characters at most, set once; the page
shows it with `rel="noopener noreferrer"`. The token can't make, delete or
retitle a task, read anything else, or hold the same value as another token.
What it writes is noted as `tasks-token` and isn't counted as anyone's use.
In the chart, `serve.trackers` names its Secret and, with `tracker`, runs the
script as a CronJob.

## Copying incidents and opening pull requests from the chart

The recipes that feed and act for `lapilli serve` are shell scripts, and
Lapilli's own image has no shell, so the chart runs them from an image you
give it: one with `sh`, `curl` and `jq`, and `git` for pull requests. The
scripts themselves come with the chart (`charts/lapilli/files/recipes`, a copy
a test keeps the same as `recipes/`), mounted read-only; the tokens are
Secrets you name, mounted as files.

- `serve.jobsAPI.copy`: one CronJob a job, each running a script of
  [recipes/incidents](../recipes/incidents/README.md) every 15 minutes and
  writing what it gives with `put.sh`, with the token in
  `serve.incidentsAPI.tokenSecret`; the tool's own token, or password, is
  mounted from the job's `tokenFiles`.
- `serve.changes.pullRequests`: one CronJob running the script of
  [recipes/changes](../recipes/changes/README.md) for your git host every
  5 minutes, with `serve.changes.recipeTokenSecret` to read the approved changes.

Both are off, and each is refused without `image`. With `serve.networkPolicy`
the chart lets these pods reach the jobs port, and that port alone; what
they reach outside the cluster, a tool's API or a git host, the chart doesn't
limit. The README's values show each.

An image for them, as an example to build yourself and pin by digest, not
one Lapilli publishes:

```dockerfile
FROM alpine@sha256:<the digest of the alpine you chose>
RUN apk add --no-cache curl jq git ca-certificates
USER 65532:65532
```

For rules rendered from a chart (the changes recipe's `RENDER`,
[Changing rules](changing-rules.md#rules-rendered-from-a-template)), the image
needs `lapilli`, and `helm` or `kubectl`, too.

## Who is told what

By default, every event (a task made, a proposal approved, a goal missed, a
source gone quiet) goes to `--notify-webhook-file` and, with
`--notify-slack`, to Slack. Routes in `--config`, under `notify:`, send
each by its kind, its team and its labels instead, to destinations the
flags name: `webhook`, `slack`, `team:NAME` (`--team-digest`), a
`--report-dest`'s name, or a JSON webhook of its own,
`--webhook-dest NAME=FILE`, signed with `--webhook-dest-secret-file NAME=FILE`.

```yaml
notify:
  routes:
    - kinds: [task.*, proposal.*]
      teams: [payments]
      to: [team:payments]
    - labels: {severity: page}
      to: [oncall-hook]
  default: [slack]
  templates:
    team:payments: "*{{.Event}}* {{.Title}} <{{.Link}}|open>"
```

The first route that takes an event decides, unless it says
`continue: true`; what none takes goes to `default`, which routes need, so
nothing is dropped. A route names a team as it is written, or in another
letter case where one team alone has the name; of two teams a ledger kept
from before whose names differ only in letter case, it takes the one it
names, never the other. A template is text and fields (`{{.Event}}`,
`{{.Line}}`, `{{.Link}}`, `{{.Rule}}`, `{{.Team}}`, `{{.Title}}`,
`{{.ID}}`, `{{.By}}`, `{{.Labels}}`, `{{.At}}`), each value escaped for
where it goes. The Settings page shows the routes in force and how each
destination's notices went; they are changed in the file
([design/notifications.md](design/notifications.md#who-is-told-what)).

## Signed posts to the webhook

Whoever learns the webhook's URL can post to it, and a receiver that turns
what comes into issues, pages or review items would take what they post.
With `--notify-webhook-secret-file FILE`, beside `--notify-webhook-file`,
every post to the webhook is signed, of every event (`task.*`,
`incident.written`, `digest.ready`, `report.ready` and the rest), in the
shape Grafana signs what it sends Lapilli in ([Notifications as they were
sent](notifications.md)), with headers of its own:

| Header | |
|---|---|
| `X-Lapilli-Timestamp` | when it was sent, in Unix seconds |
| `X-Lapilli-Signature` | `sha256=` and the HMAC-SHA256, with the key, of the timestamp, a `.` and the body, in lowercase hex |

The body is signed as the bytes sent. A post tried again is signed again,
at its own time, with the same body and `id` (and `Idempotency-Key`). The
key is what the file holds, less one line break at its end (`\n` or
`\r\n`), 32 bytes at least; `serve` refuses to start with one shorter, one
it can't read, or without `--notify-webhook-file`. It is read for each post,
so it can be rotated, and it and the signatures are never shown or logged.
A key that can't be read later fails the post, which is tried again: nothing
is sent unsigned. Without the flag, a post carries neither header, as
before. A webhook routes send to by a name of its own, `--webhook-dest
NAME=FILE`, is signed the same way with its own key,
`--webhook-dest-secret-file NAME=FILE`.

To check a post, read its body as it came, before parsing it:

1. Work out the HMAC-SHA256, with the key, of `X-Lapilli-Timestamp`, a `.`
   and the body, and compare `sha256=` and its hex with
   `X-Lapilli-Signature` in constant time (Python's `hmac.compare_digest`,
   Go's `hmac.Equal`, Node's `crypto.timingSafeEqual`), not with `==`.
2. Refuse a timestamp more than five minutes from your clock, either side,
   so that a post someone saw can't be sent again later.
3. Within those five minutes, keep the `id` of each post taken: the same one
   again is a post tried again, or sent again by someone else.

```python
import hashlib, hmac, time

def verify(key: bytes, timestamp: str, signature: str, body: bytes) -> bool:
    mac = hmac.new(key, timestamp.encode() + b"." + body, hashlib.sha256)
    return (timestamp.isdigit() and abs(time.time() - int(timestamp)) <= 300
            and hmac.compare_digest("sha256=" + mac.hexdigest(), signature))
```

To rotate the key, have the receiver take either while the file changes:
each post is signed with what the file holds as it is sent, and one the
receiver refuses is tried again. In the chart,
`serve.notify.webhookSecret.signingKey` names the key of the webhook's
Secret that holds it.
