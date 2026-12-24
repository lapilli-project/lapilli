# Before a change is merged

`--compare` sets the rules proposed beside the rules in place: both are
replayed over the same period and judged against the same incidents, and
the report shows what the change does. Each rule that differs gets its
stones and severity before → after, firings are counted by severity, and
each incident caught differently is listed with both catches. Rules alike
in both are replayed once, for both; `--changed-only` doesn't replay them
at all, which is much faster, but then an incident shows only the changed
rules' catches.

```
$ lapilli verdict --rules proposed/ --compare alert-rules.yaml --prometheus http://prometheus:9090 \
    --incidents incidents.yaml
Lapilli  2026-10-26 00:00 → 2026-11-02 00:00 Asia/Seoul (+09:00)
Rules compared: 1 changed, 1 added, 0 taken away, 42 the same
Firings 148 → 42
By severity: critical 125 → 16, warning 23 → 26
Of 3 incidents: with no alert 1 → 0

RULE           SEVERITY     FIRED    ○ CAUGHT  ● NOTHING  PRECISION  REFIRED
ExportJob5xx   critical     118 → 9  0 → 0     118 → 9    0% → 0%    41 → 2
DiskFillingUp  – → warning  – → 3    – → 1     – → 2      – → 33%    – → 0

INCIDENT            START
INC-43 Batch stuck  2026-10-31 02:40
  before  ✗ nothing fired
  after   DiskFillingUp +4m
```

Without `--incidents` or `--impact`, `--compare` still runs: the firings
are counted, not judged, and the report leaves out what only incidents
could say (caught, nothing, precision, the incidents caught differently),
keeping how often each rule fires and re-fires. Rules left alone are
replayed too, once, so an incident one of them catches is caught on both
sides: a longer `--since` judges against more incidents, and takes longer.
In CI, run it on each pull request that changes the rules
([Pull request backtests in CI](pr-backtests.md)).

### Failing on it

`--fail-little-room`, with `--compare --room`, exits 1 when a row of "Still
caught, with little room now" is there, after the report says so. A row whose
room before wasn't worked out (`not worked out`: a part of it the side before
never worked out, cut short, counts so too), and rooms that weren't looked at
(cut by `--timeout`, left out past the rules a backtest replays, or off with
`--rooms=false` through lapilli serve), fail nothing: what isn't known never
fails a run, and the report says which weren't. A `for` whose next step is
past the longest a request has (48 hours through lapilli serve) was not tried:
the row says `none longer tried`, which is not little room. The summary's
`rooms` has `new` (the rows, which is what fails), `not_known`, `over` and
`off`.

## Rules on Elasticsearch and OpenSearch

A change to a threshold, a `for` or a query of a
[Grafana rule on Elasticsearch or OpenSearch](verdict.md#grafana-rules-on-elasticsearch-and-opensearch)
is backtested with `--grafana-searches`:

```bash
lapilli verdict --rules proposed/ --compare current/ --prometheus URL \
  --grafana https://grafana.example.com --grafana-token-file token \
  --grafana-searches 40000
```

Here `--grafana` reads no rules: they are the two sets of files. It names the
Grafana whose data sources are read and searched. Neither its rules, their
state history nor its notification policies are read: who each firing reached
needs `--alertmanager-config`.

- A changed number or `for` costs the searches of one replay (and, for a
  longer `for`, of its longer look-back): both sides read the same answers. A
  changed query costs two replays. `--sweep-changed` reads the same answers
  too, and asks only what its longer `for`s look further back for.
- A changed rule that a cap, a failed search or an answer past a bound leaves
  out on one side is compared on neither, with why, and so is one replayed by
  searching on one side that can't be replayed on the other. Its firings are
  counted in no total, and no incident is lost or gained by it.
  `--fail-unreplayed` fails on a rule a cap or a failed search left out.
- The replay reads what the index holds now, and the report says so.

## One incident, with the change

`--incident ID --compare` with `--markdown` writes the comparison of that
incident's hours, with a section for it after the totals:

```
#### INC-12 with this change

Started 2026-11-02 06:01. Caught both ways: the first catch comes 28m later after the change.

|  | Caught by |
| --- | --- |
| Before the change | `HighErrorRate` +1m |
| After the change | `HighErrorRate` +29m |
```

Every rule is replayed on both sides, not only those that differ. `--json`
has it as `incident_change` and the summary's `incident` (`id`, `change`,
`sooner_ns`); with `--fail-missed` the run fails when the change loses it.

