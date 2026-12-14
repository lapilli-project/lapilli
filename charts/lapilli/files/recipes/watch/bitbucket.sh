#!/bin/sh
# Watches the open pull requests of repositories on Bitbucket Cloud and
# backtests each head it hasn't, with recipes/backtest/bitbucket.sh, through
# lapilli serve (see lib.sh for the rest, and README.md). No pipeline is
# needed.
#
#   BITBUCKET_TOKEN_FILE  a file holding a repository or workspace access
#                         token that may read the repository and write pull
#                         requests
#   BITBUCKET_USER_UUID   that token's account, {UUID}: the backtest script
#                         finds its comment by it. The first comment's log
#                         line says it ("posted as {...}")
#   BITBUCKET_API         default https://api.bitbucket.org/2.0
#   BITBUCKET_URL         where git fetches from (default
#                         https://bitbucket.org)
#
# Each repository of WATCH_CONFIG names "repository", WORKSPACE/REPO, and
# "id", its UUID in braces.
#
# A Bitbucket commit status names no one who set it, so none is read: a head
# is done when the watch's own run of it said so, in WORK_DIR. After the
# record is lost, every open head is backtested once more.
recipe=watch/bitbucket.sh
# Where this file is, by builtins alone, and PATH made safe before a program
# runs with a token in reach (../backtest/safe-path.sh).
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
[ -r "$here/../backtest/safe-path.sh" ] || { echo "$recipe: ../backtest/safe-path.sh is missing: keep recipes/backtest beside recipes/watch" >&2; exit 1; }
# shellcheck source=/dev/null
. "$here/../backtest/safe-path.sh"
script=bitbucket.sh
git_user=x-token-auth
entry_keys=
own_record=1
poll_default=300
page_size=50
page_floor=10

