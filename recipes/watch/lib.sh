# shellcheck shell=sh
# What every pull request watch does, sourced by each host's script, which
# sets recipe, here, script (the backtest script it runs, in ../backtest),
# token_file (where the token in use is), git_base and git_user, and
# defines, for its host:
#
#   entry_check I     whether repository I of the configuration ($name,
#                     $rid, and the host's own keys) is written as the host
#                     writes one
#   watch_token       a token in $token_file, made again where the host's
#                     expire; fails when there is none
#   host_auth         writes the host's auth header line(s) to stdout
#   host_repo I       what the list doesn't say of repository I, asked
#                     before it: sets repo_default (or leaves it) and fails
#                     when the repository isn't the one the configuration
#                     names
#   list_url PAGE     the URL of page PAGE of the open pull requests, $size
#                     of them a page, the newest updated first
#   list_jq           a jq program that writes, of a page, an object a pull
#                     request: {n, head, base, def, draft, from, into, src}
#                     (number, head commit, target branch, default branch,
#                     draft, the ids of the source and target
#                     repositories, and the source branch where the host has
#                     no ref of a pull request's head)
#   list_more PAGE COUNT
#                     whether a page of COUNT has another after it; the
#                     headers of the answer are the last request's, and
#                     ${page_file%.json}.next is there when the page's
#                     answer named a next
#   head_statuses NUMBER HEAD BASE FILE
#                     the recipe's own statuses of HEAD, of $status_context,
#                     in FILE, newest first, a line each: STATE, a tab, when
#                     (seconds since 1970), a tab, the description; STATE
#                     pending, success, failure or other. Fails when the host
#                     does
#   head_refspec NUMBER SRC
#                     the ref the head is fetched from
#   drive DIR ASSIGNMENT...
#                     runs the backtest script in DIR (exec_script), with
#                     the assignments and the host's own variables, for the
#                     pull request $number, $head, $base, $default
#
# and may define:
#
#   list_queue I BRANCH
#                     where the host has a merge queue an external status
#                     takes part in (GitHub's): appends to $work/qitems the
#                     groups of repository I's queue for BRANCH waiting for
#                     checks, a line of list_jq's kind each (qN for its
#                     pull request N, the group's head, BRANCH, the default
#                     branch, draft and fork as -, and the group's ref as
#                     the source) and to $work/qbases a line each: N, a tab,
#                     the head, a tab, the base commit. Returns 0, 1 when
#                     the host couldn't be asked (the last groups are
#                     kept) or 2 when the repository isn't the one the
#                     configuration names (its round ends)
#   drive_queue DIR ASSIGNMENT...
#                     as drive, for a group: $number is qN, $head and
#                     $qref the group's head and ref, $qbase its base
#                     commit, $base its branch, $default the default
#   page_fix IN OUT   writes page IN of the list, the array of what list_jq
#                     wrote of it, to OUT with what the list leaves out
#                     filled in; fails when the host does
#   own_record=1      the host's statuses don't say who set them, so none is
#                     read: head_statuses isn't needed, and what became of a
#                     head is what the watch's own run of it said
#   poll_default      POLL's default, when not 60
#   page_size         pull requests asked a page, when not 100
#   page_floor        the fewest a page can be asked for, when not 5
#   head_trusted HEAD SRC
#                     asked before a head is fetched, where the host's list
#                     alone can't say that someone who may push wrote it:
#                     fails with 1 when no one did, 2 when it can't tell now
#
# The loop: every POLL seconds, each repository's open pull requests are
# listed, and each head it hasn't backtested runs the host's backtest
# script, unchanged, through lapilli serve's backtest port (LAPILLI_SERVE),
# with STATUS=true: the status it sets is how a later round knows the head
# is done. A fork's pull request is never backtested (a merge queue's group, on GitHub, is, when the
# repository's QUEUES names its branch). What a pull request
# holds is fetched as git's objects alone, and nothing of it is run but its
# PromQL, by serve.
#
#   LAPILLI_SERVE            serve's backtest port, such as
#                            http://lapilli-backtest.monitoring.svc:8084
#   LAPILLI_SERVE_TOKEN_FILE a file holding the watch's own plain token, a
#                            token_file of --backtest-trust
#   WATCH_CONFIG             the repositories watched and their settings, a
#                            JSON file of 64 KiB and 100 repositories at
#                            most (README.md)
#   WORK_DIR                 where clones and what was started are kept
#                            (default a directory of its own, removed at the
#                            end)
#   POLL                     seconds (or 5m) between lists, 30 to 3600
#                            (default 60; 300 on Bitbucket)
#   PARALLEL                 runs at once, 1 to 3 (default 2)
#   MAX_PAGES                pages of a repository's list read a round at most
#                            (default 20); past them the list isn't complete
#   MAX_BYTES                what is read of a repository's list in a round,
#                            or of one head's statuses, in all, at most
#                            (default 268435456, 256 MiB); past it the list
#                            isn't complete, and no status is judged by the
#                            head's statuses
#   MAX_PULLS                open pull requests of the repository itself taken
#                            a repository a round, the newest updated, 1 to
#                            1000 (default 300); forks' don't count
#   STALE                    a pending status of its own older than this is
#                            run again, and the time between such retries;
#                            longer than SERVE_WAIT (default 45m)
#   RETRIES                  a head's runs again that judged nothing, 0 to 5
#                            (default 2)
#   MAX_CLONE_BYTES          what a repository's clone may take (default 1
#                            GiB): a fetch is bounded by what is left of it
#                            while it runs, and a head that doesn't fit is
#                            left until a new push
#   MAX_FETCH_MEMORY         a fetch's virtual memory, each process of it, in
#                            bytes (default 1 GiB), where the shell can bound
#                            it (ulimit -v)
#   BRANCHES                 only pull requests into these branches,
#                            space-separated (default every branch)
#   DRAFTS                   false: leave draft pull requests out
#   ONLY_RULES               true: leave out heads that change no file under
#                            a repository's PATHS, LOKI_PATHS, EXPECT or
#                            ALERTMANAGER_CONFIG, and set them no status (a
#                            merge group is run all the same)
#   ONCE                     true: one round, then exit
#   HOOKS_URL                the doorbell's wakes (lapilli hooks), http or
#                            https, a host and a port, no path, query or
#                            credentials, such as http://lapilli-backtest-
#                            wakes.monitoring.svc:8086. Without it nothing is
#                            asked; with it, between rounds, the watch asks
#                            HOOKS_URL/wakes every 2 seconds and lists the
#                            repositories it names, each once in 10 seconds
#                            at most, and not while paused; the rounds go on
#                            every POLL
#   STATUS_URL               the statuses' link, https
#   SERVE_WAIT, SERVE_POLL   as the backtest script reads them (its lib.sh)
#
# What /wakes answers is untrusted: 64 KiB at most, only a 200, each line
# compared byte for byte with the ids this watch keeps ($work/eI/id) and
# never evaluated, put in a command, a URL or a log line (an id already
# watched, as the log names a repository, aside); a line that is no id of
# an entry, is longer than 64 bytes, or lacks its line feed is dropped and
# counted.
#
# For tests alone: WATCH_POLL_MIN (the least POLL, default 30), ROUNDS
# (stop listing after so many rounds), WATCH_SH (the shell the backtest
# script runs with, default /bin/sh), WATCH_WAKE_EVERY (seconds between
# asks, 0 to 2, default 2; 0 asks in each pass of the loop) and
# WATCH_WAKE_ASKS (stop after so many asks, once the rounds' own stop is
# reached too).
#
# Tokens are read from files and given to curl on stdin, and to git by a
# credential helper that reads the file, never on a command line or in a
# URL; curl reads no .curlrc and follows no redirect; no link the host
# gives is followed. What the host answers is checked field by field before
# it is used, and no title, body or branch's name of a pull request's is
# logged.

set -eu
inert() { tr -d '\000-\010\013-\037\177'; }
say() { printf '%s: %s\n' "${recipe:-watch}" "$(printf '%s' "$*" | tr '\n\t' '  ' | inert)" >&2; }
die() { say "$*"; exit 1; }
shown() { head -c 300 "$1" | jq -Rsc . 2>/dev/null || echo '"(unreadable)"'; }
tab=$(printf '\t')

