#!/usr/bin/env bash
# Rules written in LogQL, replayed against a real Loki and set beside what
# really fired (docs/design/loki.md): a real Loki's ruler, writing ALERTS to
# a real Prometheus as its remote_write; and a real Grafana with rules on
# that Loki, writing its state history to the same Prometheus. Log lines go
# in every second, each stamped at .95 of the second after the one it is
# sent in, so none is late and none falls in the fraction of a second a
# Loki group runs past its second; but for the edge stream, stamped at half
# the edge group's own fraction past its second (a millisecond until the feed
# has it from the ruler's lastEvaluation), which does (EdgeOdd and EdgeEven
# below).
# After some minutes, `lapilli verdict
# --check-replay` reads Loki's rules from its API and Grafana's from its
# own, asks Loki directly and through Grafana's data source proxy, and
# every firing must be alike. A classic condition over Loki and a
# condition reading a MySQL data source are listed, not replayed.
#
# Then Loki's ruler is changed through its configuration API, as
# test/e2e/changes.sh changes Mimir's (docs/design/rulers.md, "Loki's
# ruler"): a second Loki, with tenants and its rules on the filesystem
# through its object store client, which takes writes as its local store
# doesn't; lapilli serve reading it with --loki-loaded-rules and its
# tenant, --changes-in loki:shop. A longer for is applied (Loki's ruler
# loads it) and undone byte for byte; a rule changed in Loki since it was
# proposed is refused as stale; a namespace --changes-in doesn't name is
# left for a person; a new rule is added to a group and undone.
#
# It says how many evaluations Loki and Grafana missed in the period (a busy
# host makes a server run one late, which no replay does), and a failed
# comparison says so when some were missed (test/e2e/missed.sh).
#
# Needs Docker, Go, curl and jq. Takes 17 to 24 minutes (MINUTES=6 for
# fewer). Leaves everything up when KEEP is set.
# PROMETHEUS_IMAGE, GRAFANA_IMAGE and LOKI_IMAGE run other images than the
# pinned ones.
# shellcheck disable=SC2016,SC2329 # LogQL and jq, not the shell's; cleanup runs on EXIT
set -euo pipefail
cd "$(dirname "$0")/../.."
# shellcheck source=test/e2e/missed.sh
. test/e2e/missed.sh

prom=${PROMETHEUS_IMAGE:-prom/prometheus:v3.5.0@sha256:63805ebb8d2b3920190daf1cb14a60871b16fd38bed42b857a3182bc621f4996}
grafana=${GRAFANA_IMAGE:-grafana/grafana:13.3.1@sha256:0615ec4fbd4072004b7d86b46ded63013a74b7d6eb1119273dd89e8fa25c13cf}
loki=${LOKI_IMAGE:-grafana/loki:3.7.9@sha256:0db216b630ae1f348a1584c67f3cead8b4c1fc839169a39501db664744158e28}
# Which images this run was given (an override is pulled, and its digest said).
for o in PROMETHEUS_IMAGE GRAFANA_IMAGE LOKI_IMAGE; do
  [ -n "${!o:-}" ] || continue
  docker pull -q "${!o}" >/dev/null 2>&1 || true
  echo "$o=${!o} ($(docker image inspect --format '{{index .RepoDigests 0}}' "${!o}" 2>/dev/null || true))"
done
p=${PREFIX:-lapilli-e2e-loki} # containers and network: another PREFIX runs beside
minutes=${MINUTES:-10}
port=${PORT:-28190} # serve takes port

