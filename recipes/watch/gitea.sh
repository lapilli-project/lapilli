#!/bin/sh
# Watches the open pull requests of repositories on Gitea or Forgejo and
# backtests each head it hasn't, with recipes/backtest/gitea.sh, through
# lapilli serve (see lib.sh for the rest, and README.md). No CI job is
# needed.
#
#   GITEA_API         such as https://git.example.com/api/v1
#   GITEA_TOKEN_FILE  a file holding a bot account's token that may read the
#                     repositories, comment on pull requests and set commit
#                     statuses (scopes write:issue, write:repository and
#                     read:user; the account able to write to each
#                     repository, as a status needs)
#   GITEA_LOGIN       that account's name
#   GITEA_URL         where git fetches from (default GITEA_API without
#                     /api/v1)
#
# Each repository of WATCH_CONFIG names "repository", OWNER/REPO, and "id",
# its numeric id.
#
# A head is backtested only when it is the tip of a branch of the repository,
# which only someone who may push writes. A pull request opened by pushing to
# refs/for/BRANCH (AGit), which takes no write access, names the repository
# itself as its head's: it is left out as a fork's is.
recipe=watch/gitea.sh
# Where this file is, by builtins alone, and PATH made safe before a program
# runs with a token in reach (../backtest/safe-path.sh).
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
[ -r "$here/../backtest/safe-path.sh" ] || { echo "$recipe: ../backtest/safe-path.sh is missing: keep recipes/backtest beside recipes/watch" >&2; exit 1; }
# shellcheck source=/dev/null
. "$here/../backtest/safe-path.sh"
script=gitea.sh
entry_keys=
page_size=50

: "${GITEA_API:?such as https://git.example.com/api/v1}"
: "${GITEA_TOKEN_FILE:?a file holding the bot account\'s token}"
: "${GITEA_LOGIN:?the account the token is}"
[ -r "$GITEA_TOKEN_FILE" ] || { echo "$recipe: GITEA_TOKEN_FILE $GITEA_TOKEN_FILE can't be read" >&2; exit 1; }
case $GITEA_LOGIN in *[!A-Za-z0-9._-]*) echo "$recipe: GITEA_LOGIN: want an account's name" >&2; exit 1 ;; esac
api=${GITEA_API%/}
git_base=${GITEA_URL:-${api%/api/v1}}
git_base=${git_base%/}
git_user=$GITEA_LOGIN
token_file=$GITEA_TOKEN_FILE

entry_check() {
  case $name in */*/* | *[!A-Za-z0-9._/-]* | /* | */) return 1 ;; */*) ;; *) return 1 ;; esac
  case $rid in *[!0-9]* | '') return 1 ;; esac
}
clone_url() { printf '%s/%s.git' "$git_base" "$(cat "$work/e$1/name")"; }
watch_token() { token_file_ok GITEA_TOKEN_FILE; }
host_auth() { printf 'Authorization: token %s\nAccept: application/json\n' "$(cat "$token_file")"; }
# The list says the default branch and the repository's id itself.
host_repo() {
  name=$(cat "$work/e$1/name")
  rid=$(cat "$work/e$1/id")
}

list_url() { printf '%s/repos/%s/pulls?state=open&sort=recentupdate&limit=%s&page=%s' "$api" "$name" "$size" "$1"; }
# shellcheck disable=SC2016 # jq's
list_jq='def at($k): if type == "object" then .[$k] else null end;
  if type != "array" then error("not a list") else .[] end
  | if type != "object" then null
    else {n: .number, head: (.head | at("sha")), base: (.base | at("ref")), def: (.base | at("repo") | at("default_branch")),
      draft: (.draft // false),
      from: (if (.flow // 0) != 0 or (.head | at("ref") | type == "string" and startswith("refs/")) then "agit" else (.head | at("repo_id")) end),
      into: (.base | at("repo_id")), src: (.head | at("ref"))} end'
# A server may give fewer than asked (MAX_RESPONSE_ITEMS): the count of all
# says whether there is more; without it, the next page does.
list_more() {
  [ "$2" -gt 0 ] || return 1
  total=$(header x-total-count)
  case $total in '' | *[!0-9]*) return 0 ;; esac
  [ "$seen" -lt "$total" ]
}

head_refspec() { printf 'refs/pull/%s/head' "$1"; }

# head_trusted HEAD SRC: 0 when HEAD is the tip of the branch SRC of the
# repository, 1 when it has no such branch, 2 when the branch is at another
# commit or Gitea didn't say.
head_trusted() {
  [ "$2" != - ] || return 1
  ref=$(printf '%s' "$2" | jq -sRr 'split("/") | map(@uri) | join("/")')
  request GET "$api/repos/$name/branches/$ref"
  case $code in
    2??) ;;
    404) return 1 ;;
    *)
      say "repository $rid: Gitea didn't give the branch of a head ($code): $(shown "$out")"
      return 2
      ;;
  esac
  [ "$(jq -r '.commit.id | strings' "$out" 2>/dev/null)" = "$1" ] || return 2
}

# The statuses of a head, those of this name set by the watch's account,
# newest first by id.
head_statuses() {
  p=1
  : >"$work/unsorted"
  bytes_start
  while [ "$p" -le 20 ]; do
    request GET "$api/repos/$name/commits/$2/statuses?limit=50&page=$p"
    case $code in 2??) ;; *) say "repository $rid: Gitea didn't list the statuses of $2 ($code): $(shown "$out")"; return 1 ;; esac
    if bytes_over; then
      say "repository $rid: the statuses of $2 are more than MAX_BYTES, $max_bytes bytes, together: no status is judged by them"
      return 1
    fi
    jq -r --arg me "$GITEA_LOGIN" --arg ctx "$status_context" "$jq_epoch"'
      (. // [])[] | select(.context == $ctx and ((.creator.login // "") | ascii_downcase) == ($me | ascii_downcase))
      | (.status // .state) as $s
      | [(.id | floor | tostring), (if $s == "pending" or $s == "success" or $s == "failure" then $s elif $s == "error" then "failure" else "other" end),
         (.created_at | epoch | floor | tostring), ((.description // "") | gsub("[\\t\\n\\r]"; " "))] | join("\t")' "$out" >>"$work/unsorted" 2>/dev/null ||
      { say "repository $rid: Gitea's statuses aren't as its reference has them"; return 1; }
    [ "$(jq 'length' "$out")" -gt 0 ] || break
    p=$((p + 1))
  done
  sort -t "$tab" -k1,1nr "$work/unsorted" | cut -f 2- >>"$4"
}

# drive DIR ASSIGNMENT...: gitea.sh as an Actions run of a pull request's
# runs it, so that the status's name says the branch, from an event file
# written from the checked fields alone.
drive() {
  dir=$1
  shift
  jq -n --argjson n "$number" --arg head "$head" --arg base "$base" --arg def "$default" \
    '{pull_request: {number: $n, head: {sha: $head}, base: {ref: $base}}, repository: {default_branch: $def}}' >"$dir/event.json"
  exec_script "$@" "GITEA_ACTIONS=true" "GITHUB_EVENT_PATH=$dir/event.json" "GITHUB_BASE_REF=$base" "PR=$number" "GITEA_REPO=$name" \
    "GITEA_API=$api" "GITEA_TOKEN_FILE=$token_file"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
