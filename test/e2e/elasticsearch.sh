#!/usr/bin/env bash
# Grafana's rules on Elasticsearch and OpenSearch, replayed by searching them
# through Grafana's query API and set beside what Grafana fired
# (docs/design/grafanadatasources.md): a real Elasticsearch, a real
# OpenSearch and a real Grafana with its Elasticsearch and OpenSearch plugins
# pinned, keeping its state history in a real Prometheus. Documents go in
# every second, into both, stamped on the second. Every rule's window
# ends 30s before its evaluation, so that what Grafana searched had all been
# indexed, and what a replay reads now is what it read then.
#
# After some minutes, `lapilli verdict --check-replay --grafana-searches` must
# set every firing beside one Grafana had, and `lapilli preflight --queries`
# must say it would search every rule and that each search answers.
#
# Needs Docker, Go, curl and jq. Takes 18 to 25 minutes (MINUTES=6 for
# fewer). Leaves everything up when KEEP is set.
# ELASTICSEARCH_IMAGE, OPENSEARCH_IMAGE, GRAFANA_IMAGE and PROMETHEUS_IMAGE
# run other images than the pinned ones.
# shellcheck disable=SC2016,SC2329 # jq, not the shell's; cleanup runs on EXIT
set -euo pipefail
cd "$(dirname "$0")/../.."
# shellcheck source=test/e2e/missed.sh
. test/e2e/missed.sh

prom=${PROMETHEUS_IMAGE:-prom/prometheus:v3.5.0@sha256:63805ebb8d2b3920190daf1cb14a60871b16fd38bed42b857a3182bc621f4996}
grafana=${GRAFANA_IMAGE:-grafana/grafana:13.3.1@sha256:0615ec4fbd4072004b7d86b46ded63013a74b7d6eb1119273dd89e8fa25c13cf}
elastic=${ELASTICSEARCH_IMAGE:-elasticsearch:8.19.26@sha256:e17c4d0d7220e9097af41c881f49d9fc649af226d8495f0e1083b8dd1bbda2d3}
opensearch=${OPENSEARCH_IMAGE:-opensearchproject/opensearch:3.10.1@sha256:02358b2be62b268a404a54581184d027ac0dfa8f875be15fe4c4fa3f8884f464}
plugins=elasticsearch@12.9.7,grafana-opensearch-datasource@2.34.9
for o in PROMETHEUS_IMAGE GRAFANA_IMAGE ELASTICSEARCH_IMAGE OPENSEARCH_IMAGE; do
  [ -n "${!o:-}" ] || continue
  docker pull -q "${!o}" >/dev/null 2>&1 || true
  echo "$o=${!o} ($(docker image inspect --format '{{index .RepoDigests 0}}' "${!o}" 2>/dev/null || true))"
done
p=${PREFIX:-lapilli-e2e-es} # containers and network: another PREFIX runs beside
minutes=${MINUTES:-10}

