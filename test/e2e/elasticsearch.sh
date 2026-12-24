#!/usr/bin/env bash
# Grafana's rules on Elasticsearch and OpenSearch, replayed by searching them
# through Grafana's query API and set beside what Grafana fired
# (docs/design/grafanadatasources.md): a real Elasticsearch, a real
# OpenSearch and a real Grafana with its Elasticsearch and OpenSearch plugins
# pinned, keeping its state history itself, where lapilli serve copies it from,
# and in a real Prometheus. Documents go in every second, into both, stamped on
# the second. Every rule's window ends 30s before its evaluation, so that what
# Grafana searched had all been indexed, and what a replay reads now is what it
# read then.
#
# After some minutes, `lapilli verdict --check-replay --grafana-searches` must
# set every firing beside one Grafana had, and `lapilli preflight --queries`
# must say it would search every rule and that each search answers. Then
# `lapilli serve --grafana-searches` runs on the same rules: its run searches
# nothing, and a proposed threshold, a sweep, an incident's backtest and a pull
# request's do, the replay of a rule as it is firing as often as Grafana's
# history says it did. Last, a longer "for" is proposed for a rule made
# through Grafana's API, approved by another, backtested again by searching
# and written to Grafana.
#
# Needs Docker, Go, curl and jq. Takes 20 to 32 minutes (MINUTES=6 for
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
port=${PORT:-18170}         # lapilli serve's, and the next, its backtest port
minutes=${MINUTES:-10}

work=$(mktemp -d)
pusher=
served=
cleanup() {
  [ -n "$served" ] && kill "$served" 2>/dev/null || true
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
  -e GF_PLUGINS_LOG_BACKEND_REQUESTS=true \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_ENABLED=true -e GF_UNIFIED_ALERTING_STATE_HISTORY_BACKEND=multiple \
  -e GF_UNIFIED_ALERTING_STATE_HISTORY_PRIMARY=annotations -e GF_UNIFIED_ALERTING_STATE_HISTORY_SECONDARIES=prometheus \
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
  --grafana-searches 2000000 --grafana-searches-per-rule 100000 \
  --grafana-searches-time 60s --prometheus "$pu" --step 10s || true)
for id in history.grafana queries.grafana; do
  state=$(jq -r --arg i "$id" '.items[] | select(.id == $i) | .state' <<<"$pre")
  if [ "$state" = ok ]; then echo "ok: preflight $id"; else echo "FAILED: preflight $id"; jq -c --arg i "$id" '.items[] | select(.id == $i)' <<<"$pre"; fail=1; fi
done
why=$(jq -r '.items[] | select(.id == "rules.replayable") | .why // ""' <<<"$pre")
if grep -qF 'lapilli serve searches 14 rules' <<<"$why"; then echo "ok: preflight says serve would search all 14 rules"; else echo "FAILED: preflight: $why"; fail=1; fi
if [ "$(jq '.asked.refused // 0' <<<"$pre")" = 0 ]; then echo "ok: preflight sent only what is on its list"; else echo "FAILED: preflight refused a request of its own"; fail=1; fi