Through [lapilli serve](pr-backtests.md#through-lapilli-serve) only the rules
that differ are replayed: the rules left alone are on both sides of the view
as serve's record has them (a replay of them where the record can't settle
it), each with how soon it caught the incident, and the section ends with
"The rules left alone weren't replayed: their catches of this incident are as
lapilli serve last judged them, on both sides". Only a rule the pull request
holds is named; that a rule `lapilli serve` runs that the pull request doesn't
hold caught it is said without its name or delay (`serve_caught: true` in
`incident_change`, and "a rule lapilli serve runs caught it" in each side's
cell), and then how much sooner the first catch comes isn't said (no
`sooner_ns`). Where they can't be read for
that incident (`left_alone: "not_known"` in `incident_change`), only the
catches of the rules that differ are shown, the section says so, and it says
nothing of the incident being missed both ways, gained, or caught as soon. The
comment and the report say nothing of the other incidents of the hours, nor
where they end.

## An incident no rule catches after the change

`--fail-missed` exits 1 when the change leaves an incident a rule caught
before it caught by no rule after it: a merge gate that needs no
expectations file, only the incidents, `--incidents`, `--impact` or both,
and is refused without them. The report says which incidents, and that
the run fails for them, after its totals; `--json` lists them as
`"missed"`, and the summary counts them (`missed_checked`,
`incidents_missed`):

```
#### Caught before, by no rule after

**This run fails** (`--fail-missed`): 1 incidents a rule caught before the change are caught by no rule after it.

| Incident | Start | Caught before by |
| --- | --- | --- |
| `INC-43` `Batch stuck` | 2026-10-31 02:40 | `ExportJobStuck` +4m |
```