work=$(mktemp -d)
pusher=
cleanup() {
  [ -n "$pusher" ] && kill "$pusher" 2>/dev/null || true
  if [ -n "${KEEP:-}" ]; then
    echo "kept: $work, containers $p-*"
    return
  fi
  docker rm -fv "$p-es" "$p-os" "$p-prom" "$p-grafana" >/dev/null 2>&1 || true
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
mkdir -p "$work/prov/datasources" "$work/prov/alerting"

cat >"$work/prov/datasources/ds.yaml" <<YAML
apiVersion: 1
datasources:
  - {name: Prometheus, type: prometheus, uid: prom, url: "http://$p-prom:9090", access: proxy, jsonData: {prometheusType: Prometheus}}
  - {name: Elasticsearch, type: elasticsearch, uid: es, url: "http://$p-es:9200", access: proxy,
     jsonData: {index: "logs-app", timeField: "@timestamp"}}
  - {name: OpenSearch, type: grafana-opensearch-datasource, uid: os, url: "http://$p-os:9200", access: proxy,
     jsonData: {database: "logs-app", timeField: "@timestamp", flavor: opensearch, version: "3.10.1"}}
YAML

# Grafana's rules, as its editor writes them. query: uid, Lucene query,
# metric, bucket aggregations before the date histogram, the histogram's
# interval, and the window's seconds (ending 30s before the evaluation).
query() { # uid, query, metric (JSON), terms (JSON list), interval, from
  jq -nc --arg u "$1" --arg q "$2" --argjson m "$3" --argjson t "$4" --arg i "$5" --argjson f "$6" \
    '{refId: "A", queryType: "", relativeTimeRange: {from: $f, to: 30}, datasourceUid: $u,
      model: {refId: "A", query: $q, timeField: "@timestamp", metrics: [$m],
        bucketAggs: ($t + [{id: "2", type: "date_histogram", field: "@timestamp", settings: {interval: $i}}]),
        intervalMs: 1000, maxDataPoints: 43200}}'
}
count='{"id": "1", "type": "count"}'
avg='{"id": "1", "type": "avg", "field": "latency_ms"}'
p95='{"id": "1", "type": "percentiles", "field": "latency_ms", "settings": {"percents": ["95"]}}'
users='{"id": "1", "type": "cardinality", "field": "user"}'
byservice='[{"id": "3", "type": "terms", "field": "service", "settings": {"size": "10", "order": "desc", "orderBy": "_term"}}]'
step() { jq -nc --arg r "$1" --argjson m "$2" '{refId: $r, datasourceUid: "__expr__", model: ($m + {refId: $r})}'; }
reduce() { step B "{\"type\":\"reduce\",\"expression\":\"A\",\"reducer\":\"$1\"}"; }
threshold() { step C "{\"type\":\"threshold\",\"expression\":\"B\",\"conditions\":[{\"evaluator\":{\"type\":\"gt\",\"params\":[$1]}}]}"; }
rule() { # uid, noDataState, data...
  local uid=$1 nodata=$2
  shift 2
  jq -nc --arg u "$uid" --arg n "$nodata" --slurpfile d <(printf '%s\n' "$@") \
    '{uid: $u, title: $u, condition: "C", noDataState: $n, execErrState: "Error", for: "0s", labels: {team: "logs"}, data: $d}'
}
# The documents (push), each stamped on its second (a window's both ends are
# in it): a line a second of checkout and of cart, status 200,
# latency 100ms; checkout's latency 900ms for 20s of every 2 minutes; two
# errors a second of checkout for 60s of every 3 minutes, each of one of
# seven users; and batch's lines for 100s of every 400s.
{
  for uid in es os; do
    U=$(tr '[:lower:]' '[:upper:]' <<<"${uid:0:1}")${uid:1}
    # The last bucket holds what is left of the window, the one second of
    # its end: a sliver.
    rule "${U}CountLast" OK "$(query "$uid" 'status:500' "$count" '[]' 10s 330)" "$(reduce last)" "$(threshold 1)"
    rule "${U}CountSum" OK "$(query "$uid" 'status:500' "$count" '[]' 10s 330)" "$(reduce sum)" "$(threshold 180)"
    # Buckets without a document are null, which mean leaves out.
    rule "${U}Avg" OK "$(query "$uid" 'service:checkout' "$avg" '[]' 10s 90)" "$(reduce mean)" "$(threshold 190)"
    rule "${U}Terms" OK "$(query "$uid" 'status:500' "$count" "$byservice" auto 330)" "$(reduce sum)" "$(threshold 180)"
    rule "${U}P95" OK "$(query "$uid" 'service:checkout' "$p95" '[]' 10s 90)" "$(reduce max)" "$(threshold 500)"
    rule "${U}Cardinality" OK "$(query "$uid" 'status:500' "$users" '[]' 10s 90)" "$(reduce max)" "$(threshold 5)"
    # No document in the window: Grafana's NoData.
    rule "${U}NoData" NoData "$(query "$uid" 'service:batch' "$count" "$byservice" 10s 90)" "$(reduce sum)" "$(threshold 100000)"
  done
} | jq -s '{apiVersion: 1, groups: [{orgId: 1, name: "logs", folder: "logs", interval: "10s", rules: .}]}' >"$work/prov/alerting/rules.json"

docker network create "$p" >/dev/null
printf 'global: {scrape_interval: 15s}\n' >"$work/prometheus.yml"
docker run -d --name "$p-prom" --network "$p" -p 127.0.0.1::9090 -v "$work/prometheus.yml:/etc/prometheus/prometheus.yml:ro" \
  "$prom" --config.file=/etc/prometheus/prometheus.yml --web.enable-remote-write-receiver >/dev/null
# Single nodes without security, for this script alone; the disk's
# watermarks off, so a runner's full disk doesn't make the index read-only.
docker run -d --name "$p-es" --network "$p" -p 127.0.0.1::9200 -e discovery.type=single-node -e xpack.security.enabled=false \
  -e cluster.routing.allocation.disk.threshold_enabled=false -e 'ES_JAVA_OPTS=-Xms512m -Xmx512m' "$elastic" >/dev/null
docker run -d --name "$p-os" --network "$p" -p 127.0.0.1::9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true \
  -e DISABLE_INSTALL_DEMO_CONFIG=true -e cluster.routing.allocation.disk.threshold_enabled=false \
  -e 'OPENSEARCH_JAVA_OPTS=-Xms512m -Xmx512m' "$opensearch" >/dev/null
