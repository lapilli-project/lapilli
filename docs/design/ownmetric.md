# Caught by a signal on a metric the rule reads too

Status: built: step 1 (`lapilli verdict`), step 2 (`lapilli serve`) and step 3
(the docs and the UI's languages). It changes no verdict and no number there
is: it says, of a catch, what it was judged by.

## Why

An impact signal is often written with the query of an alert: the 5xx rate
that pages is also the 5xx rate that says users were hurt. A rule judged by
such a signal agrees with it because both read one metric. That is fine
while the metric is right. When it is wrong, both can be: a probe that looked
for a page's old title failed for as long as the title was new, its alert
fired, its signal opened a window, and the alert was called right, at a
precision of 100%, about a site that answered all along.

Nothing in the report tells that catch from one another metric bears out.
Over four weeks of one team's alerts, about four catches in ten were judged
only by a signal that read a metric the rule read too, and for four rules
every catch was. Those precisions say less than they look to.

## What it is

A catch is **judged by a signal on a metric the rule reads too** when all
of these hold:

1. every incident the firing caught is a window `--impact` found
   (`incident.Candidate`), of a named signal or of the one with no name:
   none was written down, copied in from a tool, or named by a person;
2. each of those windows' signals reads a metric the rule's condition reads;
3. nobody confirmed any of those windows as an incident, or marked the
   firing "This was real".

So another signal's window over the same time, or a person's word, takes it
out: something else bears it out.

It says that a wrong metric could make rule and signal wrong together, not
that the metric did: where an expression reads several (`errors > 1 or
latency > 2`, `probe_failed or uptime_failed`), the window or the firing may
have come from another of them. Only that they share one is said.

**Reads a metric.** The names in the selectors of the expression
(`rules.Selectors`): of a Grafana rule, those of every query its condition
uses. A selector named by a regular expression (`{__name__=~...}`) reads
none we can name; `{__name__="x"}` reads x. A recorded series counts as the
metrics its recording rule reads, where that rule is among those read, to ten
rules deep; else as its own name. Two selectors of one name whose equality matchers differ on a
label (`job="a"`, `job="b"`) read different series, and don't share it. A
condition that isn't PromQL (LogQL, a cloud's alarm), or one on another data
source than the history the signals are read from, shares none.

**What it gets wrong, both ways.** It can miss: a name that can't be read
(a regular expression), a rule that isn't PromQL, a recorded series whose
recording isn't known, versions of a rule that differ. It can say too much:
where either expression reads several metrics, another of them may be what
fired. So the count is neither a lower nor an upper bound; it is of catches
whose rule and signal read one metric in common.

## Where it shows

- **`lapilli verdict --json`, `/api/v1/report`:** `white_own_metric` on a
  rule and on the report, a part of `white`; `own_metric` on a firing, the
  names of the metrics it was judged on, sorted (one field, a list, in place
  of a flag and a list). Absent at 0. In the CSV, a last column.
- **The text report,** one line after the table, when there is any (the
  digest says the same line, in its place with the lines about precision): "12 of the 40 catches were judged only by an impact signal that
  reads a metric the rule reads too: were that metric wrong, both could be.
  Every catch of these rules was: HighErrorRate (8, http_requests_total),
  SiteDown (4, probe_success)." Five rules at most, those whose every catch
  is first.
- **A rule's page,** under its precision, only when there is any, over the
  weeks shown: "8 of them judged only by a signal that shares its metric",
  which opens to "8 of its 8 catches were judged only by an impact signal that
  reads a metric this rule reads too (http_requests_total): were that metric
  wrong, both could be." and what to do, with links.
- **The weekly digest,** the same line as the report's, in the digest's
  language, with the lines about precision.
- **`/api/v1/report`, a rule's line of `/api/v1/rules`, MCP's `rule`:** the
  same fields.

What to do is said once, on the rule's page and in `docs/impact.md`: dismiss
a window that wasn't an incident; tie the rule to a signal on another metric
(a probe's alert to the load balancer's errors) where one would see it.

