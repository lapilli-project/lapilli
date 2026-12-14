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

<p class="lede">Lapilli は、すべての発火を実際に起きた問題と照らし合わせて判定します。アラートがインシデントを検知していれば白い石、何も問題がなければ黒い石です。ルールの石を数えれば、そのルールが残しておく価値のあるものかが分かります。石が一つもないインシデントは、アラートが見逃したものです。</p>

<div class="cta">
  <a class="primary" href="{{ '/ja/docs/getting-started/' | relative_url }}">はじめる <span aria-hidden="true">→</span></a>
  <a href="{{ '/ja/docs/' | relative_url }}">ドキュメントを読む</a>
  <a href="#help-build-it">開発に参加する</a>
</div>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```

<p class="hint"><code>lapilli demo</code> は、小さなショップの架空の
1 週間分のアラートを、何も接続せずに判定します。<a href="#install">バイナリ、コンテナイメージ、Helm チャート</a>からも始められます。</p>

<div class="shot">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-dashboard-dark.png' | relative_url }}">
  <img alt="lapilli serve の概要画面。サイドバーにページが並んでいます。先週の適合率、発火、見逃したインシデント、検知までの時間（なし）、ノイズルール、睡眠時間中に何も検知しなかった発火の通知、再発火、デプロイ中の発火があり、それぞれに週ごとの推移を示す線が付き、ほとんどは前週と並べて表示されています。その下は「まず確認すること」で、ノイズを減らすべきルールや確認すべきルールが、それぞれタスクにするボタン付きで並んでいます" src="{{ '/serve-dashboard.png' | relative_url }}" width="1240" height="980">
</picture>
</div>

</section>

<section class="sec proof" id="proof" markdown="1">

<ul class="facts">
  <li><b>読み取り</b> Prometheus とその API に対応したもの、Grafana、Loki、クラウド独自のアラーム</li>
  <li><b>実行</b> <code>lapilli verdict</code> で一度だけ、<code>lapilli serve</code> で毎時</li>
  <li><b>保存</b> SQLite ファイル 1 つ、または複数のレプリカで共有する Postgres データベース</li>
  <li><b>変更</b> 人が承認したものだけ。既定では読み取りのみ</li>
</ul>

<div class="check" markdown="1">
<div class="lead" markdown="1">

使うのは、すでに手元にあるものだけです。ルール、Prometheus
の履歴、そしてどんな形であれ残しているインシデントの記録です。記録はまばらでも構いません。既定では読み取るだけで、変更するのは人が承認したものだけです。

<p class="early">まだ初期段階で、メンテナーは 1 人、さらに加わってもらう余地があります。</p>
</div>
<div class="nums"><p class="label">本番環境の Grafana 1 つで確かめました</p>
<p class="num"><b>71</b> <span>個のアラートルールはすべてバックテストできました</span></p>
<p class="num"><b>177</b> <span>最もノイズの多いルールの発火の回数です。当時のルールで 4 週間をバックテストして見つかり、そのチームが手作業で数えた通知の数と同じでした</span></p></div>
</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">三つの問い</p>

## アラートが鳴りました。その次は？ {#the-alert-fired-then-what}

アラートが教えてくれるのは、何かがしきい値を超えたことだけです。人を呼び出したのが正しかったかどうかは教えてくれません。残るのは三つの問いです。

<div class="grid q">
  <div><i class="stone b" aria-hidden="true"></i><h3>本当に問題はあったのか？</h3><p>午前三時に呼び出されたのに、直すものは何もありませんでした。一度きりなのか、このルールはいつもそうなのか。Lapilli はルールごとに、インシデントを検知した発火（白い石）と何も起きていなかった発火（黒い石）を数えます。</p></div>
  <div><i class="stone w" aria-hidden="true"></i><h3>そのインシデントを検知したアラートはあったのか？</h3><p>アラートより先に顧客がインシデントに気づきました。Lapilli は、どのルールも検知しなかったインシデントと、もう少しで検知できたルールを示します。条件は成立したものの <code>for</code> に届かなかった、あるいはしきい値のすぐ下で止まったルールです。</p></div>
  <div><i class="stone h" aria-hidden="true"></i><h3>この変更で何が変わるのか？</h3><p><code>for</code> を延ばす、しきい値を変える、ルールを廃止する。推測でマージし、結果は次のインシデントで初めて分かります。Lapilli は、マージする前に過去数週間に対してその変更をバックテストします。</p></div>
</div>

</section>

<section class="sec hinge" markdown="1">

<p class="kicker">レポート</p>

## 一度だけ：`lapilli verdict` {#once-lapilli-verdict}

1 週間、1 か月、あるいはこれからマージする変更をバックテストすると、石の数、睡眠中に無駄に人を起こした発火、ノイズルールとそれを静かにする長めの
`for`、どのアラートも検知しなかったインシデント、そしてあと少しで検知できたルールが分かります。

<figure class="report">
<div class="titlebar">lapilli verdict</div>
<pre><code>$ lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
    --incidents incidents.yaml --impact 'sum(rate(http_5xx[5m])) / sum(rate(http_total[5m])) &gt; 0.01'
Lapilli  2026-10-26 00:00 → 2026-11-02 00:00 Asia/Seoul (+09:00)
148 firings, 3 incidents written down, 1 more found by --impact

RULE                SEVERITY  FIRED  <span class="st w">○</span> CAUGHT  <span class="st b">●</span> NOTHING  PRECISION  REFIRED
<span class="hot">ExportJob5xx        critical  118    0         118        0%         41</span>CheckoutLatencyP99  warning   14     2         12         14%        3
ReadReplicaLag      warning   9      1         8          11%        0
NodeNotReady        critical  4      0         4          0%         0
DBPrimaryCPU        critical  3      2         1          67%        0</code></pre>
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

<div class="trio" markdown="1">
<div markdown="1">

### `--compare` と `--expect`

`--compare` は、現在のルールと提案されたルールを同じ期間でバックテストし、ルールごとの石とインシデントごとの検知を変更前 → 変更後で示します。インシデントがなければ、各ルールがどれだけ発火するかを示します。`--expect` は、変更されるルールに期待される水準を守らせます。1 週間に何回まで発火してよいか、睡眠時間中には何回までか、そして検知し続けなければならないインシデントです。ルールを変更するプルリクエストで、CI として実行してください。GitHub、GitLab、Bitbucket、Azure DevOps、Gitea 向けのスクリプトと GitHub Actions 向けのアクションが、レポートを Markdown でプルリクエストにコメントし、その 1 件のコメントを最新に保ちます。レポートは JSON や Prometheus メトリクスとしても出力でき、Slack や Pushgateway にも送れます。

</div>
<div markdown="1">

### `--check-replay`

`--check-replay` は、Prometheus、Grafana 自身のアラート状態履歴、またはクラウドのアラームが記録した実際の発火と、バックテストの結果をルールごとに並べます。判定を信じる前に、自分のルールでバックテストを確かめられます。

</div>
<div markdown="1">

### `--check-content` と `--redact`

`--check-content` は各アラートが発火したときに伝える内容を確認し、`--redact` は外部に見せるレポートのために、すべての名前を別名に置き換えます。

</div>
</div>

</section>

<section class="sec band" markdown="1">

<p class="kicker">台帳</p>

## 毎時：`lapilli serve` {#every-hour-lapilli-serve}

`lapilli serve` は台帳を持ちます。すべての発火、インシデント、ルールのバージョンを記録し、毎時、その時点のルールでバックテストします。石は Web UI
に表示され、チームはそこで対応します。デプロイする前に `lapilli preflight`
に同じフラグを渡すと、何に直面するかを示します。バックテストできるルール、履歴とそこへのサインイン、台帳、そして実行にかかるリクエスト数とメモリです。読み取るだけで、何も書き込みません。

<div class="tour">
<figure>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}">
  <img alt="lapilli serve のルール一覧。直近 4 週間のノイズルールで絞り込んであり、ルールごとにバッジ、ラベル、チーム、数値が表示されています" src="{{ '/serve-rules.png' | relative_url }}" class="end" width="1240" height="1600" loading="lazy">
</picture>
<figcaption><h3>コストの高いルールを見つける</h3><p>ノイズルールで絞り込んだルール一覧です。ルールごとに石の数、静かにするための <code>for</code> の提案、人が眠っている間に鳴った発火が並びます。</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">ルール一覧のドキュメント（英語）</a></p></figcaption>
</figure>
<figure>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}">
  <img alt="lapilli serve のノイズルールのページ。バッジと操作、直前の 4 週間と並んだ五つの数値、直近 84 日を表すマスの帯があります" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy">
</picture>
<figcaption><h3>一つのルールを週ごとに読む</h3><p>ルールのページです。適合率と発火数を直前の期間と並べ、直近 84 日を 1 日 1 マスで、ルールの各バージョンと最初にすべきことを示します。変更はバックテストとともに提案され、人が承認します。</p><p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">ルール変更のドキュメント（英語）</a></p></figcaption>
</figure>
</div>

<div class="groups">
  <div class="group see"><h3>見る</h3>
  <ul>
    <li><strong>ダッシュボード</strong> <span>先週の適合率、発火、見逃したインシデント、ノイズルール、睡眠中に無駄に人を起こした発火を前週と並べて表示します。12 週間の週別推移、ルール別・週別のノイズの所在、まず確認すべきことも示します。</span></li>
    <li><strong>すべての変更をバックテスト</strong> <span>ルールの新しいバージョンは、その直前の 1 週間でバックテストされます。その変更が何をもたらしたはずかが分かります。</span></li>
    <li><strong>イベント期間</strong> <span>セール、ローンチ、キャンペーンなど。ファイル、UI、PromQL 式で名前を付けます。何も免除せず、すべての数を期間の内と外に分けて読み、各期間中の適合率を直前 4 週間と並べて示します。</span></li>
    <li><strong>変更の効果</strong> <span>ルールの変更ごとに、その予測と実際の結果を並べます。インシデントの記録がまだ届いているか、Lapilli が使われているかも示します。台帳から計算し、どこにも送りません。</span></li>
  </ul></div>
  <div class="group record"><h3>記録する</h3>
  <ul>
    <li><strong>インシデントの記録</strong> <span>インシデントを記録するか、黒い石が実際の問題だったと指定すると、Prometheus に問い合わせることなく、台帳全体がすぐに判定し直されます。</span></li>
    <li><strong>インシデントを記録元から</strong> <span>スクリプトが PagerDuty、incident.io、Jira、GitHub の Issue からインシデントをコピーし、トークン付きでインシデントだけを受け付ける専用のポートに送ります。同じ内容をもう一度送っても何も起きません。</span></li>
    <li><strong>クラウドのアラームを保存</strong> <span>スクリプトが CloudWatch、Azure Monitor、Cloud Monitoring、OCI のアラーム履歴を読み取り、専用のトークンでコピーするので、台帳にはクラウドよりも長く記録が残ります。独自のルールがなくても、lapilli serve はそれだけで動きます。アラーム自体もクラウドの API から読み取るため、アラームとその履歴は 1 つのルールとして扱われます。</span></li>
    <li><strong>発火だけでなく通知も</strong> <span>Alertmanager、Grafana、SNS、Azure Monitor、Cloud Monitoring が実際に送った通知を、専用のポートで受け取ります。ルールごとの通知、繰り返し、睡眠時間中の通知を、発火と並べて示します。</span></li>
    <li><strong>ユーザー影響の指標</strong> <span>エラー率やレイテンシなど、ユーザーが影響を受けていることを示す指標に名前を付けると、その条件が成り立つ区間もインシデントになります。各週の発火は、それに紐付いた指標で判定されます。</span></li>
  </ul></div>
  <div class="group act"><h3>動かす</h3>
  <ul>
    <li><strong>メンテナンスウィンドウ</strong> <span>デプロイ、メンテナンス、夜間バッチなど。ウィンドウ内で何も検知しなかった発火は免除されます。1 回だけ、または毎日・毎週の繰り返しで設定できます。</span></li>
    <li><strong>目標</strong> <span>チームがアラートに求める基準です。適合率、見逃したインシデント、critical の発火、再発火の上限や下限を、週ごとまたはセールごとに設定します。未達の目標は通知され、ボタン一つでタスクになります。</span></li>
    <li><strong>チーム・タスク・コメント</strong> <span>ルールとインシデントはチームが所有します。おすすめの対応はボタン一つでタスクになり、担当者、期限、トラッカーへのリンクを付けられます。</span></li>
    <li><strong>通知とダイジェスト</strong> <span>起きたことは、変更と同時に書き込まれる送信キューを通じて、JSON で Webhook に、また Slack に送られます。週次ダイジェストも同様で、チームごとに専用のダイジェストを持てます。</span></li>
    <li><strong>承認された変更</strong> <span>長めの for、より近いしきい値、代替可能なルールの廃止、人が書いたランブックのリンク。それぞれがバックテスト付きで提案され、そのページで人が承認し、もう一度確認されてから反映されます。リポジトリの認証情報を持つスクリプトが GitHub、GitLab、Bitbucket、Gitea、Azure DevOps にプルリクエストとして開くか、変更が許可されている場所では Grafana の API、Mimir・Cortex・Amazon・Azure の ruler の API、またはクラウド独自のアラーム（CloudWatch、Azure Monitor、Cloud Monitoring、OCI）の API を通じて適用します。有効にするまではオフです。停止スイッチと上限があり、発火中のものは決してオフにしません。</span></li>
  </ul></div>
  <div class="group run"><h3>運用する</h3>
  <ul>
    <li><strong>Git で宣言</strong> <span>チーム、メンテナンスウィンドウとイベント期間、目標、レポート、権限を 1 つのファイルで宣言します。ファイルが変われば、再起動なしでそのとおりに保たれます。宣言されたものは UI では読み取り専用です。</span></li>
    <li><strong>権限</strong> <span>閲覧者、編集者、管理者。Lapilli 自身が任意の OpenID Connect プロバイダーでサインインさせるか、前段に置いたサインイン（クラウドの identity-aware proxy、ロードバランサーのもの、oauth2-proxy）を使います。</span></li>
    <li><strong>MCP 経由のエージェント</strong> <span>エージェントはページに表示される内容を問い合わせ、自分が提案するルール変更を誰かが行う前にバックテストし、許可されていれば、人が承認するための変更提案として保存できます。提案を承認したり適用したりすることはありません。</span></li>
    <li><strong>英語・スペイン語・日本語・韓国語</strong> <span>言語ごとに翻訳ファイルが 1 つあり、翻訳のないテキストがあるとテストが失敗します。</span></li>
  </ul></div>
</div>

台帳は SQLite ファイル 1 つか、複数のレプリカが共有し、そのうち 1 つがリーダーを務める Postgres
データベースです。テストは、12 週間・20 万件の発火に対する毎時の実行を 2 秒以内に、各ページを
ルールごとに数件のクエリ（発火ごとに 1 件ではなく）に抑えています。`/metrics` は石を Prometheus に渡し、Helm
チャートにはそれを表示する Grafana ダッシュボードが含まれます。UI はスクリプトを一切実行しません。

</section>

<section class="sec band" markdown="1">

<p class="kicker">四つの基準</p>

## 判定のしくみ {#how-it-judges}

<div class="defs" markdown="1">

- **発火**は、アラートルールを履歴に対してバックテストして得ます。ルールとして使えるのは、Prometheus
  のルールファイル、`PrometheusRule`、Grafana アラートのプロビジョニング、クラウドのマネージドルールグループ、PromQL
  で書かれたクラウドのアラーム（CloudWatch PromQL アラーム、Google Cloud のアラートポリシー）、またはそれらを収めた ConfigMap
  で、それぞれのバージョンを有効だった期間に使います。LogQL で書かれた Loki ruler のルールも使えます。Prometheus や Grafana
  が読み込んでいるルールも使えます。発火は `ALERTS` 系列や、クラウドのアラーム履歴のようにファイルやジョブで取り込んだものからも得られます。Grafana
  のルールは Grafana と同じ方法で評価します。
- **インシデント**は、YAML ファイル、UI と API、スクリプト経由の PagerDuty・incident.io・Jira・GitHub の
  Issue、そしてユーザー影響の指標が成り立つ区間（`--impact`）から得ます。インシデントの記録がまばらでも機能します。
- **発火がインシデントを検知した**とみなすのは、インシデントの少し前か最中に発火が始まり、指定したラベルが一致したときです。それより前から発火していたものは何も検知していません。どのみち鳴っていたからです。
- **記録がなければ判定しません**。何も検知しなかった発火を判定するのは、その前後に何かが記録されているときだけです。つまり、発火前の
  2 週間以内のインシデントか、その時間帯に読み取った影響指標です。それ以外の場合は判定せずに件数だけを数え、レポートにもそう示します。

</div>

ノイズルール、何を変えるべきか、ニアミスなど、ほかの点は[判定のしくみ（英語）]({{ '/docs/how-it-judges/' | relative_url }})にあります。

</section>

<section class="sec band" markdown="1">

<p class="kicker">対応</p>

## アラートのある場所で動きます {#works-where-your-alerts-are}

Prometheus 互換の API ならどれでも使えます。Prometheus、Thanos、Mimir、VictoriaMetrics、AWS・Azure・Google Cloud
のマネージド Prometheus、または CloudWatch の PromQL API に、マシンや Pod がすでに持っている認証情報で接続します。ログに対するルールは Loki
に対してバックテストします（[ログに対するルール（英語）]({{ '/docs/loki/' | relative_url }})）。Oracle Cloud にはマネージド Prometheus
がないため、OKE ではそこで自分で運用している Prometheus を使ってください。クラウド独自の形式のアラーム（CloudWatch、Azure Monitor、Cloud Monitoring、OCI
Monitoring）は、クラウドごとの小さなスクリプトを使って履歴から判定します。`lapilli serve`
は、その履歴をクラウドの保存期間を超えて保持します。連携は汎用的で、特定のトラッカーではなく Webhook を使います。

<ul class="chips"><li>Prometheus</li><li>Thanos</li><li>Mimir</li><li>VictoriaMetrics</li><li>Loki</li><li>CloudWatch</li><li>Azure Monitor</li><li>Cloud Monitoring</li><li>OCI Monitoring</li></ul>

</section>

<section class="sec band" markdown="1">

<p class="kicker">手元の環境</p>

## 今あるものから始める {#start-from-what-you-have}

先に移したり書き直したりするものはありません。以下はどれも、リポジトリの <a href="{{ site.repo }}/tree/main/recipes">recipes</a> にあるスクリプトか、いくつかのフラグです。

<div class="grid tiles">
  <div><h3>リポジトリにあるルール</h3><p>アラートルールを変更するプルリクエストに、バックテストの結果がコメントとして付き、マージを止められるステータスも付きます。GitHub、GitLab、Bitbucket、Azure DevOps、Gitea に対応しています。</p><p class="go"><a href="{{ '/docs/pr-backtests/' | relative_url }}">Pull request backtests（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/backtest"><code>recipes/backtest</code></a></p></div>
  <div><h3>ツールにあるインシデント</h3><p>PagerDuty、incident.io、FireHydrant、Rootly、Grafana IRM、Compass、Jira、GitHub Issues から、スクリプトがインシデントを取り込みます。ツールが各インシデントに関連付けたアラートも一緒です。</p><p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">Incidents kept elsewhere（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/incidents"><code>recipes/incidents</code></a></p></div>
  <div><h3>クラウドのアラーム履歴</h3><p>CloudWatch、Azure Monitor、Cloud Monitoring、OCI のアラーム、Datadog のモニター、New Relic のアラート条件を、実際に発火した履歴から判定します。</p><p class="go"><a href="{{ '/docs/cloud-alarms/' | relative_url }}">A cloud's own alarms（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/firings"><code>recipes/firings</code></a></p></div>
  <div><h3>当時のルール</h3><p>git、Argo CD、Flux からルールの過去のバージョンを取り込み、各週をその時点のルールでバックテストします。</p><p class="go"><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">Rules that changed（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/versions"><code>recipes/versions</code></a></p></div>
  <div><h3>プルリクエストになる変更</h3><p>承認された変更は、ルールが置かれているリポジトリにプルリクエストとして開かれます。</p><p class="go"><a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">Changing rules（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/changes"><code>recipes/changes</code></a></p></div>
  <div><h3>トラッカーのタスク</h3><p>Jira、Linear、GitHub、GitLab、Azure Boards、Shortcut、YouTrack の課題を、Lapilli のタスクと同期します。</p><p class="go"><a href="{{ '/docs/serve/#tasks-kept-in-step-with-a-tracker' | relative_url }}">Tasks kept in step with a tracker（英語）</a> · <a href="{{ site.repo }}/tree/main/recipes/trackers"><code>recipes/trackers</code></a></p></div>
</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">信頼</p>

## 信頼して使えるように {#built-to-be-trusted}

<div class="checks" markdown="1">

- **人が承認したものだけを変更します**。初期状態では読み取るだけです。有効にすると、自ら提案したルール変更を実施します。いずれも UI
  で人が承認した後に、ルールが置かれている場所へのプルリクエストとして、あるいは Grafana・ruler・クラウドの API
  を通じて、置き換える内容を元に戻せるよう保存したうえで適用します。アラートをサイレンスすることも、発火中のアラートをオフにすることもありません。エージェントにできるのは提案だけです。
- **シークレットは外に出しません**。トークンや Webhook の URL はファイルから読み込み、画面に表示することはありません。指示されていない場所には何も送りません。
- **検証済みのリリース**。リリースは公開前に govulncheck で検査し、最新のリリースは毎日あらためて検査します。リリースは公開後に変更できず（v0.14.0
  から）、ビルドの来歴（provenance）が付いています。`gh attestation
  verify` は各バイナリ、チャート、イメージで使えます。v0.28.0 以降の各リリースに残している Sigstore
  バンドルを使えば、バイナリとチャートはオフラインでも検証できます（[リリースの検証](https://github.com/lapilli-project/lapilli/blob/main/SECURITY.md#checking-a-release)）。
- **すべて公開の場で**。脆弱性の報告は GitHub の非公開セキュリティアドバイザリで受け付け、コードは CodeQL と OpenSSF Scorecard
  でスキャンしています。
- **オンコールの誰もが使えるように**。`lapilli serve` のページは WCAG 2.2 AA
  を目標にしています。スクリーンリーダー、キーボードのみの操作、200%
  ズーム、スマートフォンでの利用を想定し、CI
  ではすべての言語でページの構造とコントラストを検証しています。適合を主張するものではなく、あくまで目標です（[アクセシビリティ](https://github.com/lapilli-project/lapilli/blob/main/ACCESSIBILITY.md)）。

</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">参加</p>

## 開発に参加する {#help-build-it}

Lapilli のメンテナーは現在 1
人で、複数の組織からメンテナーを増やしたいと考えています。残っている問いは、どれも取り組みがいのあるものです。バックテストは実際の発火をどこまで忠実に再現できるのか。まばらなインシデント記録から公平な判定を下すには何が必要か。いくつかの領域では、今のメンテナーが持っていないものが必要です。マネージド
Prometheus のある AWS か Azure のアカウント、実運用されている Loki のアラート、インシデント管理ツールです。

<ul class="cards">
  <li><a href="https://github.com/lapilli-project/lapilli/blob/main/ROADMAP.md">ロードマップ</a><span>まだできないことを領域ごとに、それぞれがコードのどこにあるかとあわせて</span></li>
  <li><a href="https://github.com/lapilli-project/lapilli/labels/good%20first%20issue">初めての Issue</a><span>変更する場所と完了の条件が書かれた小さな変更、そしてアカウントやツールが必要なものを集めた <a class="second" href="https://github.com/lapilli-project/lapilli/labels/help%20wanted">help wanted</a></span></li>
  <li><a href="https://github.com/lapilli-project/lapilli/blob/main/MAINTAINERS.md">メンテナー</a><span>ある領域への貢献が、その領域のメンテナンスにどうつながるか</span></li>
  <li><a href="https://github.com/lapilli-project/lapilli/blob/main/GOVERNANCE.md">ガバナンス</a><span>原則と、意思決定の進め方</span></li>
  <li><a href="https://github.com/lapilli-project/lapilli/blob/main/CONTRIBUTING.md">貢献ガイド</a><span>ビルド、テスト、変更の送り方</span></li>
  <li><a href="https://github.com/lapilli-project/lapilli/discussions">Discussions</a><span>質問、アイデア、そして Lapilli があなたのアラートで見つけたこと</span></li>
</ul>

<p class="callout">いちばん役に立つ報告は、実際の発火とは異なるバックテスト結果になるルールです。</p>

</section>

<section class="sec" markdown="1">

<p class="kicker">試す</p>

## インストール {#install}

<div class="ways">
<div markdown="1">
### Go

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```
</div>
<div markdown="1">
### バイナリ

