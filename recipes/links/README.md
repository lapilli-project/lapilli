# Links from a notification to its firing

A link in each notification opens that alert's firing in Lapilli, where
whoever got it says whether it needed action
([docs/firing-links.md](../../docs/firing-links.md) says what the link
holds, how the firing is found and what the page does). Lapilli never
edits an alert manager's or a cloud's configuration: these are to paste.

In each, `https://lapilli.example.com` is `lapilli serve`'s
`--external-url`: the address people reach it at.

## Alertmanager

Mount [`alertmanager.tmpl`](alertmanager.tmpl), set `lapilli.url` in it,
and add its templates to what each receiver already sends (Slack's `text`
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

- `lapilli.slack` and `lapilli.text` give a link an alert, `lapilli.group`
  one for the notification: the firings on when its first alert started,
  listed to pick among. A group's link names a rule only when `alertname`
  is one of its common labels (`group_by` has it, or the group is one
  rule's); for a receiver whose groups hold several rules, use the links
  of `lapilli.text` instead.
- Every label goes into the link, as the firing is found by them. Labels
  your replayed firings never carry, such as the external labels a
  Prometheus adds as it sends, can be left out to shorten it:
  `{{ range (.Labels.Remove (stringSlice "prometheus" "prometheus_replica")).SortedPairs }}`.
  Leaving out one the firings do carry lists the firing to pick instead of
  opening it. Behind Thanos or Mimir a replayed series may carry external
  labels, so keep them all unless you have looked.
- A label that shouldn't be in a URL (a proxy's or a chat tool's logs
  keep URLs) shouldn't be in an alert; leave it out with `.Remove` too.

## Grafana

Paste [`grafana.tmpl`](grafana.tmpl) as a notification template, set
`lapilli.url`, then end a Slack contact point's text with
`{{ template "lapilli.slack" . }}`, or an email's message with
`{{ template "lapilli.text" . }}`.

## A cloud's own alarms

A cloud sends its alarm's notification itself, and what can be added to
it differs. `source=` is the source the alarm's firings are copied in as
(`recipes/firings/`), as the notifications port's `?source=` names it.
These are read from each cloud's documentation, not tried on a real
account.

| Cloud | Where | What to put there |
|---|---|---|
| CloudWatch | the alarm's `AlarmDescription` | `https://lapilli.example.com/firing?rule=disk-full&source=cloudwatch-prod` |
| Azure Monitor | the alert rule's `description` | `https://lapilli.example.com/firing?rule=disk-full&source=azure-prod` |
| Google Cloud Monitoring | the policy's documentation, as a link or in its text | `https://lapilli.example.com/firing?rule=${policy.display_name}&source=google-prod&l.service=${metric.label.service}` |
| OCI Monitoring | the alarm's body | `https://lapilli.example.com/firing?source=oci-prod&l.alarm_id={{id}}&at={{timestamp}}` |

- CloudWatch's and Azure's fixed links open the alarm's firing on now,
  else its latest, and the page says it doesn't know which was meant. In
  Azure, a custom property of an action group reaches webhooks and Logic
  Apps only; there `&start=${data.essentials.firedDateTime}` may name the
  firing (to confirm).
- Google's `links` show in email, PagerDuty and webhooks, not Slack; a
  link in the documentation's text shows in Slack too. How a variable is
  escaped inside a URL isn't documented: check a link with a name that has
  a space in it. A variable is put in as it is, and the documentation
  names no function that escapes one, so a policy name or a `service`
  label with `&` or `#` in it cuts the link short or adds a parameter to
  it: write that policy's link with the values in it, escaped (`%26`,
  `%23`), or leave the label out.
- OCI's link names the alarm by its OCID, as `recipes/firings/oci.jq`
  labels its firings, and the time of the evaluation that sent it.
