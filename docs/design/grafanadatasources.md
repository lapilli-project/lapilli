# Grafana's rules on Elasticsearch and OpenSearch, replayed through Grafana's query API

Status: built (step 1, and `lapilli verdict --compare` and `lapilli serve` of
step 2). Accepted on 2026-12-14. It changes how a Grafana rule whose
condition reads an Elasticsearch or OpenSearch data source is judged:
replayed, as a Prometheus or Loki rule is, instead of judged only from
Grafana's alert state history ([grafanajudged.md](grafanajudged.md)). It is
opt-in, and a rule it can't replay stays judged from that history, as
today.

What is said here of Grafana comes from its source at v13.3.3 (and v12.2.0
where named), of the Elasticsearch data source from
`grafana/grafana-elasticsearch-datasource` 12.9.7 (commit `a9b73ccd`), and
of the OpenSearch data source from `grafana/opensearch-datasource` 2.34.9
(commit `9f429284`), all read for this note; links are under
[Sources](#sources). Where only documentation or source says so, and a real
Grafana and cluster would have to confirm it, it says **(source only)** or
**(docs only)**. Where it isn't known, it says unknown.

## Why

Since 0.68 a Grafana rule on a data source that is neither PromQL nor LogQL
is judged from what Grafana's own history says it fired. That gives its
firings and nothing else: no longer `for`, no near misses, no room, no
backtest of a change ([docs/limits.md](../limits.md), first bullets).
ROADMAP.md keeps "SQL and the other data sources" out because "a database
keeps no history of what a query returned". That holds for a table of
current state. It doesn't hold for a search over time-stamped documents:
Grafana supports alerting on Elasticsearch for metric queries whose last
bucket aggregation is a date histogram, and marks the rest Limited or Not
supported (Elasticsearch alerting docs, the table "Metrics with Date
histogram: Supported, Recommended for alerting"). Such a query, asked for a
past range, reads the documents stamped in that range. The index is the
history, as long as it keeps them and they had arrived.

Elasticsearch and OpenSearch come first: alerting on them reads
time-stamped documents by construction (the plugin always filters on the
time field), both run in Docker, so a test against real servers can run in
CI, and their two plugins differ in the one place that matters for cost
(below), so both have to be built for.

## What it reads

Every request goes to the Grafana `--grafana` names, with the token in
`--grafana-token-file`, through the client the Loki proxy already uses
(`source.GrafanaLoki`'s `noRedirects`: no redirects, five minutes a
request, the token read from its file for each request). Nothing is asked
of Elasticsearch or OpenSearch directly.

| Request | Already read | What for |
|---|---|---|
| `POST /api/ds/query` | no | each evaluation's queries, with the rule's own query model, the evaluation's time range and the alert path's defaults |
| `GET /api/frontend/settings` | yes (`source.GrafanaHistory.Where`, `buildInfo.version`) | Grafana's version, which decides batching (12.2 and later); each data source's plugin version (`datasources[name].meta.info.version`, **source only**: `pkg/plugins/models.go` `PluginMetaDTO` embeds the plugin's `JSONData`), printed with the report |
| `GET /api/datasources/uid/UID` | yes (`source.GrafanaDataSources`) | the data source's `type`: `elasticsearch`, or `grafana-opensearch-datasource` (the plugins' `plugin.json` ids) |
| `GET /api/access-control/user/permissions` | yes, for writes (`internal/preflight/writes.go` `grafanaPermissions`) | in `lapilli preflight` only: `datasources:query` on each data source |
| Grafana's alert state history | yes (0.50, [grafanahistory.md](grafanahistory.md)) | `--check-replay`, and the rules this can't replay |

### The token

`/api/ds/query` is authorized by `datasources:query` on each data source
named in the body (`pkg/api/api.go`, the route with
`ac.EvalPermission(datasources.ActionQuery)`). The documentation says that
"by default, any user in an organization can query the data sources in that
organization. For example, a user with the `Viewer` role can issue any
possible query to a data source" (Data source management), and that data
source permissions can restrict it. The Viewer token Lapilli asks for today
is enough by default: no new role. Viewer's fixed roles in the RBAC table
don't list `fixed:datasources:reader`; the query right comes from the data
sources' own default permissions (**docs only**). Which data sources a
token may query is what `/api/access-control/user/permissions` says once
every rule is applied, so preflight reads that, not the role.

## What Grafana's alert path sends

The replay has to send what Grafana sent, so this is what it must
reproduce. All of it is in `pkg/services/ngalert/eval/eval.go`
(`getExprRequest`, `buildDatasourceHeaders`) and `pkg/expr` at v13.3.3.

1. **The time range.** Each query's `relativeTimeRange {from, to}`, in
   seconds, made absolute at the scheduled evaluation time `t` as
   `[t − from, t − to]` (`expr.RelativeTimeRange.AbsoluteTime`). Nothing
   is rounded. `t` is the scheduler's tick: ticks fall on multiples of its
   base interval since the epoch (`schedule/ticker.GetStartTick`), and a
   rule is on its interval's own grid unless jitter is configured
   (`schedule/jitter.go`). The replay already places Grafana's rules on
   that grid ([states.md](states.md), section 5), and asks the same `t`.
2. **`intervalMs` and `maxDataPoints`.** `AlertQuery.GetModel` writes
   `intervalMs` 1000 and `maxDataPoints` 43200 into the model where they
   are missing or 0 (`ngalert/models/alert_query.go`, `defaultIntervalMS`,
   `defaultMaxDataPoints`). `/api/ds/query` would default them to 1000 and
   **100** (`pkg/services/query/query.go` `parseMetricRequest`; the HTTP API
   docs say the same), so Lapilli always sends both, as `GetModel` makes
   them.
3. **`queryType`** is the alert query's own field, beside the model, not
   in it; `/api/ds/query` reads it from the model. Lapilli puts the alert
   query's `queryType` in the model it sends, when set.
4. **Headers.** The alert path gives the data source `FromAlert: true`,
   `X-Cache-Skip: true`, an `http_X-Rule-<key>` for each piece of the rule's
   metadata, and `X-Grafana-Org-Id`. `/api/ds/query`, for one data source
   and no expressions, gives the plugin no headers of its own
   (`handleQuerySingleDatasource`, `Headers: {}`); the client's
   `X-Grafana-From-Expr` reaches the plugin through the tracing-header
   middleware (`pluginsintegration/clientmiddleware/tracing_header_middleware.go`).
   So `FromAlert` can't be sent. What it changes in the two plugins is
   below; Lapilli sends `X-Grafana-From-Expr: true` and `X-Cache-Skip: true`.
5. **One query a request.** Grouping a rule's queries by data source into
   one request is behind `sseGroupByDatasource`, experimental and off by
   default (`expr/nodes.go` `executeDSNodesGrouped`). So by default each
   query of an evaluation reaches its plugin alone, as Lapilli's requests
   do (several evaluations of one query in a batch are another matter,
   below).
6. **Frames to series.** What the plugin answers goes through
   `ResultConverter.Convert` (`expr/converter.go`): no frames, or one frame
   with no fields, is NoData; a numeric table (one number field, the rest
   strings) is a number set with the strings as labels
   (`isNumberTable`, `extractNumberSet`); otherwise the frames must be time
   series and become one series per number field (`WideToMany`), each with
   its field's labels. The fixes for Graphite, TestData, Dynatrace and
   InfluxDB frames (`checkIfSeriesNeedToBeFixed`) don't apply to
   Elasticsearch or OpenSearch.
7. **Reducing points that aren't numbers.** In Grafana's reduce
   (`expr/mathexp/reduce.go`), a null point (an empty bucket's mean) makes
   `sum`, `mean`, `min`, `max` and `median` NaN in the default mode;
   `count` counts it; `last` is it. `dropNN` and `replaceNN` drop or
   replace nulls as they do NaN and infinities. Lapilli's `reduce` and
   `reduceMode` (`internal/replay/replay.go`) already treat none (a NaN
   with a payload) so, for Loki's points.
8. **NoData** is `eval.IsNoData` (`eval.go`) of what the converter made,
   and the rule's `noDataState` says what it does, as the replay already
   applies ([states.md](states.md), section 1).

## What the two plugins do with it

Because Lapilli sends the same query model, range, interval and point
limit, the plugin builds the search itself: its defaults, its auto
interval, its index pattern and its bucket budget aren't reimplemented in
Lapilli. They matter only for batching, for labels and for why one long
answer can't be cut into evaluations.

**Elasticsearch 12.9.7** (`pkg/elasticsearch`):

- Each query is searched over its own `TimeRange`, and all the regular
  queries of one request go in one `_msearch` (`data_query.go`
  `executeRegularQueries`). When the `_msearch` fails, its error is given to
  the first query's refId alone.
- The range is a filter `gte from`, `lte to` in epoch milliseconds
  (`data_query_processor.go`, `client/query_builder.go`
  `AddDateRangeFilter`): both ends are in.
- A date histogram's `auto` interval becomes `fixed_interval` of the
  query's `intervalMs` (`$__interval_ms`, `client/macros.go`), 1s for an
  alert by default; `min_doc_count` defaults to 0, and `extended_bounds` is
  `{min: from, max: to}`; `offset`, `time_zone` and `missing` pass through
  (`aggregation_factory.go` `addDateHistogramAgg`). Under a terms or
  filters aggregation, an auto interval is widened from the range to keep
  65,535 buckets at most (`auto_interval.go` `clampAutoInterval`).
- Terms take the saved size (500 when none, `data_query.go`
  `defaultSize`), `min_doc_count`, and order; a query that saved no order
  is `_term desc` ("the same default the editor displays",
  `aggregation_factory.go`).
- Labels: with `FromAlert` or `X-Grafana-From-Expr`, the terms keys stay on
  each series as labels named by field and the plugin's `metric`, `field`
  and `metricId` tags are removed; with neither, labels are dropped and
  the series is named instead (`data_query.go` `keepLabelsInResponse`,
  `field_namer.go` `nameFields`). These two headers are the plugin's only
  uses of either (grep of `pkg/`, commit `a9b73ccd`), so
  `X-Grafana-From-Expr` gives the alert path's labels.
- `queryType` `esql` is ES|QL (`/_query`, one request a query), `dsl` is
  the editor's Code mode, a raw query (`models.go` `IsEsqlQuery`,
  `IsDSLQuery`); anything else with metrics is the query string as written
  (`AddQueryStringFilter`).
- `_msearch` is sent with `ignore_unavailable: true` (`client/client.go`):
  an index that no longer exists answers no documents, not an error.
- Grafana 12.1 and earlier bundle an older Elasticsearch data source. The
  one in v12.2.0 also searches each query over its own range and interval
  and keeps labels the same way (read at that tag); from 13.0 the data
  source is a plugin of its own, "preinstalled", and Grafana "installs the
  latest version on each server restart" unless pinned
  (`preinstall_sync = elasticsearch@<version>`) or frozen
  (`preinstall_auto_update = false`); in Grafana Cloud "plugins are
  automatically updated" (Elasticsearch data source docs, Plugin updates).

**OpenSearch 2.34.9** (`pkg/opensearch`, `pkg/tsdb`):

- **The first query's range is every query's**:
  `lucene_handler.go` takes from, to and the interval from
  `reqQueries[0].TimeRange`. Several evaluations in one request would all
  be answered for the first one's window. So OpenSearch is asked one
  evaluation a request, always.
- An auto interval depends on the range: the span over 1,500, rounded, and
  never under the minimum from `intervalMs` and the data source's own time
  interval (`tsdb/interval.go` `CalculateInterval`, `resolveInterval`,
  `defaultRes`; `client/client.go` `GetMinInterval`), with a terms bucket
  budget that may ask the index's settings for its shard count.
- `extended_bounds`, `min_doc_count` 0, `gte`/`lte` range filters, and
  `ignore_unavailable: true` as above.
- Labels are always kept: there is no `FromAlert` branch.

**Elasticsearch's own semantics** that bear on this (Elastic docs, read
through their published pages): a date histogram's `min_doc_count` is 1
unless set (the plugin sets 0) and `extended_bounds` adds empty buckets to
the range; a terms aggregation's counts and choice of top terms are
approximate across shards (`shard_size`, `doc_count_error_upper_bound`);
`search.max_buckets` (65,536 by default) fails a search that would return
more buckets; `_msearch` runs at most `max_concurrent_searches` at once,
by default from the number of data nodes and the search thread pool.

## Can one long answer be cut into evaluations?

The cheapest replay would ask a day once and cut each evaluation's window
out of it, as the replay does for Loki (`logReduce`). For these queries
that is **never exactly what Grafana got**, for one reason that always
holds and several that sometimes do:

1. **The last bucket is a sliver.** Grafana's window ends at `t`, inclusive
   (`lte`), and `extended_bounds.max` is `t`, so the last bucket of its
   answer is `[floor(t), floor(t) + interval) ∩ [t − from, t]`. On Grafana's
   tick grid with 1s buckets, `t` is on a bucket's start, and that bucket
   holds only the documents stamped at `t`'s very millisecond. In a long
   answer, the bucket at `t` holds a whole second. A `last` reducer reads
   exactly that bucket; a `sum` of counts reads the window plus `t`'s
   millisecond; a `mean` divides by 301 points for a 5-minute window, the
   sliver among them. No slicing of a long answer gives the sliver back.
2. **The first bucket is partial** unless `t − from` is on the bucket grid
   (it is, for whole-second windows on the tick grid and fixed intervals
   that divide them; not for `1m` buckets and an `offset`, a `time_zone`
   off whole hours, or calendar intervals).
3. **The buckets themselves move** where the interval depends on the
   range: OpenSearch's auto interval always (a day's answer has 1-minute
   buckets where an evaluation's 5-minute window has 1-second ones);
   Elasticsearch's under terms or filters when its bucket budget widens it.
4. **The series differ.** Terms pick the top N per window, by count or by a
   metric: over a day the top N are others. A term with no document in a
   window isn't in Grafana's answer; in a long answer it is, with zeros
   there (`min_doc_count` 0 fills the date histogram under it). A terms
   `min_doc_count` is per window.
5. **Pipeline aggregations** (`cumulative_sum`, `derivative`,
   `moving_avg`, `moving_fn`, `serial_diff`, `bucket_script`,
   `models.go` `pipelineAggType`) depend on where the range starts.

The same inclusive end is documented for the SQL data sources'
`$__timeFilter` (`BETWEEN`) and InfluxDB's SQL `$__timeFilter`
(`>= … AND … <=`), so it isn't a quirk of one plugin (**docs only**).

So step 1 asks each evaluation's own window, which is exact by
construction: the plugin builds the same search for the same range. Cutting
a long answer is at most a later option, labelled approximate
([Questions](#questions)).

## Alternatives weighed

- **A. `/api/ds/query` for the data source queries, Lapilli's own
  expressions (the brief's direction). Taken, with changes:** each
  evaluation asked on its own window (not one long range), batched where
  plugin and Grafana allow, `X-Grafana-From-Expr` for the labels, the alert
  path's defaults filled in. It needs only the Viewer token, reuses the
  replay's expressions, states, `for` and history checks, and sends the
  plugin the same `DataQuery` an alert does, but for the headers.
- **B. `POST /api/v1/eval` for each evaluation.** Grafana's alert testing
  route (`ngalert/api/api_testing.go` `RouteEvalQueries`) runs the real
  evaluator, with `FromAlert` and Grafana's own expressions, at a `now`
  given in the body, for `alert.rules:read` and query on the rule's data
  sources. It is the most faithful, and one request an evaluation with no
  batching, and it answers every node's frames. **Taken as the check, not
  the path:** recorded answers of it are what step 1's unit tests hold the
  conversion to, and sampling it from `--check-replay` is a question
  below.
- **C. The whole rule, its expressions too, sent N times through
  `/api/ds/query`.** It would need refIds rewritten through expressions,
  would send the rule's Prometheus queries through Grafana as well, and
  leaves state (`for`, missing series) to Lapilli anyway. Rejected.
- **D. `POST /api/v1/rule/backtest`.** Behind the experimental
  `alertingBacktesting` flag, off by default, and it needs the right to
  create or update rules. Rejected.
- **E. Ask Elasticsearch directly.** A second credential, and the plugin's
  search building (intervals, clamps, defaults that change between plugin
  versions) written again in Lapilli, where it would drift from what
  Grafana sends. Rejected.
- **F. One long range, cut** (above). Not exact. Later, as an option, if
  ever.

## How it maps onto Lapilli

### Which rules

With the option on (below), a Grafana rule is replayed through this path
when:

- every query its condition reads that isn't an expression is on a data
  source of type `elasticsearch` or `grafana-opensearch-datasource`
  (`rules.Replaying.Kinds`, from `source.GrafanaDataSources`); one that
  mixes them with PromQL or LogQL is listed in step 1;
- each such query is a metric query: no `queryType` of `esql` or `dsl`,
  no `logs`, `raw_data` or `raw_document` metric, one visible metric (two
  metrics under the same terms give series whose labels are alike once the
  plugin drops `metric`; what Grafana's alerting makes of that is unknown
  here, so it is listed);
- each is read only by a reduce expression or a classic condition, as the
  Elasticsearch alerting docs set it up (a threshold or math straight on a
  series is refused today, `Graph.seriesCondition`, and stays so).

The query string, the index, the date histogram's settings and any
pipeline aggregation are sent as written and left to the plugin: they are
replayed because the plugin builds the same search. A template variable
(`$service`) isn't interpolated by Grafana's alerting (Elasticsearch
alerting docs) and is sent as stored too.

### In `internal/rules`

- `grafanaGraph` (`rules.go`) refuses every kind but PromQL and LogQL
  today ("its condition reads a %s data source: only PromQL and LogQL are
  replayed"). With `Replaying.Searches` set, it reads `elasticsearch` and
  `grafana-opensearch-datasource` queries into a new field,
  `Graph.Searched map[string]Search` by refId, beside `Queries` (PromQL)
  and the Loki fields. A `Search` holds the data source uid and type, the
  stored model (a copy, never changed), `queryType`, and the window from
  `relativeTimeRange`. A function beside `lokiQuery` (`loki.go`), say
  `searchQuery`, refuses the kinds above with a reason that names them.
- A reduce or classic condition over a searched query is an `Ask` with a
  new `Searched bool`, beside `Logs`: Grafana's reducer and mode, worked out
  by the replay in Go, over the evaluation's own answer, not a window cut
  from a range.
- `Rule.FromHistory` gains nothing: a rule that can't be replayed this way
  keeps its `Unsupported` reason, and is judged from history as now. A rule
  left out at replay time (a cap, a failure, an answer past a bound) gets a
  reason under a new prefix, `rules.SearchLeftOut` ("replayed through
  Grafana's query API, left out: "), which is not `Unanswered`, so
  `judgeFromHistory` (`cmd/lapilli/judged.go`), which runs after
  `replay.Run`, judges it from history in the same run.

### In `internal/source`

A client of `/api/ds/query`, `GrafanaSearch`, made beside `GrafanaLoki` with
the same transport, limiter (`prom.CountedAs("grafana")`, so `--max-rate`
and `--parallel` count it with Grafana's other requests) and token file:

- **The body** is built in one function from a `rules.Search` and the
  evaluations' windows, and nothing else: the stored model, copied, with
  `refId`, `datasource {uid, type}`, `intervalMs` and `maxDataPoints` (set
  as `GetModel` sets them), `queryType`, and the window. Top-level `from`
  and `to` are the windows' span, as strings of epoch milliseconds.
- **Batching**, Elasticsearch on Grafana 12.2 and later only: several
  evaluations of one query in one request, each a copy with its own refId
  (`A~0`, `A~1`, …) and its own `timeRange {from, to}`, sent with
  `X-Query-V2: true`. Grafana then hands each query its own range
  (`pkg/api/ds_query.go` `QueryMetricsV2`, `handleTimeInQuery`;
  `QueryDataNew`, which strips `timeRange` from the JSON), and the plugin
  searches them in one `_msearch`. This header isn't documented; it is in
  v12.2.0, v12.3.0 and v13.3.3 and not in v11.6.0, v12.0.0 or v12.1.0
  (**source only**). The version is `buildInfo.version`. OpenSearch, and
  any Grafana before 12.2, get one evaluation a request.
- **Each answer is checked against its own window**: a bucket time outside
  `[t − from, t − to]` means the per-query range wasn't honoured, and the
  batch is asked again one evaluation a request, the data source unbatched
  for the rest of the run, with a line on stderr.
- **A failed batch** (HTTP 400, or an error on any refId, since
  Elasticsearch gives an `_msearch` error to the first) is split in halves
  and asked again, down to one evaluation; 429 and 5xx wait and are asked
  again as Lapilli's Prometheus client does (Retry-After, up to five
  minutes in all). An evaluation that still fails leaves the rule out
  (`SearchLeftOut`), never makes it Error: an error now isn't evidence of
  an error then, and Grafana's history already holds the errors it had.
- **Frames.** The answer is `results[refId].frames`, Grafana's data frame
  JSON. A port of the converter's cases that apply: no frames, or a frame
  with no fields or rows, is NoData; a frame of a time field and one
  nullable number field, the labels on the number field, is a series; a
  numeric table is a number set with its string columns as labels. Any
  other shape leaves the rule out, naming the shape. How NaN and infinities
  are written in frame JSON is in grafana-plugin-sdk-go's frame encoding,
  not read for this note: the recorded answers of step 1 settle it.
- **The plugin version** read from the frontend settings is printed with
  the report, beside the rules it replayed.

### In `internal/replay`

- `RunEach` makes one asker per Grafana data source as it does for Loki
  (`sh.srcOf("grafana\x00"+uid, …)`), and `PlanEach` counts a searched
  rule's requests in `Planned.By` under its Grafana, as a Loki asked
  through Grafana is counted (`grafana/…`): the evaluations over the batch
  size.
- A searched rule is evaluated where `evaluate` takes its queries' values
  (`historyOf`): for each evaluation, the asker's answer is reduced by each
  `Ask` that reads it (`reduceMode`, `classicAt` for a classic condition),
  in Go, and the raw points are dropped. The math, thresholds, classic
  conditions, `noDataState`, `execErrState`, missing series and `for` are
  the replay's own, unchanged.
- **Asked once a run.** Near misses and room ask the history again
  (`replay.Run` and `replay.Values` in `source/nearmiss.go` and
  `source/room.go`). For a searched rule, the reduced numbers are kept for
  the run, by data source and the body's hash less its refId: a copy of the
  rule with another number or `for` reads them back instead of searching
  again. A copy whose query or reducer changed searches again, within the
  caps.
- **No data, or no history.** With `min_doc_count` 0, `extended_bounds`
  and `ignore_unavailable`, a window with no documents, and an index
  deleted by retention, both answer zeros (counts) or nulls (metrics), not
  NoData, unless terms leave no bucket at all. The replay can't tell a
  quiet index from a deleted one by the answer. As the day-before probe
  does for Prometheus ([states.md](states.md), section 1), a searched
  query is taken to have history from the first evaluation whose answer
  held a document (a count above 0, or a metric that isn't null), in the
  period or in the day before it; a rule that fires on an empty window
  ("count below 1") before then is marked "no data or no history" as
  such rules are now. This is approximate, and says so.

### In `cmd/lapilli`

`replaying()` in `verdict.go` sets `Replaying.Searches` from the options;
`newGrafanaLoki` gains a neighbour `newGrafanaSearch`. The report's
existing "replayed in part" mark ([states.md](states.md), section 4) is put
on every searched rule, with why: what the index holds now, not what it
held when Grafana asked (below). `--check-replay` needs no change: a
searched rule's replayed firings are set beside Grafana's alert state
history as any Grafana rule's are.

## The options

- **`--grafana-searches N`**: replay Grafana's rules on Elasticsearch and
  OpenSearch data sources through Grafana's query API, asking them at most
  N evaluations in all in a run (each a search of the data source). 0, the
  default, is off: those rules are judged from Grafana's alert state
  history, as before. The rules are taken in order of fewest evaluations,
  then by name, so a cap leaves out the costliest.
- **`--grafana-searches-per-rule N`** (default 11,520, eight days of a rule
  evaluated every minute: the default week and a day of look-back): a rule that would need more is left out whole,
  never replayed for part of the period.

A rule left out by either is judged from history, and the report says
which and why, as a reason: "not replayed: would search Elasticsearch
40,320 times over the period, past --grafana-searches-per-rule 11,520;
judged from Grafana's alert state history", or "…the run's
--grafana-searches 20,000 was spent". Nothing else changes for a run
without them. They are flags of `verdict`, and of `serve` and `preflight`
([As built: `lapilli serve`](#as-built-lapilli-serve)).

## Cost and bounds

For one rule evaluated every minute over a 5-minute window, 1-second
buckets (Grafana's alert default), one series:

| | Elasticsearch, Grafana 12.2+ | OpenSearch, or Grafana before 12.2 |
|---|---|---|
| searches of the data source a day | 1,440 | 1,440 |
| requests to Grafana a day | 24 (60 evaluations a request) | 1,440 |
| points answered a day | 433,440 (301 an evaluation) | 433,440 |
| points held at once | one batch, at most 100,000 (about 6.4 MB at the 64 bytes a sample `--max-samples` counts) | 301 |
| kept after reducing | 1,440 numbers (about 23 KB) | the same |

With terms of 10 series, 3,010 points an evaluation: 33 evaluations a
request, 44 requests a day, 230 KB kept. A batch is sized from the model
before the first answer (the window over the date histogram's interval,
plus one, times the terms sizes) and from the real points after it: at
most 100,000 points and 60 evaluations. Points, series, labels and kept
numbers all count against `--max-samples`, as a Prometheus rule's do.

The plain statement: **replaying a period costs the data source what the
rule's own evaluations cost it over that period, once**. A week of a
1-minute rule is some 10,100 searches, more with a long `for`, within the
per-rule default of 11,520; a run's cap is the user's.

Against documented limits:

- Grafana documents no rate limit for `/api/ds/query`, neither for OSS nor
  in Grafana Cloud's usage limits (searched: the limits documented are
  ingestion and query limits of its databases, and 429 for provisioning).
  Unknown; a Grafana Cloud stack would say with 429, which Lapilli already
  waits on. `--max-rate` spaces Lapilli's requests to a Grafana for all
  its data sources together, `--parallel` bounds how many at once.
- Elasticsearch: `search.max_buckets` (65,536 by default) fails one
  search; the plugin's own clamp keeps an auto interval under terms below
  it, and a query past it fails Grafana's own evaluations the same way.
  `_msearch` runs at most `max_concurrent_searches` of a batch at once and
  queues the rest. A rejected search answers 429 and is asked again.
- The cluster's search thread pool and queue sizes weren't read; unknown.

### Bounds on answers

Each answer is read through a limited reader and decoded as it streams:
64 MiB an answer, 10,000 frames, 64 fields a frame, rows no more than the
window over the interval plus two (and 100,000), 64 labels a series and
4 KiB a label, the labels of a run counted against the bound the
Prometheus client keeps (`prom.maxAnswerLabels`). A time outside the
evaluation's window distrusts the batch (above). Past any bound, the rule
is left out (`SearchLeftOut`, as `TooWide` says it for labels), and judged
from history.

## Attacker's look

- **A POST that stays read-only.** `/api/ds/query` is a POST, but what
  Lapilli sends is searches: Lucene metric queries of Elasticsearch and
  OpenSearch data sources, which read. Never a query of `__expr__` (the
  expressions run in Lapilli), never ES|QL or raw DSL in step 1, never a
  SQL data source: a rule's SQL could write, and a replay would repeat it
  thousands of times ([What stays out](#what-stays-out)).
- **Only the rule's query.** A Viewer token "can issue any possible query
  to a data source" (Data source management). So the body is built in one
  function from the rule's stored model, and only the keys the alert path
  sets are set (refId, data source, interval, point limit, query type,
  range); nothing from flags, answers, other rules or the network goes in.
  A test holds, for every rule in the test data, that the body less those
  keys equals the stored model. The data source uid is the rule's own;
  the type is the one Grafana said.
- **Volume.** The rule's query is already run by Grafana every interval;
  what Lapilli adds is a period of them at once. Off by default, two caps,
  `--max-rate` and `--parallel`, and the costliest rules left out first.
  Someone who can edit rules can write an expensive query; with this on,
  its cost is multiplied by the evaluations replayed, as the caps say.
- **What comes back** is untrusted: bounded above, labels checked as
  Loki's are, frames of an unknown shape refused, not guessed at.
  Documents in the index (log lines written by anyone) shape the terms
  keys that become labels, and the values, as they shape what fired.
- **The way out.** https only (loopback for tests), no redirects, the
  token read from its file for each request, never in argv, logs or
  errors; Grafana's error text is cleaned (`verdict.Clean`) and can only
  echo the rule's own query.
- **`lapilli preflight`'s allowlist** (`internal/preflight/allow.go`)
  gets an entry for each request preflight sends: `POST {grafana}/api/ds/query`,
  the headers above and no others, and a body equal byte for byte to the
  one built for that ask (`allow.body`), as the Loki proxy's entries hold
  the exact query (`queries.go` `allowQuery`). Preflight sends one
  evaluation a request, under the guard's 1 MiB body read
  (`egress.maxBody`). `verdict` and `serve` set no guard, as now
  (`internal/egress`); there, the one body builder is the bound.

### `lapilli preflight`

- `rules.replayable` says which Elasticsearch and OpenSearch rules would be
  replayed with `--grafana-searches`, which wouldn't and why, and how many
  evaluations each needs over the period (so the caps can be chosen).
- `history.grafana`, for each such data source: its type (as now), and
  `datasources:query` on it from `/api/access-control/user/permissions`
  (`datasources:uid:UID` or a wildcard scope); one the token can't query
  is a problem, and its rules won't be replayed.
- `queries.grafana`, with `--queries`: each such rule's query once,
  over its window ending now, through `/api/ds/query`, the failures by
  reason as Loki's are. One search a rule.

## What stays out

- **SQL data sources** (MySQL, PostgreSQL, Microsoft SQL Server and the
  rest): a query may read rows of current state, which a past range doesn't
  bring back, and may write. ROADMAP.md's reason stands for them.
- **Other time-series data sources** (InfluxDB, Graphite and others): the
  same path would carry them, but each needs its range and interval
  semantics read and a test against a real server first. Listed, as today.
- **A cloud's data sources** (CloudWatch, Azure Monitor, Google Cloud
  Monitoring): only together, never one alone, and only with a check
  against real accounts (ROADMAP.md "Not planned"). Listed.
- **ES|QL, raw DSL (Code mode), logs, raw data, raw documents, two visible
  metrics in one query**, and rules that mix Elasticsearch or OpenSearch
  with PromQL or LogQL. Listed, with the reason.
- **Cutting one long answer** into evaluations: approximate (above).
- **The backtest action**: step 2 (`lapilli verdict --compare` and `lapilli
  serve` are built).
- **Anything written**: this reads. Lapilli still writes only alert rules
  and the expectations file, after a person's approval.

## Tests

What the replay is checked against before it is trusted, in order:

1. **Grafana's own evaluator, recorded.** A real Grafana 13.3 with a real
   Elasticsearch and OpenSearch, asked through `/api/v1/eval` at fixed
   `now`s, kept in `internal/rules/testdata` as
   `grafana-13.3.x-elasticsearch-eval.json`, beside `/api/ds/query`
   answers for the same windows, as `TestGrafanaLokiEval` holds Loki's
   (`loki_test.go`). The unit test holds that Lapilli's conversion and
   reduce of the `/api/ds/query` answers give `/api/v1/eval`'s numbers and
   labels, which went through `FromAlert`: if the header difference changed
   anything, this fails. Cases: `count` with `last` (the sliver), `sum` of
   counts, `avg` over a window with empty buckets (nulls), terms by a
   keyword, `percentiles`, `cardinality`, a window with no documents and
   terms (NoData), the same on OpenSearch.
2. **Grafana's alert state history, live.** `test/e2e/elasticsearch.sh`,
   modelled on `test/e2e/loki.sh`: Docker images pinned by digest, a single
   Elasticsearch node with security off and a single OpenSearch node with
   its security plugin off (the exact settings for each image to be read
   from its documentation when built), and Grafana 13.3 with the plugins
   pinned through `GF_PLUGINS_PREINSTALL_SYNC` (`elasticsearch@12.9.7`,
   `grafana-opensearch-datasource@2.34.9`; the variable follows Grafana's
   `GF_<SECTION>_<KEY>` naming of `[plugins] preinstall_sync`, and needs
   the plugin catalog reachable from CI). Data sources and rules are
   provisioned from files, state history kept as `loki.sh` keeps it, a
   Viewer token made as there. A feeder writes documents every second
   with a known pattern (two services, a latency field, a burst, a gap).
   Rules every 10 seconds over 5-minute windows, one for each case above.
   After some ten minutes of evaluations, `lapilli verdict --check-replay
   --json --grafana-searches 5000` must set every firing beside one Grafana
   had, starting and ending at the same evaluation, and `lapilli preflight
   --queries` must pass. A CI job like `e2e-loki`, not a required check
   (it pulls images), 35 minutes at most.
3. **A user's own Grafana.** `--check-replay` against its history says how
   far late or deleted documents moved the replay there. The docs will say
   to run it first.

Unit tests beside them: the body builder (the model unchanged but for the
keys set; `intervalMs` and `maxDataPoints` filled only where missing or 0;
`queryType` moved in), the refusals, the batch split on a failed refId, the
window check that unbatches, frames past each bound, the caps and their
reasons, the cache read back by a near miss, and `SearchLeftOut` judged
from history. No test bounds wall-clock time; goldens are made with
`TZ=UTC` and pass in `Asia/Seoul`.

## Steps

**Step 1** (this Run; a few thousand lines with tests):

1. `internal/rules`: `Search`, `Graph.Searched`, `Ask.Searched`,
   `searchQuery` and its refusals, `SearchLeftOut`, read only with
   `Replaying.Searches`.
2. `internal/source`: `GrafanaSearch`, the body builder, batching with
   `X-Query-V2` on Elasticsearch and Grafana 12.2+, the window check,
   splitting, the frames reader and its bounds, the plugin version.
3. `internal/replay`: the asker, the per-evaluation reduce, the run's
   cache, the caps in `PlanEach`, no data or no history.
4. `cmd/lapilli`: `--grafana-searches`, `--grafana-searches-per-rule`, the
   "replayed in part" mark, the reasons; `internal/preflight`: the three
   items and the allow entries.
5. Tests as above: the recorded evaluator answers, `elasticsearch.sh` and
   its CI job.
6. docs: [limits.md](../limits.md)'s first bullet, commands.md, a
   CHANGELOG entry under [Unreleased]. No schema.

Exact: the windows, the buckets (the plugin's own), reduce, math, states
and `for`, for the index as it is now. Approximate, and said so: the index
as it was (the "replayed in part" mark), and no data before a query's first
document. Not replayed, and listed: everything in
[What stays out](#what-stays-out).

**Step 2**: `--compare` (built) and the backtest action reading the run's
cache for a changed number or `for`, `serve` (built, with the pull request
port and an incident's backtest), rules that mix these data sources with
PromQL or LogQL, and the sampled `/api/v1/eval` check below if taken.

`lapilli serve` keeps judging these rules by Grafana's own history, which is
what really fired, and will search only when a change is backtested:
replaying each hour would cost the cluster more than twice what Grafana's own
evaluations do (an hourly run replays 2h15m: the hour, `--settle` 1h and 15m
of look-back; 3,240 searches a day against 1,440 for a rule every minute).

**Step 3**: InfluxDB and Graphite through the same path, each with its
semantics read and a test against a real server.

## As built (step 1)

Where the build differs from the above, or says more:

- The recorded evaluator answers of [Tests](#tests) (1) aren't taken: the
  unit tests hold the reader to frames shaped as the source cited above
  writes them, and `test/e2e/elasticsearch.sh` sets the replay beside what
  a real Grafana fired. Recording them is still to do.
- An answer is read whole, 64 MiB at most, then parsed, not as a stream.
- Searches are made by the run's own asker, carried with the run, not
  through the shared asker of the histories; the Grafana's pace and
  `--parallel` hold them as they do its other requests.
- A `timeRange` a stored model holds is not sent: the window is the
  request's alone.
- `lapilli preflight` says all this with `--grafana-searches` alone, so
  nothing it says changes without the flag. With it, preflight reads the type
  of every data source the rules name, not twenty.
- Grafana picks a request's data source by its uid and reads no type from the
  query. So a query is searched only on a uid Grafana's data source API
  stated as Elasticsearch or OpenSearch, and that its frontend settings list
  as that plugin in the same run; never `__expr__`, `-100`, `__ml__` or
  `grafana`.
- The refusals read the queryType the body carries; an alert query and a
  model that disagree, a queryType that isn't text, a key read in another
  case, and a model past 64 KiB are refused. A request's body is held to
  about 1 MiB.
- The batch check: a batch's middle evaluation is asked alone and compared,
  batch after batch until some other evaluation of the batch answered
  otherwise, and a batched answer whose newest bucket ends more than a bucket
  before its window does is refused too. Data alike in every window of every
  batch can't tell a Grafana that ignores a query's own range.
- A batch is never larger than the model's estimate, and one answered with
  more values than its query or `--max-samples` allows is split in halves,
  counted before it is read.
- The check, the halves of a failed batch and the day-before probe are taken
  from `--grafana-searches`; the probe also from what
  `--grafana-searches-per-rule` leaves the rule.

### As built: `--compare`

- With `--compare` and `--grafana-searches`, `--grafana` is read for its data
  sources' types and scrape intervals, asked once for both sets of files,
  and searched. No rule, state history or notification policy is read of it.
- Both sides are replayed at once. An evaluation (query, window, reducers)
  is taken from `--grafana-searches` once however many rules ask it, and one
  that another is asking is waited for. Each rule's own total still counts
  toward `--grafana-searches-per-rule`.
- A rule replayed by searching on one side and not on the other is left out
  of both.

### As built: `lapilli serve`

- The runs, the copying in, the rules list, the reports and the ledger are as
  without the flag: the rules stay judged from Grafana's history. Neither a
  run, the digest, the review of a version's changes nor anything Lapilli
  proposes of its own accord searches.
- A backtest a person or their agent asks for does: a sweep, a proposal of a
  threshold or a `for`, and the backtest made again when it is approved or a
  person asks for it again. One that is stale by itself isn't backtested
  again by itself when it searched.
- A rule's page reads what Grafana says of its data sources (kept for a
  minute) to offer its thresholds; it searches nothing.
- `--grafana-searches` is the most searches of one backtest, and each has its
  own cache. The period is the longest whole number of days, ending where the
  backtest would end, that both sides fit within both caps, counted before
  anything is asked; a sweep fits its longest `for` and longest
  `keep_firing_for`, and takes their evaluations from the cap first. No
  room is looked at for such a rule.
- A backtest that leaves the rule out, for any reason, refuses the proposal.
- The period ends where the copies of Grafana's history of the rule end,
  when that is up to a day before where it would end: copies reach where the
  runs got.
- Beside it, the firings of the replay of the rule as it is and those of
  Grafana's history on at any time in the same period are said, only when the
  history was copied in over all of it: not when the last copy is more than a
  day old.
- An approved change is refused when no day fits, the backtest leaves the
  rule out, Grafana refuses to say what a data source is, or a rule that was
  searched can't be searched any more. When Grafana couldn't be read, it
  waits for the next round, and the proposal says so, once; why is in the log
  alone.
- A new `for` is written through Grafana's API as any Grafana rule's is; a
  threshold is, as for any Grafana rule, a person's to change.
- Not built: saying that the data source plugin's version changed since the
  last backtest (question 6).

### As built: the pull request port and an incident's backtest

- The port replays rules anyone who opens a pull request wrote, with serve's
  token, so it must not become a way to read an index. A rule is searched
  only when every search it asks is one a rule in effect asks: the request
  body as it would be sent (data source uid and type, refId, the whole model,
  the defaults put in), and how long before an evaluation the window starts
  and ends. It is held for both sides, `before` being the caller's too. The
  data source's type is Grafana's word. A data source no rule in effect reads
  is refused as without the flag, and Grafana is not asked of it.
- Not part of that match: where the window lies over the period, which the
  rule's group interval and `--late` set.
- One request is one `--grafana-searches`, asked in the lane: at the lane's
  share of the searches' pace, within its cap and time, counted as its other
  requests. The period isn't shortened: a rule past a cap is left out on both
  sides, with the flag and the most whole days that would fit.
- A failed search is said in Lapilli's words alone, and a searched rule's
  data source by its kind, without its plugin's version. No room or sweep is
  worked out for it.
- An incident's backtest searches the rules in effect that fit both caps,
  counted before anything is asked, under a time of its own (half of the
  backtest's, or `--grafana-searches-time`, 60s at most, for the server's
  2 minute write timeout), so that it takes none from the rest. They are taken
  and started in this order, the rules' own within each: a firing in
  Grafana's history agrees with the incident; own labels agree with it; say
  nothing (a templated value says nothing); contradict it. A rule left out
  is not replayed, as without the flag, as is a rule that shares its name with
  another; one that failed, or that the time ran out for, says so instead of
  what its condition reads: a firing and a report tell rules apart by name alone. A rule
  judged from Grafana's history has no firings in an incident's backtest (it
  is listed as not replayed), so a searched one's are the replay's alone.
- What a request costs before anything is limited is bounded by the caps:
  each count (replay.SearchCounter) stops once past one, a rule is counted
  once, and the days that would fit are found by halving.
- Near misses read back the numbers
  kept, and ask within `--grafana-searches`; when looking fails with the
  searched rules, the others are looked at without them.

## Questions

Decided on 2026-12-14, each as proposed.

1. **Opt-in, or on by default?** Opt-in (`--grafana-searches`, 0 by
   default). It changes how these rules are judged, and it puts a period of
   searches on the user's cluster. To be looked at again once users'
   `--check-replay` runs show how close the replay is.
2. **The options' names and units.** `--grafana-searches` for the run and
   `--grafana-searches-per-rule` (10,080, raised to 11,520 when built) for a rule, counted in
   evaluations, since that is what loads the data source; requests to Grafana
   are what `--max-rate` paces.
3. **A rule that fails partway: replayed in part, or judged from history
   whole?** Whole, from history. A rule replayed for some days and judged from
   history for others would mix two kinds of firing in one row.
4. **Mark every searched rule "replayed in part"?** Yes, always, with "the
   index as it is now". Late documents (a shipper's lag, the refresh
   interval) were missing when Grafana asked and are there now; deleted ones
   (retention, deletes, a reindex) were there and aren't. `--late` can't
   model it, since the query isn't changed.
5. **Errors at replay time: the rule's `execErrState`, or left out?** Left
   out, judged from history. An error now isn't one then.
6. **Plugin versions.** The replay asks today's plugin, which Grafana updates
   on restart and Grafana Cloud updates itself; a default (the terms order,
   the auto interval's clamp) can change between versions. Step 1 prints the
   version asked; `serve`, in step 2, notes when it changed since the last
   round.
7. **Check against `/api/v1/eval` at run time?** Yes, in step 2:
   `--check-replay` asks it for a sample of evaluations (say 20 a rule) and
   compares the condition's numbers, which costs that many more searches and
   needs `alert.rules:read`, which Viewer has. Not built now, nor is `serve`.
8. **Cut long answers when the caps bite?** Not built. Only ever as an option,
   off by default, whose rules are marked approximate, never mixed into an
   exact count.
9. **SQL, ever?** No. SQL isn't replayed: a query that writes, or reads rows
   of now, can't be replayed honestly, and Lapilli can't tell one that
   doesn't from the SQL alone.
10. **ROADMAP and limits.** Updated in step 1: ROADMAP.md's "SQL and the
    other data sources stay out" names what still does, and limits.md's first
    bullet says what is replayed.

## Sources

Read for this note on 2026-12-14.

Grafana, v13.3.3 unless said:

- [`pkg/services/ngalert/eval/eval.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/ngalert/eval/eval.go): `getExprRequest`, `buildDatasourceHeaders`, `IsNoData`
- [`pkg/services/ngalert/models/alert_query.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/ngalert/models/alert_query.go): `GetModel`, `defaultMaxDataPoints`, `defaultIntervalMS`
- [`pkg/expr/nodes.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/expr/nodes.go): `buildDSNode`, `executeDSNodesGrouped`, `DSNode.Execute`
- [`pkg/expr/converter.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/expr/converter.go): `Convert`, `isNumberTable`, `extractNumberSet`
- [`pkg/expr/mathexp/reduce.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/expr/mathexp/reduce.go): reducers, `DropNonNumber`, `ReplaceNonNumberWithValue`
- [`pkg/api/ds_query.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/api/ds_query.go): `QueryMetricsV2`, `X-Query-V2`; and at [v12.2.0](https://github.com/grafana/grafana/blob/v12.2.0/pkg/api/ds_query.go), [v12.1.0](https://github.com/grafana/grafana/blob/v12.1.0/pkg/api/ds_query.go)
- [`pkg/services/query/query.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/query/query.go): `parseMetricRequest`, `handleQuerySingleDatasource`
- [`pkg/services/pluginsintegration/clientmiddleware/tracing_header_middleware.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/pluginsintegration/clientmiddleware/tracing_header_middleware.go)
- [`pkg/services/ngalert/api/api_testing.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/ngalert/api/api_testing.go): `RouteEvalQueries`, `BacktestAlertRule`
- [`pkg/services/ngalert/schedule/ticker/ticker.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/ngalert/schedule/ticker/ticker.go), [`schedule/jitter.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/services/ngalert/schedule/jitter.go)
- [`pkg/plugins/models.go`](https://github.com/grafana/grafana/blob/v13.3.3/pkg/plugins/models.go): `PluginMetaDTO`
- Elasticsearch in-tree at [v12.2.0 `pkg/tsdb/elasticsearch`](https://github.com/grafana/grafana/tree/v12.2.0/pkg/tsdb/elasticsearch)
- Docs: [Elasticsearch alerting](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/datasources/elasticsearch/alerting/index.md) ([published](https://grafana.com/docs/grafana/latest/datasources/elasticsearch/alerting/)); [Elasticsearch data source, Plugin updates](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/datasources/elasticsearch/_index.md); [Elasticsearch query editor](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/datasources/elasticsearch/query-editor/index.md); [Data source management](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/administration/data-source-management/_index.md); [RBAC fixed and basic roles](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/administration/roles-and-permissions/access-control/rbac-fixed-basic-role-definitions/index.md); [HTTP API, data source query](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/developer-resources/api-reference/http-api/api-legacy/data_source.md); [MySQL macros](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/datasources/mysql/query-editor/_index.md); [InfluxDB macros](https://github.com/grafana/grafana/blob/v13.3.3/docs/sources/datasources/influxdb/query-editor/index.md)
- Grafana Cloud: [usage limits](https://grafana.com/docs/grafana-cloud/cost-management-and-billing/understand-your-invoice/usage-limits/), [provisioning rate limits](https://grafana.com/docs/grafana/latest/alerting/guides/provisioning-rate-limits/) (searched, not a limit on `/api/ds/query`)

Elasticsearch data source plugin, 12.9.7, commit `a9b73ccd`:
[`pkg/elasticsearch`](https://github.com/grafana/grafana-elasticsearch-datasource/tree/a9b73ccd4cb217b93748b0f77ed902aeec5315bc/pkg/elasticsearch):
`data_query.go`, `data_query_processor.go`, `aggregation_factory.go`,
`auto_interval.go`, `field_namer.go`, `models.go`, `parse_query.go`,
`client/client.go`, `client/macros.go`, `client/query_builder.go`.

OpenSearch data source plugin, 2.34.9, commit `9f429284`:
[`pkg/opensearch/lucene_handler.go`](https://github.com/grafana/opensearch-datasource/blob/9f4292843079736d3c98b4190d056e36b6fa0d77/pkg/opensearch/lucene_handler.go),
[`pkg/tsdb/interval.go`](https://github.com/grafana/opensearch-datasource/blob/9f4292843079736d3c98b4190d056e36b6fa0d77/pkg/tsdb/interval.go),
[`pkg/opensearch/client/client.go`](https://github.com/grafana/opensearch-datasource/blob/9f4292843079736d3c98b4190d056e36b6fa0d77/pkg/opensearch/client/client.go).

Elastic and OpenSearch:
[date histogram](https://www.elastic.co/guide/en/elasticsearch/reference/master/search-aggregations-bucket-datehistogram-aggregation.html)
and [OpenSearch's](https://docs.opensearch.org/3.4/aggregations/bucket/date-histogram/);
[terms](https://www.elastic.co/guide/en/elasticsearch/reference/current/search-aggregations-bucket-terms-aggregation.html);
[search settings, `search.max_buckets`](https://www.elastic.co/docs/reference/elasticsearch/configuration-reference/search-settings);
[multi search](https://www.elastic.co/guide/en/elasticsearch/reference/8.19/search-multi-search.html).