## What doesn't change

Precision, noisy, near misses, goals, proposals and `verdict.Semantics`. A
symptom alert judged by the same symptom is a sound way to work, so this is
a remark, never a black stone, nor a reason to call a rule noisy. No flag,
no schema: it is worked out from the rules and signals as they stood for
the week, as the report already reads them.

## Cost

A rule's and a signal's names are read once for each version of the rules,
and compared for the rules with a catch alone. In `lapilli serve`, a version's
recording rules are read once and kept, and the firings are read near the
windows of impact signals, for the rules that share a metric with a signal.

## Not done

- Not weighing precision by it: two numbers for one thing, and the second
  would be read as the true one.
- Not telling metrics that derive from one source under two names (a load
  balancer's count and a mesh's): not knowable from the expressions.
- Not saying it of a catch by dependency, whose incident is another
  service's: it bears out more than a metric the rule reads does.

## Step 1, as built

- `rules.ExprMetrics`, `Reads.Rule` and `Shared` (`internal/rules/ownmetric.go`)
  work out what an expression or a rule reads, on `Selectors`; a rule that
  isn't PromQL reads none, and nor does a series named by a regular
  expression. A recorded series is what its recording rule reads, ten deep,
  a cycle read as the name it is, a matcher on it kept over the source's
  except on a label the recording rule sets.
- `verdict.Options.OwnMetric`, a function from a rule's name and a signal's
  ("" for the one with no name) to the shared names, nil for not known: what
  `lapilli serve` and any other caller of `Judge` leave, with the report
  exactly as it was. `Judge` asks it once for each rule and signal.
- A firing is judged by a signal on a metric the rule reads too when it is
  white, caught at least one incident directly, every one of those is a
  window that nobody confirmed (not `Real`), and each window's signal shares
  a metric. A firing
  that caught anything by the service graph too isn't said, not only one
  white by it alone: its catch by the graph is borne out by more than the
  rule's metric.
- Of a rule replayed as several versions (`--rules` with a history), the
  names are those every version of the rule shares: `Options.Versions` don't
  say when each took effect, and a firing carried over a change is
  the new version's alert. It can miss a catch that a version did.
- Following recorded series is bounded: recordings that say the same (a
  rules history holds each once a version) are one, and one `Expr` or `Rule`
  call follows at most 4,096 recorded series, past which it answers none,
  never a part. Recordings of one name that differ multiply as deep as they
  go; a real set reads a few dozen, so a few thousand is room for hundreds
  of recordings. A cycle is followed once round (counted by visits in its
  test), the ten-deep cap being the second guard.
- `lapilli verdict` reads the recording rules of the `--rules` files too,
  only when a signal is read and nothing is compared
  (`verdictFlags.recordings`; `recorded` holds them only with `--compare`).
  Collecting them charges the input more than reading the rules does, so a
  file refused with them is read again without, as it always was, and none
  of its recordings is known: a remark never stops a run. The option is
  given to the one judgement of the report, not to those its suggestions
  and near misses make. `lapilli verdict` reads its
  impact signals and its rules through one history, so the two are of one
  data source.
- The text line is after the rules' table. The CSV column follows the others
  only when the report has any, as the columns of responses and notifications
  do, so no column moves and a report with none is as it was. The Markdown
  report doesn't say it.

## Step 2, as built

`lapilli serve` says it in exactly two places on screen, a rule's page and the
weekly digest, and in the fields where it answers the same data to machines.
Not on the overview, the rules list, the scheduled reports' sections or
anywhere else. No flag, no chart value, no schema change: the ledger keeps a
firing's `white` and not what caught it, so it is worked out as it is read,
as the firings that came after an incident were (`ledger.LateOf`).

- `verdict.OwnMetricOf` decides it, for `Judge` and the ledger alike, so that
  they can't drift apart: a white firing none of whose catches was by the
  service graph, every direct catch of which is a window an impact signal
  found that nobody confirmed and "This was real" didn't write, each window's
  signal sharing a metric with the rule. A catch a person said is unrelated
  isn't one.
