# Changing rules

Lapilli reads by default, and changes only what a person approves
([docs/design/changes.md](design/changes.md)). It proposes changes to
rules from what it finds: a longer `for` for a noisy rule, the threshold or
`for` that would have caught a near miss, retiring a spare rule or one that
never fired in twelve weeks. It proposes retiring one that never fired only
if an incident was written down that began in those twelve weeks (an impact
window nobody has decided isn't one), and never a critical one
(`--critical-severities`): a rule on a certificate's expiry or a site being
down is silent while all is well. A person can still propose it from the
rule's page. Each proposal is one rule, with the change
written as where the rule is kept expects it, and its evidence: the change
backtested over the twelve weeks to now (firings, incidents caught, lost or
caught later), or, for retiring, what the rule did, with the caveat that a
rule may wait for a rare incident. People propose from a rule's page too,
and agents over MCP. Proposals are on `/proposals`, on each rule's page,
and marked on the rules list; one can be made into a task. A rule has one
proposal waiting at a time, and a person, with their agents, makes twenty
an hour at most.

## Fixing what a rule says

A fix to what a rule says, one annotation (`summary`, `description`,
`runbook_url` or `runbook`) set or taken out, is proposed the same way, with
the text written by a person or an agent: Lapilli writes none itself. The
rule's page offers one beside each finding of the content check that the
text can fix, a missing runbook, say, and the proposal carries the finding.
It doesn't change when the rule fires, so it has no backtest, and the rest
of the rule comes out as it was, byte for byte. The text must be a template
that parses in the rule's language, calling only the functions it has
(Prometheus's since 2.45; Grafana's, with its own) and never `query`:
Prometheus refuses a whole file for a function it hasn't. What a template
fills in is written as the alert's labels and values have it: in a link
(a `runbook_url` of `https://wiki.example.com/{{ .Labels.service }}`), a
value isn't URL-encoded unless the text says so (`urlquery`), so one with
a `/`, a `?` or a `#` in it changes where the link goes. Lapilli checks
that the template parses, not what it makes of a link; the content check
shows the runbook as a link only with nothing a template fills in.

## Proposing a new rule

A new rule is proposed too, from the proposals page's **Propose a new
rule** or an agent's `propose` (kind `add`), held to what it is to do
before anyone approves it
([docs/design/expectations.md](design/expectations.md), step 5): one
alerting rule in Prometheus's form (its `expr` LogQL for a Loki place), named apart from every rule (one added and
applied through an API counts before the rules are read again), a place
among those serve offers (a rule file's group or a new one, a Grafana
folder's group, not of a folder whose title another folder has too, a
ruler namespace's group or a new one (Loki's namespaces as
`loki:NAMESPACE`), a Loki rule file's group or a new one (its rule written
in LogQL, and without a `keep_firing_for`, which Loki drops from a file),
CloudWatch's or Google Cloud's alarms, with a `for` the cloud takes: whole seconds, in CloudWatch a day
at most), whom it tells among whom the rules there already tell (in
Grafana, one of their contact points where each of them names one, none
where none does; in CloudWatch, an SNS topic, an OpsItem or a response
plan, never a Lambda function or an automation; in a rule file or a ruler,
no one: its labels route it through Alertmanager), and one expectation at
least; its labels are plain text, and with its group's they say its team,
whose editors may propose it (and are shown its form) and whose
approvers, freezes and `changes_in` hold it. Lapilli writes the rule
itself where it goes, replays it over the twelve weeks with nothing
beside it, and holds it to each expectation; no one approves it while
one is broken, or its backtest didn't replay it, and it isn't carried
out once checked again if one is broken, one it met as it was approved
isn't known now, or its group's labels give it another team than as it
was proposed. It goes the way a change goes there; undone,
the rule is deleted; once added, its expectations go where an accepted
draft of them goes ([Keep judging](serve.md)).

## Approving a proposal

Nothing is changed until a person approves it, on its page, in a browser:

- `--approvers` names who may (people and groups, as `--editors` does); the
  admins when it isn't given. `--changes` needs roles (`--editors` or
  `--admins`), as without them whoever may change anything is an admin,
  and someone to approve. `--approvals 2` asks for two people, of a proposal approved by
  one before it was raised too, unless it was carried out already. No one
  approves their own proposal, or one an agent made for them, in any letter
  case. An undo of an applied change is the exception: the one approver
  who asks for it approves it, whatever `--approvals` says. Name two people
  or a group: with one approver alone, what they propose, no one approves,
  and `lapilli preflight` says so.
