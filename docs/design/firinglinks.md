# A link from each notification to its firing, and a verdict left there

Status: built (steps 1 and 2); accepted 2026-12-14. Under [GOVERNANCE.md](../../GOVERNANCE.md) this adds a
route people reach from outside (a link in a notification) and, in its
second step, a new kind of data in the ledger (an answer kept until its
firing is recorded), so it is designed first. With one maintainer it may
be merged before its week is out, and this note will say so. Its questions
are at the end, decided as proposed.

It builds on [judging.md](judging.md), item 3 ("A person's verdict on one
firing", built in 0.63), on [notifications.md](notifications.md) (the tie
of a notification's alert to its firing, built in 0.20), and on
[signin.md](signin.md).

## Why

Every verdict is only as good as the record of what went wrong
([docs/incidents.md](../incidents.md)). Since 0.63 a person can say of one
firing that it needed someone to act or not, that it was unrelated to what
it caught, or that it was real when Lapilli found nothing it caught. They
can say it only on serve's pages (Alert history, a rule's latest firings,
an incident's page), and few people go there. The deploying team that
asked for those verdicts counted by hand, from its alert channel, which
alerts needed someone to act (judging.md, "Why").

A person knows whether an alert was real when they get it. The
notification is in front of them then: in Slack, in PagerDuty, in an
email. A link in it that opens that alert's firing in Lapilli, with the
verdict a tap away, turns that moment into the record. Each answer makes
`people.action` fuller, and each "unrelated" or "This was real" makes the
stones closer to what happened.

Lapilli doesn't send these notifications and never edits the alert
manager's configuration (ROADMAP, "Not planned"). It gives people the
templates to paste, and a route that finds the firing from what a template
can put in a URL.

## What a notification carries

What is below is read from each tool's public documentation and source,
on 2026-12-14. What only a real account or server can confirm is said so.

### Alertmanager (Prometheus, Thanos, Mimir, VictoriaMetrics, the managed Prometheus of each cloud)

A notification is rendered from the group's data: `Receiver`, `Status`,
`Alerts`, `GroupLabels`, `CommonLabels`, `CommonAnnotations` and
`ExternalURL`. Each alert has `Status`, `Labels`, `Annotations`,
`StartsAt` ("The time the alert started firing"), `EndsAt`,
`GeneratorURL` ("A backlink which identifies the causing entity of this
alert") and `Fingerprint` ("Fingerprint that can be used to identify the
alert").

- **`StartsAt`** is a Go `time.Time` (`StartsAt time.Time` in
  `template/template.go`). Prometheus sets it to the time the alert
  fired, after its `for`: `StartsAt: alert.FiredAt` in `SendAlerts`
  (`rules/manager.go`). A template may call a method of it that takes no
  argument, `{{ .StartsAt.Unix }}` (Go's `text/template`: "The name of a
  niladic method of the data, preceded by a period").
- **`Labels`** is a key-value set with `SortedPairs` ("Returns a sorted
  list of key/value pairs"), `Names`, `Values` and `Remove` ("Returns a
  copy of the key/value map without the given keys"). `SortedPairs` puts
  `alertname` first (template.go; the docs don't say so). The labels are
  every label the alert carries: the rule's, the series', `alertname`, and
  the external labels Prometheus added as it sent it.
- **Functions.** Alertmanager renders with Go's `text/template`, so its
  builtins are there, `urlquery` among them ("Returns the escaped value of
  the textual representation of its arguments in a form suitable for
  embedding in a URL query"); `index` too. Its own add `stringSlice`,
  `reReplaceAll`, `join`, and since 0.28.0 `date`, `tz`, `since` and
  `humanizeDuration`; `safeUrl` and `urlUnescape` are in
  `DefaultFuncs`. Email's `html` field is rendered with `html/template`
  (template.go has both engines); whether a link built with `urlquery`
  comes out the same there is to be checked against a real Alertmanager
  (Tests).
- **`Fingerprint`** is `a.Fingerprint().String()`: the label set's
  FNV-1a 64-bit hash (`prometheus/common` `model/fnv.go`,
  `fingerprinting.go`), labels sorted by name, each name and value
  followed by the byte 255, written `%016x`. It is a hash of every label
  the alert carries, external labels and those `alert_relabel_configs`
  added among them.
- **`GeneratorURL`** is the expression's graph link on the Prometheus
  that evaluated it (`externalURL + strutil.TableLinkForExpression(expr)`,
  `rules/manager.go`). It names the expression, not the alert or the
  firing.
- **Where a link can go**, each a template (`<tmpl_string>` in the
  configuration reference):
  - Slack (`slack_configs`): `text`; `title_link`; an action's `url`
    (`type: button`).
  - PagerDuty (`pagerduty_configs`): `links`, each an `href` and a
    `text` ("Links to attach to the incident"); PagerDuty's Events API
    v2 takes `links` of `href` and `text` on a trigger, and its payload
    is 512 KB at most. Neither says how many links it takes.
  - Email (`email_configs`): `html` (default
    `{{ template "email.default.html" . }}`) and `text`.
  - Microsoft Teams (`msteamsv2_configs`): `text`. Discord, Telegram,
    Jira and the others have message templates too; they aren't
    listed here.
  - A webhook's URL isn't a template in the configuration reference
    (`url: <secret>`), though 0.31.0's changelog says "Support templating
    in url fields": not needed here.

### Grafana

Grafana's notification templates have the same shape: `Receiver`,
`Status`, `Alerts` (`Alerts.Firing`, `Alerts.Resolved`), `GroupLabels`,
`CommonLabels`, `CommonAnnotations`, `ExternalURL`, `GroupKey`,
`TruncatedAlerts`; each alert `Status`, `Labels`, `Annotations`,
`Values`, `StartsAt` ("The time the alert fired"), `EndsAt`,
`GeneratorURL`, `SilenceURL`, `DashboardURL`, `PanelURL`, `Fingerprint`
("A unique string that identifies the alert"), `ValueString` and `OrgID`.

- **Functions.** `urlquery` is in the table of Go's functions on
  Grafana's template language page, with `index` and `eq`; the reference
  page lists Grafana's own, among them `stringSlice`, `join`,
  `reReplaceAll`, `date` and `tz`. `Labels` is a `KV` with `SortedPairs`,
  `Remove` ("Returns a copy of the KV with the keys removed"), `Names`
  and `Values`.
- **Labels.** Grafana adds `alertname` ("the name of the alert rule"),
  which is how Lapilli names a Grafana rule (its title), and
  `grafana_folder`; both can be turned off
  (`unified_alerting.reserved_labels`). Whether labels starting with
  `__` (a rule's UID) are in a template's `Labels` isn't documented.
- **`StartsAt`** is a `Time`, which the reference page links to Go's
  `time.Time`, and its example calls a method of it
  (`{{ .StartsAt.Add 6000000000000 }}`), so `{{ .StartsAt.Unix }}` is
  the same shape; step 1 confirms it on a real Grafana (Tests). `date`
  is the documented way to print it otherwise.
- **`Fingerprint`**: "The labels fingerprint, alarms with the same labels
  will have the same fingerprint" (the webhook page). How it is computed
  isn't documented.
- **`GeneratorURL`**: "URL of the alert rule in the Grafana UI" (the
  webhook page); the template examples show a relative-looking value
  (`?orgId=1`).
- **Where a link can go.** Slack: its `title` and `text` take templates;
  no title link is documented. Email: its subject and message take
  templates ("you can't edit HTML or CSS"). Webhook: the payload carries
  `fingerprint`, `startsAt`, `labels` and `generatorURL` of each alert.
  PagerDuty: the page documents the integration key alone, and no setting
  that takes a template or a link: not documented, so Lapilli ships
  nothing for it until a real Grafana shows one.

### A cloud's own alarms

A cloud sends its alarm's notification itself; what a person can add to
it differs by cloud, and none of them offers the time the alarm began as
a variable that reaches email:

| Cloud | What a person can put in the notification | Templated per alarm instance |
|---|---|---|
| CloudWatch | `AlarmDescription`, 1,024 characters at most | Not documented: a fixed text. What the SNS email shows of the alarm isn't on the pages read: to confirm with a real account |
| Azure Monitor | the rule's `description` ("as defined in the alert rule", in the common alert schema); custom properties | Custom properties take dynamic values (`${data.essentials.monitorCondition}`, documented for metric and log search rules), but "They aren't included in email, SMS, or push notifications": they reach webhooks and Logic Apps only. `${data.essentials.firedDateTime}` follows the documented syntax; no page shows it: to confirm |
| Google Cloud Monitoring | the policy's documentation, and up to three `links` | Documentation variables: `${policy.display_name}`, `${metric.label.KEY}`, `${resource.label.KEY}` and others; no variable for when the incident started. `links` show in email ("Quick Links"), PagerDuty, Pub/Sub and webhooks, not Slack; a link in the documentation's text shows in Slack too. How a variable is escaped inside a URL isn't documented: to confirm |
| OCI Monitoring | the alarm's body (message) | Dynamic variables: `{{id}}` (the alarm's OCID), `{{timestamp}}` ("The evaluation timestamp, in ISO-8601 format"), `{{dimensions.NAME}}` ("renders the first returned value"), `{{alarmUrl}}`. The page's table says the body takes none, and its example uses them: to confirm |

So every cloud can carry a fixed link to its alarm's latest firing, by the
alarm's name and the source its firings are copied in as; Google Cloud and
OCI can add labels, and OCI a time the alarm was on. The base is the same
for all four (GOVERNANCE, "Vendor neutral"); what each adds narrows it.

## The link

### Its form

```
https://lapilli.example.com/firing?start=1797224580&l.alertname=CheckoutErrors&l.service=checkout&l.pod=checkout-7f9c
```

- **`l.NAME=VALUE`**: a label the alert carries, once each. The name is
  in the key, so a name holding `=` or `&` (Prometheus 3 takes any UTF-8
  in a name) is escaped there and read back whole: Go's `ParseQuery`
  unescapes keys. `l.alertname` is the rule's name, as its alerts carry
  it.
- **`rule=NAME`**: the rule, for a link with no `l.alertname` (a cloud's
  alarm, whose firings are copied in under a name of their own).
- **`start=T`**: when the alert started (`StartsAt`): Unix seconds, or an
  RFC 3339 time.
- **`at=T`**: a time the alert was on, for a notification that doesn't
  say when it started (OCI's `{{timestamp}}`, a group's first alert).
- **`source=NAME`**: the source a cloud alarm's firings are copied in as,
  as the notifications port's `?source=` names it.
- Anything else is passed over, so that a later step can add a parameter
  (a fingerprint, Alternatives) without breaking older links.

No token, no secret, no id the ledger made: a link outlives a run (which
gives firings new ids, judging.md "Which firing a post is about") and
works on every replica.

### How serve finds the firing

`GET /firing` reads the ledger and nothing else. In order:

1. **The rule.** The rules the ledger has whose alerts carry the name:
   `response.RuleNames` (`internal/response/page.go:577`) gives the names
   a rule's alerts may carry, its own and, for one told apart from others
   of its name (`HighErrorRate [severity=critical]`), the name alone. With
   `source`, the rule of that source the alert names
   (`recordedNames.of`, `internal/ledger/notifications.go:725`), as a
   notification's alert is tied to it. A name of no rule the ledger has
   ends here: nothing of the link is shown (Attacker's look).
2. **The labels** are taken as the ledger keeps a firing's
   (`verdict.KeptLabels`, `internal/verdict/labels.go:38`): a value past
   the length kept is cut as a firing's is, so the two compare.
3. **The firings looked at**, of those rules: with `start`, those that
   started within two evaluations of it, as a notification's alert is
   tied (`Server.within`, `internal/serve/notifyview.go:213`: twice the
   longest of the group's interval, `--step` and a minute); with `at`,
   those on at that time, allowing the same two evaluations, since a
   replayed firing may start a little after the alert did; with neither,
   those on now, else the latest that started. 1,000 at most (Cost and
   bounds).
4. **Exact**: a firing every label of which is among the link's, with the
   same value: the notifications tie, `among`
   (`internal/ledger/notifications.go:1036`), alarm ids compared as it
   compares them. The link carries labels the firing doesn't (external
   labels, `grafana_folder`): they are passed over. With `start`, the
   nearest start wins. One exact firing is **found**; two at the same
   distance are listed, never picked between (question 8), but for one
   whose labels are the link's own, none more and none fewer, so that a
   listed firing's own link opens it.
5. **Agreeing**: otherwise, the firings whose labels agree with the
   link's on every label both carry: a link that left labels out (its
   template removed them, or a group's link carries the common labels
   alone). They are listed, never picked: **several**. One alone that
   agrees is **found** for a cloud alarm's link (`source=`), whose firings
   carry labels its link can't, and for a link with no time; the page of
   the latter says the link doesn't say which firing.
6. **Not recorded yet**: none found, and the time asked is later than the
   ledger has replayed (`Ledger.Cursor`, less two evaluations). The run
   that records it is still to come.
7. **None**: none found in time the ledger has replayed.

Found, the page names the firing by its series and start, as every form
does (`firingref`, `internal/serve/templates/firings.html:112`), never
by its id alone.

## Not recorded yet: the answer kept, for "needed action" alone

serve replays every `--every` (an hour by default), and records a firing
by the first run whose period reaches its start. A link opened in the
minutes after the alert, which is when most are, points at a firing not in
the ledger yet. Two ways were weighed: keep the person's verdict until the
firing is recorded and attach it then, or say when to come back.

**Decided: keep it, but only the
answer to "needed action" (yes or no) and its note.** The page says when
to come back for the rest.

- **Coming back loses the moment.** A person paged at three in the
  morning answers then or not at all; the whole point of the link is the
  minute they know. Saying "open this again after 15:00" alone would
  leave most links unanswered.
- **"Needed action" doesn't depend on Lapilli's judging.** It changes no
  stone (judging.md, "Did it need action?"), and the person knows it
  without knowing what Lapilli will say. Kept until the run that records
  the firing and attached then, it is exactly what they would have said
  on the firing's page.
- **"Unrelated" can't be kept.** It names the incidents the firing caught
  when it was said, each with its span (`ledger.UnrelatedTo`), so that a
  firing that catches another incident later is white by that one
  (judging.md, "In the window but unrelated"). Before the firing is
  judged there is nothing to name; kept as "unrelated to whatever it
  catches", it would turn black a catch of an incident written down
  hours later that the person never saw.
- **"This was real" can't be kept.** It writes an incident from the
  firing's start and end, and only on a black stone (`Ledger.Real`,
  `internal/ledger/real.go:27`); before the firing is judged its stone
  isn't known (an incident may catch it), and its end isn't either.
- **Where it is kept: a table of its own** (step 2, schema 038,
  `link_answers`). A verdict is kept by its alert's series and start
  (`verdicts`, unique by `(series_id, start_at)`), and a link's alert may
  be one the ledger has never seen (a new pod), so there is no series to
  key it by; and a verdict whose firing isn't there is marked `gone` and
  listed to look at again (judging.md, "Through judging again"), which
  every kept answer would be. A table apart keeps both out of the way.

What is kept, and for how long:

- **Only from a link that can tie one firing**: one by its `start`. A
  group's link says `at=`, a time it was on, and names the labels the
  group shares, so it ties none of a group of several: kept, it would
  lapse every time and read as a replay gap. A cloud alarm's link and one
  with no time are the same. For these the page says why it keeps nothing
  and when the next run records, and the post is refused (409). So it is
  for a `start` more than five minutes past serve's clock: a made-up link
  to tomorrow's alert gets no one to answer ahead. (The page itself still
  reads a time up to a day ahead.)
- **A row**: the rule's name as the link gives it (a rule the ledger has,
  checked as it is kept), the link's labels (as kept, 64 at most), its
  `start`, the answer (`yes` or `no`), its note (500 characters, one line,
  as a verdict's), who said it, when and whether as an admin, the teams
  their write was limited to (`''` for every team), and the cursor past
  which it lapses. One row for a person and a link: answering again
  replaces it, and the same answer again writes nothing.
- **Attached by the judging that records its firing.** `Ledger.judge`
  (`internal/ledger/judge.go:321`) moves people's verdicts to their
  firings before the stones (`moveVerdicts`, `verdicts.go:1210`); right
  after it, the answers whose time is in the span judged are tied to a
  firing by the exact rule above (one firing, the nearest start; two at
  the same distance tie none), and each becomes that firing's "needed
  action" part, said by its person at the time they said it, unless the
  firing's answer was said later (a person who answered on the page
  since wins). The change row says so ("needed action: yes on RULE
  {labels} at START, said from a link at 14:05"); the row is deleted. It
  isn't counted again against the 30 an hour: it was counted when kept.
- **Lapses** once the ledger's cursor passes its start plus two
  evaluations, `--settle` and one `--every`: the run that should have
  recorded the firing has run, and the one after it. It is deleted, and
  the change row says which of two it was: "no firing of it was recorded"
  (a finding in itself, an alert people were paged for that Lapilli's
  replay doesn't have, which `--check-replay` looks into), or "recorded,
  but the link tied none or several of its firings" (a label left out of
  the link, or two at one distance). `lapilli_serve_link_answers_total{outcome="lapsed"}`
  counts both, and those no longer allowed (below); the metric isn't
  split by why, the activity log says it. A run held (the history
  down) holds the cursor, so an answer waits with it.
- **Bounds.** 10,000 rows at most in all, beyond which keeping one is
  refused ("too many answers are waiting for their firings"); each counts
  against its person's 30 verdict writes an hour (`verdictsLeft`,
  `verdicts.go:502`). `--keep` prunes them as firings, `lapilli ledger
  copy` carries them.
- **Who.** As "needed action": an editor, an admin, a team's editor of
  the rule's team as the link's labels make it (`ruleScope`), checked
  when kept and again, by the teams kept, when attached. Who isn't an
  admin answers for no alert started more than 14 days before, checked at
  both. An answer is let go at attach, too, when the ledger saw an editor's
  role taken from its writer's name, or ended, since and none left covers
  the firing; roles a flag or a group gives aren't in the ledger. Only the
  ledger's grants are checked at attach, so a role given by a flag or a
  group is taken as still held. A service account's answer
  (serviceaccounts.md) is let go when the account was removed since, has
  ended, or doesn't edit the firing's team; a token taken back takes
  nothing from what was said with it.

Where nothing is kept, and in step 1 alone, the not-recorded page says
when to come back: nothing is lost, and the link works the same once the
firing is recorded.

## The page

`GET /firing`, a viewer's, as every page is: signed in where serve signs
people in, its role from the sign-in.

### What it shows

The page is laid out as a proposal's is (ui-renewal.md): under the title a
line with the firing's stone and when it was on, then cards. The question's
card comes first, and from 1200 px it is the column at the right, kept in
view; below that everything is one column, so the question is high on a
phone. Found, in this order:

1. **The rule's name**, the page's one `h1`, a link to the rule's page.
2. **Its stone**, on the line under the title, with its sign and its word
   as the other pages give them (caught something, caught nothing, not
   judged, excused), and when: "Started
   14:03, on for 23 minutes" or "Started 14:03, ended 14:41".
3. **The form** (below), high on the page, so that on a phone the first
   screen holds the question.
4. **What Lapilli judged**: the incidents it caught, each a link to its
   page, with the delay and "(linked in the incident tool)" where links.md
   made the catch; "caught nothing written down"; "not judged: no record
   that week"; "excused by the quiet window NAME"; "a re-fire of the
   firing at 13:40". What people said of it already (`verdicttext`).
5. **Its labels**, as Alert history shows them: the firing's own, those
   its rule gives every firing behind a details (#264).
6. **The notifications** that told of it, or what muted it, as a rule's
   latest firings say.
7. **The rule over four weeks**: its firings and how many caught
   something, from the tallies the rules list reads, a line and a link.

Several: the rule's name, "This link fits 3 firings: pick the one this
alert was", and each as a row (its start, stone, labels as chips), each a
link to its own exact link. Not recorded yet: the rule's name, "Lapilli
hasn't recorded this alert's firing yet. It records firings up to 14:00;
the next run, about 15:00, records it", the link's labels as the link
gave them, under "This link's labels", and, where serve keeps
notifications (`--notifications-listen`), "Lapilli was told of this alert
at 14:03, sent to oncall" (`notified`, read by its index
`notified_rule (rule, start_at)`). None: "Lapilli has no firing of RULE
with these labels that started near 14:03", the nearest firings of the
rule whose labels are all among the link's within a day (five at most,
each a link), and that a replay that differs from what fired is what
`--check-replay` finds. A link with nothing in it (one longer than
2,048 bytes loses its query through the sign-in, below) or naming no rule
the ledger has: "This link doesn't point at a firing Lapilli has", and
what a link holds.

### The form

The existing controls, in the existing forms, posting to the existing
routes, each carrying the firing's series and start (`firingref`) and
`back`, the page's own link, so that a post comes back to it with
"Saved":

- **Did this need someone to act?** "Needed action" and "Didn't need
  action", two large buttons, and a note (one line, optional): `POST
  /firings/{id}/verdict`, `action` (verdictsweb.go:34).
- **On a white stone**: "Unrelated to what it caught", with the
  incidents' keys, behind a details, as on Alert history: the same post,
  `unrelated=yes`. Offered first after "Didn't need action" (the
  `no_white` crossing of judging.md).
- **On a black stone**: "This was real": `POST /firings/{id}/real`
  (web.go:151). Offered first after "Needed action" (`yes_black`).
- Who may press what, and the 14 days, are as everywhere
  (`Server.saidOn`, `internal/serve/views.go:2834`): a control the reader
  may not press isn't shown, as on Alert history, and the page says why
  in one line where the form would be ("Your role reads; an editor
  answers here", "Answered only within 14 days of the firing").

Not recorded yet (step 2): "Did this need someone to act?" alone, posting
to `POST /firing/answer` with the link's parameters, and "Lapilli keeps
your answer until it records the firing, then attaches it; it keeps
nothing else of this page". The page is laid out as the found one's: when
the alert started under the title, then the question, at the right from
1200 px. Opened again before the run, it has the reader's own kept answer
pressed, with its note; another person's isn't shown (with no sign-in, or one
that names nobody, everyone is one person, and shares the answer kept). From a link that can't
tie one firing, one line in its place says why nothing is kept.

No script, as every page (GOVERNANCE, "Safe by default"): the order of the
offers follows the answer after the post, served again.

### Languages and phones

Every text goes through `t`, with entries in `i18n/ko.json`, `ja.json` and
`es.json` (about 30 new ones; the test fails on one missing). Korean in
DevOps words: 알림, 정탐률, 백테스트. Phones: the layout's breakpoints
(`lapilli.css`, 600 and 960 pixels), buttons of the existing `seg-btns`
at the touch size the CSS gives them, the note's field at 16 px so Safari
doesn't zoom (ui.md). Checked by `TestPagesAccessible` (one `h1`,
landmarks, a name for every control) in each of the four states and
every language, and by `test/a11y/axe.sh` before the pull request.

## What Lapilli ships to paste

Lapilli writes nothing to an alert manager. It ships templates as recipes
beside the code (GOVERNANCE: a tool's integration is a recipe), tested by
rendering them (Tests).

### Alertmanager: `recipes/links/alertmanager.tmpl`

A template file for `templates:`, with one line to set:

```gotemplate
{{/* Where people reach Lapilli: lapilli serve's --external-url. */}}
{{ define "lapilli.url" }}https://lapilli.example.com{{ end }}

{{/* One alert's firing: when it started, and every label it carries. */}}
{{ define "lapilli.link" }}{{ template "lapilli.url" }}/firing?start={{ .StartsAt.Unix }}{{ range .Labels.SortedPairs }}&l.{{ .Name | urlquery }}={{ .Value | urlquery }}{{ end }}{{ end }}

{{/* A link for each firing alert of a notification: Slack's <URL|text>. */}}
{{ define "lapilli.slack" }}{{ range .Alerts }}{{ if eq .Status "firing" }}
<{{ template "lapilli.link" . }}|Needed action? {{ .Labels.alertname }}>{{ end }}{{ end }}{{ end }}

{{/* The same as plain lines, for an email's text. */}}
{{ define "lapilli.text" }}{{ range .Alerts }}{{ if eq .Status "firing" }}
Needed action? {{ .Labels.alertname }}: {{ template "lapilli.link" . }}{{ end }}{{ end }}{{ end }}

{{/* The group, for a receiver that takes one link: the firings on when its first alert started. */}}
{{ define "lapilli.group" }}{{ template "lapilli.url" }}/firing?at={{ (index .Alerts 0).StartsAt.Unix }}{{ range .CommonLabels.SortedPairs }}&l.{{ .Name | urlquery }}={{ .Value | urlquery }}{{ end }}{{ end }}
```

And in the receivers, each beside what it sends now (Slack's `text`
defaults to `{{ template "slack.default.text" . }}`):

```yaml
templates: [/etc/alertmanager/templates/*.tmpl]
receivers:
  - name: oncall
    slack_configs:
      - api_url_file: /etc/alertmanager/slack-url
        text: '{{ template "slack.default.text" . }}{{ template "lapilli.slack" . }}'
        actions:
          - {type: button, text: 'Needed action?', url: '{{ template "lapilli.group" . }}'}
    pagerduty_configs:
      - routing_key_file: /etc/alertmanager/pagerduty-key
        links:
          - {href: '{{ template "lapilli.group" . }}', text: 'Needed action? Say so in Lapilli'}
    email_configs:
      - to: oncall@example.com
        text: '{{ template "lapilli.text" . }}'
```

- Every label goes in by default: the exact match needs every label of
  the firing in the link, and the template can't tell the rule's from the
  external ones. Labels the replayed firings never carry (external labels
  a Prometheus adds as it sends) may be taken out to shorten the link:
  `(.Labels.Remove (stringSlice "prometheus" "prometheus_replica")).SortedPairs`.
  One the firings do carry, taken out, makes the link "several".
  Behind Thanos or Mimir a replayed series may carry external labels
  (Thanos's sidecars add them to what they serve), so the default keeps
  them all.
- PagerDuty's incident is a group's, so its link is the group's: the
  firings on when the group's first alert started, which agree on its
  common labels, listed. It names a rule only when `alertname` is among
  the group's common labels (`group_by` has it, or the group is one
  rule's); a group of several rules gives a link that names none, and the
  page says so: such a receiver takes the links of `lapilli.text`
  instead, one an alert.
- Slack's `<URL|text>` is its link syntax; whether a raw `&` inside one
  needs escaping as `&amp;` isn't on the pages read: to confirm on a real
  Slack. The button's `url` is a plain field and has no such question.
- While designing, a spike rendered these definitions with Go's
  `text/template` and a key-value set of Alertmanager's shape
  (`SortedPairs`, `Remove`), then read the link back with Go's
  `url.ParseQuery`: a name holding `=`, values holding `|`, `>`, `&`, a
  space and Hangul came back whole, and `urlquery` left no `|` or `>` to
  end Slack's link early. It was deleted; step 1's test does the same
  (Tests).

### Grafana: `recipes/links/grafana.tmpl`

The same definitions, to paste as a notification template (Alerting,
Contact points, Notification templates), then `{{ template
"lapilli.slack" . }}` at the end of a Slack contact point's text, or
`{{ template "lapilli.text" . }}` at the end of an email's message.
Grafana documents no link setting for PagerDuty, so none is given for it.

### A cloud's alarms: in `recipes/links/README.md`

- **CloudWatch**: in `AlarmDescription`,
  `https://lapilli.example.com/firing?rule=disk-full&source=cloudwatch-prod`:
  the alarm's firing on now, else its latest.
- **Azure Monitor**: the same in the rule's description. For an action
  group's webhook or Logic App, a custom property can carry
  `&start=${data.essentials.firedDateTime}` (to confirm).
- **Google Cloud Monitoring**: a documentation link,
  `…/firing?rule=${policy.display_name}&source=google-prod&l.service=${metric.label.service}`:
  shown in email, PagerDuty and webhooks; in the documentation's text for
  Slack.
- **OCI Monitoring**: in the alarm's body,
  `…/firing?source=oci-prod&l.alarm_id={{id}}&at={{timestamp}}`: the
  alarm's firing on at that evaluation. Its firings are labelled with
  the alarm's OCID as `alarm_id` (`recipes/firings/oci.jq`), as the
  notifications port ties them.

### Not a command, not a content finding

- **No `--print-link-template`.** serve's flags configure a server, and
  every other way of telling an operator what to paste is a file or a
  page. The recipes are files to mount or paste; their one line to set
  is `--external-url`.
- **`--check-content` says nothing of links.** It holds what an alert
  says to what its rule has (content.md): a template that doesn't parse,
  an annotation the rule hasn't. A notification without a link to
  Lapilli says nothing wrong, and a finding on every rule of everyone who
  doesn't use links would bury the ones that matter. Where serve reads
  the templates already (`--alertmanager-config`, Grafana's), a later
  step can say on the Notifications page how many receivers link here
  (question 4).

## Counting

- **Stones and numbers don't tell where a verdict was said.** A person's
  "needed action" said from a link is the same answer as one said on
  Alert history: in `people.action` (answered, yes, no, the crossings,
  `share` once 80% are answered), the stones, the report's
  `firings[].action`, the CSV. Nothing in the report or numbers.md
  changes.
- **Use is counted apart** (step 2). The form says it came from a link
  (`via=link`, a hidden field); the change row the write notes keeps it
  in its after (`"via": "link"`), as it keeps every part's before and
  after now (`internal/ledger/verdicts.go`, `keepVerdict`), so no column
  is added for it. `/outcomes`, where use is counted (serve.md,
  "Whether Lapilli earns its keep"), says how many firings people
  answered from a notification's link in the last four weeks, and how
  many people; `/api/v1/outcomes` and MCP's `outcomes` carry it. A
  hidden field can be forged: it counts use, and moves no number a goal
  or a stone reads.
- **Opens aren't counted.** Page reads aren't (serve.md, "Whether
  Lapilli earns its keep"), and a link opened by Slack's unfurler or a
  mail scanner isn't a person.
- **`/metrics`** (step 2): `lapilli_serve_link_answers_total{outcome}`,
  `kept`, `attached` and `lapsed`.

## API and MCP

- **`GET /api/v1/firing`**, a viewer's, takes the page's parameters and
  answers with what the page shows: `state` (`found`, `several`,
  `not_recorded`, `none`); `firing` (its rule, labels, start, end, stone,
  the incidents it caught, and its verdict as `GET /api/v1/verdicts`
  gives one); `candidates` (each its rule, labels, start, stone and
  exact link); `recorded_until` (the cursor). A chat tool that posts its
  own buttons resolves a link with it, then writes with `PUT
  /api/v1/verdicts` by the firing's rule, labels and start, as now. In
  [api.md](../api.md), as `TestAPIDocumented` holds.
- **Kept answers** (step 2): `PUT /api/v1/verdicts` takes
  `"until_recorded": true` beside an `action`: for a firing not recorded
  yet, kept as the form keeps it, answered `202` with the cursor past
  which it lapses; without it, a firing not there is `404`, as now.
  `"unrelated"` with it is refused, for the reasons above.
- **MCP**: nothing new. An agent reads firings and their verdicts with
  `firings`, and sets none (judging.md, "API and MCP").

## Where it plugs in

| Piece | Where | Extends |
|---|---|---|
| Reading a link's parameters, bounds | `internal/serve/firinglink.go` (new) | the firings page's label bounds (`maxLabelName`, `maxLabelValue`, `firingsweb.go:25`) and the notifications port's refusal of characters that don't show |
| Finding the firing | `Ledger.FiringsForLink` in `internal/ledger/firinglink.go` (new) | `response.RuleNames`, `recordedNames.of`, `among`, the nearest start of `tier.tie`; a read of a rule's firings by `firings_rule` with a `LIMIT`, as `firingsNear` reads (`verdicts.go:1280`) |
| The page | `internal/serve/templates/firing.html` (new), `page("firing", s.firingPage)` in `web.go` | `firingLine`, `Server.saidOn`, the `verdict` and `firingref` templates of `firings.html`, the stone words of the other pages |
| Not recorded yet | the same | `Ledger.Cursor` (`ledger.go:664`), `--every`; `notified` near the start |
| The API | `GET /api/v1/firing` beside `GET /api/v1/verdicts` | `apiFiring`, `verdictOut` (`verdictsweb.go`) |
| Kept answers (step 2) | `internal/ledger/linkanswers.go`, `schema/038.sql` and `schema/postgres/038.sql`; `POST /firing/answer` under `s.teamWrite` | `verdictsLeft`, `ruleScope`, `changeAt`; attached in `Ledger.judge` after `moveVerdicts`; pruned with `--keep`; copied by `ledger copy` |
| Recipes | `recipes/links/` | rendered in a Go test with Alertmanager's data's shape |
| Docs | `docs/firing-links.md` (new, a line in `docs/README.md` and in `docs/ko/README.md` and `docs/ja/README.md`), `docs/api.md`, `docs/serve.md`, `docs/limits.md`, CHANGELOG | |

Nothing in `internal/replay`, `internal/rules`, `internal/source` or
`internal/verdict` changes: no replay, no judging. `cmd/lapilli` gains no
flag.

## Cost and bounds

The link reads the ledger, and asks the history, Grafana, a cloud and any
other tool nothing: no request, so no rate limit of any tool is touched,
and a replay costs what it costs now.

- **A link** is 8 KB at most, whole; a rule's name 512 bytes (as the
  notifications port takes), 64 labels, each name 128 bytes and value
  1,024 (cut to what the ledger keeps, then compared); a label given
  twice, a name or a value holding a character that doesn't show (a
  control character, a zero-width space, a mark that turns text right to
  left), `start` or `at` that isn't a time, or more than a day ahead of
  serve's clock: the page says the link is malformed, with 400, and
  reads nothing.
- **One open** sends the ledger a fixed number of statements, whatever
  the rule fired: the rules by name (in memory where the rules are
  cached), the rule's firings in the span with `LIMIT 1001`, their
  series' labels, the found firing's catches and verdict
  (`VerdictsOf`), the cursor, and, not found, the notified alerts near
  the start. Held to by count in `TestPagesScale`, as every page is,
  not by time. Memory: the firings read, 1,000 at most with their labels
  (4 KB at most each).
- **More than 1,000** firings fit: "This link fits more firings than
  Lapilli lists: it needs more of the alert's labels", and the rule's
  page for the hour.
- **Kept answers** (step 2): 10,000 rows, a person's 30 writes an hour,
  and, per judging, the answers in the span judged, by an index on their
  time, tied with one read of each rule's firings in it.

### Through the sign-in

serve sends a browser that isn't signed in to sign in, and back to the
page it asked for; but its query only while it is 2,048 bytes at most
(`maxNext`, `internal/serve/rulesquery.go:72`; `notSignedIn`,
`signin.go:485`), because the sign-in's cookie holds it and a browser
drops one past 4,096. A link longer than that comes back as `/firing`
alone, which says so: "this link lost what it pointed at on the way
through sign-in; you are signed in now, so open it again". A typical
alert's link, eight labels of 30 bytes, is about 400 bytes. A sign-in
proxy in front (`--user-header`) has limits of its own, not known here.

## Attacker's look

- **Before they prove who they are.** `/firing` is a page: with a sign-in
  of serve's own or a proxy, someone not signed in reaches the sign-in and
  nothing else (`signedIn`, `signin.go:358`). With no roles and a listener
  beyond loopback, everyone who reaches it is a viewer (`roles.go:91`) and
  sees what Alert history shows them already.
- **GET never changes anything.** Slack fetches "every URL in a message"
  to unfurl it, for webhooks and apps by default; Microsoft's Safe Links
  scans URLs before delivery and when they are clicked. Each such GET
  reads, or is sent to sign in. Every write is a `POST` (or the API's
  `PUT`), behind the sign-in, by a role, and under Go's
  `CrossOriginProtection` (`web.go:177`: non-safe cross-origin browser
  requests are refused, by `Sec-Fetch-Site` or `Origin` against the
  host) and the page's `form-action 'self'` (`web.go:706`).
- **Nothing in the link is believed.** It is a key to look up, never a
  name to show: a rule the ledger doesn't have isn't named on the page
  (no "Lapilli says: call 555…" in Lapilli's own type), a firing is shown
  from the ledger's own rows, and a link's labels appear only on the
  not-recorded page, under "This link's labels", escaped, isolated
  (`bdi`), bounded, and refused with characters that don't show. Nothing
  of a link goes to `/metrics`, the log, a notice or MCP.
- **What a crafted link can make a person do.** Answer "needed action"
  about a firing they didn't mean: the page shows the firing's rule,
  start and labels from the ledger before the buttons, and a kept answer
  shows the labels it will be tied by. It moves `action.share` alone,
  and is undone as any answer is. It can't make them say "unrelated" or
  "This was real" of anything they don't see.
- **How much they can make serve read.** A fixed number of statements a
  page, 1,001 firings at most, as any page. A kept answer costs a write
  counted against the person's 30 an hour, 10,000 rows at most in all.
- **No secret in a link.** No token, no session, no id; the templates
  read nothing secret. The labels go into the URL: a label holding what
  shouldn't be in a URL (and so shouldn't be in an alert) can be taken
  out with `.Labels.Remove`. The page sends `Referrer-Policy:
  no-referrer` (`web.go:709`), so its address isn't handed to what it
  links to; it links only to serve's own pages, and `back` is held to
  them (`safeBack`).
- **`--external-url` builds them**, and serve answers only the host
  names it is given (`Server.hosts`): a link to another name is refused
  as any request to one is.

## Fidelity: what is found exactly, what isn't

- **Exact**: an Alertmanager or Grafana alert whose link carries every
  label and its `StartsAt` is found when Lapilli recorded a firing of its
  rule with labels all among the link's, starting within two
  evaluations: the tie notifications have used since 0.20, which
  `test/e2e/service.sh` checks against a real Grafana 13.3.1 (its
  notifications each tied to the firing Lapilli replayed). For
  Prometheus's rules, `StartsAt` is `FiredAt`, when `ALERTS` turns
  `firing`, and `--check-replay` holds the replay's starts to those
  within the same two evaluations ([check-replay.md](../check-replay.md),
  "When two firings are alike"; `test/e2e/kubernetes-rules.sh` on
  kube-prometheus-stack's rules). No test yet opens an Alertmanager's
  own notification's link: step 1 adds one (Tests).
- **Approximate, and said so**: a link that left labels out, and a
  group's link (PagerDuty's), list the firings that agree, for the person
  to pick; a cloud alarm's fixed link opens its firing on now or its
  latest ("the latest firing Lapilli recorded of RULE; this link doesn't
  say which firing"); OCI's link, the firing on at its evaluation's time.
- **Not found, and said so**: an alert whose firing Lapilli's replay
  doesn't have, or starts it more than two evaluations away (late
  samples, a Prometheus restart, a `for` that differs, a rule Lapilli
  doesn't replay): the none page names the nearest firings of the rule
  with those labels and points at `--check-replay`. A kept answer for it
  lapses, and is counted.

**The biggest risk** is the second half of that: when the replay starts a
firing more than two evaluations from `StartsAt`, the link finds no
firing, though it fired, and a kept answer lapses. It is the same risk
the notifications tie carries now, measured by `--check-replay` and
`lapilli_notifications_agreement`; the none page makes it visible to the
person, with the nearest firings to pick.

## What stays out

- **Editing Alertmanager's or Grafana's configuration**, or a cloud's
  alarm (ROADMAP, "Not planned"). Templates are pasted by people.
- **Keeping "unrelated" or "This was real"** before the firing is judged
  (above).
- **A fingerprint in place of labels** (Alternatives), in the first two
  steps.
- **Buttons that answer in the notification itself** (Slack's
  interactive messages, PagerDuty's custom actions): each would be a
  tool's integration posting into serve with a token, and the answer
  would come from the tool, not a signed-in person. A chat tool can do it
  with the API above.
- **Counting opens.**
- **An MCP tool for links.**

## Alternatives

- **The fingerprint (`fp=`) in place of labels**: a short link, 16 hex
  characters. Lapilli can compute Alertmanager's fingerprint only from
  the alert's whole label set: the replayed firing lacks the external
  labels and what `alert_relabel_configs` added, and Grafana documents no
  algorithm. Where notifications are kept, their alerts have the labels
  as sent (`notified.labels`), whose FNV-1a hash is Alertmanager's
  fingerprint, so an `fp` could be resolved through them, for
  Alertmanager's notifications only; a later step, once a link's length
  is shown to matter (question 3).
- **The generator URL**: it names the expression's graph (Prometheus) or
  the rule's page (Grafana), not the alert; parsing a tool's URL shape
  to find a rule would trust a format neither documents as stable.
- **A link to the firings page** (`/firings?rule=&day=&label=`) instead
  of a page of its own: no new page, but it lists a day, its form is a
  table's row, and it doesn't fit a phone's first screen.
- **A signed link** (an HMAC of its parameters with a key of serve's):
  it would stop crafted links, but the template that builds the link
  can't sign (no secret in a template, and none of the alert managers
  has an HMAC function), and what a crafted link can do is bounded
  above.
- **Saying when to come back, and keeping nothing**: simpler (no
  schema), and step 1 does just that; it loses the answers of people who
  won't come back, which are most of them.

## Tests

Step 1:

- `internal/ledger/firinglink_test.go`: found, by `start` within two
  evaluations (a firing two steps off still found, three not), by `at`,
  by neither (on now, else the latest); a rule told apart
  (`HighErrorRate [severity=critical]` by `l.alertname=HighErrorRate`
  and `l.severity=critical`); a cloud alarm by `source` and by
  `alarm_id`; external labels in the link passed over; two exact at the
  same distance are several; agreeing but not exact are several, never
  found; a label value past the kept length cut and still found; 1,001
  firings say more than Lapilli lists; a rule the ledger doesn't have.
- `internal/serve/firinglink_test.go`: each state's page and
  `/api/v1/firing`'s JSON; the form posts and comes back to the same
  link with "Saved"; a viewer's page without the controls, and
  with why; a link longer than `maxNext` through a sign-in comes back as `/firing` and says so; every
  bound refused with 400 and nothing read (counted statements); an
  unknown rule's name and a link's labels with a right-to-left mark not
  on the page; GET writes nothing (the ledger's change count before and
  after); a cross-origin POST refused; with no `--external-url`, the
  same page.
- `internal/serve/scale_test.go` (`TestPagesScale`): `/firing` held to a
  count of statements and rows over the busy ledger, found and not.
- `TestPagesAccessible` and the translation test over the four states in
  every language; `TestAPIDocumented` for the route.
- `internal/serve/firinglinkrecipe_test.go` (beside serve's parser, which
  it reads the links back with):
  `alertmanager.tmpl` and `grafana.tmpl` parsed with `text/template` and
  rendered with data of Alertmanager's shape (a `KV` with `SortedPairs`,
  alerts with `StartsAt`), every label a name or value with `&`, `=`,
  `|`, a space and Korean in it; the link read back by serve's parser
  gives the same labels and time; they parse with no function but Go's own.
- Against real servers, in the jobs that run them now: `test/e2e/routing.sh`
  points a Slack receiver's `api_url` at its own capture of what is sent,
  and `test/e2e/service.sh` gives Grafana 13.3.1 the template on a Slack
  contact point the same way: each link sent is opened on the serve
  under test, and found. That confirms `.StartsAt.Unix` on Grafana, and
  what Slack's message carries; email's `html` (html/template) is checked
  in the routing job too, through a capture of SMTP, if the job's image
  has one, else said in docs as not checked.

Step 2: the migration pair and `test/e2e/postgres.sh`'s schema check
(`'^37\|0$'`); kept, attached by the run that records the firing (the
person and time kept, a later answer on the page winning), lapsed past
the cursor, held while runs are held, refused past 10,000 and the 30 an
hour, a team's editor's scope checked twice; "unrelated" refused with
`until_recorded`; the activity log's rows; `--keep` and `ledger copy`;
`/outcomes`' count from `via`; the metric.

No test bounds time; goldens in UTC pass in `Asia/Seoul` too.

## Steps

**Step 1: the link, the page, the recipes (no schema; a patch release).**
What it is:

1. `GET /firing` and `GET /api/v1/firing`: the link's parameters read and
   bounded; the firing found by `Ledger.FiringsForLink` (rule names told
   apart and by source, labels as kept, `start`, `at` or neither, exact
   by `among`, nearest start, 1,000 at most).
2. The page in its four states (found, several, not recorded yet, none)
   and the empty link, in four languages, on a phone; found, with the
   existing verdict forms coming back to it.
3. Not recorded yet says when to come back: the cursor and `--every`, and
   the notification kept, where one was.
4. `recipes/links/` (Alertmanager's template file, Grafana's notification
   template, the clouds' lines), rendered in tests; `docs/firing-links.md`.

It is useful alone: every link opened after the run that records its
firing (the next morning's review, a Slack thread read later, the weekly
digest's discussion) opens the firing and takes the verdict, and every
link opened sooner says when it will. Its fidelity is the notifications
tie's: exact as above, the rest listed or said. About 2,500 lines with
tests.

**Step 2: answers kept until recorded (schema 038; a minor release).**
`link_answers`, `POST /firing/answer`, `"until_recorded"` on `PUT
/api/v1/verdicts`, attached in `judge`, lapsing, the metric, `via` counted
in `/outcomes`.

**Step 3, later, each on its own:** `fp=` resolved through kept
notifications; the Notifications page saying how many receivers' templates
link to `--external-url` (where `--alertmanager-config` and Grafana's
templates are read already); the digest's line saying how many answers
came from links.

## Questions, decided

Each proposed answer was accepted on 2026-12-14, as written.

1. **Keep answers before the firing is recorded?** Decided: yes, "needed
   action" alone, in a table of its own (step 2, schema 038), attached by
   the judging that records the firing, lapsing one run after it should
   have; never "unrelated" or "This was real", which need the firing
   judged.
2. **The link's labels: all of them by default?** Decided: yes. The exact
   match needs every label the firing has, and the template can't tell
   which those are; the recipes show how to take out external labels to
   shorten a link, and say what it costs ("several").
3. **A fingerprint (`fp=`)?** Decided: not in steps 1 and 2; a later
   step, through kept notifications, once links past 2,048 bytes are seen
   to matter.
4. **`--check-content` on links?** Decided: no finding on a rule. A
   later step may count, on the Notifications page, the receivers whose
   templates link to `--external-url`.
5. **A command that prints the templates?** Decided: no; recipe files,
   and the docs page.
6. **Use counted apart?** Decided: only in `/outcomes` (and its API and
   MCP tool), from `via` in the change rows; nothing in the stones, the
   report or numbers.md, and opens not counted.
7. **The route's name.** Decided: `/firing` (the page) and
   `/api/v1/firing`, beside `/firings` (a day's) and `/api/v1/verdicts`.
8. **A link that fits several firings.** Decided: list them, each with
   its own exact link, and never pick one, unless one alone ties exactly.
   A guess would put a person's answer on a firing they didn't get.
9. **A cloud alarm's fixed link.** Decided: it opens the alarm's firing
   on now, else its latest, and the page says the link doesn't say which
   firing. No cloud offers the start as a variable that reaches email.

## Sources

Read on 2026-12-14.

- Alertmanager's notification template reference (data, alert fields,
  `KV` methods, functions):
  https://prometheus.io/docs/alerting/latest/notifications/
- Alertmanager's configuration (`slack_config`'s `text`, `title_link` and
  `action_config`; `pagerduty_config`'s `links` and `link_config`;
  `email_config`'s `html` and `text`; `msteamsv2_config`; `webhook_config`):
  https://prometheus.io/docs/alerting/latest/configuration/
- Alertmanager's template data and functions (`StartsAt time.Time`,
  `Fingerprint: a.Fingerprint().String()`, `SortedPairs`, `DefaultFuncs`,
  `safeUrl`, `urlUnescape`, the text and HTML engines):
  https://github.com/prometheus/alertmanager/blob/main/template/template.go
- Alertmanager's changelog (0.28.0: `date`, `tz`, `since`,
  `humanizeDuration`; 0.31.0: templating in webhook URLs):
  https://github.com/prometheus/alertmanager/blob/main/CHANGELOG.md
- Prometheus's alerts as sent (`StartsAt: alert.FiredAt`,
  `GeneratorURL`): https://github.com/prometheus/prometheus/blob/main/rules/manager.go
- A label set's fingerprint (FNV-1a 64, sorted names, separator 255,
  `%016x`): https://github.com/prometheus/common/blob/main/model/signature.go,
  https://github.com/prometheus/common/blob/main/model/fnv.go,
  https://github.com/prometheus/common/blob/main/model/fingerprinting.go
- Go's templates (`urlquery`, a niladic method as `.Method`):
  https://pkg.go.dev/text/template
- Grafana's notification template reference and language (data, alert
  fields, functions, `KV`):
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/template-notifications/reference/,
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/template-notifications/language/,
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/template-notifications/examples/
- Grafana's reserved labels:
  https://grafana.com/docs/grafana/latest/alerting/fundamentals/alert-rules/annotation-label/
- Grafana's contact points (webhook payload, Slack, PagerDuty, email):
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/webhook-notifier/,
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-slack/,
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/pager-duty/,
  https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-email/
- CloudWatch's `AlarmDescription` and its alarm state events:
  https://docs.aws.amazon.com/AmazonCloudWatch/latest/APIReference/API_PutMetricAlarm.html,
  https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/cloudwatch-and-eventbridge.html
- Azure Monitor's common alert schema and custom properties:
  https://learn.microsoft.com/en-us/azure/azure-monitor/alerts/alerts-common-schema,
  https://learn.microsoft.com/en-us/azure/azure-monitor/alerts/alerts-create-metric-alert-rule,
  https://learn.microsoft.com/en-us/azure/azure-monitor/alerts/alerts-create-log-alert-rule
- Google Cloud Monitoring's documentation variables and links:
  https://docs.cloud.google.com/monitoring/alerts/doc-variables
- OCI Monitoring's alarm message format and dynamic variables:
  https://docs.oracle.com/en-us/iaas/Content/Monitoring/alarm-message-format.htm
- PagerDuty's Events API v2 (`links`, the 512 KB limit):
  https://docs.pagerduty.com/developer/send-alert-event,
  https://docs.pagerduty.com/developer/events-api-v2-overview
- Slack's link syntax, `title_link`, and unfurling ("Our servers must
  fetch every URL in a message"):
  https://docs.slack.dev/messaging/formatting-message-text,
  https://docs.slack.dev/legacy/legacy-messaging/legacy-secondary-message-attachments.md,
  https://docs.slack.dev/messaging/unfurling-links-in-messages/
- Go's `CrossOriginProtection` (go1.25):
  https://pkg.go.dev/net/http#CrossOriginProtection
- Microsoft Safe Links (scanned before delivery, and at click):
  https://learn.microsoft.com/en-us/defender-office-365/safe-links-about
