# Incidents nobody wrote down

The incidents a team writes down are the ones it noticed; those it didn't
are the ones no alert caught. `--impact` finds them in a signal of user
impact. A per-service error ratio from what is in front of your services
works well, with `--match service` and labels renamed to `service` where
needed (`label_replace`):

| In front | `--impact` |
|---|---|
| Istio | `sum by (destination_service_name) (rate(istio_requests_total{reporter="destination", response_code=~"5.."}[5m])) / sum by (destination_service_name) (rate(istio_requests_total{reporter="destination"}[5m])) > 0.01` |
| Linkerd | `sum by (deployment) (rate(response_total{direction="inbound", classification="failure"}[5m])) / sum by (deployment) (rate(response_total{direction="inbound"}[5m])) > 0.01` |
| Envoy or Envoy Gateway | `sum by (envoy_cluster_name) (rate(envoy_cluster_upstream_rq_xx{envoy_response_code_class="5"}[5m])) / sum by (envoy_cluster_name) (rate(envoy_cluster_upstream_rq_xx[5m])) > 0.01` |
| ingress-nginx | `sum by (ingress) (rate(nginx_ingress_controller_requests{status=~"5.."}[5m])) / sum by (ingress) (rate(nginx_ingress_controller_requests[5m])) > 0.01` |
| Traefik | `sum by (service) (rate(traefik_service_requests_total{code=~"5.."}[5m])) / sum by (service) (rate(traefik_service_requests_total[5m])) > 0.01` |
| OpenTelemetry HTTP server metrics | `sum by (service_name) (rate(http_server_request_duration_seconds_count{http_response_status_code=~"5.."}[5m])) / sum by (service_name) (rate(http_server_request_duration_seconds_count[5m])) > 0.01` |