- A `for`, a threshold or turning a rule off has one more box, unticked and
  not required: "Take it back if, within four weeks, it misses an incident
  the rule as it was would have caught." Ticking it approves that undo in
  advance ([below](#checking-a-change-against-later-incidents)). The first
  approver chooses; with `--approvals 2` the second is told the choice, and
  approving approves that too. The box is offered for a change Lapilli can
  check later: one it carries out, whose backtest replayed the rule.
- The form is signed for the person and the proposal as it stood, and comes
  from the page itself (`Sec-Fetch-Site: same-origin`). The API, MCP and
  every token can't approve.
- The page shows the change as a diff and its backtest, now beside as
  proposed; approving, and asking for an undo, takes a box ticked, "I have
  read the backtest", which the server checks too.
- What a proposal's evidence says is worked out when it is read, whatever
  version of lapilli made it: whether its `for` is one one event can't
  outlast, and whether its backtest's period had an incident written down
  to judge its firings by. With none, the backtest counts its firings and
  doesn't judge them: fewer aren't better, nor more worse.
- A proposal waiting for approval whose backtest was replayed or judged
  otherwise than this lapilli does, or whose period's record changed
  since, is stale, and isn't approved until it is backtested again:
  with `--changes`, Lapilli does it itself for those an earlier lapilli
  backtested, a few each run of its work, and an editor can
  from its page, with this lapilli, over the twelve weeks to now, the old
  backtest kept in its history and the approvals given to it withdrawn and
  told (`proposal.backtested`). `/proposals?stale=1` lists the stale ones.

## Carrying out a change

`--changes` turns carrying them out on; without it Lapilli only proposes.
With it, each approved change is checked again first: the rule is read
again and refused if it changed, the backtest is run again and refused if
it says something worse than what was approved (an incident caught that
would now be missed), and the rule as it was is kept for undo. Then:

- **A rule in git** is handed to a recipe in
  [recipes/changes](../recipes/changes/README.md), which runs where the
  repository's credentials are and opens a pull request: GitHub, GitLab,
  Bitbucket (Cloud or Data Center), Gitea or Forgejo, Azure DevOps, or
  Gerrit, where it is a change for review. The recipe reaches
  `--jobs-listen` with the token in `--changes-recipe-token-file`, which can
  read the changes approved and say what became of each pull request, and
  nothing else. Without that token no recipe can read them: an approved
  change waits, and the proposal's page, the proposals page, the log at
  start and `lapilli preflight` say so. A person can make the change from
  the diff on its page. The recipe takes as the change's only a pull request it
  opened: from the repository itself, into the base branch, by its own
  account, or, when the host refuses another, the one open from Lapilli's
  branch there; never one from a fork. The change is written into the file as
  it was read, comments, order and quoting kept. A merge isn't the change
  applied: it is once Lapilli reads the rules with it, and the outcomes
  page measures it from then.
- **A rule kept only in Grafana** is changed through its provisioning API
  with the token in `--changes-grafana-token-file` (a service account that
  may write the rules Lapilli may change). One Grafana keeps from files, or
  another tool keeps through its API, is refused. The rule stays editable in
  Grafana's UI. What became of the change is read back from Grafana, not
  taken from its answer; until it can be, the change is kept as applying,
  with the rule as it was, and never sent again.
- **A rule kept in a managed Prometheus ruler**, read with `--ruler`, is
  changed through the ruler's own API, and only in the namespaces (Azure:
  the rule groups, `RG/NAME`) `--changes-in` names, a name or a prefix
  ending in `*`: a ruler can't say which of its rules a tool keeps, so the
  operator says which it doesn't. Name none that mimirtool, Terraform or
  Alloy's `mimir.rules.kubernetes` syncs. An Amazon namespace or an Azure
  rule group tagged as another tool's (CloudFormation's own tag, or one
  `--changes-managed KEY=VALUE` names) is for a person. What a write
  replaces, a Mimir or Cortex group, an Amazon namespace or an Azure rule
  group, is read again just before: the rule itself changed since is
  refused as stale; only other rules in it changed, the change is made
  afresh, theirs as they now are. It is kept for undo, then written with
  the write credential of its kind (`--changes-ruler-token-file`,
  `--changes-aws-role`, `--changes-azure-client-id`), and read back: an
  Amazon namespace stays applying while it is `UPDATING`. A group goes
  with its last rule; an Amazon namespace's or an Azure rule group's last
  rule is for a person. A Mimir's or a Cortex's change is written only in
  the tenant it was proposed in (`--ruler-tenant`): after a restart naming
  another, it is refused once approved. One proposed before 0.70.0, which
  kept no tenant, is written only while none is set.
