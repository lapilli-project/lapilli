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
# its numeric id.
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
entry_keys=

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
  printf '{"repository_ids":%s,"permissions":{"contents":"read","pull_requests":"write","statuses":"write"}}' "$ids" >"$work/token.request"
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

head_refspec() { printf 'refs/pull/%s/head' "$1"; }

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

# shellcheck source=lib.sh
. "$here/lib.sh"
