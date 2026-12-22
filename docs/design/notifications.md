# Notifications as they were sent

Status: built, for v0.20.0. Under [GOVERNANCE.md](../../GOVERNANCE.md) this
is a new kind of data in the ledger, so the design came first, as a pull
request (#28); it was merged on 2026-11-09, before its week was out, by the
maintainer's decision, with no comments. Where the build differs, it says so
in "As built". A cloud's own alarms' notifications are accepted for v0.21,
in the last section. The companion to
[serve.md](serve.md), which is about the firings a replay finds, and
[work.md](work.md), about what people keep.

## Why

Lapilli asks which alerts are worth their page, and counts firings. A page is
a notification, and between the two sits the alert manager:

- **Grouping.** A rule that fires for forty pods in a minute may page once.
- **Waiting.** An alert that resolves within `group_wait` pages no one.
- **Repeats.** One that stays firing pages again every `repeat_interval`, which
  a firing count never shows: one firing, a page every four hours for a week.
- **Silences, inhibitions and routes.** A firing can page no one at all.

So a rule's firings can be a poor stand-in for its pages, in either direction.
The README says so plainly today. This note proposes that `lapilli serve` keep
the notifications as they were sent, beside the firings, and say how many
pages each rule cost, how many came while people slept, and how many were for
nothing.

## What it would answer

- For each rule: notifications sent, by receiver, and how many were repeats;
  pages for each firing; the notifications for firings that caught nothing.
- When they came, by the hours `--work-hours` and `--sleep-hours` give: a
  notification, unlike a firing, is a person woken.
- Firings that paged no one. Lapilli can't always say why: silenced, inhibited
  or routed nowhere look the same from the receiving end.
- What `repeat_interval` costs: the repeats of alerts that caught nothing.

It stops at receivers. Who was on call, and whether they acknowledged, is
what PagerDuty, incident.io and Grafana IRM measure already.

## Where notifications come from

Each way to run alerting sends notifications its own way. The project keeps
them at parity (GOVERNANCE: "a feature isn't built for one cloud when the
others could have it"), so this is the first question.

| Where the rules run | How notifications can reach Lapilli | Says it is a repeat | Ties a notification to an alert |
|---|---|---|---|
| Prometheus, Thanos, Mimir, VictoriaMetrics, each with an Alertmanager; on any cloud, OKE among them | Alertmanager's `webhook_config` | `notification_reason`, since Alertmanager 0.32.0 | `fingerprint`, labels, `startsAt`; `groupKey` |
| Google Cloud Managed Service for Prometheus | its managed Alertmanager (Preview), configured with the `alertmanager` Secret in `gmp-public`: the same webhook | not in the 0.27-based image its manifest pins | as above |
| Google Cloud Monitoring alerting policies with PromQL | a webhook notification channel, schema 1.2 | `incident.renotify` | `policy_name`, `condition_name`, `metric.labels`, `started_at` |
| Grafana Alerting | a webhook contact point (`version: "1"`) | no | `ruleUID`, labels, `startsAt` |
| Amazon Managed Service for Prometheus | its alert manager sends to Amazon SNS (one AWS page adds PagerDuty); SNS delivers to an HTTPS subscription | no; and `groupKey` isn't in what a template can send | labels, `startsAt`, `fingerprint`, with AWS's JSON template |
| Azure Monitor managed service for Prometheus | an action group's webhook, with the common alert schema | not documented | `essentials.alertRule`, `alertContext.labels`, `firedDateTime`, `monitorCondition` |

OCI has no managed PromQL; on OKE the rules run in a Prometheus of one's own,
with an Alertmanager, the first row. Cloud alarms (CloudWatch, Azure Monitor
metric alerts, Google Cloud alerting on its own metrics, OCI Monitoring) stay
out of scope, as in the [roadmap](../../ROADMAP.md), until Lapilli reads them.

Every source can say, at least, which rule an alert came from, its labels and
when it started, so each notification can be tied to a firing in the ledger.
Repeats can be told apart only where the source says so, or by timing: a
notification for the same group and the same alerts, with nothing new and
nothing resolved, after `repeat_interval`.

## The way in

A port of its own, `--notifications-listen ADDR`, as `--jobs-listen` is: it
takes notifications, and nothing else, so a NetworkPolicy can let the alert
manager reach it and no one else. One path for each source, since each is
checked its own way:

| Path | Checked by |
|---|---|
| `/v1/alertmanager` | a bearer token (`http_config.authorization`), from `--notifications-token-file`, compared in constant time |
| `/v1/grafana` | the same token in the Authorization header; or Grafana's HMAC-SHA256 signature, with a secret from a file, and, when Grafana sends a timestamp, one no older than five minutes |
| `/v1/sns` | the SNS message's signature, against a certificate from an `sns.REGION.amazonaws.com` host and no other; the subscription is confirmed once by a GET of its `SubscribeURL`, to such a host only. This is the one request the feature sends, and only with `--notifications-sns` |
| `/v1/azure` | basic auth in the action group's URL, from the token file |
| `/v1/google` | basic auth, answering the first request with 401 and `WWW-Authenticate`, as Cloud Monitoring requires; its webhooks reach public endpoints only, so this one needs a public way in |

Limits, as on the incidents port: bodies up to 1 MB, one write at a time, a
rate per second, at most 1,000 alerts in one notification (Alertmanager's
`max_alerts` can keep it under that), and notifications kept for `--keep`.

## In the ledger

New tables, in a migration of their own:

- `notifications`: when it came, the source, the receiver, the group key where
  there is one, why it was sent (`first`, `new`, `resolved`, `repeat`, or
  `unknown`), and whether all its alerts were resolved.
- `notified`: one row for each alert in it: the notification, the rule, the
  series (as the ledger keeps series), the alert's start and status, and the
  firing it was tied to, if any.

Annotations aren't kept: they are often long, sometimes hold what shouldn't
be stored, and nothing here needs them. Labels are kept as the series already
are.

**Tying an alert to a firing.** The alert's rule is its `alertname` (Grafana:
`ruleUID`). Its firing is that rule's firing whose labels are all among the
alert's (the alert also carries external labels the replay doesn't), and
which started within two evaluations of the alert's `startsAt`. One that ties
to nothing is kept, and counted as such: a rule Lapilli doesn't replay, or a
replay that differs from what fired, which `--check-replay` looks into.

