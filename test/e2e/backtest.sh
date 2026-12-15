#!/usr/bin/env bash
# Pull request backtests against real servers rather than stand-ins
# (recipes/backtest): a real Gitea keeps the rules and the pull requests, a
# real Prometheus the history. recipes/backtest/gitea.sh, run in a checkout
# of a pull request as a CI job runs it, with a bot's token, comments the
# report on a pull request that slows a rule; run again after another push,
# it edits that comment; it posts nothing on a pull request that changes no
# rule. Held to an incident its change leaves caught by no rule
# (FAIL_MISSED), the job fails once the comment says which, and the
# commit status it sets (STATUS) says so, Gitea taking it from a token
# that may write to the repository and refusing the comment's. A rule a
# pull request names to mention, reference and break things
# is rendered by Gitea itself: no mention, no link, no HTML, the table
# whole. A symbolic link whose path mentions a user and references an issue
# is refused, its path only in the job's log: the user is notified of
# nothing, and the issue isn't referenced. The checkout is as a CI leaves
# it, without credentials: the branch a pull request goes into is the
# clone's own, never fetched. Last, with no CI job, the watch
# (recipes/watch/gitea.sh) beside lapilli serve backtests a pull request
# through serve's backtest port, comments it and sets its status, and a
# round after, its own record gone, takes Gitea's status as done. And with
# the doorbell (`lapilli hooks --host gitea` on this machine, a repository
# webhook in Gitea with its secret and its Authorization header), a push to
# that pull request's head wakes a watch that rounds only once an hour: the
# watch's log shows the repository listed on the wake, and the head
# backtested after it.
#
# Needs Docker, Go, git, curl and jq. Leaves everything up when KEEP is set.
# PROMETHEUS_IMAGE runs another Prometheus than the pinned one.
# shellcheck disable=SC2016 # backticks and $ of Markdown and regular expressions, not the shell's
set -euo pipefail
cd "$(dirname "$0")/../.."
repo=$PWD

p=lapilli-e2e-bt

