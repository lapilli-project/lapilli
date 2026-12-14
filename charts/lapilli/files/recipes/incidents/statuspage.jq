# A status page's incidents, an array of them as Atlassian Statuspage gives
# them, from GET /v1/pages/{page_id}/incidents or the public
# /api/v2/incidents.json, to Lapilli's. statuspage.sh passes:
#
#   --arg since 1791000000   only incidents that started at or after this, in
#                            seconds since 1970; "" or none for all
#   --arg page p4g31d000000  the page's id, which each incident's id carries
#
# Scheduled maintenances are not incidents and are left out: those with a
# maintenance's status (scheduled, in_progress, verifying, completed), a
# maintenance's impact, or a time they are scheduled for. An incident starts
# at started_at, or else created_at, and ends at resolved_at. The names of
# the components it affected become the label service, one value each, and
# its impact (none, minor, major, critical) the label impact. An incident
# whose start isn't a time is skipped; one whose end isn't, or is before its
# start, is kept with no end, and taken to last an hour. Its id is
# STATUSPAGE-, the page's id and its own; one given twice is one.
include "bounds";

def maintenance:
  (.status | IN("scheduled", "in_progress", "verifying", "completed"))
  or (.impact == "maintenance") or (.impact_override == "maintenance")
  or (.scheduled_for != null and .scheduled_for != "");
def text: select(type == "string" and . != "");

(($ARGS.named.since // "") | if . == "" then null else tonumber end) as $since
| . as $all
| (reduce $all[] as $i ({seen: {}, out: []};
    ($i.id // $i | tojson) as $k
    | if .seen[$k] then . else .seen[$k] = true | .out += [$i] end) | .out) as $records
| [$records[] | . as $i
    | if maintenance then {maintenance: true}
      else
        ([($i.started_at, $i.created_at) | time_of] | .[0]) as $start
        | ([$i.resolved_at | time_of] | .[0]) as $end
        | if $start != null and $since != null and ($start | epoch) < $since then {early: true}
          elif $start == null then {skip: "no started_at or created_at that is a time"}
          elif ($i.id | type) != "string" or ($i.id | test("\\A[A-Za-z0-9_-]{1,28}\\z") | not) then {skip: "no id that reads as one"}
          else
            (if $i.resolved_at == null or $i.resolved_at == "" then {}
             elif $end == null then {why: "resolved_at is not a time"}
             elif ($end | epoch) < ($start | epoch) then {why: "resolved_at is before the start"}
             else {time: $end} end) as $e
            | ([$i.components | arrays | .[] | objects | .name | text | {label: "service", value: .}]
              + [$i.impact | text | {label: "impact", value: .}] | bounded) as $l
            | {incident: ({id: "STATUSPAGE-\($ARGS.named.page)-\($i.id)", title: ([$i.name | text] | (.[0] // "")[:120]), start: $start}
                  + (if $e.time then {end: $e.time} else {} end)
                  + (if $l.labels == {} then {} else {labels: $l.labels} end))}
              + (if $e.why then {noend: $e.why} else {} end)
              + (if $l.cut != "" then {cut: $l.cut} else {} end)
          end
      end] as $rows
| {incidents: ([$rows[] | .incident | values] | sort_by(.start, .id)),
   maintenance: ([$rows[] | select(.maintenance)] | length),
   skipped: [$rows[] | .skip | values],
   noend: [$rows[] | .noend | values],
   cut: [$rows[] | .cut | values],
   found: ([$rows[] | select(.maintenance or .early | not)] | length)}