**Duplicates.** Alertmanager in high availability prefers sending twice to
not sending; each replica sends. A notification with the same group key,
receiver, alerts and statuses as one in the last minute is the same
notification.

Judging doesn't change. A notification is counted against the firing it was
tied to, and so against that firing's stone: notifications for black firings
are pages for nothing.

## What it shows

- A rule's page and the rules list: notifications and repeats beside firings,
  and how many came while people slept.
- A firing's notifications; a firing that paged no one says so.
- The dashboard's "woken for nothing" counts notifications once there are any,
  and says which it counts. A week with no incident written down to judge
  its firings by has no number there, as it has no precision: the tile says
  how many came while people slept. The digest's line says those were for
  firings with no record, and names the rules that sent the most of them,
  not the most "for nothing"; its numbers say `no_record` (or `unjudged`,
  over a span with some firings judged), and keep the names `for_nothing`
  and `most_for_nothing`. The rules list counts a rule's notifications in
  weeks with no record apart from those for nothing.
- `/metrics`: `lapilli_rule_notifications` by rule, receiver and reason.
- MCP's `rules` and `rule` tools carry the same.

Before the port is connected, there are no notifications to count: unlike
firings, they can't be replayed for history. Each number says from when it
counts.

## Alternatives

- **Work notifications out from the replayed firings and the alert manager's
  configuration.** It would work on history and on a change not yet made. But
  silences, inhibitions, high availability and each managed service's own
  configuration make it a model, not a record. It could come later, checked
  against what this ledger records.
- **Read Alertmanager's notification log.** It keeps the last notification for
  each group and receiver, overwritten, for `--data.retention` (120h by
  default): not a history.
- **Alertmanager's event recorder** (0.33.0, behind
  `--enable-feature=event-recorder`) records every successful delivery to any
  integration, PagerDuty and Slack too, not only webhooks. It is the fullest
  source for an Alertmanager of one's own, and could be a later path in; no
  managed service offers it, so it can't be the only one.
- **`alertmanager_notifications_total`** is counted by integration, not by
  rule.

## Building it

All the paths in one release, as the table above, each tested with payloads
taken from the sources' own documentation and a server standing in. AWS and
Azure are then checked against a real account by whoever has one, as the
roadmap's "Clouds, checked for real" asks already.

## For review

- One port for notifications, apart from the incidents port, or one port
  with two tokens.
- Whether to keep a notification that ties to no firing, or only count it.
- How long to keep notifications: `--keep`, or shorter.
- The SNS confirmation is the only outbound request the feature adds. Is
  opt-in (`--notifications-sns`), to SNS hosts only, enough?

## Sources

- Alertmanager `webhook_config`, its payload and `http_config`:
  https://github.com/prometheus/alertmanager/blob/v0.34.2/docs/configuration.md
- Why a notification is sent (`notification_reason`, 0.32.0) and the dedup
  stage: https://github.com/prometheus/alertmanager/blob/v0.34.2/notify/dedup_stage.go
- High availability sends duplicates rather than miss:
  https://github.com/prometheus/alertmanager/blob/v0.34.2/docs/high_availability.md
- Event recorder (0.33.0):
  https://github.com/prometheus/alertmanager/blob/v0.34.2/eventrecorder/eventrecorderpb/eventrecorder.proto
- Grafana webhook contact point:
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/webhook-notifier/
- Google Cloud Managed Service for Prometheus, managed rule evaluation and
  Alertmanager: https://docs.cloud.google.com/stackdriver/docs/managed-prometheus/rules-managed
- Cloud Monitoring webhook payload (schema 1.2):
  https://docs.cloud.google.com/monitoring/support/notification-options
- Amazon Managed Service for Prometheus alert manager receivers and SNS:
  https://docs.aws.amazon.com/prometheus/latest/userguide/AMP-alertmanager-receiver.html,
  https://docs.aws.amazon.com/prometheus/latest/userguide/AMP-alertmanager-receiver-JSON.html
- SNS HTTPS delivery and signatures:
  https://docs.aws.amazon.com/sns/latest/dg/http-notification-json.html,
  https://docs.aws.amazon.com/sns/latest/dg/sns-verify-signature-of-message.html
- Azure managed Prometheus rule groups and the common alert schema:
  https://learn.microsoft.com/en-us/azure/azure-monitor/metrics/prometheus-rule-groups,
  https://learn.microsoft.com/en-us/azure/azure-monitor/alerts/alerts-common-schema

## As built

