# Caught by a signal on a metric the rule reads too

Status: Step 1 built (`lapilli verdict`); steps 2 and 3 not. It changes no
verdict and no number there is: it says, of a catch, what it was judged by.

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
- **The text report and the digest,** one line after the table, when there
  is any: "12 of the 40 catches were judged only by an impact signal that
  reads a metric the rule reads too: were that metric wrong, both could be.
  Every catch of these rules was: HighErrorRate (8, http_requests_total),
  SiteDown (4, probe_success)." Five rules at most, those whose every catch
  is first.
- **A rule's page,** under its precision: "8 of its 8 catches were judged
  only by a signal that reads http_requests_total, which it reads too",
  with what to do.
- **MCP's `rule`,** the same field.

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
and compared for the rules with a catch alone.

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

## Steps

1. `verdict`: names, sharing, the count and the text, with `lapilli verdict`.
2. `serve`: the ledger's path, the rule's page, the digest, the API and MCP.
3. Docs: `numbers.md`, `impact.md`, `how-it-judges.md`; the UI's languages.