- **A rule kept in Loki's ruler**, read with `--loki-loaded-rules`, is
  changed through Loki's ruler's API (`/loki/api/v1/rules`) as a Mimir's
  is, and only in the namespaces `--changes-in` names as `loki:NAMESPACE`
  (or `loki:PREFIX*`): `--changes-in shop` names `--ruler`'s namespace
  `shop`, never Loki's. It takes a way of its own, Loki's ruler's API, so
  that it is written only to `--loki`. Writes carry
  `--changes-loki-token-file`'s token, a token of their own, and
  `--loki-tenant` as `X-Scope-OrgID`, in the tenant the change was
  proposed in alone. Loki takes writes only when its ruler
  keeps its rules in an object store (or on the filesystem through its
  object store client, `use_thanos_objstore`), not in local files
  (`ruler.storage.type: local`).
- **A rule kept in a Loki rule file**, read with `--loki-rules`, goes the
  git path as any rule file's does: a longer `for`, a number, what it says
  or its deletion is a pull request that changes that one rule in the file
  and keeps every other line, backtested in LogQL. A rule file has no
  "off", so a rule there is retired by deleting it.
- **A cloud's own alarm**, read with `--alarms`, is changed through its
  cloud's API, and only where `--changes-in` names it as `SOURCE:NAME`:
  CloudWatch's alarm name, Azure's `RG/NAME` (in any letter case), Google
  Cloud's policy's display name, OCI's display name, or a prefix ending in
  `*`. One tagged as another tool's (CloudFormation's own tag, Config
  Connector's or Terraform's label, or one `--changes-managed` names, an
  OCI defined tag as `NAMESPACE.KEY=VALUE`) is for a person; name none
  that CloudFormation, Terraform, Bicep, Pulumi or Config Connector keeps.
  A `for` and a threshold where the alarm is PromQL (CloudWatch's PromQL
  alarms, Azure's PromQL metric alerts, Google's PromQL conditions),
  backtested; what it says on every cloud, a runbook its own form (in a
  cloud that keeps one description, the first link in it, or a line of its
  own); turning it off on every cloud. What is written is the least each
  API takes: CloudWatch's whole alarm as read with the change
  (`PutMetricAlarm`), its actions alone off and on
  (`DisableAlarmActions`, `EnableAlarmActions`); Azure's properties
  changed (`PATCH`; an activity log alert's description, a `PUT` of the
  whole rule), with `If-Match` for a log search alert; Google's fields in
  `updateMask`; OCI's fields, with `if-match`. CloudWatch's alarms whose
  actions scale or act on an instance aren't changed at all, one that
  warms up isn't rewritten, a composite alarm is turned off and on alone,
  and one with a field this Lapilli's model doesn't have isn't rewritten;
  a Google policy of several conditions takes a condition's `for` and
  threshold alone. The alarm is read again just before, as a ruler's unit
  is, and CloudWatch's and Google's once more just before the write; it is
  written with its cloud's write identity (`--changes-aws-role`,
  `--changes-azure-client-id`, `--changes-google-service-account`,
  `--changes-oci-config`) and read back, a round later again where the
  cloud may be read a moment behind.
