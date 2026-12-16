#!/bin/sh
# Watches the open pull requests of repositories on GitHub and backtests
# each head it hasn't, with recipes/backtest/github.sh, through lapilli
# serve (see lib.sh for the rest, and README.md). No CI job is needed.
#
#   GITHUB_APP_CLIENT_ID        a GitHub App's client id, and
#   GITHUB_APP_INSTALLATION_ID  its installation's id, and
#   GITHUB_APP_KEY_FILE         a file holding its private key (PEM): the
#                               watch signs a JWT with it (openssl) and asks
#                               for an installation token of the configured
#                               repositories alone, Contents read, Pull
#                               requests write and Commit statuses write,
#                               kept an hour at most; or
#   GITHUB_TOKEN_FILE           a file holding a token that may read, list
#                               and comment on pull requests and set commit
#                               statuses, read for each request
#   GITHUB_LOGIN                the account the token is: an App's SLUG[bot]
#   GITHUB_API                  default https://api.github.com; a GitHub
#                               Enterprise server's https://HOST/api/v3
#   GITHUB_URL                  where git fetches from (default
#                               https://github.com, or the API's host)
#
# Each repository of WATCH_CONFIG names "repository", OWNER/REPO, and "id",
# its numeric id, and, to set a merge queue's groups their status too,
# "QUEUES": branch names, separated by spaces, whose queues are asked (GitHub's
# GraphQL for each entry's base, the REST refs for its head), with the App's
# Merge queues: Read (merge_queues: read) among its permissions.
#
#   LAPILLI_SERVE=http://lapilli-backtest.monitoring.svc:8084 \
#   LAPILLI_SERVE_TOKEN_FILE=/run/secrets/serve WATCH_CONFIG=/etc/watch/repositories.json \
#   GITHUB_APP_CLIENT_ID=Iv23li... GITHUB_APP_INSTALLATION_ID=12345678 \
#   GITHUB_APP_KEY_FILE=/run/secrets/app.pem GITHUB_LOGIN='lapilli-watch[bot]' ./github.sh
recipe=watch/github.sh
# Where this file is, by builtins alone, and PATH made safe before a program
# runs with a token in reach (../backtest/safe-path.sh).
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
[ -r "$here/../backtest/safe-path.sh" ] || { echo "$recipe: ../backtest/safe-path.sh is missing: keep recipes/backtest beside recipes/watch" >&2; exit 1; }
# shellcheck source=/dev/null
. "$here/../backtest/safe-path.sh"
script=github.sh
git_user=x-access-token
entry_keys=QUEUES

: "${GITHUB_LOGIN:?the account the token is, such as my-app[bot]}"
case $GITHUB_LOGIN in *[!A-Za-z0-9._[\]-]*) echo "$recipe: GITHUB_LOGIN: want an account's name" >&2; exit 1 ;; esac
api=${GITHUB_API:-https://api.github.com}
api=${api%/}
case $api in
  https://api.github.com) git_base=${GITHUB_URL:-https://github.com} ;;
  *) git_base=${GITHUB_URL:-${api%/api/v3}} ;;
esac
git_base=${git_base%/}
if [ -n "${GITHUB_TOKEN_FILE:-}" ]; then
  [ -z "${GITHUB_APP_KEY_FILE:-}${GITHUB_APP_CLIENT_ID:-}${GITHUB_APP_INSTALLATION_ID:-}" ] ||
    { echo "$recipe: give GITHUB_TOKEN_FILE or a GitHub App's (GITHUB_APP_...), not both" >&2; exit 1; }
  [ -r "$GITHUB_TOKEN_FILE" ] || { echo "$recipe: GITHUB_TOKEN_FILE $GITHUB_TOKEN_FILE can't be read" >&2; exit 1; }
  token_file=$GITHUB_TOKEN_FILE
