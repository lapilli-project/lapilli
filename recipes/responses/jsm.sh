#!/bin/sh
# Writes what Jira Service Management says of the pages of a period to stdout, as Lapilli's
# responses file takes it (docs/design/responses.md): each alert created in
# the period is a page, with the alert Alertmanager sent it for (its labels
# in its extra properties, as ../incidents/jira.sh reads them), when it
# was acknowledged, and when and by what it was closed. A person is never
# named. ops.jq says what each is decided from.
#
#   JSM_CLOUD_ID        the site's cloud id (not the organisation's id)
#   JIRA_EMAIL          the account's email
#   JIRA_TOKEN_FILE     a file holding its API token, read-only for alerts
#   SINCE, UNTIL        the period (RFC 3339 in whole seconds, such as
#                       2026-11-08T00:00:00Z), both needed: put.sh writes the
#                       period it was given
#   JSM_QUERY       optional, Jira Service Management's alert search, such as tag: prometheus
#   PLAIN_HTTP          true takes an address over plain http, to any host,
#                       for a self-managed tool reached inside a cluster
#                       (default false: https, or this machine's)
#   JSM_API             the API's address, such as http://tool.monitoring.svc
#                       for a tool reached inside a cluster (default the
#                       tool's own; with PLAIN_HTTP)
#   MAX_PAGES           of 100 alerts, at most (default 1000); Jira Service Management gives
#                       20,000 at most
#   MAX_BYTES           read in all, at most (default 268435456,
#                       256 MiB)
#   MAX_LOGS            alerts whose logs are read, at most (default 500):
#                       the acknowledged ones and the closed ones
#
# An alert's log says who closed it, so it is read for each alert that is
# acknowledged or closed, five pages at most. Past MAX_LOGS the script stops,
# writing nothing: a page left without its log would be taken for one nobody
# answered.
set -eu
here=$(dirname "$0")
inc="$here/../incidents"
: "${JSM_CLOUD_ID:?the cloud id of the site}"
: "${JIRA_EMAIL:?the email of the account}"
: "${JIRA_TOKEN_FILE:?a file holding its API token}"
case $JSM_CLOUD_ID in
  '' | *[!0-9a-fA-F-]*)
    printf 'jsm.sh: JSM_CLOUD_ID is a cloud id: hex digits and dashes\n' >&2
    exit 1
    ;;
esac
: "${SINCE:?the start of the period, such as 2026-11-08T00:00:00Z}"
: "${UNTIL:?the end of the period, such as 2026-11-09T00:00:00Z}"
# The period checked before it reaches a query, and in seconds for Jira Service Management's
# from and to, which are 32-bit.
from=$(printf '%s' "$SINCE" | jq -sRr -L "$here" 'include "responses"; epoch // error("SINCE") | floor') || {
  printf 'jsm.sh: SINCE is an RFC 3339 time, such as 2026-11-08T00:00:00Z\n' >&2
  exit 1
}
to=$(printf '%s' "$UNTIL" | jq -sRr -L "$here" 'include "responses"; epoch // error("UNTIL") | floor') || {
  printf 'jsm.sh: UNTIL is an RFC 3339 time, such as 2026-11-09T00:00:00Z\n' >&2
  exit 1
}
if [ "$from" -ge "$to" ] || [ "$from" -lt 0 ] || [ "$to" -gt 2147483647 ]; then
  printf 'jsm.sh: SINCE is before UNTIL, and both are from 1970 to 2038\n' >&2
  exit 1
fi
api=${JSM_API:-https://api.atlassian.com}/jsm/ops/api/$JSM_CLOUD_ID/v1
# The token goes where api points: over https, or to this machine, for
# tests, and curl speaks no other scheme (proto). Neither is said: a user
# and password before @ would be in the log.
# The scheme may be in capitals, as curl takes it. This machine is
# 127.0.0.1, [::1] or localhost, with a port or not, and no name that only
# starts with one, such as localhost.example.com.
# PLAIN_HTTP=true takes an address over plain http, to any host, for a
# self-managed tool reached inside a cluster: the token is read by
# whatever is on the way there. Off by default.
case ${PLAIN_HTTP:-false} in
  true | false) ;;
  *)
    printf '%s: PLAIN_HTTP is true or false\n' "jsm.sh" >&2
    exit 1
    ;;
esac
proto=
case $api in
  *@*)
    printf 'jsm.sh: JSM_API holds a user or token before @, refused\n' >&2
    exit 1
    ;;
  [Hh][Tt][Tt][Pp][Ss]://*) proto='=https' ;;
  [Hh][Tt][Tt][Pp]://*)
    case ${api#*://} in
      127.0.0.1 | '[::1]' | [Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt]) proto='=http' ;;
      127.0.0.1[/:]* | '[::1]'[/:]* | [Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt][/:]*) proto='=http' ;;
    esac
    [ "${PLAIN_HTTP:-false}" = false ] || proto='=http'
    ;;