- `ledger.OwnMetricOf` works it out over `[from, to)`, as `verdict.Judge`
  does for the same firings, incidents and options (a test holds them
  equal): by rule the count and the metrics, and with a flag the metrics by
  firing id. It reads only the white firings of rules that share a metric
  with some signal, near the windows of the signals, in spans (the windows
  that meet are one read), and nothing at all when no rule shares. A window
  confirmed or dismissed doesn't count in the ledger already, and what
  stands for one confirmed is the incident it was written as, a person's.
- Bounds, replaced in tests: 4,000,000 firing-and-incident checks
  (`ledger.OwnChecks`), 1,000,000 firings read (`OwnRows`) and 10,000 spans
  (`OwnSpans`). If one is hit, nothing is said for the span, not a part of
  it, and serve logs it once for the read, as it does a read of the firings
  that came after an incident.
- `ledger.ReportFor` and `ReportFirings` fill `white_own_metric` on the
  report and its rules, and `own_metric` on firings when they are asked for,
  only when `Options.OwnMetric` is set; with it nil nothing is read and the
  report is what it was.
- serve gives `Options.OwnMetric` from the versions of the rules in effect
  over the span, the impact signals in effect (the named ones, as the flags
  and the Settings page set them, or the one with no name, `--impact` or the
  Settings page's) and the recording rules in the versions' documents.
  `rules.OwnMetricFunc` is what `lapilli verdict` and serve share. Of a rule
  in several versions, the names every version shares, as in step 1. If the
  recording rules of a version can't be collected, it goes on without them
  and the log says so; a remark never fails a page, the digest or a run.
- The recording rules are read with the version's rules, in the one parse
  there was, and kept with them (128 versions), once for the versions whose
  recording rules say the same. A change to a recording rule alone makes no
  version, as it changes no alerting rule: until the next one, a recorded
  series is read as the version's documents had it.
- What a condition reads is worked out once for the versions it is the same
  in, so 500 rules over 128 versions take some 30 ms, of Prometheus or of
  Grafana. The counts are kept by the ledger's generation, the span, the
  rules, the signals and the versions (64 at most).
- A rule's page, its line of `/api/v1/rules` and MCP's `rule` have the count
  of the weeks shown (`WhiteOwnMetric` and `OwnMetric` in `/api/v1/rules`,
  whose fields are named so); the rules list's page and MCP's `rules` don't,
  nor `/api/v1/rules` inside or outside a kind of marked window, whose
  counts are a part of the weeks'. The
  digest's report has it, a team's digest counts its own rules alone, and
  `digest.ready` has `white_own_metric` when it is over 0. The week before
  the digest's, read for its counts alone, doesn't. `redact=true` gives the
  names the aliases `--redact` does.
- The digest's line is `verdict.OwnMetricNoteIn`, said in `--lang`, put with
  the lines about precision, ahead of the table, and cut at 4 KiB in the
  chat's text, as the rest of the digest is cut at its own bounds (a Slack
  message at 39,000 bytes, `text` at 256 KiB).
- The rule's page says one short line under the precision, "8 of them judged
  only by a signal that shares its metric", plain secondary text and not a
  warning colour. Opened, as the definitions beside it are, it says the
  sentence with the count and the metrics (three at most, then "and N more")
  and what to do, with a link to the windows of impact signals and to the
  Settings page's signals or criteria: said in the open, eleven lines made
  the card, and those beside it, twice as tall.

Not done in serve: a count on the rules list, the overview or the scheduled
reports' sections. What a page or a run costs doesn't grow with the ledger
beyond what `LateOf` already costs: the firings are read only near windows of
signals, for rules that share a metric, within the bounds above.

## Steps

1. `verdict`: names, sharing, the count and the text, with `lapilli verdict`.
2. `serve`: the ledger's path, the rule's page, the digest, the API and MCP.
3. Docs: `numbers.md`, `impact.md`, `how-it-judges.md`; the UI's languages.
   Done with step 2.
