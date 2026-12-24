# The numbers, and how to count them again

Every number Lapilli gives is counted from the firings and the incidents of
a report. This document says what each number is, as the code counts it,
and how to count it again yourself from the report, without Lapilli. Then
it says which names stay the same from release to release, and how one is
changed when it must be.

## The report

`lapilli verdict --json` writes the report; `lapilli serve` gives the same
shape for any period at `/api/v1/report?from=&to=` (31 days at most with
every firing):

```sh
lapilli verdict --rules alerts/ --prometheus http://prometheus:9090 --incidents incidents.yaml \
  --match service --from 2026-10-01T00:00:00Z --to 2026-11-01T00:00:00Z --json > report.json
curl -s 'http://lapilli:8080/api/v1/report?from=2026-10-01T00:00:00Z&to=2026-11-01T00:00:00Z' > report.json
```

Each block below is a jq program for `jq -f FILE report.json`, or `jq
'PROGRAM' report.json`. A number comes twice: as the report has it, from
`rules[]` and `incidents[]`, and counted again from `firings[]`, the
firings one by one; a number of `/api/v1/summary` a third time, as the
summary has it, beside the report of the same week. They give the same
answer: `TestNumbersRecount` and `TestNumbersRecountServe` run every block
in this file, on a report of `lapilli verdict` and of `lapilli serve`, and
hold them to it.

A field marked † below is left out of the JSON when it is zero, false or
empty: read it missing as that (`.unjudged // 0`). Times are RFC 3339, in
UTC, or in the offset the file they were read from gave. jq reads only UTC
(`fromdateiso8601`), so the blocks that do sums with times define `epoch`,
which reads any offset:

```
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
```

`settings` says what the firings were judged by (`lead_ns`, `match`,
`linked_only`†, `refire_ns`, `unknown_length_ns`, `record_lookback_ns`, `impact_from`†,
`impact_no_data`†, `record_by`†, `record_by_week`†, `impact_signals`†, `impact_rules`†,
`depends`†, the service graph with `--depends`, [Dependencies](dependencies.md)),
and the zone days are counted in (`zone`†, which parts episodes, below):
the flags, or in
`lapilli serve` the settings page. Durations are in nanoseconds, as
everywhere in the report.

## Which firings and incidents a report holds

**Firings.** `lapilli verdict`: every firing on at some time from `from` to
`to`, so one that started before the period and was still firing is in it.
`lapilli serve`: every firing that started in `[from, to)`, apart from
those a quiet window excused, which are in no number but `rules[].excused`†.
A firing is one alert: one rule, one label set, from when it fired to when
it resolved (`end`†, missing while it still fires).

**Incidents.** Those that started in `[from, to)`: written down, or impact
windows (`candidate: true`, below). In `lapilli serve`, an impact window
dismissed in the UI isn't one.

## A white or a black stone

A firing **catches** an incident when it started from `lead` (15m) before
the incident's start to the incident's end, both included, and agrees with
the incident on each `match` label both have. An incident with no end is
taken to last `unknown_length` (1h). An incident's label may have several
values, any of which agrees; a label only one of them has is no
constraint. A firing that caught an incident is a **white stone**
(`white: true`); one that caught none is a **black stone**. A firing
already on before `lead` caught nothing: it was on anyway.

With named impact signals (`--impact NAME=PROMQL`, `--impact-file`;
[design/signals.md](design/signals.md)), a window has its `signal`†, and
is matched on that signal's `match` in `settings.impact_signals`† in place
of `match` (`null` for `match` itself, `[]` for no label). A rule named by
a rule entry (`rules[].impact_rule`†, its place in `settings.impact_rules`†
from 1) catches only the windows of the entry's `signals`, on the entry's
`match` when it gives one: another signal's windows are, to it, as if they
weren't there. An incident written down has no signal, and every rule is
matched against it on `match`. A window of a signal not in effect, its
`signal` none of the names in `settings.impact_signals` (a signal taken
away on the Settings page, dropped by a start without it, or set aside at
a start past eight; [design/judging.md](design/judging.md), item 5), and
the incident a confirmation of one wrote, which is caught as its window
was, are caught only by the rules no entry names, on the labels the
window was found with: its signal's `match` then, which the report
doesn't give, so the block below counts such a window on `match`.

A signal may give a lead of its own, `lead_ns`† in
`settings.impact_signals`†, and a rule entry one for its rules against its
signals' windows, `lead_ns`† in `settings.impact_rules`†
([design/judging.md](design/judging.md), item 1): a firing catches a window
of a signal (or the incident a confirmation of one wrote, which carries
its `signal`) from its entry's lead before it, else its signal's, else
`lead`. Every other incident, and every incident written down, is caught
from `lead`. An entry's `require`† are labels a firing of its rules and a
window of its signals must both carry, or it doesn't catch that window.

```jq
# incidents caught: as the report has it
[.firings[] | .incidents // []]
```

```jq
# incidents caught: counted again
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
.settings as $s
| (($s.impact_signals // []) | map({key: .name, value: .}) | from_entries) as $sig
| ([.rules[] | select(.impact_rule) | {key: .rule, value: $s.impact_rules[.impact_rule - 1]}] | from_entries) as $entry
| .incidents as $incs
| [.firings[] | . as $f | ($f.start | epoch) as $at | $entry[$f.rule] as $e
   | [$incs[] | . as $in
       | (if $in.signal == null then $s.match
          elif $e != null and $e.match != null then $e.match
          else $sig[$in.signal].match // $s.match end) as $match
       | ($in.signal != null and $sig[$in.signal] != null) as $named
       | (if $named and $e != null and $e.lead_ns != null then $e.lead_ns
          elif $named then $sig[$in.signal].lead_ns // $s.lead_ns
          else $s.lead_ns end) as $lead
       | (if $named and $e != null then $e.require // [] else [] end) as $require
       | select(($in.signal == null or $e == null or ($named and any($e.signals[]; . == $in.signal)))
         and $at >= ($in.start | epoch) - $lead / 1e9
         and $at <= (if $in.end then $in.end | epoch else ($in.start | epoch) + $s.unknown_length_ns / 1e9 end)
         and all($require[]; ($f.labels // {})[.] != null and ($in.labels // {})[.] != null)
         and all($match[]; ($f.labels // {})[.] as $v | ($in.labels // {})[.] as $vs
               | $v == null or $vs == null or any($vs[]; . == $v)))
       | .id]]
```

In `lapilli serve`, a firing near the start of the period may have caught
an incident that started before it, which the report's `incidents` leave
out: count again over a period that starts the longest lead earlier.

A rule's stones, as `rules[]` counts them:

```jq
# stones by rule: as the report has it
[.rules[] | select(.firings > 0) | {rule, firings, white, black, unjudged: (.unjudged // 0)}] | sort_by(.rule)
```

```jq
# stones by rule: counted again
[.firings | group_by(.rule)[] | {rule: .[0].rule, firings: length, white: map(select(.white)) | length,
   black: map(select(.white | not)) | length, unjudged: map(select(.no_record)) | length}]
```

A firing a person said is **unrelated** to what it caught (`firings[].unrelated`†,
the incidents it caught as Lapilli judged it that they named; lapilli
serve, [design/judging.md](design/judging.md), item 3) doesn't catch
those: it is a black stone when it caught nothing else, and what caught
each of them is worked out from the other firings. A rule entry may say
`judged: false`† (`settings.impact_rules[].judged`): its rules' firings
catch nothing, written incidents included, and are counted, not judged
(`firings[].judged_by_nothing`†, `no_record`†). "A person's verdict", below,
counts both again.

## No record

A black stone says nothing was wrong, which is only so if someone was
writing down what went wrong. A firing is **judged** when the record was
kept at its time: an incident was on at some time in the two weeks
(`record_lookback`) before it, or an impact signal (`--impact`) was read
over its time (`impact_from`† at or before it), or it caught an incident.
`impact_from` is where the signal was first read, or later, where the
data of every selector it reads begins, as a named signal's `start`
(below); it is missing, with `impact_no_data: true`†, when a selector it
reads has no data, which keeps no record. But a selector that only
narrows another the expression reads (the same offset and @, and each of
the other's matchers, its metric's name among them, one of its own) is
read whenever the widest of those is, so long as the labels it narrows
by are there: it begins where that one's series with its metric's name
and each label it narrows them by, any value, begin, when that is before
its own data or it has none, as `http_requests_total{code!=""}` for
`http_requests_total{code=~"5.."}` beside `http_requests_total`. A
client library makes a 5xx series at the first 5xx, so a service that
served none had nothing to match, not nothing to read; and a code label
that came later (a relabelling, a rename) holds the record back to where
it came. One read with nothing wider beside it keeps its own start. Not
a selector an `absent()` or `absent_over_time()` reads, at any depth.
Where a selector's data begins is looked for by counting its series at an
hour's steps (coarser over a long span). A series sampled less often than
the history's lookback (five minutes at Prometheus's default) is gone from
that count, and a selector the signal reads through a range or a subquery
(`max_over_time(x[26h])`) with none found, or found after the look's start,
is asked again for its last sample in that window, as written, with a
subquery's step (`x[26h:1h]`), so that a daily or hourly series begins at
the step its first sample falls in. What the signal sees is what is asked:
a selector read at an instant, or at an instant too anywhere in the
expression, is seen through the lookback and no more, and has no data while
the count sees none of it; one read through several ranges has the narrowest;
and a subquery whose step puts its reads between a series' samples sees
none. Not asked again, and so not judged, as before: a window shorter than
the count's step (an hour; 61 minutes over the six weeks a four-week
`lapilli verdict` reads), a range of less than the step inside a subquery too
(`max_over_time(x[10m])[26h:5m]` is read through 10 minutes; one of an hour or
more is asked with its own range), and one that isn't a duration (Prometheus 3's
bare seconds, `x[93600]`). A selector too wide for the server to read a
window of (its own `query.max-samples`) is refused that second asking, and
has no data found, as before; any other failure of it is a failed look: in
`lapilli serve` asked again in the next round, in `lapilli verdict` the run
stops with the error. Only a selector the count saw at every step from its
start on keeps that start when the second asking fails; one it saw by chance
(a series every 61 minutes) is looked for again.
The incidents that keep the record are all those given, from before the
period too. Any other firing is black, with `no_record: true`†: counted,
in `firings` and `black`, and in its rule's `unjudged`†, but in no
precision, and it makes no rule noisy. A rule none of whose firings is
judged has `no_record: true`†; a report none of whose firings could be,
too.