else
  : "${GITHUB_APP_CLIENT_ID:?the GitHub App\'s client id, or GITHUB_TOKEN_FILE}"
  : "${GITHUB_APP_INSTALLATION_ID:?the App\'s installation id}"
  : "${GITHUB_APP_KEY_FILE:?a file holding the App\'s private key}"
  case $GITHUB_APP_CLIENT_ID in *[!A-Za-z0-9._-]*) echo "$recipe: GITHUB_APP_CLIENT_ID: want a client id" >&2; exit 1 ;; esac
  case $GITHUB_APP_INSTALLATION_ID in *[!0-9]* | '') echo "$recipe: GITHUB_APP_INSTALLATION_ID: want a number" >&2; exit 1 ;; esac
  [ -r "$GITHUB_APP_KEY_FILE" ] || { echo "$recipe: GITHUB_APP_KEY_FILE $GITHUB_APP_KEY_FILE can't be read" >&2; exit 1; }
  command -v openssl >/dev/null 2>&1 || { echo "$recipe: no openssl, which signs a GitHub App's JWT" >&2; exit 1; }
  token_file=
fi
token_expires=0

entry_check() {
  case $name in */*/* | *[!A-Za-z0-9._/-]* | /* | */) return 1 ;; */*) ;; *) return 1 ;; esac
  case $rid in *[!0-9]* | '') return 1 ;; esac
}
clone_url() { printf '%s/%s.git' "$git_base" "$(cat "$work/e$1/name")"; }

b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
# watch_token: the token in token_file, made again with less than ten
# minutes left of it.
watch_token() {
  if [ -n "${GITHUB_TOKEN_FILE:-}" ]; then
    token_file_ok GITHUB_TOKEN_FILE
    return
  fi
  t=$(now)
  [ "$t" -ge "$((token_expires - 600))" ] || return 0
  paused && return 1
  jwt_head=$(printf '%s' '{"alg":"RS256","typ":"JWT"}' | b64url)
  jwt_claims=$(jq -cjn --arg iss "$GITHUB_APP_CLIENT_ID" --argjson now "$t" '{iat: ($now - 60), exp: ($now + 540), iss: $iss}' | b64url)
  if ! jwt_sig=$(printf '%s.%s' "$jwt_head" "$jwt_claims" | openssl dgst -sha256 -sign "$GITHUB_APP_KEY_FILE" -binary 2>/dev/null | b64url) ||
    [ -z "$jwt_sig" ]; then
    say "the App's key couldn't sign: GITHUB_APP_KEY_FILE holds no RSA private key"
    return 1
  fi
  ids=$(jq -c '[.repositories[].id | tonumber] | unique' "$config")
  # Merge queues: read only for a watch that has QUEUES.
  perms='"contents":"read","pull_requests":"write","statuses":"write"'
  [ "$(jq '[.repositories[] | select((.QUEUES // "") != "")] | length' "$config")" = 0 ] || perms="$perms,\"merge_queues\":\"read\""
  printf '{"repository_ids":%s,"permissions":{%s}}' "$ids" "$perms" >"$work/token.request"
  : >"$work/headers"
  rm -f "$work/failed"
  if safe_url "$api"; then
    case $api in https://*) proto='=https' noproxy= ;; *) proto='=http' noproxy=1 ;; esac
  else
    say "GITHUB_API $api: want an https URL, or http to this machine"
    return 1
  fi
  if { printf 'Authorization: Bearer %s.%s.%s\nAccept: application/vnd.github+json\nX-GitHub-Api-Version: 2022-11-28\n' "$jwt_head" "$jwt_claims" "$jwt_sig" |
    curl -q -sS --max-time 30 --max-filesize 1048576 --proto "$proto" ${noproxy:+--noproxy '*'} -X POST -H @- -H 'Content-Type: application/json' \
      --data-binary "@$work/token.request" -D "$work/headers" -o - "$api/app/installations/$GITHUB_APP_INSTALLATION_ID/access_tokens" ||
    : >"$work/failed"; } | capped 1048576 "$out" && [ ! -e "$work/failed" ]; then
    code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$work/headers" | tail -n 1)
  else
    code=failed
  fi
  limited || :
  case $code in
    2??) ;;
    *)
      say "GitHub didn't give an installation token (${code:-failed}): $(shown "$out")"
      return 1
      ;;
  esac
  value=$(jq -r '.token // empty | strings' "$out" 2>/dev/null) || value=
  token_ok "$value" || { say "GitHub's installation token isn't one"; return 1; }
  token_expires=$(jq -r "$jq_epoch"' .expires_at | epoch | floor' "$out" 2>/dev/null) || token_expires=0
  [ "$token_expires" -gt 0 ] || token_expires=$((t + 3000))
  rm -f "$work/token.new"
  printf '%s\n' "$value" >"$work/token.new"
  mv -f "$work/token.new" "$work/token"
  token_file=$work/token
  rm -f "$out"
}

host_auth() {
  printf 'Authorization: Bearer %s\nAccept: application/vnd.github+json\nX-GitHub-Api-Version: 2022-11-28\n' "$(cat "$token_file")"
}

# The list says the default branch and the repository's id itself.
host_repo() {
  name=$(cat "$work/e$1/name")
  rid=$(cat "$work/e$1/id")
}

list_url() { printf '%s/repos/%s/pulls?state=open&sort=updated&direction=desc&per_page=%s&page=%s' "$api" "$name" "$size" "$1"; }
# shellcheck disable=SC2016 # jq's
list_jq='def at($k): if type == "object" then .[$k] else null end;
  if type != "array" then error("not a list") else .[] end
  | if type != "object" then null
    else {n: .number, head: (.head | at("sha")), base: (.base | at("ref")), def: (.base | at("repo") | at("default_branch")),
      draft: .draft, from: (.head | at("repo") | at("id")), into: (.base | at("repo") | at("id")), src: null} end'
list_more() { [ "$2" -ge "$size" ]; }

# A merge group (qN) is fetched by its ref, which list_queue checked.
head_refspec() {
  case $1 in
    q[0-9]*) printf '%s' "$2" ;;
    *) printf 'refs/pull/%s/head' "$1" ;;
  esac
}

# The statuses of a head, newest first, a hundred a page, those of this
# name set by the watch's account.
head_statuses() {
  p=1
  bytes_start
  while [ "$p" -le 10 ]; do
    request GET "$api/repos/$name/commits/$2/statuses?per_page=100&page=$p"
    case $code in 2??) ;; *) say "repository $rid: GitHub didn't list the statuses of $2 ($code): $(shown "$out")"; return 1 ;; esac
    if bytes_over; then
      say "repository $rid: the statuses of $2 are more than MAX_BYTES, $max_bytes bytes, together: no status is judged by them"
      return 1
    fi
    jq -r --arg me "$GITHUB_LOGIN" --arg ctx "$status_context" "$jq_epoch"'
      .[] | select(.context == $ctx and ((.creator.login // "") | ascii_downcase) == ($me | ascii_downcase))
      | [(if .state == "pending" or .state == "success" or .state == "failure" then .state else "other" end),
         (.created_at | epoch | floor | tostring), ((.description // "") | gsub("[\\t\\n\\r]"; " "))] | join("\t")' "$out" >>"$4" 2>/dev/null ||
      { say "repository $rid: GitHub's statuses aren't as its reference has them"; return 1; }
    [ "$(jq 'length' "$out")" -ge 100 ] || return 0
    p=$((p + 1))
  done
}

# drive DIR ASSIGNMENT...: github.sh as a pull request's run of it, from an
# event file written from the checked fields alone, never from what the
# pull request wrote.
drive() {
  dir=$1
  shift
  jq -n --argjson n "$number" --arg head "$head" --arg base "$base" --arg def "$default" \
    '{pull_request: {number: $n, head: {sha: $head}, base: {ref: $base}}, repository: {default_branch: $def}}' >"$dir/event.json"
  exec_script "$@" "GITHUB_EVENT_PATH=$dir/event.json" "GITHUB_BASE_REF=$base" "PR=$number" "GITHUB_REPO=$name" "GITHUB_API=$api" \
    "GITHUB_TOKEN_FILE=$token_file" "GITHUB_LOGIN=$GITHUB_LOGIN"
}

# Merge queues (step 4). One GraphQL request for a queue's entries (their
# state, base and head commits and pull request), and one REST request for
# the refs GitHub makes the groups on, each answer 1 MiB at most; a group is a
# ref and an entry of one N, the ref's commit the entry's head, and its base
# the entry's (as a public queue showed them on 2026-12-15: the entry's
# baseCommit the sha in its ref's name, its headCommit the ref's commit). Nothing an answer says is used before it is checked to its form,
# and no more of it than N and the commits is logged.
gql_url=$api/graphql
case $api in */api/v3) gql_url=${api%/v3}/graphql ;; esac
# shellcheck disable=SC2016 # GraphQL's variables
gql_query='query($owner: String!, $name: String!, $branch: String!) {
  repository(owner: $owner, name: $name) {
    databaseId
    defaultBranchRef { name }
    mergeQueue(branch: $branch) {
      configuration { checkResponseTimeout }
      entries(first: 100) { nodes { state baseCommit { oid } headCommit { oid } pullRequest { number } } }
    }
  }
}'
# shellcheck disable=SC2016 # jq's
queue_jq='def oid: type == "string" and test("\\A([0-9a-f]{40}|[0-9a-f]{64})\\z");
  def branch: type == "string" and length <= 200 and test("\\A[A-Za-z0-9._/][A-Za-z0-9._/-]*\\z") and (test("\\.\\.|//|/\\z") | not);
  def num: type == "number" and . == floor and . >= 1 and . <= 2147483647;
  def digits: floor | tostring;
  def rid: type == "number" and . == floor and . >= 1 and . <= 9007199254740991;
  if (.errors // null) != null then "errors"
  elif (.data | type) != "object" or (.data.repository | type) != "object" then "shape"
  else .data.repository as $r
    | "id\t\(if ($r.databaseId | rid) then ($r.databaseId | digits) else "-" end)",
      "default\t\(if ($r.defaultBranchRef | type) == "object" and ($r.defaultBranchRef.name | branch) then $r.defaultBranchRef.name else "-" end)",
      (if $r.mergeQueue == null then "none"
       elif ($r.mergeQueue | type) != "object" or ($r.mergeQueue.entries | type) != "object" or ($r.mergeQueue.entries.nodes | type) != "array" then "shape"
       else "queue",
         "timeout\t\(if ($r.mergeQueue.configuration | type) == "object" and ($r.mergeQueue.configuration.checkResponseTimeout | num) then ($r.mergeQueue.configuration.checkResponseTimeout | digits) else 0 end)",
         ($r.mergeQueue.entries.nodes[]
          | if type == "object" and .state == "AWAITING_CHECKS" and (.baseCommit | type) == "object" and (.baseCommit.oid | oid)
               and (.headCommit | type) == "object" and (.headCommit.oid | oid)
               and (.pullRequest | type) == "object" and (.pullRequest.number | num)
            then "entry\t\(.pullRequest.number | digits)\t\(.baseCommit.oid)\t\(.headCommit.oid)"
            elif type == "object" and (.state | type) == "string" and (.state | test("\\A(QUEUED|LOCKED|MERGEABLE|UNMERGEABLE)\\z")) then "waits"
            else "bad" end)
       end)
  end'
# shellcheck disable=SC2016 # jq's
refs_jq='def oid: type == "string" and test("\\A([0-9a-f]{40}|[0-9a-f]{64})\\z");
  if type != "array" then error("not a list") else
    "total\t\(length)",
    (.[0:1000][]
     | if type == "object" and (.ref | type) == "string" and (.ref | startswith($p)) and (.object | type) == "object"
         and .object.type == "commit" and (.object.sha | oid)
         and (.ref[($p | length):] | test("\\Apr-[1-9][0-9]{0,9}-([0-9a-f]{40}|[0-9a-f]{64})\\z"))
         and ((.ref[($p | length):] | capture("\\Apr-(?<n>[0-9]+)-") | .n | tonumber) <= 2147483647)
       then "ref\t\(.ref[($p | length):] | capture("\\Apr-(?<n>[0-9]+)-") | .n)\t\(.object.sha)\t\(.ref[($p | length):])"
       else "bad" end)
  end'

# list_queue I BRANCH: the groups of repository I's queue for BRANCH waiting
# for checks.
list_queue() {
  e=$work/e$1
  name=$(cat "$e/name")
  rid=$(cat "$e/id")
  paused && return 1
  watch_token || return 1
  jq -cn --arg o "${name%%/*}" --arg n "${name#*/}" --arg b "$2" --arg q "$gql_query" \
    '{query: $q, variables: {owner: $o, name: $n, branch: $b}}' >"$work/gql.request"
  req_max=1048576 req_body=$work/gql.request
  request POST "$gql_url"
  req_max=16777216 req_body=
  case $code in
    2??) ;;
    big) say "repository $rid: GitHub's answer for the merge queue of $2 is past 1 MiB: not read"; return 1 ;;
    *) say "repository $rid: GitHub didn't answer for the merge queue of $2 ($code)"; return 1 ;;
  esac
  if ! jq -r "$queue_jq" "$out" >"$work/gql.items" 2>/dev/null || [ ! -s "$work/gql.items" ]; then
    say "repository $rid: GitHub's answer for the merge queue of $2 isn't as its reference has it"
    return 1
  fi
  if grep -qx -e errors -e shape "$work/gql.items"; then
    say "repository $rid: GitHub's GraphQL answered an error, or a shape its reference doesn't have, for the merge queue of $2"
    return 1
  fi
  if [ "$(awk -F '\t' '$1 == "id" { print $2 }' "$work/gql.items")" != "$rid" ]; then
    say "repository $rid: GitHub's answer for the merge queue is of a repository of another id: the repository of this name is another now; put the configuration right"
    return 2
  fi
  def=$(awk -F '\t' '$1 == "default" { print $2 }' "$work/gql.items")
  if [ "$def" = - ] || [ -z "$def" ]; then
    say "repository $rid: GitHub gave no default branch for the merge queue of $2"
    return 1
  fi
  # No queue for the branch: nothing waits.
  ! grep -qx none "$work/gql.items" || return 0
  skipped=$(grep -cx bad "$work/gql.items" || :)
  # The queue's wait for a check against what a group needs here (the time
  # to see it, and a run's wait for serve): said when it changes. GitHub's
  # reference has the wait in minutes, but GitHub answers it in seconds: a
  # queue set to 5 minutes and to 60 answered 300 and 3600 (2026-12-16).
  secs=$(awk -F '\t' '$1 == "timeout" { print $2 }' "$work/gql.items")
  case $secs in
    '' | *[!0-9]*)
      say "repository $rid: GitHub's answer for the merge queue of $2 isn't as its reference has it"
      return 1
      ;;
  esac
  tf=$e/qtimeout.$(printf '%s' "$2" | git hash-object --stdin)
  if [ "s$secs" != "$(cat "$tf" 2>/dev/null)" ]; then
    printf 's%s\n' "$secs" >"$tf"
    if [ "$secs" = 0 ]; then
      say "repository $rid: GitHub gave no check response timeout for the merge queue of $2"
    elif [ "$secs" -lt "$((poll + serve_wait))" ]; then
      say "repository $rid: the merge queue of $2 waits $(((secs + 59) / 60)) minutes for a check, less than POLL and SERVE_WAIT together ($(((poll + serve_wait + 59) / 60)) minutes): a group may be removed before its status comes"
    fi
  fi
  awk -F '\t' '$1 == "entry" { print $2 "\t" $3 "\t" $4 }' "$work/gql.items" >"$work/qentries"
  prefix=refs/heads/gh-readonly-queue/$2/
  req_max=1048576
  request GET "$api/repos/$name/git/matching-refs/heads/gh-readonly-queue/$2/"
  req_max=16777216
  case $code in
    2??) ;;
    big) say "repository $rid: GitHub's refs of the merge queue of $2 are past 1 MiB: not read"; return 1 ;;
    *) say "repository $rid: GitHub didn't list the refs of the merge queue of $2 ($code)"; return 1 ;;
  esac
  # Only the first answer is read: one with a page after it is a failed ask,
  # so that a ref past it is never silently missed (nothing here assumes who
  # can create a ref under gh-readonly-queue/).
  case $(header link) in
    *'rel="next"'*)
      say "repository $rid: GitHub's refs of the merge queue of $2 have a page after the first: not read"
      return 1
      ;;
  esac
  if ! jq -r --arg p "$prefix" "$refs_jq" "$out" >"$work/refs.items" 2>/dev/null; then
    say "repository $rid: GitHub's refs of the merge queue of $2 aren't as its reference has them"
    return 1
  fi
  total=$(awk -F '\t' '$1 == "total" { print $2 }' "$work/refs.items")
  [ "${total:-0}" -le 1000 ] || say "repository $rid: more than 1000 refs under the merge queue of $2: the first 1000 are read"
  skipped=$((skipped + $(grep -cx bad "$work/refs.items" || :)))
  # Paired by N: one entry, and of the refs that name N the one at the
  # entry's head, else nothing is run. A ref left from an earlier group of N
  # (GitHub leaves some: a public queue held refs of no entry on 2026-12-15)
  # is at another commit, and passed over. A ref somewhere else (pushed by
  # someone, or moved between the two answers) is never what is backtested.
  # Anyone who may push can make a branch under gh-readonly-queue/, and move
  # it after; GitHub's own, pr-N-BASE with BASE the entry's base, can't be
  # moved while its group is queued (both seen on 2026-12-16): of two or more
  # at the entry's head, that one is taken, and with none of that name,
  # neither runs. The shas are compared as strings: two of digits alone
  # would be compared as numbers.
  awk -F '\t' -v b="$2" -v OFS='\t' '
    FILENAME == ARGV[1] { if (!($1 in base)) { base[$1] = $2; head[$1] = $3 } else dupe[$1] = 1; next }
    $1 == "ref" {
      refs[$2]++
      if (($2 in head) && ($3 "") == (head[$2] "")) {
        at[$2]++; tail[$2] = $4
        if (($4 "") == ("pr-" $2 "-" base[$2])) { named[$2]++; ntail[$2] = $4 }
      }
    }
    END {
      for (n in base) {
        if (n in dupe) continue
        if (at[n] > 1 && named[n] == 1) print "ok", n, head[n], base[n], "refs/heads/gh-readonly-queue/" b "/" ntail[n]
        else if (at[n] > 1) print "two", n
        else if (at[n] == 1) print "ok", n, head[n], base[n], "refs/heads/gh-readonly-queue/" b "/" tail[n]
        else if (refs[n] > 0) print "elsewhere", n
      }
    }' "$work/qentries" "$work/refs.items" | sort -t "$tab" -k2,2n >"$work/pairs"
  twos=$(awk -F '\t' '$1 == "two" { printf "%s ", $2 }' "$work/pairs")
  if [ "$twos" != "$(cat "$e/qtwo" 2>/dev/null)" ]; then
    printf '%s\n' "$twos" >"$e/qtwo"
    [ -z "$twos" ] || say "repository $rid: two refs of the merge queue of $2 are at the head GitHub's entry names for one pull request, neither named for its base ($twos): none is run until one is gone"
  fi
  elsewhere=$(awk -F '\t' '$1 == "elsewhere" { printf "%s ", $2 }' "$work/pairs")
  if [ "$elsewhere" != "$(cat "$e/qelsewhere" 2>/dev/null)" ]; then
    printf '%s\n' "$elsewhere" >"$e/qelsewhere"
    [ -z "$elsewhere" ] || say "repository $rid: no ref of the merge queue of $2 is at the head GitHub's entry names ($elsewhere): not run"
  fi
  if [ "$skipped" -gt 0 ]; then
    say "repository $rid: $skipped entries or refs of the merge queue of $2 aren't as GitHub's reference has them: skipped"
  fi
  awk -F '\t' -v b="$2" -v def="$def" -v OFS='\t' '$1 == "ok" { print "q" $2, $3, b, def, "-", "-", $5 }' "$work/pairs" >>"$work/qitems"
  awk -F '\t' -v OFS='\t' '$1 == "ok" { print $2, $3, $4 }' "$work/pairs" >>"$work/qbases"
  return 0
}

# drive_queue DIR ASSIGNMENT...: github.sh as a CI job on merge_group runs
# it, from an event file written from the checked values alone: the group's
# head, its base and its ref, the branch it goes into, never what a pull
# request wrote. FAIL_ON_ERROR is true last, whatever the entry says: a
# group's success is what the queue merges on.
drive_queue() {
  dir=$1
  shift
  jq -n --arg head "$head" --arg base "$qbase" --arg ref "$qref" --arg branch "$base" --arg def "$default" \
    '{merge_group: {head_sha: $head, base_sha: $base, head_ref: $ref, base_ref: ("refs/heads/" + $branch)}, repository: {default_branch: $def}}' >"$dir/event.json"
  exec_script "$@" "GITHUB_EVENT_NAME=merge_group" "GITHUB_EVENT_PATH=$dir/event.json" "GITHUB_REF=$qref" "GITHUB_SHA=$head" "PR=${number#q}" \
    "GITHUB_REPO=$name" "GITHUB_API=$api" "GITHUB_TOKEN_FILE=$token_file" "GITHUB_LOGIN=$GITHUB_LOGIN" "FAIL_ON_ERROR=true"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
