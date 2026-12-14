#!/bin/sh
# Runs one of the recipes in ../incidents, the files of the release the
# action is at, and writes the incidents it gives to a file, for the backtest
# action's incidents-from. action.yml runs it in a step of its own, before the
# step that backtests, so that the token is in no process that runs what the
# pull request holds.
#
#   incidents-from.sh FILE
#
#   INCIDENTS_FROM     the recipe's name, such as pagerduty
#   INCIDENTS_TOKEN    the tool's token
#   INCIDENTS_ENV      NAME=value lines, the recipe's other settings: only
#                      those ../incidents/variables.txt lists as env, user or
#                      keyless for it
#   INCIDENTS_SINCE    how far back the backtest replays, such as 14d; the
#                      recipes that read SINCE are given that long before
#                      now, and lapilli's record's lookback and a day more
#   INCIDENTS_ARGS     the action's args, in which --since, --from, --to and
#                      --incidents are refused: the period and the incidents
#                      are the recipe's
#   INCIDENTS_JOB_TOKEN
#                      the job's own token, which the github recipe uses when
#                      INCIDENTS_TOKEN is empty
#   INCIDENTS          refused with INCIDENTS_FROM: lapilli takes one
#                      --incidents
#   LAPILLI_SERVE      refused with INCIDENTS_FROM: serve judges by its own
#
# PATH is rebuilt first, with builtins only (safe-path.sh), without a
# directory of the checkout, and the token leaves the environment before any
# other program runs. The recipe runs in an empty directory, from an empty
# environment but that PATH, a HOME and TMPDIR of its own, the proxy and
# certificate variables the job has, and what INCIDENTS_ENV gives: nothing
# else the job set reaches it. The token is written to a file of mode 0600
# in a directory of mode 0700 that is gone when this ends, even when it is
# ended by a signal, and given to the recipe by the variable variables.txt
# names; it is never put in a command line or said. It is masked
# (::add-mask::) first, each line of it, % and line breaks escaped.
#
# With no token, the recipe isn't run: a pull request from a fork gets no
# secrets, and nothing else stands in. The github recipe is the one that
# stands in: it uses the job's token, the one gh would, which a fork's pull
# request gets read-only and without issues.
set -eu
umask 077

say() { printf 'incidents-from: %s\n' "$*" >&2; }
die() {
  say "$*"
  exit 1
}