An incident another rule catches after the change, or the same rule later,
is still caught: the gate is for catches lost, not slower ones, which an
expectation's `catches:` with `within:` holds (below). With
`--changed-only`, only the rules that differ are replayed, so an incident
one of them caught before and none of them catches after may still be
caught by a rule left alone: those are replayed too then, once, to see,
and only then. When a rule after the change couldn't be replayed (the
history unread, a query refused, out of time), an incident no rule
replayed catches after it may still be caught by that one: it is counted
as not known (`missed_not_known`), said in the report, and fails nothing;
`--fail-unreplayed` fails a run whose history couldn't be read. With
`--fail-expectations`, either failing fails the run, each said on stderr.
A pull request backtested through `lapilli serve` (the recipes'
`FAIL_MISSED` with `LAPILLI_SERVE`) is held the same way, by serve's
incidents, the rules left alone judged by serve's record of them rather
than replayed, and replayed over the incidents the record can't settle
([backtests.md](design/backtests.md#held-to-the-incidents-step-4)).

`--intervals` gives each side's precision the range it could be in, in
the text and in `--markdown`: `60% (23–88%) → 80% (38–96%)`
([verdict.md](verdict.md#how-little-a-precision-rests-on)).

## Week by week

A comparison over four weeks adds them up, so one loud week can carry it:
a change that helps three weeks and hurts the fourth reads as helping.
`--by-week` adds the same comparison cut by week, with no replay more.

Weeks are counted back from the period's end, each seven days. What is
left at its start, under a week, is a row of its own, marked short, and is
left out of the tally. Each week and each side shows the firings of the
rules that differ (those replayed for a recording rule that differs too),
by when they start: how many, how many white, black, and with no record.
A rule that differs and couldn't be replayed on one side or both is left
out of these counts, as it is of the rule table, and the line under the
weeks says how many. It shows too the incidents starting that week that
the change loses and gains, decided as `--fail-missed` decides them: a
catch by the service graph alone counts only with
`--depends-count-catches`, and with `--fail-missed` an incident a rule
left alone still catches is not lost. An incident whose catch is not
known, because a rule that couldn't be replayed may have caught it, is
neither lost nor gained, and isn't counted apart. Black stones are those
judged black, so a firing with no record is in neither stone.

Under the weeks, a tally over the whole weeks: in how many black stones are
fewer after the change, as many, and more. When no incident was given, or
none keeps the period's record, nothing is judged and the firings are
compared instead. A week with under 3 firings of the rules that differ,
before and after together (3 judged, white and black, when firings are
judged), is too few to say, and is counted apart. The weeks in which an incident is lost are named, a
loss in the short row too. When every week counted goes one way, the tally
says "the same way each week"; otherwise, "not the same each week".

```
Week by week
WEEK                      FIRED    ○ CAUGHT  ● NOTHING  NO RECORD  LOST  GAINED
2026-10-12 → 2026-10-19   40 → 12  3 → 3     37 → 9     0 → 0      0     0
2026-10-19 → 2026-10-26   35 → 38  3 → 3     32 → 35    0 → 0      0     0
2026-10-26 → 2026-11-02   42 → 10  4 → 3     38 → 7     0 → 0      1     0
Not the same each week: black stones after the change are fewer in 2 weeks and more in 1 week, of the 3 whole weeks counted. An incident is lost in the week starting 2026-10-26.
```

Weeks are named by their dates alone when every boundary is midnight in the
zone shown; a period that ends mid-day, as the default `--since` does, has
the time too (`2026-10-19 14:30 → 2026-10-26 14:30`), a week's end being
where the next starts and not in it. `--markdown` puts the table, folded in
a `<details>`, right after the totals, before the rule tables, and `--json` gives
`by_week` (each row has `from`, `to`, `short`, `before` and `after` with
`firings`, `white`, `black` and `no_record`, `incidents_lost` and
`incidents_gained`) and, in the summary, `weeks` (`weeks`, `fewer_black`,
`as_many_black`, `more_black`, `too_few`, `left_out`, the rules left out as
not replayed, and `lost_in`, the start of each week an incident is lost in). Under two whole weeks it says the period is
one week, or under one, and there is nothing to set side by side. Nothing
changed, and nothing is replayed: no weeks. It goes with `--compare`
alone; `lapilli serve` doesn't take it.

## Still caught, with little room now

A change that raises a number or lengthens a `for` to cut noise is judged
by what it loses: an incident a rule caught before and no rule catches
after (`--fail-missed`). One it keeps by a hair passes, and the next such
change loses it. `--room` says which incidents the change keeps with little
room now:

```
Still caught, with little room now
A rule the change touches still catches each of these, but a "for" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter would miss it now, which wasn't so before.
INCIDENT  RULE           BEFORE                NOW                    ALSO CAUGHT BY
INC-12    HighErrorRate  for 5m → 40m at most  for 10m → 12m at most  PodRestarts
Of 6 incidents the changed rules still catch, looked at for room: 2 have little room now, 1 had little room before too (not listed).
```

Of the incidents a rule that differs (changed or added) catches after the
change, the first twenty, five such rules for each, it works out the room
of those rules after the change, and of the same rules before it, for the
same incidents, as `lapilli verdict --room` does for a report
([Room in a catch](how-it-judges.md#room-in-a-catch)). A row is a part of a catch's room (the `for`, or one of its numbers)
that is little now and wasn't before, or had none to measure: a rule
added has no room before (`–`; a side before that ran out of bounds or time says `not worked out`, `before_cut` in the JSON, and is not counted as little before), and neither has a rule that caught nothing
of the incident before, or was noisy. A catch with little room before too
isn't new, and is counted in the closing line only. The last column lists
other rules that aren't noisy and caught the incident after the change, of
those replayed: with one of them, the incident is still caught after a small
change to this rule.

Rules left alone aren't looked at: the question is what the change did.
Each side has the bounds of a report (2,000 questions of the history),
within `--timeout`, and the closing line says when they ran out. With
`--changed-only` it is as without it. `--room` goes with `--by-week` and
the other flags of a comparison, but not with `--extras-timeout`, which a
comparison has no steps to bound with.

Nothing fails on it: `--fail-missed` is about incidents lost, and little
room is a warning to read. Off unless asked, so the report without it is as
it was. `--json` has `rooms` (each with `incident`, `rule`, `before`, `after`,
the rooms as `lapilli verdict --room --json` gives them, and `others`) and
`rooms_cut`, and, in the summary, `rooms` (`looked`, `little_now`,
`little_before` and `cut`). `--markdown` writes the table under "Still
caught, with little room now", folded in `<details>` past ten rows, and
`--redact` hides the incidents, rules and labels as it does a report's. A
pull request backtested through `lapilli serve` takes it as the request's
`room` (`ROOM` in the recipes, the action's `room`), MCP's `compare` as
`room`.

## The numbers around a change

A pull request that moves a rule's number or its `for` picked one; the
backtest says what that one does against the rule before. Whether a number
near it would do better is [which number, which `for`](backtest-questions.md#which-number-which-for),
which `--sweep RULE` answers apart from the pull request. `--sweep-changed`
asks it beside the change:

```
Around HighErrorRate's change
Rows are chosen on the days before 2026-11-16 00:00; the last 7 days are kept apart, to see whether they hold.
number  for  firings  black  no record  caught  delay   last 7: black  caught  vs the change
0.84    5m   9        0      0          5 of 5  +3m     0              1 of 1  holds
0.8     10m  7        2      0          5 of 5  +10m    2              1 of 1  same            ← the change
0.9     5m   3        0      0          3 of 5  +5m     0              1 of 1  holds           ← before the change
A row better than the change on the days chosen on that holds on the last 7: > 0.84 for 5m, > 0.9 for 5m.

1 rule swept around its change; it picks nothing: a row better than the change that holds is one to try in a pull request.
```

- **Which rules.** Of the rules the change changes, those that tune: the
  same condition but for its one number (read as `--sweep` reads a bound,
  on both sides, the same but its value), or the same condition with another
  `for`, or both. Not a rule whose expression changes otherwise, one added
  or taken away, or one that differs in anything else that changes how it fires or
  what its alerts carry (labels, its group's interval, query offset, limit or
  placement), or whose `keep_firing_for` changed together with its number or
  `for`: there is nothing around it to sweep, and the rule before, replayed
  with the rule after's settings, would be a rule that never was. A rule
  whose `keep_firing_for` alone differs is swept too, by its keeps alone (see
  below). A rule whose number changed
  but can't be swept (values that can't be read, a Prometheus or Loki
  condition with two numbers) isn't one either; a Grafana rule's numbers,
  alone or with its `for`, are, swept as a cross of its own `for` with each
  number and its own numbers with each `for`, the rule before a row of its
  own. A Grafana condition with more than one number has each moved alone,
  the others held ([Which number, which `for`](verdict.md#which-number-which-for));
  a change of several of them makes the rule before a row that names each.
  Three at most, the first by name; the line at the end says how
  many more there were (`sweeps_more`). `--sweep-grid` tries every number
  with every `for` of a Grafana rule too.
- **What is swept.** The rule after the change, as `--sweep` sweeps a rule,
  over the comparison's period, judged against the incidents as the side
  after is, with the last 7 days kept apart from 14 days or more. The
  number and the `for` the rule had before are added to the grid, so the
  rule before is a row (`← before the change`, `before` in the JSON)
  beside the change (`← the change`, `now`), always among the rows shown.
- **A change to `keep_firing_for` alone.** Its number and `for` didn't move,
  so there is no grid around them: the rule after is replayed with its own
  `keep_firing_for` and each of 5m, 10m, 15m, 30m and 1h that is at least one
  evaluation, and the one it had before, in a table whose first column is
  KEEP_FIRING_FOR (`← the change`, `← before the change`), with the same
  columns and the same line under it (`keep_firing_for 30m`). One more
  question to the history for a Prometheus rule. It is counted in `swept`,
  and in `better` when a keep does better than the change and holds, as a
  row of a grid is. The sweep of a rule that moved its number or `for` leaves
  its keeps out. In the JSON the sweep has `keep_firing_for` and no `rows`.
- **What it says.** A table for each rule, the rows on the sweep's front, and
  one line: a row better than the change on the days chosen on that holds on
  the last 7 (`> 0.84 for 5m`; the rule before may be one, said so). A row the line names
  that isn't on the front is added to the table, marked `← better, holds`.
  With fewer than 5 incidents about the rule, that what they catch is too few
  to go by. It picks nothing, and nothing fails on it.
- **Bounds.** It needs `--incidents` or `--impact`, and is refused with
  `--sweep`, `--incident`, `--metrics` and `--csv`. Each sweep asks one
  question of the history for each set of `for`s, within what is left of
  `--timeout` after the comparison and the room, and the report says when it
  ran out (`sweeps_cut`). `--markdown` folds each table in `<details>`, after
  the rooms, and `--redact` gives the rules aliases.

`--json` has `sweeps` (each as `--sweep --json` gives it, with `before` on the
rule before's row, and `left_out`, the pairs a bound left out), `sweeps_more`
and `sweeps_cut`; the summary has `sweeps` (`swept`, `better`, `more` and
`cut`). Off unless asked, so the report without it is as it was. A pull
request backtested through `lapilli serve` takes it as the request's `sweep`
(`SWEEP` in the recipes, the action's `sweep`), MCP's `compare` as `sweep`.
The grid of a Grafana rule is the request's `sweep_grid` (`SWEEP=grid`),
MCP's `sweep_grid`.

## What a rule is expected to do

`--expect FILE` holds the rules that differ to what is expected of them,
written beside them ([docs/design/expectations.md](design/expectations.md)):
how many times each may fire in a week, how many of those while people
slept (`--sleep-hours`, 22:00–08:00 by default), and the incidents it must
keep catching, within how long. A rule is named, or a group's rules:

```yaml
expectations:
  - rule: CheckoutErrors
    budget:
      week: 10       # firings in each whole week of the period
      asleep: 2      # of them, while people slept
      pages: 3       # pages its firings send, worked out from the alert manager's configuration
    catches:
      - incident: INC-43
        within: 5m
  - group: payments
    budget: {week: 20}
```

A `pages` budget counts the pages the rule's firings are worked out to send
([Who a firing reached, worked out](notifications-worked-out.md)), by the weeks
of the firings that sent them, and fails as a firings budget does; without
`--alertmanager-config` or `--grafana` it is not known, and it is not known when the
work-out stopped short (a budget it spent, a context that ended). A budget is held to each
whole week of the period, counted back from its end, and the week that fired most is shown; a period shorter than a week
is scaled to one, and says so. A catch is judged as the verdict judges
incidents: an incident not in the period, or no incident given, is not
known, never met or broken; a rule the change takes away catches nothing.
The report gets a section, each expectation before → after: met, broken
by this change (met before, or a rule the change adds), broken before too
(which the change isn't held to), or not known.

```
Expectations: 1 broken by this change, 0 broken before too, 2 met
Budgets are held to each of the period's 2 whole weeks, counted back from its end: the most in one is shown.
RULE            HELD TO                                 BEFORE  AFTER  
CheckoutErrors  at most 10 a week                       3       41     ✗ broken by this change
CheckoutErrors  at most 2 a week while people slept     0       1      met
CheckoutErrors  catches INC-43, within 5m               +2m     +2m    met
```

Entries for the same rule or group are made one when read, and the same
budget or incident given twice is refused. A name several rules share is
told apart in a run (`CheckoutErrors [severity=page]`): `rule:
CheckoutErrors` holds each of them, and the name told apart one. A rule a
change moves out of a group that held it is said. `--expect-before FILE` gives the expectations as they were,
for the rules in place: a budget the change raises is held to its old value
before it, and the report says it was raised; one it adds is held on both
sides and said new; one it takes away, whole or a field of it, is still
shown, held to what it was, and fails nothing, as a budget raised doesn't:
loosening is for the reviewer to see. `--fail-expectations` exits 1 when the
change breaks one; `--fail-no-expectation` when it adds a rule no expectation
holds. Nothing here needs incidents: a budget holds a rule with none
written down. The file is read strictly, a key it doesn't know an error,
1 MiB, 2,000 expectations and 2,000 catches at most, and before anything is replayed. The backtest recipes read it from both
commits (`EXPECT`, [Pull request backtests in CI](pr-backtests.md)). The rules that differ are held to 100,000
expectations at most, each rule to each budget and catch that holds it (a
group's catch holds every rule of the group the change touches); past that,
the run fails and says so.
