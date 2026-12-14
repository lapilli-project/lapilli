# What jira.jq, servicenow.jq and statuspage.jq share: a time that is one,
# and labels held to what Lapilli takes. Read with include "bounds"; and
# jq -L DIR.

# A day, or a time to the second, that comes back the same from seconds since
# 1970: so not 2026-02-30, nor 24:00 or :60.
def real: (if length == 10 then . + "T00:00:00Z" else . + "Z" end) as $u
  | [try ($u | fromdateiso8601 | todateiso8601) catch empty] == [$u];
# A zone written as +0900, as RFC 3339 wants it: +09:00.
def zone: sub("(?<h>[+-][0-9]{2}):?(?<m>[0-9]{2})\\z"; "\(.h):\(.m)");
# Seconds since 1970 of an RFC 3339 time.
def epoch:
  capture("\\A(?<d>[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\\.[0-9]+)?(?<z>Z|[+-][0-9]{2}:[0-9]{2})\\z")
  | (.d + "Z" | fromdateiso8601) - (if .z == "Z" then 0 else ((.z[1:3] | tonumber) * 3600 + (.z[4:6] | tonumber) * 60) * (if .z[0:1] == "-" then -1 else 1 end) end);
# An RFC 3339 time that is one (a real day, an hour to 23, seconds to 59, a
# zone to 23:59), its zone written as RFC 3339 wants it; or nothing.
def time_of:
  if type == "string" and test("\\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{1,9})?(Z|[+-][0-9]{2}:?[0-9]{2})\\z")
  then zone | select((.[:19] | real) and (endswith("Z") or ((.[-5:-3] | tonumber) <= 23 and (.[-2:] | tonumber) <= 59)))
  else empty end;

# Bytes as serve keeps labels: Go writes U+2028 and U+2029 as \u2028, \u2029.
def size: tojson | utf8bytelength + 3 * ([match("[\u2028\u2029]"; "g")] | length);
# Of {label, value} pairs, the labels of an incident: each value once, those
# serve would refuse the incident for (over 256 bytes, past 64 a label, past
# 4 KB of labels in all, as Go writes them) left out, and said in cut.
def bounded:
  reduce .[] as $p ({labels: {}, seen: {}, long: 0, many: 0, big: 0};
    if .seen[$p.label][$p.value] then .
    else .seen[$p.label][$p.value] = true
      | if ($p.value | utf8bytelength) > 256 then .long += 1
        elif (.labels[$p.label] | length) >= 64 then .many += 1
        elif (.labels | .[$p.label] += [$p.value] | size) > 4096 then .big += 1
        else .labels[$p.label] += [$p.value] end
    end)
  | {labels, cut: ([if .long > 0 then "\(.long) over 256 bytes" else empty end,
      if .many > 0 then "\(.many) past 64 a label" else empty end,
      if .big > 0 then "\(.big) past 4 KB in all" else empty end] | join(", "))};