Linux と macOS の amd64 または arm64
向けに、[リリース]({{ site.repo }}/releases{% if site.version %}/tag/{{ site.version }}{% endif %})から入手できます：

```sh
os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
{% if site.version %}curl -fsSL {{ site.repo }}/releases/download/{{ site.version }}/lapilli-{{ site.version }}-$os-$arch.tar.gz | tar -xz
./lapilli-{{ site.version }}-$os-$arch/lapilli demo{% else %}gh release download -R lapilli-project/lapilli -p "lapilli-*-$os-$arch.tar.gz"{% endif %}
```
</div>
<div markdown="1">
### コンテナイメージ

```sh
docker run --rm ghcr.io/lapilli-project/lapilli{% if site.version %}:{{ site.version }}{% endif %} demo
```
</div>
<div markdown="1">
### Helm チャート

週に 1 回 CronJob として、または `mode=serve` で毎時実行します：

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
```
</div>
</div>

各リリースは公開前に検査され、公開後は変更できません。ダウンロードしたものは[リリースの検証]({{ site.repo }}/blob/main/SECURITY.md#checking-a-release)の手順で確かめられます。ここから自分のアラートで
1 つ目のレポートを出すまでは、[はじめに]({{ '/ja/docs/getting-started/' | relative_url }})で説明しています。

</section>

<section class="sec close" markdown="1">

<p class="kicker">なぜ石か</p>

## 名前の由来 {#the-name}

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

</section>