# lapilli serve, its first run over the last hour, the least it takes: from
# before the documents and Grafana began. A step of the rules' interval, so
# that the replay is held to every evaluation Grafana made.
check() { # what, got, want (an extended regexp)
  if grep -qE -- "$3" <<<"$2"; then echo "ok: serve: $1"; else echo "FAILED: serve: $1: got $(tail -c 1500 <<<"$2"), want $3"; fail=1; fi
}
# A service account is logged by its login, sa-1-NAME.
searches() { # those lapilli asked of the two data sources, as Grafana logs them
  docker logs "$p-grafana" 2>&1 | grep -F 'Plugin Request Completed' | grep -E 'pluginId=(elasticsearch|grafana-opensearch-datasource)' | grep -cE 'uname=(sa-([0-9]+-)?)?lapilli( |$)' || true
}
od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$work/pull-token"
printf 'trust:\n  - name: pulls\n    token_file: %s\n' "$work/pull-token" >"$work/trust.yaml"
# What serve writes an approved change with, at the end.
id=$(curl -sf "${ga[@]}" -X POST "$gf/api/serviceaccounts" -d '{"name":"lapilli-write","role":"Admin"}' | jq -r .id)
curl -sf "${ga[@]}" -X POST "$gf/api/serviceaccounts/$id/tokens" -d '{"name":"write"}' | jq -j .key >"$work/write"
sleep 5 # what was asked above is in Grafana's log
before=$(searches)
"$work/lapilli" serve --user-header X-Forwarded-Email --editors '*' --admins ana@example.com --tz UTC \
  --backfill 1h --settle 1m --step 10s --prometheus "$pu" "${searching[@]}" --grafana-searches-time 60s --changes \
  --changes-grafana-token-file "$work/write" --watch 10s --ledger "$work/ledger" --listen "127.0.0.1:$port" \
  --backtest-listen "127.0.0.1:$((port + 1))" --backtest-trust "$work/trust.yaml" >"$work/serve.log" 2>&1 &
served=$!
su=http://127.0.0.1:$port
bt=http://127.0.0.1:$((port + 1))
as=(-H 'X-Forwarded-Email: ana@example.com' -H 'Sec-Fetch-Site: same-origin')
until_true 60 curl -sf "${as[@]}" "$su/api/v1/proposals" || { cat "$work/serve.log"; exit 1; }
until_true 300 sh -c "curl -sf -H 'X-Forwarded-Email: ana@example.com' '$su/api/v1/runs' | jq -e '[.[] | select(.Kind == \"backfill\" and .Error == \"\")] | length > 0'" ||
  { cat "$work/serve.log"; exit 1; }
# The history's copy follows the first run.
until_true 120 sh -c "curl -sf -H 'X-Forwarded-Email: ana@example.com' '$su/api/v1/sources' | grep -q '\"grafana\"'" || true
sleep 5
check "its run searched nothing" "$(($(searches) - before))" '^0$'

for name in EsCountLast OsCountLast; do
  page=$(curl -s "${as[@]}" "$su/rules/$name?tab=change")
  bound=$(grep -oE 'name="bound" value="[0-9]+"' <<<"$page" | head -1 | grep -oE '[0-9]+' || true)
  id=$(curl -s -o "$work/refused.html" -w '%{redirect_url}' "${as[@]}" --data-urlencode "rule=$name" --data-urlencode kind=threshold \
    --data-urlencode "bound=${bound:-0}" --data-urlencode value=1000000 "$su/proposals" | sed -nE 's|.*/proposals/([0-9]+)$|\1|p')
  if [ -z "$id" ]; then
    echo "FAILED: serve: $name: no proposal: $(sed -e 's/<[^>]*>//g' "$work/refused.html" | grep -v '^ *$' | head -c 1500)"
    fail=1
    continue
  fi
  got=$(curl -s "${as[@]}" "$su/api/v1/proposals/$id" | jq -c '[.. | objects | select(has("searched")) | {from, to, before: .before.firings, after: .after.firings, searched}][0]')
  # Over the backtest's own period, which began before Grafana did: as many
  # as lapilli verdict replays, and as many as Grafana's history has.
  real=$("$work/lapilli" verdict --check-replay --json "${searching[@]}" --prometheus "$pu" --rule "$name" \
    --from "$(jq -r .from <<<"$got")" --to "$(jq -r .to <<<"$got")" --step 10s 2>/dev/null | jq -c "[.rules[] | select(.rule == \"$name\") | {replayed, real}][0]")
  if jq -e --argjson w "${real:-null}" '.before > 0 and .after == 0 and .searched.replayed_firings == .before and .before == $w.replayed
    and .searched.history_firings == $w.real and $w.real > 0' <<<"$got" >/dev/null; then
    echo "ok: serve: a threshold proposed for $name: $got"
  else
    echo "FAILED: serve: a threshold proposed for $name: $got, lapilli verdict $real"
    fail=1
  fi
