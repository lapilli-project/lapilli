#!/usr/bin/env bash
# Pull request backtests and changes against a real Gerrit and Prometheus in
# Docker (recipes/backtest/gerrit.sh, recipes/changes/gerrit.sh). A change that slows a rule past an incident
# it caught, held to it (FAIL_MISSED), gets a message on its patch set and a
# vote of -1, which leaves the submit requirement on the label unmet. A new
# patch set that doesn't gets a message of its own, with the same tag, and
# +1, which meets it; run again, it posts nothing more; its vote taken back,
# the requirement is unmet again. Then a longer for, approved in lapilli
# serve, is uploaded for review by the changes recipe, submitted, and read
# as merged.
#
# The label, the access to vote on it and the submit requirement are set up
# as a project's owner would, over the REST API (they end up in
# refs/meta/config). The account that votes is made over the REST API too.
# The first account, the administrator, is made as the web UI's sign-in
# makes it, under the image's DEVELOPMENT_BECOME_ANY_ACCOUNT: that part is
# not documented, and breaks first on an upgrade (admin_session below).
#
# Needs Docker, Go, git, curl and jq. Leaves everything up when KEEP is set.
# GERRIT_IMAGE and PROMETHEUS_IMAGE run others than the pinned ones.
# shellcheck disable=SC2016 # backticks and $ of Markdown and regular expressions, not the shell's
set -euo pipefail
cd "$(dirname "$0")/../.."
repo=$PWD

prom=${PROMETHEUS_IMAGE:-prom/prometheus:v3.5.0@sha256:63805ebb8d2b3920190daf1cb14a60871b16fd38bed42b857a3182bc621f4996}
gerrit=${GERRIT_IMAGE:-gerritcodereview/gerrit:3.14.6-3@sha256:67e155f50dc501cdb6e0cb00799f20a8e86dd32b8d05ce85e4a636708df93aa0}
p=lapilli-e2e-gerrit
port=${PORT:-28280} # serve takes port and port+1

work=$(mktemp -d)
pids=()
cleanup() {
  if [ -n "${KEEP:-}" ]; then
    echo "kept: $work, containers $p-*"
    return
  fi
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  docker rm -fv "$p-gerrit" "$p-prom" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'echo "stopped at line $LINENO: $BASH_COMMAND" >&2' ERR

fail=0
check() { # what, got, want (an extended regexp)
  if grep -qE -- "$3" <<<"$2"; then echo "ok: $1"; else echo "FAILED: $1: got $2, want $3"; fail=1; fi
}
until_true() { # seconds, command...: run it until it succeeds
  local end=$(($(date +%s) + $1))
  shift
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$end" ] || return 1
    sleep 2
  done
}
iso() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ; }

go build -o "$work/lapilli" ./cmd/lapilli
mkdir -p "$work/secrets" "$work/prom"
export GIT_CONFIG_GLOBAL=$work/gitconfig GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0
printf '[user]\n\tname = Admin\n\temail = admin@example.com\n[init]\n\tdefaultBranch = main\n[commit]\n\tgpgsign = false\n' >"$GIT_CONFIG_GLOBAL"

# The image initialises its site on the first start; with the sign-in set
# first, the administrator can be made without a person.
docker run -d --name "$p-gerrit" -p 127.0.0.1::8080 --entrypoint bash "$gerrit" -c \
  'git config -f /var/gerrit/etc/gerrit.config auth.type DEVELOPMENT_BECOME_ANY_ACCOUNT && exec /entrypoint.sh' >/dev/null
# Prometheus scrapes itself every 2s: a minute of history is enough.
printf 'global: {scrape_interval: 2s}\nscrape_configs:\n  - job_name: prometheus\n    static_configs: [{targets: ["localhost:9090"]}]\n' >"$work/prom/prometheus.yml"
docker run -d --name "$p-prom" -p 127.0.0.1::9090 \
  -v "$work/prom/prometheus.yml:/etc/prometheus/prometheus.yml:ro" "$prom" --config.file=/etc/prometheus/prometheus.yml >/dev/null
gu=http://$(docker port "$p-gerrit" 8080/tcp | head -1)
pu=http://$(docker port "$p-prom" 9090/tcp | head -1)
until_true 420 curl -sf "$gu/config/server/version" || { docker logs "$p-gerrit" | tail -50; exit 1; }
until_true 60 curl -sf "$pu/-/ready"
started=$(date +%s)

