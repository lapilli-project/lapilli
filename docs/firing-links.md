# A link from a notification to its firing

A person knows whether an alert was real when they get it. A link in the
notification opens that alert's firing in Lapilli, with one question:
**did this need someone to act?** The answer is the same verdict as one
given on Alert history ([serve.md](serve.md#what-people-say-of-a-firing)),
and the other controls are there too.

Lapilli doesn't send these notifications and doesn't edit an alert
manager's or a cloud's configuration. It ships templates to paste
([recipes/links](../recipes/links/README.md): Alertmanager, Grafana and
the clouds' own alarms), and a route that finds the firing from what a
template can put in a URL.

## The link

```
https://lapilli.example.com/firing?start=1797224580&l.alertname=CheckoutErrors&l.service=checkout&l.pod=checkout-7f9c
```

| Parameter | What it is |
|---|---|
| `l.NAME=VALUE` | a label the alert carries; `l.alertname` is the rule's name |
| `rule=NAME` | the rule, for a link with no `l.alertname` |
| `start=T` | when the alert started: Unix seconds, or an RFC 3339 time |
| `at=T` | a time the alert was on, for a notification that doesn't say when it started |
| `source=NAME` | the source a cloud alarm's firings are copied in as |

Anything else is passed over. A link holds no token and no id of the
ledger's, so it works after any run and on every replica.

A link is 8 KB at most, a rule's name 512 bytes, with 64 labels of 128
bytes of name and 1,024 of value. A parameter given twice, a name or value
with a character that doesn't show, or a `start` or `at` that isn't a time
or is more than a day ahead is refused (400), and nothing is read for it.

## How the firing is found

`GET /firing` reads the ledger and asks nothing else.

1. The rule: those whose alerts carry the name (a rule told apart as
   `HighErrorRate [severity=critical]` is one of `HighErrorRate`'s), or,
   with `source`, the rule of that source the alert names. A name the
   ledger doesn't have ends here: nothing of the link is shown.
2. Its firings that started within two evaluations of `start`, or were on
   at `at`, allowing the same, or with neither are on now, else started
   latest.
3. **Found**: one whose labels are all among the link's, with the same
   values; of several, the nearest start. Labels the link has and the
   firing doesn't, such as external labels, are passed over.
4. Otherwise those that agree on every label both carry are **listed**, for
   you to pick: a link that left labels out, or a group's link. A cloud
   alarm's link, or one with no time, opens the one that agrees, and says
   when it can't tell which firing was meant.
5. None, and the time is later than Lapilli has replayed: **not recorded
   yet**. The page says how far it has replayed and about when the next run
   comes. From a link that says when its alert started, it also takes the
   answer to "did this need someone to act?", to keep until then (below).
6. Otherwise **none**: the page lists the nearest firings within a day with
   those labels. A replay that differs from what fired is what
   [`--check-replay`](check-replay.md) finds.

The page is a viewer's, behind the same sign-in as every page. Opening a
link never writes anything, so a chat tool that unfurls it or a mail
scanner changes nothing. Answering is a form post by someone whose role
allows it, as anywhere. A link longer than 2,048 bytes loses its query on
the way through Lapilli's sign-in: the page says so, and it opens when
followed again.

`GET /api/v1/firing` gives the same as JSON ([api.md](api.md#peoples-verdicts-on-firings)).

## Answered before it is recorded

A replay runs every `--every`, so a link opened in the minutes after an
alert points at a firing not recorded yet. From a link with `start=` (each
alert's own link), the page then offers one question, **did this need
someone to act?**, with its note, and keeps the answer (ledger schema 038).
"Unrelated to what it caught" and "This was real" need the firing judged:
they are on the page once it is.

No answer is kept from a link that can't tie one firing before it is
recorded: a group's link (`at=`, as PagerDuty's and a Slack button's), a
cloud alarm's (`source=`), or one with no time. The page says so, and when
the next run records the firings, to answer then; a post is refused (409).
Nor is one kept for a start more than five minutes past serve's clock.

- The run that records the firing attaches the answer, as said by its
  person at the time they said it, to the one firing the link ties exactly
  (step 3 above). A "needed action" said of that firing later than the kept
  one wins. The same person answering the same link again replaces their
  answer: one is kept.
- It lapses once the ledger is replayed past the alert's start, two
  evaluations, `--settle` and one `--every`, with no one firing tied: the
  activity log says which it was, `no firing of it was recorded` or
  `recorded, but the link tied none or several of its firings` (a link that
  left out a label the firing has, or two firings at one distance), and
  `lapilli_serve_link_answers_total{outcome="lapsed"}` counts both. The
  first is worth looking into: an alert someone was told of that the replay
  doesn't have. A run held (the history down) holds the answer too.
- Who may: an editor, an admin, or a team's editor of the rule's team as
  the link's labels make it, checked when kept and again when attached. Who
  isn't an admin can't answer for an alert that started more than 14 days
  before. An answer isn't attached, and lapses, when the rule is no longer
  of a team its writer edits, or an editor's role the ledger gave their
  name was taken away or has ended since and none covers the firing (a role
  a flag or a group gives isn't in the ledger). A service account's answer
  isn't attached once the account is removed or has ended; a token taken
  back takes nothing from what was said with it. Each answer kept or changed counts
  among its writer's 30 verdict writes an hour, and 10,000 wait at most.
  `--keep` prunes them, and `lapilli ledger copy` carries them.

Over the API, `PUT /api/v1/verdicts` takes `"until_recorded": true` beside
an `action` ([api.md](api.md#peoples-verdicts-on-firings)). The Outcomes
page counts the firings answered from a link in the last four weeks.

## What is exact, and what isn't

- An Alertmanager or Grafana alert whose link carries every label and its
  start is found when Lapilli recorded a firing of its rule starting within
  two evaluations: the tie notifications use
  ([notifications.md](notifications.md)).
- A link that left labels out, or a group's (PagerDuty's), lists the
  firings for you to pick. A cloud alarm's fixed link opens its latest.
- A firing Lapilli's replay doesn't have, or starts more than two
  evaluations away, isn't found: the page says so and lists the nearest.