# safe_url URL: https, or plain http to this machine itself, with no user in
# its authority: a token goes nowhere else in the clear.
safe_url() {
  case $1 in
    https://*) rest=${1#https://} ;;
    http://*) rest=${1#http://} ;;
    *) return 1 ;;
  esac
  auth=${rest%%/*}
  case $auth in
    *@* | '' | *[!]A-Za-z0-9.:_[-]*) return 1 ;;
  esac
  case $1 in https://*) return 0 ;; esac
  case $auth in
    127.0.0.1 | 127.0.0.1:* | localhost | localhost:* | '[::1]' | '[::1]':*) return 0 ;;
  esac
  return 1
}
# token_ok TOKEN: visible characters, none a space, 8 KiB at most.
token_ok() {
  [ -n "$1" ] && [ "${#1}" -le 8192 ] && [ -z "$(printf '%s' "$1" | tr -d '\041-\176')" ]
}
capped() { head -c "$(($1 + 1))" >"$2" && [ "$(wc -c <"$2")" -le "$1" ]; }
# seconds DURATION: 90, 90s, 5m, 1h30m: whole seconds; fails otherwise.
seconds() {
  case $1 in '' | *[!0-9dhms]*) return 1 ;; esac
  printf '%s\n' "$1" | awk '{
    s = 0; t = $0
    if (t ~ /^[0-9]+$/) { if (length(t) > 7) exit 1; print t + 0; exit }
    while (length(t)) {
      if (!match(t, /^[0-9]+[dhms]/) || RLENGTH > 8) exit 1
      u = substr(t, RLENGTH, 1); n = substr(t, 1, RLENGTH - 1) + 0
      s += n * (u == "d" ? 86400 : u == "h" ? 3600 : u == "m" ? 60 : 1)
      t = substr(t, RLENGTH + 1)
    }
    print s
  }'
}
now() { date +%s; }
# jq_epoch: jq's epoch, a host's time (2026-12-14T09:00:00Z, or with a
# fraction or an offset) in seconds since 1970; 0 for what isn't one.
# shellcheck disable=SC2034,SC2016 # the host scripts use it; $o is jq's
jq_epoch='def epoch: (if type == "string" then
  (capture("\\A(?<d>[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:?[0-9]{2})?\\z") // null) else null end)
  | if . == null then 0 else (.d + "Z" | fromdateiso8601) - (if (.z // "Z") == "Z" then 0 else (.z | gsub(":"; "")) as $o
    | (($o[1:3] | tonumber) * 3600 + ($o[3:5] | tonumber) * 60) * (if $o[0:1] == "-" then -1 else 1 end) end) end;'

# token_file_ok NAME: the file $token_file, the setting NAME's, holds a
# token.
token_file_ok() {
  token_ok "$(cat "$token_file" 2>/dev/null)" || { say "$1 holds no token: visible characters, no space"; return 1; }
}

# The settings, checked before anything runs.
for v in "RENDER ${RENDER:-}" "RENDER_PREPARE ${RENDER_PREPARE:-}" "PROMTOOL ${PROMTOOL:-}"; do
  [ -z "${v#* }" ] || die "${v%% *}: the watch runs nothing a commit holds: such a repository keeps the CI recipe"
done
: "${LAPILLI_SERVE:?lapilli serve\'s backtest port}"
: "${LAPILLI_SERVE_TOKEN_FILE:?a file holding the watch\'s plain token}"
: "${WATCH_CONFIG:?the JSON file of the repositories watched}"
[ -r "$LAPILLI_SERVE_TOKEN_FILE" ] || die "LAPILLI_SERVE_TOKEN_FILE $LAPILLI_SERVE_TOKEN_FILE can't be read"
[ -r "$WATCH_CONFIG" ] || die "WATCH_CONFIG $WATCH_CONFIG can't be read"
case $LAPILLI_SERVE in http://* | https://*) ;; *) die "LAPILLI_SERVE $LAPILLI_SERVE: want an http or https URL" ;; esac
number_in() { # NAME VALUE LEAST MOST
  case $2 in '' | *[!0-9]* | ??????????*) die "$1 $2: want a number from $3 to $4" ;; esac
  if [ "$2" -lt "$3" ] || [ "$2" -gt "$4" ]; then die "$1 $2: want a number from $3 to $4"; fi
}
yes_no() { # NAME VALUE: 1 or nothing
  case $2 in
    true | 1) echo 1 ;;
    false | 0 | '') ;;
    *) die "$1 $2: want true or false" ;;
  esac
}
poll_min=${WATCH_POLL_MIN:-30}
number_in WATCH_POLL_MIN "$poll_min" 0 30
poll=$(seconds "${POLL:-${poll_default:-60}}") || die "POLL ${POLL:-}: want seconds, or such as 5m"
number_in POLL "$poll" "$poll_min" 3600
parallel=${PARALLEL:-2}
number_in PARALLEL "$parallel" 1 3
max_pulls=${MAX_PULLS:-300}
number_in MAX_PULLS "$max_pulls" 1 1000
max_pages=${MAX_PAGES:-20}
number_in MAX_PAGES "$max_pages" 1 1000
# MAX_PAGES bounds how many pages there are, each up to 16 MiB, not what
# they hold together.
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*) die "MAX_BYTES $max_bytes: want a number of bytes, from 1, of at most 18 digits" ;;
esac
serve_wait=$(seconds "${SERVE_WAIT:-30m}") || die "SERVE_WAIT ${SERVE_WAIT:-}: want seconds, or such as 30m"
stale=$(seconds "${STALE:-45m}") || die "STALE ${STALE:-}: want seconds, or such as 45m"
[ "$stale" -gt "$serve_wait" ] || die "STALE ${STALE:-45m}: want longer than SERVE_WAIT, as a run waits that long"
retries=${RETRIES:-2}
number_in RETRIES "$retries" 0 5
max_clone=${MAX_CLONE_BYTES:-1073741824}
case $max_clone in '' | *[!0-9]* | ????????????????*) die "MAX_CLONE_BYTES $max_clone: want bytes" ;; esac
max_memory=${MAX_FETCH_MEMORY:-1073741824}
case $max_memory in '' | 0* | *[!0-9]* | ????????????????*) die "MAX_FETCH_MEMORY $max_memory: want bytes" ;; esac
drafts=$(yes_no DRAFTS "${DRAFTS:-true}")
only_rules=$(yes_no ONLY_RULES "${ONLY_RULES:-false}")
once=$(yes_no ONCE "${ONCE:-false}")
rounds_most=${ROUNDS:-}
[ -z "$rounds_most" ] || number_in ROUNDS "$rounds_most" 1 1000000
# The doorbell's wakes: nothing secret goes to it (no token is sent), so
# plain http is allowed, as it is for LAPILLI_SERVE.
hooks_url=${HOOKS_URL:-}
wake_every=${WATCH_WAKE_EVERY:-2}
number_in WATCH_WAKE_EVERY "$wake_every" 0 2
wake_asks_most=${WATCH_WAKE_ASKS:-}
[ -z "$wake_asks_most" ] || number_in WATCH_WAKE_ASKS "$wake_asks_most" 1 1000000
wake_noproxy=
if [ -n "$hooks_url" ]; then
  case $hooks_url in
    https://*) hooks_rest=${hooks_url#https://} wake_proto='=https' ;;
    http://*) hooks_rest=${hooks_url#http://} wake_proto='=http' wake_noproxy=1 ;;
    *) die "HOOKS_URL: want an http or https URL" ;;
  esac
  case $hooks_rest in
    '' | :* | *[!]A-Za-z0-9.:_[-]*) die "HOOKS_URL: want a host and a port, with no path, query or credentials" ;;
    *:*) ;;
    *) die "HOOKS_URL: want a host and a port, with no path, query or credentials" ;;
  esac
  hooks_port=${hooks_rest##*:}
  case $hooks_port in '' | *[!0-9]* | ??????*) die "HOOKS_URL: want a port from 1 to 65535" ;; esac
  { [ "$hooks_port" -ge 1 ] && [ "$hooks_port" -le 65535 ]; } || die "HOOKS_URL: want a port from 1 to 65535"
else
  [ -z "$wake_asks_most" ] || die "WATCH_WAKE_ASKS: there is no HOOKS_URL"
fi
[ -z "${STATUS_URL:-}" ] || safe_url "$STATUS_URL" || die "STATUS_URL $STATUS_URL: want an https URL, or http to this machine"
branches=${BRANCHES:-}
case $branches in *[!A-Za-z0-9._/\ -]*) die "BRANCHES: want branch names, space-separated" ;; esac
command -v git >/dev/null 2>&1 || die "no git"
command -v jq >/dev/null 2>&1 || die "no jq"
command -v curl >/dev/null 2>&1 || die "no curl"

# shellcheck source=../backtest/status-words.sh
. "$here/../backtest/status-words.sh"
backtest_sh=$here/../backtest/$script
[ -r "$backtest_sh" ] || die "../backtest/$script is missing: keep recipes/backtest beside recipes/watch"

if [ -n "${WORK_DIR:-}" ]; then
  work=$WORK_DIR
  mkdir -p "$work"
  work=$(CDPATH= cd -- "$work" && pwd -P)
  work_own=
else
  work=$(mktemp -d)
  work_own=1
fi
rm -rf "$work/runs"
mkdir -p "$work/runs" "$work/home"
chmod 700 "$work"
out=$work/answer

# The configuration: {"repositories": [{"repository": ..., "id": ..., the
# recipe's settings}]}. What runs something a commit holds, and what serve
# decides, is refused, and so is a key that isn't known: a gate misspelt
# isn't dropped in silence.
config_flags='FAIL_ON_ERROR FAIL_ON_RECORDING FAIL_ON_EXPECTATIONS FAIL_NO_EXPECTATION FAIL_MISSED FAIL_ROOM BY_WEEK INTERVALS ROOM SWEEP'
# Keys renamed, OLD:NEW each: the old is taken as the new, once said, until
# the next major release (docs/upgrading.md#renamed-names).
config_renamed='EXPECT_REQUIRED:FAIL_NO_EXPECTATION'
config_strings='PATHS LOKI_PATHS EXPECT KEY ALERTMANAGER_CONFIG SINCE TZ RULES_SELECT MAX_TREE_FILES MAX_TREE_BYTES'
[ "$(wc -c <"$WATCH_CONFIG")" -le 65536 ] || die "WATCH_CONFIG: more than 64 KiB"
# In each repository an old key alone moves to the new, and both alike are
# taken, when its value is of the new key's type (a switch is true or false);
# both differing, or a value of another type, stay under the old key, for the
# check below to refuse as the file writes it.
jq -c --arg renamed "$config_renamed" --arg flags "$config_flags" '
  ($renamed | split(" ") | map(split(":"))) as $m | ($flags | split(" ")) as $f
  | if type == "object" and (.repositories | type) == "array" then
      .repositories |= map(if type == "object" then
        reduce $m[] as [$o, $n] (.; if has($o) and (.[$o] | type) == (if ($f | index([$n])) != null then "boolean" else "string" end) and ((has($n) | not) or .[$n] == .[$o]) then .[$n] = .[$o] | del(.[$o]) else . end)
      else . end)
    else . end' "$WATCH_CONFIG" >"$work/config.json" 2>/dev/null || die "WATCH_CONFIG: not JSON"
config=$work/config.json
problem=$(jq -r --arg flags "$config_flags" --arg strings "$config_strings" --arg own "${entry_keys:-}" --arg renamed "$config_renamed" '
  ($flags | split(" ")) as $f | ($strings | split(" ")) as $s | ($own | split(" ")) as $o
  | ($renamed | split(" ") | map(split(":")) | map({key: .[0], value: .[1]}) | from_entries) as $r
  | def plain: type == "string" and length <= 4096 and (test("[\u0000-\u001f\u007f]") | not);
    if type != "object" or (keys != ["repositories"]) or (.repositories | type) != "array" then "want {\"repositories\": [...]} and nothing else"
    elif (.repositories | length) < 1 or (.repositories | length) > 100 then "want 1 to 100 repositories"
    else (.repositories | to_entries[] | (.key + 1 | tostring) as $i | .value
      | if type != "object" then "repository \($i): want an object"
        else . as $repo | (to_entries[] | .key as $k | .value
          | if $k == "RENDER" or $k == "RENDER_PREPARE" or $k == "PROMTOOL" then "repository \($i): \($k): the watch runs nothing a commit holds: such a repository keeps the CI recipe"
            elif $k == "repository" or ($o | index([$k])) != null then (if plain and length > 0 then empty else "repository \($i): \($k): want a name" end)
            elif $r[$k] != null then (if $repo | has($r[$k]) then "repository \($i): \($k) and \($r[$k]) are both given, and differ: \($k) is \($r[$k]) now; keep \($r[$k])"
              elif ($f | index([$r[$k]])) != null then "repository \($i): \($k): want true or false"
              else "repository \($i): \($k): want a string with no control character" end)
            elif $k == "id" then (if (type == "number" and . == floor and . > 0) or (plain and length > 0) then empty else "repository \($i): id: want the repository'"'"'s id" end)
            elif ($f | index([$k])) != null then (if type == "boolean" then empty else "repository \($i): \($k): want true or false" end)
            elif ($s | index([$k])) != null then (if plain or (type == "number" and ($k | startswith("MAX_"))) then empty else "repository \($i): \($k): want a string with no control character" end)
            else "repository \($i): \($k | .[0:64] | tojson): not a setting the watch takes" end),
          (if has("repository") and has("id") then empty else "repository \($i): want repository and id" end)
        end)
    end' "$config" 2>/dev/null) || die "WATCH_CONFIG: not JSON"
[ -z "$problem" ] || die "WATCH_CONFIG: $(printf '%s\n' "$problem" | head -n 1)"
for pair in $config_renamed; do
  n=$(jq -r --arg o "${pair%%:*}" '[.repositories[] | select(has($o))] | length' "$WATCH_CONFIG")
  [ "$n" = 0 ] || say "WATCH_CONFIG: ${pair%%:*} is ${pair#*:} now ($n $([ "$n" = 1 ] && echo repository || echo repositories)); ${pair%%:*} will go in a major release"
done
problem=$(jq -r '[.repositories[] | [(.project // ""), .repository, (.KEY // "default")] | map(ascii_downcase)] | group_by(.) | map(select(length > 1)) | length' "$config")
[ "$problem" = 0 ] || die "WATCH_CONFIG: a repository is named twice with one KEY"
entries=$(jq '.repositories | length' "$config")

# field I KEY: the setting KEY of repository I, as a string; nothing where
# it has none.
field() { jq -r --argjson i "$1" --arg k "$2" '.repositories[$i] | if has($k) then .[$k] | tostring else empty end' "$config"; }

# queues_ok WORDS: 1 to 10 branch names, each a name git and a status's name
# can hold, and among BRANCHES when that is set.
queues_ok() {
  n=0
  set -f
  for b in $1; do
    n=$((n + 1))
    case $b in -* | /* | */ | *//* | *..* | *[!A-Za-z0-9._/-]*) set +f; return 1 ;; esac
    [ "${#b}" -le 200 ] || { set +f; return 1; }
    if [ -n "$branches" ]; then
      found=
      for x in $branches; do [ "$x" != "$b" ] || found=1; done
      [ -n "$found" ] || { set +f; return 1; }
    fi
  done
  set +f
  [ "$n" -ge 1 ] && [ "$n" -le 10 ]
}

