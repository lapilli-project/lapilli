# Teams and reports

What `lapilli serve` tells whom: teams and what they own, the weekly digest,
reports on a schedule, and notices to Slack, Google Chat and a webhook. What
it keeps and shows is in [Keep judging](serve.md).

## Teams, quiet windows and tasks

It isn't only to look at. Teams own rules (by a note, a name pattern, or
labels, in that order: a team that owns by labels can't take a rule another
team's pattern names) and incidents, so the dashboard, the rules and the tasks can be shown for
one team. Rules that say whose they are in a label (`team`, `owner`,
`squad`, or those `--team-labels` names) make their teams with one press:
the Teams page suggests one for each value on rules no team owns, and a
rule's page says how its team was found. A rule keeps a note: its team, whether to keep, tune or retire
it, its runbook. A quiet window (a deploy, maintenance, a load test)
excuses the firings in it that caught nothing, so expected noise doesn't
weigh on a rule's precision. A suggestion on the dashboard becomes a task
with a press, with a team, an assignee, a due date, a status and a link
to the issue in your tracker, and rules, incidents and tasks take
comments. A quiet window can repeat every day or every week, for a
nightly batch or a weekly release; every month, on a day (`15`), the last
(`last`) or a weekday of the month (`first sat`), for maintenance; or by a
cron expression (`0 2 * * 6`), hourly at most. Its start and end are its
first repeat, which must be one of its schedule's times, and each repeat is
shorter than the time between two; daylight saving is counted on the
calendar, as the reports' is. A quiet window can also be a team's: it
excuses only the firings of rules the team owns, and its page names the
team of each firing it excused. A team can keep its own working hours,
hours asleep and time zone, or its shifts (on the teams page, or
`work_hours`, `sleep_hours`, `tz` and `shifts` in the teams API): its rules'
firings that caught nothing are counted asleep and off hours by those, every
other rule's by `--work-hours`, `--sleep-hours`, `--tz` and `--shifts`. All of it is in the same ledger,
through the UI or the API; see [docs/design/work.md](design/work.md).

## Where the weekly digest goes

