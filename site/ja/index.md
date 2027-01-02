---
layout: default
home: true
lang: ja
permalink: /ja/
title: そのアラート、人を呼ぶ価値はありますか？
description: "Lapilli は、すべての発火を実際に起きた問題と照らし合わせて判定します。インシデントを検知していれば白い石、何も問題がなければ黒い石です。lapilli verdict で一度だけ、または lapilli serve で毎時実行できます。"
---

<section class="sec hero" markdown="1">

<p class="tags"><span class="tag">Apache-2.0 · オープンソース</span>{% if site.version %}
<a href="{{ site.repo }}/releases/tag/{{ site.version }}">Lapilli {{ site.version }} をリリースしました：新しくなった点</a>{% endif %}</p>

# そのアラート、人を呼ぶ価値はありますか？

<div class="strip" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

<p class="lede">Lapilli は、すべての発火を実際に起きた問題と照らして判定します。インシデントを検知したら白い石、何も問題がなければ黒い石です。</p>

<div class="cta">
  <a class="primary" href="{{ '/ja/docs/getting-started/' | relative_url }}">はじめる <span aria-hidden="true">→</span></a>
  <a href="{{ '/ja/docs/' | relative_url }}">ドキュメントを読む</a>
  <a href="#help-build-it">開発に参加する</a>