i=0
while [ "$i" -lt "$entries" ]; do
  e=$work/e$i
  mkdir -p "$e/state"
  name=$(field "$i" repository)
  rid=$(field "$i" id)
  printf '%s\n' "$name" >"$e/name"
  printf '%s\n' "$rid" >"$e/id"
  key=$(field "$i" KEY)
  case ${key:-default} in *[!A-Za-z0-9._-]*) die "WATCH_CONFIG: repository $((i + 1)): KEY: want letters, digits, dots, dashes and underscores" ;; esac
  printf '%s\n' "${key:-default}" >"$e/key"
  entry_check "$i" || die "WATCH_CONFIG: repository $((i + 1)): repository or id isn't written as $recipe's host writes one (recipes/watch/README.md)"
  queues=$(field "$i" QUEUES)
  [ -z "$queues" ] || queues_ok "$queues" ||
    die "WATCH_CONFIG: repository $((i + 1)): QUEUES: want 1 to 10 branch names (letters, digits and . _ / -), each among BRANCHES when that is set"
  # A group's head gets its status from one run, and the queue merges on the
  # first success: a backtest that failed without failing the job would
  # merge the group unjudged.
  [ -z "$queues" ] || [ "$(field "$i" FAIL_ON_ERROR)" != false ] ||
    die "WATCH_CONFIG: repository $((i + 1)): QUEUES together with FAIL_ON_ERROR false: a merge group whose backtest failed would be given success, and the queue merges on it; take one of the two out"
  # What a kept work directory holds here may be another repository's, the
  # configuration's order or addresses having changed: then it is removed.
  identity="$(clone_url "$i") $(cat "$e/id") $(cat "$e/key")"
  if [ "$identity" != "$(cat "$e/identity" 2>/dev/null)" ]; then
    rm -rf "$e/state" "$e/repo.git" "$e"/page* "$e/size" "$e/heads" "$e/last" "$e/fetching" "$e/repacking" "$e/list" "$e/complete" "$e/counts" "$e/qlist" "$e/qbases" "$e/qok" "$e"/qtimeout.* "$e/qtwo" "$e/qsame"
    mkdir -p "$e/state"
    printf '%s\n' "$identity" >"$e/identity"
  fi
  rm -f "$e/woken" "$e/listed" "$e/qlist" "$e/qbases" "$e/qok"
  # The merge queues to ask, QUEUES: branch names, one line (step 4).
  printf '%s\n' "$(field "$i" QUEUES)" >"$e/queues"
  # The settings the backtest script reads, a line each.
  : >"$e/env"
  for k in $config_flags $config_strings; do
    case $k in SINCE | TZ | RULES_SELECT) continue ;; esac
    v=$(field "$i" "$k")
    [ -z "$v" ] || printf '%s=%s\n' "$k" "$v" >>"$e/env"
  done
  # A backtest that fails fails the status unless the repository says false:
  # a required status passes nothing that wasn't judged.
  [ -n "$(field "$i" FAIL_ON_ERROR)" ] || printf 'FAIL_ON_ERROR=true\n' >>"$e/env"
  [ -n "$(field "$i" PATHS)" ] || die "WATCH_CONFIG: repository $((i + 1)): PATHS: say where the rules are"
  i=$((i + 1))
done

# The ids as the watch keeps them, a line each in the order of the entries:
# what the doorbell's wakes are compared with.
: >"$work/ids"
i=0
while [ "$i" -lt "$entries" ]; do
  cat "$work/e$i/id" >>"$work/ids"
  i=$((i + 1))
done

# The token's file, and what is started, are the watch's own; no git here
# reads a system's or a user's configuration.
umask 077
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0

# The bytes of a block of ulimit -f, 512 in dash and 1024 in bash: written
# past one block, the file says which.
: >"$work/probe"
{ (ulimit -f 1 && head -c 4096 /dev/zero >"$work/probe"); } >/dev/null 2>&1 || :
block=$(wc -c <"$work/probe" | tr -d ' ')
rm -f "$work/probe"
case $block in 512 | 1024) ;; *) die "this shell's ulimit -f bounds no file, so no fetch can be bounded" ;; esac
# A fetch's memory too, where the shell and the system take ulimit -v (macOS
# takes none).
# Taking -v is not applying it: under 20 MiB, awk can't make a string of
# 64 MiB.
memory_bound=
if ! (ulimit -v "$((max_memory / 1024))") >/dev/null 2>&1; then
  say "this shell sets no ulimit -v here: a fetch's memory is bounded by the container's limit alone"
elif (ulimit -v 20480 && awk 'BEGIN { s = "x"; for (i = 0; i < 26; i++) s = s s }') >/dev/null 2>&1; then
  say "this shell's ulimit -v takes no effect here: a fetch's memory is bounded by the container's limit alone"
else
  memory_bound=$((max_memory / 1024))
fi