The weekly digest can go where each team reads it. `--team-digest TEAM=FILE`
posts a team its own rules and incidents, to the Slack-style incoming webhook
whose URL is in the file, and a team nothing happened to hears nothing.
`--notify-webhook-file` gets `digest.ready`, for everyone and for each team, with
the numbers as JSON and the report as `text`, for any chat or script to pass on.
`firings` is `caught` and `nothing` together, the firings not judged in
`nothing` as they always were, and `unjudged` says how many of them there
were: the text says those apart from the firings that caught nothing.
`text` is the report as written, from rule names and incident titles others
wrote, so escape it for where it goes; `slack_text` is it as the Slack digest
posts it, with mentions and links escaped, whatever `--chat-format` says. The other fields that name things
(`noisy_rules`, `spare_rules`, `sources`, `notifications.most_for_nothing`,
`notifications.by_receiver`) are as written too: escape them as well. What
is escaped in what Lapilli posts to a Slack-style webhook goes by its chat's
format ([below](#teams-and-google-chat)); with the default, `slack`, only
Slack's markup is escaped (`<!channel>`, `<@U…>`, `<URL|text>`): a chat that
takes it and reads markup of its own, such as Mattermost or Rocket.Chat,
may read a mention (`@channel`, `@all`, `@here`) or a Markdown link (text in
brackets, a URL after it in parentheses) in a rule's name or an incident's
title as one, notifying a channel or linking elsewhere. Post there through
something that escapes it for that chat.
Over twelve weeks, the digest also names the rules that are spare. With any
catch judged only by an impact signal that reads a metric the rule reads too
([impact](impact.md#a-signal-that-reads-the-alerts-metric-too)), it says so in
a line with the lines about precision, in `--lang`, a team's over its own
rules, and `white_own_metric` is a field of `digest.ready`; with none, it is
as it was.

The text starts, after the report's first lines, with what to do
([design](design/digest.md)): the overview's What to look at
for whom the digest is for (eight items at most, less those about incidents
no alert caught and about impact windows), then `Missed:` for each of the
week's incidents no alert caught (five at most, the latest first, each with
the rules that nearly caught it and the change that would have), `Impact
windows to decide:` over the last four weeks, and `Tasks:` with the overdue
ones and then the open ones last changed, five at most. With none of them it
is one line, "Nothing to look at this week." The pages are linked under
`--external-url`. Each line is cut at 300 characters, with an ellipsis in the
rule name or title.

`digest.ready` also carries `numbers`, which has what a section of a report
has, for the week: `look` (`items`, each with `kind`, `rule`, `incident`,
`text`, `do`, `window` and `url`, empty without `--external-url`;
`impact_windows_to_decide`; `tasks`, with `open`, `overdue`, `done` and
`items`, each with `id`, `title`, `due`, `overdue` and `url`), `summary` (the
week before it is the one before), `noise`, and `missed` (each incident with
`near_misses`, each a `rule` and its `change`; `near_misses` counts the rules
that nearly caught them; ten incidents at most, `more` when there are more).
The text's tables line up only in a fixed-width font in which a wide
character (Korean, Japanese) is two columns, as a terminal's: a mail or a
page that pastes them won't line up, so build those from `numbers`. Fields
that name things are as written, as above.

## Teams and Google Chat

`--chat-format [NAME=]FORMAT` (repeatable) says what a Slack-style
destination's chat takes: `slack`, the default; `teams`, a Microsoft Teams
Workflows webhook, sent an Adaptive Card; or `google-chat`, a Google Chat
space's webhook. `FORMAT` alone is for every Slack-style destination, and
`NAME=FORMAT` for one, over that, in whatever order: `slack`
(`--slack-webhook-file`), `team:TEAM` (`--team-digest`) or a `--report-dest`'s
name. The webhooks that take JSON (`--notify-webhook-file`, `--webhook-dest`)
have none. In the chart, `report.chatFormat` and `serve.chatFormats`
(`{team:payments: teams}`). `lapilli verdict --chat-format FORMAT` says it
for its report.

```sh
lapilli serve … --slack-webhook-file /run/secrets/chat --chat-format google-chat \
  --team-digest payments=/run/secrets/payments --chat-format team:payments=teams
```

In a Teams card, a report and a line are shown as written, with no Markdown
read, a report in a fixed-width font; a link is a line of its own. In Google
Chat, a report is in a code block, and a zero-width space follows each `<`
of a name from outside, so that it mentions no one and links nowhere;
`*`, `_` and `~` in a name may still show as formatting. A template is the
chat's markup, as the admin wrote it: Markdown in a Teams card, Google
Chat's own in Google Chat, with each field's value escaped for it. A post is
cut, ending `…`, to what the chat takes (27,000 bytes in Teams, 31,000 in
Google Chat); Google Chat takes about one message a second in a space, and a
post it refuses is tried again, as any is.

These formats are checked against the vendors' documentation and test
servers, not yet against a real Teams or Google Chat space.

## Reports on a schedule

Reports go on schedules people set themselves, on the Reports page or with
`/api/v1/reports`: `daily@09:00`, `weekly mon@09:00`, `monthly 1@09:00` (or
`last`), or a cron expression such as `0 9 * * 1-5`, hourly at most, in the
ledger's zone or the team's. A preset covers the day, the week from Monday or
the month before it; a cron expression, the time since the one before, or a
span given with it (`24h`, `7d`). A report is for everyone or one team, and
holds the sections picked: `look` (the digest's first block: what to look
at, the incidents no alert caught and the impact windows and tasks),
`summary` (beside the span before; its `nothing` counts the firings not
judged, `unjudged` says how many of them there were), `noise` (and what
turned noisy; each rule's `nothing` and `unjudged` likewise), `missed`,
`woken`, `notifications`, `replay`, `sources`,
`tasks`, `content`, for a week or longer, `suggestions`, and `firings`
(below). `suggestions` says the longer `for`s and, after them, the
`keep_firing_for`s of the week; its numbers have them as `suggestions` and
`keep_firing_for_suggestions`. It goes to
destinations by name, never a URL typed in a page: `--report-dest NAME=FILE`
(repeatable, a Slack-style incoming webhook; in the chart,
`serve.reports.destinations`), `slack`, `team:NAME`, and `webhook`, which gets
`report.ready` with each section's numbers as JSON and the text as `text` and
`slack_text`; the fields that name things are as written, so escape them as
`digest.ready`'s. Each report is sent once for each span, through the outbox,
when the ledger has the span, or with what there is, saying so, once it fell
due six hours ago or half the time to the one before, whichever is less;
after a restart, only the last one due, and only while less time has passed
since it fell due than between it and the one before. A time daylight saving
skips falls due when the clocks jump; a repeated time, the first time.
Admins make and change reports; everyone sees them and a preview of each.
A team's editors, and editors, make a team's, sent to the team's own
destination (`team:NAME`).

`firings` lists the span's firings one by one, for a receiver that makes
something of its own of each: a review item for each alert that keeps
coming back, say. In `report.ready`, `numbers.firings` is `items`, the
firings that started in the span, each as `/api/v1/report`'s `firings[]`
has it ([fields](numbers.md#the-reports-fields)) with its rule's `severity`
and `team` as the CSV's columns have them, in order of their start, then of
their rule; `total`, how many there were; and `truncated`, true when it
lists only the first of them. It lists 5,000 at most, and `items` is 1 MiB
of JSON at most, whichever comes first: receivers often cap what a post
may carry at a few MiB, and a post one refuses is tried again, ten times
over about eight hours, then not at all, so `report.ready` keeps well under
that. A team's report lists its own rules' firings alone, judged by the
incidents it owns. Its line in the text says only how many, and how many
it lists when it was cut; the rules' names and the labels in `items` are as
written, so escape them as `digest.ready`'s.

The weekly digest is shown first among them. The flags define it until an
admin changes it on the Reports page or with `PUT /api/v1/reports/digest`
(`{"schedule": "weekly tue@10:00", "dests": ["slack", "ops"], "enabled":
true}`): from then on the ledger does, `--digest` isn't used (the log says
so at start), and the flags only name where it can go, now any destination,
a `--report-dest` too. It stays weekly, of the week from Monday, and its
suggestions are worked out at its time whether it is sent or not. A rule
changed within the week is given none that week; the others are. A week
sent isn't sent again, before or after the change, to old destinations or
new; a week that falls due while it is off is passed over; and moving its
day never sends an older week. `DELETE /api/v1/reports/digest`, or "Back to
the flags", gives it back to the flags; see
[docs/design/reports.md](design/reports.md) and
[docs/design/serveops.md](design/serveops.md).

## Notices to a webhook and Slack

What happens (a task made, assigned, done or overdue, an incident written
down, a quiet window kept, a comment) can be told to a webhook, as JSON,
with `--notify-webhook-file`, and to Slack, as a line in `--lang`, with
`--notify-slack`. A tracker, a chat or a script takes the webhook; with
`--notify-webhook-secret-file`, each post to it is signed, so the receiver
can tell it came from this Lapilli
([Signed posts to the webhook](#signed-posts-to-the-webhook)). To keep
tasks in step with issues in GitHub, GitLab, Jira (Cloud or Data Center),
Linear, Azure Boards, Shortcut or YouTrack, run the
tracker's script in [recipes/trackers](../recipes/trackers) every few minutes
with `--tasks-token-file`
([Tasks kept in step with a tracker](serve-connecting.md#tasks-kept-in-step-with-a-tracker)). Notices are written in the
same transaction as what they tell of and sent after, so a receiver that
is down holds nothing up and misses nothing it comes back for.

## Who is told what

By default, every event (a task made, a proposal approved, a goal missed, a
source gone quiet) goes to `--notify-webhook-file` and, with
`--notify-slack`, to Slack. Routes in `--config`, under `notify:`, send
each by its kind, its team and its labels instead, to destinations the
flags name: `webhook`, `slack`, `team:NAME` (`--team-digest`), a
`--report-dest`'s name, or a JSON webhook of its own,
`--webhook-dest NAME=FILE`, signed with `--webhook-dest-secret-file NAME=FILE`.

```yaml
notify:
  routes:
    - kinds: [task.*, proposal.*]
      teams: [payments]
      to: [team:payments]
    - labels: {severity: page}
      to: [oncall-hook]
  default: [slack]
  templates:
    team:payments: "*{{.Event}}* {{.Title}} <{{.Link}}|open>"
```

The first route that takes an event decides, unless it says
`continue: true`; what none takes goes to `default`, which routes need, so
nothing is dropped. A route names a team as it is written, or in another
letter case where one team alone has the name; of two teams a ledger kept
from before whose names differ only in letter case, it takes the one it
names, never the other. A template is text and fields (`{{.Event}}`,
`{{.Line}}`, `{{.Link}}`, `{{.Rule}}`, `{{.Team}}`, `{{.Title}}`,
`{{.ID}}`, `{{.By}}`, `{{.Labels}}`, `{{.At}}`), each value escaped for
where it goes. The Settings page shows the routes in force and how each
destination's notices went; they are changed in the file
([design/notifications.md](design/notifications.md#who-is-told-what)).

## Signed posts to the webhook

Whoever learns the webhook's URL can post to it, and a receiver that turns
what comes into issues, pages or review items would take what they post.
With `--notify-webhook-secret-file FILE`, beside `--notify-webhook-file`,
every post to the webhook is signed, of every event (`task.*`,
`incident.written`, `digest.ready`, `report.ready` and the rest), in the
shape Grafana signs what it sends Lapilli in ([Notifications as they were
sent](notifications.md)), with headers of its own:

| Header | |
|---|---|
| `X-Lapilli-Timestamp` | when it was sent, in Unix seconds |
| `X-Lapilli-Signature` | `sha256=` and the HMAC-SHA256, with the key, of the timestamp, a `.` and the body, in lowercase hex |

The body is signed as the bytes sent. A post tried again is signed again,
at its own time, with the same body and `id` (and `Idempotency-Key`). The
key is what the file holds, less one line break at its end (`\n` or
`\r\n`), 32 bytes at least; `serve` refuses to start with one shorter, one
it can't read, or without `--notify-webhook-file`. It is read for each post,
so it can be rotated, and it and the signatures are never shown or logged.
A key that can't be read later fails the post, which is tried again: nothing
is sent unsigned. Without the flag, a post carries neither header, as
before. A webhook routes send to by a name of its own, `--webhook-dest
NAME=FILE`, is signed the same way with its own key,
`--webhook-dest-secret-file NAME=FILE`.

To check a post, read its body as it came, before parsing it:

1. Work out the HMAC-SHA256, with the key, of `X-Lapilli-Timestamp`, a `.`
   and the body, and compare `sha256=` and its hex with
   `X-Lapilli-Signature` in constant time (Python's `hmac.compare_digest`,
   Go's `hmac.Equal`, Node's `crypto.timingSafeEqual`), not with `==`.
2. Refuse a timestamp more than five minutes from your clock, either side,
   so that a post someone saw can't be sent again later.
3. Within those five minutes, keep the `id` of each post taken: the same one
   again is a post tried again, or sent again by someone else.

```python
import hashlib, hmac, time

def verify(key: bytes, timestamp: str, signature: str, body: bytes) -> bool:
    mac = hmac.new(key, timestamp.encode() + b"." + body, hashlib.sha256)
    return (timestamp.isdigit() and abs(time.time() - int(timestamp)) <= 300
            and hmac.compare_digest("sha256=" + mac.hexdigest(), signature))
```

To rotate the key, have the receiver take either while the file changes:
each post is signed with what the file holds as it is sent, and one the
receiver refuses is tried again. In the chart,
`serve.notify.webhookSecret.signingKey` names the key of the webhook's
Secret that holds it.

## Whether Lapilli earns its keep

Whether Lapilli itself earns its keep is on the Outcomes page (`/outcomes`),
worked out
from the same ledger. Each change to the rules it reviewed is measured: the
replay of the week before was its prediction, and the four weeks either
side are what came of it, as firings a week, incidents caught, firings
fewer since than at the rule's rate before (a rule written counts as
more), and whether it came out as predicted: within a quarter, or two
firings a week, of what the replay said, scaled by how the week before it
compares with the weeks before it. One that didn't says which way: it fired
more than predicted, or fewer (`off`: `more` or `fewer` in the API). Beside them: the weeks before
`lapilli serve` began and the latest (precision, firings and ● a week,
incidents missed); whether the record is kept up (two weeks without an
incident written down is flagged, since every firing then reads as ●;
impact windows to decide; failed runs; rules not replayed); and whether it
is used (edits and by how many people,
suggestions acted on, tasks done). The overview sums it up, the digest has
a line of it, `/api/v1/outcomes` has it as JSON, and `/metrics` has
`lapilli_serve_firings_avoided`, `lapilli_serve_rule_changes`,
`lapilli_serve_incident_last_timestamp_seconds` and `lapilli_serve_edits`,
so an alert can say when the record goes quiet. Nothing is sent anywhere,
and reading a page isn't counted.

The count of changes measured, as predicted, and not (more, or fewer) is a
track record of how far a replay here has held, and it is shown beside each
new backtest. On a proposal's page, under its backtest, it is one quiet
line, then another for the proposal's own rule when a change to it was
measured, linking to the Outcomes page. A pull request's comment ends with
one line, and `compare` of the MCP answers with it. It is the outcomes'
own count, worked out by the same code for the same hour, and is left out
while nothing has been measured. It says how far this deployment's history
and rules have let a replay predict the week before a change; it doesn't
make the new backtest's numbers more or less right.