esac
if [ -z "$proto" ]; then
  printf 'jsm.sh: JSM_API is not https (PLAIN_HTTP=true takes plain http, to any host)\n' >&2
  exit 1
fi
# secret NAME FILE: what FILE holds, one line with no space. Atlassian
# says nothing of what its tokens are written in, and this one goes
# base64'd, with the email. Neither the token nor what else the file holds
# is said.
secret() {
  s=$(cat "$2")
  # Spaces, tabs and a carriage return after it, as an editor may leave
  # them, are dropped.
  while :; do
    case $s in
      *[[:space:]]) s=${s%?} ;;
      *) break ;;
    esac
  done
  case $s in
    '' | *[[:space:][:cntrl:]]*)
      printf '%s\n' "jsm.sh: $1 doesn't hold a token: one line, with no space" >&2
      exit 1
      ;;
  esac
  printf '%s' "$s"
}
token=$(secret JIRA_TOKEN_FILE "$JIRA_TOKEN_FILE")
auth=$(printf '%s:%s' "$JIRA_EMAIL" "$token" | base64 | tr -d '\n')
max=${MAX_PAGES:-1000}
case $max in
  '' | *[!0-9]* | 0* | ???????????????????*)
    printf '%s: MAX_PAGES is a number of pages, from 1, of at most 18 digits, not %s\n' "jsm.sh" "$max" >&2
    exit 1
    ;;
esac
# What is read is held by jq whole at the end, so it is held to MAX_BYTES
# in all.
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*)
    printf 'jsm.sh: MAX_BYTES is a number of bytes, from 1, of at most 18 digits, not %s\n' "$max_bytes" >&2
    exit 1
    ;;
esac
# within_bytes FILE...: stops once FILEs are more than MAX_BYTES together.
within_bytes() {
  wb_all=0
  for wb_file; do wb_all=$((wb_all + $(wc -c <"$wb_file"))); done
  if [ "$wb_all" -gt "$max_bytes" ]; then
    printf 'jsm.sh: more than %s bytes read in all; stopping, writing nothing (read a shorter period, or raise MAX_BYTES)\n' "$max_bytes" >&2
    exit 1
  fi
}
maxlogs=${MAX_LOGS:-500}
case $maxlogs in
  '' | *[!0-9]*)
    printf 'jsm.sh: MAX_LOGS is a number of alerts, not %s\n' "$maxlogs" >&2
    exit 1
    ;;
esac
all=$(mktemp)
ids=$(mktemp)
logs=$(mktemp)
out=$(mktemp)
got=$(mktemp)
heads=$(mktemp)
failed=$(mktemp)
trap 'rm -f "$all" "$ids" "$logs" "$out" "$got" "$heads" "$failed"' EXIT
trap 'exit 1' INT TERM HUP
# into FILE CURL-ARGUMENTS: curl's answer into FILE, 16 MiB of it at most
# whatever curl's version (before 8.4.0, --max-filesize caps only an
# answer that says its length first), and its HTTP status, as the headers
# curl wrote to $heads (-D) say, on stdout. It fails when curl does, or
# past 16 MiB. curl's stdin is its own, and it reads no .curlrc (-q).
into() {
  i_file=$1
  shift
  : >"$failed"
  { curl -q "$@" -o - || echo x >"$failed"; } | head -c 16777217 >"$i_file"
  if [ "$(wc -c <"$i_file")" -gt 16777216 ]; then
    printf 'jsm.sh: an answer is more than 16 MiB; writing nothing\n' >&2
    return 1
  fi
  [ ! -s "$failed" ] || return 1
  i_code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$heads" | tail -n 1)
  printf '%s' "${i_code:-000}"
}
# get URL: the answer in $got, its status in $code. A 429 is waited out as
# its Retry-After says, two minutes at most, five times a request and ten
# minutes in all a run; without one, 5 seconds, then twice as long each
# time. Called in this shell, not in $(...), which would forget the code.
naps=0
waited=0
get() {
  waits=0
  backoff=5
  while :; do
    code=$(printf 'Authorization: Basic %s\n' "$auth" |
      into "$got" -sS --proto "$proto" --max-time 30 --max-filesize 16777216 -H @- -H 'Accept: application/json' -D "$heads" "$1") || exit 1
    [ "$code" = 429 ] || return 0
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
      printf 'jsm.sh: Jira Service Management still says too many requests after %s waits, %s seconds in all; stopping, writing nothing\n' "$naps" "$waited" >&2
      exit 1
    fi
    sleep "$wait"
    naps=$((naps + 1))
    waited=$((waited + wait))
  done
}
# ok WHAT: the answer in $got is a 2xx, or the script stops.
ok() {
  case $code in
    2??) ;;
    *)
      printf 'jsm.sh: Jira Service Management answered %s %s; writing nothing\n' "$code" "$1" >&2
      exit 1
      ;;
  esac
}
offset=0
pages=0
while :; do
  pages=$((pages + 1))
  if [ "$pages" -gt "$max" ]; then
    printf 'jsm.sh: more than %s pages; stopping, writing nothing (raise MAX_PAGES, or shorten the period)\n' "$max" >&2
    exit 1
  fi
  # Jira Service Management answers the first 20,000 alerts of a search and no more: a page
  # reaching the 20,000th is refused.
  if [ $((offset + 100)) -ge 20000 ]; then
    printf 'jsm.sh: more than 20,000 alerts, as many as Jira Service Management gives; stopping, writing nothing (shorten the period, or narrow JSM_QUERY)\n' >&2
    exit 1
  fi
  url="$api/alerts?size=100&offset=$offset&sort=createdAt&order=asc&from=$from&to=$to"
  [ -z "${JSM_QUERY:-}" ] || url="$url&query=$(printf '%s' "$JSM_QUERY" | jq -sRr @uri)"
  get "$url"
  ok "for the alerts"
  if ! jq -e '(.values | type) == "array"' "$got" >/dev/null 2>&1; then
    printf 'jsm.sh: Jira Service Management answered something that is not a list of alerts; writing nothing\n' >&2
    exit 1
  fi
  jq -c '.values[]' "$got" >>"$all"
  within_bytes "$all" "$logs"
  # The next page is the next offset: a link the API gives isn't followed.
  [ -n "$(jq -r '.links.next // empty' "$got")" ] || break
  offset=$((offset + 100))