pause_until=0
backoff=0
# header NAME: the last value of the answer's header NAME.
header() {
  tr -d '\r' <"$work/headers" | awk -v want="$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" '
    { i = index($0, ":"); if (i && tolower(substr($0, 1, i - 1)) == want) { v = substr($0, i + 1); sub(/^ */, "", v) } }
    END { print v }'
}
# read_bytes: what the answers asked for since bytes_start came to. A list
# of pull requests and a head's statuses are each read a page at a time, and
# stop once they pass MAX_BYTES (bytes_over).
read_bytes=0
bytes_start() { read_bytes=0; }
bytes_over() { [ "$read_bytes" -gt "$max_bytes" ]; }
# request METHOD URL [ETAG]: asks the host's API with host_auth's headers,
# the answer in $out, 16 MiB at most (req_max, a merge queue's asks 1 MiB),
# its headers in $work/headers; code is the HTTP status, big for an answer
# past the bound, or failed. A request body is the file req_body names (a
# merge queue's GraphQL query), sent as JSON.
req_max=16777216
req_body=
request() {
  : >"$work/headers"
  rm -f "$work/failed"
  if safe_url "$2"; then
    case $2 in https://*) proto='=https' noproxy= ;; *) proto='=http' noproxy=1 ;; esac
  else
    code=failed
    return 0
  fi
  if { {
    host_auth
    [ -z "${3:-}" ] || printf 'If-None-Match: %s\n' "$3"
    [ -z "$req_body" ] || printf 'Content-Type: application/json\n'
  } | curl -q -sS --max-time 30 --max-filesize "$req_max" --proto "$proto" ${noproxy:+--noproxy '*'} -X "$1" -H @- ${req_body:+--data-binary "@$req_body"} -D "$work/headers" -o - "$2" ||
    echo "$?" >"$work/failed"; } | capped "$req_max" "$out" && [ ! -e "$work/failed" ]; then
    code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$work/headers" | tail -n 1)
    code=${code:-failed}
  elif [ "$(wc -c <"$out")" -gt "$req_max" ] || [ "$(cat "$work/failed" 2>/dev/null)" = 63 ]; then
    # curl's 63: the answer says it is past --max-filesize.
    code=big
  else
    code=failed
  fi
  read_bytes=$((read_bytes + $(wc -c <"$out")))
  limited || :
}
# limited: whether the answer is the host's rate limit, and if so, until
# when nothing more is asked: its Retry-After, or its reset where nothing is
# left, or a minute, doubled each time.
limited() {
  case $code in
    403 | 429) ;;
    2?? | 304)
      backoff=0
      return 1
      ;;
    *) return 1 ;;
  esac
  wait_for=$(header retry-after)
  left=$(header x-ratelimit-remaining)
  [ -n "$left" ] || left=$(header ratelimit-remaining)
  reset=$(header x-ratelimit-reset)
  [ -n "$reset" ] || reset=$(header ratelimit-reset)
  t=$(now)
  case $wait_for in '' | *[!0-9]* | ??????*) wait_for= ;; esac
  case $reset in '' | *[!0-9]* | ????????????*) reset= ;; esac
  if [ -n "$wait_for" ]; then
    pause_until=$((t + wait_for))
  elif [ "$left" = 0 ] && [ -n "$reset" ]; then
    pause_until=$reset
  elif [ "$code" = 429 ] || head -c 4096 "$out" | grep -qi 'rate limit'; then
    backoff=$((backoff > 0 ? backoff * 2 : 60))
    [ "$backoff" -le 3600 ] || backoff=3600
    pause_until=$((t + backoff))
  else
    return 1
  fi
  [ "$pause_until" -le "$((t + 3600))" ] || pause_until=$((t + 3600))
  say "the host's rate limit ($code): nothing more is asked for $((pause_until - t)) seconds"
}
paused() { [ "$(now)" -lt "$pause_until" ]; }

# list I: the open pull requests of repository I, into $e/list, a line each:
# NUMBER HEAD BASE DEFAULT DRAFT FORK SRC, tabs between, - for none, the
# repository's own, the MAX_PULLS newest updated of them, oldest first: a
# fork's is counted and left out here, so that no number of them pushes one
# of the repository's own out of the window. A page past what is read of an
# answer (a description is up to about 1 MiB) is asked for again, the list
# from its start, at half the size, to page_floor; one past it there is
# skipped, and said. The size is tried whole again after STALE. Every field is checked to its form; one that fails skips
# its pull request, counted, its value never logged. A page not changed
# since the last round (304) is taken from then. Fails, keeping the last
# list, when the host does or the repository is another.
list() {
  e=$work/e$1
  repo_default=
  host_repo "$1" || return 1
  : >"$e/list.new"
  size=${page_size:-100}
  if [ -f "$e/size" ]; then
    read -r size since <"$e/size"
    if [ "$(now)" -ge "$((since + stale))" ]; then
      size=${page_size:-100}
      rm -f "$e/size"
    fi
  fi
  page=1
  seen=0
  truncated=
  bytes_start
  while :; do
    if bytes_over; then
      truncated=1
      break
    fi
    url=$(list_url "$page")
    cache=$e/page$size.$page
    etag=
    [ ! -f "$cache.etag" ] || [ ! -f "$cache.json" ] || etag=$(cat "$cache.etag")
    request GET "$url" "$etag"
    case $code in
      304) ;;
      big)
        if [ "$size" -gt "${page_floor:-5}" ]; then
          size=$((size / 2))
          [ "$size" -ge "${page_floor:-5}" ] || size=${page_floor:-5}
          printf '%s %s\n' "$size" "$(now)" >"$e/size"
          say "repository $rid: a page of the list of pull requests is past 16 MiB: asked again at $size a page"
          : >"$e/list.new"
          page=1 seen=0 truncated=
          continue
        fi
        say "repository $rid: page $page of the list is past 16 MiB even at $size a page: that page is skipped, and its pull requests not backtested"
        truncated=1
        seen=$((seen + size))
        [ "$page" -lt "$max_pages" ] || break
        page=$((page + 1))
        continue
        ;;
      2??)
        # Of the answer, what the list is read for is kept and no more:
        # what a fork's author writes fills no disk.
        if ! jq -c "[$list_jq] | map(if type == \"object\" then with_entries(.value |=
            (if type == \"string\" then .[0:300] elif type == \"object\" or type == \"array\" then null else . end)) else . end)" \
          "$out" >"$cache.json" 2>/dev/null; then
          rm -f "$cache.json" "$cache.etag"
          say "repository $rid: the host's list of pull requests isn't as its reference has it"
          return 1
        fi
        rm -f "$cache.next"
        ! jq -e 'type == "object" and (.next // "") != ""' "$out" >/dev/null 2>&1 || : >"$cache.next"
        etag=$(header etag)
        case $etag in *[!\ -~]*) etag= ;; esac
        if [ -n "$etag" ] && [ "${#etag}" -le 256 ]; then
          printf '%s\n' "$etag" >"$cache.etag"
        else
          rm -f "$cache.etag"
        fi
        ;;
      301 | 307 | 308)
        say "repository $rid: the host says it is elsewhere now ($code), as for a renamed repository, and no redirect is followed: put the configuration right"
        return 1
        ;;
      *)
        say "repository $rid: the host didn't list its pull requests ($code): $(shown "$out")"
        return 1
        ;;
    esac
    page_file=$cache.json
    listed=$page_file
    if command -v page_fix >/dev/null 2>&1; then
      page_fix "$listed" "$work/page" || return 1
      listed=$work/page
    fi
    # A branch's name as a status's name can hold it and a fetch's refspec
    # take it; a head as git writes it.
    if ! jq -r --arg rid "$rid" --arg def "$repo_default" "
      def name: type == \"string\" and length <= 200 and test(\"\\\\A[A-Za-z0-9._/][A-Za-z0-9._/-]*\\\\z\") and (test(\"\\\\.\\\\.|//|/\\\\z\") | not);
      def id: (type == \"number\" and . == floor and . > 0) or (type == \"string\" and test(\"\\\\A[A-Za-z0-9{}-]{1,64}\\\\z\"));
      \"count\\t\\(length)\", (.[]
      | if type != \"object\" then \"bad\"
        elif (.into | id) and (.into | tostring) != \$rid then \"moved\"
        else (if (.def == null) then .def = \$def else . end)
        | if (.n | type == \"number\" and . == floor and . >= 1 and . <= 2147483647)
            and (.head | type == \"string\" and test(\"\\\\A([0-9a-f]{40}|[0-9a-f]{64})\\\\z\"))
            and (.into | id) and (.base | name) and (.def | name) and (.draft | type == \"boolean\")
          then [\"ok\", (.n | floor | tostring), .head, .base, .def, (if .draft then \"draft\" else \"-\" end),
            (if (.from | id) and (.from | tostring) == \$rid then \"-\" else \"fork\" end),
            (.src | if type == \"string\" and length <= 255 and test(\"\\\\A[^[:space:][:cntrl:]\\\\\\\\~^:?*\\\\[]+\\\\z\") and (test(\"\\\\.\\\\.\") | not) then . else \"-\" end)] | join(\"\\t\")
          else \"bad\" end
        end)" "$listed" >"$work/items" 2>/dev/null; then
      say "repository $rid: the host's list of pull requests isn't as its reference has it"
      return 1
    fi
    count=$(sed -n "1s/^count$tab//p" "$work/items")
    if grep -q '^moved$' "$work/items"; then
      say "repository $rid: a pull request the host lists is into a repository of another id: the repository of this name is another now (deleted and made again, or renamed); put the configuration right"
      return 1
    fi
    sed 1d "$work/items" >>"$e/list.new"
    seen=$((seen + count))
    list_more "$page" "$count" || break
    own=$(awk -F '\t' '$1 == "ok" && $7 != "fork" && !s[$2]++' "$e/list.new" | wc -l)
    if [ "$own" -ge "$max_pulls" ]; then
      truncated=1
      break
    fi
    if [ "$page" -ge "$max_pages" ]; then
      truncated=1
      break
    fi
    page=$((page + 1))
  done
  bad=$(grep -c '^bad$' "$e/list.new" || :)
  # One number once: a page boundary can show one twice.
  awk -F '\t' '$1 == "ok" && !s[$2]++' "$e/list.new" | cut -f 2- >"$work/listed"
  rm -f "$e/list.new"
  forks=$(awk -F '\t' '$6 == "fork"' "$work/listed" | wc -l | tr -d ' ')
  own=$(awk -F '\t' '$6 != "fork"' "$work/listed" | wc -l | tr -d ' ')
  [ "$own" -le "$max_pulls" ] || truncated=1
  awk -F '\t' -v most="$max_pulls" '$6 != "fork" && n < most { a[++n] = $0 } END { for (; n > 0; n--) print a[n] }' "$work/listed" >"$e/list"
  [ -z "$truncated" ] && : >"$e/complete" || rm -f "$e/complete"
  # What page_fix keeps by pull request goes with the pull request.
  if [ -f "$e/heads" ] && [ -f "$e/complete" ]; then
    awk 'FILENAME == ARGV[1] { split($0, a, "\t"); open[a[1]] = 1; next } $1 in open' "$work/listed" "$e/heads" >"$e/heads.new" &&
      mv "$e/heads.new" "$e/heads"
  fi
  counts="$seen open pull requests; left out: $forks of forks, $bad not as the host's reference has them"
  [ -f "$e/complete" ] || counts="$counts, and those past MAX_PULLS, MAX_PAGES, MAX_BYTES or a skipped page"
  if [ "$counts" != "$(cat "$e/counts" 2>/dev/null)" ]; then
    printf '%s\n' "$counts" >"$e/counts"
    say "repository $rid: $counts"
  fi
  queue_round "$1"
}

# queue_round I: where the host has a merge queue and the repository's
# QUEUES names a branch (step 4), each branch's groups asked of the host
# (list_queue) and put in $e/list before the pull requests, as qN, N the pull
# request the group is of: the same line, the head the group's, the branch
# its queue's, the source the group's ref. Their bases are in $e/qbases. A
# list that failed keeps the last groups (and $e/qok, which says the groups
# of this round are complete, is gone); a repository that is another ends
# the repository's round.
queue_round() {
  e=$work/e$1
  rid=$(cat "$e/id")
  if command -v list_queue >/dev/null 2>&1 && [ -n "$(tr -d ' \t\n' <"$e/queues" 2>/dev/null)" ]; then
    : >"$work/qitems"
    : >"$work/qbases"
    got=0
    set -f
    # shellcheck disable=SC2046 # branch names, checked at the start
    for b in $(tr ' ' '\n' <"$e/queues" | sort -u); do
      list_queue "$1" "$b" || got=$?
      [ "$got" = 0 ] || break
    done
    set +f
    case $got in
      0)
        mv -f "$work/qitems" "$e/qlist"
        mv -f "$work/qbases" "$e/qbases"
        : >"$e/qok"
        ;;
      2) return 1 ;;
      *)
        rm -f "$e/qok"
        failed=1
        ;;
    esac
    if [ -f "$e/qlist" ]; then
      # Groups first: fill starts the first runnable line, and a group is
      # removed from its queue after its timeout while pull requests,
      # PARALLEL of them a round, would keep every group from starting. A
      # pull request whose head is a listed group's head is left out (and
      # counted, by number): its run would share the group's status name
      # and be taken for the group's, against a wider base. The group is
      # never the one left out: that would let a pusher stall the queue.
      # FILENAME, not NR == FNR: with no group waiting, qlist is empty, and
      # NR == FNR would read every pull request as a group's head.
      awk -F '\t' 'FILENAME == ARGV[1] { g[$2] = 1; next } $1 ~ /^q[0-9]/ || !($2 in g)' "$e/qlist" "$e/list" >"$e/list.rest"
      same=$(awk -F '\t' 'FILENAME == ARGV[1] { g[$2] = 1; next } $1 !~ /^q[0-9]/ && ($2 in g) { printf "%s ", $1 }' "$e/qlist" "$e/list")
      same=${same% }
      cat "$e/qlist" "$e/list.rest" >"$e/list.new"
      mv -f "$e/list.new" "$e/list"
      rm -f "$e/list.rest"
      if [ "$same" != "$(cat "$e/qsame" 2>/dev/null)" ]; then
        printf '%s\n' "$same" >"$e/qsame"
        [ -z "$same" ] || say "repository $rid: pull requests $same have a merge group's head as theirs: not backtested as pull requests, the group's run is the one"
      fi
    fi
  fi
  return 0
}
# list_complete NUMBER E: whether the list a pull request or a merge group
# (qN) is of was read whole this round.
list_complete() {
  case $1 in
    q[0-9]*) [ -f "$2/qok" ] ;;
    *) [ -f "$2/complete" ] ;;
  esac
}