</div>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```

<p class="hint"><code>lapilli demo</code> は、架空のアラート 1 週間分を判定します。<a href="#install">バイナリ、イメージ、チャート</a>からも。</p>

<div class="shot">
<div class="chrome" aria-hidden="true"><i></i><i></i><i></i></div>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-dashboard-dark.png' | relative_url }}">
  <img alt="lapilli serve の概要画面。サイドバーにページが並び、上にどの週かを示す見出しがあります。その下の一つの帯に五つの状態が並びます。見逃したインシデント 1 件は名前とともに赤で最も大きく、適合率とノイズルールと就寝中の無駄な通知は黄、バックテストは緑です。続いて「まず直すもの」にルールが 1 行ずつあり、月曜から日曜までの発火がインシデントと就寝時間の上に描かれます。for を延ばすとバックテストで発火が 41 件から 9 件に減り、検知していた 2 件のインシデントは引き続き検知します。そのまま提案するボタンがあります" src="{{ '/serve-dashboard.png' | relative_url }}" width="1240" height="980">
</picture>
</div>

</section>

<section class="sec proof" id="proof" markdown="1">

<ul class="facts">
  <li>{% include icons/chart-line.svg %}<b>読み取り</b> Prometheus 互換 API、Grafana、Loki、クラウドのアラーム</li>
  <li>{% include icons/terminal.svg %}<b>実行</b> <code>lapilli verdict</code> は一度、<code>lapilli serve</code> は毎時</li>
  <li>{% include icons/hard-drive.svg %}<b>保存</b> SQLite ファイル 1 つ、または共有の Postgres</li>
  <li>{% include icons/user-check.svg %}<b>変更</b> 人が承認したものだけ</li>
</ul>

<div class="nums"><p class="label">本番環境の Grafana 1 つで確かめました</p>
<div class="pair"><p class="num"><b>71</b> <span>個のアラートルールをすべてバックテスト</span></p>
<p class="num"><b>177</b> <span>最もノイズの多いルールの発火数。チームが手で数えた数と一致</span></p></div></div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/circle-question-mark.svg %}三つの問い</p>

## アラートが鳴りました。その次は？ {#the-alert-fired-then-what}

アラートが教えるのはしきい値を超えたことだけで、人を呼んだのが正しかったかは分かりません。

<div class="grid q">
  <div><i class="stone b" aria-hidden="true"></i><h3>本当に問題はあったのか？</h3><p>Lapilli はルールごとに、インシデントを検知した発火と、しなかった発火を数えます。</p></div>
  <div><i class="stone w" aria-hidden="true"></i><h3>そのインシデントを検知したアラートはあったのか？</h3><p>どのルールも検知しなかったインシデントと、あと少しで検知できたルールを示します。</p></div>
  <div><i class="stone h" aria-hidden="true"></i><h3>この変更で何が変わるのか？</h3><p><code>for</code> の延長や新しいしきい値を、マージ前に過去数週間でバックテストします。</p></div>
</div>

</section>

<section class="sec hinge" markdown="1">

<p class="kicker">{% include icons/terminal.svg %}レポート</p>

## 一度だけ：`lapilli verdict` {#once-lapilli-verdict}

1 週間、1 か月、変更 1 つをバックテストすると、このレポートが得られます。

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
<details class="whole"><summary>レポート全体</summary>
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
<figcaption>小さなショップのアラート 1 週間分です。<code>lapilli demo</code> を実行すると、手元のマシンでこのようなレポートが作られます。</figcaption>
</figure>

<div class="trio">
  <div>{% include icons/git-compare.svg %}<h3><code>--compare</code> と <code>--expect</code></h3><p>提案したルールを現在のルールと並べ、期待水準を守らせます。</p><p class="go"><a href="{{ '/docs/compare/' | relative_url }}">ルールの比較（英語）</a></p></div>
  <div>{% include icons/rewind.svg %}<h3><code>--check-replay</code></h3><p>バックテストを実際の発火と並べます。</p><p class="go"><a href="{{ '/docs/check-replay/' | relative_url }}">バックテストの確認（英語）</a></p></div>
  <div>{% include icons/eye-off.svg %}<h3><code>--check-content</code> と <code>--redact</code></h3><p>アラートの内容を確認し、外に見せるレポートの名前を別名にします。</p><p class="go"><a href="{{ '/docs/check-content/' | relative_url }}">内容の確認（英語）</a> · <a href="{{ '/docs/redact/' | relative_url }}">名前の秘匿（英語）</a></p></div>
</div>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/database.svg %}台帳</p>

## 毎時：`lapilli serve` {#every-hour-lapilli-serve}

すべての発火、インシデント、ルールのバージョンを台帳に持ち、毎時バックテストします。

<div class="tour">
<ol class="steps">
<li class="step"><h3>コストの高いルールを見つける</h3><p>ノイズルールと、静かにする <code>for</code> の提案。</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">ルール一覧（英語）</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="lapilli serve のルール一覧。直近 4 週間のノイズルールで絞り込んであり、ルールごとにバッジ、直近 2 週間の日ごとの発火、発火数、適合率、次にすることが表示されています" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure></li>
<li class="step"><h3>一つのルールを週ごとに読む</h3><p>前の週と並んだ数値と、84 日分のマス。</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">ルールのページ（英語）</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="lapilli serve のノイズルールのページ。バッジ、月曜から日曜までの発火と提案ボタンのある「まずやること」、主な数値、検知したインシデントがあります" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure></li>
<li class="step"><h3>バックテストとともに変更を承認</h3><p>人がバックテストを見て承認します。</p><p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">ルール変更（英語）</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="lapilli serve の変更提案。for を 5m から 15m にする変更と、現在と提案後を並べたバックテストがあり、発火は 343 件から 226 件に減ります" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure></li>
</ol>
<div class="stage">
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="lapilli serve のルール一覧。直近 4 週間のノイズルールで絞り込んであり、ルールごとにバッジ、直近 2 週間の日ごとの発火、発火数、適合率、次にすることが表示されています" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="lapilli serve のノイズルールのページ。バッジ、月曜から日曜までの発火と提案ボタンのある「まずやること」、主な数値、検知したインシデントがあります" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="lapilli serve の変更提案。for を 5m から 15m にする変更と、現在と提案後を並べたバックテストがあり、発火は 343 件から 226 件に減ります" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure>
</div>
</div>

<div class="groups">
  <div class="group see"><h3>見る</h3>
  <ul>
    <li>{% include icons/layout-dashboard.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">ボード</a></strong> <span>直近 7 日のパターンと対処</span></p></li>
    <li>{% include icons/file-clock.svg %}<p><strong><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">すべての変更をバックテスト</a></strong> <span>新バージョンを先週分で</span></p></li>
    <li>{% include icons/calendar-range.svg %}<p><strong><a href="{{ '/docs/serve/#marked-windows' | relative_url }}">イベント期間</a></strong> <span>セールや公開</span></p></li>
    <li>{% include icons/target.svg %}<p><strong><a href="{{ '/docs/serve-teams/#whether-lapilli-earns-its-keep' | relative_url }}">変更の効果</a></strong> <span>予測と実績</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">Web UI（英語）</a></p></div>
  <div class="group record"><h3>記録する</h3>
  <ul>
    <li>{% include icons/file-pen-line.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">インシデントの記録</a></strong> <span>追加すると再判定</span></p></li>
    <li>{% include icons/inbox.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">ツールのインシデント</a></strong> <span>PagerDuty、Jira、GitHub</span></p></li>
    <li>{% include icons/cloud.svg %}<p><strong><a href="{{ '/docs/cloud-alarms/' | relative_url }}">クラウドのアラームを保存</a></strong> <span>より長く</span></p></li>
    <li>{% include icons/bell-ring.svg %}<p><strong><a href="{{ '/docs/notifications/' | relative_url }}">通知も記録</a></strong> <span>再通知も</span></p></li>
    <li>{% include icons/activity.svg %}<p><strong><a href="{{ '/docs/impact/' | relative_url }}">ユーザー影響の指標</a></strong> <span>影響区間もインシデント</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">インシデント（英語）</a></p></div>
  <div class="group act"><h3>動かす</h3>
  <ul>
    <li>{% include icons/moon.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">メンテナンスウィンドウ</a></strong> <span>デプロイ・バッチは除外</span></p></li>
    <li>{% include icons/flag.svg %}<p><strong><a href="{{ '/docs/serve/#measures-and-goals' | relative_url }}">目標</a></strong> <span>チームごとの上限</span></p></li>
    <li>{% include icons/users.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">チーム・タスク・コメント</a></strong> <span>期限、トラッカーへのリンク</span></p></li>
    <li>{% include icons/send.svg %}<p><strong><a href="{{ '/docs/serve-teams/#notices-to-a-webhook-and-slack' | relative_url }}">通知とダイジェスト</a></strong> <span>Webhook、Slack、週次</span></p></li>
    <li>{% include icons/git-pull-request.svg %}<p><strong><a href="{{ '/docs/changing-rules/' | relative_url }}">承認された変更</a></strong> <span>バックテスト付きで PR に</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">ルール変更（英語）</a></p></div>
  <div class="group run"><h3>運用する</h3>
  <ul>
    <li>{% include icons/file-code.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">Git で宣言</a></strong> <span>1 ファイル、再起動なし</span></p></li>
    <li>{% include icons/key-round.svg %}<p><strong><a href="{{ '/docs/serve-running/#who-may-change-what' | relative_url }}">権限</a></strong> <span>閲覧者、編集者、管理者</span></p></li>
    <li>{% include icons/bot.svg %}<p><strong><a href="{{ '/docs/mcp/' | relative_url }}">MCP 経由のエージェント</a></strong> <span>提案まで。承認はしない</span></p></li>
    <li>{% include icons/languages.svg %}<p><strong><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">四つの言語</a></strong> <span>英語、スペイン語、日本語、韓国語</span></p></li>
    <li>{% include icons/siren.svg %}<p><strong><a href="{{ '/docs/metrics/#alerts-on-lapilli-itself' | relative_url }}">Lapilli 自体のアラート</a></strong> <span>チャートに同梱</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve-running/#signing-people-in' | relative_url }}">サインイン（英語）</a></p></div>
</div>

<ul class="pills">
  <li><a href="{{ '/docs/serve-running/#what-the-ledger-keeps' | relative_url }}">{% include icons/database.svg %}SQLite ファイル 1 つ、または共有の Postgres</a></li>
  <li><a href="{{ '/docs/metrics/' | relative_url }}">{% include icons/chart-line.svg %}/metrics、Grafana ダッシュボード</a></li>
  <li><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">{% include icons/shield-check.svg %}UI にスクリプトなし</a></li>
</ul>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/scale.svg %}四つの基準</p>

## 判定のしくみ {#how-it-judges}

<figure class="judge">
{% include judge.svg %}
<ul class="legend">
  <li><i class="sw" aria-hidden="true"></i>網掛けの帯：インシデント</li>
  <li><i class="stone w" aria-hidden="true"></i>白：検知</li>
  <li><i class="stone b" aria-hidden="true"></i>黒：問題なし</li>
  <li><i class="stone r" aria-hidden="true"></i>輪：すでに発火中</li>
</ul>
<figcaption>発火がインシデントの少し前か最中に始まれば検知です。</figcaption>
</figure>

<ul class="lines two">
  <li>{% include icons/bell-ring.svg %}<p><b>発火</b>は、ルールを履歴でバックテストして、または取り込んだ記録から得ます。</p></li>
  <li>{% include icons/siren.svg %}<p><b>インシデント</b>は、ファイル、UI、API、管理ツール、影響の指標から得ます。</p></li>
  <li>{% include icons/target.svg %}<p><b>検知：</b>インシデントの少し前か最中に始まり、ラベルが一致します。</p></li>
  <li>{% include icons/circle-question-mark.svg %}<p><b>記録がなければ判定しません。</b>何も検知せず周辺に記録もない発火は、数えるだけです。</p></li>
</ul>

<p class="go more"><a href="{{ '/docs/how-it-judges/' | relative_url }}">判定のしくみの全文（英語）</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/cloud.svg %}対応</p>

## アラートのある場所で動きます {#works-where-your-alerts-are}

Prometheus 互換の API ならどれでも。ログは Loki、クラウド独自のアラームも。

<div class="rows">
<ul class="chips"><li>Prometheus</li><li>Thanos</li><li>Mimir</li><li>VictoriaMetrics</li><li>Loki</li><li>Grafana</li></ul>
<ul class="chips"><li>CloudWatch</li><li>Azure Monitor</li><li>Cloud Monitoring</li><li>OCI Monitoring</li><li>Datadog</li><li>New Relic</li></ul>
</div>

<p class="go more"><a href="{{ '/docs/verdict/#any-prometheus-compatible-api' | relative_url }}">Prometheus 互換 API（英語）</a> · <a href="{{ '/docs/loki/' | relative_url }}">ログのルール（英語）</a> · <a href="{{ '/docs/cloud-alarms/' | relative_url }}">クラウドのアラーム（英語）</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/git-merge.svg %}手元の環境</p>

## 今あるものから始める {#start-from-what-you-have}

先に移すものはありません。<a href="{{ site.repo }}/tree/main/recipes">recipes</a> のスクリプトかフラグです。

<div class="grid tiles">
  <div>{% include icons/git-pull-request.svg %}<h3>リポジトリにあるルール</h3><p>ルールを変更するプルリクエストにバックテストがコメントで付きます。</p><p class="go"><a href="{{ '/docs/pr-backtests/' | relative_url }}">バックテスト（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/backtest"><code>recipes/backtest</code></a></p></div>
  <div>{% include icons/siren.svg %}<h3>ツールにあるインシデント</h3><p>PagerDuty、Jira、GitHub などから取り込みます。</p><p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">インシデント（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/incidents"><code>recipes/incidents</code></a></p></div>
  <div>{% include icons/cloud.svg %}<h3>クラウドのアラーム履歴</h3><p>CloudWatch、Azure Monitor、Cloud Monitoring、OCI、Datadog、New Relic。</p><p class="go"><a href="{{ '/docs/cloud-alarms/' | relative_url }}">クラウドのアラーム（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/firings"><code>recipes/firings</code></a></p></div>
  <div>{% include icons/file-clock.svg %}<h3>当時のルール</h3><p>git、Argo CD、Flux から取り込みます。</p><p class="go"><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">ルールの版（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/versions"><code>recipes/versions</code></a></p></div>
  <div>{% include icons/git-merge.svg %}<h3>プルリクエストになる変更</h3><p>承認された変更は、ルールのある場所に開かれます。</p><p class="go"><a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">ルール変更（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/changes"><code>recipes/changes</code></a></p></div>
  <div>{% include icons/list-checks.svg %}<h3>トラッカーのタスク</h3><p>Jira、Linear、GitHub、GitLab など。</p><p class="go"><a href="{{ '/docs/serve-connecting/#tasks-kept-in-step-with-a-tracker' | relative_url }}">トラッカー（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/trackers"><code>recipes/trackers</code></a></p></div>
</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/shield-check.svg %}信頼</p>

## 信頼して使えるように {#built-to-be-trusted}

<ul class="lines two">
  <li>{% include icons/user-check.svg %}<p><b>承認が先。</b> 人が承認したものだけを変更し、既定では読み取りのみ。 <a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">ルール変更（英語）</a></p></li>
  <li>{% include icons/lock-keyhole.svg %}<p><b>シークレットは外に出しません。</b> ファイルから読み、表示しません。 <a href="{{ '/docs/faq/#does-it-send-data-anywhere' | relative_url }}">FAQ（英語）</a></p></li>
  <li>{% include icons/badge-check.svg %}<p><b>検証済みのリリース。</b> govulncheck、変更不可、検証できるビルド来歴。 <a href="https://github.com/lapilli-project/lapilli/blob/main/SECURITY.md#checking-a-release">リリースの検証（英語）</a></p></li>
  <li>{% include icons/eye.svg %}<p><b>すべて公開の場で。</b> 非公開セキュリティアドバイザリ、CodeQL、OpenSSF Scorecard。</p></li>
  <li>{% include icons/circle-person-arms-spread.svg %}<p><b>オンコールの誰もが使えるように。</b> WCAG 2.2 AA は目標で、CI で確認します。 <a href="https://github.com/lapilli-project/lapilli/blob/main/ACCESSIBILITY.md">アクセシビリティ（英語）</a></p></li>
</ul>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/users.svg %}参加</p>

## 開発に参加する {#help-build-it}

Lapilli のメンテナーは 1 人で、複数の組織から増やしたいと考えています。AWS や Azure のアカウント、Loki、インシデント管理ツールが要る領域が空いています。

<ul class="cards">
  <li>{% include icons/map.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/ROADMAP.md">ロードマップ</a><span>まだできないこと</span></li>
  <li>{% include icons/sprout.svg %}<a href="https://github.com/lapilli-project/lapilli/labels/good%20first%20issue">初めての Issue</a><span>小さな変更、<a class="second" href="https://github.com/lapilli-project/lapilli/labels/help%20wanted">help wanted</a></span></li>
  <li>{% include icons/users.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/MAINTAINERS.md">メンテナー</a><span>貢献からメンテナンスへ</span></li>
  <li>{% include icons/scale.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/GOVERNANCE.md">ガバナンス</a><span>原則と意思決定</span></li>
  <li>{% include icons/code.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/CONTRIBUTING.md">貢献ガイド</a><span>ビルド、テスト、変更の送り方</span></li>
  <li>{% include icons/messages-square.svg %}<a href="https://github.com/lapilli-project/lapilli/discussions">Discussions</a><span>質問、アイデア、あなたのアラート</span></li>
</ul>

<p class="callout">いちばん役に立つ報告は、実際の発火とは異なるバックテスト結果になるルールです。</p>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/download.svg %}試す</p>

## インストール {#install}

<div class="ways">
<div markdown="1">
<h3>{% include icons/terminal.svg %}Go</h3>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```
</div>
<div markdown="1">
<h3>{% include icons/download.svg %}バイナリ</h3>