# admin_session: signs in as the first account, making it where the image's
# initialisation didn't, and gives it a token. The web UI's own requests,
# not a documented API.
jar=$work/secrets/cookies
admin_session() {
  curl -sS -o /dev/null -c "$jar" -b "$jar" "$gu/login/?account_id=1000000"
  grep -q GerritAccount "$jar" 2>/dev/null ||
    curl -sS -o /dev/null -c "$jar" -b "$jar" --data action=create_account "$gu/login/"
  grep -q GerritAccount "$jar"
  curl -sS -o /dev/null -c "$jar" -b "$jar" "$gu/"
  xsrf=$(awk '$6 == "XSRF_TOKEN" { print $7 }' "$jar")
  ui() { curl -sS --fail-with-body -b "$jar" -H "X-Gerrit-Auth: $xsrf" -H 'Content-Type: application/json' "$@"; }
  ui -X PUT "$gu/accounts/self/username" -d '{"username":"admin"}' >/dev/null 2>&1 || true
  ui -X PUT "$gu/accounts/self/emails/admin@example.com" -d '{"preferred":true,"no_confirmation":true}' >/dev/null 2>&1 || true
  ui -X PUT "$gu/accounts/self/tokens/e2e" -d '{"id":"e2e"}' | sed 1d | jq -r .token >"$work/secrets/admin"
}
admin_session
admin_token=$(cat "$work/secrets/admin")
# api METHOD PATH [JSON]: the REST API as the administrator, without the
# )]}' line.
api() {
  local m=$1 path=$2
  shift 2
  curl -sS --fail-with-body -u "admin:$admin_token" -X "$m" "$gu/a/$path" \
    -H 'Content-Type: application/json' ${1:+-d "$1"} | sed 1d
}

# The account that reviews, its group, and the project: the label, who may
# vote on it, and what holds a change to it.
api PUT accounts/lapilli '{"name":"Lapilli","email":"lapilli@example.com"}' >/dev/null
api PUT accounts/lapilli/tokens/e2e '{"id":"e2e"}' | jq -r .token >"$work/secrets/bot"
group=$(api PUT groups/lapilli-ci '{"members":["lapilli"]}' | jq -r .id)
admins=$(api GET groups/Administrators | jq -r .id)
api PUT projects/monitoring '{"create_empty_commit":true,"branches":["main"]}' >/dev/null
api PUT projects/monitoring/labels/Lapilli-Backtest \
  '{"function":"NoBlock","default_value":0,"values":{"-1":"The backtest failed the change, or could not judge it"," 0":"No backtest of this patch set","+1":"Backtested"}}' >/dev/null
api PUT projects/monitoring/submit_requirements/Lapilli-Backtest \
  '{"name":"Lapilli-Backtest","submittability_expression":"label:Lapilli-Backtest=MAX AND -label:Lapilli-Backtest=MIN","applicability_expression":"-branch:refs/meta/config"}' >/dev/null
api POST projects/monitoring/access "$(jq -n --arg g "${group//%3A/:}" --arg a "${admins//%3A/:}" '{add: {"refs/heads/*": {permissions: {
  "label-Lapilli-Backtest": {label: "Lapilli-Backtest", rules: {($g): {action: "ALLOW", min: -1, max: 1}}},
  "push": {rules: {($a): {action: "ALLOW"}}}}}}}')" >/dev/null

rules() { # for
  cat <<EOF
groups:
  - name: shop
    rules:
      # Fires all the time here: a scrape always takes some time.
      - alert: ScrapeSlow
        expr: scrape_duration_seconds{job="prometheus"} > 0.000001
        for: $1
        labels:
          severity: page
EOF
}

# A minute of history, for ScrapeSlow's 20s to fire in.
sleep 60
to=$(date +%s)

