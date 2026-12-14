# ServiceNow's incidents, an array of them as GET /api/now/table/incident
# gives them with sysparm_display_value=all (each field {value,
# display_value}), to Lapilli's. servicenow.sh passes its settings; with
# none, an incident starts at opened_at, ends at resolved_at or else
# closed_at, and its business_service, or else its cmdb_ci, is the label
# service, as these would say:
#
#   --arg start opened_at         fields it starts at, the first holding one
#   --arg end resolved_at,closed_at
#                                 the same for its end
#   --arg labels team=assignment_group
#                                 more labels from fields; one for service
#                                 takes the default's place
#   --arg since 1791000000        only incidents opened at or after this, in
#                                 seconds since 1970
#   --arg instance acme           the instance, which each id carries
#
# A time is the value ServiceNow keeps, in UTC: 2026-11-05 10:30:00. The
# display value, in the time zone of the account, is never read for one. A
# date, as a date field's 2026-11-05, is never taken for a time, and nothing
# after it in the list is tried: neither is anything else a field holds that
# isn't a time. An incident whose start can't be read is skipped; one whose
# end can't be, or is before its start, is kept with no end, and taken to
# last an hour. A canceled incident (state 8, as ServiceNow's base system
# numbers it) is left out, and so is one whose number another has.
#
# A label takes the field's display value, a reference's being the name of
# what it points to; values serve would refuse the incident for are left out
# (bounds.jq).
#
# Given null (jq -n), it checks the settings and gives the fields to ask for.
include "bounds";
def stop($msg): "servicenow.sh: \($msg)\n" | halt_error(1);
def strip: sub("\\A\\s+"; "") | sub("\\s+\\z"; "");
def uniq: reduce .[] as $v ({seen: {}, out: []}; if .seen[$v] then . else .seen[$v] = true | .out += [$v] end) | .out;
# A column's name, or a dotted walk to a referenced record's column, as
# sysparm_fields takes them.
def field($env):
  strip
  | if test("\\A[A-Za-z_][A-Za-z0-9_]{0,79}(\\.[A-Za-z_][A-Za-z0-9_]{0,79}){0,3}\\z") then .
    else stop("\($env) names fields by their column names, such as u_outage_start or assignment_group, not \(tojson)") end;
def fields($env): split(",") | map(field($env));
def mapping:
  if strip == "" then []
  else split(",") | map(. as $m | strip
    | capture("\\A(?<label>[A-Za-z_][A-Za-z0-9_]{0,127})\\s*=(?<field>.*)\\z")
      // stop("SERVICENOW_LABELS maps labels to fields, such as team=assignment_group,priority=priority, not \($m | tojson)")
    | .field |= field("SERVICENOW_LABELS"))
    | if (map(.label) + ["service"] | uniq | length) > 32 then stop("SERVICENOW_LABELS names 31 labels beside service at most, 32 as many as an incident has") else . end
  end;
def raw: if type == "object" then .value else . end;
def shown: (if type == "object" then .display_value else . end)
  | select(type == "string" or type == "number") | tostring | select(. != "");
# What a field holds: {time}, RFC 3339; {why}, a date or something else; or
# {} for nothing.
def when:
  raw
  | if . == null or . == "" then {}
    elif type != "string" then {why: "something other than a time"}
    elif test("\\A[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}\\z") and (sub(" "; "T") | real)
    then {time: (sub(" "; "T") + "Z")}
    elif test("\\A[0-9]{4}-[0-9]{2}-[0-9]{2}\\z") then {why: "a date and no time"}
    else {why: "something other than a time"} end;
# The first of $names, the fields of $f, that holds anything: its time, or why
# it isn't one; {} when none does.
def pick($f; $names; $what):
  first($names[] as $n | ($f[$n] | when) | select(. != {})
      | if .why then {why: "the \($what) field \($n) holds \(.why)"} else . + {field: $n} end)
    // {};
# A record's id: SNOW-, the instance, and its number, or its sys_id where the
# number doesn't read as one or is too long for an id's 64.
def ident($f):
  ("SNOW-" + ($ARGS.named.instance // "" | if . == "" then "" else . + "-" end)) as $head
  | [($f.number, $f.sys_id) | raw | select(type == "string" and test("\\A[A-Za-z0-9._-]{1,48}\\z"))
      | $head + . | select(length <= 64)]
  | .[0];

($ARGS.named.start // "opened_at" | fields("SERVICENOW_START_FIELD")) as $start
| ($ARGS.named.end // "resolved_at,closed_at" | fields("SERVICENOW_END_FIELD")) as $end
| ($ARGS.named.labels // "" | mapping) as $labels
| ([$labels[] | select(.label == "service")] == []) as $default
| (($ARGS.named.since // "") | if . == "" then null else tonumber end) as $since
| if . == null then
    ["sys_id", "number", "short_description", "state", "opened_at"] + $start + $end + [$labels[].field]
    + (if $default then ["business_service", "cmdb_ci"] else [] end) | uniq | join(",")
  else
    . as $all
    # A record moved between pages while they were read is one.
    | (reduce $all[] as $f ({seen: {}, out: []};
        (($f.sys_id | raw) // $f | tojson) as $k
        | if .seen[$k] then . else .seen[$k] = true | .out += [$f] end) | .out) as $records
    | [$records[] | . as $f
        | ($f.opened_at | when) as $o
        | if ($f.state | raw | tostring) == "8" then {canceled: true}
          elif $since != null and $o.time and ($o.time | epoch) < $since then {early: true}
          else
            pick($f; $start; "start") as $s
            | pick($f; $end; "end") as $e
            | ident($f) as $id
            | if $id == null then {skip: "no number or sys_id that reads as one"}
              elif $s.time == null then {skip: ($s.why // "no start in \($start | join(" or "))")}
              else
                (if $e.time and ($e.time | epoch) < ($s.time | epoch) then
                  {why: "the end field \($e.field) is before the start field \($s.field)"} else $e end) as $e
                | ([if $default then
                      first((($f.business_service, $f.cmdb_ci) | shown)) | {label: "service", value: .}
                    else empty end]
                  + [$labels[] as $m | $f[$m.field] | shown | {label: $m.label, value: .}] | bounded) as $l
                | {incident: ({id: $id, title: ([$f.short_description | shown] | (.[0] // "")[:120]), start: $s.time}
                      + (if $e.time then {end: $e.time} else {} end)
                      + (if $l.labels == {} then {} else {labels: $l.labels} end))}
                  + (if $e.why then {noend: $e.why} else {} end)
                  + (if $l.cut != "" then {cut: $l.cut} else {} end)
              end
          end] as $rows
    | (reduce ($rows[] | .incident | values) as $i ({seen: {}, out: [], twice: 0};
        if .seen[$i.id] then .twice += 1 else .seen[$i.id] = true | .out += [$i] end)) as $ids
    # A field a setting names that no record carries is one spelled wrong.
    | ([(if $ARGS.named.start then $start[] else empty end), (if $ARGS.named.end then $end[] else empty end), $labels[].field] | uniq) as $named
    | {incidents: ($ids.out | sort_by(.start, .id)),
       twice: $ids.twice,
       canceled: ([$rows[] | select(.canceled)] | length),
       skipped: [$rows[] | .skip | values],
       noend: [$rows[] | .noend | values],
       cut: [$rows[] | .cut | values],
       found: ([$rows[] | select(.canceled or .early | not)] | length),
       unknown: (if $records == [] then [] else [$named[] | . as $n | select(all($records[]; has($n) | not))] end)}
  end