: "${BITBUCKET_TOKEN_FILE:?a file holding the access token}"
[ -r "$BITBUCKET_TOKEN_FILE" ] || { echo "$recipe: BITBUCKET_TOKEN_FILE $BITBUCKET_TOKEN_FILE can't be read" >&2; exit 1; }
api=${BITBUCKET_API:-https://api.bitbucket.org/2.0}
api=${api%/}
git_base=${BITBUCKET_URL:-https://bitbucket.org}
git_base=${git_base%/}
token_file=$BITBUCKET_TOKEN_FILE

entry_check() {
  case $name in */*/* | *[!A-Za-z0-9._/-]* | /* | */) return 1 ;; */*) ;; *) return 1 ;; esac
  case $rid in \{*[!0-9a-fA-F-]*\} | \{\}) return 1 ;; \{*\}) ;; *) return 1 ;; esac
  # Kept in lower case, as Bitbucket writes a UUID.
  rid=$(printf '%s' "$rid" | tr 'A-F' 'a-f')
  printf '%s\n' "$rid" >"$work/e$1/id"
}
clone_url() { printf '%s/%s.git' "$git_base" "$(cat "$work/e$1/name")"; }
watch_token() { token_file_ok BITBUCKET_TOKEN_FILE; }
host_auth() { printf 'Authorization: Bearer %s\nAccept: application/json\n' "$(cat "$token_file")"; }

# The repository's main branch, and that its UUID is the configuration's.
host_repo() {
  name=$(cat "$work/e$1/name")
  rid=$(cat "$work/e$1/id")
  request GET "$api/repositories/$name"
  case $code in 2??) ;; *) say "repository $rid: Bitbucket didn't give the repository ($code): $(shown "$out")"; return 1 ;; esac
  is=$(jq -r --arg id "$rid" '(.uuid // "" | ascii_downcase) == $id' "$out" 2>/dev/null) || is=
  if [ "$is" != true ]; then
    say "repository $rid: the repository of this name has another UUID: deleted and made again, or renamed; put the configuration right"
    return 1
  fi
  repo_default=$(jq -r '.mainbranch.name // "" | strings' "$out")
  case $repo_default in '' | *[!A-Za-z0-9._/-]*) say "repository $rid: Bitbucket names no main branch a status's name can hold"; return 1 ;; esac
}

list_url() { printf '%s/repositories/%s/pullrequests?state=OPEN&sort=-updated_on&pagelen=%s&page=%s' "$api" "$name" "$size" "$1"; }
# The list's commits are abbreviated to 12 digits, which two commits can
# share: each head is asked for whole each round, from the source branch of
# each pull request of the repository itself, and none is remembered by its
# short hash. A fork's is never asked for, and never fetched.
page_fix() {
  jq -r --arg rid "$rid" '.[] | objects | select(.from == $rid)
    | [.n, (.head // ""), (.src // ""), (.upd | if type == "string" and test("\\A[0-9TZ:.+-]{1,40}\\z") then . else "-" end)]
    | select((.[0] | type == "number" and . == floor and . >= 1)
      and (.[1] | type == "string" and test("\\A[0-9a-f]{7,64}\\z"))
      and (.[2] | type == "string" and length <= 255 and test("\\A[^[:space:][:cntrl:]\\\\~^:?*\\[]+\\z") and (test("\\.\\.") | not)))
    | "\(.[0] | floor)\t\(.[1])\t\(.[2])\t\(.[3])"' "$1" >"$work/heads" 2>/dev/null ||
    { say "repository $rid: Bitbucket's list of pull requests isn't as its reference has it"; return 1; }
  : >"$work/map"
  [ -f "$e/heads" ] || : >"$e/heads"
  while IFS="$tab" read -r id short src upd; do
    # Resolved within STALE, and the pull request not updated since: no
    # request. A commit of the same 12 digits pushed over updates it; were
    # it not to, the head is another for STALE at most.
    full=
    [ "$upd" = - ] || full=$(awk -v i="$id" -v s="$short" -v u="$upd" -v since="$(($(now) - stale))" \
      '$1 == i && $2 == s && $3 == u && $5 > since + 0 { print $4; exit }' "$e/heads")
    if [ -n "$full" ]; then
      printf '%s %s\n' "$id" "$full" >>"$work/map"
      continue
    fi
    ref=$(printf '%s' "$src" | jq -sRr 'split("/") | map(@uri) | join("/")')
    request GET "$api/repositories/$name/refs/branches/$ref"
    case $code in
    2??) ;;
    # One branch gone leaves its pull request out, not the list.
    404) say "repository $rid: Bitbucket has no branch of pull request $id: it is left out"; continue ;;
    *) say "repository $rid: Bitbucket didn't give the branch of pull request $id ($code): $(shown "$out")"; return 1 ;;
    esac
    full=$(jq -r --arg s "$short" '.target.hash | strings | select(test("\\A([0-9a-f]{40}|[0-9a-f]{64})\\z") and startswith($s))' "$out" 2>/dev/null) || full=
    [ -n "$full" ] || { say "repository $rid: the branch of pull request $id isn't at the commit the list gives: at a later round"; continue; }
    printf '%s %s\n' "$id" "$full" >>"$work/map"
    # Kept at once: a round the rate limit stops goes on from here.
    { awk -v i="$id" '$1 != i' "$e/heads"; printf '%s %s %s %s %s\n' "$id" "$short" "$upd" "$full" "$(now)"; } >"$e/heads.new" &&
      mv "$e/heads.new" "$e/heads"
  done <"$work/heads"
  jq --arg rid "$rid" --rawfile m "$work/map" '
    ($m | split("\n") | map(select(length > 0) | split(" ") | {(.[0]): .[1]}) | add // {}) as $full
    | map(if type != "object" then .
        elif .from != $rid then .head = ("0" * 40)
        else (.n | tostring) as $i | if $full[$i] != null then .head = $full[$i] else . end
        end)' "$1" >"$2" 2>/dev/null ||
    { say "repository $rid: Bitbucket's list of pull requests isn't as its reference has it"; return 1; }
}
# shellcheck disable=SC2016 # jq's
list_jq='def at($k): if type == "object" then .[$k] else null end;
  if type != "object" or (.values | type) != "array" then error("not a list") else .values[] end
  | if type != "object" then null
    else {n: .id, head: (.source | at("commit") | at("hash")), base: (.destination | at("branch") | at("name")), def: null,
      draft: (.draft // false), from: (.source | at("repository") | at("uuid")), into: (.destination | at("repository") | at("uuid")),
      src: (.source | at("branch") | at("name")), upd: .updated_on} end'
# By page number while Bitbucket says there is a next: its link is never
# followed.
list_more() { [ -e "${page_file%.json}.next" ]; }

head_refspec() {
  [ "$2" != - ] || return 1
  printf 'refs/heads/%s' "$2"
}

# drive DIR ASSIGNMENT...: bitbucket.sh as a pull request's pipeline runs it.
drive() {
  shift
  [ -z "${BITBUCKET_USER_UUID:-}" ] || set -- "$@" "BITBUCKET_USER_UUID=$BITBUCKET_USER_UUID"
  exec_script "$@" "BITBUCKET_PR_ID=$number" "PR=$number" "BITBUCKET_PR_DESTINATION_BRANCH=$base" "BITBUCKET_COMMIT=$head" \
    "BITBUCKET_REPO=$name" "BITBUCKET_API=$api" "BITBUCKET_TOKEN_FILE=$token_file"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