# The token may hold / or +: as a URL's password, percent-encoded.
authed=${gu/http:\/\//http://admin:$(jq -rn --arg t "$admin_token" '$t | @uri')@}/a/monitoring
git clone -q "$authed" "$work/seed"
mkdir -p "$work/seed/alerts"
rules 20s >"$work/seed/alerts/shop.yaml"
printf 'incidents:\n  - id: INC-1\n    title: Scrapes slow\n    start: %s\n    end: %s\n' "$(iso "$started")" "$(iso "$to")" >"$work/seed/incidents.yaml"
git -C "$work/seed" add -A
git -C "$work/seed" commit -qm rules
git -C "$work/seed" push -q origin HEAD:refs/heads/main

# The change: its Change-Id says which one a push is a patch set of.
change_id=I$(printf 'e2e slower' | git -C "$work/seed" hash-object --stdin | cut -c1-40)
rules 1h >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits an hour" -m "Change-Id: $change_id"
git -C "$work/seed" push -q origin HEAD:refs/for/main
n=$(api GET "changes/?q=project:monitoring+change:$change_id" | jq -r '.[0]._number')
check "the change is made" "$n" '^[0-9]+$'

# backtest PATCHSET [NAME=VALUE...]: checks the patch set out as a CI job
# does, and runs the recipe there; the job's log on stderr.
backtest() {
  local ps=$1 ref
  shift
  ref=refs/changes/$(printf '%02d' $((n % 100)))/$n/$ps
  rm -rf "$work/ci"
  git clone -q "$gu/monitoring" "$work/ci"
  git -C "$work/ci" fetch -q origin "$ref"
  git -C "$work/ci" checkout -q --detach FETCH_HEAD
  (cd "$work/ci" && env PR="$n" PATCHSET="$ps" GERRIT_URL="$gu" GERRIT_PROJECT=monitoring GERRIT_USER=lapilli \
    GERRIT_TOKEN_FILE="$work/secrets/bot" GERRIT_LABEL=Lapilli-Backtest STATUS=true \
    LAPILLI="$work/lapilli" PATHS=alerts "$@" \
    sh "$repo/recipes/backtest/gerrit.sh" --prometheus "$pu" --from "$(iso "$started")" --to "$(iso "$to")" --step 5s --tz UTC)
}
change() { api GET "changes/$n?o=SUBMIT_REQUIREMENTS&o=DETAILED_LABELS&o=DETAILED_ACCOUNTS"; }
requirement() { change | jq -r '.submit_requirements[] | select(.name == "Lapilli-Backtest") | .status'; }
vote() { change | jq -r '[.labels["Lapilli-Backtest"].all[]? | select(.username == "lapilli") | .value // 0][0] // 0'; }
messages() { api GET "changes/$n/messages"; }
reports() { messages | jq '[.[] | select(.tag == "autogenerated:lapilli-backtest-default" and (.message | contains("[//]: # (lapilli-backtest default)")))]'; }

check "unmet before any backtest" "$(requirement)" '^UNSATISFIED$'

if backtest 1 INCIDENTS=incidents.yaml FAIL_MISSED=1 2>"$work/run1.log"; then
  echo "FAILED: held to INC-1, the job passed"
  fail=1
fi
cat "$work/run1.log"
check "one report, on patch set 1" "$(reports | jq -r 'map(._revision_number | tostring) | join(",")')" '^1$'
check "it says which incident" "$(reports | jq -r '.[0].message')" '`INC-1`'
check "the vote, -1" "$(vote)" '^-1$'
check "unmet at -1" "$(requirement)" '^UNSATISFIED$'

# A patch set that keeps the incident caught.
rules 25s >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qa --amend --no-edit
git -C "$work/seed" push -q origin HEAD:refs/for/main
backtest 2 INCIDENTS=incidents.yaml FAIL_MISSED=1 2>"$work/run2.log" || { cat "$work/run2.log"; exit 1; }
cat "$work/run2.log"
check "a report of its own on patch set 2, the same tag" "$(reports | jq -r 'map(._revision_number | tostring) | join(",")')" '^1,2$'
check "the vote, +1" "$(vote)" '^1$'
check "met at +1" "$(requirement)" '^SATISFIED$'

backtest 2 INCIDENTS=incidents.yaml FAIL_MISSED=1 2>"$work/run3.log" || { cat "$work/run3.log"; exit 1; }
cat "$work/run3.log"
check "the same report isn't posted again" "$(cat "$work/run3.log")" 'patch set 2 has this report already: none posted'
check "still two reports" "$(reports | jq -r length)" '^2$'
check "met again" "$(requirement)" '^SATISFIED$'

# The vote taken back, as a run does while it runs: unmet.
curl -sS --fail-with-body -u "lapilli:$(cat "$work/secrets/bot")" -X POST -H 'Content-Type: application/json' \
  "$gu/a/changes/$n/revisions/current/reviewers/self/votes/Lapilli-Backtest/delete" -d '{"notify":"NONE"}' >/dev/null
check "unmet once the vote is deleted" "$(requirement)" '^UNSATISFIED$'

# A change approved in lapilli serve: recipes/changes/gerrit.sh uploads it
# as the account, which pushes to refs/for/main with git's credentials.
git clone -q "$authed" "$work/checkout"
head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$work/secrets/changes"
until_true 400 sh -c "curl -sf '$pu/api/v1/query' --data-urlencode 'query=count_over_time(scrape_duration_seconds{job=\"prometheus\"}[10m]) >= 90' | jq -e '.data.result | length > 0'"
"$work/lapilli" serve --user-header X-Forwarded-Email --editors '*' --admins ana@example.com --approvers ana@example.com \
  --backfill 2h --settle 1m --watch 10s --prometheus "$pu" --rules "$work/checkout/alerts" --ledger "$work/ledger" \
  --listen "127.0.0.1:$port" --jobs-listen "127.0.0.1:$((port + 1))" \
  --changes --changes-recipe-token-file "$work/secrets/changes" >"$work/serve.log" 2>&1 &
pids+=($!)
sv=http://127.0.0.1:$port
until_true 60 curl -sf -H 'X-Forwarded-Email: bo@example.com' "$sv/api/v1/proposals"
until_true 300 sh -c "curl -sf -H 'X-Forwarded-Email: bo@example.com' '$sv/api/v1/runs' | jq -e '[.[] | select(.Kind == \"backfill\" and .Error == \"\")] | length > 0'"
proposal() { curl -s -H 'X-Forwarded-Email: ana@example.com' "$sv/api/v1/proposals/$id" | jq -r "(.proposal // .) | .$1 // \"\""; }
is() { [ "$(proposal state)" = "$1" ]; }
id=$(curl -s -o /dev/null -w '%{redirect_url}' -H 'X-Forwarded-Email: bo@example.com' -H 'Sec-Fetch-Site: same-origin' \
  --data-urlencode rule=ScrapeSlow --data-urlencode kind=for --data-urlencode for=40s "$sv/proposals" |
  sed -nE 's|.*/proposals/([0-9]+)$|\1|p')
check "a person proposes a longer for" "$id" '^[0-9]+$'
key=$(curl -s -H 'X-Forwarded-Email: ana@example.com' "$sv/proposals/$id" |
  sed -nE "s|.*action=\"/proposals/$id/approve\"><input type=\"hidden\" name=\"key\" value=\"([0-9a-f]+)\".*|\1|p" | head -1)
curl -s -o /dev/null -H 'X-Forwarded-Email: ana@example.com' -H 'Sec-Fetch-Site: same-origin' \
  --data-urlencode "key=$key" --data-urlencode read=1 "$sv/proposals/$id/approve"
until_true 60 is ready || { cat "$work/serve.log"; echo "the proposal is $(proposal state): $(proposal reason)"; exit 1; }

mkdir -p "$work/bot"
printf '%s\n' "${gu/http:\/\//http://lapilli:$(jq -rn --arg t "$(cat "$work/secrets/bot")" '$t | @uri')@}" >"$work/bot/credentials"
printf '[credential]\n\thelper = store --file=%s\n[commit]\n\tgpgsign = false\n' "$work/bot/credentials" >"$work/bot/gitconfig"
recipe() { # as a CI job holding the account's credentials runs it
  env -i PATH="$PATH" HOME="$work/bot" GIT_CONFIG_GLOBAL="$work/bot/gitconfig" GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0 \
    LAPILLI_URL="http://127.0.0.1:$((port + 1))" LAPILLI_TOKEN_FILE="$work/secrets/changes" \
    CLONE="$gu/a/monitoring" RULES_PATHS=alerts GIT_EMAIL=lapilli@example.com \
    GERRIT_URL="$gu" GERRIT_PROJECT=monitoring GERRIT_USER=lapilli GERRIT_TOKEN_FILE="$work/secrets/bot" \
    sh "$repo/recipes/changes/gerrit.sh" 2>&1
}
said=$(recipe) || { echo "$said"; exit 1; }
echo "$said"
check "uploaded for review" "$(proposal state)" '^opened$'
c=$(proposal link)
c=${c##*/}
check "the change, the account's, into main, its patch set the proposal's" \
  "$(api GET "changes/$c?o=DETAILED_ACCOUNTS" | jq -r '.owner.username + " " + .branch + " " + .status')" '^lapilli main NEW$'
check "no branch of Lapilli's was made" "$(git ls-remote --heads "$gu/monitoring" 'lapilli/*')" '^$'
said=$(recipe) || { echo "$said"; exit 1; }
check "run again, one change" "$(api GET "changes/?q=project:monitoring+owner:lapilli" | jq length)" '^1$'

# Submitted: a reviewer's +2 and the account's vote on the label.
api POST "changes/$c/revisions/current/review" '{"labels":{"Code-Review":2}}' >/dev/null
curl -sS --fail-with-body -u "lapilli:$(cat "$work/secrets/bot")" -X POST -H 'Content-Type: application/json' \
  "$gu/a/changes/$c/revisions/current/review" -d '{"labels":{"Lapilli-Backtest":1}}' >/dev/null
api POST "changes/$c/submit" '{}' >/dev/null
said=$(recipe) || { echo "$said"; exit 1; }
git -C "$work/checkout" pull -q
until_true 60 is applied || true
check "merged, and Lapilli told" "$(proposal state)" '^(merged|applied)$'
check "the rule waits longer" "$(grep -c 'for: 40s' "$work/checkout/alerts/shop.yaml")" '^1$'

# What the documentation leaves open, printed for a person: whether a vote
# alone makes a message, and what a review's message starts with.
echo "--- the change's messages"
messages | jq -r '.[] | "\(._revision_number) \(.tag // "-") \(.message | split("\n") | map(select(. != "")) | .[0:2] | join(" / "))"'

if [ "$fail" != 0 ]; then
  docker logs "$p-gerrit" 2>&1 | tail -40
  exit 1
fi
echo "all passed"
