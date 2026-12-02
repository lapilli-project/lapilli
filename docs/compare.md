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