# wanted: whether the pull request $number, $base, $draft, $fork is one the
# watch backtests. A fork's never is.
wanted() {
  [ "$fork" = - ] || return 1
  [ -n "$drafts" ] || [ "$draft" = - ] || return 1
  [ -n "$branches" ] || return 0
  for b in $branches; do
    [ "$b" != "$base" ] || return 0
  done
  return 1
}

# The state of each head: $e/state/NUMBER.HEAD/BASE, its slashes as colons,
# holding KIND TRIES WHEN: run (to start), wait (nothing until WHEN), big
# (not fetched again while MAX_CLONE_BYTES and MAX_FETCH_MEMORY are WHEN's,
# CLONE:MEMORY, or less), full (fetched again once no run of its repository
# is busy) or done; TRIES the runs the watch started for it, WHEN the time a wait ends.
state_file() { printf '%s/state/%s.%s/%s' "$1" "$2" "$3" "$(printf '%s' "$4" | tr / :)"; }
put_state() { # FILE KIND TRIES WHEN
  mkdir -p "${1%/*}"
  printf '%s %s %s\n' "$2" "$3" "$4" >"$1"
}
get_state() { # FILE: kind, tries, when
  kind='' tries=0 when=0
  [ ! -f "$1" ] || read -r kind tries when <"$1" || :
}

# look I NUMBER HEAD BASE DEFAULT: what the host says became of this head,
# into its state: done when a status of the recipe's own says a verdict;
# else run, now or once STALE has passed since the last, RETRIES times at
# most.
look() {
  e=$work/e$1
  name=$(cat "$e/name")
  rid=$(cat "$e/id")
  f=$(state_file "$e" "$2" "$3" "$4")
  get_state "$f"
  status_unnamed=
  status_name "$(cat "$e/key")" "$5" "$4"
  if [ -n "$status_unnamed" ]; then
    say "repository $rid: pull request $2 at $3: no status can be named for the branch it goes into: not backtested"
    put_state "$f" done 0 0
    return 0
  fi
  ran=
  [ ! -f "$e/last/$2" ] || read -r ran <"$e/last/$2"
  if [ -n "${own_record:-}" ] || { [ -n "$ran" ] && [ "$ran" != "$3" ]; }; then
    # No status of the host's is read, or one says nothing: another head
    # was run since this one (pushed back to it), and the one comment says
    # that one. The watch's record alone.
    if [ "$tries" -gt "$retries" ]; then
      say "repository $rid: pull request $2 at $3: $tries runs judged nothing: left until a new push"
      put_state "$f" done "$tries" 0
    elif [ "$(now)" -ge "$when" ]; then
      put_state "$f" run "$tries" 0
    else
      put_state "$f" wait "$tries" "$when"
    fi
    return 0
  fi
  watch_token || return 0
  : >"$work/statuses"
  head_statuses "$2" "$3" "$4" "$work/statuses" || return 0
  latest='' latest_at=0 latest_text='' pendings=0 finals=0
  while IFS="$tab" read -r st at text; do
    if [ -z "$latest" ]; then
      latest=$st latest_at=$at latest_text=$text
    fi
    if [ "$st" = pending ]; then pendings=$((pendings + 1)); else finals=$((finals + 1)); fi
  done <"$work/statuses"
  runs=$tries
  [ "$pendings" -le "$runs" ] || runs=$pendings
  [ "$finals" -le "$runs" ] || runs=$finals
  case $latest_at in '' | *[!0-9]*) latest_at=0 ;; esac
  case $latest in
    '')
      if [ "$runs" -eq 0 ]; then
        put_state "$f" run 0 0
        return 0
      fi
      due=$when
      ;;
    pending) due=$((latest_at + stale)) ;;
    *)
      if status_judged "$latest" "$latest_text"; then
        put_state "$f" done "$runs" 0
        return 0
      fi
      due=$((latest_at + stale))
      ;;
  esac
  if [ "$runs" -gt "$retries" ]; then
    say "repository $rid: pull request $2 at $3: $runs runs judged nothing: left until a new push"
    put_state "$f" done "$runs" 0
  elif [ "$(now)" -ge "$due" ]; then
    put_state "$f" run "$runs" 0
  else
    put_state "$f" wait "$runs" "$due"
  fi
}

