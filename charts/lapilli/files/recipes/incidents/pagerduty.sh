#!/bin/sh
# Writes PagerDuty's incidents to stdout, as Lapilli's incidents file takes
# them. Their services become the label service, for --match service, and
# the alerts linked to each, where Alertmanager put their labels in their
# details, its alerts (docs/design/links.md).
#
#   PAGERDUTY_TOKEN_FILE  a file holding a read-only REST API key
#   SINCE, UNTIL          the period (ISO 8601; six months at most); PagerDuty's
#                         default, the last month, when not given
#   PLAIN_HTTP            true takes an address over plain http, to any host,
#                         for a self-managed tool reached inside a cluster
#                         (default false: https, or this machine's)
#   PAGERDUTY_API         the API's address, such as
#                         http://tool.monitoring.svc for a tool reached inside
#                         a cluster (default the tool's own; with PLAIN_HTTP)
#   MAX_PAGES             of 100 incidents, at most (default 1000)
#   MAX_BYTES             read in all, at most (default 268435456,
#                         256 MiB)
#   ALERTS                yes (default) to read each incident's alerts, or no
#   ALERT_LABELS          the labels an alert keeps, comma-separated, such as
#                         service,namespace (default all its details give)
#   MAX_ALERT_REQUESTS    for alerts, at most (default 2000)
set -eu
here=$(dirname "$0")
api=${PAGERDUTY_API:-https://api.pagerduty.com}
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
    printf '%s: PLAIN_HTTP is true or false\n' "pagerduty.sh" >&2
    exit 1
    ;;
esac
proto=
case $api in
  *@*)
    printf 'pagerduty.sh: PAGERDUTY_API holds a user or token before @, refused\n' >&2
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
  printf 'pagerduty.sh: PAGERDUTY_API is not https (PLAIN_HTTP=true takes plain http, to any host)\n' >&2
  exit 1
fi
: "${PAGERDUTY_TOKEN_FILE:?a file holding a PagerDuty API key}"
# secret NAME FILE: what FILE holds, one line of the characters a token
# is written in (a Bearer token's, RFC 6750), as it goes in a header.
# Neither the token nor what else the file holds is said.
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
    '' | *[!A-Za-z0-9._~+/=-]*)
      printf '%s\n' "pagerduty.sh: $1 doesn't hold a token: one line of letters, digits and - . _ ~ + / =" >&2
      exit 1
      ;;
  esac
  printf '%s' "$s"
}
token=$(secret PAGERDUTY_TOKEN_FILE "$PAGERDUTY_TOKEN_FILE")
all=$(mktemp)
ids=$(mktemp)
linked=$(mktemp)
out=$(mktemp)
got=$(mktemp)
heads=$(mktemp)
failed=$(mktemp)
trap 'rm -f "$all" "$ids" "$linked" "$out" "$got" "$heads" "$failed"' EXIT
trap 'exit 1' INT TERM HUP
# held CURL-ARGUMENTS: curl's answer on stdout, of a 2xx alone, and 16
# MiB of it at most whatever curl's version (before 8.4.0, --max-filesize
# caps only an answer that says its length first). Past it, with curl
# failing, or of any other answer, a redirect among them, which curl
# doesn't follow, it fails, saying so. curl's stdin is its own, and it
# reads no .curlrc (-q).
held() {
  : >"$failed"
  { curl -q "$@" -D "$heads" -o - || echo x >"$failed"; } | head -c 16777217 >"$got"
  if [ "$(wc -c <"$got")" -gt 16777216 ]; then
    printf 'pagerduty.sh: an answer is more than 16 MiB; writing nothing\n' >&2
    return 1
  fi
  [ ! -s "$failed" ] || return 1
  h_code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$heads" | tail -n 1)
  case $h_code in
    2??) cat "$got" ;;
    *)
      printf 'pagerduty.sh: the API answered %s; writing nothing\n' "${h_code:-nothing}" >&2
      return 1
      ;;
  esac
}
max=${MAX_PAGES:-1000}
case $max in
  '' | *[!0-9]* | 0* | ???????????????????*)
    printf '%s: MAX_PAGES is a number of pages, from 1, of at most 18 digits, not %s\n' "pagerduty.sh" "$max" >&2
    exit 1
    ;;
