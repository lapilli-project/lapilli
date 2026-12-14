#!/usr/bin/env bash
# Pull request backtests on a real Jenkins (recipes/backtest/ci/jenkins):
# a multibranch job from the Gitea plugin's source runs the template's
# Jenkinsfile on a pull request, with the merge strategy, which builds
# Jenkins' merge with the pull request's head for its first parent. The
# comment on Gitea is of the pull request's change alone: a rule main
# changed since the branch parted isn't in it. A second push edits the
# comment; a second job, the template without TARGET_BRANCH, compares the
# same commits with what the recipe takes from Jenkins' variables; a fork's
# pull request is skipped, with no comment. Jenkins runs
# unsecured on loopback, on the host's network, for the length of this job.
#
# Needs Docker on Linux (host networking), Go, git, curl and jq. Leaves
# everything up when KEEP is set.
# shellcheck disable=SC2016 # backticks and $ of Markdown and Groovy, not the shell's
set -euo pipefail
cd "$(dirname "$0")/../.."

p=lapilli-e2e-btj
image=$p-jenkins:local

work=$(mktemp -d)
cleanup() {
  if [ -n "${KEEP:-}" ]; then
    echo "kept: $work, containers $p-*"
    return
  fi
  docker rm -fv "$p-gitea" "$p-prom" "$p-jenkins" >/dev/null 2>&1 || true
  docker network rm "$p" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'echo "stopped at line $LINENO: $BASH_COMMAND" >&2; docker logs --tail 80 "$p-jenkins" >&2 || true' ERR

# Jenkins, on the host's network, reaches Gitea at the same loopback address
# the plugin clones from.
export GITEA_PUBLISH=127.0.0.1:3000:3000
GITEA_ARGS=(-e GITEA__server__ROOT_URL=http://127.0.0.1:3000/)
jenkins=http://127.0.0.1:18080
# shellcheck source=backtest-lib.sh
. test/e2e/backtest-lib.sh

CGO_ENABLED=0 go build -o "$work/lapilli" ./cmd/lapilli
docker build -q -t "$image" test/e2e/jenkins >/dev/null
servers
accounts
docker exec "$p-gitea" gitea admin user create --username forker --password e2e-forker-pass-123 \
  --email forker@example.com --must-change-password=false >/dev/null
docker exec "$p-gitea" gitea admin user generate-access-token --username forker --token-name f \
  --scopes write:repository,write:issue --raw | tail -1 >"$work/secrets/forker"
gapi -X PUT "$gt/api/v1/repos/reviewer/monitoring/collaborators/forker" -d '{"permission":"read"}' >/dev/null

# other FOR: a rule file of main's own, which no pull request touches.
other() {
  printf 'groups:\n  - name: other\n    rules:\n      - alert: OtherSlow\n        expr: scrape_duration_seconds{job="prometheus"} > 0.000001\n        for: %s\n        labels:\n          severity: page\n' "$1"
}
# The repository: the rules, incidents (none), the recipes as a repository
# keeps them, and the template's Jenkinsfile with this test's addresses, and
# a period the few minutes of history hold.
mkdir -p "$work/seed/alerts" "$work/seed/ci/backtest"
rules 20s "" >"$work/seed/alerts/shop.yaml"
other 20s >"$work/seed/alerts/other.yaml"
printf 'incidents: []\n' >"$work/seed/incidents.yaml"
cp recipes/backtest/lib.sh recipes/backtest/safe-path.sh recipes/backtest/gitea.sh "$work/seed/ci/backtest/"
sed -e "s#https://git.example.com/api/v1#$gt/api/v1#" -e "s#example/monitoring#reviewer/monitoring#" \
  -e "s#https://prometheus.example.com#$pu#" -e 's#--since 14d#--since 10m --step 5s --tz UTC#' \
  recipes/backtest/ci/jenkins/Jenkinsfile >"$work/seed/Jenkinsfile"
for want in "$gt/api/v1" reviewer/monitoring "$pu" '--since 10m'; do
  grep -qF -- "$want" "$work/seed/Jenkinsfile" || { echo "FAILED: the Jenkinsfile's example values weren't replaced: $want"; exit 1; }
done
# The same without the target the template gives, for the second job: the
# recipe takes CHANGE_TARGET itself. Its comment has a KEY of its own, and
# it prints the parents of the merge it builds.
sed -e 's#TARGET_BRANCH="\$CHANGE_TARGET" /bin/sh#git log -1 --format="merged: %P" \&\& KEY=own /bin/sh#' \
  "$work/seed/Jenkinsfile" >"$work/seed/Jenkinsfile.own"
if ! grep -qF 'KEY=own /bin/sh ci/backtest/gitea.sh' "$work/seed/Jenkinsfile.own" || grep -q 'TARGET_BRANCH=' "$work/seed/Jenkinsfile.own"; then
  echo "FAILED: the second job's Jenkinsfile still gives the target"
  exit 1
fi
git -C "$work/seed" init -q
git -C "$work/seed" add -A
git -C "$work/seed" commit -qm rules
rev=$(cat "$work/secrets/rev")
authed=${gt/http:\/\//http://reviewer:$rev@}/reviewer/monitoring.git
git -C "$work/seed" push -q "$authed" HEAD:main

# A pull request slowing ScrapeSlow; then main changes a rule of its own,
# which the comment must not list.
git -C "$work/seed" checkout -q -b slower
rules 1h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits an hour"
git -C "$work/seed" push -q "$authed" HEAD:refs/heads/slower
n=$(gapi -X POST "$gt/api/v1/repos/reviewer/monitoring/pulls" -d '{"head":"slower","base":"main","title":"Slow ScrapeSlow down"}' | jq -r .number)
git -C "$work/seed" checkout -q main
other 25s >"$work/seed/alerts/other.yaml"
git -C "$work/seed" commit -qam "Main moves on"
git -C "$work/seed" push -q "$authed" HEAD:main

# A minute of history, for ScrapeSlow's 20s to fire in.
while [ "$(date +%s)" -lt $((started + 60)) ]; do sleep 2; done

mkdir -p "$work/run"
cp test/e2e/jenkins/casc.yaml "$work/run/casc.yaml"
tr -d '\n' <"$work/secrets/bot" >"$work/run/bot"
tr -d '\n' <"$work/secrets/rev" >"$work/run/rev"
# Readable by Jenkins' user in the container; the job is thrown away.
chmod 755 "$work/run" "$work/lapilli"
chmod 644 "$work/run"/*
docker run -d --name "$p-jenkins" --network host \
  -e JAVA_OPTS="-Djenkins.install.runSetupWizard=false -Xmx768m" \
  -e JENKINS_OPTS="--httpListenAddress=127.0.0.1 --httpPort=18080" \
  -e CASC_JENKINS_CONFIG=/run/e2e/casc.yaml \
  -v "$work/run:/run/e2e:ro" -v "$work/lapilli:/usr/local/bin/lapilli:ro" "$image" >/dev/null

# tries TIMES COMMAND...: run it until it succeeds, TIMES at most, 2s apart.
tries() {
  local i=$1
  shift
  until "$@" >/dev/null 2>&1; do
    i=$((i - 1))
    [ "$i" -gt 0 ] || return 1
    sleep 2
  done
}
jar=$work/cookies
tries 150 curl -sf "$jenkins/crumbIssuer/api/json"
# jpost PATH [curl args]: a POST with the crumb the session needs.
jpost() {
  local path=$1 crumb
  shift
  crumb=$(curl -sf -c "$jar" -b "$jar" "$jenkins/crumbIssuer/api/json" | jq -r '.crumbRequestField + ":" + .crumb')
  curl -sf -c "$jar" -b "$jar" -H "$crumb" -X POST "$@" "$jenkins$path"
}
jpost "/createItem?name=monitoring" -H 'Content-Type: application/xml' --data-binary @test/e2e/jenkins/job.xml >/dev/null
# scan: the multibranch job looks for pull requests and new commits.
scan() { jpost /job/monitoring/build >/dev/null; }
# build PR NUMBER [JOB]: waits for the pull request's build NUMBER of JOB
# (monitoring) to end, and writes its result; its log goes to $work/console.
build() {
  local top=${3:-monitoring}
  local job=$jenkins/job/$top/job/PR-$1/$2
  # shellcheck disable=SC2329 # run by tries
  finished() { curl -sf "$job/api/json" | jq -e '.building == false and .result != null'; }
  if ! tries 150 finished; then
    echo "FAILED: build $2 of PR-$1 of $top didn't end" >&2
    curl -s "$jenkins/job/$top/indexing/consoleText" >&2 || true
    return 1
  fi
  curl -sf "$job/consoleText" >"$work/console"
  curl -sf "$job/api/json" | jq -r .result
}

scan
result=$(build "$n" 1)
check "the build of the pull request succeeds" "$result" '^SUCCESS$'
log=$(cat "$work/console")
# The template gives the target (TARGET_BRANCH), and the recipe says so;
# the commits are Jenkins' merge and main as it is now.
check "Jenkins said what it took" "$log" "^gitea\.sh: Jenkins: pull request $n, the target as the job gives it$"
main=$(git -C "$work/seed" rev-parse main)
compared="^gitea\.sh: the rules of [0-9a-f]{40}, beside those of $main$"
check "the merge beside main" "$log" "$compared"
c=$(comments "$n")
check "one comment, the bot's" "$(jq -r '[.[] | .user.login] | join(",")' <<<"$c")" '^lapilli-bot$'
body=$(jq -r '.[0].body' <<<"$c")
id=$(jq -r '.[0].id' <<<"$c")
check "the slowed rule's row" "$body" '^\| `ScrapeSlow` \| `page` \| 1 → 0 \| 0 → 0 \|$'
check "one rule changed, main's not among them" "$(sed -n 2p <<<"$body")" '"nothing_changed":false,"changed":1,'
check "main's rule isn't listed" "$(grep -c 'OtherSlow' <<<"$body" || true)" '^0$'

# Another push: the same comment, edited.
git -C "$work/seed" checkout -q slower
rules 25s "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "Not that slow"
git -C "$work/seed" push -q -f "$authed" HEAD:refs/heads/slower
scan
check "the second build succeeds" "$(build "$n" 2)" '^SUCCESS$'
c=$(comments "$n")
check "still one comment" "$(jq -r 'length' <<<"$c")" '^1$'
check "the same one" "$(jq -r '.[0].id' <<<"$c")" "^$id$"
check "edited: the rule fires as it did" "$(jq -r '.[0].body' <<<"$c")" '1 changed rules fire as they did'

# The second job, on the same head and main: with no TARGET_BRANCH the
# recipe takes Jenkins' CHANGE_TARGET and compares from where they parted.
head=$(git -C "$work/seed" rev-parse slower)
sed 's#<scriptPath>Jenkinsfile</scriptPath>#<scriptPath>Jenkinsfile.own</scriptPath>#' test/e2e/jenkins/job.xml >"$work/own.xml"
grep -qF '<scriptPath>Jenkinsfile.own</scriptPath>' "$work/own.xml"
jpost "/createItem?name=own" -H 'Content-Type: application/xml' --data-binary "@$work/own.xml" >/dev/null
jpost /job/own/build >/dev/null
check "the second job's build succeeds" "$(build "$n" 1 own)" '^SUCCESS$'
log=$(cat "$work/console")
check "the target taken from Jenkins" "$log" "^gitea\.sh: Jenkins: pull request $n into main, compared from where they parted$"
check "the merge of the same head and main" "$log" "^merged: $head $main$"
check "the merge beside main, again" "$log" "$compared"
check "the same finding in its own comment" "$(comments "$n" | jq -r '.[] | select(.body | startswith("[//]: # (lapilli-backtest own)")) | .body')" \
  '1 changed rules fire as they did'

# A fork's pull request: skipped, with no comment.
forker=$(cat "$work/secrets/forker")
curl -sf -H "Authorization: token $forker" -H 'Content-Type: application/json' -X POST "$gt/api/v1/repos/reviewer/monitoring/forks" -d '{}' >/dev/null
forked=${gt/http:\/\//http://forker:$forker@}/forker/monitoring.git
git -C "$work/seed" checkout -q main
git -C "$work/seed" checkout -q -b fromfork
rules 1h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "From a fork"
tries 30 git -C "$work/seed" push -q "$forked" HEAD:refs/heads/fromfork
m=$(curl -sf -H "Authorization: token $forker" -H 'Content-Type: application/json' -X POST "$gt/api/v1/repos/reviewer/monitoring/pulls" \
  -d '{"head":"forker:fromfork","base":"main","title":"From a fork"}' | jq -r .number)
scan
check "the fork's build succeeds" "$(build "$m" 1)" '^SUCCESS$'
check "the backtest skipped for a fork" "$(cat "$work/console")" 'Stage "Backtest the alert rules" skipped due to when conditional'
check "no comment on it" "$(comments "$m" | jq -r length)" '^0$'

if [ "$fail" != 0 ]; then
  echo "--- the last console"
  cat "$work/console"
  exit 1
fi
echo "all passed"