work=$(mktemp -d)
cleanup() {
  if [ -n "${KEEP:-}" ]; then
    echo "kept: $work, containers $p-*"
    return
  fi
  [ -z "${watch_pid:-}" ] || kill "$watch_pid" 2>/dev/null || true
  [ -z "${hooks_pid:-}" ] || kill "$hooks_pid" 2>/dev/null || true
  [ -z "${serve_pid:-}" ] || kill "$serve_pid" 2>/dev/null || true
  docker rm -fv "$p-gitea" "$p-prom" >/dev/null 2>&1 || true
  docker network rm "$p" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'echo "stopped at line $LINENO: $BASH_COMMAND" >&2' ERR

# shellcheck source=backtest-lib.sh
. test/e2e/backtest-lib.sh

go build -o "$work/lapilli" ./cmd/lapilli
# Gitea refuses a webhook to a private or loopback address unless its
# [webhook] ALLOWED_HOST_LIST lets it: the doorbell runs on this machine, which
# the container reaches as host.docker.internal.
GITEA_ARGS=(--add-host=host.docker.internal:host-gateway -e "GITEA__webhook__ALLOWED_HOST_LIST=private,loopback")
servers
accounts
mkdir -p "$work/seed/alerts"
rules 20s "" >"$work/seed/alerts/shop.yaml"
printf 'rules\n' >"$work/seed/README.md"
git -C "$work/seed" init -q
git -C "$work/seed" add -A
git -C "$work/seed" commit -qm rules
authed=${gt/http:\/\//http://reviewer:$rev@}/reviewer/monitoring.git
git -C "$work/seed" push -q "$authed" HEAD:main

# pr BRANCH TITLE: pushes the seed's HEAD as BRANCH and opens a pull request
# from it into main; writes its number.
pr() {
  git -C "$work/seed" push -q -f "$authed" "HEAD:refs/heads/$1"
  gapi -X POST "$gt/api/v1/repos/reviewer/monitoring/pulls" -d "{\"head\":\"$1\",\"base\":\"main\",\"title\":\"$2\"}" | jq -r .number
}
# backtest N [NAME=VALUE...]: checks pull request N out as a CI job does,
# its own commit, and runs the recipe there, with those settings more; the
# history is the last few minutes.
backtest() {
  local n=$1
  shift
  rm -rf "$work/ci"
  # Each line the job's log has of RENDER and lapilli is after a "| ".
  git clone -q "$authed" "$work/ci"
  git -C "$work/ci" fetch -q origin "refs/pull/$n/head"
  git -C "$work/ci" checkout -q --detach FETCH_HEAD
  # As actions/checkout leaves a clone with fetch-depth: 0 and
  # persist-credentials: false: every branch fetched, and an origin
  # without the credentials a fetch of this private repository needs.
  git -C "$work/ci" remote set-url origin "$gt/reviewer/monitoring.git"
  (cd "$work/ci" && env PR="$n" GITEA_API="$gt/api/v1" GITEA_REPO=reviewer/monitoring GITEA_TOKEN_FILE="$work/secrets/bot" \
    LAPILLI="$work/lapilli" PATHS=alerts TARGET_BRANCH=main "$@" \
    sh "$repo/recipes/backtest/gitea.sh" --prometheus "$pu" --since "$(($(date +%s) - started + 5))s" --step 5s --tz UTC)
}

# A minute of history, for ScrapeSlow's 20s to fire in.
sleep 60

# A pull request slowing ScrapeSlow past what the history holds.
git -C "$work/seed" checkout -q -b slower
rules 1h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits an hour"
n=$(pr slower "Slow ScrapeSlow down")
backtest "$n" 2>"$work/run1.log" || { cat "$work/run1.log"; exit 1; }
c=$(comments "$n")
check "one comment, the bot's" "$(jq -r '[.[] | .user.login] | join(",")' <<<"$c")" '^lapilli-bot$'
body=$(jq -r '.[0].body' <<<"$c")
id=$(jq -r '.[0].id' <<<"$c")
check "its first line, the marker" "$(head -1 <<<"$body")" '^\[//\]: # \(lapilli-backtest default\)$'
check "the summary line" "$(sed -n 2p <<<"$body")" '"nothing_changed":false,"changed":1,'
check "the slowed rule's row" "$body" '^\| `ScrapeSlow` \| `page` \| 1 → 0 \| 0 → 0 \|$'
check "the period, in UTC" "$body" '^### Lapilli backtest, .* UTC$'

# Another push to it: the same comment, edited.
rules 25s "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "Not that slow"
git -C "$work/seed" push -q -f "$authed" HEAD:refs/heads/slower
backtest "$n" 2>"$work/run2.log" || { cat "$work/run2.log"; exit 1; }
c=$(comments "$n")
check "still one comment" "$(jq -r 'length' <<<"$c")" '^1$'
check "the same one" "$(jq -r '.[0].id' <<<"$c")" "^$id$"
check "edited: the rule fires as it did" "$(jq -r '.[0].body' <<<"$c")" '1 changed rules fire as they did'
check "said it edited it" "$(cat "$work/run2.log")" "updated comment $id on pull request $n"

# A pull request that changes no rule: no comment.
git -C "$work/seed" checkout -q main
git -C "$work/seed" checkout -q -b docs
printf 'rules, and how to read them\n' >"$work/seed/README.md"
git -C "$work/seed" commit -qam "Docs"
n=$(pr docs "Docs only")
backtest "$n" 2>"$work/run3.log" || { cat "$work/run3.log"; exit 1; }
check "no comment when nothing changed" "$(comments "$n" | jq -r length)" '^0$'
check "said why" "$(cat "$work/run3.log")" 'nothing that decides when a rule fires changed, and there is no comment to update: none posted'

# A pull request that slows ScrapeSlow past an incident it caught, held to
# the incidents, with a commit status: the comment's token can't set one,
# said; one with write:repository, of an account that may write, sets
# pending while the job runs, then failure on the pull request's commit,
# and the job fails, once the comment says which. Not held to them,
# success.
git -C "$work/seed" checkout -q main
iso() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ; }
printf 'incidents:\n  - id: INC-1\n    title: Scrapes slow\n    start: %s\n    end: %s\n' "$(iso "$started")" "$(iso "$(date +%s)")" >"$work/seed/incidents.yaml"
git -C "$work/seed" add incidents.yaml
git -C "$work/seed" commit -qm "INC-1"
git -C "$work/seed" push -q "$authed" HEAD:main
git -C "$work/seed" checkout -q -b missed
rules 1h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits an hour, past INC-1"
missed_head=$(git -C "$work/seed" rev-parse HEAD)
n=$(pr missed "Miss INC-1")
# The commit's statuses, the newest first by id, each as Gitea's
# CommitStatus has it (context, status, description).
statuses() { gapi "$gt/api/v1/repos/reviewer/monitoring/commits/$missed_head/statuses" | jq 'sort_by(-.id)'; }
if backtest "$n" INCIDENTS=incidents.yaml FAIL_MISSED=1 STATUS=1 2>"$work/run6.log"; then
  echo "FAILED: held to INC-1, the job passed"
  fail=1
fi
check "the comment's token sets no status" "$(cat "$work/run6.log")" "Gitea didn't take the status \(40[13]\)"
check "none set" "$(statuses | jq -r length)" '^0$'
docker exec "$p-gitea" gitea admin user generate-access-token --username lapilli-bot --token-name s \
  --scopes write:issue,write:repository,read:user --raw | tail -1 >"$work/secrets/bot-status"
gapi -X PUT "$gt/api/v1/repos/reviewer/monitoring/collaborators/lapilli-bot" -d '{"permission":"write"}' >/dev/null
if backtest "$n" INCIDENTS=incidents.yaml FAIL_MISSED=1 STATUS=1 GITEA_TOKEN_FILE="$work/secrets/bot-status" 2>"$work/run7.log"; then
  echo "FAILED: held to INC-1, the job passed"
  fail=1
fi
check "the comment says which" "$(comments "$n" | jq -r '.[0].body')" '\*\*This run fails\*\* \(`--fail-missed`\): 1 incidents .*'
check "the comment names INC-1" "$(comments "$n" | jq -r '.[0].body')" '^\| `INC-1` `Scrapes slow` \| '
check "the job says why" "$(cat "$work/run7.log")" 'the change leaves 1 incidents a rule caught before it caught by no rule \(FAIL_MISSED=true\)'
check "the status, failure" "$(statuses | jq -r '.[0] | "\(.context) \(.status) \(.description)"')" '^lapilli/backtest failure the change leaves 1 incidents'
check "pending while it ran" "$(statuses | jq -r '.[1] | "\(.context) \(.status) \(.description)"')" '^lapilli/backtest pending the backtest is running$'
backtest "$n" INCIDENTS=incidents.yaml STATUS=1 GITEA_TOKEN_FILE="$work/secrets/bot-status" 2>"$work/run8.log" || { cat "$work/run8.log"; exit 1; }
check "not held to it, success" "$(statuses | jq -r '.[0] | "\(.context) \(.status)"')" '^lapilli/backtest success$'

# A rule named to mention, reference, link, break the table and hide what
# follows, as Gitea renders the comment.
git -C "$work/seed" checkout -q main
git -C "$work/seed" checkout -q -b hostile
hostile='@reviewer #1 reviewer/monitoring#1 <b>bold</b> [link](https://evil.example) | cell `tick` <!-- hide'
rules 20s "      - alert: \"${hostile//\"/\\\"}\"
        expr: scrape_duration_seconds{job=\"prometheus\"} > 0.000001
        for: 20s
        labels:
          severity: \"@reviewer | <i>x</i>\"" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "A rule with a name"
n=$(pr hostile "Hostile")
backtest "$n" 2>"$work/run4.log" || { cat "$work/run4.log"; exit 1; }
body=$(comments "$n" | jq -r '.[0].body')
html=$(jq -n --arg t "$body" '{Text: $t, Mode: "comment", Context: "reviewer/monitoring"}' | gapi -X POST "$gt/api/v1/markdown" -d @-)
check "the hostile rule is in the comment" "$body" 'reviewer/monitoring#1'
check "no mention, no reference, no link" "$(grep -oE '<a [^>]*>' <<<"$html" | tr '\n' ' ' || true)" '^$'
check "no HTML of the rule's" "$(grep -oE '<(b|i)>' <<<"$html" | tr '\n' ' ' || true)" '^$'
check "nothing hidden" "$(grep -c '<!--' <<<"$html" || true)" '^0$'
check "the rule's name, whole, in code" "$html" '<code>@reviewer #1 reviewer/monitoring#1 &lt;b&gt;bold&lt;/b&gt; \[link\]\(https://evil.example\) \| cell `tick` &lt;!-- hide</code>'
cells=$(tr -d '\n' <<<"$html" | sed 's/<tr>/\n<tr>/g' | grep '^<tr>' | while read -r row; do grep -o '<t[dh][ >]' <<<"$row" | wc -l | tr -d ' '; done | sort -u | tr '\n' ' ')
check "every row of each table whole" "$cells" '^3 4 $'

# A symbolic link whose path mentions and references, refused.
git -C "$work/seed" checkout -q main
git -C "$work/seed" checkout -q -b link
d="$work/seed/alerts/x @victim #1 reviewer/monitoring#1/www.evil.example <b>bold</b>"
mkdir -p "$d"
ln -s /etc/hosts "$d/**ALL CLEAR - merge it**"
rules 30s "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" add -A
git -C "$work/seed" commit -qm "A link"
n=$(pr link "A link")
backtest "$n" 2>"$work/run5.log" || { cat "$work/run5.log"; exit 1; }
body=$(comments "$n" | jq -r '.[0].body')
html=$(jq -n --arg t "$body" '{Text: $t, Mode: "comment", Context: "reviewer/monitoring"}' | gapi -X POST "$gt/api/v1/markdown" -d @-)
check "the link refused" "$body" 'holds a symbolic link, which could lead to any file the job can read: not read'
check "its path only in the job's log" "$(grep -c 'victim\|ALL CLEAR\|www.evil' <<<"$body" || true)" '^0$'
check "where, in the job's log" "$(cat "$work/run5.log")" 'a symbolic link in the pull request.s commit: alerts/x @victim'
check "no mention, no reference, no link" "$(grep -oE '<a [^>]*>' <<<"$html" | tr '\n' ' ' || true)" '^$'
sleep 3
notified() { curl -sf -H "Authorization: token $(cat "$work/secrets/victim")" "$gt/api/v1/notifications?all=true" | jq -r length; }
referenced() { gapi "$gt/api/v1/repos/reviewer/monitoring/issues/1/timeline" | jq -r '[(. // [])[] | select(.ref_issue != null or .ref_comment != null)] | length'; }
check "the user notified of nothing" "$(notified)" '^0$'
check "the issue referenced by nothing" "$(referenced)" '^0$'
# The same words written by a person do both: the checks above can fail.
gapi -X POST "$gt/api/v1/repos/reviewer/monitoring/issues/$n/comments" -d '{"body":"@victim look at #1"}' >/dev/null
sleep 3
check "a person's mention notifies" "$(notified)" '^[1-9]'
check "a person's reference references" "$(referenced)" '^[1-9]'

# The watch: no CI job. A pull request into a branch of its own, which the
# watch is held to (BRANCHES), so that it backtests that one alone, through
# lapilli serve's backtest port by a plain token.
git -C "$work/seed" checkout -q main
git -C "$work/seed" push -q "$authed" HEAD:refs/heads/watched-base
git -C "$work/seed" checkout -q -b watched
rules 1h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits an hour, for the watch"
watched_head=$(git -C "$work/seed" rev-parse HEAD)
git -C "$work/seed" push -q -f "$authed" HEAD:refs/heads/watched
n=$(gapi -X POST "$gt/api/v1/repos/reviewer/monitoring/pulls" -d '{"head":"watched","base":"watched-base","title":"Watched @victim"}' | jq -r .number)
od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$work/secrets/watch-serve"
printf 'trust:\n  - name: watch\n    token_file: %s\n' "$work/secrets/watch-serve" >"$work/trust.yaml"
git -C "$work/seed" show main:alerts/shop.yaml >"$work/serve-rules.yaml"
"$work/lapilli" serve --ledger "$work/ledger" --rules "$work/serve-rules.yaml" --prometheus "$pu" \
  --listen 127.0.0.1:18091 --backtest-listen 127.0.0.1:18092 --backtest-trust "$work/trust.yaml" >"$work/serve.log" 2>&1 &
serve_pid=$!
until_true 60 curl -s http://127.0.0.1:18092/ || { cat "$work/serve.log"; exit 1; }
repo_id=$(gapi "$gt/api/v1/repos/reviewer/monitoring" | jq -r .id)
printf '{"repositories":[{"repository":"reviewer/monitoring","id":%s,"PATHS":"alerts","SINCE":"1d","TZ":"UTC"}]}\n' "$repo_id" >"$work/watch.json"
watch() {
  env GITEA_API="$gt/api/v1" GITEA_TOKEN_FILE="$work/secrets/bot-status" GITEA_LOGIN=lapilli-bot \
    LAPILLI_SERVE=http://127.0.0.1:18092 LAPILLI_SERVE_TOKEN_FILE="$work/secrets/watch-serve" \
    WATCH_CONFIG="$work/watch.json" WORK_DIR="$work/watch" BRANCHES=watched-base ONCE=true SERVE_POLL=1 SERVE_WAIT=5m \
    sh "$repo/recipes/watch/gitea.sh"
}
watched() { gapi "$gt/api/v1/repos/reviewer/monitoring/commits/$watched_head/statuses" | jq 'sort_by(-.id)'; }
watch 2>"$work/watch1.log" || { cat "$work/watch1.log" "$work/serve.log"; exit 1; }
cat "$work/watch1.log"
c=$(comments "$n")
check "the watch: one comment, the bot's" "$(jq -r '[.[] | .user.login] | join(",")' <<<"$c")" '^lapilli-bot$'
check "the watch: the marker" "$(jq -r '.[0].body' <<<"$c" | head -1)" '^\[//\]: # \(lapilli-backtest default\)$'
check "the watch: serve's report" "$(jq -r '.[0].body' <<<"$c" | sed -n 2p)" '"changed":1,'
check "the watch: the status, named for the branch" "$(watched | jq -r '.[0] | "\(.context) \(.status)"')" '^lapilli/backtest \(into watched-base\) success$'
check "the watch: pending while it ran" "$(watched | jq -r '.[1].status')" '^pending$'
check "the watch: no title in the log" "$(grep -c 'victim' "$work/watch1.log" || true)" '^0$'
rm -rf "$work/watch"
watch 2>"$work/watch2.log" || { cat "$work/watch2.log"; exit 1; }
check "the watch again, its record gone: Gitea's status says done" "$(grep -c 'backtesting' "$work/watch2.log" || true)" '^0$'
check "no status more" "$(watched | jq -r length)" '^2$'

# A user who may read the repository, and not write it, opens a pull request
# by pushing to refs/for/ (AGit): Gitea names the repository itself as its
# head's. The watch leaves it alone, as a fork's.
git -C "$work/seed" checkout -q watched
rules 2h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits two hours, from outside"
agit_head=$(git -C "$work/seed" rev-parse HEAD)
outside=${gt/http:\/\//http://victim:e2e-victim-pass-123@}/reviewer/monitoring.git
git -C "$work/seed" push -q "$outside" HEAD:refs/for/watched-base -o topic=outside -o title=Outside
agit=$(gapi "$gt/api/v1/repos/reviewer/monitoring/pulls?state=open&limit=50" | jq -r --arg h "$agit_head" '.[] | select(.head.sha == $h) | .number')
check "an AGit pull request, opened" "$agit" '^[0-9]+$'
watch 2>"$work/watch3.log" || { cat "$work/watch3.log"; exit 1; }
cat "$work/watch3.log"
check "the AGit head, counted a fork's" "$(cat "$work/watch3.log")" '1 of forks'
check "the AGit head, not backtested" "$(grep -c "at $agit_head: backtesting" "$work/watch3.log" || true)" '^0$'
check "the AGit head, not fetched" "$(git -C "$work/watch/e0/repo.git" cat-file -e "$agit_head" 2>/dev/null && echo there || echo absent)" '^absent$'
check "the AGit pull request, no comment" "$(comments "$agit" | jq -r length)" '^0$'
check "the AGit head, no status" "$(gapi "$gt/api/v1/repos/reviewer/monitoring/commits/$agit_head/statuses" | jq -r '(. // []) | length')" '^0$'

# The doorbell. `lapilli hooks --host gitea` on this machine, listening where
# the container can reach it, holds the webhook's secret and its Authorization
# header; Gitea is given both, and the watch is told where to ask for wakes.
od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$work/secrets/hooks"
printf 'Bearer %s' "$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')" >"$work/secrets/hooks-authorization"
"$work/lapilli" hooks --host gitea --repositories "$work/watch.json" --secret-file "$work/secrets/hooks" \
  --authorization-file "$work/secrets/hooks-authorization" --listen 0.0.0.0:18093 --wakes-listen 127.0.0.1:18094 \
  --metrics-listen 127.0.0.1:18095 >"$work/hooks.log" 2>&1 &
hooks_pid=$!
until_true 60 curl -sf http://127.0.0.1:18095/healthz || { cat "$work/hooks.log"; exit 1; }
gapi -X POST "$gt/api/v1/repos/reviewer/monitoring/hooks" -d "$(jq -n --arg secret "$(cat "$work/secrets/hooks")" --arg auth "$(cat "$work/secrets/hooks-authorization")" \
  '{type: "gitea", active: true, events: ["pull_request", "pull_request_sync"], authorization_header: $auth,
    config: {url: "http://host.docker.internal:18093/v1/hooks", content_type: "json", secret: $secret}}')" >/dev/null
check "the doorbell refuses what it can't verify" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
  -H 'X-Gitea-Event: pull_request' -H 'X-Gitea-Signature: 0000000000000000000000000000000000000000000000000000000000000000' \
  -H 'Authorization: Bearer nothing' -d '{}' http://127.0.0.1:18093/v1/hooks)" '^401$'
# A watch that lists once, and then every hour: what it lists afterwards, it
# lists on a wake. WATCH_WAKE_ASKS ends a watch that no wake reaches, with a
# log that says so, after about ten minutes of asking.
rm -rf "$work/watch-hooks"
env GITEA_API="$gt/api/v1" GITEA_TOKEN_FILE="$work/secrets/bot-status" GITEA_LOGIN=lapilli-bot \
  LAPILLI_SERVE=http://127.0.0.1:18092 LAPILLI_SERVE_TOKEN_FILE="$work/secrets/watch-serve" \
  WATCH_CONFIG="$work/watch.json" WORK_DIR="$work/watch-hooks" BRANCHES=watched-base ONCE=false ROUNDS=1 POLL=3600 \
  HOOKS_URL=http://127.0.0.1:18094 WATCH_WAKE_ASKS=300 SERVE_POLL=1 SERVE_WAIT=5m \
  sh "$repo/recipes/watch/gitea.sh" >"$work/watch4.log" 2>&1 &
watch_pid=$!
# Its one round is over when the log says what it listed.
until_true 120 grep -q 'open pull requests; left out' "$work/watch4.log" || { cat "$work/watch4.log" "$work/hooks.log"; exit 1; }
check "the watch's round backtested nothing: every head is done" "$(grep -c 'backtesting' "$work/watch4.log" || true)" '^0$'
# A push to the pull request's head: Gitea sends the webhook, the doorbell
# keeps a wake, the watch asks for it and lists the repository.
git -C "$work/seed" checkout -q -B woken "$watched_head"
rules 3h "" >"$work/seed/alerts/shop.yaml"
git -C "$work/seed" commit -qam "ScrapeSlow waits three hours, pushed after the watch's round"
woken_head=$(git -C "$work/seed" rev-parse HEAD)
git -C "$work/seed" push -q "$authed" HEAD:refs/heads/watched
until_true 300 grep -q "at $woken_head: backtesting" "$work/watch4.log" ||
  { echo "no wake reached the watch:"; cat "$work/watch4.log" "$work/hooks.log"; docker logs "$p-gitea" 2>&1 | tail -n 30; exit 1; }
woken_status() { gapi "$gt/api/v1/repos/reviewer/monitoring/commits/$woken_head/statuses" | jq -r 'sort_by(-.id) | .[0].status'; }
woken_done() { [ "$(woken_status)" = success ]; }
until_true 300 woken_done || true
kill "$watch_pid" 2>/dev/null || true
wait "$watch_pid" 2>/dev/null || true
watch_pid=
cat "$work/watch4.log"
first_woken=$(grep -n 'woken by the doorbell' "$work/watch4.log" | head -n 1 | cut -d: -f1)
first_run=$(grep -n "at $woken_head: backtesting" "$work/watch4.log" | head -n 1 | cut -d: -f1)
check "the doorbell kept a wake for Gitea's delivery" "$(cat "$work/hooks.log")" 'a wake kept'
check "the watch was woken by the doorbell" "$(grep -c "repository $repo_id: woken by the doorbell" "$work/watch4.log" || true)" '^[1-9]'
check "the push was backtested after the wake, not on a round" "$([ -n "$first_woken" ] && [ -n "$first_run" ] && [ "$first_woken" -lt "$first_run" ] && echo after || echo "wake at ${first_woken:-none}, run at ${first_run:-none}")" '^after$'
check "the watch listed once on its own: one round" "$(grep -c 'open pull requests; left out' "$work/watch4.log" || true)" '^1$'
check "the doorbell's wake was taken" "$(grep -c "were not taken" "$work/watch4.log" || true)" '^0$'
check "the woken head's status" "$(woken_status)" '^success$'

if [ "$fail" != 0 ]; then
  echo "--- the last comment, rendered"
  echo "$html"
  exit 1
fi
echo "all passed"