`black` and `nothing` keep counting the firings not judged, so `firings =
white + black` still holds for whoever sums them; `unjudged` says how many
of them were. The text says it apart: in its tables `● NOTHING` is the
firings judged that caught nothing, `black` less `unjudged`, and `? NOT
JUDGED` (`? Not judged` in a pull request comment) is `unjudged`, a column
only when some row has any; `--compare` shows both before → after, and the
near misses table too. A report none of whose firings was judged leaves
out `○ CAUGHT`, `● NOTHING` and `PRECISION`: its first lines say why. A
scheduled report's `summary` line says caught something, caught nothing
and not judged, and its `noise` line, for each noisy rule, those that
caught nothing and those not judged; in their numbers (`now` and `before`
of `summary`, each of `noise`'s `noisy`) and at the top of `digest.ready`,
`nothing` still counts the firings not judged, and `unjudged` is new beside
it. `lapilli_rule_unjudged` is beside `lapilli_rule_nothing`, which still
counts them.

`unjudged_no_record_signal`† (of the report, and of each rule) is a part of
`unjudged`: the firings, of those not judged, of rules whose entry ties them
only to signals that keep no record (`record: false`). Reading such a signal
never judges a firing; an incident written down, or a window of those
signals, in the two weeks before it does, so a firing so judged isn't in it.
The text says so, and says `judged: false` is how to leave such a rule out
of judging. `unjudged`, `precision` and every other number keep their value
and meaning.

With named impact signals, a firing's record is kept by what could have
seen the incident it would catch: its `signals`†. They are its rule
entry's; else each signal that, for every label of the signal's `match`
the firing has, has seen the firing's value of it: one the series its
expression reads have had over the read (each selector counted by those
labels, one that only narrows another through the selector it narrows; a
label none of them carries, and every label of an expression that reads
no selector, has every value seen), or one it returned (a series returned
without that label has every value seen); more than 1,000 values of a
label, or 256 KB in all, has every value seen; and, when none of those
keeps the record (`record`), every signal that does too. Such a firing is judged
when an incident written down was on in the two weeks before it, or a
window of one of its `signals` was, or it caught an incident, or the
signals among its `signals` that keep the record, one at least, had each
started by its time: `settings.impact_signals[].start`†, where the signal
was first read, or later, where the data of every selector it reads
begins (none for a selector with no data, as above, but by its stand-in).
`impact_from` is then missing:
it is the start of an impact signal with no name.

`lapilli verdict` judges each firing by its own time:

```jq
# no record (lapilli verdict): as the report has it
[.firings[] | .no_record // false]
```

```jq
# no record (lapilli verdict): counted again
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
.settings as $s
| (($s.impact_signals // []) | map({key: .name, value: .}) | from_entries) as $sig
| (.incidents + ($ARGS.named.earlier // [])) as $incs
| [.firings[] | (.start | epoch) as $at | (.signals // []) as $ties
   | [$ties[] | $sig[.] | select(.record)] as $waits
   | (.white | not)
     and ($s.impact_from == null or ($s.impact_from | epoch) > $at)
     and ($waits == [] or any($waits[]; .start == null or (.start | epoch) > $at))
     and (any($incs[];
            (.signal == null or (.signal as $x | any($ties[]; . == $x)))
            and (.start | epoch) <= $at
            and (if .end then .end | epoch else (.start | epoch) + $s.unknown_length_ns / 1e9 end)
                >= $at - $s.record_lookback_ns / 1e9)
          | not)]
```

The report's `incidents` are those of the period; give the incidents of
the two weeks before it as `--argjson earlier '[{"start": "...", "end":
"..."}]'`, from your incidents file or from `lapilli serve`'s
`/api/v1/incidents?from=&to=`.

`lapilli serve` (`record_by: "day"`), and `lapilli verdict --record-by day`
(`record_by` is in its report only with the flag), judge a firing by its day, midnight to
midnight in its `--tz`, as it keeps its tallies: a day is judged when an
incident was on at some time from two weeks before the day's start to the
day's end, or the impact signal was read over all of the day. With
`--record-by-week` (`record_by: "week"`, and `record_by_week: true`) it
judges by the week, from its Monday: the same, of the week, as serve did
before 0.72. A firing is judged by the day it started in, one crossing
midnight by its start. The firings of a day are judged by the signals tied
to them: every firing of a day tied to the same signals, of a rule no entry
names, or of the same rule entry, is judged, or none; with no named
signal, every firing of the day. A window keeps the record of the firings
tied to its signal alone;
an incident written down, or written by confirming a window, keeps
everyone's. A window of a signal not in effect (its `signal` none of the
names in `settings.impact_signals`: taken away, dropped by a start, or set
aside past eight; [design/judging.md](design/judging.md), item 5) keeps no
rule's record, with named signals in effect or none, as no firing is
tied to its signal: a rule's record in its days is what the signals in
effect and the incidents written down keep, as `lapilli verdict`, which
never read that signal, judges it, and the block below leaves it out.
Confirmed, it is written down, and keeps everyone's.
With named signals, a signal's start is the first whole day
after where its data begins (the first whole week, by week;
`settings.impact_signals[].start`), and a
firing is read as judged when each of its `signals` that keeps the record
had started by its day's start (its week's Monday, by week). It differs
from `lapilli verdict`, which judges a firing by the record at its own
time, where an incident starts later in the firing's day, which keeps the
day's, where the two weeks end in its day, which are kept from the
day's start, and where an impact signal's record starts in the firing's
day ([design/judging.md](design/judging.md), "The record, by day").
`lapilli verdict --record-by day` (or `week`) judges as serve does, and
then the two say the same of every firing, and its `--json` has
`settings.record_by` (only with the flag; none without it, for a firing
judged at its own time) ([design/samejudging.md](design/samejudging.md)). Give the time zone's offset from UTC, in
seconds, as `--argjson offset`, and the incidents of the two weeks before
the period as `earlier` (above):

```jq
# no record (lapilli serve): as the report has it
[.firings[] | .no_record // false]
```

```jq
# no record (lapilli serve): counted again
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
.settings as $s
| (($s.impact_signals // []) | map({key: .name, value: .}) | from_entries) as $sig
| (.incidents + ($ARGS.named.earlier // [])) as $incs
| ($ARGS.named.offset // 0) as $off
| ($s.record_by == "week") as $weekly
| (if $weekly then 7 else 1 end) as $unit
| [.firings[] | (.start | epoch) as $at
   | ((($at + $off) / 86400 | floor) as $d
      | (if $weekly then $d - ($d + 3) % 7 else $d end) * 86400 - $off) as $w
   | (.signals // []) as $ties
   | [$ties[] | $sig[.] | select(.record)] as $waits
   | (.white | not)
     and ($s.impact_from == null or ($s.impact_from | epoch) > $w)
     and ($waits == [] or any($waits[]; .start == null or (.start | epoch) > $w))
     and (any($incs[];
            (.candidate != true or .signal == null or (.signal as $x | any($ties[]; . == $x)))
            and (.start | epoch) < $w + $unit * 86400
            and (if .end then .end | epoch else (.start | epoch) + $s.unknown_length_ns / 1e9 end)
                >= $w - $s.record_lookback_ns / 1e9)
          | not)]
```

`/api/v1/summary` gives each week's span, `no_record` (no firing of the
row was judged; with no named signal, the week had no record) and
`unjudged`, its firings counted and not judged, as the report counts them:

```jq
# unjudged in a week: as the summary has it
first(.rows[] | select(.team == "")) | .unjudged
```

```jq
# unjudged in a week: counted again
[.firings[] | select(.no_record)] | length
```

## Precision

A rule's **precision** is the share of its judged firings that caught an
incident: `white / (firings - unjudged)`. With none judged (it never fired,
or `no_record`), it has none: `–` in the text, `null` here. The precision
of a set of firings, a week's or everyone's, is the same sum over all of
them; with no firing judged, none.

```jq
# precision by rule: as the report has it
[.rules[] | select(.firings > 0)
 | {rule, precision: (if .no_record or .firings == (.unjudged // 0) then null else .white / (.firings - (.unjudged // 0)) end)}]
| sort_by(.rule)
```

```jq
# precision by rule: counted again
[.firings | group_by(.rule)[] | map(select(.no_record | not)) as $judged
 | {rule: .[0].rule, precision: (if $judged == [] then null else ($judged | map(select(.white)) | length) / ($judged | length) end)}]
```

```jq
# precision: as the report has it
[.rules[] | {white, judged: (.firings - (.unjudged // 0))}]
| {white: (map(.white) | add // 0), judged: (map(.judged) | add // 0)}
| if .judged > 0 then .white / .judged else null end
```