pu=http://$(docker port "$p-prom" 9090/tcp | head -1)
es=http://$(docker port "$p-es" 9200/tcp | head -1)
os=http://$(docker port "$p-os" 9200/tcp | head -1)
until_true 120 curl -sf "$pu/-/ready"
for u in "$es" "$os"; do
  until_true 240 curl -sf "$u/_cluster/health?wait_for_status=yellow&timeout=1s"
  curl -sf -o /dev/null -H 'Content-Type: application/json' -X PUT "$u/logs-app" -d '{"mappings": {"properties": {
    "@timestamp": {"type": "date"}, "service": {"type": "keyword"}, "status": {"type": "integer"},
    "latency_ms": {"type": "float"}, "user": {"type": "keyword"}}}}'
done

push() {
  local t0 s
  t0=$(($(date +%s) + 1))
  while :; do
    s=$(date +%s)
    jq -nrc --argjson s "$s" --argjson t0 "$t0" '
      def doc($service; $status; $latency; $user):
        {index: {_index: "logs-app"}},
        {"@timestamp": ($s * 1000), service: $service, status: $status, latency_ms: $latency, user: $user};
      doc("checkout"; 200; (if $s % 120 < 20 then 900 else 100 + $s % 7 end); "u0"),
      doc("cart"; 200; 100; "u0"),
      (if ($s - $t0) % 180 < 60 then doc("checkout"; 500; 100; "u\($s % 7)"), doc("checkout"; 500; 100; "u\(($s + 3) % 7)") else empty end),
      (if ($s - $t0) % 400 < 100 then doc("batch"; 200; 100; "u0") else empty end)' >"$work/bulk"
    for u in "$es" "$os"; do
      curl -s -o /dev/null -H 'Content-Type: application/x-ndjson' -X POST "$u/_bulk" --data-binary "@$work/bulk" || true
    done
    while [ "$(date +%s)" = "$s" ]; do sleep 0.2; done
  done
}
push &
pusher=$!
for u in "$es" "$os"; do
  until_true 60 sh -c "curl -sf '$u/logs-app/_count' | jq -e '.count > 0'"
done
began=$(date +%s)

docker run -d --name "$p-grafana" --network "$p" -p 127.0.0.1::3000 -e GF_SECURITY_ADMIN_PASSWORD=e2e-admin-pass \
  -e GF_PLUGINS_PREINSTALL_SYNC="$plugins" -e GF_PLUGINS_PREINSTALL_AUTO_UPDATE=false \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_ENABLED=true -e GF_UNIFIED_ALERTING_STATE_HISTORY_BACKEND=prometheus \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_PROMETHEUS_TARGET_DATASOURCE_UID=prom \
  -v "$work/prov:/etc/grafana/provisioning:ro" "$grafana" >/dev/null
gf=http://$(docker port "$p-grafana" 3000/tcp | head -1)
until_true 240 curl -sf "$gf/api/health"
missed() { missed_url "$gf" grafana_alerting_schedule_rule_evaluations_missed_total; }

# A Viewer's token reads Grafana's rules and searches through it.
ga=(-u admin:e2e-admin-pass -H 'Content-Type: application/json')
id=$(curl -sf "${ga[@]}" -X POST "$gf/api/serviceaccounts" -d '{"name":"lapilli","role":"Viewer"}' | jq -r .id)
curl -sf "${ga[@]}" -X POST "$gf/api/serviceaccounts/$id/tokens" -d '{"name":"viewer"}' | jq -j .key >"$work/viewer"

# The period begins once every window of its first evaluation has documents
# (six minutes after they began), on a minute, and after Grafana has run.
from=$(((began + 390) / 60 * 60 + 60))
[ "$from" -ge $((($(date +%s) + 120) / 60 * 60 + 60)) ] || from=$((($(date +%s) + 120) / 60 * 60 + 60))
until [ "$(date +%s)" -ge "$from" ]; do sleep 5; done
missed_from=$(missed)
period_from=$(date +%s)
until [ "$(date +%s)" -ge $((from + minutes * 60 + 70)) ]; do sleep 5; done
missed_in=$(missed_delta "$missed_from" "$(missed)")
period_until=$(date +%s)
iso() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ; }
to=$(iso $((from + minutes * 60)))
from=$(iso "$from")
echo "checking $from to $to"

fail=0
searching=(--grafana "$gf" --grafana-token-file "$work/viewer" --grafana-searches 100000 --grafana-searches-per-rule 10000)
out=$("$work/lapilli" verdict --check-replay --json "${searching[@]}" --prometheus "$pu" --from "$from" --to "$to" --step 10s 2>"$work/said")
cat "$work/said"
replayed=$(jq .replayed <<<"$out")
real=$(jq .real <<<"$out")
alike=$(jq .alike <<<"$out")
if [ "$replayed" -gt 0 ] && [ "$replayed" = "$real" ] && [ "$alike" = "$real" ]; then
  echo "ok: $alike of $real firings alike"