[ $# -eq 1 ] || die "usage: incidents-from.sh FILE"
out=$1
case $out in /*) ;; *) die "FILE is an absolute path" ;; esac
# Where this file is, by builtins alone: nothing runs before PATH is safe.
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
# shellcheck source=/dev/null
. "$here/safe-path.sh"
cd "${RUNNER_TEMP:-/tmp}"
recipes=$here/../incidents
table=$recipes/variables.txt

recipe=${INCIDENTS_FROM:-}
token=${INCIDENTS_TOKEN:-}
job_token=${INCIDENTS_JOB_TOKEN:-}
env_lines=${INCIDENTS_ENV:-}
since_input=${INCIDENTS_SINCE:-}
args_input=${INCIDENTS_ARGS:-}
# Nothing else of these goes on: the token leaves the environment here, before
# a program is run.
unset INCIDENTS_TOKEN INCIDENTS_JOB_TOKEN

# mask TOKEN: every line of it, as a workflow command, % and line breaks
# escaped as the runner reads them.
mask() {
  printf '%s\n' "$1" | while IFS= read -r line || [ -n "$line" ]; do
    [ -z "$line" ] || printf '::add-mask::%s\n' "$(printf '%s' "$line" | sed 's/%/%25/g; s/\r/%0D/g')"
  done
}
# Masked first, as the whole of it, whatever else is wrong with it. Give it
# as a secrets. value, which the runner masks before any script runs.
[ -z "$token" ] || mask "$token"
[ -z "$job_token" ] || mask "$job_token"

if [ -z "$recipe" ]; then
  [ -z "$token$env_lines" ] || die "incidents-token and incidents-env are for incidents-from: give it too"
  exit 0
fi
if [ -n "$token" ]; then
  case $token in
    *'
'*) die "incidents-token has more than one line: a token is one line" ;;
  esac
fi
case $recipe in
  *[!a-z0-9-]* | -*) die "$recipe: not the name of a recipe" ;;
esac
if [ ! -f "$table" ] || [ ! -f "$recipes/$recipe.sh" ] || ! awk -v r="$recipe" '$1 == r { f = 1 } END { exit !f }' "$table"; then
  names=$(awk '!/^#/ && NF { print $1 }' "$table" | sort -u | tr '\n' ' ')
  die "incidents-from $recipe: not a recipe of this release; they are: ${names% }"
fi
[ -z "${INCIDENTS:-}" ] || die "incidents-from and incidents are both given: lapilli judges by one incidents file, so give one of them"
[ -z "${LAPILLI_SERVE:-}" ] || die "incidents-from: lapilli serve judges by the incidents it keeps, which a pull request doesn't choose: leave it out with serve-url"

# args: the period and the incidents are the recipe's, not another's. Only a
# word that starts with - is a flag: a flag's value may be one of the names.
set -f
for a in $args_input; do
  case $a in
    -*)
      b=${a#-}
      b=${b#-}
      case $b in
        since | since=* | from | from=* | to | to=* | incidents | incidents=*)
          die "args $a: with incidents-from, the period is since's, and the incidents are the recipe's: leave $a out"
          ;;
      esac
      ;;
  esac
done
set +f

# What the table says of NAME for this recipe: its kind, or nothing.
kind_of() { awk -v r="$recipe" -v n="$1" '$1 == r && $3 == n { print $2; exit }' "$table"; }
# The one name of a kind, for this recipe.
name_of() { awk -v r="$recipe" -v k="$1" '$1 == r && $2 == k { print $3; exit }' "$table"; }

token_file_var=$(name_of token-file)
token_env_var=$(name_of token-env)
# given NAME: whether incidents-env gives the setting NAME a value.
given() { printf '%s\n' "$env_lines" | tr -d '\r' | grep -q "^$1=."; }
# With the recipe's user given, the token is that user's password; with its
# keyless setting, it takes none.
user_var=$(name_of user)
if [ -n "$user_var" ] && given "$user_var"; then
  token_file_var=$(name_of password-file)
fi
keyless_var=$(name_of keyless)
if [ -n "$keyless_var" ] && given "$keyless_var"; then
  token_file_var=
fi
own_url=${GITHUB_SERVER_URL:-https://github.com}
own_host=${own_url#*://}
own_host=${own_host%%/*}
own_host=$(printf '%s' "$own_host" | tr 'A-Z' 'a-z')
used_job_token=
if [ -n "$token_file_var$token_env_var" ] && [ -z "$token" ]; then
  if [ -n "$token_env_var" ] && [ -n "$job_token" ]; then
    token=$job_token
    used_job_token=1
  else
    die "incidents-from $recipe needs incidents-token, which is empty: a pull request from a fork gets no secrets, so run this for pull requests of the repository alone; nothing else is run in its place"
  fi
fi
if [ -z "$token_file_var$token_env_var" ] && [ -n "$token" ]; then
  die "incidents-from $recipe takes no token: leave incidents-token out"
fi

# incidents-env: NAME=value lines, each a setting the recipe documents.
allowed=$(awk -v r="$recipe" '$1 == r && ($2 == "env" || $2 == "user" || $2 == "keyless") { printf "%s ", $3 }' "$table")
seen=
nl='
'
cr=$(printf '\r')
lower() { printf '%s' "$1" | tr 'A-Z' 'a-z'; }
# repo_value VALUE: GITHUB_REPO as [HOST/]OWNER/REPO: a URL's scheme taken
# off and the host's case lowered, or refused.
repo_value() {
  v=$1
  case $v in
    [Hh][Tt][Tt][Pp][Ss]://* | [Hh][Tt][Tt][Pp]://*) v=${v#*://} ;;
  esac
  v=${v%/}
  v=${v%.git}
  case $v in
    *[!A-Za-z0-9._:/-]* | /* | *//* | */*/*/* | '' | */) die "incidents-env: GITHUB_REPO is OWNER/REPO, or HOST/OWNER/REPO" ;;
    */*/*) v=$(lower "${v%%/*}")/${v#*/} ;;
    */*) ;;
    *) die "incidents-env: GITHUB_REPO is OWNER/REPO, or HOST/OWNER/REPO" ;;
  esac
  printf '%s' "$v"
}
given_host=
given_repo=
rest=$env_lines
set --
while [ -n "$rest" ]; do
  case $rest in
    *"$nl"*) line=${rest%%"$nl"*} rest=${rest#*"$nl"} ;;
    *) line=$rest rest= ;;
  esac
  line=${line%"$cr"}
  case $line in
    '') continue ;;
    *=*) ;;
    *) die "incidents-env: a line is NAME=value" ;;
  esac
  name=${line%%=*}
  value=${line#*=}
  case $name in
    '' | [!A-Z]* | *[!A-Z0-9_]*) die "incidents-env: a name is capitals, digits and underscores, the first a capital" ;;
  esac
  case $(kind_of "$name") in
    env | user | keyless) ;;
    token-file | password-file | token-env) die "incidents-env: $name is the token's: give it as incidents-token" ;;
    since | since-date) die "incidents-env: $name is set from since" ;;
    refused) die "incidents-env: $name isn't taken, for $recipe: it is not set from a workflow" ;;
    *) die "incidents-env: $name is not a setting $recipe takes; it takes: ${allowed% }" ;;
  esac
  case " $seen " in
    *" $name "*) die "incidents-env: $name is given twice" ;;
  esac
  seen="$seen $name"
  case $name in
    GH_HOST)
      value=$(lower "$value")
      given_host=$value
      ;;
    GITHUB_REPO)
      # set -e ends this when the value is refused (the message is said).
      value=$(repo_value "$value")
      given_repo=$value
      ;;
  esac
  set -- "$@" "$name=$value"
done

# The github recipe's host: GH_HOST, else the job's own server. Its token is
# for that host: the job's own is refused for another.
if [ "$token_env_var" = GH_TOKEN ]; then
  host=${given_host:-$own_host}
  case $host in
    '' | *[!A-Za-z0-9.:-]*) die "incidents-env: GH_HOST is a host name" ;;
  esac
  repo_host=
  case $given_repo in
    */*/*) repo_host=${given_repo%%/*} ;;
  esac
  if [ -n "$used_job_token" ]; then
    if [ "$host" != "$own_host" ] || { [ -n "$repo_host" ] && [ "$repo_host" != "$own_host" ]; }; then
      die "incidents-from github: the job's own token is for $own_host only, and the host here is ${repo_host:-$host}: give incidents-token for it"
    fi
  fi
  [ -n "$given_host" ] || set -- "$@" "GH_HOST=$host"
  # gh reads GH_TOKEN for github.com and GitHub's hosted data residency
  # hosts, and GH_ENTERPRISE_TOKEN for any other host.
  case ${repo_host:-$host} in
    github.com | *.ghe.com) token_env_var=GH_TOKEN ;;
    *) token_env_var=GH_ENTERPRISE_TOKEN ;;
  esac
fi

# SINCE, for the recipes that read it: that long before now, and what the
# record reaches back (lapilli's RecordLookback, internal/verdict/record.go;
# TestIncidentsFromLookback keeps this equal to it), and a day, for the
# truncation of a step and of a date.
lookback_days=14
slack_days=1
since_kind=$(name_of since)
since_date=$(name_of since-date)
if [ -n "$since_kind$since_date" ] && [ -n "$since_input" ]; then
  secs=$(printf '%s' "$since_input" | awk '
    BEGIN { total = 0 }
    {
      s = $0
      if (s == "") exit 1
      while (s != "") {
        if (!match(s, /^[0-9]+(\.[0-9]+)?[dhms]/)) exit 1
        n = substr(s, 1, RLENGTH - 1) + 0
        u = substr(s, RLENGTH, 1)
        total += n * (u == "d" ? 86400 : u == "h" ? 3600 : u == "m" ? 60 : 1)
        s = substr(s, RLENGTH + 1)
      }
    }
    END { if (total < 1) exit 1; printf "%d", total }') || die "since: want a duration such as 14d, 36h or 1d12h, to read the incidents from"
  extra=$(((lookback_days + slack_days) * 86400))
  max_days=$(name_of max-days)
  if [ -n "$max_days" ] && [ $((secs + extra)) -gt $((max_days * 86400)) ]; then
    die "since $since_input: $recipe documents at most $max_days days of incidents, and the backtest judges a firing by the $lookback_days days before it too: give since of $((max_days - lookback_days - slack_days)) days or less"
  fi
  now=$(date +%s)
  then=$((now - secs - extra))
  fmt=%Y-%m-%dT%H:%M:%SZ
  [ -z "$since_date" ] || fmt=%Y-%m-%d
  since=$(date -u -d "@$then" "+$fmt" 2>/dev/null || date -u -r "$then" "+$fmt") ||
    die "since: couldn't work out the time $since_input before now"
  set -- "$@" "SINCE=$since"
fi

work=$(mktemp -d "${RUNNER_TEMP:-/tmp}/lapilli-incidents-from.XXXXXX")
running=
# The recipe is stopped, what it said shown, and the token's directory gone,
# however this ends: a cancelled job included.
show_err() {
  if [ -s "$work/err" ]; then
    LC_ALL=C tr -d '\000-\010\013-\037\177' <"$work/err" | sed 's/^/  | /' >&2
    : >"$work/err"
  fi
}
finish() {
  # A second signal during the clean-up mustn't cut it short.
  trap "" INT TERM HUP
  # $!, the shell's own note of the recipe: a signal can end this before the
  # next line of the script has run.
  # (+u: it is unset when the signal is before the recipe was started.)
  set +u
  [ -z "$running" ] || [ -z "$!" ] || kill "$!" 2>/dev/null || :
  show_err
  rm -rf "$work"
}
trap finish EXIT
trap 'trap "" INT TERM HUP; exit 1' INT TERM HUP
mkdir "$work/home" "$work/cwd"

set -- "$@" "PATH=$PATH" "HOME=$work/home" "TMPDIR=$work" "LC_ALL=C" "GH_PROMPT_DISABLED=1" "GH_NO_UPDATE_NOTIFIER=1" "GH_CONFIG_DIR=$work/home/gh"
# What the job has for reaching the network, as the job's own.
for v in HTTP_PROXY HTTPS_PROXY NO_PROXY ALL_PROXY http_proxy https_proxy no_proxy all_proxy SSL_CERT_FILE SSL_CERT_DIR CURL_CA_BUNDLE; do
  eval "val=\${$v-}"
  [ -z "$val" ] || set -- "$@" "$v=$val"
done
if [ -n "$token_file_var" ]; then
  printf '%s' "$token" >"$work/token"
  set -- "$@" "$token_file_var=$work/token"
elif [ -n "$token_env_var" ]; then
  # In a file too, read inside the recipe's own environment: argv is shown.
  printf '%s' "$token" >"$work/token"
  set -- "$@" "LAPILLI_TOKEN_SRC=$work/token" "LAPILLI_TOKEN_VAR=$token_env_var"
fi
token=
job_token=

cd "$work/cwd"
# In the background, waited for, so that a signal ends this at once and the
# trap stops the recipe and removes the token.
running=1
# shellcheck disable=SC2016 # the script is the child's, expanded there
env -i "$@" sh -c '
  if [ -n "${LAPILLI_TOKEN_SRC:-}" ]; then
    export "$LAPILLI_TOKEN_VAR=$(cat "$LAPILLI_TOKEN_SRC")"
    unset LAPILLI_TOKEN_SRC LAPILLI_TOKEN_VAR
  fi
  exec sh "$0"
' "$recipes/$recipe.sh" </dev/null >"$work/out" 2>"$work/err" &
rpid=$!
rc=0
wait "$rpid" || rc=$?
running=
# What the recipe said, after a "| ": no line of it starts a workflow command.
show_err
if [ "$rc" -ne 0 ]; then
  die "the $recipe recipe failed (exit $rc): nothing is judged by incidents it didn't give"
fi
rm -f "$out"
mv "$work/out" "$out"