done
jq -r -s -L "$here" -L "$inc" -f "$here/ops.jq" --arg prefix JSM --argjson from "$from" --argjson to "$to" --argjson ids true "$all" >"$ids"
# The logs of the acknowledged and closed alerts: the next page is built
# from the address, the alert's id and the cursor, each checked, never
# followed as Jira Service Management gives it.
read=0
gone=0
nocursor=0
while IFS= read -r id; do
  case $id in
    *[!0-9A-Za-z-]* | '')
      printf 'jsm.sh: an alert id that is not letters, digits and dashes; stopping, writing nothing\n' >&2
      exit 1
      ;;
  esac
  read=$((read + 1))
  if [ "$read" -gt "$maxlogs" ]; then
    printf 'jsm.sh: more than %s alerts to read the logs of; stopping, writing nothing (raise MAX_LOGS, or shorten the period)\n' "$maxlogs" >&2
    exit 1
  fi
  after=
  pages=0
  while [ "$pages" -lt 5 ]; do
    pages=$((pages + 1))
    url="$api/alerts/$id/logs?size=100"
    [ -z "$after" ] || url="$url&after=$after"
    get "$url"
    if [ "$code" = 404 ]; then
      # Deleted since it was listed.
      gone=$((gone + 1))
      break
    fi
    ok "for the log of an alert"
    if ! jq -e '(.values // []) | type == "array"' "$got" >/dev/null 2>&1; then
      printf 'jsm.sh: Jira Service Management answered something that is not a log; writing nothing\n' >&2
      exit 1
    fi
    jq -c --arg id "$id" '{id: $id, logs: [.values[]?]}' "$got" >>"$logs"
    within_bytes "$all" "$logs"
    next=$(jq -r '.links.next // empty' "$got")
    [ -n "$next" ] || break
    after=$(printf '%s' "$next" | jq -Rr 'capture("[?&]after=(?<a>[0-9_]+)(&|$)").a // empty')
    if [ -z "$after" ]; then
      nocursor=$((nocursor + 1))
      break
    fi
  done
done <"$ids"
[ "$gone" -eq 0 ] || printf 'jsm.sh: %s alerts were gone when their logs were asked for\n' "$gone" >&2
[ "$nocursor" -eq 0 ] || printf 'jsm.sh: %s alerts whose log gives a next page without a cursor: their first pages are taken\n' "$nocursor" >&2
jq -s -L "$here" -L "$inc" -f "$here/ops.jq" --arg prefix JSM --argjson from "$from" --argjson to "$to" --slurpfile logs "$logs" "$all" >"$out"
jq -r '.said | (select(.noalert > 0) | "jsm.sh: left out \(.noalert) of the \(.alerts) alerts: their extra properties carry no alertname"),
  (select(.unread > 0) | "jsm.sh: \(.unread) closed alerts whose log gives no close by a user or system: kept with no resolve")' "$out" >&2
jq '{responses}' "$out"