esac
# What is read is held by jq whole at the end, so it is held to MAX_BYTES
# in all.
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*)
    printf 'pagerduty.sh: MAX_BYTES is a number of bytes, from 1, of at most 18 digits, not %s\n' "$max_bytes" >&2
    exit 1
    ;;
esac
# within_bytes FILE...: stops once FILEs are more than MAX_BYTES together.
within_bytes() {
  wb_all=0
  for wb_file; do wb_all=$((wb_all + $(wc -c <"$wb_file"))); done
  if [ "$wb_all" -gt "$max_bytes" ]; then
    printf 'pagerduty.sh: more than %s bytes read in all; stopping, writing nothing (read a shorter period, or raise MAX_BYTES)\n' "$max_bytes" >&2
    exit 1
  fi
}
alerts=${ALERTS:-yes}
maxreq=${MAX_ALERT_REQUESTS:-2000}
case $alerts in
  yes | no) ;;
  *)
    printf 'pagerduty.sh: ALERTS is yes or no\n' >&2
    exit 1
    ;;
esac
case $maxreq in
  '' | *[!0-9]*)
    printf 'pagerduty.sh: MAX_ALERT_REQUESTS is a number of requests\n' >&2
    exit 1
    ;;
esac
offset=0
pages=0
while :; do
  pages=$((pages + 1))
  if [ "$pages" -gt "$max" ]; then
    printf 'pagerduty.sh: more than %s pages; stopping, writing nothing (raise MAX_PAGES, or shorten the period)\n' "$max" >&2
    exit 1
  fi
  url="$api/incidents?limit=100&offset=$offset&sort_by=created_at:asc"
  [ -z "${SINCE:-}" ] || url="$url&since=$(printf '%s' "$SINCE" | jq -sRr @uri)"
  [ -z "${UNTIL:-}" ] || url="$url&until=$(printf '%s' "$UNTIL" | jq -sRr @uri)"
  # The token goes on stdin, not the command line, where ps would show it.
  page=$(printf 'Authorization: Token token=%s\n' "$token" |
    held -fsS --proto "$proto" --max-time 30 --max-filesize 16777216 -H @- -H 'Accept: application/vnd.pagerduty+json;version=2' "$url")
  printf '%s' "$page" | jq -c '.incidents[]' >>"$all"
  within_bytes "$all" "$linked"
  [ "$(printf '%s' "$page" | jq -r '.more')" = true ] || break
  offset=$((offset + 100))
done
if [ "$alerts" = yes ]; then
  jq -r -s -L "$here" -f "$here/pagerduty.jq" --argjson ids true "$all" >"$ids"
  requests=0
  while IFS= read -r id; do
    # An id goes in a path: PagerDuty's are letters and digits.
    case $id in
      '' | *[!A-Za-z0-9]*)
        printf 'pagerduty.sh: an incident id that is not letters and digits; stopping, writing nothing\n' >&2
        exit 1
        ;;
    esac
    offset=0
    while :; do
      requests=$((requests + 1))
      if [ "$requests" -gt "$maxreq" ]; then
        printf 'pagerduty.sh: more than %s requests for alerts; stopping, writing nothing (raise MAX_ALERT_REQUESTS, shorten the period, or set ALERTS=no)\n' "$maxreq" >&2
        exit 1
      fi
      page=$(printf 'Authorization: Token token=%s\n' "$token" |
        held -fsS --proto "$proto" --max-time 30 --max-filesize 16777216 -H @- -H 'Accept: application/vnd.pagerduty+json;version=2' "$api/incidents/$id/alerts?limit=100&offset=$offset")
      printf '%s' "$page" | jq -c --arg id "$id" '{id: $id, alerts: [.alerts[]?]}' >>"$linked"
      within_bytes "$all" "$linked"
      [ "$(printf '%s' "$page" | jq -r '.more')" = true ] || break
      offset=$((offset + 100))
    done
  done <"$ids"
fi
jq -s -L "$here" -f "$here/pagerduty.jq" --slurpfile linked "$linked" --arg alert_labels "${ALERT_LABELS:-}" "$all" >"$out"
jq -r -L "$here" 'include "alerts"; said("pagerduty.sh"; "their details carry no alertname")' "$out" >&2
jq '{incidents}' "$out"