Label names depend on how each is scraped (Linkerd's `deployment`, an
OpenTelemetry service's `service_name` or `job`): check them against your
own Prometheus first. Pick the threshold your users would notice, and
`--impact-for` long enough that a blip isn't an incident.

## A signal that reads the alert's metric too

An impact signal is often written with the query of an alert: the 5xx rate
that pages is also the 5xx rate that says users were hurt. The alert then
agrees with the signal because both read one metric, and while that metric
is right so is the verdict. When it is wrong, both could be: a probe that
looked for a page's old title failed for as long as the title was new, its
alert fired, its signal opened a window, and the alert was called right about a
site that answered all along.

`lapilli verdict` says so. After the rules' table, a line says how many
catches were judged only by an impact signal that reads a metric the rule's
condition reads, and which rules had every catch judged so:

```
1 of the 3 catches were judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be. Every catch of this rule was: SiteDown (1, probe_success).
```

`lapilli serve` says it in two places: a rule's page, under its precision
(for the weeks shown, with the metrics and what to do), and the weekly digest,
in the same line; `/api/v1/report` and MCP's `rule` have `white_own_metric`,
a rule's line of `/api/v1/rules` `WhiteOwnMetric`, and a firing of the report
`own_metric`. It reads the
signals as they are set, on the command line or on the Settings page, and the
rules and their recording rules as they were in the weeks.

Nothing else changes: those catches count as any other, in precision and in
which rules are noisy ([the fields](numbers.md#judged-by-a-signal-on-a-metric-the-rule-reads-too)).
Judging a symptom by the same symptom is a sound way to work. The line is a
reminder of what a high precision rests on, not a fault in the rule.

When you want more than that, for a rule that matters:

- look at the windows the signal found, and dismiss a window that wasn't an
  incident, or fix the signal (its expression, its `--impact-for`) so that
  it doesn't find one;
- tie the rule to a signal on another metric where one would see the same
  harm, such as a probe's alert to the load balancer's errors: with
  `--impact-file`, a rule entry names the signals a rule is judged by
  ([signals](design/signals.md)). A catch that another signal's window, an
  incident written down, or a person's word also bears out isn't said.

The line can miss a catch (a metric named by a regular expression, a rule
that isn't PromQL, rules whose versions differ) and say too much: where the
signal or the rule reads several metrics (`errors > 1 or latency > 2`),
another of them may be what fired. It says that they share one, not that the
shared one did.

## Which of them your history has

The same command says which stacks have their calls between services in the
history, for `--depends` ([An alert on a dependency](dependencies.md)).

`lapilli impact suggest` asks your Prometheus which of the stacks above
it has the metrics of, and how many windows each one's `--impact` finds
over the period:

```sh
lapilli impact suggest --prometheus http://prometheus:9090
```

```
Lapilli impact suggest  2026-10-26 00:00 → 2026-11-02 00:00 UTC
2 of the 6 stacks have their metrics in the history: SERIES, the most at once, and WINDOWS,
those its --impact finds, 5m or longer, each an incident nobody wrote down.

STACK          SERIES  WINDOWS
Istio          412     2
ingress-nginx  36      0

Not found: Linkerd, Envoy or Envoy Gateway, Traefik, OpenTelemetry HTTP server metrics.

Istio:
  --impact 'sum by (destination_service_name) (rate(istio_requests_total{reporter="destination", response_code=~"5.."}[5m])) / sum by (destination_service_name) (rate(istio_requests_total{reporter="destination"}[5m])) > 0.01'

ingress-nginx:
  --impact 'sum by (ingress) (rate(nginx_ingress_controller_requests{status=~"5.."}[5m])) / sum by (ingress) (rate(nginx_ingress_controller_requests[5m])) > 0.01'

Who calls whom, for --depends (docs/dependencies.md): 1 of the 3 stacks have their metric in the history.

Istio (istio_requests_total{reporter="source"}, 120 series at most at once):
  --depends 'sum by (caller, callee) (label_join(label_join(rate(istio_requests_total{reporter="source"}[1h]), "caller", "/", "source_workload_namespace", "source_workload"), "callee", "/", "destination_workload_namespace", "destination_workload")) > 0' --depends-labels caller,callee

Not found: Linkerd, An OpenTelemetry or Tempo service graph.

The services on its edges must be named as your firings and incidents name them, by the --match label. Istio's and Linkerd's are
namespace/workload, so that same-named workloads of two namespaces don't merge: give that form to the label (docs/dependencies.md says how),
or the plain form it also lists. Give the label to --depends-match when --match has several.

Label names depend on how each is scraped, and the threshold on what your users notice:
check both before giving one to lapilli verdict (lapilli.dev/docs/impact).
```

- **SERIES** counts the series of the metric each query reads every
  request by (`istio_requests_total{reporter="destination"}`), not only
  the failures, at an hour's step: one request a stack. A stack whose
  metric has none is on the "Not found" line.
- **Who calls whom**, below the stacks, says which of Istio, Linkerd and an
  OpenTelemetry or Tempo service graph have their calls between services in
  the history (one count each of the metric `--depends` reads), with the
  `--depends` and `--depends-labels` to give
  ([An alert on a dependency](dependencies.md)).
- **WINDOWS** are the windows of user impact its `--impact` finds over
  the period, as `lapilli verdict --impact` would, with `--impact-for` 5m:
  its 5xx share above 1% for five minutes or more. Read for the stacks
  found alone, a day a request.

It takes `lapilli verdict`'s flags for the history (`--prometheus`,
`--auth`, `--google-project`, `--prometheus-token-file`, `--prometheus-tenant`,
`--max-rate` and the others) and the period (`--since`, `--from`, `--to`, `--step`, `--tz`),
and `--json` for the same as JSON. It chooses none of them: they are in
the table's order, whatever they found. It writes and sends nothing;
check the labels and the threshold, then give the one you choose to
`lapilli verdict`. A stack that couldn't be asked is "Not known", with
why, and the command exits 1.
