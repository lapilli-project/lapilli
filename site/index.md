---
layout: default
home: true
title: Which of your alerts are worth their page?
description: "Lapilli judges every firing against what actually went wrong: a white stone when it caught an incident, a black one when nothing was wrong. Once with lapilli verdict, or every hour with lapilli serve."
---

<section class="sec hero" markdown="1">

<p class="tags"><span class="tag">Apache-2.0 · open source</span>{% if site.version %}
<a href="{{ site.repo }}/releases/tag/{{ site.version }}">Lapilli {{ site.version }} is out: what's new</a>{% endif %}</p>

# Which of your alerts are worth their page?

<div class="strip" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

<p class="lede">Lapilli judges every firing against what went wrong: a white stone if it caught an incident, a black one if not.</p>

<div class="cta">
  <a class="primary" href="{{ '/docs/getting-started/' | relative_url }}">Get started <span aria-hidden="true">→</span></a>
  <a href="{{ '/docs/' | relative_url }}">Read the docs</a>
  <a href="#help-build-it">Help build it</a>
</div>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```

<p class="hint"><code>lapilli demo</code> judges a made-up week of alerts. Or <a href="#install">a binary, the image or the chart</a>.</p>

<div class="shot">
<div class="chrome" aria-hidden="true"><i></i><i></i><i></i></div>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-dashboard-dark.png' | relative_url }}">
  <img alt="The lapilli serve overview, with its pages in a sidebar: the week as its title; one band of five states: an incident missed, largest and in red, with its name, precision, noisy rules and people woken for nothing in amber, the backtest in green; and what to fix first, a row a rule with the week's firings drawn from Monday to Sunday over the incidents and the hours asleep: a rule whose longer for takes its firings from 41 to 9 in the backtest and still catches the 2 incidents it caught, with a button to propose it" src="{{ '/serve-dashboard.png' | relative_url }}" width="1240" height="980">
</picture>
</div>

</section>

<section class="sec proof" id="proof" markdown="1">

<ul class="facts">
  <li>{% include icons/chart-line.svg %}<b>Reads</b> Prometheus-compatible APIs, Grafana, Loki, cloud alarms</li>
  <li>{% include icons/terminal.svg %}<b>Runs</b> <code>lapilli verdict</code> once, <code>lapilli serve</code> hourly</li>
  <li>{% include icons/hard-drive.svg %}<b>Keeps</b> one SQLite file, or shared Postgres</li>
  <li>{% include icons/user-check.svg %}<b>Changes</b> only what a person approves</li>
</ul>

<div class="nums"><p class="label">Checked against one production Grafana</p>
<div class="pair"><p class="num"><b>71</b> <span>alert rules, all replayed</span></p>
<p class="num"><b>177</b> <span>firings of its noisiest rule, replayed: the same count its team made by hand</span></p></div></div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/circle-question-mark.svg %}Three questions</p>

## The alert fired. Then what? {#the-alert-fired-then-what}

An alert says a line was crossed, not whether paging someone was right.

<div class="grid q">
  <div><i class="stone b" aria-hidden="true"></i><h3>Was anything wrong?</h3><p>Lapilli counts each rule's firings: caught an incident, or nothing.</p></div>
  <div><i class="stone w" aria-hidden="true"></i><h3>Did anything catch it?</h3><p>Lapilli shows incidents no rule caught, and rules that nearly did.</p></div>
  <div><i class="stone h" aria-hidden="true"></i><h3>What will this change do?</h3><p>Lapilli replays a longer <code>for</code> or new threshold over past weeks, before merging.</p></div>
</div>

</section>

<section class="sec hinge" markdown="1">

<p class="kicker">{% include icons/terminal.svg %}The report</p>

## Once: `lapilli verdict` {#once-lapilli-verdict}

Replay a week, a month or a change, and get this report.

<figure class="report">
<div class="titlebar">lapilli verdict</div>
<pre><code><span class="ln" style="--i:0">$ lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
</span><span class="ln" style="--i:1">    --incidents incidents.yaml --impact 'sum(rate(http_5xx[5m])) / sum(rate(http_total[5m])) &gt; 0.01'
</span><span class="ln" style="--i:2">Lapilli  2026-10-26 00:00 → 2026-11-02 00:00 Asia/Seoul (+09:00)
</span><span class="ln" style="--i:3">148 firings, 3 incidents written down, 1 more found by --impact
</span><span class="ln" style="--i:4">
</span><span class="ln" style="--i:5">RULE                SEVERITY  FIRED  <span class="st w">○</span> CAUGHT  <span class="st b">●</span> NOTHING  PRECISION  REFIRED
</span><span class="ln" style="--i:6"><span class="hot">ExportJob5xx        critical  118    0         118        0%         41</span></span><span class="ln" style="--i:7">CheckoutLatencyP99  warning   14     2         12         14%        3
</span><span class="ln" style="--i:8">ReadReplicaLag      warning   9      1         8          11%        0
</span><span class="ln" style="--i:9">NodeNotReady        critical  4      0         4          0%         0
</span><span class="ln" style="--i:10">DBPrimaryCPU        critical  3      2         1          67%        0</span></code></pre>
<details class="whole"><summary>The whole report</summary>
<pre><code>Noisy rules that a longer "for" would quiet, still catching every incident they caught:
RULE                FOR       FIRED     INCIDENTS  CAUGHT LATER BY
ExportJob5xx        5m → 15m  118 → 31  0          –
CheckoutLatencyP99  5m → 10m  14 → 6    1          up to 4m

Out of hours, in Asia/Seoul (at work mon-fri 08:00-18:00, asleep 22:00-08:00):
of the firings that caught nothing, 57 came while people slept, and 37 more off hours.
RULE                SEVERITY  <span class="st b">●</span> ASLEEP  <span class="st b">●</span> OFF HOURS  <span class="st b">●</span> AT WORK
ExportJob5xx        critical  52        31           35
NodeNotReady        critical  3         0            1
ReadReplicaLag      warning   2         1            5
CheckoutLatencyP99  warning   0         4            8
DBPrimaryCPU        critical  0         1            0

What each rule adds: the incidents it caught, those it caught before any other rule, those no other rule caught:
RULE                INCIDENTS  FIRST  ALONE
CheckoutLatencyP99  1          0      0
DBPrimaryCPU        1          1      1
ReadReplicaLag      1          1      1
A noisy rule's catch doesn't count beside one by a rule that isn't noisy.

38 rules never fired: CertificateExpiring, DiskWillFillIn4h, EtcdNoLeader, KafkaUnderReplicated, NodeClockSkew, PodCrashLooping, PVCAlmostFull, RedisDown, TargetDown, WatchdogMissing and 28 more, all in --json.

INCIDENT                         START             LASTED  CAUGHT BY
INC-41 Checkout errors           2026-10-28 12:01  38m     DBPrimaryCPU +2m, CheckoutLatencyP99 +6m (noisy)
INC-42 Search timeouts           2026-10-30 09:15  1h12m   ReadReplicaLag -3m
INC-43 Batch stuck               2026-10-31 02:40  –       ✗ nothing fired
impact-1 user impact (--impact)  2026-11-01 21:27  24m     ✗ nothing fired

✗ 2 of 4 incidents had no alert.
! --impact-for 5m counts impact that lasted 5m as an incident, but 9 of the 43 rules judged fire only once
  their condition held longer: their "for" and one evaluation, with no "for" an evaluation (6m for 6
  of them). Impact shorter than that they can't be sure to catch. --impact-for 6m counts only what they can.

Rules that nearly caught them: their condition held, but not for their "for", or fired too late; or their value came within a fifth of their threshold.
INCIDENT  RULE             HELD          CHANGE         WOULD FIRE  FIRED  <span class="st b">●</span> NOTHING
INC-43    BatchQueueDepth  20m from -5m  for 30m → 19m  +14m        0 → 3  0 → 2
impact-1  CheckoutLatency  reached 0.86  &gt; 0.9 → 0.85   +6m         0 → 2  0 → 1</code></pre>
</details>
<figcaption>One week of a small shop's alerts. <code>lapilli demo</code> makes a report like this on your own machine.</figcaption>
</figure>

<div class="trio">
  <div>{% include icons/git-compare.svg %}<h3><code>--compare</code> and <code>--expect</code></h3><p>Proposed rules beside current ones, held to expectations.</p><p class="go"><a href="{{ '/docs/compare/' | relative_url }}">Compare</a></p></div>
  <div>{% include icons/rewind.svg %}<h3><code>--check-replay</code></h3><p>Set the replay beside what really fired.</p><p class="go"><a href="{{ '/docs/check-replay/' | relative_url }}">Check the replay</a></p></div>
  <div>{% include icons/eye-off.svg %}<h3><code>--check-content</code> and <code>--redact</code></h3><p>Check what alerts say; alias names for outside reports.</p><p class="go"><a href="{{ '/docs/check-content/' | relative_url }}">Check content</a> · <a href="{{ '/docs/redact/' | relative_url }}">Redact</a></p></div>
</div>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/database.svg %}The ledger</p>

## Every hour: `lapilli serve` {#every-hour-lapilli-serve}

A ledger of every firing, incident and rule version, replayed hourly.

<div class="tour">
<ol class="steps">
<li class="step"><h3>Find the costliest rules</h3><p>Noisy rules and the <code>for</code> that would quiet them.</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">Rules list</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="The rules list of lapilli serve, filtered to the noisy rules over four weeks: each rule with its badges, its last two weeks by day, its firings, its precision and what to do next" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure></li>
<li class="step"><h3>Read a rule, week by week</h3><p>Numbers beside earlier weeks, 84 days as cells.</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">A rule's page</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="A noisy rule's page in lapilli serve: its badges, what to do first with its week drawn from Monday to Sunday and a button to propose it, its numbers, and the incidents it caught" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure></li>
<li class="step"><h3>Approve a change with its backtest</h3><p>A person approves it, shown with its backtest.</p><p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">Changing rules</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="A proposal in lapilli serve: the change, a for of 5m made 15m, and its backtest now and as proposed, with firings down from 343 to 226" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure></li>
</ol>
<div class="stage">
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="The rules list of lapilli serve, filtered to the noisy rules over four weeks: each rule with its badges, its last two weeks by day, its firings, its precision and what to do next" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="A noisy rule's page in lapilli serve: its badges, what to do first with its week drawn from Monday to Sunday and a button to propose it, its numbers, and the incidents it caught" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="A proposal in lapilli serve: the change, a for of 5m made 15m, and its backtest now and as proposed, with firings down from 343 to 226" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure>
</div>
</div>

<div class="groups">
  <div class="group see"><h3>See</h3>
  <ul>
    <li>{% include icons/layout-dashboard.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">The board</a></strong> <span>What the week says to fix</span></p></li>
    <li>{% include icons/file-clock.svg %}<p><strong><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">Every change replayed</a></strong> <span>Each version, over the week before</span></p></li>
    <li>{% include icons/calendar-range.svg %}<p><strong><a href="{{ '/docs/serve/#marked-windows' | relative_url }}">Marked windows</a></strong> <span>Sales and launches</span></p></li>
    <li>{% include icons/target.svg %}<p><strong><a href="{{ '/docs/serve-teams/#whether-lapilli-earns-its-keep' | relative_url }}">Outcomes</a></strong> <span>Predicted, then measured</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">The web UI</a></p></div>
  <div class="group record"><h3>Record</h3>
  <ul>
    <li>{% include icons/file-pen-line.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">Incidents written down</a></strong> <span>Add one, rejudge all</span></p></li>
    <li>{% include icons/inbox.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">Incidents from tools</a></strong> <span>PagerDuty, Jira, GitHub</span></p></li>
    <li>{% include icons/cloud.svg %}<p><strong><a href="{{ '/docs/cloud-alarms/' | relative_url }}">Cloud alarms, kept</a></strong> <span>Kept longer</span></p></li>
    <li>{% include icons/bell-ring.svg %}<p><strong><a href="{{ '/docs/notifications/' | relative_url }}">Pages, not only firings</a></strong> <span>Repeats included</span></p></li>
    <li>{% include icons/activity.svg %}<p><strong><a href="{{ '/docs/impact/' | relative_url }}">User-impact signals</a></strong> <span>Windows count as incidents</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">Incidents</a></p></div>
  <div class="group act"><h3>Act</h3>
  <ul>
    <li>{% include icons/moon.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">Quiet windows</a></strong> <span>Deploys, batches excused</span></p></li>
    <li>{% include icons/flag.svg %}<p><strong><a href="{{ '/docs/serve/#measures-and-goals' | relative_url }}">Goals</a></strong> <span>Limits for each team</span></p></li>
    <li>{% include icons/users.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">Teams, tasks, comments</a></strong> <span>Due dates, tracker links</span></p></li>
    <li>{% include icons/send.svg %}<p><strong><a href="{{ '/docs/serve-teams/#notices-to-a-webhook-and-slack' | relative_url }}">Notices and digests</a></strong> <span>Webhook, Slack, weekly</span></p></li>
    <li>{% include icons/git-pull-request.svg %}<p><strong><a href="{{ '/docs/changing-rules/' | relative_url }}">Changes, approved</a></strong> <span>Backtested, as pull requests</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">Changing rules</a></p></div>
  <div class="group run"><h3>Run</h3>
  <ul>
    <li>{% include icons/file-code.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">Declared in Git</a></strong> <span>One file, no restart</span></p></li>
    <li>{% include icons/key-round.svg %}<p><strong><a href="{{ '/docs/serve-running/#who-may-change-what' | relative_url }}">Roles</a></strong> <span>Viewer, editor, admin</span></p></li>
    <li>{% include icons/bot.svg %}<p><strong><a href="{{ '/docs/mcp/' | relative_url }}">Agents over MCP</a></strong> <span>Propose, never approve</span></p></li>
    <li>{% include icons/languages.svg %}<p><strong><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">Four languages</a></strong> <span>English, Spanish, Japanese, Korean</span></p></li>
    <li>{% include icons/siren.svg %}<p><strong><a href="{{ '/docs/metrics/#alerts-on-lapilli-itself' | relative_url }}">Alerts on Lapilli itself</a></strong> <span>Shipped in the chart</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve-running/#signing-people-in' | relative_url }}">Signing in</a></p></div>
</div>

<ul class="pills">
  <li><a href="{{ '/docs/serve-running/#what-the-ledger-keeps' | relative_url }}">{% include icons/database.svg %}One SQLite file or shared Postgres</a></li>
  <li><a href="{{ '/docs/metrics/' | relative_url }}">{% include icons/chart-line.svg %}/metrics, Grafana dashboard</a></li>
  <li><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">{% include icons/shield-check.svg %}No scripts in the UI</a></li>
</ul>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/scale.svg %}Four definitions</p>

## How it judges {#how-it-judges}

<figure class="judge">
{% include judge.svg %}
<ul class="legend">
  <li><i class="sw" aria-hidden="true"></i>Shaded band: an incident</li>
  <li><i class="stone w" aria-hidden="true"></i>White: caught it</li>
  <li><i class="stone b" aria-hidden="true"></i>Black: nothing wrong</li>
  <li><i class="stone r" aria-hidden="true"></i>Ring: already firing</li>
</ul>
<figcaption>A firing catches an incident if it starts shortly before or during it.</figcaption>
</figure>

<ul class="lines two">
  <li>{% include icons/bell-ring.svg %}<p><b>Firings</b> come from replaying your rules against history, or copied-in records.</p></li>
  <li>{% include icons/siren.svg %}<p><b>Incidents</b> come from a file, UI, API, incident tool or impact signals.</p></li>
  <li>{% include icons/target.svg %}<p><b>Caught:</b> starts shortly before or during the incident, with matching labels.</p></li>
  <li>{% include icons/circle-question-mark.svg %}<p><b>No record, no verdict.</b> A firing that caught nothing, with no record nearby, is counted only.</p></li>
</ul>

<p class="go more"><a href="{{ '/docs/how-it-judges/' | relative_url }}">How it judges, in full</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/cloud.svg %}Works with</p>

## Works where your alerts are {#works-where-your-alerts-are}

Any Prometheus-compatible API, Loki for logs, and a cloud's own alarms.

<div class="rows">
<ul class="chips"><li>Prometheus</li><li>Thanos</li><li>Mimir</li><li>VictoriaMetrics</li><li>Loki</li><li>Grafana</li></ul>
<ul class="chips"><li>CloudWatch</li><li>Azure Monitor</li><li>Cloud Monitoring</li><li>OCI Monitoring</li><li>Datadog</li><li>New Relic</li></ul>
</div>

<p class="go more"><a href="{{ '/docs/verdict/#any-prometheus-compatible-api' | relative_url }}">Prometheus-compatible APIs</a> · <a href="{{ '/docs/loki/' | relative_url }}">Rules on logs</a> · <a href="{{ '/docs/cloud-alarms/' | relative_url }}">Cloud alarms</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/git-merge.svg %}Your setup</p>

## Start from what you have {#start-from-what-you-have}

Nothing moves first: scripts in <a href="{{ site.repo }}/tree/main/recipes">recipes</a>, or flags.

<div class="grid tiles">
  <div>{% include icons/git-pull-request.svg %}<h3>Rules in a repository</h3><p>Rule-changing pull requests get a backtest comment.</p><p class="go"><a href="{{ '/docs/pr-backtests/' | relative_url }}">Backtests</a> · <a href="{{ site.repo }}/tree/main/recipes/backtest"><code>recipes/backtest</code></a></p></div>
  <div>{% include icons/siren.svg %}<h3>Incidents in a tool</h3><p>Copied in from PagerDuty, Jira, GitHub and more.</p><p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">Incidents</a> · <a href="{{ site.repo }}/tree/main/recipes/incidents"><code>recipes/incidents</code></a></p></div>
  <div>{% include icons/cloud.svg %}<h3>A cloud's alarm history</h3><p>CloudWatch, Azure Monitor, Cloud Monitoring, OCI, Datadog, New Relic.</p><p class="go"><a href="{{ '/docs/cloud-alarms/' | relative_url }}">Cloud alarms</a> · <a href="{{ site.repo }}/tree/main/recipes/firings"><code>recipes/firings</code></a></p></div>
  <div>{% include icons/file-clock.svg %}<h3>The rules as they were</h3><p>From git, Argo CD or Flux.</p><p class="go"><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">Rule versions</a> · <a href="{{ site.repo }}/tree/main/recipes/versions"><code>recipes/versions</code></a></p></div>
  <div>{% include icons/git-merge.svg %}<h3>Changes as pull requests</h3><p>Approved changes open where the rule lives.</p><p class="go"><a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">Changing rules</a> · <a href="{{ site.repo }}/tree/main/recipes/changes"><code>recipes/changes</code></a></p></div>
  <div>{% include icons/list-checks.svg %}<h3>Tasks in your tracker</h3><p>Jira, Linear, GitHub, GitLab and more.</p><p class="go"><a href="{{ '/docs/serve-connecting/#tasks-kept-in-step-with-a-tracker' | relative_url }}">Trackers</a> · <a href="{{ site.repo }}/tree/main/recipes/trackers"><code>recipes/trackers</code></a></p></div>
</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/shield-check.svg %}Trust</p>

## Built to be trusted {#built-to-be-trusted}

<ul class="lines two">
  <li>{% include icons/user-check.svg %}<p><b>Approval first.</b> Changes only what a person approves; reads by default. <a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">Changing rules</a></p></li>
  <li>{% include icons/lock-keyhole.svg %}<p><b>Secrets stay put.</b> Read from files, never shown. <a href="{{ '/docs/faq/#does-it-send-data-anywhere' | relative_url }}">The FAQ</a></p></li>
  <li>{% include icons/badge-check.svg %}<p><b>Checked releases.</b> govulncheck, immutable, verifiable provenance. <a href="https://github.com/lapilli-project/lapilli/blob/main/SECURITY.md#checking-a-release">Checking a release</a></p></li>
  <li>{% include icons/eye.svg %}<p><b>Out in the open.</b> Private security advisories, CodeQL, OpenSSF Scorecard.</p></li>
  <li>{% include icons/circle-person-arms-spread.svg %}<p><b>For everyone on call.</b> WCAG 2.2 AA is a target, checked in CI. <a href="https://github.com/lapilli-project/lapilli/blob/main/ACCESSIBILITY.md">Accessibility</a></p></li>
</ul>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/users.svg %}Join in</p>

## Help build it {#help-build-it}

Lapilli has one maintainer and wants more, from more than one organisation. Some areas need an AWS or Azure account, Loki in real use, or an incident tool.

<ul class="cards">
  <li>{% include icons/map.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/ROADMAP.md">Roadmap</a><span>what it doesn't do yet</span></li>
  <li>{% include icons/sprout.svg %}<a href="https://github.com/lapilli-project/lapilli/labels/good%20first%20issue">Good first issues</a><span>small changes; <a class="second" href="https://github.com/lapilli-project/lapilli/labels/help%20wanted">help wanted</a></span></li>
  <li>{% include icons/users.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/MAINTAINERS.md">Maintainers</a><span>contributing to maintaining</span></li>
  <li>{% include icons/scale.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/GOVERNANCE.md">Governance</a><span>principles and decisions</span></li>
  <li>{% include icons/code.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/CONTRIBUTING.md">Contributing</a><span>build, test, send a change</span></li>
  <li>{% include icons/messages-square.svg %}<a href="https://github.com/lapilli-project/lapilli/discussions">Discussions</a><span>questions, ideas, your alerts</span></li>
</ul>

<p class="callout">The most useful report there is: a rule that replays differently from how it really fired.</p>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/download.svg %}Try it</p>

## Install {#install}

<div class="ways">
<div markdown="1">
<h3>{% include icons/terminal.svg %}Go</h3>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```
</div>
<div markdown="1">
<h3>{% include icons/download.svg %}A binary</h3>