work=$(mktemp -d)
pusher=
served=
cleanup() {
  [ -n "$pusher" ] && kill "$pusher" 2>/dev/null || true
  [ -n "$served" ] && kill "$served" 2>/dev/null || true
  if [ -n "${KEEP:-}" ]; then
    echo "kept: $work, containers $p-*"
    return
  fi
  docker rm -fv "$p-loki" "$p-lokiw" "$p-prom" "$p-grafana" "$p-grafana-lh" >/dev/null 2>&1 || true
  docker network rm "$p" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'echo "stopped at line $LINENO: $BASH_COMMAND" >&2' ERR

until_true() { # seconds, command...: run it until it succeeds
  local end=$(($(date +%s) + $1))
  shift
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$end" ] || return 1
    sleep 2
  done
}

go build -o "$work/lapilli" ./cmd/lapilli
mkdir -p "$work/rules/fake" "$work/prov/datasources" "$work/prov/alerting"

cat >"$work/loki.yaml" <<YAML
auth_enabled: false
server: {http_listen_port: 3100, log_level: warn}
common:
  path_prefix: /loki
  storage: {filesystem: {chunks_directory: /loki/chunks, rules_directory: /loki/rules-store}}
  replication_factor: 1
  ring: {kvstore: {store: inmemory}}
schema_config:
  configs:
    - {from: 2020-10-24, store: tsdb, object_store: filesystem, schema: v13, index: {prefix: index_, period: 24h}}
ruler:
  storage: {type: local, local: {directory: /etc/loki/rules}}
  rule_path: /loki/rules-tmp
  enable_api: true
  remote_write: {enabled: true, clients: {prom: {url: "http://$p-prom:9090/api/v1/write"}}}
  wal: {dir: /loki/ruler-wal}
limits_config: {reject_old_samples: false}
analytics: {reporting_enabled: false}
YAML
cat >"$work/rules/fake/shop.yaml" <<'YAML'
groups:
  - name: shop
    interval: 10s
    rules:
      - alert: ShopErrors
        expr: sum(count_over_time({app="shop", level="error"}[30s])) > 20
      - alert: ShopErrorRate
        expr: sum by (app) (rate({app="shop"} |= "error" [1m])) > 0.5
        for: 30s
  - name: api
    interval: 1m
    rules:
      - alert: ApiSlow
        expr: max by (app) (max_over_time({app="api"} | logfmt | unwrap latency_ms [1m])) > 500
      - alert: CartErrors
        expr: sum by (app) (count_over_time({app="cart"} |= "error" [1m])) > 30
  # The edge stream (see push): a line half the group's fraction f past each
  # second, the odd seconds in the stream parity="odd" and the even in
  # parity="even", for the first minute of every two. A group runs at a
  # fraction f of a second past a second (its hash modulo its interval, in
  # nanoseconds), which push reads from the ruler's lastEvaluation (a
  # millisecond until the group has run). Its evaluation at E+f (E a whole
  # second) reads the window (E+f-1s, E+f], which holds the line stamped
  # E+f/2 and no other: the line of the second it is in (that of E+1+f/2 is
  # after it, and that of E-1+f/2 before E+f-1s). A replay on the second, as
  # every released version places a group, evaluates at E and reads
  # (E-1s, E], which holds the line stamped E-1+f/2: the line of the second
  # before. A group of 10s runs at E = 10k + q, all of one parity, so the
  # ruler reads the stream of E's parity and the replay on the second the
  # other: EdgeOdd fires in the ruler and not in the replay, or EdgeEven does,
  # whichever q the group's hash gives, for an f of 2ms or more: under 2ms a
  # millisecond place can't be told from the second (the stamp, f/2, is under a
  # millisecond past the second), and the check of it is skipped (see below), as
  # TestRealLoki errors for it. --check-replay finds a firing only the ruler had and one
  # only the replay had on main, and none with the replay at the group's
  # place to the millisecond (0.76), which asks at E+f, one point an
  # evaluation, as the ruler does.
  - name: edge
    interval: 10s
    rules:
      - alert: EdgeOdd
        expr: sum(count_over_time({app="edge", parity="odd"}[1s])) > 0
      - alert: EdgeEven
        expr: sum(count_over_time({app="edge", parity="even"}[1s])) > 0
YAML
cat >"$work/prov/datasources/ds.yaml" <<YAML
apiVersion: 1
datasources:
  - {name: Prometheus, type: prometheus, uid: prom, url: "http://$p-prom:9090", access: proxy, jsonData: {prometheusType: Prometheus}}
  - {name: Loki, type: loki, uid: loki, url: "http://$p-loki:3100", access: proxy}
  # A second data source of the same Loki, with a uid of its own: a condition
  # reading both is two Loki data sources, as Grafana tells them (LkTwoLokis).
  - {name: Loki Two, type: loki, uid: loki2, url: "http://$p-loki:3100", access: proxy}
  - {name: Orders, type: mysql, uid: orders, url: "mysql:3306", access: proxy}
YAML
# Grafana's rules, as its editor writes them: instant and range queries,
# reduces Grafana works out, no data states, a classic condition, which
# the replay reduces itself, and a MySQL query, which isn't replayed.
query() { # refId, LogQL, queryType, window in seconds
  jq -nc --arg r "$1" --arg e "$2" --arg q "$3" --argjson f "$4" '{refId: $r, queryType: $q, relativeTimeRange: {from: $f, to: 0},
    datasourceUid: "loki", model: {expr: $e, queryType: $q, refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
# queryon: query, on the Loki data source with the uid $1.
queryon() { # uid, refId, LogQL, queryType, window in seconds
  jq -nc --arg u "$1" --arg r "$2" --arg e "$3" --arg q "$4" --argjson f "$5" '{refId: $r, queryType: $q, relativeTimeRange: {from: $f, to: 0},
    datasourceUid: $u, model: {expr: $e, queryType: $q, refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
# late: a Loki range query whose window ends some seconds before the
# evaluation, at a step of its own: off the step's grid when those seconds
# aren't a multiple of it.
late() { # refId, LogQL, window in seconds, its end before the evaluation in seconds, step
  jq -nc --arg r "$1" --arg e "$2" --argjson f "$3" --argjson o "$4" --arg s "$5" '{refId: $r, queryType: "range", relativeTimeRange: {from: $f, to: $o},
    datasourceUid: "loki", model: {expr: $e, queryType: "range", step: $s, refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
step() { jq -nc --arg r "$1" --argjson m "$2" '{refId: $r, datasourceUid: "__expr__", model: ($m + {refId: $r})}'; }
threshold() { step "$1" "{\"type\":\"threshold\",\"expression\":\"$2\",\"conditions\":[{\"evaluator\":{\"type\":\"gt\",\"params\":[$3]}}]}"; }
reduce() { step "$1" "{\"type\":\"reduce\",\"expression\":\"$2\",\"reducer\":\"$3\"}"; }
# exec is the rule's execErrState, Error unless a rule sets it before it.
rule() { # uid, condition, noDataState, for, data...
  local uid=$1 cond=$2 nodata=$3 for=$4
  shift 4
  jq -nc --arg u "$uid" --arg c "$cond" --arg n "$nodata" --arg f "$for" --arg x "${exec:-Error}" --slurpfile d <(printf '%s\n' "$@") \
    '{uid: $u, title: $u, condition: $c, noDataState: $n, execErrState: $x, for: $f, labels: {team: "logs"}, data: $d}'
}
promq() { # refId: vector(1) on Prometheus, instant
  jq -nc --arg r "$1" '{refId: $r, queryType: "instant", relativeTimeRange: {from: 600, to: 0}, datasourceUid: "prom",
    model: {expr: "vector(1)", instant: true, queryType: "instant", refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
# promx: a Prometheus query of PromQL that is a function of the clock, so
# what it returns is the same asked by Grafana or by a replay; instant, or a
# range over the window (seconds).
promx() { # refId, PromQL, queryType, window
  jq -nc --arg r "$1" --arg e "$2" --arg q "$3" --argjson f "$4" '{refId: $r, queryType: $q, relativeTimeRange: {from: $f, to: 0},
    datasourceUid: "prom", model: {expr: $e, instant: ($q == "instant"), queryType: $q, refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
# promi: a Prometheus range query with an interval and a utcOffsetSec of its
# own, so that its points are on a grid of its own (a step of 15s, or 7s,
# its range's ends rounded down to it, less the offset).
promi() { # refId, PromQL, window in seconds, interval, utcOffsetSec
  jq -nc --arg r "$1" --arg e "$2" --argjson f "$3" --arg i "$4" --argjson u "$5" '{refId: $r, queryType: "range",
    relativeTimeRange: {from: $f, to: 0}, datasourceUid: "prom", model: {expr: $e, instant: false, range: true,
    queryType: "range", interval: $i, utcOffsetSec: $u, refId: $r, intervalMs: 1000, maxDataPoints: 43200}}'
}
# lab: PromQL for one series of value $1 with the label $2="$3".
lab() { printf 'label_replace(vector(%s), "%s", "%s", "", "")' "$1" "$2" "$3"; }
# wave: 1 for the first 150s of every 300s, else 2: a function of the clock.
wave='(1 + (time() % 300 < bool 150))'
cond() { # evaluator, params, operator, query, reducer: one classic condition
  jq -nc --arg e "$1" --argjson p "$2" --arg o "$3" --arg q "$4" --arg r "$5" \
    '{evaluator: {type: $e, params: $p}, operator: {type: $o}, query: {params: [$q]}, reducer: {type: $r}}'
}
classic() { # refId, conditions as JSON objects joined by commas
  step "$1" "{\"type\":\"classic_conditions\",\"conditions\":[$2]}"
}
errors='sum(count_over_time({app="shop", level="error"}[30s]))'
# The shop's info lines, one a second all the time (push): a point at every
# step, so that the two sides' grids alone decide which times are shared.
info='sum(count_over_time({app="shop", level="info"}[30s]))'
# 1 for the first 150s of every 300s, then 0/0, NaN.
nan='vector((time() % 300 < bool 150) / (time() % 300 < bool 150))'
cart='sum(count_over_time({app="cart", level="error"}[30s]))'
{
  rule LkInstant B OK 0s "$(query A "$errors" instant 600)" "$(threshold B A 20)"
  rule LkNoData B NoData 0s "$(query A 'sum by (app) (count_over_time({level="error"}[1m]))' instant 600)" "$(threshold B A 30)"
  rule LkFor B OK 20s "$(query A "$errors" instant 600)" "$(threshold B A 40)"
  rule LkRangeMax C OK 0s "$(query A "$errors" range 120)" "$(reduce B A max)" "$(threshold C B 50)"
  rule LkRangeMean C OK 0s "$(query A 'max by (app) (max_over_time({app="api"} | logfmt | unwrap latency_ms [10s]))' range 300)" \
    "$(reduce B A mean)" "$(threshold C B 250)"
  # LkMedian: a median over a Loki range query (docs/design/states.md, 10),
  # of the api's latency over 40s at 1s: 41 points, both ends in, threshold
  # 300. The api's lines are 900 for the seconds s with s % 120 below 20 and
  # else 100 + s % 7 (at most 106), and each point is the max over the 10s
  # before it: 900 for a point at 1s to 29s into each 120s (a line of 900 is
  # in the 10s before it: the lines are stamped .95 into their second), and
  # 106 else (ten lines hold every s % 7, so the max of the 10s is 106). The
  # median of 41 points is the 21st smallest: 900 only when 21 or more of
  # the window's points are 900, 106 else. For an evaluation T seconds into
  # the cycle (T mod 120), the window holds the points from T - 40 to T: the
  # 900s among them number T for T up to 29, 29 for T from 29 to 41 and
  # 70 - T for T from 41 to 69: 21 or more for T from 21 to 49. The
  # evaluations are every 10s, so it fires for T = 30 and T = 40 alone (T = 20
  # has 20, T = 50 has 20), 20s of each 120s, resolved at 50. Over 300 the
  # mean is (106 * (41 - n) + 900 * n) / 41 for n points of 900: 299.7 for
  # n = 10, 493 for n = 20, so the mean fires from T = 20 to 50 (n of 20 or
  # more, 10 at T = 10 and 60 doesn't) and the max from T = 10 to 60.
  rule LkMedian C OK 0s "$(query A 'max by (app) (max_over_time({app="api"} | logfmt | unwrap latency_ms [10s]))' range 40)" \
    "$(reduce B A median)" "$(threshold C B 300)"
  rule LkMath C OK 0s "$(query A 'sum(rate({app="shop"} |= "error" [1m]))' instant 600)" "$(query B 'sum(rate({app="shop"}[1m]))' instant 600)" \
    "$(step C '{"type":"math","expression":"$A / $B > 0.3"}')"
  rule LkClassic B OK 0s "$(query A "$errors" range 60)" \
    "$(step B '{"type":"classic_conditions","conditions":[{"evaluator":{"type":"gt","params":[10]},"operator":{"type":"and"},"query":{"params":["A"]},"reducer":{"type":"avg"}}]}')"
  # Each classic reducer over Loki, a range, no_value, conditions joined by
  # or and logic-or, one that is no data (the replay reduces them itself),
  # and a condition on Prometheus with a Loki query beside it.
  for r in "max gt 20" "min lt 10" "sum gt 400" "count gt 55" "last gt 30" "median gt 15" "diff gt 10" "diff_abs gt 25" \
    "percent_diff gt 50" "percent_diff_abs gt 80" "count_non_null lt 30"; do
    set -- $r
    # Titled in camel case: percent_diff_abs is LkClassicPercentDiffAbs.
    title=LkClassic$(awk -F_ '{for (i = 1; i <= NF; i++) printf "%s%s", toupper(substr($i, 1, 1)), substr($i, 2)}' <<<"$1")
    rule "$title" B OK 0s "$(query A "$errors" range 60)" "$(classic B "$(cond "$2" "[$3]" and A "$1")")"
  done
  rule LkClassicRange B OK 0s "$(query A "$errors" range 60)" "$(classic B "$(cond within_range "[5,30]" and A avg)")"
  # The shop's info lines are every second: 0/0 is NaN, which reduces to none.
  rule LkClassicNoValue B OK 0s "$(query A 'sum(count_over_time({app="shop", level="info"}[30s]) * 0) / sum(count_over_time({app="shop", level="info"}[30s]) * 0)' range 60)" \
    "$(classic B "$(cond no_value "[]" and A last)")"
  rule LkClassicOr C OK 0s "$(query A "$errors" range 60)" "$(query B "$cart" range 60)" \
    "$(classic C "$(cond gt "[30]" and A max),$(cond gt "[10]" or B max)")"
  rule LkClassicLogicOr C NoData 0s "$(query A "$errors" range 60)" "$(query B "$cart" range 60)" \
    "$(classic C "$(cond gt "[30]" and A max),$(cond gt "[10]" logic-or B max)")"
  rule LkClassicNoData B NoData 0s "$(query A 'sum by (app) (count_over_time({level="error"}[1m]))' range 120)" \
    "$(classic B "$(cond gt "[10]" and A avg)")"
  rule LkBeside B NoData 0s "$(promq A)" "$(threshold B A 0)" "$(query L "$errors" instant 600)"
  rule LkBesideRange B NoData 0s "$(promq A)" "$(threshold B A 0)" "$(query L "$errors" range 120)"
  rule LkBesideOK B OK 0s "$(promq A)" "$(threshold B A 0)" "$(query L "$errors" instant 600)"
  # A condition reading Prometheus and Loki together (docs/loki.md): the
  # rule is on Prometheus, its Loki queries asked of the Loki beside it.
  rule LkMixed C OK 0s "$(query A "$errors" instant 600)" "$(promx B "vector($wave)" instant 600)" \
    "$(step C '{"type":"math","expression":"$A > 20 && $B > 0"}')"
  # A ratio by app, the two sides paired by their labels.
  rule LkMixedRatio C OK 0s "$(query A 'sum by (app) (count_over_time({level="error"}[1m]))' instant 600)" \
    "$(promx B "label_replace(vector($wave), \"app\", \"shop\", \"\", \"\")" instant 600)" \
    "$(step C '{"type":"math","expression":"$A / $B > 20"}')"
  # Loki's series with the labels of the stream, against Prometheus's by app.
  rule LkMixedBare C OK 0s "$(query A 'count_over_time({app="shop"}[1m])' instant 600)" \
    "$(promx B "label_replace(vector($wave), \"app\", \"shop\", \"\", \"\")" instant 600)" \
    "$(step C '{"type":"math","expression":"$A > $B * 20"}')"
  # One series a side, labels with nothing in common: they pair anyway.
  rule LkMixedOne C OK 0s "$(query A 'sum by (app) (count_over_time({app="shop", level="error"}[1m]))' instant 600)" \
    "$(promx B "$(lab "$wave" zone a)" instant 600)" "$(step C '{"type":"math","expression":"$A + $B > 40"}')"
  # A classic condition over a query of each, reduced by the replay.
  rule LkMixedClassic C OK 0s "$(query A "$errors" range 60)" "$(promx B "vector($wave)" range 60)" \
    "$(classic C "$(cond gt "[20]" and A max),$(cond gt "[1]" and B max)")"
  # Both reduced, then math.
  rule LkMixedReduced E OK 0s "$(query A "$errors" range 60)" "$(promx B "vector($wave)" range 60)" \
    "$(reduce C A max)" "$(reduce D B max)" "$(step E '{"type":"math","expression":"$C > 20 && $D > 1"}')"
  # A reduce over the points of both together (docs/design/loki.md), which
  # Grafana pairs by time, each at its own step. Loki at 10s, Prometheus at
  # 15s: they meet every 30s. Over a window of 65s, evaluated on multiples of
  # 10s: three shared times at an evaluation on a multiple of 30s or 10s past
  # one (at 10s past, one is 70s before: both starts are rounded down), two
  # at 20s past. Fires at two of every three.
  rule LkMixedPairedSteps E OK 0s "$(late A "$info" 65 0 10s)" "$(promi B "vector($wave)" 65 15s 0)" \
    "$(step C '{"type":"math","expression":"$A * $B"}')" "$(reduce D C count)" "$(threshold E D 2)"
  # Loki at 7s, Prometheus at 15s: every 105s, so one time in a minute or none.
  rule LkMixedPairedFew E OK 0s "$(late A "$info" 60 0 7s)" "$(promi B "vector($wave)" 60 15s 0)" \
    "$(step C '{"type":"math","expression":"$A * $B"}')" "$(reduce D C count)" "$(threshold E D 0)"
  # The same by mean: none shared is NaN, and NaN > 1000 is NaN, Alerting.
  rule LkMixedPairedNone E OK 0s "$(late A "$info" 60 0 7s)" "$(promi B "vector($wave)" 60 15s 0)" \
    "$(step C '{"type":"math","expression":"$A / $B"}')" "$(reduce D C mean)" "$(step E '{"type":"math","expression":"$D > 1000"}')"
  # Both at 1s over the errors, there 70s of every 180s: sparse points pair
  # where both have one, and no data between. A threshold on the series, then
  # its sum.
  rule LkMixedPairedDefault F OK 0s "$(query A "$errors" range 60)" "$(promx B "vector($wave)" range 60)" \
    "$(step C '{"type":"math","expression":"$A / $B"}')" "$(threshold D C 10)" "$(reduce E D sum)" "$(threshold F E 20)"
  # NaN half the time on Prometheus's side: max is NaN, and so is the comparison.
  rule LkMixedPairedNaN E OK 0s "$(query A "$info" range 60)" "$(promx B "$nan" range 60)" \
    "$(step C '{"type":"math","expression":"$A * $B"}')" "$(reduce D C max)" "$(step E '{"type":"math","expression":"$D > 1000"}')"
  # Both at 7s, Prometheus's grid 2s before Loki's by utcOffsetSec 3600: none
  # shared, so it fires throughout, if Grafana applies the offset; never if not.
  rule LkMixedPairedOffset E OK 0s "$(late A "$info" 60 0 7s)" "$(promi B "vector($wave)" 60 7s 3600)" \
    "$(step C '{"type":"math","expression":"$A / $B"}')" "$(reduce D C mean)" "$(step E '{"type":"math","expression":"$D > 1000"}')"
  # A classic condition over an instant query of each.
  rule LkMixedInstantClassic C OK 0s "$(query A "$errors" instant 600)" "$(promx B "vector($wave)" instant 600)" \
    "$(classic C "$(cond gt "[20]" and A last),$(cond gt "[1]" and B last)")"
  # A Loki range whose window ends 7s before each evaluation, off its 5s
  # step's grid, reduced, beside a Prometheus query: both are read at the
  # same evaluations.
  rule LkMixedLate D OK 0s "$(late A "$errors" 67 7 5s)" "$(promx B "vector($wave)" instant 600)" \
    "$(reduce C A max)" "$(step D '{"type":"math","expression":"$C > 20 && $B > 1"}')"
  # A Loki condition beside a Prometheus query that returns nothing half
  # the time: no data, for the Prometheus query.
  rule LkMixedNoData C NoData 0s "$(query A "$errors" instant 600)" "$(promx B "vector(1) and on() (time() % 300 < 150)" instant 600)" \
    "$(threshold C A 0)"
  # Two Prometheus series pair with one that has nothing in common, and a
  # condition that gives two results with the same labels is Grafana's
  # Error, replayed as execErrState says.
  rule PmOne C OK 0s "$(promx A "$(lab 2 a x)" instant 600)" "$(promx B "$(lab 3 b y)" instant 600)" \
    "$(step C '{"type":"math","expression":"$A + $B > 4"}')"
  twice="$(lab 1 a 1) or $(lab 1 b 1)"
  both="label_replace($(lab 1 a 1), \"b\", \"1\", \"\", \"\")"
  exec=Alerting rule PmRepeatedAlerting C OK 0s "$(promx A "$twice" instant 600)" "$(promx B "$both" instant 600)" \
    "$(step C '{"type":"math","expression":"$A + $B"}')"
  exec=OK rule PmRepeatedOK C OK 0s "$(promx A "$twice" instant 600)" "$(promx B "$both" instant 600)" \
    "$(step C '{"type":"math","expression":"$A + $B"}')"
  # Grafana's frames keep a series' __name__ among their labels, so two
  # series of one job and instance that differ by their names are two
  # results, not a repeat: one is 1 and one 10000, and only the second is
  # above 5.
  rule PmNameSelector B OK 0s "$(promx A '{__name__=~"prometheus_ready|prometheus_notifications_queue_capacity"}' instant 600)" \
    "$(threshold B A 5)"
  # A threshold with a second number (unloadEvaluator): a triangle from 0 to
  # 120 over 240s, firing above 80 and, once firing, until below 40, so the
  # first number alone would end each firing at 160s of the cycle, not 200s
  # (docs/design/states.md, section 7).
  rule PmHysteresis B OK 0s "$(promx A '120 - abs(vector(time() % 240) - 120)' instant 600)" \
    "$(step B '{"type":"threshold","expression":"A","conditions":[{"evaluator":{"type":"gt","params":[80]},"unloadEvaluator":{"type":"lt","params":[40]}}]}')"
  # A range query with intervalFactor 20, asked at a 20s step, longer than
  # the 15s scrape interval: its points fall on multiples of 20s, where the
  # value is 1 for the first 120s of every 240s and else 0, so the max over
  # 60s fires for some of every 240s; at a finer step (the scrape
  # interval's, 1s without the factor) a point off a multiple of 20s adds 1
  # and fires it always. Evaluated every 10s, half the evaluations are off
  # its grid, where Grafana's range starts a point before the window
  # (docs/design/states.md, section 8).
  rule PmFactor C OK 0s "$(promx A 'vector((time() % 20 > bool 0) + (time() % 240 < bool 120))' range 60 | jq -c '.model.intervalFactor = 20')" \
    "$(reduce B A max)" "$(threshold C B 0)"
  # A reduce over math of one kind's range queries is worked out on
  # Grafana's points, not the replay's steps (docs/design/loki.md). A range
  # query of 60s at 1s over a clock function, 1 for the first 60s of every
  # 120s and else 0: $A > 0 is 1 at the points that are 1, and sum counts
  # them, over 61 points (both ends of the range are in). At T seconds into
  # a 120s cycle the window holds T + 1 of them for T under 60 and 120 - T
  # after it, so the sum is above 30 from 30s to 90s into the cycle: Grafana
  # fires for 60s of every 120s. The old answer is the sum over the replay's
  # steps, 6 points at 10s, which is never above 30: it would never fire.
  rule PmMathSum E OK 0s "$(promx A 'vector(time() % 120 < bool 60)' range 60)" \
    "$(step C '{"type":"math","expression":"$A > 0"}')" "$(reduce D C sum)" "$(threshold E D 30)"
  # Both ends of a range are points: a count of $A > 0 over vector(1), a
  # range query of 60s at 1s, is 61 (the point at each end and one each
  # second between), so above 60 it fires at every evaluation. A range
  # that held 60 points never would, and nor does the replay's steps (6 at
  # 10s), which is 0.75's answer.
  rule PmMathCount E OK 0s "$(promx A 'vector(1)' range 60)" \
    "$(step C '{"type":"math","expression":"$A > 0"}')" "$(reduce D C count)" "$(threshold E D 60)"
  # The same over a Loki range query: the shop's errors, two a second for 40s
  # of every 180s, counted over the last 30s, so there is a point (at 1s)
  # for 70s of every 180s, none between. $A > 0 is 1 at each, and the sum is
  # the points in the last 60s: above 30 from 30s into the 70s until 30s past
  # its end, for 70s of every 180s. Over the replay's steps it is 6, never.
  rule LkMathSum E OK 0s "$(query A "$errors" range 60)" \
    "$(step C '{"type":"math","expression":"$A > 0"}')" "$(reduce D C sum)" "$(threshold E D 30)"
  # A reduce in dropNN mode that leaves a series nothing has no value, which
  # is none to Grafana's math, not NaN (docs/design/states.md, section 9).
  # x is 0 for the first 120s of every 240s and else 1, so $A / $A is 0 / 0,
  # NaN, for those 120s and 1 for the rest. A reduce over 60s at 1s (61
  # points, both ends in) in dropNN mode drops the NaN: its max is 1 wherever
  # the window holds a 1, and has no value where it holds only NaN, which is
  # for an evaluation 60s to 119s into the cycle (the window from 0s to 60s
  # up to the one from 59s to 119s; at 120s it holds a 1). $B * 2 > 3 is 0
  # for a 1 (2 is not above 3) and none for none: Normal except by no value,
  # and noDataState Alerting makes that Alerting. So it fires only for the
  # evaluations 60s to 119s into each 240s, by no value; a replay that lost
  # the series in the math would never fire.
  rule PmNone C Alerting 0s "$(promx A 'vector(time() % 240 >= bool 120)' range 60)" \
    "$(step M '{"type":"math","expression":"$A / $A"}')" \
    "$(step B '{"type":"reduce","expression":"M","reducer":"max","settings":{"mode":"dropNN"}}')" \
    "$(step C '{"type":"math","expression":"$B * 2 > 3"}')"
  # is_null is 1 for none and 0 for NaN. A strict reduce (its mode is the
  # default) of a series that is NaN throughout, max over 60s, is NaN, not
  # none, so is_null($B) is 0 at every evaluation and the rule never fires;
  # is_nan would be 1 (checked below: it fires neither way).
  rule PmIsNull C Alerting 0s "$(promx A 'vector(0) / vector(0)' range 60)" \
    "$(step M '{"type":"math","expression":"$A * 1"}')" "$(reduce B M max)" \
    "$(step C '{"type":"math","expression":"is_null($B)"}')"
  # A reduce straight over a range query, in its mode (docs/design/states.md,
  # section 9, "A reduce straight over a range query, in its mode"). Both use
  # x / x of x = vector(time() % 240 >= bool 120): x is 0 for the first 120s
  # of every 240s and 1 for the rest, so x / x is 0 / 0, NaN, for the first
  # 120s and 1 for the rest. A reduce over 60s at 1s holds 61 points (both
  # ends in), at T seconds into the cycle those from T - 60 to T.
  #
  # PmStrictMaxNaN: x / x * 10, a strict max over it, threshold 5. Grafana's
  # max of a window that holds a NaN is NaN, and NaN is above nothing: the
  # window is all 10 only when T - 60 is at 120 or later and T is before the
  # cycle's end (at 240 the point at T is NaN again), so it fires for T from
  # 180s to 230s into each 240s (the evaluations every 10s: 180 to 230). The
  # subquery it was asked as, max_over_time, passes over a NaN: its max is 10
  # wherever the window holds a 10 (T from 120s into the cycle to 59s into
  # the next), which fires 180s of the 240s and is wrong for the 120s to
  # 170s and the 0s to 50s.
  rule PmStrictMaxNaN C OK 0s "$(promx A 'vector(time() % 240 >= bool 120) / vector(time() % 240 >= bool 120) * 10' range 60)" \
    "$(reduce B A max)" "$(threshold C B 5)"
  # PmDropNNDirect: a max in dropNN mode straight over x / x, threshold 5,
  # noDataState Alerting. The NaN are left out, so the max is 1 wherever the
  # window holds a 1 and has no value where it holds only NaN: T from 60s to
  # 119s into the cycle (the window from 0s to 60s up to the one from 59s to
  # 119s; at 120s it holds a 1, and at 59s it holds the point 1s before the cycle, which is 239s into the one before and a 1). A
  # 1 is not above 5 and none is none, so the rule is Alerting only by no
  # value, from 60s to 110s into each 240s on the 10s evaluations: Normal
  # else. The subquery it was asked as gave NaN there, which was not read as
  # no value, and nothing fired.
  rule PmDropNNDirect C Alerting 0s "$(promx A 'vector(time() % 240 >= bool 120) / vector(time() % 240 >= bool 120)' range 60)" \
    "$(step B '{"type":"reduce","expression":"A","reducer":"max","settings":{"mode":"dropNN"}}')" "$(threshold C B 5)"
  # A median straight over a range query (docs/design/states.md, 10).
  # PmMedian: x = vector(time() % 120), a sawtooth of 0 to 119 a second, a
  # strict median over 60s at 1s (61 points, both ends in), threshold below
  # 35 (a threshold of type lt). At T seconds into the 120s cycle (T mod 120)
  # the window holds the points from T - 60 to T, and the median is the 31st
  # smallest of 61. For T from 60 to 119 they are the T - 60 to T, so the
  # median is T - 30, and so is the mean. For T below 60 they are the
  # T + 60 to 119 of the cycle before and 0 to T: the 0 to T are the T + 1
  # smallest and the T + 60 to 119 follow, so the 31st is 30 for T from 30 to
  # 59 (0 to T is 31 or more) and 89 for T below 30. The median is below 35
  # for T from 30 to 60 (30 until 59, 30 at 60), 40 at T = 70: the rule fires
  # for the evaluations at 30, 40, 50 and 60 (every 10s) and resolves at 70.
  # The mean for T below 60 is (5370 - 59T) / 61: 59 at 30, 49.3 at 40, 39.7
  # at 50, and 30 at 60, so it is below 35 at 60 alone, and the max (119 for
  # T below 60, T for T from 60) is never: a mean or a max wouldn't fire at
  # 30, 40 and 50.
  rule PmMedian C OK 0s "$(promx A 'vector(time() % 120)' range 60)" \
    "$(reduce B A median)" \
    "$(step C '{"type":"threshold","expression":"B","conditions":[{"evaluator":{"type":"lt","params":[35]}}]}')"
  # PmMedianDropNN: a median in dropNN mode straight over x / x, x =
  # vector(time() % 240 >= bool 120) (0 for the first 120s of each 240s, 1
  # for the rest, so x / x is NaN, then 1), threshold 5, noDataState
  # Alerting, as PmDropNNDirect has its max. The median leaves the NaN out:
  # 1 where the window (T - 60 to T, 61 points) holds a 1, no value where it
  # holds only NaN: T from 60 to 119 into the cycle (at 59 the window's first
  # point, 1s before the cycle, is the cycle before's 239, a 1; at 120 the
  # window's last is a 1). A 1 is not above 5 and none is none, so the rule
  # is Alerting by no value for the evaluations at 60, 70, ... 110 and
  # Normal else. A strict median would be NaN from 0 to 179 and fire at none
  # of them (NaN is above nothing).
  rule PmMedianDropNN C Alerting 0s "$(promx A 'vector(time() % 240 >= bool 120) / vector(time() % 240 >= bool 120)' range 60)" \
    "$(step B '{"type":"reduce","expression":"A","reducer":"median","settings":{"mode":"dropNN"}}')" "$(threshold C B 5)"
  # A mean straight over a range query (docs/design/states.md, 11).
  # PmMean: x = vector(time() % 10 + 2 * (time() % 120 >= bool 60)), a sawtooth
  # of 0 to 9 a second that is 2 higher for the second minute of every two, a
  # strict mean over 60s at 1s (61 points, both ends in), threshold above 4.9.
  # The e2e's Prometheus scrapes every 15s, so the replay asked it before at
  # the step the scrape interval, the rule's 10s and the window's 60s have in
  # common, 5s: 13 points, which are 0 or 5 of the sawtooth, where Grafana's
  # 61 hold every number of it. The evaluations are every 10s, so at u seconds
  # into the 120s cycle (a multiple of 10) the window holds the points from
  # u - 60 to u, whose sawtooth is 0 to 9 six times and one 0 more: 270 / 61 =
  # 4.43 on 1s points, and 0, 5, 0, ... 0 on 5s points: 30 / 13 = 2.31. Of the
  # 2 that is added, n of the 61 points are in the second minute: 60 at u = 0,
  # then 50, 40, 30, 20, 10, 1 (at 60), 11, 21, 31, 41 and 51 at 110, and of
  # the 13 on 5s points 12, 10, 8, 6, 4, 2, 1, 3, 5, 7, 9 and 11. So on 1s
  # points the mean is 4.43 + 2 n / 61: 6.39 at 0, 6.07, 5.74, 5.41, 5.08 at
  # 40, 4.75 at 50, 4.46 at 60, 4.79 at 70, then 5.12 at 80, 5.44, 5.77 and
  # 6.10 at 110: above 4.9 for the evaluations at 0 to 40 and 80 to 110, and
  # not at 50, 60 and 70. On 5s points it is 2.31 + 2 n / 13: 4.15 at 0 and
  # never above it (4.0 at 110), so the replay's old answer never fires.
  rule PmMean C OK 0s "$(promx A 'vector(time() % 10 + 2 * (time() % 120 >= bool 60))' range 60)" \
    "$(reduce B A mean)" "$(threshold C B 4.9)"
  # The paired reduce in dropNN mode, over a Prometheus and a Loki query
  # together (docs/design/loki.md): LkMixedPairedNaN with its max in dropNN
  # mode. The shop's info lines are 30 in every window, so $A * $B is that
  # where $B is 1 (the first 150s of every 300s) and NaN else. Over 60s at
  # 1s (both ends in) the window holds a 1 until 60s after the cycle's 150s,
  # and only NaN from 210s to 300s into it, when the max in dropNN mode has
  # no value: $D > 1000 is 0 for a number and none for none, so the rule is
  # Alerting by no data from 210s to 300s into each 300s and Normal else. A
  # strict max would be NaN from 150s, and Alerting from then on.
  rule LkNone E Alerting 0s "$(query A "$info" range 60)" "$(promx B "$nan" range 60)" \
    "$(step C '{"type":"math","expression":"$A * $B"}')" \
    "$(step D '{"type":"reduce","expression":"C","reducer":"max","settings":{"mode":"dropNN"}}')" \
    "$(step E '{"type":"math","expression":"$D > 1000"}')"
  # Two Loki data sources, one Loki (Grafana asks each of its own, by uid): the
  # shop's errors on one and the cart's on the other, math over both, as
  # LkMixed is over Prometheus and Loki. Each is 0 where it has no lines
  # (or vector(0)), so both are always there to pair. The shop's errors, two
  # a second for 40s of every 180s, count over 30s: above 20 for about 50s of
  # each 180s; the cart's, one a second for 60s of every 300s: above 20 for
  # about 50s of each 300s. Either is enough for ||, so it fires for those
  # 50s of each, of which a period of six minutes holds at least two of the
  # shop's and one of the cart's.
  rule LkTwoLokis C OK 0s "$(queryon loki A "$errors or vector(0)" instant 600)" "$(queryon loki2 X "$cart or vector(0)" instant 600)" \
    "$(step C '{"type":"math","expression":"$A > 20 || $X > 20"}')"
  # A threshold on a range query: Grafana's evaluation errors ("only reduced
  # data can be alerted on"), which isn't replayed: listed.
  rule LkSeries B OK 0s "$(query A "$errors" range 60)" "$(threshold B A 10)"
  rule LkSQL B OK 0s '{"refId":"A","relativeTimeRange":{"from":600,"to":0},"datasourceUid":"orders","model":{"refId":"A","rawSql":"SELECT 1"}}' \
    "$(threshold B A 5)"
} | jq -s '{apiVersion: 1, groups: [{orgId: 1, name: "logs", folder: "logs", interval: "10s", rules: .}]}' >"$work/prov/alerting/rules.json"

docker network create "$p" >/dev/null
# It scrapes itself, for the two metrics of PmNameSelector.
printf 'global: {scrape_interval: 15s}\nscrape_configs:\n  - {job_name: self, static_configs: [{targets: ["localhost:9090"]}]}\n' >"$work/prometheus.yml"
docker run -d --name "$p-prom" --network "$p" -p 127.0.0.1::9090 -v "$work/prometheus.yml:/etc/prometheus/prometheus.yml:ro" \
  "$prom" --config.file=/etc/prometheus/prometheus.yml --web.enable-remote-write-receiver >/dev/null
docker run -d --name "$p-loki" --network "$p" -p 127.0.0.1::3100 -v "$work/loki.yaml:/etc/loki/loki.yaml:ro" \
  -v "$work/rules:/etc/loki/rules:ro" "$loki" -config.file=/etc/loki/loki.yaml >/dev/null
pu=http://$(docker port "$p-prom" 9090/tcp | head -1)
lu=http://$(docker port "$p-loki" 3100/tcp | head -1)
until_true 120 curl -sf "$pu/-/ready"
until_true 180 sh -c "curl -sf '$lu/ready' | grep -q ready"
# missed: what Loki's ruler and Grafana have missed since they started.
missed() { printf '%s %s' "$(missed_url "$lu" loki_prometheus_rule_group_iterations_missed_total)" \
  "$(missed_url "$gf" grafana_alerting_schedule_rule_evaluations_missed_total)"; }

# The logs: the shop's errors, two a second for 40s of every three minutes;
# the cart's, one a second for the first minute of every five; the api's
# latency, 900 for 20s of every two minutes; the edge stream's, one a second
# stamped half the edge group's fraction past it, in the first minute of every
# two. The shop's and the cart's
# errors begin with the logs, so every query the rules read has returned
# something before the period: the replay takes a query that never has to
# have no history yet, not no data, as Grafana's NoData can't be told from
# it (docs/design/states.md, section 1), and a cart whose first errors came
# after the period began made a rule's first firings differ.
push() {
  local t0 edgens=1000000
  t0=$(($(date +%s) + 1))
  while :; do
    local s
    s=$(($(date +%s) + 1))
    local ns="${s}950000000"
    # The edge stream's stamp: half the fraction of a second its group last
    # ran at, read from the ruler every ten seconds once it has run, and a
    # millisecond until then.
    if [ $((s % 10)) -eq 0 ]; then
      local frac
      frac=$(curl -sf "$lu/prometheus/api/v1/rules" | jq -r '[.data.groups[] | select(.name == "edge") | .lastEvaluation | select(. > "2000")] | first // empty | ((capture("\\.(?<f>[0-9]+)") // {f: "0"}) | (.f + "000000000")[0:9])' 2>/dev/null || true)
      if [ -n "$frac" ]; then
        frac=$(printf '%-9s' "${frac:0:9}" | tr ' ' 0)
        edgens=$((10#$frac / 2))
        [ "$edgens" -ge 1 ] || edgens=1
      fi
    fi
    local edge
    edge=$(printf '%s%09d' "$s" "$edgens")
    local streams
    streams=$(jq -nc --arg ns "$ns" --arg edge "$edge" --argjson s "$s" --argjson t0 "$t0" '[
      {stream: {app: "shop", level: "info"}, values: [[$ns, "msg=ok"]]},
      {stream: {app: "api", level: "info"}, values: [[$ns, "msg=done latency_ms=\(if $s % 120 < 20 then 900 else 100 + $s % 7 end)"]]}]
      + (if ($s - $t0) % 180 < 40 then [{stream: {app: "shop", level: "error"}, values: [[$ns, "msg=error n=1"], [$ns, "msg=error n=2"]]}] else [] end)
      + (if ($s - $t0) % 300 < 60 then [{stream: {app: "cart", level: "error"}, values: [[$ns, "msg=error"]]}] else [] end)
      + (if $s % 120 < 60 then [{stream: {app: "edge", parity: (if $s % 2 == 1 then "odd" else "even" end)}, values: [[$edge, "msg=edge"]]}] else [] end)')
    curl -s -o /dev/null -H 'Content-Type: application/json' -X POST "$lu/loki/api/v1/push" -d "{\"streams\":$streams}" || true
    # The Loki whose ruler is changed, once it is up (its address is put in
    # a file, as this runs on its own), gets the shop's errors one a second,
    # all the time: 60 a minute, over LogErrors's 20 at every evaluation, so
    # it fires in every backtest of a change to it, whatever minute a burst
    # above would fall in (bursts that drift across the minutes left it
    # under 20 every other evaluation, and its for never held).
    if [ -s "$work/lokiw-url" ]; then
      local wstreams
      wstreams=$(jq -nc --arg ns "$ns" '[
        {stream: {app: "shop", level: "info"}, values: [[$ns, "msg=ok"]]},
        {stream: {app: "shop", level: "error"}, values: [[$ns, "msg=error n=1"]]}]')
      curl -s -o /dev/null -H 'Content-Type: application/json' -H 'X-Scope-OrgID: acme' -X POST "$(cat "$work/lokiw-url")/loki/api/v1/push" -d "{\"streams\":$wstreams}" || true
    fi
    sleep 1
  done
}
push &
pusher=$!

# Grafana starts once the logs have begun and Loki answers for them. One
# started before them evaluated LkNone with nothing from its query A, and
# made the alert Grafana has for a query that returned nothing
# (datasource_uid, ref_id), which the replay doesn't have (no history yet,
# not no data: states.md, section 1). That alert goes at the second
# evaluation without it, unless the rule has no data of its own, which
# holds every alert it has (noDataState Alerting). Logs that began after
# 150s of LkNone's five minutes had points only where $B is NaN, so the
# rule had no data from its first logs to the five minutes' end, and the
# alert was there for one evaluation more: the first of a period that
# began on the next five minutes, where the replay had none (measured: 2
# runs of 26, both of a period on a multiple of 300s).
until_true 60 sh -c "curl -sfG '$lu/loki/api/v1/query' --data-urlencode 'query=$info' | jq -e '.data.result | length > 0'"
docker run -d --name "$p-grafana" --network "$p" -p 127.0.0.1::3000 -e GF_SECURITY_ADMIN_PASSWORD=e2e-admin-pass \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_ENABLED=true -e GF_UNIFIED_ALERTING_STATE_HISTORY_BACKEND=prometheus \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_PROMETHEUS_TARGET_DATASOURCE_UID=prom \
  -v "$work/prov:/etc/grafana/provisioning:ro" "$grafana" >/dev/null
gf=http://$(docker port "$p-grafana" 3000/tcp | head -1)
until_true 120 curl -sf "$gf/api/health"

# A Viewer's token reads Grafana's rules and asks Loki through its proxy.
ga=(-u admin:e2e-admin-pass -H 'Content-Type: application/json')
id=$(curl -sf "${ga[@]}" -X POST "$gf/api/serviceaccounts" -d '{"name":"lapilli","role":"Viewer"}' | jq -r .id)
curl -sf "${ga[@]}" -X POST "$gf/api/serviceaccounts/$id/tokens" -d '{"name":"viewer"}' | jq -j .key >"$work/viewer"

# Loki's ruler and Grafana start on their own; the check begins two
# minutes after the ruler's groups have all run, so that the evaluation
# before the period, which the replay takes to have run (a placed group is
# replayed from it), was run by a ruler that had loaded them: one started
# within an interval of the period's start hasn't (measured: a restarted
# Loki ran its 1m group first two and a half minutes on). On any minute: a
# firing on when the period starts that ends before its group's first
# evaluation in it is replayed from the evaluation before, and must be
# alike (docs/design/states.md, section 5).
until_true 300 sh -c "curl -sf '$lu/prometheus/api/v1/rules' | jq -e '[.data.groups[].lastEvaluation] | length > 0 and all(. > \"2000\")'"
from=$((($(date +%s) + 120) / 60 * 60 + 60))
until [ "$(date +%s)" -ge "$from" ]; do sleep 5; done
missed_from=$(missed)
period_from=$(date +%s)
until [ "$(date +%s)" -ge $((from + minutes * 60 + 10)) ]; do sleep 5; done
missed_in=$(missed_delta "$missed_from" "$(missed)")
period_until=$(date +%s)
to=$(($(date +%s) / 60 * 60 - 60))
iso() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ; }
from=$(iso "$from")
to=$(iso "$to")
echo "checking $from to $to"

fail=0
check() { # what, JSON of --check-replay --json
  local replayed real alike
  replayed=$(jq .replayed <<<"$2")
  real=$(jq .real <<<"$2")
  alike=$(jq .alike <<<"$2")
  if [ "$replayed" -gt 0 ] && [ "$replayed" = "$real" ] && [ "$alike" = "$real" ]; then
    echo "ok: $1: $alike of $real firings alike"
  else
    echo "FAILED: $1: $replayed replayed, $real real, $alike alike"
    jq -c '.rules[] | select(.alike != .replayed or .alike != .real)' <<<"$2"
    nodata_explain "$2"
    fail=1
  fi
}
out=$("$work/lapilli" verdict --check-replay --json --loki-loaded-rules --loki "$lu" --prometheus "$pu" --from "$from" --to "$to" --step 10s)
check "Loki's ruler" "$out"
# The edge stream's rules (see the group edge above): the ruler fires one of
# them, which parity the group's seconds have says, and the replay at the
# group's place to the millisecond fires the same one, alike. A replay on the
# second fires the other (the stamps are half the group's fraction past the second, in
# the fraction that every group runs at), so this is one rule, alike, not
# none and not two.
# The edge group's fraction of a second, in nanoseconds, as its last
# evaluation says: under 2ms the stamp (half of it) is under a millisecond
# past the second, and a millisecond place can't be told from the second.
edgefrac=$(curl -sf "$lu/prometheus/api/v1/rules" | jq -r '[.data.groups[] | select(.name == "edge") | .lastEvaluation | select(. > "2000")] | first // empty | ((capture("\\.(?<f>[0-9]+)") // {f: "0"}) | (.f + "000000000")[0:9])' 2>/dev/null || true)
if [ -z "$edgefrac" ]; then
  echo "FAILED: the edge stream's rule: the ruler doesn't say when the edge group last ran"; fail=1
elif [ "$((10#$edgefrac))" -lt 2000000 ]; then
  echo "skipped: the edge stream's rule: the edge group runs ${edgefrac}ns past its second, under 2ms, where a millisecond place can't be told from the second"
else
  n=$(jq '[.rules[] | select((.rule == "EdgeOdd" or .rule == "EdgeEven") and .real > 0 and .alike == .real and .alike == .replayed)] | length' <<<"$out")
  m=$(jq '[.rules[] | select(.rule == "EdgeOdd" or .rule == "EdgeEven")] | length' <<<"$out")
  if [ "$n" = 1 ] && [ "$m" = 1 ]; then echo "ok: the edge stream's rule fired in Loki and in the replay alike"; else echo "FAILED: the edge stream's rules: $n alike of $m checked, want 1 of 1"; fail=1; fi
fi
out=$("$work/lapilli" verdict --check-replay --json --grafana "$gf" --grafana-token-file "$work/viewer" --prometheus "$pu" \
  --from "$from" --to "$to" --step 10s 2>/dev/null)
check "Grafana on Loki" "$out"
listed=$("$work/lapilli" verdict --check-replay --grafana "$gf" --grafana-token-file "$work/viewer" --prometheus "$pu" \
  --from "$from" --to "$to" --step 10s 2>/dev/null)
for want in "LkSQL: its condition reads a mysql data source" "LkSeries: its condition B comes to query A's time series"; do
  if grep -qF "$want" <<<"$listed"; then echo "ok: listed: $want"; else echo "FAILED: not listed: $want"; fail=1; fi
done
# Grafana's own state for the rule the replay lists: an error, at each
# evaluation, which --check-replay says it left out.
if [ "$(jq '.errors_left_out.LkSeries // 0' <<<"$out")" -gt 0 ]; then echo "ok: LkSeries is in Grafana's error state"; else echo "FAILED: LkSeries isn't in Grafana's error state"; fail=1; fi
# The classic conditions over Loki and the rules with a Loki query beside
# their condition are replayed, none listed as not.
if grep -E "^ *(LkClassic|LkBeside|LkMixed|LkMathSum|LkNone|LkTwoLokis|PmOne|PmRepeated|PmName|PmHysteresis|PmFactor|PmMath|PmNone|PmIsNull|PmStrictMaxNaN|PmDropNNDirect|PmMedian|PmMean|LkMedian)[A-Za-z]*:" <<<"$listed"; then echo "FAILED: listed, not replayed"; fail=1; else echo "ok: classic and beside rules replayed"; fi
for name in LkClassicMax LkClassicMin LkClassicNoValue LkClassicPercentDiff LkClassicNoData LkClassicLogicOr LkBeside LkBesideRange LkBesideOK \
  LkMixed LkMixedRatio LkMixedBare LkMixedOne LkMixedClassic LkMixedReduced LkMixedInstantClassic LkMixedLate LkMixedNoData \
  LkMixedPairedSteps LkMixedPairedFew LkMixedPairedNone LkMixedPairedDefault LkMixedPairedNaN LkMixedPairedOffset PmOne PmRepeatedAlerting PmNameSelector PmHysteresis PmFactor PmMathSum PmMathCount LkMathSum PmNone PmStrictMaxNaN PmDropNNDirect PmMedian PmMedianDropNN PmMean LkMedian LkNone LkTwoLokis; do
  n=$(jq --arg n "$name" '[.rules[] | select(.rule == $n)] | length' <<<"$out")
  if [ "$n" = 1 ]; then echo "ok: $name checked"; else echo "FAILED: $name not in the check"; fail=1; fi
done
# PmRepeatedOK's repeat is Grafana's Error, which its execErrState takes as
# OK: it fires neither way, so the check counts it silent (it isn't listed
# as not replayed, above).
n=$(jq '[.rules[] | select(.rule == "PmRepeatedOK")] | length' <<<"$out")
if [ "$n" = 0 ] && [ "$(jq .silent <<<"$out")" -gt 0 ]; then echo "ok: PmRepeatedOK fired neither way"; else echo "FAILED: PmRepeatedOK fired"; jq -c '.rules[] | select(.rule == "PmRepeatedOK")' <<<"$out"; fail=1; fi

# PmIsNull never fires in Grafana: is_null of a NaN is 0, where the replay's
# is_nan would fire it at every evaluation.
n=$(jq '[.rules[] | select(.rule == "PmIsNull")] | length' <<<"$out")
if [ "$n" = 0 ]; then echo "ok: PmIsNull fired neither way"; else echo "FAILED: PmIsNull fired"; jq -c '.rules[] | select(.rule == "PmIsNull")' <<<"$out"; fail=1; fi

missed_say "Loki Grafana" "$missed_in"
if [ "$fail" != 0 ]; then
  missed_explain "Loki Grafana" "$missed_in"
  if missed_some "$missed_in"; then missed_ticks "$p-grafana" "$period_from" "$period_until"; fi
fi

# Loki's ruler, changed through its configuration API. Its local store,
# above, is read-only to the API; this Loki keeps its rules on the
# filesystem through its object store client, which takes writes, and has
# tenants: every request names acme, or Loki refuses it.
cat >"$work/lokiw.yaml" <<'YAML'
auth_enabled: true
server: {http_listen_port: 3100, log_level: warn}
common:
  path_prefix: /loki
  replication_factor: 1
  ring: {kvstore: {store: inmemory}}
storage_config:
  use_thanos_objstore: true
  object_store: {filesystem: {dir: /loki/objects}}
schema_config:
  configs:
    - {from: 2020-10-24, store: tsdb, object_store: filesystem, schema: v13, index: {prefix: index_, period: 24h}}
ruler_storage: {backend: filesystem, filesystem: {dir: /loki/rules}}
ruler:
  rule_path: /loki/rules-tmp
  enable_api: true
  poll_interval: 10s
  wal: {dir: /loki/ruler-wal}
limits_config: {reject_old_samples: false}
analytics: {reporting_enabled: false}
YAML
docker run -d --name "$p-lokiw" --network "$p" -p 127.0.0.1::3100 -v "$work/lokiw.yaml:/etc/loki/loki.yaml:ro" \
  "$loki" -config.file=/etc/loki/loki.yaml >/dev/null
lw=http://$(docker port "$p-lokiw" 3100/tcp | head -1)
until_true 180 sh -c "curl -sf '$lw/ready' | grep -q ready"
echo "$lw" >"$work/lokiw-url"
lw_from=$(date +%s)
lrules=$lw/loki/api/v1/rules
tenant=(-H 'X-Scope-OrgID: acme')
lpost() { curl -sf "${tenant[@]}" -X POST -H 'Content-Type: application/yaml' --data-binary @- "$lrules/$1" >/dev/null; }
lput() { printf '%s' "$2" | lpost "$1"; } # namespace, group: retried as one
lns() { curl -s "${tenant[@]}" "$lrules/$1"; }
lloaded() { # namespace, alert: the rule as Loki's ruler has loaded it
  curl -s "${tenant[@]}" "$lw/prometheus/api/v1/rules" | jq -c --arg f "$1" --arg n "$2" '.data.groups[] | select(.file == $f) | .rules[] | select(.name == $n)'
}
shop_api='name: api
interval: 1m
rules:
  - alert: LogErrors
    expr: sum(count_over_time({app="shop", level="error"}[1m])) > 20
    for: 1m
    labels:
      severity: page
  - alert: LogSlow
    expr: max(max_over_time({app="shop"} | logfmt | unwrap latency_ms [1m])) > 500
    for: 2m
'
# The ruler takes writes once it is running.
until_true 120 lput shop "$shop_api"
lpost other <<'YAML'
name: other
rules:
  - alert: OtherErrors
    expr: sum(count_over_time({app="other", level="error"}[1m])) > 5
YAML
check_line() { # what, got, want (an extended regexp)
  if grep -qE -- "$3" <<<"$2"; then echo "ok: $1"; else echo "FAILED: $1: got $2, want $3"; fail=1; fi
}
check_line "Loki refuses a request without its tenant" "$(curl -s -o /dev/null -w '%{http_code}' "$lrules")" '^401$'

# A change is approved on its backtest, which has to tell what it does: the
# rule fired in it. lw's errors began with its readiness, one a second: wait
# for the minute LogErrors's window fills, the minute of its for, and the
# settle (a minute before now) that a backtest ends before.
until [ "$(date +%s)" -ge $((lw_from + 240)) ]; do sleep 5; done
head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$work/loki-write-token"
"$work/lapilli" serve --user-header X-Forwarded-Email --editors '*' --admins ana@example.com --approvers 'ana@example.com,cy@example.com' \
  --backfill 2h --settle 1m --watch 10s --prometheus "$pu" --loki "$lw" --loki-tenant acme --loki-loaded-rules \
  --ledger "$work/ledger" --listen "127.0.0.1:$port" \
  --changes --changes-in loki:shop --changes-loki-token-file "$work/loki-write-token" >"$work/serve.log" 2>&1 &
served=$!
sl=http://127.0.0.1:$port
until_true 60 curl -sf -H 'X-Forwarded-Email: bo@example.com' "$sl/api/v1/proposals"
until_true 60 sh -c "curl -s -H 'X-Forwarded-Email: bo@example.com' '$sl/api/v1/rules' | grep -q '\"LogErrors\"'"
# A backtest is compared with what the ledger's first run replayed from.
until_true 300 sh -c "curl -sf -H 'X-Forwarded-Email: bo@example.com' '$sl/api/v1/runs' | jq -e '[.[] | select(.Kind == \"backfill\" and .Error == \"\")] | length > 0'"

# A person's browser, behind a proxy that names them, as in changes.sh.
propose() { # who, form fields...
  local who=$1 args=()
  shift
  for f in "$@"; do args+=(--data-urlencode "$f"); done
  curl -s -o /dev/null -w '%{redirect_url}' -H "X-Forwarded-Email: $who" -H 'Sec-Fetch-Site: same-origin' "${args[@]}" "$sl/proposals" |
    sed -nE 's|.*/proposals/([0-9]+)$|\1|p'
}
act() { # who, id, approve or undo: the form on the proposal's page
  local key
  key=$(curl -s -H "X-Forwarded-Email: $1" "$sl/proposals/$2" |
    sed -nE "s|.*action=\"/proposals/$2/$3\"><input type=\"hidden\" name=\"key\" value=\"([0-9a-f]+)\".*|\1|p" | head -1)
  [ -n "$key" ] || return 1
  curl -s -o /dev/null -H "X-Forwarded-Email: $1" -H 'Sec-Fetch-Site: same-origin' --data-urlencode "key=$key" --data-urlencode "read=1" "$sl/proposals/$2/$3"
}
proposal() { curl -s -H 'X-Forwarded-Email: ana@example.com' "$sl/api/v1/proposals/$1"; }
state() { proposal "$1" | jq -r '(.proposal // .) | .state'; }
reason() { proposal "$1" | jq -r '(.proposal // .) | .reason // ""'; }
is() { [ "$(state "$1")" = "$2" ]; }
newest() { curl -s -H 'X-Forwarded-Email: ana@example.com' "$sl/api/v1/proposals" | jq '[.proposals[].id] | max'; }

# What lw holds of the shop's errors, minute by minute, for when a backtest
# finds LogErrors never fired.
lw_errors() {
  local now
  now=$(date +%s)
  curl -s -G "${tenant[@]}" "$lw/loki/api/v1/query_range" \
    --data-urlencode 'query=sum(count_over_time({app="shop", level="error"}[1m]))' \
    --data-urlencode "start=$((now - 1200))" --data-urlencode "end=$now" --data-urlencode 'step=60' |
    jq -c '[.data.result[0].values[]? | .[1]]'
}
shop_before=$(lns shop)
id=$(propose bo@example.com rule=LogErrors kind=for for=5m)
# A backtest in which LogErrors never fired can't tell what a longer for
# does, and approving it is held: it is backtested again once more of the
# shop's errors have come, as a person would (the way out of the hold).
if [ "$(proposal "$id" | jq -r '(.proposal // .) | .cant_tell // false')" = true ]; then
  sleep 360
  curl -s -o /dev/null -H 'X-Forwarded-Email: bo@example.com' -H 'Sec-Fetch-Site: same-origin' -X POST "$sl/proposals/$id/backtest"
  until_true 300 sh -c "curl -s -H 'X-Forwarded-Email: ana@example.com' '$sl/api/v1/proposals/$id' | jq -e '((.proposal // .) | .cant_tell // false) == false'" || true
fi
check_line "a Loki ruler's proposal, on its own path" "$(proposal "$id" | jq -r '.path')" '^loki$'
act ana@example.com "$id" approve || {
  # No form to approve it on: say what holds it, and what lw holds.
  echo "no approve form for #$id: $(proposal "$id" | head -c 3000)" >&2
  echo "the shop's errors in lw, a minute each, the last twenty: $(lw_errors)" >&2
  false
}
until_true 90 is "$id" applied || true
check_line "a longer for, applied in Loki" "$(state "$id")" '^applied$'
check_line "the namespace differs by that one line" "$(diff <(echo "$shop_before") <(lns shop) | grep -E '^[<>]' | tr '\n' ' ')" '^< +for: 1m > +for: 5m $'
until_true 60 sh -c "curl -s -H 'X-Scope-OrgID: acme' '$lw/prometheus/api/v1/rules' | jq -e '.data.groups[] | select(.file == \"shop\") | .rules[] | select(.name == \"LogErrors\" and .duration == 300)'" || true
check_line "Loki's ruler loaded it" "$(lloaded shop LogErrors | jq .duration)" '^300$'
act ana@example.com "$id" undo
undo=$(newest)
until_true 90 is "$undo" applied || true
check_line "undone in Loki" "$(state "$id")" '^undone$'
check_line "the namespace as it was, byte for byte" "$(diff <(echo "$shop_before") <(lns shop) | wc -l | tr -d ' ')" '^0$'

# The rule itself changed in Loki between proposing and approving: refused
# as stale, nothing written.
until_true 30 sh -c "curl -s -H 'X-Forwarded-Email: bo@example.com' '$sl/api/v1/proposals?state=applying,approved' | jq -e '.proposals | length == 0'" || true
id=$(propose bo@example.com rule=LogErrors kind=for for=7m)
lns shop/api | sed 's/> 20/> 30/' | lpost shop
act ana@example.com "$id" approve
until_true 90 is "$id" refused || true
check_line "LogErrors changed since: refused as stale" "$(state "$id"): $(reason "$id")" "^refused: the rule changed in Loki's ruler since it was proposed"
check_line "LogErrors's for as Loki has it" "$(lns shop/api | grep -cE '^ +for: 7m')" '^0$'

id=$(propose bo@example.com rule=OtherErrors kind=for for=5m)
check_line "a namespace --changes-in doesn't name is for a person, with why" \
  "$(proposal "$id" | jq -r '.path + ": " + (.evidence.no_path // "")')" \
  "^none: its namespace in Loki's ruler isn't one --changes-in names, as loki:NAMESPACE$"

# A new rule, in LogQL, held to its expectations (a budget, which a rule
# that fires nowhere in the twelve weeks meets), written into Loki's group
# through its API, loaded by Loki's ruler, and undone by deleting it.
until_true 120 sh -c "curl -s -H 'X-Forwarded-Email: bo@example.com' '$sl/proposals/new' | grep -q ': shop, api</option>'"
place=$(curl -s -H 'X-Forwarded-Email: bo@example.com' "$sl/proposals/new" | sed -nE 's|.*<option value="([0-9a-f]+)">[^<]*: shop, api</option>.*|\1|p' | head -1)
added=$'alert: LogErrorsAdded\nexpr: sum(count_over_time({app="shop", level="error"}[1m])) > 5\nfor: 1m\n'
held=$'expectations:\n  - rule: LogErrorsAdded\n    budget:\n      week: 100000\n'
id=$(propose bo@example.com kind=add "place=$place" "rule=$added" "expectations=$held")
check_line "a rule added to Loki's ruler, on its own path" "$(proposal "$id" | jq -r '.path')" '^loki$'
act ana@example.com "$id" approve
until_true 90 is "$id" applied || true
check_line "a rule added, applied in Loki" "$(state "$id")" '^applied$'
check_line "the group holds it beside the others" "$(lns shop/api | grep -cE 'alert: (LogErrorsAdded|LogErrors|LogSlow)$')" '^3$'
until_true 60 sh -c "curl -s -H 'X-Scope-OrgID: acme' '$lw/prometheus/api/v1/rules' | jq -e '.data.groups[] | select(.file == \"shop\") | .rules[] | select(.name == \"LogErrorsAdded\")'" || true
check_line "Loki's ruler loaded it" "$(lloaded shop LogErrorsAdded | jq -r .name)" '^LogErrorsAdded$'
act ana@example.com "$id" undo
undo=$(newest)
until_true 90 is "$undo" applied || true
check_line "a rule added, undone in Loki" "$(state "$id")" '^undone$'
check_line "the group without it" "$(lns shop/api | grep -c LogErrorsAdded)" '^0$'

# A second Grafana, started for this alone, keeps its state history in Loki
# (this Grafana's own is in Prometheus, which is what the checks above read,
# and is left as it is) and is asked for one rule's changes by ruleUID, as
# Lapilli asks for them where a read of every rule's is more than it reads
# at once (Grafana's pkg/services/ngalert/api/api_ruler_history.go:52). Two
# rules on its TestData data source, of different uids, change state every
# ten seconds. Its history is written to this Loki as streams labelled
# from="state-history", orgID, group and the like; no stream selector in
# this script (the ruler's rules, Grafana's rules, the queries above and
# below) names those labels, app or level, so none matches them.
mkdir -p "$work/prov-lh/datasources" "$work/prov-lh/alerting"
printf 'apiVersion: 1\ndatasources:\n  - {name: testdata, type: grafana-testdata-datasource, uid: testdata, access: proxy}\n' >"$work/prov-lh/datasources/ds.yaml"
for r in lh-a lh-b; do
  jq -n --arg u "$r" '{uid: $u, title: $u, condition: "C", noDataState: "OK", execErrState: "Error", for: "0s", labels: {team: "history"},
    data: [{refId: "A", relativeTimeRange: {from: 600, to: 0}, datasourceUid: "testdata",
        model: {refId: "A", scenarioId: "predictable_pulse", pulseWave: {timeStep: 10, onCount: 1, offCount: 1, onValue: 1, offValue: 0}}},
      {refId: "B", datasourceUid: "__expr__", model: {type: "reduce", expression: "A", reducer: "last", refId: "B"}},
      {refId: "C", datasourceUid: "__expr__", model: {type: "threshold", expression: "B", refId: "C", conditions: [{evaluator: {type: "gt", params: [0.5]}}]}}]}'
done | jq -s '{apiVersion: 1, groups: [{orgId: 1, name: "history", folder: "history", interval: "10s", rules: .}]}' >"$work/prov-lh/alerting/rules.json"
docker run -d --name "$p-grafana-lh" --network "$p" -p 127.0.0.1::3000 -e GF_SECURITY_ADMIN_PASSWORD=e2e-admin-pass \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_ENABLED=true -e GF_UNIFIED_ALERTING_STATE_HISTORY_BACKEND=loki \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_LOKI_REMOTE_URL="http://$p-loki:3100" \
  -v "$work/prov-lh:/etc/grafana/provisioning:ro" "$grafana" >/dev/null
lg=http://$(docker port "$p-grafana-lh" 3000/tcp | head -1)
until_true 120 curl -sf "$lg/api/health"
hlines() { # query: the lines of the state history, one JSON each
  curl -sf -u admin:e2e-admin-pass "$lg/api/v1/rules/history?from=$(($(date +%s) - 3600))&to=$(($(date +%s) + 60))&limit=5000$1" |
    jq -c '(.schema.fields | map(.name) | index("line")) as $i | .data.values[$i][]'
}
both() { [ "$(hlines "" | jq -r '.ruleUID' | sort -u | grep -cE '^lh-(a|b)$')" = 2 ]; }
until_true 240 both || true
hlines "" >"$work/history-all" || true
hlines "&ruleUID=lh-a" >"$work/history-one" || true
if [ -s "$work/history-one" ] && [ "$(jq -r '.ruleUID' "$work/history-one" | sort -u)" = "lh-a" ] && [ "$(jq -r '.ruleUID' "$work/history-all" | sort -u | grep -c .)" = 2 ]; then
  echo "ok: Grafana's state history in Loki, asked by ruleUID, holds that rule's changes alone ($(wc -l <"$work/history-one" | tr -d ' ') of $(wc -l <"$work/history-all" | tr -d ' '))"
else
  echo "FAILED: Grafana's state history in Loki by ruleUID=lh-a: $(wc -l <"$work/history-one" | tr -d ' ') lines of $(wc -l <"$work/history-all" | tr -d ' '), rules $(jq -r '.ruleUID' "$work/history-one" | sort -u | tr '\n' ' ')"
  fail=1
fi

if [ "$fail" != 0 ]; then
  echo "--- serve (Loki's ruler)"; tail -30 "$work/serve.log"
  echo "--- Grafana keeping its state history in Loki"; docker logs --tail 30 "$p-grafana-lh" 2>&1 || true
fi
exit $fail