# reconcile I: repository I's list beside what runs and what was started:
# each head unknown, or waited for long enough, is looked up; a run whose
# pull request moved, changed its base or closed is sent TERM; what is kept
# of heads no longer open is dropped.
reconcile() {
  e=$work/e$1
  rid=$(cat "$e/id")
  for r in $running; do
    d=$work/runs/$r
    read -r ri rn rh rb _ <"$d/meta"
    if [ "$ri" != "$1" ] || [ -e "$d/superseded" ]; then continue; fi
    at=$(awk -F '\t' -v n="$rn" '$1 == n { print $2 " " $3; exit }' "$e/list")
    if [ -n "$at" ]; then
      rm -f "$d/absent"
      [ "$at" = "$rh $rb" ] || supersede "$r" "its head or its base moved"
    elif list_complete "$rn" "$e"; then
      # A page boundary can hide one for a round: gone twice is closed (or,
      # of a merge group, ended).
      if [ -e "$d/absent" ]; then
        supersede "$r" "it is no longer open"
      else
        : >"$d/absent"
      fi
    fi
  done
  : >"$work/open"
  while IFS="$tab" read -r number head base default draft fork src; do
    printf '%s.%s\n' "$number" "$head" >>"$work/open"
    wanted || continue
    f=$(state_file "$e" "$number" "$head" "$base")
    get_state "$f"
    if [ -z "$kind" ]; then
      # Backtested before into another branch: the comment says that
      # comparison, whatever the status of this one's name says.
      others=
      for o in "$e/state/$number.$head"/*; do [ ! -f "$o" ] || others=1; done
      if [ -n "$others" ]; then
        put_state "$f" run 0 0
        continue
      fi
    fi
    paused && continue
    running_has "$1" "$number" "$head" "$base" && continue
    case $kind in
      '') look "$1" "$number" "$head" "$base" "$default" ;;
      wait) [ "$(now)" -lt "$when" ] || look "$1" "$number" "$head" "$base" "$default" ;;
      big)
        if [ "$max_clone" -gt "${when%:*}" ] || [ "$max_memory" -gt "${when#*:}" ]; then
          rm -f "$f"
          look "$1" "$number" "$head" "$base" "$default"
        fi
        ;;
      full) repo_busy "$1" || put_state "$f" run "$tries" 0 ;;
    esac
  done <"$e/list"
  # One state kept a pull request listed: its head's and branch's now.
  while IFS="$tab" read -r number head base _; do
    for o in "$e/state/$number".*/*; do
      [ -f "$o" ] || continue
      [ "$o" = "$(state_file "$e" "$number" "$head" "$base")" ] || rm -f "$o"
    done
  done <"$e/list"
  [ -f "$e/complete" ] || return 0
  # As a run: one updated while the list was read can be missed once, so a
  # head's state goes when two complete lists have left it out.
  for o in "$e/state"/*; do
    [ -d "$o" ] || continue
    if grep -qxF "${o##*/}" "$work/open"; then
      rm -f "$o/.absent"
    elif [ -e "$o/.absent" ]; then
      rm -rf "$o"
    else
      : >"$o/.absent"
    fi
  done
  for o in "$e/last"/*; do
    [ -f "$o" ] || continue
    number=${o##*/}
    kept=
    for s in "$e/state/$number".*; do [ ! -d "$s" ] || kept=1; done
    [ -n "$kept" ] || awk -v n="$number" -F . '$1 == n { found = 1 } END { exit !found }' "$work/open" || rm -f "$o"
  done
}
repo_busy() { # I: whether a run of repository I's is under way
  for r in $running; do
    read -r ri _ <"$work/runs/$r/meta"
    [ "$ri" != "$1" ] || return 0
  done
  return 1
}
running_has() { # I NUMBER HEAD BASE
  for r in $running; do
    [ ! -e "$work/runs/$r/superseded" ] || continue
    read -r ri rn rh rb _ <"$work/runs/$r/meta"
    [ "$ri $rn $rh $rb" != "$1 $2 $3 $4" ] || return 0
  done
  return 1
}
supersede() { # RUN WHY
  d=$work/runs/$1
  read -r ri rn rh rb _ <"$d/meta"
  : >"$d/superseded"
  say "repository $(cat "$work/e$ri/id"): pull request $rn at $rh: the run is cancelled, as $2"
  kill -TERM "$(cat "$d/pid")" 2>/dev/null || :
}