Linux と macOS 向け、[リリース]({{ site.repo }}/releases{% if site.version %}/tag/{{ site.version }}{% endif %})から：

```sh
os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
{% if site.version %}curl -fsSL {{ site.repo }}/releases/download/{{ site.version }}/lapilli-{{ site.version }}-$os-$arch.tar.gz | tar -xz
./lapilli-{{ site.version }}-$os-$arch/lapilli demo{% else %}gh release download -R lapilli-project/lapilli -p "lapilli-*-$os-$arch.tar.gz"{% endif %}
```
</div>
<div markdown="1">
<h3>{% include icons/container.svg %}コンテナイメージ</h3>

```sh
docker run --rm ghcr.io/lapilli-project/lapilli{% if site.version %}:{{ site.version }}{% endif %} demo
```
</div>
<div markdown="1">
<h3>{% include icons/ship-wheel.svg %}Helm チャート</h3>

週に一度の CronJob、または `mode=serve` で毎時：

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
```
</div>
</div>

リリースは公開前に検査されます（[リリースの検証（英語）]({{ site.repo }}/blob/main/SECURITY.md#checking-a-release)）。[はじめに]({{ '/ja/docs/getting-started/' | relative_url }})から最初のレポートへ。

</section>

<section class="sec close" markdown="1">

<p class="kicker">なぜ石か</p>

## 名前の由来 {#the-name}

<div class="amph">{% include icons/amphora.svg %}</div>

<div class="ovid" markdown="1">

> *mos erat antiquus niveis atrisque lapillis,*<br>
> *his damnare reos, illis absolvere culpa*
>
> 白と黒の小石で裁くのが、古くからの習わしであった。黒い小石は被告を有罪とし、白い小石は無罪とする。
>
> — オウィディウス『変身物語』XV.41–42

*Lapilli* とは小さな石のことです。発火は一つひとつが
1 票です。週に一度、壺を空けて石を数えます。

</div>

<div class="strip again" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

</section>