```jq
# precision: as the summary has it
first(.rows[] | select(.team == "")) | .precision
```

```jq
# precision: counted again
[.firings[] | select(.no_record | not)] | if . == [] then null else (map(select(.white)) | length) / length end
```

In `lapilli serve`, `precision_interval`† (`low` and `high`, shares from 0 to 1, the same
interval) is beside each `precision` of `/api/v1/summary`'s weeks (the row's, its
`episodes`, `during_deploys`' `precision_without` as `precision_without_interval`,
the `people`'s `precision_by_lapilli_interval` and each marked kind's
`precision_interval`, `precision_outside_interval` and
`episodes_precision_interval`), of MCP's `overview`, `summary`, `rules` and `rule`, and, as
`PrecisionInterval` beside `PrecisionRatio`, of `/api/v1/rules`' `Lines`: left
out where there is no precision. A pull request backtest's request takes
`intervals` for `precision_interval` in its report.

With `lapilli verdict --intervals`, each rule has `precision_interval`†
(`low` and `high`, shares from 0 to 1): the 95% Wilson score interval of
`white` out of the firings judged. It is left out of a rule with no
precision, and of every report made without the flag. It changes no
judgement: a rule is noisy by `noisy_at` as before. Count it again from
`white` and the firings judged, from a report made without the flag too:

```jq
# precision interval: counted again
[.rules[] | (.firings - (.unjudged // 0)) as $n | select($n > 0 and (.no_record | not))
 | (.white / $n) as $p | (1.96 * 1.96) as $z2
 | (($p + $z2 / (2 * $n)) / (1 + $z2 / $n)) as $c
 | (1.96 * ((($p * (1 - $p) / $n) + $z2 / (4 * $n * $n)) | sqrt) / (1 + $z2 / $n)) as $h
 | {rule, low: ([0, $c - $h] | max), high: ([1, $c + $h] | min)}]
| sort_by(.rule)
```

`/api/v1/summary`'s `precision` is a week's, over the firings of the week:
count it again from `/api/v1/report` over the same week.

## A person's verdict (lapilli serve)

On Alert history, and through `/api/v1/verdicts`, a person says of one
firing that it is **unrelated** to the incidents it caught, which turns
that firing alone black (its `unrelated`† names them, and its
`incidents`† are those it still catches), and whether it **needed
action**, `yes` or `no` (`action`†), which changes no stone
([design/judging.md](design/judging.md), item 3). An incident "This was
real" wrote from a firing is `real`†. The report's stones, and every number
here, keep people's word in them; the summary's `people` says it apart:

- `unrelated`, the row's firings white as Lapilli judged them and black by
  a person's word, and `unrelated_excused`, those of them a quiet window
  then excused, which are in no other count, as every excused firing. As
  Lapilli judged it, a firing is white when it caught an incident "This
  was real" didn't write, whatever it was said unrelated to: one said
  unrelated to such an incident alone isn't among them;
- `real`, the incidents "This was real" wrote from a firing of the row's
  rules that started in the week; `real_white`, the row's firings white
  only by such incidents, and `real_excused`, those of them a quiet window
  that matches them would have excused as Lapilli judged them;
- `caught_by_lapilli` and `precision_by_lapilli`, as Lapilli's own
  judging would have them: every "unrelated" white, those excused for it
  counted again, the incidents "This was real" wrote left out (their
  firings black, excused, or not judged where only such an incident kept
  the record);
- `action`: the row's `firings`, those `answered`, `yes` and `no`,
  `yes_black` (needed action, caught nothing) and `no_white` (needed none,
  caught something), and `share`, yes over those answered, given only once
  80% of the row's firings are answered, `null` below it.

A rule's `unrelated`†, `action_yes`† and `action_no`† count its firings so;
`judged_by_nothing`† those its entry judges by nothing, of its `unjudged`†.
`not_judged`† is the same number under its old name, written beside the new
one until the last 0.x minor release (as it is in the summary's rows, the
goals' `people` and MCP's `rules`).

```jq
# people (lapilli serve): as the summary has it
first(.rows[] | select(.team == "")) | .people
| {unrelated: (.unrelated - .unrelated_excused), caught_by_lapilli: (.caught_by_lapilli - .unrelated_excused), yes: .action.yes, no: .action.no}
```

```jq
# people (lapilli serve): counted again
([.incidents[] | select(.real) | .id]) as $real
| {unrelated: ([.firings[] | select((.white | not) and (((.unrelated // []) - $real) != []))] | length),
   caught_by_lapilli: ([.firings[] | select((((.incidents // []) + (.unrelated // [])) - $real) != [])] | length),
   yes: ([.firings[] | select(.action == "yes")] | length),
   no: ([.firings[] | select(.action == "no")] | length)}
```

Counted again from `/api/v1/report` over the same week, of the firings it
gives, which a quiet window didn't excuse.

## Noisy

A rule is **noisy** when at least `noisy_at.firings` (10) of its firings
were judged and under `noisy_at.precision` (20%) of them caught anything:
it fires whatever happens, so its catches are likely chance. Over a report,
noisy by the report's period; in `/api/v1/summary`, `/metrics` and the
pages of `lapilli serve`, by the incident's week.