Linux and macOS, from the [releases]({{ site.repo }}/releases{% if site.version %}/tag/{{ site.version }}{% endif %}):

```sh
os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
{% if site.version %}curl -fsSL {{ site.repo }}/releases/download/{{ site.version }}/lapilli-{{ site.version }}-$os-$arch.tar.gz | tar -xz
./lapilli-{{ site.version }}-$os-$arch/lapilli demo{% else %}gh release download -R lapilli-project/lapilli -p "lapilli-*-$os-$arch.tar.gz"{% endif %}
```
</div>
<div markdown="1">
<h3>{% include icons/container.svg %}The image</h3>

```sh
docker run --rm ghcr.io/lapilli-project/lapilli{% if site.version %}:{{ site.version }}{% endif %} demo
```
</div>
<div markdown="1">
<h3>{% include icons/ship-wheel.svg %}The Helm chart</h3>

Weekly CronJob, or `mode=serve` hourly:

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
```
</div>
</div>

Releases are checked before publishing ([Checking a release]({{ site.repo }}/blob/main/SECURITY.md#checking-a-release)). [Getting started]({{ '/docs/getting-started/' | relative_url }}) leads to a first report.

</section>

<section class="sec close" markdown="1">

<p class="kicker">Why stones</p>

## The name {#the-name}

<div class="amph">{% include icons/amphora.svg %}</div>

<div class="ovid" markdown="1">

> *mos erat antiquus niveis atrisque lapillis,*<br>
> *his damnare reos, illis absolvere culpa*
>
> It was the old custom to judge with white and black pebbles: the black to
> condemn the accused, the white to acquit them.
>
> — Ovid, *Metamorphoses* XV.41–42

*Lapilli* are small stones. Each firing is a vote; once a week the urn is
emptied and the stones are counted.

</div>

<div class="strip again" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

</section>