- **Anything else** (rules read with `--loaded-rules`, a cloud's alarms read
  from a file, a Grafana rule's threshold) gets no edit: the proposal's page
  has the diff and a pull request's description, for a person to make it
  where the rule is written. A rule rendered from a chart is the next
  section's.

### Rules rendered from a template

A rule rendered from a Helm chart is no file of the repository: the file
Lapilli read is what the chart renders. Give the
[changes recipe](../recipes/changes/README.md) the command that renders it,
and it writes a new `for` or a threshold where the template reads it, in a
values file (or, when you allow it, a `for` written
[in the template itself](#a-for-written-in-the-template)):

```sh
RENDER='helm template rules charts/alerts -f values/team-a.yaml'
RENDER_PREPARE='helm dependency build charts/alerts'   # only if needed
RENDER_VALUES='values/team-a.yaml'
RULES_PATHS='values'
```

A rule the chart holds as data in its values, and writes out with `toYaml`
(kube-prometheus-stack's `additionalPrometheusRulesMap` and
`additionalPrometheusRules`), is changed in the values too: the recipe finds
the one mapping of `RENDER_VALUES` of that name and group that reads as the
rule renders, and writes its `for` or number there. A value the template
reads with `dig` (`customRules` there) is written under the key `dig` reads,
such as `customRules.KubePodCrashLooping.for`, which most often needs
`RENDER_VALUES_ADD=true`; this needs the chart's templates in the
repository, where the data of the first needs none.

It applies where `lapilli serve` read the rule as a document (`--rules` on
rendered output, or a mounted rule file), for a `for` or a threshold of a
Prometheus rule, and for a `for` of a Grafana rule. The recipe:

1. renders `BASE` and finds the rule, as Lapilli read it;
2. reads the template Helm names (`# Source:`): under `- alert: NAME`, the
   `for`, or the number in `expr`, must be one `{{ .Values.a.b }}`, with
   `default`, `quote` or `squote` at most, or one `dig`; with no such line,
   looks for the rule as data in the values;
3. writes the value in the last file of `RENDER_VALUES` that sets the key,
   changing nothing else in it (`lapilli edit-values`);
4. renders again, and goes on only if that one field of that rule changed,
   to what Lapilli wrote, and nothing else anywhere;
5. opens the pull request, which says the file and key and shows the rule as
   rendered before and after.

Otherwise the change fails and says why on its page, with the template and
line: a value written in the template, built by a function or read from a
subchart; a rule held as data in two places or in none; a value another rule
reads too; a key no file of `RENDER_VALUES`
sets (`RENDER_VALUES_ADD=true` adds it to the last). One chart for several
environments: `RENDER_1` with `RENDER_VALUES_1`, `RENDER_2` with
`RENDER_VALUES_2` and on. A value that would change the rule in another
environment than the proposal's is refused unless `RENDER_SHARED=true`, and
the pull request then lists them. The recipe needs `lapilli` and `helm` in
its image. An undo of such a change is written the same way: the value as it
was, at its key. A rule turned off, deleted or added, and what an alert says,
are still for a person.

#### A for written in the template

A Grafana rule in a chart, or a rule made in a `range`, often has its `for`
as text in the template (`for: 5m`). There is no values key to write. Name
the templates that may be edited:

```sh
RENDER_TEMPLATES='charts/alerts/templates/grafana.yaml'
RULES_PATHS='values charts/alerts/templates'
```

This is off by default, and only for a `for` of a Helm chart. Each template
must be a `*.yml` or `*.yaml` file under `RULES_PATHS`, tracked, no link, not
executable and not something a CI system runs. The values way is tried
first. When it refuses, the recipe gives every line of the template that is
`for:` and the rule's duration a duration of its own, renders, and sees which
one the rule reads. It then changes only that line, renders again and checks.

A line in a `range` sets several rules. That is refused, naming them, unless
`RENDER_TEMPLATES_SHARED=true`. With it, the other rules may change only in
their `for`, from the same duration to the same new one, and the pull request
lists them all. A `for` set by a variable, a helper or a value isn't written
this way. Neither is a threshold.

**Kustomize** says nothing of where a line it builds came from, so give the
files a change may be written to instead of values files:

```sh
RENDER='kubectl kustomize overlays/prod'
RENDER_PATCHES='base/rules.yaml overlays/prod/alerts-patch.yaml'
RULES_PATHS='base overlays'
```

The recipe tries each place in them that writes the rule's `for` or number (a
resource, a strategic merge patch, a JSON 6902 patch's `value`, one written
inside `kustomization.yaml`), builds with it, and writes the one that changes
that field alone. It fails when none does (the field is set in a file not
named, or nowhere: nothing is added), when two do, and when another
environment would change without `RENDER_SHARED=true`; give each one that
reads a named file as `RENDER_1`, `RENDER_2` and on, since only those are
built. A rule file packed by `configMapGenerator` is a file of the
repository: its name hash changes with it, so it isn't written this way.

**What `RENDER` may be.** `RENDER` and `RENDER_PREPARE` render what the
repository holds, and run as the job does: they can read every file the job
can, its tokens and git's credentials among them, and what they print can end
up in a pull request. Their environment holds only `PATH`, a `HOME` of its
own, `TMPDIR`, the locale, proxy and CA settings, Helm's cache, data and
plugin directories and what `RENDER_ENV` names
([the recipe's settings](../recipes/changes/README.md)): no token or
credential of the job's, though that keeps no file from them. So give them only commands that a
repository's content can't make run a program or read outside it, such as
`helm template`, `helm dependency build` and `kubectl kustomize`; never add
`--enable-alpha-plugins`, `--enable-exec`, `--enable-helm`, `--enable-dns`
or `--load-restrictor LoadRestrictionsNone`. A repository that holds a
symbolic link, which Helm and Kustomize follow, isn't rendered at all. The
renders also fetch what the repository names (a remote base, a chart's
dependency), so give the job a NetworkPolicy, or its CI's equivalent, that
lets it reach only the hosts it needs.

## Retiring a rule

Retiring a Grafana rule, an Azure one or a cloud's PromQL alarm turns it
off first; four weeks later Lapilli proposes deleting it, approved again,
and only if it is still off and nothing it would have caught was missed
meanwhile. It is never deleted outright. A cloud's alarm Lapilli can't
replay is retired as far as off, never deleted from here: its page says to
delete it in the console once it has been off a while. A rule file has no
off, nor so a Mimir, Cortex or Amazon ruler: there, retiring is the
deletion. Turning a rule off, or deleting it, waits while it fires, on
every path: while the ledger has an alert of it still on (a cloud's
alarm's, by its ID, whatever its history is named), or the cloud says it
fires: CloudWatch's `ALARM`, an Azure alert of it whose monitor condition
is `Fired`, an open Google alert of the policy, OCI's `FIRING`. Every applied change can be
undone from its page by an approver, the same way it was made; in a ruler
or a cloud, undo puts back the rule as it was kept, the rest as it is now. In
a file, the undo of a `for` or a threshold puts back that one value, though
other lines changed since; any other is refused once the file changed, and is
reverted in the repository.

An approved change is written only after its rule is read again. When Grafana,
the ruler or the cloud can't be reached then, throttles or answers with an
error of its own (5xx), nothing is sent: the change waits, approved and not
counted against the limits, is tried again each round, and its page says so.
When it turns Lapilli away (401, 403), the change fails, saying why.

### Checking a change against later incidents

For four weeks after a `for`, a threshold or turning a rule off takes effect,
Lapilli checks it against each incident that starts in those weeks: one rule,
as it was and as it is, over the incident's hours. When the rule as it was
would have caught one that the changed rule missed, the change's page says so,
beside its undo, and the incident's page links the change. When other rules
caught it, the page names them: the change needn't be undone for it. The
check itself writes no rule and proposes nothing.

A change approved with the box that takes it back is undone by Lapilli when
such an incident is found, as the ledger has its incidents then. The undo is
a proposal of its own, made by Lapilli and approved by those who approved the
change, with the time each did. It is carried out as any approved change is:
by pull request or through the API, held by the pause, a freeze and the
limits, and refused if the rule or its team changed since. It is made once
for a change: refused or dropped, it isn't made again. While another proposal
for the rule is unfinished, it waits for it. Nothing is made for an incident
another rule caught, one that isn't counted or isn't confirmed, once the four
weeks and the week after are over, once the rule changed, or for a change
made by hand before it had the approvals it needed. Until the undo is made,
an approver can withdraw the box from the change's page ("Don't take it
back"). With no incident written down, it is never taken back, and the page
says so when none began in the last twelve weeks.

An incident written down up to a week after the four is still checked, and one
edited is checked again. An impact window isn't checked until someone says it
was real. A check whose replay fails is tried again, and the page says why it
failed. A rule changed since, one whose earlier version the ledger no longer
has, and one replayed by searching aren't checked, and the page says which.
It needs `--changes`. See [design/rollback.md](design/rollback.md).

## Limits and pausing

At most five deletions a day and twenty changes an hour are carried out
(`--changes-limits`), each counted once, when it is handed out or sent; a
change past them waits. An admin can pause changes
in the settings, and so can whoever runs the pod, by making the file in
`--changes-pause-file` (the chart: a ConfigMap): nothing is carried out or
handed out while they are paused, and every page says so. A pull request
merged changed in review, its rule read as neither it was nor as
proposed, is `amended`, not applied. An admin closes, saying why, one
whose pull request is open or merged but never read back, and one sent to
Grafana or a ruler that can't be read back, once they say it didn't reach
it.
Every step is kept in the ledger's changes, and told as `proposal.made`,
`proposal.approved`, `proposal.backtested`, `change.opened`,
`change.applied`, `change.amended`, `change.refused`, `change.failed` and
`change.undone` to the webhook and Slack.

## What it is tested against

The git path, Grafana's and Mimir's run against real servers in
`test/e2e/changes.sh` (Gitea 28.3, Prometheus 3.5, Grafana 13.3, Mimir
3.2.4), the git path on Gerrit in `test/e2e/gerrit.sh` (Gerrit 3.14; Data
Center's recipe against a stand-in only), Loki's ruler's in `test/e2e/loki.sh` (Loki 3.7.9), and against
stand-ins in the unit tests; Cortex's against a
stand-in at its paths, Amazon's and Azure's rulers, and the four clouds'
alarms, against stand-ins answering as their API documents show. None yet
against an account of any cloud.