With `--noisy-by useful` (`settings.noisy_by`), which is the default once
`--responses` or `--rollouts` is given (not with `--deploys` alone), a rule is noisy when at least
`noisy_at.firings` of its firings were useful or not useful, and under
`noisy_at.precision` of them useful ([What people did](#what-people-did)). A
rule with no record can then be noisy, from its responses alone. The jq
below counts it by stones.

```jq
# noisy: as the report has it
[.rules[] | select(.firings > 0) | {rule, noisy}] | sort_by(.rule)
```

```jq
# noisy: counted again
.noisy_at as $at
| [.firings | group_by(.rule)[] | map(select(.no_record | not)) as $j | ($j | map(select(.white)) | length) as $w
   | {rule: .[0].rule, noisy: (($j | length) > 0 and ($j | length) >= $at.firings and $w / ($j | length) < $at.precision)}]
```

## Re-fired

A firing **re-fired** when it started within `refire` (1h) of the same
alert, the same rule and labels, last resolving: its start minus the last
one's end is `refire` or less. The rule's `refired` counts them;
`firings[].refired`† marks each.

```jq
# re-fired: as the report has it
[.rules[] | select(.firings > 0) | {rule, refired}] | sort_by(.rule)
```

```jq
# re-fired: counted again
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
(.settings.refire_ns / 1e9) as $refire
| [.firings | group_by([.rule, (.labels // {})])[] | sort_by(.start | epoch) as $g
   | range($g | length) as $i
   | {rule: $g[$i].rule,
      refired: ($i > 0 and $g[$i - 1].end != null and ($g[$i].start | epoch) - ($g[$i - 1].end | epoch) <= $refire)}]
| group_by(.rule) | map({rule: .[0].rule, refired: map(select(.refired)) | length})
```

`lapilli verdict` sees the firings of the period alone. `lapilli serve`
marks a firing when it records it, against every firing it holds: one
early in a period may have re-fired after one before it, which a count
from the period's firings alone can't see; and the alert's last firing
may be one a quiet window excused, which the report's firings leave out
(the CSV of `lapilli serve` has it). An excused firing re-fires for
nothing: it is in no rule's `refired`.

`/api/v1/summary`'s `refired` is a week's: the firings that re-fired, and
their share of the week's firings. Count it again from `/api/v1/report`
over the same week:

```jq
# re-fired in a week: as the summary has it
first(.rows[] | select(.team == "")) | {firings: .refired.firings, share: .refired.share}
```

```jq
# re-fired in a week: counted again
(.firings | length) as $all | [.firings[] | select(.refired)] | length
| {firings: ., share: (if $all > 0 then . / $all else null end)}
```

## Episodes

An **episode** is one problem however many alerts it is
(docs/design/judging.md, item 2): the firings of one rule with the same
values of the match labels (`settings.match`, a label a firing doesn't
carry counted as none), each starting while another of them is on, or
within `refire` of the latest end among them so far. The first such
firing of a day starts a new one: a firing's `day`† is the day its start
falls on in `settings.zone`† (`lapilli verdict`'s `--tz`, the machine's,
`Local`, when it isn't given; `lapilli serve`'s `--tz`). The labels that
tell alerts apart and aren't matched on, a `pod`, an `instance`, don't
part them; with no match, every overlapping firing of a rule is one.
`lapilli serve` leaves out the firings a quiet window excused, which are
in no number.

An episode is **white** when any of its firings is white; else judged,
and black, when its first firing was judged, and not judged
(`unjudged`†) when it wasn't. Its day, its week, its marks and its record
are its first firing's. A rule's `episodes`† are `total`, `white`,
`unjudged`† and `noisy`: noisy by its episodes, by the same thresholds as
by its firings (`noisy_at`). Episodes are counted beside the firings and
change no other number: `noisy` stays by firings, and decides what it
decides; `episodes.noisy` is shown, and decides nothing. Each firing's
`episode`† numbers the episode it is of, from 1 in the report, in order
of their first firing.

```jq
# episodes: as the report has it
[.rules[] | select(.episodes) | {rule, total: .episodes.total, white: .episodes.white, unjudged: (.episodes.unjudged // 0), noisy: .episodes.noisy}]
| sort_by(.rule)
```

```jq
# episodes: counted again
.noisy_at as $at
| [.firings | map(select(.episode)) | group_by(.episode)[] | sort_by(.start)
   | {rule: .[0].rule, white: any(.white), judged: (any(.white) or (.[0].no_record | not))}]
| group_by(.rule)
| map({rule: .[0].rule, total: length, white: map(select(.white)) | length, unjudged: map(select(.judged | not)) | length}
      | (.total - .unjudged) as $j | . + {noisy: ($j > 0 and $j >= $at.firings and .white / $j < $at.precision)})
| sort_by(.rule)
```

Which firings make one, from each firing's rule, labels, start, end and
`day`, with `settings.match` and `settings.refire_ns`:

```jq
# which firings make an episode: as the report has it
[.firings[] | .episode]
```

```jq
# which firings make an episode: counted again
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
.settings.match as $m | (.settings.refire_ns / 1e9) as $refire
| reduce .firings[] as $f ({walks: {}, n: 0, out: []};
    ([$f.rule, ($m[] as $k | if ($f.labels // {}) | has($k) then "=" + $f.labels[$k] else null end)] | tojson) as $key
    | ($f.start | epoch) as $s | (if $f.end then $f.end | epoch else null end) as $e
    | .walks[$key] as $w
    | if $w == null or $w.day != $f.day or (($w.on | not) and $s - $w.until > $refire)
      then .n += 1 | .walks[$key] = {n: .n, day: $f.day, until: $e, on: ($e == null)}
      else .walks[$key] |= (if $e == null then .on = true elif $e > .until then .until = $e else . end)
      end
    | .out += [.walks[$key].n])
| .out
```

`lapilli verdict` sees the firings of the period alone, so an episode it
counts begins in it. `lapilli serve` keeps each firing's episode, walked
over whole days: a period that begins inside a day may begin inside an
episode, which the report numbers from its first firing in the period and
leaves out of `rules[].episodes`, counted where its first firing is; count
from a period of whole days. A ledger upgraded to this release, or opened
in another `--tz`, counts its episodes again a week at a time, the newest
first: until it has, a report of those weeks has no `episodes` and no
`episode`, the summary's rows `"episodes": null`.

`/api/v1/summary`'s `episodes` is a week's: `total`, `caught` (white),
`unjudged`, `precision` (null as the row's is) and `noisy_rules`, how many
of the row's rules are noisy by their episodes. Count it again from
`/api/v1/report` over the same week:

```jq
# episodes in a week: as the summary has it
first(.rows[] | select(.team == "")) | .episodes | {total, caught, unjudged, precision}
```

```jq
# episodes in a week: counted again
[.firings | map(select(.episode)) | group_by(.episode)[] | sort_by(.start)
 | {white: any(.white), judged: (any(.white) or (.[0].no_record | not))}]
| {total: length, caught: map(select(.white)) | length, unjudged: map(select(.judged | not)) | length}
| (.total - .unjudged) as $j | . + {precision: (if $j > 0 then .caught / $j else null end)}
```

`/metrics` gives each rule's episodes over the last seven days, and those
caught (`lapilli_rule_episodes`, `lapilli_rule_episodes_caught`), as
`lapilli verdict --metrics` over its period; the CSV each firing's
`episode`.

## Incidents missed, and caught only by noisy rules

An incident is **missed** when no firing caught it (`caught_by` empty). It
was **caught only by noisy rules** when every rule that caught it is noisy:
little better than missed. `caught_by[]` lists each rule that caught it,
with `delay_ns`, from the incident's start to the rule's first firing that
caught it (negative when the alert came first), the earliest first, and
`linked`† when a firing of the rule that caught it is one of the alerts the
incident's tool linked to it (the incident's `alerts`†,
[How it judges](how-it-judges.md)). With `--depends`, a catch has
`dependency`†, a list of services in call order, when the rule caught it
only through the service graph: no firing of it was linked or agreed on the
labels. The path is from the caller to the callee, so its first or its last
service is the incident's, by the label `settings.depends.label`, and the
other the rule's firing's. `settings.depends` says how many pairs of
services held an edge in the period (`edges`), and `too_many`† when an hour
of the graph had more than 20,000 edges: it kept none, and no catch is by
dependency; in `lapilli serve`, `over`† when a judgement of some of the
period was made with no graph, its incidents' windows having more edges than
a judgement loads (1,000,000), so no catch there was by dependency. A near miss found by the graph has `dependency` too, the same path.
A rule that also caught the incident by labels or a link has no
`dependency`: its `delay_ns` and `loose`† are those of the firings that did,
and the firings by the graph add nothing to them. A rule's
`white_by_dependency`† counts its white firings that are white only by the
graph (a firing's `by_dependency`†): how much the graph widened its
precision, and the report's note gives their total. Counting catches with
`dependency` by rule says how much the graph widened what the rules caught;
every one counts as any other catch (precision, noisy rules and the noisy
test are as without it), and a graph changes no firing's stone but by adding
catches. A missed incident has `not_known`†
when a rule couldn't be replayed (its `unsupported`, not judged from its
history): that rule may have caught it, so the report says the incident
"can't be judged", not that it had no alert. It is still missed here, and
in `lapilli_incidents_not_known`. In `lapilli serve`, an incident that
started before the ledger's first replayed time, which no rule could have
fired for, has `not_known`† too, and is none of missed, caught or caught
only by noisy rules: the summary says it in `unreplayed`, apart from
`missed`, and the incidents page lists it as "before what was replayed".

```jq
# missed: as the report has it
{missed: [.incidents[] | select(.caught_by == []) | .id],
 only_noisy: [.incidents[] | select(.caught_by != [] and all(.caught_by[]; .noisy)) | .id]}
```

```jq
# missed: counted again
.noisy_at as $at
| ([.firings | group_by(.rule)[] | map(select(.no_record | not)) as $j | ($j | map(select(.white)) | length) as $w
    | {key: .[0].rule, value: (($j | length) > 0 and ($j | length) >= $at.firings and $w / ($j | length) < $at.precision)}]
   | from_entries) as $noisy
| .firings as $fs
| [.incidents[] | .id as $id | [$fs[] | select(any((.incidents // [])[]; . == $id)) | .rule] | unique | {id: $id, by: .}] as $c
| {missed: [$c[] | select(.by == []) | .id],
   only_noisy: [$c[] | select(.by != [] and all(.by[]; $noisy[.])) | .id]}
```

`/api/v1/summary` counts them by week, written incidents (`incidents`) and
impact windows (`impacts`) apart, `noisy_only` by the rules noisy in the
incident's week.

## Judged by a signal on a metric the rule reads too

A catch is **judged by a signal on a metric the rule reads too** when
nothing but an impact signal that reads a metric the rule's condition reads
judged it ([design/ownmetric.md](design/ownmetric.md),
[impact.md](impact.md#a-signal-that-reads-the-alerts-metric-too)). Were that
metric wrong, rule and signal could both be, and the catch would still count
as right. It is said, not counted against: no stone, no precision and no
noisy rule changes by it.

A white firing has `own_metric`†, the names of the metrics, sorted, when:

1. every incident it caught directly is a window `--impact` found
   (`candidate`), of a named signal or of the one with no name, and none was
   written down, copied in from a tool, or confirmed as an incident or
   marked "This was real" by a person (`real`);
2. each of those windows' signals reads a metric the rule's condition reads
   (the signal's `--impact`, the rule's expression; of a Grafana rule, the
   queries its condition uses). A recorded series is the metrics its
   recording rule reads, to ten recording rules deep, where the rule files
   hold it. Two selectors of one name share the metric unless a label has an
   equality matcher in both, with different values (`job="a"`, `job="b"`):
   a regular expression or `!=` matcher doesn't tell them apart. A series
   named by a regular expression (`{__name__=~"x.*"}`) reads none that can be
   named, and a rule that isn't PromQL (LogQL, a cloud's alarm, New Relic's
   NRQL) reads none;
3. it isn't white by dependency, and none of its catches was by the graph.

A rule's `white_own_metric`† counts these of its white firings, and the
report's the total: a part of `white`, never beside it. `lapilli verdict`'s
text says them in a line after the rules' table when there is any, and the
CSV has the column above. Of a rule replayed as several versions (a rules
history), a metric is shared only when every version of it reads it.
`lapilli serve` works them out as it reads the ledger, which keeps a firing's
`white` and not what caught it: from the versions of the rules in effect over
the period, the impact signals in effect (the named ones, or the one with no
name, as the flags and the Settings page set them) and the recording rules in
the versions' documents. `/api/v1/report` has `white_own_metric` and, with its
firings, `own_metric`, equal to what `lapilli verdict` says of the same
firings, incidents and signals; so has a rule's line of `/api/v1/rules`
(`WhiteOwnMetric`, `OwnMetric`) and MCP's `rule`, over the weeks shown, and the weekly digest, which says it in a
line and has `white_own_metric` when it is over 0, a team's over its own rules.
No other page, list or report section does. A window confirmed as an incident is
not one of the signal's. A read that looks at more than it is bounded to
(4,000,000 checks of a firing against an incident, 1,000,000 firings, 10,000
spans) says nothing for the period, not a part, and the log says so. A
recording rule changed with no alerting rule makes no version of the rules:
until the next one, its series is read as it was recorded before.

The count can be off both ways. It misses a catch when a name can't be read
(a regular expression), when a rule isn't PromQL, when a recorded series'
recording isn't among the rules read, when a recording is too deep or too
many (more than 4,096 recorded series followed for one expression or rule
are not read at all), and when the versions of a rule differ. It says too
much when either expression reads several metrics (`errors > 1 or latency >
2`, `probe_failed or uptime_failed`): another of them may be what fired the
rule or opened the window. It is of catches whose rule and signal read one
metric in common, no more.

## Impact windows

`--impact PROMQL` reads an expression that returns something while users
are hurt. Each series is read on its own, from two weeks before the period
(which keeps the record, above); its samples from the period's start,
`--step` apart, gaps of two steps or less not splitting them, make a
window from the first to a step after the last, kept when it lasts
`--impact-for` (5m) or longer, with the series' labels. Windows of one
signal that overlap are one, with every value of the labels they all
have; windows of two named signals never are, however they overlap. One
that overlaps an incident written down, agreeing on its `match`, is that
incident, and isn't added. The rest are incidents with `candidate: true`,
ids `impact-1`, `impact-2` and so on, or a named signal's
`impact-NAME-1`, with its `signal`†, judged against as any incident is.
`lapilli serve` keeps them, and a person confirms or dismisses each.
`[.incidents[] | select(.candidate)]` are a report's impact windows, and
`[.incidents[] | select(.candidate | not)]` its incidents written down.

## Lead

An incident's **lead** is how long before its start the first alert of a
rule that isn't noisy came: `-delay_ns` of its first catch by a rule that
isn't noisy, positive before, negative after. Caught only by noisy rules,
or missed, it has none. `lapilli_incident_detection_delay_seconds` is the
same time the other way round (delay), as it always was.

```jq
# lead: as the report has it
[.incidents[] | {id, lead_seconds: (first(.caught_by[] | select(.noisy | not) | -.delay_ns / 1e9) // null)}]
```

```jq
# lead: counted again
def epoch: capture("^(?<t>.{19})(?<f>\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})$")
  | (.t + "Z" | fromdateiso8601) + ((.f // "0") | tonumber)
    - (if .z == "Z" then 0 else (if .z[0:1] == "-" then -1 else 1 end) * ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) end);
.noisy_at as $at
| ([.firings | group_by(.rule)[] | map(select(.no_record | not)) as $j | ($j | map(select(.white)) | length) as $w
    | {key: .[0].rule, value: (($j | length) > 0 and ($j | length) >= $at.firings and $w / ($j | length) < $at.precision)}]
   | from_entries) as $noisy
| .firings as $fs
| [.incidents[] | .id as $id | (.start | epoch) as $at
   | [$fs[] | select(any((.incidents // [])[]; . == $id) and ($noisy[.rule] | not)) | .start | epoch] as $starts
   | {id: $id, lead_seconds: (if $starts == [] then null else $at - ($starts | min) end)}]
```

The pages say a time to catch as before or after the incident began ("8m before"); the API's lead is positive when the alert came before it, and negative when it came after.

`/api/v1/summary`'s `median_lead_seconds` is, for a week's incidents
caught, the median of their leads: the middle one, or with an even number
the mean of the two in the middle, cut to whole seconds toward zero; none
caught, `null`.

```jq
# median lead: as the summary has it
first(.rows[] | select(.team == "")) | {incidents: .incidents.median_lead_seconds, impacts: .impacts.median_lead_seconds}
```

```jq
# median lead: counted again
def median: sort | if length == 0 then null
  elif length % 2 == 1 then .[(length - 1) / 2]
  else (.[length / 2 - 1] + .[length / 2]) / 2 | if . < 0 then ceil else floor end end;
[.incidents[] | {candidate, lead: first(.caught_by[] | select(.noisy | not) | -.delay_ns / 1e9)}]
| {incidents: map(select(.candidate | not) | .lead) | median, impacts: map(select(.candidate) | .lead) | median}
```

## Critical share caught

Of the firings of the rules whose severity is critical, the share that
caught an incident: what a team that wants "80% of critical alerts needed
action" reads. A rule's severity is its `severity` label; with
`--severity-labels LIST` (`settings.severity_labels`†), the first of LIST's
labels that has a value, and `severity`, read last when LIST doesn't have it.
A rule whose versions, or rules of one name, have several is
`critical/warning`, and counts when any of them is one counted
(`/api/v1/summary`'s `critical`: `lapilli serve --critical-severities`,
`critical` by default). The share is of the firings judged: with none,
`null`. `firings` counts every one, judged or not.

Rules copied in are still told apart by the `severity` label itself, whatever
`--severity-labels` says, and the severity the ledger keeps for a rule
follows the flag from the rule's next run.

Which rules are spare (`rules[].spare`) goes by the severities' order:
`critical`, `warning`, `info`, or with `--severity-order LIST`
(`settings.severity_order`†), LIST's, from the loudest.

```jq
# critical share caught: as the report has it
[.rules[] | select((.severity // "") | split("/") | any(. == "critical"))]
| {firings: (map(.firings) | add // 0), caught: (map(.white) | add // 0),
   judged: (map(.firings - (.unjudged // 0)) | add // 0)}
| {firings, caught, share_caught: (if .judged > 0 then .caught / .judged else null end)}
```

```jq
# critical share caught: as the summary has it
first(.rows[] | select(.team == "")) | .critical
```

```jq
# critical share caught: counted again
(.rules | map({key: .rule, value: (.severity // "")}) | from_entries) as $sev
| [.firings[] | select($sev[.rule] | split("/") | any(. == "critical"))]
| {firings: length, caught: map(select(.white)) | length, judged: map(select(.no_record | not)) | length}
| {firings, caught, share_caught: (if .judged > 0 then .caught / .judged else null end)}
```

## Firings during deploys (lapilli serve)

With `--deploys`, a firing came **during a deploy** when it started from
`--deploy-before` before the deploy's start to `--deploy-after` after its
end and agrees with the deploy on every label both have, one at least;
a deploy that names no label is everything's, every firing in its time
(docs/design/noc.md). It is marked, not judged apart: it is in `firings`
and `white` as any other, and also in the rule's `during_deploys`† and
`during_deploys_caught`†. Precision without them leaves them out of both
sides.

```jq
# during deploys (lapilli serve): as the report has it
[.rules[] | select(.firings > 0) | {rule, firings: (.during_deploys // 0), caught: (.during_deploys_caught // 0)}] | sort_by(.rule)
```

```jq
# during deploys (lapilli serve): counted again
[.firings | group_by(.rule)[] | {rule: .[0].rule, firings: map(select(.during_deploy)) | length,
   caught: map(select(.during_deploy and .white)) | length}]
```

## Firings during marked windows (lapilli serve)

A marked window is a span of a named kind, a sale, a launch, a campaign
(docs/design/marked.md), from `--marked`, `--config`, the UI or an
expression (`--mark`). A firing came **during a kind** when it started
during an occurrence of a window of the kind (each repeat of one that
repeats is one) and agrees with it on every label both have, one at
least; a window that names no label marks every firing, and a team's
window only the team's rules. A firing a quiet window excused isn't
marked. Like a deploy, it is marked, not judged apart: it is in `firings`
and `white` as any other, and also in its rule's `marked`†, by kind:
`firings`, `caught`, `refired` and `unjudged`†. A firing may be marked
with several kinds; `firings[].marked`† names them. Deploys are no kind
here: they are `during_deploys`†. **Outside a kind** is a count less the
kind's: precision outside a sale is `(white - marked.sale.caught) /
(firings - unjudged - marked.sale.firings + marked.sale.unjudged)`.

```jq
# marked (lapilli serve): as the report has it
[.rules[] | select(.marked) | {rule, marked: (.marked | map_values({firings, caught, refired}))}] | sort_by(.rule)
```

```jq
# marked (lapilli serve): counted again
[.firings | map(select(.marked)) | group_by(.rule)[]
 | {rule: .[0].rule,
    marked: ([.[] | .marked[] as $k | {k: $k, white, refired: (.refired // false)}] | group_by(.k)
             | map({key: .[0].k, value: {firings: length, caught: map(select(.white)) | length, refired: map(select(.refired)) | length}})
             | from_entries)}]
| sort_by(.rule)
```

`/api/v1/summary`'s `marked` holds, for each week, each kind with an
occurrence in it: `windows`, the occurrences; the firings marked, those
that caught something and re-fired, with precision inside the kind and
outside it; and the incidents and impact windows that started during an
occurrence of the kind and agree with it, as a firing does, caught,
caught only by noisy rules or missed, with their median lead. Count a
week's again from `/api/v1/report` over the same week:

```jq
# marked in a week: as the summary has it
first(.rows[] | select(.team == "")) | .marked | map_values({firings, caught, refired}) | with_entries(select(.value.firings > 0))
```

A row's `goals` (docs/design/goals.md) hold, besides each goal of each
week, a goal over a period once for each occurrence of its kind that
ended in the week, or is on now in this one: with `each`, `occurrence`,
`title`, `from` and `to`, and, of `no_worse_than`, `by` and `before`. Its
`value` is the measure inside the occurrence, as the Marked windows page
counts it, which `marked` doesn't give apart when two occurrences of a
kind meet one week.

```jq
# marked in a week: counted again
[.firings[] | select(.marked) | .marked[] as $k | {k: $k, white, refired: (.refired // false)}] | group_by(.k)
| map({key: .[0].k, value: {firings: length, caught: map(select(.white)) | length, refired: map(select(.refired)) | length}})
| from_entries
```

## What people did

With `--responses`, `--rollouts` or `--deploys` (`lapilli verdict`, and
[What people did when a rule fired](responses.md) says what each reads), a
report has the fields below. Without them it has none of them, and every other
number is what it was. A firing has one `response`, the first of these that
holds, as `firings[].response.kind`:

| `kind` | Which firings |
|---|---|
| `changed` | a change on its target started after it started, and no later than its end (the period's end, for one still on), and that change isn't routine |
| `acknowledged` | its page was acknowledged by a person, or resolved by one |
| `unanswered` | its page was not acknowledged, and its alert manager resolved it |
| `routine` | no page, and only routine changes on its target |
| `none` | nothing above is known, a page still open and unacknowledged included |

`response.change` is the change `changed` rests on, the earliest that isn't
routine; or, for the other kinds, the earliest routine one, shown and not
relied on (`routine: true`). `response.page` is the firing's page whatever the
kind. Its `labels` are the workload's `namespace` and its kind's name
(`deployment`, `statefulset`, `daemonset`), or a deploy's labels.

A change is routine when its target (a workload, all its rollouts, rollbacks
and scales together; or a deploy's labels) made n changes over the period T,
the firing lasted s, and 1 - e^(-(n-1)s/T) is at or above
`settings.routine` (`--routine`, 0.5). One change alone is never routine.

`response.useful` is `true`, `false` or `null`, as follows, the first that
holds:

| | `useful` |
|---|---|
| it caught an incident (`white`) | `true` |
| `kind` is `changed` | `true` |
| `kind` is `unanswered` | `false` |
| `kind` is `acknowledged`, and its target's changes are known at its start | `false` |
| it is black and judged (not `no_record`) | `false` |
| none of these | `null` |

A target's changes are known at a firing's start when the history had the
workload's series by then (`--rollouts`), or the deploys file lists a deploy
for the labels by then (`--deploys`). `lapilli verdict` has no person's
answer; `lapilli serve`'s, "needed action", is taken over this table.

`rules[].responses`, on each rule that fired, counts its firings:

| Field | Counts |
|---|---|
| `changed`, `routine`, `acknowledged`, `unanswered`, `none` | its firings by `kind`; they add up to `firings` |
| `useful`, `not_useful` | its firings with `useful` true, and false; the rest are unknown |
| `actionable` | `useful / (useful + not_useful)`, `null` with none of either |

The report's `responses` says what was read: `pages` read from the file;
`pages_unmatched`, those that no firing had as its page (worked out by
`lapilli verdict` alone: it is 0 in `lapilli serve`'s report); `changes`, the
rollouts, rollbacks, scales and deploys read (all of them, not only those a
firing had); `autoscalers_known`, whether `kube_horizontalpodautoscaler_info`
was in the history, `false` also without `--rollouts`. Where it is false,
every scale was counted, an autoscaler's too.

A firing no record judged (`no_record`) can still be useful or not useful.
The text says how many were so, the firings `no_record` with a `useful` that
isn't `null`, and `--noisy-by useful` counts them: it is the only number that
asks for no record.

Beyond the report:

- `--csv` has, after the columns above, `response` (the firing's `kind`),
  `useful` (`true`, `false`, or empty for unknown), and its rule's
  `rule_changed`, `rule_routine`, `rule_acknowledged`, `rule_unanswered`,
  `rule_none`, `rule_useful`, `rule_not_useful` and `rule_actionable` (empty
  for none), as in `rules[].responses`.
- `--metrics` has `lapilli_rule_responses` a rule and a `response` (`changed`,
  `routine`, `acknowledged`, `unanswered`, `none`) and `lapilli_rule_actionable`
  a rule that has a share.
- `--compare` shows ACTIONABLE, before to after, beside precision, in its
  text.

## Notifications worked out

With the alert manager's configuration (`--alertmanager-config`, or `--grafana`
with its notification policies; [Who a firing reached, worked
out](notifications-worked-out.md) says what each reads), `lapilli verdict` has
the fields below, unless `--notifications-worked-out=false`. Without them a report has none
of them, and every other number is what it was.

**They are worked out, not recorded.** They are what the alert manager would
have done with the firings, by a model of its routing, grouping, inhibition,
silences and time intervals, not what it did. `lapilli serve`'s `notifications`
are the record, of notifications really sent.

A firing has `notifications`: `notified`, the notifications that told of it
firing, one for each integration of each receiver it reached each time one went;
`paged`, those of them that are pages (the notification that opens an incident on
PagerDuty, Opsgenie, VictorOps and incident.io, which keep one for a group, so a
repeat updates it; each on another integration of a paging kind, or of a receiver
`--paging-receivers` matches); `on_paging`, those on an integration of a paging
kind, the pages and the repeats and updates among them; `first_page`†, when the
first page went; `sent`†, with `--json`, the first 100 of those notifications,
each `at`, `receiver`, `kind`, `index` (among the receiver's integrations of that
kind), `paging`, `page` and `reason` (`first`, `new`, `resolved` or `repeat`), and
`sent_more`†, how many more there were;
`receivers`, the receivers it reached; `no_integrations`†, those of them that
send nothing; and `muted`†, what kept it out of a notification, each with `kind`
(`inhibition`, `silence`, `mute_time_interval` or `active_time_interval`), `by`
(the inhibition rule's name, or its number from 1 when it has none; the
silence's id; the time interval's name) and, for an inhibition, `source_rule`†,
the rule whose firing inhibited it.

A rule has `notifications`, counted over its firings:

| | |
|---|---|
| `notified`, `paged`, `on_paging` | the sum of its firings' `notified`, `paged` and `on_paging`: a notification of three of its firings counts three, so these can add up, over the rules, to more than the report's |
| `paged_asleep`, `paged_off_hours` | its pages that went while people slept, and out of hours (`hours`, as firings are counted by); 0 without hours |
| `paged_for_nothing` | its pages of firings that are black (`white` false); with [responses](responses.md), of firings whose `response.useful` is `false` (not those it is `null` of) |
| `paged_for_nothing_asleep`, `paged_for_nothing_off_hours` | those of them while people slept, and out of hours |
| `inhibited` | its firings that were never notified, every flush of them muted by an inhibition rule (a firing held at one flush and sent at the next isn't) |
| `inhibited_by`† | the `source_rule` that most of those had, each firing weighing once |
| `grouped` | its firings that went out in a notification with a firing of another rule |
| `known`, `stopped`† | `known` is false when some hour of its firings wasn't worked out (the model stopped short, or no run reached the hour), and `stopped` says why, as the report's does: the counts above are then of the firings that were worked out, not of all of its firings. In `lapilli serve` it is set from the hours the ledger worked out, for each of the rule's firings from its start to its end |

The report has `notifications`: `worked_out`, always `true`; `notified`,
`paged` and `on_paging`, the notifications sent that told of a firing, the pages
among them, and those on a paging integration, each counted once however many
firings it told of; `groups`, the distinct groups (route and `group_by` values) the notifications were for, a group that goes on across stretches of hours counted once; `receivers`, the receivers that page and those the
firings reached, each with `name`, `kinds`, `paging` and `why`; `known`, false
when the model stopped short; `stopped`†, why it did (more than 100,000 groups, a
spent work budget, a context that ended): the numbers are then of part of the
period, and not known; and `warnings`†, what it changed without stopping (a
timing under a second, read as one second).

A firing's `notified` and `paged` can be counted again from the report as a
rule's are: the sum of its firings'. The rest follows the model, which is not in
the report: given the same configuration, silences, external labels and
firings, `lapilli verdict` gives the same numbers.

Beyond the report:

- `--csv` has, after the columns above, `worked_out_notified`, `worked_out_paged`,
  `worked_out_first_page` (RFC 3339 in UTC, empty for none), `worked_out_receivers`
  (a JSON array) and `worked_out_muted` (a JSON array of `kind: by`).
- `--metrics` has `lapilli_rule_notifications_worked_out` and
  `lapilli_rule_pages_worked_out` a rule.
- `--compare` has, in its summary, `notifications`: `worked_out`, `paged_before`,
  `paged_after`, `notified_before`, `notified_after`, `known` and `stopped`†; it is
  left out when the notifications weren't worked out. Its text and its Markdown
  start with the pages before and after, and show PAGED for each rule that differs;
  where either side stopped short they start with "Pages not known: the work-out
  stopped: …" and show nothing as a number.
- A comparison from `lapilli serve` (a pull request's report, and the MCP's
  `compare`) has `track_record` when changes to rules have been measured:
  `measured`, `as_predicted`, `fired_more`, `fired_fewer`, with `fired_more` plus
  `fired_fewer` being `measured` less `as_predicted`. `lapilli verdict --compare`
  never has it. Its text and Markdown end with a line of it.
- An expectation's budget `pages` is the most pages a week sends, counted as
  `week` counts firings: by the firings' own weeks.

## The firings as CSV

`lapilli verdict --csv`, and `/api/v1/report?from=&to=&format=csv` (31 days
at most, one at a time, as with every firing as JSON), give the firings a
row each, for a spreadsheet or a script:

| Column | |
|---|---|
| `rule` | the rule's name |
| `severity` | the rule's severity, as `rules[].severity` has it |
| `team` | in `lapilli serve`, the team that owns the rule; empty when none does, and in `lapilli verdict` |
| `labels` | the firing's labels, a JSON object, its keys in order |
| `start`, `end` | RFC 3339, in UTC; `end` empty while it still fires |
| `stone` | `white`, `black`, or empty for a firing a quiet window excused |
| `no_record` | `true` for a black stone not judged (above) |
| `incidents` | the ids of the incidents it caught, a JSON array |
| `refired` | `true` when it re-fired; `false` for an excused firing, which is in no rule's `refired` |
| `during_deploy` | `true` when it came during a deploy (`lapilli serve`) |
| `excused` | `true` for a firing a quiet window excused (`lapilli serve`): in none of the numbers |
| `marked` | the kinds of marked window it came during (`lapilli serve`), a JSON array, `[]` for none |
| `episode` | the episode it is of, as `firings[].episode`; empty for an excused firing, or with episodes not counted |

The firings are in order of their start, then of their rule. The file is
UTF-8 with no byte order mark: open it in a spreadsheet as UTF-8 (Excel's
Data, From Text/CSV), or a name in another script reads as other
characters.

A rule's name, a severity, a team, labels and incident ids come from
whoever wrote them, and are written so a spreadsheet shows them rather
than runs them, and a reader sees what is there:

- a control or format character (a line break, a tab, a bidirectional
  override) is written as `\u{...}`, as the text report writes it, and a
  backslash as `\\`, so no two names are written alike, in every cell and
  in the JSON of labels and incidents;
- a cell whose first character, past any spaces, is `=`, `+`, `-` or `@`,
  or one of their full-width forms (`＝`, `＋`, `－`, `＠`), is written with
  `'` before it. Take the `'` off to read the name as it is.

Labels and incidents are JSON, and their cells start with `{` or `[`.

## What stays the same

What is listed here keeps its name and its meaning in every release. While
the version is 0.x a minor release may still change it (GOVERNANCE.md),
and when one does:

- its changelog entry says so, under Changed, with what to do;
- a JSON field or a metric renamed, or changed in meaning, is written under
  its new name beside the old, as it was, for at least one minor release
  before the old one goes; a CSV column the same, the new one at the end;
- a label of a metric is renamed or taken away only with the metric's
  name, as above;
- a flag, a route of serve's API, a chart value, an input of the backtest
  action or a variable a recipe's header lists, renamed, is still taken
  under its old name until the next major release
  ([Renamed names](upgrading.md#renamed-names)): `TestActionInputsStable`
  and `TestRecipeVariablesStable` hold the inputs and the variables there
  are;
- a number defined here changes only with this document, in the same pull
  request.

A field, a column (at the end), a metric or a label may be added in a
minor release, said in the changelog. A patch release changes none of
them. A value of a label may be added too: `lapilli serve`'s
`lapilli_incidents` and `lapilli_impact_windows` have a fourth `state`,
`unreplayed`, from 0.72, for an incident that started before its ledger's
first replayed time; `caught`, `noisy_only` and `missed` keep their
meaning, and the four add up to the incidents listed. What isn't listed (`near_misses`, `rooms` and `rooms_cut` of a report or a comparison, `sweeps`, `sweeps_more` and `sweeps_cut` of a comparison, `suggestions`, `keep_firing_for_suggestions` (and in it `keep_firing_for_ns` and `new_keep_firing_for_ns`), `unrecorded`,
`unreplayed`, `hours`, `impact_short`, a rule's `unseen`, `no_data`, `for_outlasts`, `grafana_errors`
and `late`, an incident's `fired_after`, a firing's `after` and
`held_from`, the report's `late_cut`, `long_firings` and `long_firing_ns`
([design/longfirings.md](design/longfirings.md)), and the
metrics of `lapilli serve` about itself that aren't below) may change in a
minor release, said in the changelog.

`/api/v1/summary` keeps its own `schema` (docs/design/noc.md); the summary
of `--compare` its own too ([Pull request backtests in CI](pr-backtests.md), "What a tool reads is
stable").
The summary of `--compare` has `rooms` (`looked`, `little_now`, `little_before`,
`cut`, and `new`, `not_known`, `over` when not zero) only with `--room`: a field added in a minor release, left out as
`weeks` is when it wasn't asked for. So does `sweeps` (`swept`, `better`,
`more`, `cut`) only with `--sweep-changed`, and `sweeps`, `sweeps_more` and
`sweeps_cut` of the comparison. `incident` (`id`, `change`, `sooner_ns`) is there
only with `--incident` and `--compare`, as `incident_change` is.

### The report's fields

`lapilli verdict --json` and `/api/v1/report`. `TestReportFieldsStable`
holds them, and this list.

The report's durations are in nanoseconds, the fields ending in `_ns`
(`lead_ns`, `refire_ns`, `delay_ns` and the rest): the report alone. MCP,
the summary, preflight and the metrics give seconds (`delay_seconds`,
`median_lead_seconds`, `timeout_seconds`, names ending in `_seconds`). This
stays so: a `_ns` field keeps its unit and its name, and no `_seconds` one is
added beside it.

| Where | Fields |
|---|---|
| the report | `from`, `to`, `noisy_at`, `no_record`†, `unjudged`†, `unjudged_no_record_signal`†, `white_own_metric`†, `some_rules`†, `rules`, `incidents`, `firings`, `settings`, `responses`†, `notifications`† |
| `noisy_at` | `firings`, `precision` |
| `settings` | `lead_ns`, `match`, `linked_only`†, `refire_ns`, `unknown_length_ns`, `record_lookback_ns`, `impact_from`†, `impact_no_data`†, `record_by`†, `record_by_week`†, `impact_signals`†, `impact_rules`†, `depends`†, `zone`†, `noisy_by`†, `routine`†, `severity_labels`†, `severity_order`† |
| `settings.depends` | `label`, `depth`, `direction`, `edges`, `too_many`†, `over`† |
| `settings.impact_signals[]` | `name`, `for_ns`, `match`, `record`, `start`†, `lead_ns`† |
| `settings.impact_rules[]` | `rules`†, `labels`†, `signals`, `match`, `lead_ns`†, `require`†, `judged`† |
| `rules[]` | `rule`, `severity`†, `firings`, `white`, `white_own_metric`†, `black`, `refired`, `noisy`, `unjudged`†, `unjudged_no_record_signal`†, `no_record`†, `replayed`, `unsupported`†, `incidents`, `first`, `alone`, `spare`, `off_hours`, `off_hours_black`, `asleep`, `asleep_black`, `excused`†, `during_deploys`†, `during_deploys_caught`†, `during_deploys_unjudged`†, `impact_rule`†, `marked`†, `episodes`†, `unrelated`†, `action_yes`†, `action_no`†, `not_judged`† (the old name of the next, kept beside it until the last 0.x minor release), `judged_by_nothing`†, `responses`†, `notifications`† |
| `rules[].responses` | `changed`, `routine`, `acknowledged`, `unanswered`, `none`, `useful`, `not_useful`, `actionable` |
| `rules[].notifications` | `notified`, `paged`, `on_paging`, `paged_asleep`, `paged_off_hours`, `paged_for_nothing`, `paged_for_nothing_asleep`, `paged_for_nothing_off_hours`, `inhibited`, `inhibited_by`†, `grouped`, `known`, `stopped`† |
| `rules[].marked.*` | `firings`, `caught`, `refired`, `unjudged`† |
| `rules[].episodes` | `total`, `white`, `unjudged`†, `noisy` |
| `incidents[]` | `id`, `title`†, `start`, `end`†, `labels`†, `alerts`†, `candidate`, `caught_by`, `signal`†, `real`†, `not_known`† |
| `incidents[].alerts[]` | `rule`, `labels`† |
| `incidents[].caught_by[]` | `rule`, `delay_ns`, `noisy`, `linked`†, `dependency`† |
| `firings[]` | `rule`, `labels`†, `start`, `end`†, `white`, `own_metric`†, `incidents`†, `no_record`†, `refired`†, `during_deploy`†, `signals`†, `marked`†, `episode`†, `day`†, `unrelated`†, `action`†, `not_judged`† (the old name of the next, as above), `judged_by_nothing`†, `response`†, `notifications`† |
| `notifications` | `worked_out`, `notified`, `paged`, `on_paging`, `groups`, `receivers`, `known`, `stopped`†, `warnings`† |
| `notifications.receivers[]` | `name`, `kinds`, `paging`, `why` |
| `firings[].notifications` | `notified`, `paged`, `on_paging`, `first_page`†, `sent`†, `sent_more`†, `receivers`, `no_integrations`†, `muted`† |
| `firings[].notifications.muted[]` | `kind`, `by`, `source_rule`† |
| `responses` | `pages`, `pages_unmatched`, `changes`, `autoscalers_known` |
| `firings[].response` | `kind`, `useful`, `change`†, `page`† |
| `firings[].response.change` | `kind`, `at`, `labels`†, `routine` |
| `firings[].response.page` | `id`, `sent`, `acknowledged`†, `resolved`†, `resolved_by`† |

### The metrics

`lapilli verdict --metrics`, and `lapilli serve`'s `/metrics` over the last
seven days. `TestMetricsStable` holds each name, and that its series have
these labels and no others. A label in brackets is there only when it has
a value: a rule's `severity` when it has one, its `team` when a team owns
it, which only `lapilli serve` says.

| Metric | Labels |
|---|---|
| `lapilli_rule_firings` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_caught` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_nothing` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_unjudged` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_refired` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_incidents` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_incidents_first` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_incidents_alone` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_nothing_by_hours` | `rule`, [`severity`], [`team`], `hours` (`asleep`, `off_hours`, `at_work`) |
| `lapilli_incidents` | `state` (`caught`, `noisy_only`, `missed`, and, in `lapilli serve`, `unreplayed`), `source` (`written`, `impact`) |
| `lapilli_incidents_not_known` | `source` (`written`, `impact`) |
| `lapilli_incident_detection_delay_seconds` | `incident` |
| `lapilli_last_run_timestamp_seconds` | |
| `lapilli_rule_episodes` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_episodes_caught` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_responses` | `rule`, [`severity`], [`team`], `response` (`changed`, `routine`, `acknowledged`, `unanswered`, `none`) |
| `lapilli_rule_actionable` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_notifications_worked_out` | `rule`, [`severity`], [`team`]: `lapilli verdict` alone, worked out, not recorded |
| `lapilli_rule_pages_worked_out` | `rule`, [`severity`], [`team`]: `lapilli verdict` alone, worked out, not recorded |
| `lapilli_rule_action` | `rule`, [`severity`], [`team`], `answer` (`yes`, `no`): `lapilli serve` alone |
| `lapilli_impact_windows` | `signal`, `state` (`caught`, `noisy_only`, `missed`, and, in `lapilli serve`, `unreplayed`) |
| `lapilli_impact_signal_start_timestamp_seconds` | `signal` |
| `lapilli_rule_firings_during_deploys` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_caught_during_deploys` | `rule`, [`severity`], [`team`] |
| `lapilli_rule_refired_weeks` | `rule`, [`severity`], [`team`] |
| `lapilli_refired_weeks` | [`team`] |
| `lapilli_weeks_counted` | |
| `lapilli_incident_state` | `incident`, `source`, [`signal`], `state` |
| `lapilli_incident_lead_seconds` | `incident`, `source`, [`signal`] |
| `lapilli_incident_team` | `incident`, [`team`] |
| `lapilli_rule_notifications` | `rule`, `receiver`, `reason` |
| `lapilli_serve_cursor_timestamp_seconds` | |
| `lapilli_serve_run_duration_seconds` | |
| `lapilli_serve_runs_total` | `kind`, `result` |
| `lapilli_serve_firings_avoided` | |
| `lapilli_serve_nothing_avoided` | |
| `lapilli_serve_rule_changes` | `outcome` |
| `lapilli_serve_incident_last_timestamp_seconds` | |
| `lapilli_serve_edits` | |
| `lapilli_serve_source_last_timestamp_seconds` | `source` |
| `lapilli_serve_source_firings` | `source` |
| `lapilli_serve_source_quiet_seconds` | |
| `lapilli_serve_notifications_since_timestamp_seconds` | |
| `lapilli_serve_notifications_last_timestamp_seconds` | `source` |
| `lapilli_serve_deploys_last_timestamp_seconds` | |
| `lapilli_serve_deploys_read_timestamp_seconds` | |
| `lapilli_serve_incidents_passed_over` | |
| `lapilli_goal_met` | `goal`, [`team`] |
| `lapilli_goal_known` | `goal`, [`team`] |
| `lapilli_goal_value` | `goal`, [`team`] |
| `lapilli_goal_weeks_met` | `goal`, [`team`] |
| `lapilli_expectations_held` | |
| `lapilli_expectations_broken` | |
| `lapilli_rule_expectations_broken` | `rule` |
| `lapilli_rule_firings_marked` | `rule`, [`severity`], [`team`], `kind` |
| `lapilli_rule_caught_marked` | `rule`, [`severity`], [`team`], `kind` |
| `lapilli_marked_on` | `kind` |
| `lapilli_serve_marked_read_timestamp_seconds` | |

The first thirteen are `--metrics`' too. The next two are there with named
impact signals, in `--metrics` and in `lapilli serve`'s `/metrics` (over
its last seven days): each signal's windows by state, and from when it
keeps the record (none for a signal that doesn't, or whose data a
selector has none of); `TestVerdictMetricsStable` and
`TestSignalMetricsStable` hold them. The rest are `lapilli serve`'s
alone; `lapilli_incident_state` and `lapilli_incident_lead_seconds` have
`signal` on a named signal's windows, one incident having one signal. The goals' four (docs/design/goals.md) are of the last whole week,
from Monday in `--tz`, for each goal `--config` declares: everyone's
without `team`, a team's with it, as the leader worked them out after its
last round; `lapilli_goal_met` and `lapilli_goal_value` have no series for
a week not known (`lapilli_goal_known` 0), and `lapilli_goal_weeks_met`
counts of the twelve whole weeks before this one, as
`lapilli_weeks_counted` does. A goal over a period (`each: KIND`) is of
its latest occurrence that ended, and `lapilli_goal_weeks_met` counts its
occurrences met that ended in those twelve weeks, so, of a kind more often
than weekly, it can be over `lapilli_weeks_counted`. 500 series of each at
most, the goals missed first, goals over a period among them. `lapilli_rule_incidents_first` and `lapilli_rule_incidents_alone`
are left out of a report of some of the rules (`--rule`), as what a rule
adds to the others can't be said there. `lapilli_rule_responses` and
`lapilli_rule_actionable` are `lapilli verdict --metrics`' alone, and only
with `--responses`, `--rollouts` or `--deploys`; the second has no series for
a rule with no firing useful or not ([What people did](#what-people-did)).

### The CSV's columns

`rule`, `severity`, `team`, `labels`, `start`, `end`, `stone`, `no_record`,
`incidents`, `refired`, `during_deploy`, `excused`, `marked`, `episode`,
`unrelated`, `action`, in that order. `TestCSVColumns` holds them. With
responses, these follow ([What people did](#what-people-did)): `response`,
`useful`, `rule_changed`, `rule_routine`, `rule_acknowledged`,
`rule_unanswered`, `rule_none`, `rule_useful`, `rule_not_useful`,
`rule_actionable`. With the notifications worked out ([Notifications worked
out](#notifications-worked-out)), these follow those: `worked_out_notified`,
`worked_out_paged`, `worked_out_first_page`, `worked_out_receivers`,
`worked_out_muted`. With any firing
[judged by a signal on a metric the rule reads too](#judged-by-a-signal-on-a-metric-the-rule-reads-too),
`lapilli verdict`'s CSV ends with `own_metric`, the metrics as a JSON array, `[]` for a firing
that wasn't; a report with none has no such column.
`unrelated` is the JSON list of the incidents a person said the firing is
unrelated to (`firings[].unrelated`), `action` their answer to whether it
needed someone to act (`yes`, `no`, or empty).

### lapilli preflight's report

`lapilli preflight --json` (docs/design/preflight.md). Its items' ids, their
states and the fields below keep their names; a new check is a new id.
`TestPreflightStable` holds them, and this list. A field marked † is left
out when it is zero or empty, as in the report.

| Where | Fields |
|---|---|
| the report | `version`, `lapilli`, `items`, `estimates`, `left_out`, `asked` |
| `items[]` | `id`, `state` (`ok`, `problem`, `unknown`), `what`, `why`†, `fix`†, `failed`† (of a `queries.*` item, with `--queries`) |
| `items[].failed[]` | `rule`, `reason` (`parse error`, `unknown function`, `too many samples`, `timeout`, `not let in`, `failed`), `why`†: a rule whose query the history, Loki or Grafana refused or couldn't answer |
| `asked` | `requests`, `by`, `refused` |
| `estimates` | `hourly`†, `backfill`†, `nights`†, `beside`†, `backtests`†, `memory`† |
| `estimates.hourly` | `runs`, `requests`, `most`, `day`, `by`, `guard`, `impact`, `seconds`†, `share`†, `while_backtest`† |
| `estimates.hourly.while_backtest` | `rate`, `seconds`, `share`†: with `--backtest-listen` and `--max-rate`, the runs while a backtest runs the whole hour |
| `estimates.backfill` | `pieces`, `requests`, `most`, `by`, `guard`, `impact`, `rate`†, `seconds`†, `piece_hours`† |
| `estimates.nights` | `hours`, `nights` (`-1`: never, the catch-up falls further behind), `per_night` |
| `estimates.beside` | `day`, `by` |
| `estimates.backtests` | `share`, `rate`†, `parallel`, `timeout_seconds`, `fit`†, `rules`, `days`, `changed`, `shared`, `changed_days`, `shared_days` (`0`: not a day fits), `week_rules`†, `day_rules`† (how many of the rules changed fit 7 days, and a day, when all of them don't) |
| `estimates.memory` | `from` (`alerts`, `caps`), `peak_bytes`, `request_bytes`, `limit_bytes`, `cgroup_bytes`†, `backtest_bytes`† |

The ids: `rules.read`, `rules.replayable`, `rules.sources`, `rules.history`, `expressions`,
`history.reach`, `history.loki`, `history.grafana`, `history.alerts`,
`history.intervals`, `queries.history`, `queries.loki`, `queries.grafana`, `grafana.notifications`, `grafana.alertmanagers`, `content.alertmanager`, `notifications.routing`,
`grafana.write`, `changes.cloud`, `changes.aws`, `changes.azure`, `changes.google`,
`changes.oci`, `changes.ruler`, `changes.loki`, `changes.recipe`,
`changes.approvers`, `inputs.files`, `secrets.files`,
`ledger.sqlite`, `ledger.postgres`, `signin`, `backtest.trust`,
`backtest.issuers`, `access`, `estimate.hourly`, `estimate.backfill`,
`estimate.nights`, `estimate.beside`, `estimate.backtests`,
`estimate.memory`. The keys of `asked.by` and of the estimates' `by` are the
APIs asked (`prometheus`, `loki`, `grafana`, `ruler`, `alertmanager` (a Mimir's
or a Cortex's `--alertmanager-config`), `alarms:SOURCE`, `signin`, `on_call` (and `on-call`, its old name, kept beside it with the same count until the last 0.x minor release; the requests are counted once in `requests`), `credentials`, `backtest` (the backtest port's
issuers' discovery documents and keys), and what a cloud's identity may write
is asked of, `iam:aws`, `iam:azure`, `iam:google`, `iam:oci`); of `estimates.beside.by`, what asks
(`rules`, `loki_rules`, `alarms`, `check_replay`, `scrape_intervals`,
`grafana_notifications`, `grafana_routing`, `grafana_alertmanagers`, `alertmanager_config`, `grafana_data_sources`,
`on_call`). The texts of `what`, `why` and `fix` may change in any release.