else
  echo "FAILED: $replayed replayed, $real real, $alike alike"
  jq -c '.rules[] | select(.alike != .replayed or .alike != .real)' <<<"$out"
  nodata_explain "$out"
  fail=1
fi
for want in 'plugin 12.9.7' 'plugin 2.34.9'; do
  if grep -qF "$want" "$work/said"; then echo "ok: said $want"; else echo "FAILED: $want not said"; fail=1; fi
done
# Every rule that fires is in the check, and none is left out; the NoData
# rules fired as Grafana's did.
for u in Es Os; do
  for name in CountLast CountSum Avg Terms P95 Cardinality NoData; do
    n=$(jq --arg n "$u$name" '[.rules[] | select(.rule == $n and (.unsupported // "") == "" and .alike > 0)] | length' <<<"$out")
    if [ "$n" = 1 ]; then echo "ok: $u$name fired alike"; else
      echo "FAILED: $u$name: $(jq -c --arg n "$u$name" '[.rules[] | select(.rule == $n)]' <<<"$out")"
      fail=1
    fi
  done
done

# A change backtested: the two CountLast thresholds past any count, set beside
# the provisioned file over the same period. The before side fires as a replay
# of Grafana's rules does, the after side not at all, and no rule is left out.
printf 'incidents: []\n' >"$work/none.yaml"
plain=$("$work/lapilli" verdict --json --incidents "$work/none.yaml" "${searching[@]}" --prometheus "$pu" --from "$from" --to "$to" --step 10s)
jq '(.groups[].rules[] | select(.uid == "EsCountLast" or .uid == "OsCountLast") | .data[] | select(.refId == "C") | .model.conditions[0].evaluator.params) = [1000000]' \
  "$work/prov/alerting/rules.json" >"$work/proposed.json"
cmp=$("$work/lapilli" verdict --json --rules "$work/proposed.json" --compare "$work/prov/alerting/rules.json" \
  "${searching[@]}" --prometheus "$pu" --from "$from" --to "$to" --step 10s 2>"$work/said-compare")
cat "$work/said-compare"
for name in EsCountLast OsCountLast; do
  want=$(jq --arg n "$name" '.rules[] | select(.rule == $n) | .firings' <<<"$plain")
  got=$(jq -r --arg n "$name" '.rules[] | select(.rule == $n) | "\(.before.firings) \(.after.firings)"' <<<"$cmp")
  if [ "$got" = "$want 0" ] && [ "$want" -gt 0 ]; then echo "ok: compare $name $got"; else
    echo "FAILED: compare $name: before and after fired $got, the replay $want"
    fail=1
  fi
done
left=$(jq -c '(.unreplayed // [])' <<<"$cmp")
if [ "$left" = "[]" ]; then echo "ok: compare left no rule out"; else echo "FAILED: compare left out $left"; fail=1; fi

# A week (verdict's --since) of rules every 10s: caps past what it asks.
pre=$("$work/lapilli" preflight --json --queries --grafana "$gf" --grafana-token-file "$work/viewer" \
  --grafana-searches 2000000 --grafana-searches-per-rule 100000 --prometheus "$pu" --step 10s || true)
for id in history.grafana queries.grafana; do
  state=$(jq -r --arg i "$id" '.items[] | select(.id == $i) | .state' <<<"$pre")
  if [ "$state" = ok ]; then echo "ok: preflight $id"; else echo "FAILED: preflight $id"; jq -c --arg i "$id" '.items[] | select(.id == $i)' <<<"$pre"; fail=1; fi
done
why=$(jq -r '.items[] | select(.id == "rules.replayable") | .why // ""' <<<"$pre")
if grep -qF 'lapilli serve searches 14 rules' <<<"$why"; then echo "ok: preflight says serve would search all 14 rules"; else echo "FAILED: preflight: $why"; fail=1; fi
if [ "$(jq '.asked.refused // 0' <<<"$pre")" = 0 ]; then echo "ok: preflight sent only what is on its list"; else echo "FAILED: preflight refused a request of its own"; fail=1; fi

missed_say Grafana "$missed_in"
if [ "$fail" != 0 ]; then
  missed_explain Grafana "$missed_in"
  if missed_some "$missed_in"; then missed_ticks "$p-grafana" "$period_from" "$period_until"; fi
  docker logs --tail 40 "$p-grafana" 2>&1 || true
fi
exit $fail
