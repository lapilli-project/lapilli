#!/bin/sh
# Writes a status page's incidents to stdout, as Lapilli's incidents file
# takes them: an Atlassian Statuspage's, through its manage API or its public
# one. Their affected components become the label service, for --match
# service, and their impact the label impact. Written from the documentation,
# read 2026-12-14: the manage API's GET /v1/pages/{page_id}/incidents
# (https://developer.statuspage.io/#operation/getPagesPageIdIncidents), not
# checked against a real account, and the public GET /api/v2/incidents.json,
# which a status page describes at its /api
# (such as https://www.githubstatus.com/api), whose answers were looked at.
#
# The manage API, which gives the page's whole history:
#
#   STATUSPAGE_PAGE_ID     the page's id (API info, in the management UI)
#   STATUSPAGE_TOKEN_FILE  a file holding an API key
#
# Or the public API, which needs no key and gives the 50 most recent only,
# and every one still open:
#
#   STATUSPAGE_PUBLIC_URL  the status page's address, such as
#                          https://status.example.com
#
# Either way:
#
#   SINCE       only incidents that started at or after this: a date such as
#               2026-10-01, taken as UTC, or an RFC 3339 time
#   PLAIN_HTTP  true takes an address over plain http, to any host, for a
#               self-managed tool reached inside a cluster (default false:
#               https, or this machine's)
#   STATUSPAGE_API
#               the API's address, such as http://tool.monitoring.svc for a
#               tool reached inside a cluster (default the tool's own; with
#               PLAIN_HTTP)
#   MAX_PAGES   of 100 incidents from the manage API, at most (default 1000)
#   MAX_BYTES   of the incidents of all the manage API's pages, at most
#               (default 268435456, 256 MiB)
#
# Scheduled maintenances are left out, and counted on stderr, as are what
# else is left out (statuspage.jq). When every incident found is skipped, it
# writes nothing and exits 1. With SINCE, when the public API's list is full
# and the resolved incidents in it don't reach back to it, it writes nothing
# and exits 1 too: incidents of the period may be missing.
set -eu
here=$(dirname "$0")
die() {
  printf 'statuspage.sh: %s\n' "$*" >&2
  exit 1
}
public=${STATUSPAGE_PUBLIC_URL:-}
if [ -n "$public" ]; then
  [ -z "${STATUSPAGE_PAGE_ID:-}${STATUSPAGE_TOKEN_FILE:-}" ] ||
    die "give STATUSPAGE_PUBLIC_URL, or STATUSPAGE_PAGE_ID and STATUSPAGE_TOKEN_FILE, not both"
  setting=STATUSPAGE_PUBLIC_URL
  api=$public
else
  [ -n "${STATUSPAGE_PAGE_ID:-}" ] && [ -n "${STATUSPAGE_TOKEN_FILE:-}" ] ||
    die "give STATUSPAGE_PAGE_ID and STATUSPAGE_TOKEN_FILE, or STATUSPAGE_PUBLIC_URL for the public API"
  case $STATUSPAGE_PAGE_ID in
    *[!A-Za-z0-9]* | ?????????????????????????*) die "STATUSPAGE_PAGE_ID is the page's id: 24 letters and digits at most" ;;
  esac
  setting=STATUSPAGE_API
  api=${STATUSPAGE_API:-https://api.statuspage.io}
fi
# PLAIN_HTTP=true takes an address over plain http, to any host: a key sent
# there is read by whatever is on the way. Off by default.
case ${PLAIN_HTTP:-false} in
  true | false) ;;
  *) die "PLAIN_HTTP is true or false" ;;
esac
# The key goes where api points: over https, or to this machine, for tests,
# and curl speaks no other scheme (proto). Neither is said: a user and
# password before @ would be in the log. The scheme may be in capitals, as
# curl takes it. This machine is 127.0.0.1, [::1] or localhost, with a port
# or not, and no name that only starts with one.
while :; do
  case $api in
    */) api=${api%/} ;;
    *) break ;;
  esac
done
proto=
case $api in
  *@*) die "$setting holds a user or token before @, refused" ;;
  *[?#]* | *[[:space:][:cntrl:]]*) die "$setting is an address alone, with no query, fragment or space" ;;
  [Hh][Tt][Tt][Pp][Ss]://?*) proto='=https' ;;
  [Hh][Tt][Tt][Pp]://*)
    case ${api#*://} in
      127.0.0.1 | '[::1]' | [Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt]) proto='=http' ;;
      127.0.0.1[/:]* | '[::1]'[/:]* | [Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt][/:]*) proto='=http' ;;
    esac
    [ "${PLAIN_HTTP:-false}" = false ] || proto='=http'
    ;;