# git_in DIR ARGS...: git in DIR, with no configuration but this: https (or
# http to this machine, for tests) alone, no redirect, no hook, no
# submodule, every object checked, and the token from a helper that reads
# its file.
git_in() {
  g=$1
  shift
  case $git_base in https://*) scheme=https ;; *) scheme=http ;; esac
  authority=${git_base#*://}
  authority=${authority%%/*}
  # shellcheck disable=SC2016 # the helper's own shell reads these
  helper='!f() { test "$1" = get || exit 0; printf "username=%s\npassword=%s\n" "$WATCH_GIT_USER" "$(cat "$WATCH_GIT_TOKEN_FILE")"; }; f'
  # git_exec=exec, in a subshell, makes the subshell git itself, so that
  # ending it ends git.
  ${git_exec:-} env HOME="$work/home" GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 GIT_CONFIG_COUNT=0 \
    WATCH_GIT_USER="$git_user" WATCH_GIT_TOKEN_FILE="$token_file" \
    git -C "$g" -c credential.helper= -c "credential.$scheme://$authority.helper=$helper" \
    -c protocol.allow=never -c "protocol.$scheme.allow=always" -c http.followRedirects=false \
    -c transfer.fsckObjects=true -c fetch.fsckObjects=true -c core.hooksPath=/dev/null -c fetch.recurseSubmodules=false \
    -c gc.auto=0 -c maintenance.auto=false -c http.lowSpeedLimit=1000 -c http.lowSpeedTime=60 "$@"
}

# fetch I NUMBER HEAD BASE SRC: the head and the branch it goes into,
# fetched into repository I's clone; base_sha is the branch's. Fails with 2
# when the head doesn't fit in MAX_CLONE_BYTES or MAX_FETCH_MEMORY, with 3
# when the clone's room is held by what a run is reading, and with 1 when it
# may another time: the fetch failed, or the head fetched isn't HEAD (the
# pull request moved since the list).
#
# What comes in is bounded while it is written, not after: kept as one pack
# (fetch.unpackLimit=1), which ulimit -f holds to the room left. A clone no
# run reads is pruned, and removed and fetched once more before a head is
# said not to fit.
# repack E CLONE --auto|--prune=now: git's gc of CLONE, bounded as a fetch
# is, a file by MAX_CLONE_BYTES, and marked in E: a watch killed meanwhile
# removes the clone when it starts, a cache that it would repack again.
repack() {
  : >"$1/repacking"
  (ulimit -f "$((max_clone / block + 1))" && { [ -z "$memory_bound" ] || ulimit -v "$memory_bound"; } &&
    git_in "$2" -c pack.threads=1 -c pack.windowMemory=64m -c pack.deltaCacheSize=64m \
      -c core.packedGitWindowSize=32m -c core.packedGitLimit=256m \
      -c gc.auto=6700 -c gc.autoDetach=false -c maintenance.autoDetach=false gc "$3" --quiet) >/dev/null 2>&1 || :
  find "$2" -type f -name 'tmp_*' -exec rm -f {} + 2>/dev/null || :
  rm -f "$1/repacking"
}
# unlock CLONE: removes the locks a killed git left (refs, packed-refs,
# index, shallow). No run writes a watch's clone: each has its own.
unlock() {
  [ ! -d "$1" ] || find "$1" -type f -name '*.lock' -exec rm -f {} + 2>/dev/null || :
}
# stoppable PID MARK: waits for PID; a stop asked meanwhile (the trap's)
# removes MARK, as what a stop cuts short is no head's fault, and ends PID.
# Gives PID's status.
stoppable() {
  while :; do
    s=0
    wait "$1" || s=$?
    kill -0 "$1" 2>/dev/null || return "$s"
    if [ -n "$stopping" ]; then
      rm -f "$2"
      kill -TERM "$1" 2>/dev/null || :
    fi
  done
}
fetch() {
  [ -z "${stopping:-}" ] || return 1
  e=$work/e$1
  clone=$e/repo.git
  url=$(clone_url "$1")
  safe_url "$url" || { say "repository $rid: the clone's URL isn't https"; return 1; }
  busy=
  ! repo_busy "$1" || busy=1
  if ! spec=$(head_refspec "$2" "$5"); then
    say "repository $rid: pull request $2: the host names no branch of its head that can be fetched"
    return 1
  fi
  # A ref of each target branch's, named by its hash, so that no branch's
  # name stands in another's way (x, then x/y).
  bref=refs/watch/base/$(printf '%s' "$4" | git hash-object --stdin)
  old=
  [ ! -d "$clone" ] || old=1
  if [ -z "$busy" ] && [ -n "$old" ]; then
    # Packed, and past half the room what nothing names is dropped at once.
    if [ "$(($(du -sk "$clone" | cut -f 1) * 2048))" -gt "$max_clone" ]; then
      repack "$e" "$clone" --prune=now
    else
      repack "$e" "$clone" --auto
    fi
  fi
  while :; do
    # Fetched by its URL, with no remote whose tracking refs git would keep.
    [ -d "$clone" ] || git init --quiet --bare --template= "$clone" || return 1
    blocks=$(((max_clone - $(du -sk "$clone" | cut -f 1) * 1024) / block))
    rc=1
    full=1
    if [ "$blocks" -gt 0 ]; then
      full=
      # The head is named while it is fetched: a watch killed meanwhile, as a
      # container out of memory is, finds the name when it starts. The
      # shell's own word on a signal goes where git's errors do.
      # In the background, so that a stop is heard while it runs.
      printf '%s %s %s\n' "$2" "$3" "$4" >"$e/fetching"
      (ulimit -f "$blocks" && { [ -z "$memory_bound" ] || ulimit -v "$memory_bound"; } &&
        git_exec=exec && git_in "$clone" -c pack.threads=1 -c core.packedGitWindowSize=32m -c core.packedGitLimit=256m \
            -c fetch.unpackLimit=1 -c transfer.unpackLimit=1 fetch --quiet --no-tags \
          --no-recurse-submodules "$url" "+$spec:refs/watch/head" "+refs/heads/$4:$bref" >/dev/null) 2>"$work/git.log" &
      ended=0
      stoppable "$!" "$e/fetching" || ended=$?
      if [ "$ended" = 0 ]; then
        rc=0
      # git itself killed: by SIGKILL (137), the system's out of memory, or
      # by SIGXFSZ (153), the file's bound.
      elif [ "$ended" = 137 ] || [ "$ended" = 153 ] || [ -n "$(find "$clone" -type f -name 'tmp_*' -size +"$((blocks * block - 1))"c 2>/dev/null)" ] ||
        grep -q -i -e 'file too large' -e 'size limit exceeded' -e 'died of signal 25' \
          -e 'out of memory' -e 'cannot allocate memory' -e 'died of signal 9' "$work/git.log"; then
        full=1
      fi
      rm -f "$e/fetching"
      find "$clone" -type f -name 'tmp_*' -exec rm -f {} + 2>/dev/null || :
      [ "$rc" = 0 ] || unlock "$clone"
      [ "$rc" != 0 ] || [ "$(($(du -sk "$clone" | cut -f 1) * 1024))" -le "$max_clone" ] || full=1
    fi
    [ -n "$full" ] || break
    if [ -n "$busy" ]; then
      say "repository $rid: pull request $2: it doesn't fit beside what a run of the repository reads: once no run of it is busy"
      return 3
    fi
    rm -rf "$clone"
    if [ -z "$old" ]; then
      say "repository $rid: pull request $2 at $3: fetching it is past MAX_CLONE_BYTES or MAX_FETCH_MEMORY: left until a new push, or more room"
      return 2
    fi
    old=
  done
  [ -z "$stopping" ] || return 1
  if [ "$rc" != 0 ]; then
    say "repository $rid: pull request $2: the fetch failed: $(sed "s|refs/[^ '\"]*|refs/...|g" "$work/git.log" | shown /dev/stdin)"
    return 1
  fi
  if [ "$(git -C "$clone" rev-parse --verify -q refs/watch/head 2>/dev/null)" != "$3" ]; then
    say "repository $rid: pull request $2 moved since the list: at the next round"
    return 1
  fi
  base_sha=$(git -C "$clone" rev-parse --verify -q "$bref^{commit}") || return 1
}

# changes_rules DIR HEAD BASE I: whether the pull request changes a file of
# repository I's rules.
changes_rules() {
  mb=$(git -C "$1" merge-base "$2" "$3" 2>/dev/null) || return 0
  set -f
  # shellcheck disable=SC2046 # a path each, as the settings name them
  set -- "$1" "$2" $(field "$4" PATHS) $(field "$4" LOKI_PATHS) $(field "$4" EXPECT) $(field "$4" ALERTMANAGER_CONFIG)
  set +f
  g=$1
  h=$2
  shift 2
  ! git --literal-pathspecs -C "$g" diff-tree --quiet -r "$mb" "$h" -- "$@" 2>/dev/null
}

# start I NUMBER HEAD BASE DEFAULT SRC: fetches the head and runs the
# backtest script for it, in a directory and a repository of its own, whose
# objects are the clone's.
start() {
  e=$work/e$1
  rid=$(cat "$e/id")
  f=$(state_file "$e" "$2" "$3" "$4")
  get_state "$f"
  if ! watch_token; then
    put_state "$f" wait "$tries" "$(($(now) + poll))"
    return 0
  fi
  if command -v head_trusted >/dev/null 2>&1; then
    name=$(cat "$e/name")
    trust=0
    head_trusted "$3" "$6" || trust=$?
    if [ "$trust" = 1 ]; then
      say "repository $rid: pull request $2 at $3: its head is no branch of the repository's: left out, as a fork's"
      put_state "$f" wait "$tries" "$(($(now) + stale))"
      return 0
    elif [ "$trust" != 0 ]; then
      put_state "$f" wait "$tries" "$(($(now) + poll))"
      return 0
    fi
  fi
  # A merge group (qN, step 4): its ref is the source, its base the host's.
  group=
  qbase=
  qref=
  case $2 in
    q[0-9]*)
      group=1
      qref=$6
      qbase=$(awk -F '\t' -v n="${2#q}" -v h="$3" '$1 == n && $2 == h { print $3; exit }' "$e/qbases" 2>/dev/null) || qbase=
      if ! printf '%s\n' "$qbase" | grep -Eq '^([0-9a-f]{40}|[0-9a-f]{64})$'; then
        put_state "$f" wait "$tries" "$(($(now) + poll))"
        return 0
      fi
      ;;
  esac
  got=0
  fetch "$1" "$2" "$3" "$4" "$6" || got=$?
  # Cut short by a stop: the head's state is left as it was.
  [ -z "$stopping" ] || return 0
  if [ "$got" = 2 ]; then
    # Kept with this head's state, the bounds it didn't fit in.
    put_state "$f" big "$tries" "$max_clone:$max_memory"
    return 0
  elif [ "$got" = 3 ]; then
    put_state "$f" full "$tries" 0
    return 0
  elif [ "$got" != 0 ]; then
    put_state "$f" wait "$tries" "$(($(now) + poll))"
    return 0
  fi
  next=$((next + 1))
  d=$work/runs/$next
  mkdir -p "$d"
  git init --quiet --bare "$d/repo.git"
  printf '%s\n' "$e/repo.git/objects" >"$d/repo.git/objects/info/alternates"
  git -C "$d/repo.git" update-ref "refs/remotes/origin/$4" "$base_sha"
  git -C "$d/repo.git" update-ref --no-deref HEAD "$3"
  # A group is run whether its rules changed or not: a CI job on merge_group
  # has no paths: filter, and the queue waits for the status.
  if [ -n "$only_rules" ] && [ -z "$group" ] && ! changes_rules "$d/repo.git" "$3" "$base_sha" "$1"; then
    say "repository $rid: pull request $2 at $3 changes no file of the rules: not backtested (ONLY_RULES)"
    put_state "$f" done "$tries" 0
    rm -rf "$d"
    return 0
  fi
  number=$2 head=$3 base=$4 default=$5
  name=$(cat "$e/name")
  entry=$1
  put_state "$f" run "$((tries + 1))" 0
  # The head last run, whose report the comment is to hold.
  mkdir -p "$e/last"
  printf '%s\n' "$3" >"$e/last/$2"
  printf '%s %s %s %s %s %s\n' "$1" "$2" "$3" "$4" "$5" "$((tries + 1))" >"$d/meta"
  mkfifo "$d/log"
  # The run's lines, each with its repository and number; done once every
  # writer of them has ended.
  {
    while IFS= read -r line || [ -n "$line" ]; do
      printf '[%s#%s] %s\n' "$rid" "$2" "$line" | inert >&2
      case $line in
        "$script: set the commit status "*": pending, "*) ;;
        "$script: set the commit status "*) printf '%s\n' "${line#*: *: }" >"$d/outcome" ;;
      esac
    done <"$d/log"
    : >"$d/done"
  } &
  (
    cd "$d" || exit 1
    a_since=$(field "$entry" SINCE)
    a_tz=$(field "$entry" TZ)
    a_select=$(field "$entry" RULES_SELECT)
    # The script is given what it reads, and nothing else.
    set -- "PATH=$PATH" "HOME=$d" "TMPDIR=$d" "GIT_CONFIG_NOSYSTEM=1" "GIT_CONFIG_GLOBAL=/dev/null"
    for v in http_proxy https_proxy no_proxy HTTP_PROXY HTTPS_PROXY NO_PROXY SSL_CERT_FILE CURL_CA_BUNDLE SERVE_WAIT SERVE_POLL SERVE_RETRY_MIN STATUS_URL; do
      eval "x=\${$v:-}"
      [ -z "$x" ] || set -- "$@" "$v=$x"
    done
    while IFS= read -r kv; do
      set -- "$@" "$kv"
    done <"$e/env"
    if [ -n "$group" ]; then
      drive_queue "$d" "$@" "REPO=$d/repo.git" "LAPILLI_SERVE=$LAPILLI_SERVE" "LAPILLI_SERVE_TOKEN_FILE=$LAPILLI_SERVE_TOKEN_FILE" "STATUS=true"
    else
      drive "$d" "$@" "REPO=$d/repo.git" "LAPILLI_SERVE=$LAPILLI_SERVE" "LAPILLI_SERVE_TOKEN_FILE=$LAPILLI_SERVE_TOKEN_FILE" "STATUS=true"
    fi
  ) >"$d/log" 2>&1 &
  printf '%s\n' "$!" >"$d/pid"
  running="$running $next"
  if [ -n "$group" ]; then
    say "repository $rid: merge group $2 at $3: backtesting"
  else
    say "repository $rid: pull request $2 at $3: backtesting"
  fi
}
# exec_script ASSIGNMENT...: the backtest script, with those variables
# alone, and --since, --tz and --rules-select as the repository gives them.
exec_script() {
  set -f
  exec env -i "$@" "${WATCH_SH:-/bin/sh}" "$backtest_sh" ${a_since:+--since "$a_since"} ${a_tz:+--tz "$a_tz"} ${a_select:+--rules-select "$a_select"}
}

# judged_by FILE: whether the run whose last word on its status FILE holds,
# STATE, DESCRIPTION, judged.
judged_by() {
  said=
  [ ! -f "$1" ] || IFS= read -r said <"$1" || :
  case ${said#*, } in 'as the job ended before the backtest did'*) return 1 ;; esac
  status_judged "${said%%,*}" "${said#*, }"
}

# reap: each run that ended: its status read back, and a line of how.
reap() {
  left_running=
  for r in $running; do
    d=$work/runs/$r
    if [ ! -e "$d/done" ]; then
      left_running="$left_running $r"
      continue
    fi
    if wait "$(cat "$d/pid")" 2>/dev/null; then rc=0; else rc=$?; fi
    read -r ri rn rh rb rdef rtries <"$d/meta"
    rid=$(cat "$work/e$ri/id")
    f=$(state_file "$work/e$ri" "$rn" "$rh" "$rb")
    if [ -e "$d/superseded" ]; then
      # Looked up again, should it be asked for again.
      rm -f "$f"
      say "repository $rid: pull request $rn at $rh: cancelled"
    else
      say "repository $rid: pull request $rn at $rh: the backtest script ended ($rc)"
      # Its status says whether it judged; one that left none waits STALE
      # before another run.
      put_state "$f" wait "$rtries" "$(($(now) + stale))"
      if [ -n "${own_record:-}" ] && judged_by "$d/outcome"; then
        put_state "$f" done "$rtries" 0
      else
        paused || look "$ri" "$rn" "$rh" "$rb" "$rdef"
      fi
    fi
    rm -rf "$d"
  done
  running=$left_running
}

# fill: starts runs while there is room, a repository at a time, the oldest
# updated of each first.
fill() {
  # None after a stop: a head whose start it cut short is still to run.
  while [ -z "$stopping" ] && ! paused; do
    n=0
    for r in $running; do n=$((n + 1)); done
    [ "$n" -lt "$parallel" ] || return 0
    pick=
    # A merge group (qN) of any repository first, in turn order, and only
    # then anything runnable: a queue removes a group that waits past its
    # timeout, and runs of one repository's pull requests would hold it.
    for pass in groups all; do
      k=0
      while [ "$k" -lt "$entries" ]; do
        j=$(((turn + k) % entries))
        k=$((k + 1))
        e=$work/e$j
        [ -f "$e/list" ] || continue
        while IFS="$tab" read -r number head base default draft fork src; do
          case $pass:$number in groups:q[0-9]* | all:*) ;; *) continue ;; esac
          wanted || continue
          get_state "$(state_file "$e" "$number" "$head" "$base")"
          [ "$kind" = run ] || continue
          running_has "$j" "$number" "$head" "$base" && continue
          pick="$j $number $head $base $default $src"
          break
        done <"$e/list"
        [ -z "$pick" ] || break
      done
      [ -z "$pick" ] || break
    done
    [ -n "$pick" ] || return 0
    turn=$(((j + 1) % entries))
    set -f
    # shellcheck disable=SC2086 # six words, each checked
    start $pick
    set +f
  done
}

# A head named as being fetched when the watch starts was being fetched when
# it was killed: left, as one that doesn't fit.
i=0
while [ "$i" -lt "$entries" ]; do
  e=$work/e$i
  if [ -f "$e/repacking" ]; then
    say "repository $(cat "$e/id"): the watch was stopped while repacking its clone, out of memory or killed: the clone is removed, to be fetched again"
    rm -rf "$e/repo.git"
    rm -f "$e/repacking"
  fi
  if [ -f "$e/fetching" ]; then
    unlock "$e/repo.git"
    read -r number head base <"$e/fetching" || :
    say "repository $(cat "$e/id"): pull request $number at $head: the watch was stopped while fetching it, out of memory or killed: left until a new push, or more room"
    put_state "$(state_file "$e" "$number" "$head" "$base")" big 0 "$max_clone:$max_memory"
    rm -f "$e/fetching"
  fi
  i=$((i + 1))
done

running=
next=0
turn=0
stopping=
failed=
finish() {
  for r in $running; do
    kill -TERM "$(cat "$work/runs/$r/pid" 2>/dev/null)" 2>/dev/null || :
  done
  [ -z "$work_own" ] || rm -rf "$work"
}
trap finish EXIT
trap 'stopping=1' INT TERM HUP

# The doorbell's wakes. wake_ask asks HOOKS_URL/wakes and, of a 200, marks
# each entry whose id it names, in $e/woken; wake_listed lists and reconciles
# a marked entry alone, once 10 seconds have passed since it was last listed
# (by a round or a wake): a wake within them waits, and is not dropped.
asks=0
next_ask=0
wake_ok=1
wake_dropped=0
wake_said=0
wake_say_at=0
wake_answer=$work/wake.answer
# wake_say_dropped: the lines of an answer that were no id of an entry,
# counted, said when the count changed and not oftener than each minute.
wake_say_dropped() { # [FORCE]: given, said even within the minute
  [ "$wake_dropped" -gt "$wake_said" ] || return 0
  if [ -n "${1:-}" ] || [ "$(now)" -ge "$wake_say_at" ]; then
    say "the doorbell's answers held $((wake_dropped - wake_said)) line(s) that are no repository's id here: dropped"
    wake_said=$wake_dropped
    wake_say_at=$(($(now) + 60))
  fi
}
# wake_take: the answer in $wake_answer (a 200 of 64 KiB at most) read as
# ids, one a line. A line is compared byte for byte, as a pattern given
# with -F -x, and is no more than that. Fails when the answer has a NUL.
wake_take() {
  [ "$(tr -d '\000' <"$wake_answer" | wc -c | tr -d ' ')" = "$(wc -c <"$wake_answer" | tr -d ' ')" ] || return 1
  # A last line with no line feed may be an id cut short: it is no wake.
  if [ -n "$(tail -c 1 "$wake_answer")" ]; then
    sed '$d' "$wake_answer" >"$work/wake.lines"
  else
    cp "$wake_answer" "$work/wake.lines"
  fi
  total=$(wc -l <"$work/wake.lines" | tr -d ' ')
  LC_ALL=C awk 'length($0) >= 1 && length($0) <= 64' "$work/wake.lines" | head -n 200 >"$work/wake.ok"
  matched=0
  if [ -s "$work/wake.ok" ]; then
    LC_ALL=C grep -nxF -f "$work/wake.ok" "$work/ids" >"$work/wake.hit" || :
    matched=$(LC_ALL=C grep -cxF -f "$work/ids" "$work/wake.ok" || :)
    while IFS=: read -r n _; do
      case $n in '' | *[!0-9]*) continue ;; esac
      [ "$n" -ge 1 ] && [ "$n" -le "$entries" ] || continue
      : >"$work/e$((n - 1))/woken"
    done <"$work/wake.hit"
  fi
  wake_dropped=$((wake_dropped + total - matched))
  wake_say_dropped
}
wake_ask() {
  asks=$((asks + 1))
  next_ask=$(($(now) + wake_every))
  rm -f "$work/wake.failed"
  : >"$work/wake.headers"
  wcode=failed
  if { { curl -q -sS --max-time 5 --max-filesize 65536 --proto "$wake_proto" ${wake_noproxy:+--noproxy '*'} -D "$work/wake.headers" -o - "$hooks_url/wakes" ||
    echo "$?" >"$work/wake.failed"; } | capped 65536 "$wake_answer" && [ ! -e "$work/wake.failed" ]; }; then
    wcode=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$work/wake.headers" | tail -n 1)
    wcode=${wcode:-failed}
  fi
  if [ "$wcode" = 200 ] && wake_take; then
    if [ -z "$wake_ok" ]; then
      say "the doorbell answers again"
      wake_ok=1
    fi
  elif [ -n "$wake_ok" ]; then
    say "the doorbell's wakes were not taken ($wcode): the rounds go on every POLL"
    wake_ok=
  fi
}
wake_listed() {
  j=0
  while [ "$j" -lt "$entries" ]; do
    e=$work/e$j
    if [ -f "$e/woken" ] && ! paused; then
      since=$(cat "$e/listed" 2>/dev/null || echo 0)
      case $since in '' | *[!0-9]*) since=0 ;; esac
      if [ "$(now)" -ge "$((since + 10))" ]; then
        rm -f "$e/woken"
        printf '%s\n' "$(now)" >"$e/listed"
        rid=$(cat "$e/id")
        say "repository $rid: woken by the doorbell"
        if ! watch_token; then
          failed=1
        elif list "$j"; then
          reconcile "$j"
        else
          failed=1
        fi
      fi
    fi
    j=$((j + 1))
  done
}

round=0
next_list=0
while :; do
  reap
  if [ -n "$stopping" ]; then
    say "stopping"
    break
  fi
  nolist=
  [ -z "$once" ] || [ "$round" -lt 1 ] || nolist=1
  [ -z "$rounds_most" ] || [ "$round" -lt "$rounds_most" ] || nolist=1
  if [ -z "$nolist" ] && [ "$(now)" -ge "$next_list" ]; then
    next_list=$(($(now) + poll))
    round=$((round + 1))
    j=0
    while [ "$j" -lt "$entries" ]; do
      if ! paused; then
        rid=$(cat "$work/e$j/id")
        printf '%s\n' "$(now)" >"$work/e$j/listed"
        rm -f "$work/e$j/woken"
        if ! watch_token; then
          failed=1
        elif list "$j"; then
          reconcile "$j"
        else
          failed=1
        fi
      fi
      j=$((j + 1))
    done
    [ -z "$once" ] || nolist=1
    [ -z "$rounds_most" ] || [ "$round" -lt "$rounds_most" ] || nolist=1
  fi
  if [ -n "$hooks_url" ] && [ -z "$stopping" ]; then
    if [ -z "$wake_asks_most" ] || [ "$asks" -lt "$wake_asks_most" ]; then
      [ "$(now)" -lt "$next_ask" ] || wake_ask
    fi
    wake_listed
  fi
  fill
  last=
  if [ -n "$once$rounds_most$wake_asks_most" ]; then
    last=1
    [ -z "$once$rounds_most" ] || [ -n "$nolist" ] || last=
    [ -z "$wake_asks_most" ] || [ "$asks" -ge "$wake_asks_most" ] || last=
  fi
  [ -z "$last" ] || [ -n "$running" ] || break
  # With no wait between asks (for tests), a pass asks again at once.
  if [ -n "$hooks_url" ] && [ "$wake_every" = 0 ] && [ -z "$last" ] && { [ -z "$wake_asks_most" ] || [ "$asks" -lt "$wake_asks_most" ]; }; then continue; fi
  sleep 1 &
  wait $! 2>/dev/null || :
done
wake_say_dropped 1
# Asked to stop, each run is sent TERM, so that it cancels its backtest and
# says on its status that it ended, and is waited for.
if [ -n "$stopping" ]; then
  for r in $running; do
    [ -e "$work/runs/$r/superseded" ] || supersede "$r" "the watch is stopping"
  done
  while [ -n "$running" ]; do
    sleep 1
    reap
  done
  exit 0
fi
[ -z "$once" ] || [ -z "$failed" ] || exit 1