done

check "a sweep searches, and says both counts" "$(curl -s "${as[@]}" -X POST "$su/rules/EsCountSum/sweep" | sed -e 's/<[^>]*>//g' | tr '\n' ' ')" \
  "the replay of the rule as it is: ([1-9][0-9]*); Grafana(&#39;|')s history: [1-9][0-9]*\\."

# An incident in the middle of the period: every rule is searched, or says that
# the 60s there are for all of them ran out; none that it can't be.
mid=$(($(date +%s) - 60 - minutes * 30))
curl -sf -o /dev/null "${as[@]}" -H 'Content-Type: application/json' -X POST "$su/api/v1/incidents" \
  -d "{\"id\": \"INC-1\", \"title\": \"Errors\", \"start\": \"$(iso "$mid")\", \"end\": \"$(iso $((mid + 120)))\"}"
got=$(curl -s "${as[@]}" -X POST "$su/incidents/INC-1/backtest" | sed -e 's/<[^>]*>//g' | tr '\n' ' ')
n=$(sed -nE "s/.*Rules searched through Grafana(&#39;|')s query API: ([0-9]+)\\..*/\\2/p" <<<"$got")
late=$({ grep -o 'not finished before the timeout' <<<"$got" || true; } | wc -l)
if [ "${n:-0}" -gt 0 ] && [ $((n + late)) = 14 ]; then
  echo "ok: serve: an incident's backtest searched $n rules, and the time ran out for $((late))"
else
  echo "FAILED: serve: an incident's backtest: ${n:-0} rules searched, $((late)) out of time, of 14: $(tail -c 3000 <<<"$got")"
  fail=1
fi

# A pull request's: the thresholds above are backtested, and a query no rule
# in effect asks is neither searched nor answered.
backtest() { # the file proposed: the finished backtest
  local got id key
  got=$(jq -n --rawfile b "$work/prov/alerting/rules.json" --rawfile a "$1" --arg c "$(od -An -N20 -tx1 /dev/urandom | tr -d ' \n')" \
    '{before: [{path: "rules.json", content: $b}], after: [{path: "rules.json", content: $a}], days: 1, tz: "UTC", commit: $c}' |
    curl -s -H "Authorization: Bearer $(cat "$work/pull-token")" -H 'Content-Type: application/json' -d @- "$bt/v1/backtests")
  id=$(jq -r '.id // ""' <<<"$got")
  key=$(jq -r '.key // ""' <<<"$got")
  if [ -z "$id" ]; then
    echo "$got"
    return
  fi
  for _ in $(seq 150); do
    got=$(curl -s -H "Authorization: Bearer $key" "$bt/v1/backtests/$id")
    case $(jq -r '.state // ""' <<<"$got") in waiting | running) sleep 2 ;; *) break ;; esac
  done
  echo "$got"
}
got=$(backtest "$work/proposed.json")
for name in EsCountLast OsCountLast; do
  check "a pull request's threshold for $name" \
    "$(jq -c --arg n "$name" 'if .report then [.report.rules[] | select(.rule == $n) | .before.firings > 0, .after.firings] else . end' <<<"$got")" '^\[true,0\]$'
done
jq '(.groups[].rules[] | select(.uid == "EsCountLast") | .data[] | select(.refId == "A") | .model.query) = "service:cart"' \
  "$work/prov/alerting/rules.json" >"$work/other.json"
sleep 5
before=$(searches)
got=$(backtest "$work/other.json")
check "a pull request's query no rule asks is left out" "$(jq -r '.markdown // tojson' <<<"$got")" "query isn(&#39;|')t one a rule in effect asks"
sleep 5
check "and isn't searched" "$(($(searches) - before))" '^0$'