Built for v0.20.0 as above, the questions for review settled: a port of its
own; a notification that ties to no firing kept and counted; notifications
kept for `--keep`; the SNS confirmation opt-in. Where it differs:

- **The tie isn't stored.** `notified` keeps each alert's rule, labels, start
  and status; the firing it tells of is worked out when read. A run replaces
  the firings it finds, and their ids, and a notification comes before the
  run that finds its firing.
- **Two evaluations** are twice the longest of the rule's group interval,
  `--step` and a minute (Prometheus's default).
- **Grafana's webhook has no `ruleUID`.** The rule is the alert's
  `alertname`, its title, as Lapilli names Grafana's rules.
- **SNS takes only the topics `--notifications-sns` names.** A signature proves that
  SNS sent a message, not whose topic it came from: anyone can make a topic
  and subscribe the port to it. China's SNS hosts (`amazonaws.com.cn`) are
  taken too. A message SNS sends again, with the same id, is kept once.
- **Google Cloud and Azure.** A Google Cloud incident's rule is its PromQL
  condition's `alertRule`, or the policy's display name, as Lapilli names the
  policy; its labels, the policy's user labels, the resource's and the
  metric's, and its severity when it is critical, error or warning. An Azure
  alert's labels are its context's, with the essentials' severity where they
  have none; its group, its `alertId`.
- **A receiver** is the one the notification names, or `?receiver=` in the
  URL for those that name none (Azure, Google Cloud).
- **What is counted.** Every notification for a rule, resolved ones too, is
  one; asleep, by the hours of the rule's team. A firing says it paged no one
  once a notification told of an alert of its rule that started before it.
- **The port doesn't check the host name** as the UI's port does: every
  request carries its own proof, and Google Cloud's webhooks come by a
  public name.
- **SNS, bounded.** A certificate comes only from a host named by a region
  (`sns.us-east-1.amazonaws.com`, `sns.cn-north-1.amazonaws.com.cn`,
  `sns.eusc-de-east-1.amazonaws.eu`), at SNS's own path for one
  (`/SimpleNotificationService-HEX.pem`, nothing added): the S3 bucket
  named `sns` is at `sns.s3.amazonaws.com`, and anyone may own it. A
  message is checked before anything says who sent it, so certificates are
  fetched a few a minute, one at a time, and a URL that gave none isn't
  tried again for ten minutes; 32 are kept, the one used longest ago making
  way for a new one.
- **Paged no one, from when the port began.** A rule's firings are taken as
  unpaged from the later of its earliest alert a source told of and that
  source's first notification: an alert on before a source was connected
  doesn't make the firings before it look unpaged.
- **Firings recorded elsewhere.** An Azure alert that isn't a Prometheus
  rule's carries the labels `recipes/firings/azure-monitor.jq` gives its
  firing (severity, resource, resource group, the first condition's
  dimensions), so the two tie. An alert ties by its rule's name: a
  recorded rule named apart in the ledger (`disk-full [azure-other]`)
  isn't tied to, since what the pages count a notification against is the
  alert's rule.
- **The notifications token is its own**: one that is also the incidents or
  the firings token isn't taken, as it sits in Azure's and Google Cloud's
  webhook URLs.

## A cloud's own alarms' notifications (v0.21)

Status: accepted, for v0.21. Under [GOVERNANCE.md](../../GOVERNANCE.md) a
change to what the ledger keeps is designed first, as a pull request open for
at least a week; this one (#38) was merged on 2026-11-10, before its week was
out, by the maintainer's decision, with no comments. Everything above stays
as built; this adds to it.

### Why

Since v0.20.0, a cloud's alarms that aren't written in PromQL are judged
from the history the cloud keeps, copied in a source at a time
([recorded.md](recorded.md)). What they sent isn't kept. So a CloudWatch
alarm on a hundred instances shows as one firing, whatever it cost, and the
rules list can't say which of a cloud's alarms woke people for nothing. The
roadmap lists this as still to do, every cloud alike.

Each cloud sends its alarms' notifications to a place an HTTPS endpoint can
subscribe to: CloudWatch to an SNS topic, Azure Monitor to an action group,
Google Cloud to a notification channel, OCI Monitoring to a Notifications
topic. Three of the four already reach the port, on paths built for managed
Prometheus. This section says what each sends for its own alarms, how each
is tied to the firing copied in for it, and how OCI's way in proves itself.

### Per cloud

| Cloud | Way in | The alarm, and its labels | When it started | Repeats and resolutions |
|---|---|---|---|---|
| AWS CloudWatch | `/v1/sns`, as today: the SNS envelope is checked as it is now | `AlarmName`; `Trigger.Dimensions` (metric alarms), `AlarmContributorAttributes` (an alarm on several series, one notification for each contributor) | `StateChangeTime` of a move into `ALARM` | No repeats: CloudWatch sends on a change of state. A move out of `ALARM` (to `OK` or `INSUFFICIENT_DATA`) resolves |
| Azure Monitor | `/v1/azure`, as today | `essentials.alertRule`; severity, the target resource and its group, the first condition's dimensions | `firedDateTime`, in every notification | No repeats for a stateful alert. `monitorCondition: Resolved` resolves, and still carries `firedDateTime` |
| Google Cloud | `/v1/google`, as today | `incident.policy_name`, the policy's display name; user labels, the resource's and the metric's, severity | `incident.started_at`, in every notification | `renotify` is a repeat; `state: closed` resolves |
| OCI | `/v1/oci/SOURCE`, new | the alarm's OCID (`alarmMetaData[].id`), its severity and namespace; a split message's dimensions | `timestamp` of an `OK_TO_FIRING` message | `REPEAT` is a repeat; `FIRING_TO_OK` and `RESET` resolve |

**CloudWatch.** An SNS message for an alarm carries the alarm as JSON in
`Message`. The schema differs for a metric alarm, a composite alarm and a log
alarm, and an alarm on several series (Metrics Insights with `GROUP BY`,
PromQL, log alarms) sends one message for each contributor, with
`AlarmContributorId` and `AlarmContributorAttributes`. The labels are
`Trigger.Dimensions` and, for a contributor, its attributes: a superset of
what [cloudwatch.jq](../../recipes/firings/cloudwatch.jq) gives the firing,
which is the alarm's dimensions for a metric alarm and none for an alarm on
several series or a composite alarm, so the read-time tie in
`internal/ledger` holds. A composite alarm's message has no dimensions, as
its firing has no labels. A PromQL alarm's contributor carries attributes of
its series (AWS's example shows one); where they are all its labels, the
message ties to the firing a replay found for it, and where they are fewer,
it is counted and tied to none. Alarm tags (`AlarmTags`, when the alarm
propagates them) aren't labels: the recipe doesn't give them, and they
aren't needed to tie.

The path tells an alarm's message from an alert manager's by its shape, both
having been signed by SNS for a topic `--notifications-sns` names: `AlarmArn` and
`NewStateValue` are an alarm's; `version` and `alerts` are AWS's JSON
template for Amazon Managed Service for Prometheus. A CloudWatch alarm
routed through EventBridge to SNS is taken too: `detail-type: CloudWatch
Alarm State Change`, with `detail.alarmName`, `detail.state.value` and
`detail.state.timestamp`. SNS's raw message delivery must stay off: the
signature is of the envelope. `StateChangeTime` is written as
`2025-12-01T13:42:04.919+0000`, with no colon in the zone.

**Azure Monitor.** `parseAzure` already reads an alert that isn't a
Prometheus rule's, with the labels
[azure-monitor.jq](../../recipes/firings/azure-monitor.jq) gives its firing.
Two things are left. The resource is read from `configurationItems`, which
for a log search alert lists what the query found, not the alert's target;
the recipe reads `targetResourceName`. The resource becomes the last part
of `alertTargetIDs[0]`, as the group already is. And Azure writes resource
names in either case (the documented example names one resource group
`pipelinealertrg` in `alertTargetIDs` and `PipeLineAlertRG` in
`originAlertId`), so both the recipe and the parser write the resource and
its group in lower case. An
activity log, service health or resource health alert is stateless: one
notification, fired and done, as its firing is.

**Google Cloud.** `parseGoogle` already names an incident as the recipe
names its firing (the policy's display name, or a PromQL condition's
`alertRule`) and gives it the same labels, in the same order of
precedence: user labels, then the resource's, then the metric's. A policy on
a threshold, an absence or a log match sends the same schema 1.2. What is
left is tests with those conditions' documented payloads.

**OCI.** Monitoring sends an alarm's messages to a Notifications topic; an
HTTPS (Custom URL) subscription posts them as JSON. A message names its
alarm by OCID, not by display name; its `title` is the display name only
when the alarm sets no notification subject. So
[oci.jq](../../recipes/firings/oci.jq) adds the alarm's OCID to its firing's
labels as `alarm_id`, and the path ties a message's alert to the source's
rule whose alerts carry that `alarm_id`. A firing copied in before the recipe
did this has no `alarm_id`; for it, the title is tried as the rule's name. A
grouped message (`Grouped messages across metric streams`) is one alert for
the alarm, as the recipe's firing is; a split message (`Split messages per
metric stream`) is one alert for its stream, with its dimensions as labels.
Severity is lower-cased, as the recipe writes it.

### Tied to the source it was copied in from

As built, an alert ties by its rule's name, so a rule copied in and named
apart (`disk-full [azure-other]`) isn't tied to. A notification of a cloud's
alarm can now say which source its firings are copied in as: `?source=NAME`
in the URL SNS, the action group or the channel posts to, or the path
segment for OCI, whose subscriptions take no query. Its alerts are then tied
to that source's rule that has the name the alarm sent (`rules.sent`) and
the alert's severity, whatever name the ledger gives it, and to firings by
labels and start as before. Without `?source=`, or with no such rule (an
alarm replayed rather than copied in), the alert's name ties as today. The
ledger keeps that source with each notification, in a new column of
`notifications` beside the one that names the path, in a migration of its
own, so a later tie reads it.

A source in a URL isn't signed by SNS. A signed message posted again to
another URL is still the same message, by its `MessageId`, and is kept once,
under the source that brought it first.

### When a message doesn't say when it started

CloudWatch's move out of `ALARM`, and OCI's `REPEAT`, `FIRING_TO_OK` and
`RESET`, don't carry when the alarm began. Such an alert takes the start of
the last notification of its group (CloudWatch: `AlarmArn` and the
contributor; OCI: `dedupeKey`) the ledger has, as the reason a notification
was sent is already worked out from the one before it. With none, because
the port began later or that message was lost, it is kept and counted, and
tied to no firing.

### OCI's way in

- **Proof.** A Notifications message carries `X-OCI-NS-Signature`,
  `X-OCI-NS-SignatureVersion` and `X-OCI-NS-SigningCertURL`, but Oracle
  doesn't document what is signed, how, or which hosts a certificate comes
  from. Lapilli doesn't guess: a signature it can't check proves nothing.
  It takes basic authentication instead, which an HTTPS subscription
  supports, with the notifications token as the password in the URL
  (`https://lapilli:TOKEN@host/v1/oci/oci-prod`). A request without it is
  answered 401 with `WWW-Authenticate: Basic`, as Oracle requires of an
  endpoint and as `/v1/google` does already. The header is checked before
  the body is read. If Oracle documents the signature, checking it can follow,
  bounded as SNS's is.
- **Confirmation.** A new subscription is confirmed with
  `X-OCI-NS-ConfirmationURL` (or `ConfirmationURL` in the body), valid for
  three days. Lapilli takes it only from a request that carries the token,
  only over https, only from a Notifications API host
  (`notification.REGION.REALM-DOMAIN`, as Oracle lists that API's endpoint,
  `oraclecloud.com` in the commercial realm; Oracle shows the confirmation
  URL itself only as a placeholder), following no redirect, with
  ten seconds and 64 KB at most, one at a time. Anything else is logged,
  with the subscription's OCID, for someone to confirm with
  `oci ons subscription confirm`. `X-OCI-NS-UnsubscribeURL` comes with every
  message and is never logged.
- **Five seconds.** Notifications gives an endpoint five seconds to answer,
  TLS included. The path waits at most two seconds for its turn at the
  ledger, then answers 503, and confirms after answering. Notifications
  tries again at once, then after 1, 2, 4, 8, 16 and 32 minutes, for two
  hours by default.
- **Duplicates.** Oracle doesn't say whether a message tried again keeps its
  `X-OCI-NS-MessageId`. Where it does, the message is kept once by it, as
  SNS's are by `MessageId`; either way, a second message with the same
  `dedupeKey` and `timestampEpochMillis`, which Oracle suggests for telling
  copies apart, is the same one.
- **Bounds**, as the other paths since v0.20.1: names that show, a rule's
  512 characters and a receiver's 200, 64 labels and 4 KB of them, and a
  rate and a day's alerts of its own. The
  receiver is the topic's name (`X-OCI-NS-TopicName`).
- **What an attacker could do.** Someone with the notifications token,
  which sits in OCI's, Azure's and Google Cloud's subscription URLs, can
  post notifications that never were, within those bounds. Without it,
  nothing: no body is read and no URL fetched.

### What is counted

Nothing new is shown: a cloud's alarm gets what an alert manager's rule got
in v0.20.0, on its page, the rules list, the dashboard, `/metrics` and MCP.
Its notifications are counted as sent, its repeats where the cloud repeats,
and its notifications for firings that caught nothing. A firing paged no
one only from when its source first sent a notification, and only for an
alarm a notification has told of: an alarm whose actions go somewhere
Lapilli doesn't hear (an email, PagerDuty directly) has no notifications
here, which doesn't mean it paged no one.

### Building it

The CloudWatch and EventBridge shapes on `/v1/sns`, the Azure resource from
the alert's target, `/v1/oci/SOURCE`, `?source=`, the start of a message
that doesn't carry it, and `oci.jq`'s `alarm_id`. Each tested with payloads
from the clouds' documentation and a server standing in, as v0.20.0's were;
none against a real account until someone with one checks them.

### For review

- `?source=` in the URL, or a flag that maps topics, action groups and
  channels to sources.
- One notifications token for every token path, or one for each: OCI's,
  Azure's and Google Cloud's sit in subscription URLs that more people can
  read than an Alertmanager's configuration.
- Confirming OCI subscriptions from the port, or only logging them.
- Whether `INSUFFICIENT_DATA` from `OK`, which pages people about missing
  data and is of no firing, should be counted at all.
- A grouped OCI message as one alert, or one for each stream it lists (up
  to a hundred).

### As built

Built for v0.21 as above, with the questions for review settled this way,
and these differences:

- **`?source=`** in the URL, on every path (an alert manager's rule, having
  no source, ties by its name as before). The source is checked on the
  port and again by the ledger, and kept in `notifications.copied`, schema
  011.
- **One notifications token** for every token path, as before.
- **OCI subscriptions are confirmed from the port,** as proposed. The host
  is `notification.REGION.DOMAIN` in any of Oracle's realms
  (`oraclecloud.com`, `oraclecloudN.com` with N from 1 to 99 and never a
  leading zero, `oraclegovcloud.com` and `.uk`, `oraclecloud.eu`), with an
  optional `cellN.` in front: Oracle shows the confirmation URL only as a
  placeholder, and all of these are its names. The fetch connects only to
  an address on the internet, as SNS's certificate fetches now do too,
  unless the environment names a proxy for it.
  Each URL is fetched once in ten minutes, five at once and one each ten
  seconds after, one at a time, and a fetch's error is logged without the
  URL, which carries the subscription's token.
- **A move between `OK` and `INSUFFICIENT_DATA`** is of no firing, and
  isn't kept: answered 200, `kept: 0`.
- **A grouped OCI message** is one alert for each alarm in `alarmMetaData`,
  which is one in Oracle's examples; a split one carries its stream's
  dimensions.
- **An OCI alert's name** is worked out when it is read: with the source in
  its URL, an alert whose `alarm_id` is on a firing of that source takes
  the name the source sent for that alarm, so it ties by name and severity
  like the others, whatever its title, and though the message came before
  the job copied its firing in. It is kept as the message titled it. Two
  expression indexes, on `series` and `notified`, find the alarm's id
  without reading every label (schema 011). A message tried again is kept once
  by its `dedupeKey` and its evaluation's time, whatever its
  `X-OCI-NS-MessageId`.
- **A start the message doesn't say** is the last with the same labels in
  the same group, sent to the same receiver, of the same kind of message
  (`notifications.shape`: `cloudwatch`, `oci`, or an alert manager's),
  however long ago, as an alarm can stay on for months: not of any labels,
  nor from an alert manager's message
  posted to the alarm's group. It is read with one query for the
  notification, through the group's last fifty notifications, whatever its
  alerts: it runs while the ledger is written, and an alert at a time over
  a noisy rule's every notification held the writer for a minute. An Alertmanager or Grafana alert must still say its
  start: they always do.
- **EventBridge's other CloudWatch events** (`detail-type` other than
  `CloudWatch Alarm State Change` and `CloudWatch Alarm Contributor State
  Change`, such as a configuration change) are of no firing: answered 200,
  `kept: 0`.
- **An Azure resource and its group** are lower-cased in ASCII alone, as
  jq's `ascii_downcase` in the recipe, and compared without their case
  when read, so alerts and firings kept before 0.21 still tie.
- **EventBridge's contributor change** says no state before it: one to
  anything but `ALARM` resolves. Its labels are its attributes, and an
  alarm's are its one metric's dimensions; an alarm on an expression has
  none, as its firing has none.
- **Azure Monitor's** `configurationItems` is no longer read for an alert
  that isn't a Prometheus rule's.

### Sources

- CloudWatch alarm notifications to SNS, by alarm type:
  https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/Notify_Users_Alarm_Changes.html
- Contributor-level notifications for alarms on several series:
  https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/alarm-actions.html
- CloudWatch alarm state changes in EventBridge:
  https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/cloudwatch-and-eventbridge.html
- SNS raw message delivery, and its retries:
  https://docs.aws.amazon.com/sns/latest/dg/sns-large-payload-raw-message-delivery.html,
  https://docs.aws.amazon.com/sns/latest/dg/sns-message-delivery-retries.html
- Azure Monitor's common alert schema:
  https://learn.microsoft.com/en-us/azure/azure-monitor/alerts/alerts-common-schema
- Cloud Monitoring's webhook payload, schema 1.2:
  https://docs.cloud.google.com/monitoring/support/notification-options
- OCI Notifications: headers, retries, HTTPS subscriptions, confirmation:
  https://docs.oracle.com/en-us/iaas/Content/Notification/Concepts/notificationoverview.htm,
  https://docs.oracle.com/iaas/Content/Notification/Tasks/create-subscription-https.htm,
  https://docs.oracle.com/en-us/iaas/Content/Notification/Tasks/confirm-subscription.htm,
  https://docs.oracle.com/en-us/iaas/Content/Notification/Tasks/get-confirm-subscription.htm,
  https://docs.oracle.com/en-us/iaas/Content/Notification/Concepts/notificationbestpractices.htm
- The Notifications API's endpoint, by region and realm:
  https://docs.oracle.com/iaas/Content/General/Concepts/dedicatedregions.htm
- OCI alarm messages, their types and examples:
  https://docs.oracle.com/en-us/iaas/Content/Monitoring/alarm-message-format.htm,
  https://docs.oracle.com/en-us/iaas/Content/Monitoring/Concepts/monitoringoverview.htm,
  https://docs.oracle.com/en-us/iaas/Content/Monitoring/alarm-message-examples.htm

## Who is told what

Status: built, in 0.64.0. No schema change: the outbox already
keeps a row for each place a notice goes, so routes decide which rows are
written. Under [GOVERNANCE.md](../../GOVERNANCE.md) this adds no new kind
of data to the ledger, and comes as a change to how `serve` tells, not as
a design first.

### Why

What happens (a task made, a proposal approved, a goal missed, a source
gone quiet) went to one webhook and one Slack channel, every event to both.
The weekly digest and the reports people schedule could already go to a
team's own channel; nothing else could. A team that owns its rules wants
its tasks, its proposals and its goals in its own channel, and a severity
that pages wants another. Alertmanager's routes, Grafana's notification
policies and Argo CD's notification subscriptions all answer this the same
way: match on what the event is about, name a receiver, and fall back to a
default so that nothing goes nowhere. This is that, small.

### As built

- **Routes are declared in `--config`, under `notify:`**, beside teams and
  quiet windows, and nowhere else: the Settings page shows them, read-only,
  and says to change them there.

  ```yaml
  notify:
    routes:
      - kinds: [task.*, proposal.*]      # a kind, or a family; any when left out
        teams: [payments]                # any of them; any team, or none, when left out
        labels: {severity: [page, critical]}   # each label at one of its values
        to: [payments-hook, team:payments]
        continue: true                   # go on to the routes after it
      - kinds: [goal.missed]
        to: [ops]
    default: [slack]                     # what no route takes; routes need one
    templates:                           # a destination's own words, optional
      ops: "*{{.Event}}* {{.Title}} <{{.Link}}|open>"
  ```

  The first route that takes an event sends it, and each after it too while
  the one before says `continue: true`; what none takes goes to `default`.
  A route's `teams:` names each team as it is, or in another letter case
  where one team alone has the name, as `--config`'s own teams are matched
  (`ledger.Reconcile`): of two teams whose names differ only in letter
  case, which a ledger from before schema 019 may hold and the Teams page
  lists apart, a route naming one takes that one's events and never the
  other's, and one naming neither as written takes neither's. Before the
  owners are first worked out, as serve starts, a name is taken in any
  letter case.
  Routes without a default are refused, as the file is, so nothing is
  dropped. A `default` alone sends every event there. Without routes and a
  default, what happens is told as before: to `--notify-webhook-file` and,
  with `--notify-slack`, to Slack, the same rows, byte for byte.
- **Destinations are named by the flags**, which read their URLs from
  files, as before; a route names destinations, never a URL. `webhook`
  (`--notify-webhook-file`, signed with `--notify-webhook-secret-file`),
  `slack` (`--slack-webhook-file`, with or without `--notify-slack`),
  `team:NAME` (`--team-digest`), the names `--report-dest` gives
  Slack-style webhooks, and those the new `--webhook-dest NAME=FILE` gives
  JSON ones, each signed, when given, with its own key,
  `--webhook-dest-secret-file NAME=FILE`, whose errors name that flag.
  `--webhook-dest` needs `--config`. A name the flags don't give is left
  out, by each replica whose flags don't give it, and said with its line;
  the routes are kept (below). In the chart, `serve.notify.webhookDests`
  mounts each from a Secret.
- **The kinds** a route can name are those the outbox tells, a line each in
  `routeKinds` (`internal/serve/notifyroutes.go`), which a test holds to
  what the code tells; a family is `task.*`. A kind added and not listed
  there is routed all the same, by the routes that name no kind, or to the
  default.

  | Kind | Its team | Its labels |
  |---|---|---|
  | `task.created`, `task.assigned`, `task.status`, `task.overdue` | the task's, or its rule's owner | its rule's |
  | `incident.written` | each team whose labels it has a value of | its own |
  | `window.kept` | the window's | |
  | `marked.kept` | the window's | its own |
  | `comment.written` | on a rule, the rule's owner | on a rule, the rule's |
  | `proposal.made`, `proposal.approved`, `proposal.backtested` | the rule's owner | the rule's |
  | `change.opened`, `change.applied`, `change.refused`, `change.failed`, `change.undone`, `change.amended` | the rule's owner | the rule's |
  | `replay.differs` | the rule's owner | the rule's |
  | `goal.missed` | the goal's team, or each team named, for a goal of each team's | |
  | `source.quiet`, `source.down`, `source.back` | | |
  | `expectation.broken` | the rule's team, as it was told | the rule's |
  | `expectation.drafted`, `expectation.accepted`, `expectation.dropped`, `expectation.pull_request` | the rule's owner | the rule's |

  A source's notice has the source's name as its `Title`.

  A rule's labels are its alerts', as its chips show them; its owner is the
  team that owns it, as the Teams page says. A team's name matches in any
  letter case; a label, exactly. `digest.ready` and `report.ready` aren't
  routed: they go where the Reports page, the flags and each report send
  them, as before.
- **Routed as they are written.** The outbox's rows are written in the
  same transaction as what they tell of; the ledger asks serve's router,
  which reads the routing in force and the owners last worked out, and
  nothing else, as it is asked inside the write. Each replica writes what
  it is sent, so each reads the file, every 15 seconds, and puts a new one
  in force once it has read it the same twice in a row, as the leader
  keeps the ledger to it. Each reads `notify:` on its own: what is wrong
  elsewhere in the file (a window, a team), which the leader says and
  keeps the ledger from, leaves the routes in force. The owners are worked
  out as the routes are first read, before anything is told, and again
  every 15 seconds while they are in force: a team made seconds before an
  event about it may not be in them yet, and the event is routed as of no
  team, by the other routes, or to the default.
- **Without routes, as before.** What is told once and marked told (a task
  overdue, a source quiet, down or back, a goal missed, an expectation
  broken, a replay that differs) asks where it may go, without routes in
  force, of the webhook and Slack alone, as before routes: a team's digest
  or a `--report-dest`, which `--config` makes places a route may send to,
  is no reason to look, so nothing is marked told where no notice is
  written.
- **Kept in the outbox by name.** A notice to `webhook`, or to `slack` with
  `--notify-slack`, keeps its place's name, as before; to any other
  destination, `route:NAME`. With `--config`, each destination a route may
  name has a sender of its own from the start, whether a route names it
  yet or not, so that a route read later has one; it reads an empty index
  range every five seconds until then. A notice is sent to the destination
  its row names, the row's alone: what it tells (a title, a label, a `to`
  or a `url` in it) never says where it goes. A row for a name the flags no
  longer give has no sender of its own: the leader looks every minute for
  the `route:` places with notices unsent that none of its senders sends
  (`ledger.UnsentPlaces`, a place at a time by the outbox's index, never
  row by row), and tries what is due of each; it fails, posting nothing,
  and is tried again and given up on as any. The Settings page names such
  a destination, "no flag gives it any more", with how its notices went,
  and the Administration card counts them with the rest. A replica that
  gives the name, leading later, sends what still waits.
- **Nothing dropped, nothing widened.** Routes in force always take an
  event, the default at least. A destination the flags here don't give is
  left out, on the replica whose flags don't give it, and the routes kept:
  a route left with none still takes what it takes. If none of the places
  the routes send an event to is one there is, it goes to the default's;
  if none of those is either, as without routes, to the webhook and, with
  `--notify-slack`, Slack; with neither, no notice is written. It never
  goes to every place: a team's event doesn't reach another team's
  destination for a misspelt name. A `notify:` that can't be read (a kind
  misspelt, a key unknown, routes without a default, the file not YAML)
  as `serve` starts leaves what happens told as without routes, the same
  way; read later, it leaves the routes in force. The leader refuses such
  a file as a whole, teams and roles too, as any part of it does. Each
  event that went where no route sent it is counted in
  `lapilli_serve_notices_unrouted_total`, said on the Settings and
  Administration pages and in the log; with routes in force, each
  destination they name given, and a default, it stays 0. The Settings
  page says why: the `notify:` that can't be read, to an admin, with its
  line, and each destination left out, with its line, to anyone who reads
  it; the card says it in a line.
- **Templates are a destination's, not a route's.** A row keeps its place
  and not the route that chose it, and two routes may send one event to
  one place; a route that wants words of its own sends to a destination of
  its own, a second `--report-dest` on the same Slack webhook. A template
  is text and `{{.Field}}`, nothing else: `Event`, `Line` (the sentence
  Lapilli writes, in `--lang`), `Link`, `Rule`, `Team`, `Title`, `ID`, `By`,
  `Labels` (`name=value, …`) and `At`. Any other field, a function, a
  pipeline or `{{` left open is refused when the file is read. A template
  is 2,000 bytes at most, a field's value 500 in it, and what it gives
  4,000, each cut at a letter's end. To a Slack-style destination, the
  template is Slack's markup, as the admin wrote it, so its `<!here>` and
  its links work; each field's value has `&`, `<` and `>` as Slack's
  entities and each backquote as a quote, so that no value mentions
  anyone, links anywhere, ends a code block, or makes one with the field
  beside it; and every value is on one line, each control character and
  Unicode's line separators a space, and Unicode's format characters
  (zero-width ones, bidi overrides and isolates, which `verdict.Clean`
  shows a terminal) left out, so that none hides a word or turns a title
  round. A destination `--chat-format` gives `teams` or `google-chat` takes
  the template as that chat's markup, each value escaped for it: in Teams,
  `](` broken by a zero-width space and each backquote a quote; in Google
  Chat, a zero-width space after each `<` and each backquote a quote
  (neither chat documents an escape). To a JSON webhook, the template
  gives the post a `text`, a JSON
  string, beside what it sent before; a receiver that reads it as markup
  escapes it. The digest's and reports' posts are as they were. A
  destination's template is given once: a name given twice under
  `templates:` is refused with its line, as any key given twice is.
- **The Settings page** shows, under Notifications, the routes in force
  (each route's kinds, teams, labels, destinations and whether it goes on,
  and the default), when they were read and the file's hash, a file read
  once and waiting, and why one can't be used; then each destination an
  event goes to, its flag, whether it has its own template, when a notice
  was last sent to it, how many wait, how many of the last day's failed or
  were given up on, and, to an admin, why the latest still unsent failed,
  the paths of files taken out; and a destination gone, whose notices
  still wait or were given up on. No form changes a route. The
  Administration page's card says when the routes can't be used, when they
  name a destination the flags here don't give, and when an event went
  where no route sent it.
- **`/metrics`**: `lapilli_serve_notices_total{to,result}` counts each
  `route:NAME` as it counts the webhook, with a series at 0, `sent` and
  `failed`, from the start; the webhook's, Slack's, teams' and reports'
  are said as before, once they sent. `lapilli_serve_notices_unrouted_total`,
  with `--config`, counts the above; without it, `/metrics` is as it was.
- **Not in the export.** `GET /config.yaml` gives what the ledger holds;
  routes aren't kept there, so a file pasted from it declares none. Keep
  `notify:` in the file that declares it.

## What Lapilli tells of its own sources (bundle 25)

The other way round: what the outbox sends the webhook and Slack, or where
the routes send it ("Who is told what"), when a source `serve` reads goes
down, and when it is back. Two kinds, beside
`source.quiet` (firings copied in), `task.*`, `proposal.*`, `change.*` and
the rest:

| Kind | When | Its `source_read` |
|---|---|---|
| `source.down` | three reads in a row failed (the rules, a cloud's alarms, Loki's rules, Prometheus as the runs ask it, the deploys and marked files), or failing, or quiet, past its bound (the incidents file, the impact signals, an on-call feed, what a job writes through the incidents port); once while it stays down, and no sooner than an hour after it was told back | `id`, `kind`, `name`, `from` (its flag), `state` (`failing` or `quiet`), `last_ok`, `failures` (the reads in a row, -1 where not counted), `error` |
| `source.back` | read well for 15 minutes since its last failure, once it was told down | the same, `state` `ok` |

The `error` is what anyone but an admin reads on the Sources page: without
the paths of `serve`'s files, nor why the ledger's database can't be
reached, nor what may be a credential. Its page (`url`) is `/sources`.
Slack's line says the source's name and flag, and, down, the reads that
failed and why, or since when nothing was read; in `--lang`'s language.
What was told is kept in `meta` (`source-told.ID`), so neither is told
twice across restarts and leaders. Firings copied in stay `source.quiet`'s
alone. The design and its bounds are in
[serveops.md](serveops.md#down-and-back).