esac
[ -n "$proto" ] || die "$setting is not https (PLAIN_HTTP=true takes plain http, to any host)"
max=${MAX_PAGES:-1000}
case $max in
  '' | *[!0-9]* | 0* | ???????????????????*) die "MAX_PAGES is a number of pages, from 1, of at most 18 digits, not $max" ;;
esac
# The pages together are read whole by jq at the end.
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*) die "MAX_BYTES is a number of bytes, from 1, of at most 18 digits, not $max_bytes" ;;
esac
since=
if [ -n "${SINCE:-}" ]; then
  since=$(printf '%s' "$SINCE" | jq -sRr -L "$here" 'include "bounds";
    (if test("\\A[0-9]{4}-[0-9]{2}-[0-9]{2}\\z") then . + "T00:00:00Z" else . end)
    | [time_of] | if . == [] then error("SINCE") else .[0] | epoch end' 2>/dev/null) ||
    die "SINCE is a date such as 2026-10-01, or an RFC 3339 time"
fi
# secret NAME FILE: what FILE holds, one line of the characters a token is
# written in, as it goes in a header. Neither the token nor what else the
# file holds is said.
secret() {
  s=$(cat "$2")
  while :; do
    case $s in
      *[[:space:]]) s=${s%?} ;;
      *) break ;;
    esac
  done
  case $s in
    '' | *[!A-Za-z0-9._~+/=-]*) die "$1 doesn't hold a token: one line of letters, digits and - . _ ~ + / =" ;;
  esac
  printf '%s' "$s"
}
token=
[ -n "$public" ] || token=$(secret STATUSPAGE_TOKEN_FILE "$STATUSPAGE_TOKEN_FILE")
all=$(mktemp)
out=$(mktemp)
got=$(mktemp)
heads=$(mktemp)
failed=$(mktemp)
ids=$(mktemp)
trap 'rm -f "$all" "$out" "$got" "$heads" "$failed" "$ids"' EXIT
trap 'exit 1' INT TERM HUP
# into FILE CURL-ARGUMENTS: curl's answer into FILE, 16 MiB of it at most
# whatever curl's version (before 8.4.0, --max-filesize caps only an
# answer that says its length first), and its HTTP status, as the headers
# curl wrote to $heads (-D) say, on stdout. It fails when curl does, or
# past 16 MiB. curl's stdin is its own, it reads no .curlrc (-q), and takes
# no [ or { in an address as a range of them (-g).
into() {
  i_file=$1
  shift
  : >"$failed"
  { curl -q -g "$@" -o - || echo x >"$failed"; } | head -c 16777217 >"$i_file"
  if [ "$(wc -c <"$i_file")" -gt 16777216 ]; then
    printf 'statuspage.sh: an answer is more than 16 MiB; writing nothing\n' >&2
    return 1
  fi
  [ ! -s "$failed" ] || return 1
  i_code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$heads" | tail -n 1)
  printf '%s' "${i_code:-000}"
}
# ask URL: curl's answer into $got, the key, when there is one, on stdin.
ask() {
  if [ -n "$token" ]; then
    printf 'Authorization: OAuth %s\n' "$token" |
      into "$got" -sS --proto "$proto" --max-time 60 --max-filesize 16777216 -H @- -H 'Accept: application/json' -D "$heads" "$1"
  else
    into "$got" -sS --proto "$proto" --max-time 60 --max-filesize 16777216 -H 'Accept: application/json' -D "$heads" "$1" </dev/null
  fi
}
# get URL: the answer in $got, a 2xx. Statuspage says too many requests with
# 420 or 429: waited out as its Retry-After says, two minutes at most, five
# times a request and ten minutes in all a run; without one, 5 seconds, then
# twice as long each time. Called in this shell, not in $(...), which would
# forget the waits.
naps=0
waited=0
get() {
  waits=0
  backoff=5
  while :; do
    code=$(ask "$1") || exit 1
    case $code in
      2??) return 0 ;;
      420 | 429) ;;
      3??) die "the address answered $code, a redirect, which isn't followed: give the address it leads to; writing nothing" ;;
      *) die "the API answered $code; writing nothing" ;;
    esac
    waits=$((waits + 1))
    wait=$(tr -d '\r' <"$heads" | awk 'tolower($1) == "retry-after:" { v = $2 } END { print v }')
    case $wait in
      '' | *[!0-9]*)
        wait=$backoff
        backoff=$((backoff * 2))
        ;;
    esac
    # Leading zeros off: $((...)) would read 08 as octal, and fail.
    wait=${wait#"${wait%%[!0]*}"}
    wait=${wait:-0}
    [ "${#wait}" -le 3 ] && [ "$wait" -le 120 ] || wait=120
    if [ "$waits" -gt 5 ] || [ $((waited + wait)) -gt 600 ]; then
      die "the API still says too many requests after $naps waits, $waited seconds in all; stopping, writing nothing"
    fi
    sleep "$wait"
    naps=$((naps + 1))
    waited=$((waited + wait))
  done
}
if [ -n "$public" ]; then
  get "$api/api/v2/incidents.json"
  jq -se 'length == 1 and (.[0] | type == "object" and (.incidents | type == "array" and all(type == "object")))' "$got" >/dev/null 2>&1 ||
    die "the answer is not a status page's incidents; writing nothing (is STATUSPAGE_PUBLIC_URL the status page's address?)"
  # The page's id, which the ids carry: two pages' don't meet.
  page_id=$(jq -r '.page | objects | .id | strings | select(test("\\A[A-Za-z0-9]{1,24}\\z"))' "$got")
  [ -n "$page_id" ] || die "the answer names no page id; writing nothing (is STATUSPAGE_PUBLIC_URL an Atlassian Statuspage?)"
  jq -c '.incidents[]' "$got" >"$all"
  # The 50 most recent is all it gives, and every one still open, however
  # old. So it is the resolved ones that say how far back a full list
  # reaches: when they don't reach back to SINCE, incidents of the period may
  # be missing. Only a plain yes goes on.
  if [ -n "$since" ]; then
    reaches=$(jq -r -L "$here" --argjson since "$since" 'include "bounds";
      (.incidents | length) < 50
      or ([.incidents[] | select(.status == "resolved" or .status == "postmortem") | .created_at | time_of | epoch]
        | min | . != null and . <= $since)' "$got") || reaches=
    [ "$reaches" = true ] ||
      die "the public API gives the 50 most recent incidents only, and they don't reach back to SINCE; writing nothing (set SINCE later, or read the page with STATUSPAGE_PAGE_ID and STATUSPAGE_TOKEN_FILE)"
  fi
  if [ -z "$since" ] && [ "$(jq '.incidents | length' "$got")" -ge 50 ]; then
    printf 'statuspage.sh: the public API gives the 50 most recent incidents only: older ones are not here\n' >&2
  fi
else
  # The reference gives page and limit, not which number the first page is:
  # the first is asked with no page, then 1, 2 and on, so that none is
  # passed over whichever it is, and one given twice counts once. Only an
  # empty page ends them: a shorter one than asked for may be all the API
  # gives at once.
  page_id=$STATUSPAGE_PAGE_ID
  page=
  pages=0
  : >"$ids"
  while :; do
    pages=$((pages + 1))
    [ "$pages" -le "$max" ] || die "more than $max pages; stopping, writing nothing (raise MAX_PAGES)"
    url="$api/v1/pages/$STATUSPAGE_PAGE_ID/incidents?limit=100"
    [ -z "$page" ] || url="$url&page=$page"
    get "$url"
    jq -se 'length == 1 and (.[0] | type == "array" and all(type == "object"))' "$got" >/dev/null 2>&1 ||
      die "the API answered something that is not a list of incidents; writing nothing"
    n=$(jq 'length' "$got")
    jq -c '.[]' "$got" >>"$all"
    [ "$(wc -c <"$all")" -le "$max_bytes" ] || die "the incidents are more than $max_bytes bytes in all; stopping, writing nothing (raise MAX_BYTES)"
    new=$(jq -r --slurpfile seen "$ids" '([$seen[] | {key: ., value: true}] | from_entries) as $s
      | [.[] | .id | tojson | select($s[.] | not)] | length' "$got")
    jq -c '.[] | .id | tojson' "$got" >>"$ids"
    [ "$n" -gt 0 ] || break
    # Page 1 is the first again when pages are numbered from 1; past it, a
    # page with nothing new would go round.
    [ "$new" -gt 0 ] || [ "$page" = 1 ] || die "the API gave the same page again; stopping, writing nothing"
    page=$((${page:-0} + 1))
    # A key is allowed a request a second.
    sleep 1
  done
fi
jq -s -L "$here" --arg since "$since" --arg page "$page_id" -f "$here/statuspage.jq" "$all" >"$out"
# Counts alone: nothing an incident holds is said.
jq -r 'def by: [group_by(.)[] | "\(.[0]) (\(length))"] | join("; ");
  (select(.maintenance > 0) | "statuspage.sh: left out \(.maintenance) scheduled maintenances"),
  (select(.skipped != []) | "statuspage.sh: skipped \(.skipped | length) of \(.found) incidents: \(.skipped | by)"),
  (select(.noend != []) | "statuspage.sh: kept \(.noend | length) of \(.found) incidents with no end: \(.noend | by)"),
  (select(.cut != []) | "statuspage.sh: kept \(.cut | length) of \(.found) incidents with label values left out: \(.cut | by)")' "$out" >&2
if [ "$(jq '.found > 0 and .incidents == []' "$out")" = true ]; then
  die "every incident found was skipped; writing nothing"
fi
jq '{incidents}' "$out"