# An approved change is backtested again, by searching, before it is written
# to Grafana. The file's rules can't be written through the API, so one is
# made through it, EsCountLast's query under its own name, after all that
# counts the 14 above.
curl -sf "${ga[@]}" -X POST "$gf/api/folders" -d '{"uid":"written","title":"written"}' >/dev/null
uid=$(jq '.groups[0].rules[] | select(.uid == "EsCountLast") |
  {folderUID: "written", ruleGroup: "written", title: "EsWritten", condition, data, noDataState, execErrState, for, labels}' \
  "$work/prov/alerting/rules.json" |
  curl -sf "${ga[@]}" -H 'X-Disable-Provenance: true' -X POST "$gf/api/v1/provisioning/alert-rules" -d @- | jq -r .uid)
# Evaluated every 10s, as the others are.
group=$gf/api/v1/provisioning/folder/written/rule-groups/written
curl -sf "${ga[@]}" "$group" | jq '.interval = 10' |
  curl -sf "${ga[@]}" -H 'X-Disable-Provenance: true' -X PUT "$group" -d @- >/dev/null
written() { curl -sf "${ga[@]}" "$gf/api/v1/provisioning/alert-rules/$uid"; }
was=$(written)
bo=(-H 'X-Forwarded-Email: bo@example.com' -H 'Sec-Fetch-Site: same-origin')
listed() { curl -sf "${as[@]}" "$su/api/v1/rules" | grep -q EsWritten; }
id=
proposed() { # fails while serve is comparing something else
  id=$(curl -s -o "$work/refused.html" -w '%{redirect_url}' "${bo[@]}" --data-urlencode rule=EsWritten --data-urlencode kind=for \
    --data-urlencode for=20s "$su/proposals" | sed -nE 's|.*/proposals/([0-9]+)$|\1|p')
  [ -n "$id" ]
}
at() { curl -s "${as[@]}" "$su/api/v1/proposals/$id" | jq -r "(.proposal // .) | .$1 // \"\""; }
applied() { [ "$(at state)" = applied ]; }
until_true 60 listed || echo "serve hasn't read EsWritten"
if until_true 60 proposed; then
  key=$(curl -s "${as[@]}" "$su/proposals/$id" |
    sed -nE "s|.*action=\"/proposals/$id/approve\"><input type=\"hidden\" name=\"key\" value=\"([0-9a-f]+)\".*|\1|p" | head -1)
  sleep 5 # what proposing asked is in Grafana's log
  before=$(searches)
  curl -s -o /dev/null "${as[@]}" --data-urlencode "key=$key" --data-urlencode read=1 "$su/proposals/$id/approve"
  until_true 60 applied || true
  sleep 5
  check "a longer for approved is applied" "$(at state) $(at reason)" '^applied'
  check "backtested again by searching" "$(($(searches) - before))" '^[1-9][0-9]*$'
  now=$(written)
  check "written to Grafana" "$(jq -r .for <<<"$now")" '^20s$'
  check "with nothing else changed" "$(diff <(jq -S 'del(.for, .updated)' <<<"$was") <(jq -S 'del(.for, .updated)' <<<"$now") || true)" '^$'
else
  echo "FAILED: serve: EsWritten: no proposal: $(sed -e 's/<[^>]*>//g' "$work/refused.html" 2>/dev/null | grep -v '^ *$' | head -c 1500)"
  fail=1
fi
if [ "$fail" != 0 ]; then tail -40 "$work/serve.log"; fi

missed_say Grafana "$missed_in"
if [ "$fail" != 0 ]; then
  missed_explain Grafana "$missed_in"
  if missed_some "$missed_in"; then missed_ticks "$p-grafana" "$period_from" "$period_until"; fi
  docker logs --tail 40 "$p-grafana" 2>&1 || true
fi
exit $fail
