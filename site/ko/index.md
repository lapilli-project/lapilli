---
layout: default
home: true
lang: ko
permalink: /ko/
title: 그 알림, 사람을 호출할 만한가요?
description: "Lapilli는 울린 알림 하나하나를 실제로 일어난 장애와 맞춰 봅니다. 장애를 잡았으면 정탐, 아무 일도 없었으면 오탐. lapilli verdict로 한 번, lapilli serve로 매시간."
---

<section class="sec hero" markdown="1">

<p class="tags"><span class="tag">Apache-2.0 · 오픈소스</span>{% if site.version %}
<a href="{{ site.repo }}/releases/tag/{{ site.version }}">Lapilli {{ site.version }} 릴리스: 바뀐 점 보기</a>{% endif %}</p>

# 그 알림, 사람을 호출할 만한가요?

<div class="strip" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

<p class="lede">Lapilli는 울린 알림 하나하나를 실제 장애와 맞춰 봅니다. 장애를 잡으면 정탐(흰 돌), 아무 일 없었으면 오탐(검은 돌)입니다.</p>

<div class="cta">
  <a class="primary" href="{{ '/ko/docs/getting-started/' | relative_url }}">시작하기 <span aria-hidden="true">→</span></a>
  <a href="{{ '/ko/docs/' | relative_url }}">문서 읽기</a>
  <a href="#help-build-it">함께 만들기</a>
</div>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```

<p class="hint"><code>lapilli demo</code>는 지어낸 알림 일주일치를 판정합니다. <a href="#install">바이너리, 이미지, 차트</a>로도 설치합니다.</p>

<div class="shot">
<div class="chrome" aria-hidden="true"><i></i><i></i><i></i></div>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-dashboard-dark.png' | relative_url }}">
  <img alt="lapilli serve 개요 화면. 왼쪽 사이드바에 메뉴가 있고, 맨 위에 어느 주인지가 제목으로 나옵니다. 그 아래 띠 하나에 다섯 가지 상태가 놓입니다. 미탐 인시던트 1건은 이름과 함께 빨간색으로 가장 크게, 정탐률과 노이즈 규칙과 자는 시간 오탐 발송은 노란색, 백테스트는 초록색입니다. 이어서 먼저 고칠 규칙이 한 줄씩 나오고, 줄마다 월요일부터 일요일까지 울린 알림이 인시던트와 자는 시간 위에 그려집니다. for를 늘리면 백테스트에서 알림이 41건에서 9건으로 줄고 탐지했던 인시던트 2건은 그대로 탐지하며, 바로 제안하는 버튼이 있습니다" src="{{ '/serve-dashboard.png' | relative_url }}" width="1240" height="980">
</picture>
</div>

</section>

<section class="sec proof" id="proof" markdown="1">

<ul class="facts">
  <li>{% include icons/chart-line.svg %}<b>읽는 곳</b> Prometheus 호환 API, Grafana, Loki, 클라우드 알람</li>
  <li>{% include icons/terminal.svg %}<b>도는 방식</b> <code>lapilli verdict</code> 한 번, <code>lapilli serve</code> 매시간</li>
  <li>{% include icons/hard-drive.svg %}<b>저장</b> SQLite 파일 하나, 또는 공유 Postgres</li>
  <li>{% include icons/user-check.svg %}<b>변경</b> 사람이 승인한 것만</li>
</ul>

<div class="nums"><p class="label">운영 중인 Grafana 한 곳에서 확인했습니다</p>
<div class="pair"><p class="num"><b>71</b> <span>알림 규칙 전부 백테스트</span></p>
<p class="num"><b>177</b> <span>가장 시끄러운 규칙의 알림 수, 팀이 손으로 센 수와 같음</span></p></div></div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/circle-question-mark.svg %}세 가지 질문</p>

## 알림이 울렸습니다. 그다음은요? {#the-alert-fired-then-what}

알림은 기준선을 넘었다고만 알려 줍니다. 호출이 옳았는지는 모릅니다.

<div class="grid q">
  <div><i class="stone b" aria-hidden="true"></i><h3>정말 문제가 있었나요?</h3><p>Lapilli는 규칙마다 알림을 셉니다. 정탐 아니면 오탐입니다.</p></div>
  <div><i class="stone w" aria-hidden="true"></i><h3>그 장애를 잡은 알림이 있었나요?</h3><p>어떤 규칙도 잡지 못한 미탐 장애와 거의 잡을 뻔한 규칙을 보여 줍니다.</p></div>
  <div><i class="stone h" aria-hidden="true"></i><h3>이 변경은 무엇을 바꿀까요?</h3><p><code>for</code> 연장이나 새 임계치를 병합 전에 백테스트합니다.</p></div>
</div>

</section>

<section class="sec hinge" markdown="1">

<p class="kicker">{% include icons/terminal.svg %}리포트</p>

## 한 번: `lapilli verdict` {#once-lapilli-verdict}

일주일, 한 달, 변경 하나를 백테스트하면 이런 리포트가 나옵니다.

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
<details class="whole"><summary>리포트 전체</summary>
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
<figcaption>작은 쇼핑몰의 알림 일주일치입니다. <code>lapilli demo</code>를 실행하면 내 머신에서 이런 리포트가 나옵니다.</figcaption>
</figure>

<div class="trio">
  <div>{% include icons/git-compare.svg %}<h3><code>--compare</code>와 <code>--expect</code></h3><p>제안한 규칙을 지금 규칙과 나란히 백테스트하고 기대치에 묶습니다.</p><p class="go"><a href="{{ '/docs/compare/' | relative_url }}">규칙 비교 (영어)</a></p></div>
  <div>{% include icons/rewind.svg %}<h3><code>--check-replay</code></h3><p>백테스트를 실제 알림 기록과 비교합니다.</p><p class="go"><a href="{{ '/docs/check-replay/' | relative_url }}">백테스트 확인 (영어)</a></p></div>
  <div>{% include icons/eye-off.svg %}<h3><code>--check-content</code>와 <code>--redact</code></h3><p>알림 내용을 점검하고 외부용 리포트의 이름을 별칭으로 바꿉니다.</p><p class="go"><a href="{{ '/docs/check-content/' | relative_url }}">내용 점검 (영어)</a> · <a href="{{ '/docs/redact/' | relative_url }}">이름 가리기 (영어)</a></p></div>
</div>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/database.svg %}이력 DB</p>

## 매시간: `lapilli serve` {#every-hour-lapilli-serve}

모든 알림, 장애, 규칙 버전을 이력 DB에 두고 매시간 백테스트합니다.

<div class="tour">
<ol class="steps">
<li class="step"><h3>비용이 큰 규칙 찾기</h3><p>노이즈 규칙과 조용하게 만들 <code>for</code> 제안.</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">규칙 목록 (영어)</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="lapilli serve의 규칙 목록. 최근 4주의 노이즈 규칙만 걸러 보았고, 규칙마다 배지, 최근 두 주의 날짜별 알림, 알림 수, 정탐률, 다음에 할 일이 나옵니다" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure></li>
<li class="step"><h3>규칙 하나를 주 단위로 읽기</h3><p>이전 주와 나란히 놓은 숫자, 84일을 칸으로.</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">규칙 페이지 (영어)</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="lapilli serve의 노이즈 규칙 페이지. 배지, 월요일부터 일요일까지의 알림과 제안 버튼이 있는 먼저 할 일, 주요 숫자, 탐지한 인시던트가 있습니다" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure></li>
<li class="step"><h3>백테스트와 함께 변경 승인</h3><p>사람이 백테스트를 보고 승인합니다.</p><p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">규칙 변경 (영어)</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="lapilli serve의 변경 제안. for를 5m에서 15m으로 바꾸는 변경과 지금과 제안 후를 나란히 놓은 백테스트가 있고 알림이 343건에서 226건으로 줄어듭니다" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure></li>
</ol>
<div class="stage">
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="lapilli serve의 규칙 목록. 최근 4주의 노이즈 규칙만 걸러 보았고, 규칙마다 배지, 최근 두 주의 날짜별 알림, 알림 수, 정탐률, 다음에 할 일이 나옵니다" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="lapilli serve의 노이즈 규칙 페이지. 배지, 월요일부터 일요일까지의 알림과 제안 버튼이 있는 먼저 할 일, 주요 숫자, 탐지한 인시던트가 있습니다" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="lapilli serve의 변경 제안. for를 5m에서 15m으로 바꾸는 변경과 지금과 제안 후를 나란히 놓은 백테스트가 있고 알림이 343건에서 226건으로 줄어듭니다" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure>
</div>
</div>

<div class="groups">
  <div class="group see"><h3>보기</h3>
  <ul>
    <li>{% include icons/layout-dashboard.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">돌판</a></strong> <span>최근 7일의 패턴과 할 일</span></p></li>
    <li>{% include icons/file-clock.svg %}<p><strong><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">모든 변경 백테스트</a></strong> <span>새 버전을 지난주로</span></p></li>
    <li>{% include icons/calendar-range.svg %}<p><strong><a href="{{ '/docs/serve/#marked-windows' | relative_url }}">이벤트 구간</a></strong> <span>세일·출시</span></p></li>
    <li>{% include icons/target.svg %}<p><strong><a href="{{ '/docs/serve-teams/#whether-lapilli-earns-its-keep' | relative_url }}">변경 효과</a></strong> <span>예측과 실제</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">웹 UI (영어)</a></p></div>
  <div class="group record"><h3>기록</h3>
  <ul>
    <li>{% include icons/file-pen-line.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">장애 기록</a></strong> <span>추가하면 전부 재판정</span></p></li>
    <li>{% include icons/inbox.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">도구의 장애</a></strong> <span>PagerDuty, Jira, GitHub</span></p></li>
    <li>{% include icons/cloud.svg %}<p><strong><a href="{{ '/docs/cloud-alarms/' | relative_url }}">클라우드 알람 보관</a></strong> <span>더 오래</span></p></li>
    <li>{% include icons/bell-ring.svg %}<p><strong><a href="{{ '/docs/notifications/' | relative_url }}">통지까지 기록</a></strong> <span>반복 포함</span></p></li>
    <li>{% include icons/activity.svg %}<p><strong><a href="{{ '/docs/impact/' | relative_url }}">사용자 영향 신호</a></strong> <span>영향 구간도 장애</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">장애 (영어)</a></p></div>
  <div class="group act"><h3>조치</h3>
  <ul>
    <li>{% include icons/moon.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">메인터넌스 윈도우</a></strong> <span>배포·배치 면제</span></p></li>
    <li>{% include icons/flag.svg %}<p><strong><a href="{{ '/docs/serve/#measures-and-goals' | relative_url }}">목표</a></strong> <span>팀별 한도</span></p></li>
    <li>{% include icons/users.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">팀, 작업, 댓글</a></strong> <span>기한, 트래커 링크</span></p></li>
    <li>{% include icons/send.svg %}<p><strong><a href="{{ '/docs/serve-teams/#notices-to-a-webhook-and-slack' | relative_url }}">통지와 주간 리포트</a></strong> <span>웹훅, Slack, 주간</span></p></li>
    <li>{% include icons/git-pull-request.svg %}<p><strong><a href="{{ '/docs/changing-rules/' | relative_url }}">승인을 거친 변경</a></strong> <span>백테스트 후 PR로</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">규칙 변경 (영어)</a></p></div>
  <div class="group run"><h3>운영</h3>
  <ul>
    <li>{% include icons/file-code.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">Git으로 선언</a></strong> <span>파일 하나, 재시작 없음</span></p></li>
    <li>{% include icons/key-round.svg %}<p><strong><a href="{{ '/docs/serve-running/#who-may-change-what' | relative_url }}">역할</a></strong> <span>뷰어, 에디터, 관리자</span></p></li>
    <li>{% include icons/bot.svg %}<p><strong><a href="{{ '/docs/mcp/' | relative_url }}">AI 에이전트 (MCP)</a></strong> <span>제안만, 승인은 안 함</span></p></li>
    <li>{% include icons/languages.svg %}<p><strong><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">네 가지 언어</a></strong> <span>영어, 스페인어, 일본어, 한국어</span></p></li>
    <li>{% include icons/siren.svg %}<p><strong><a href="{{ '/docs/metrics/#alerts-on-lapilli-itself' | relative_url }}">Lapilli 자체 알림</a></strong> <span>차트에 포함</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve-running/#signing-people-in' | relative_url }}">로그인 (영어)</a></p></div>
</div>

<ul class="pills">
  <li><a href="{{ '/docs/serve-running/#what-the-ledger-keeps' | relative_url }}">{% include icons/database.svg %}SQLite 파일 하나 또는 공유 Postgres</a></li>
  <li><a href="{{ '/docs/metrics/' | relative_url }}">{% include icons/chart-line.svg %}/metrics, Grafana 대시보드</a></li>
  <li><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">{% include icons/shield-check.svg %}UI에 스크립트 없음</a></li>
</ul>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/scale.svg %}네 가지 기준</p>

## 정탐·오탐을 가르는 기준 {#how-it-judges}

<figure class="judge">
{% include judge.svg %}
<ul class="legend">
  <li><i class="sw" aria-hidden="true"></i>음영 띠: 장애</li>
  <li><i class="stone w" aria-hidden="true"></i>흰 돌: 정탐</li>
  <li><i class="stone b" aria-hidden="true"></i>검은 돌: 오탐</li>
  <li><i class="stone r" aria-hidden="true"></i>고리: 이미 울리던 알림</li>
</ul>
<figcaption>알림이 장애 직전이나 장애 중에 시작하면 잡은 것입니다.</figcaption>
</figure>

<ul class="lines two">
  <li>{% include icons/bell-ring.svg %}<p><b>알림</b>은 규칙을 이력에 백테스트하거나 복사해 넣은 기록에서 옵니다.</p></li>
  <li>{% include icons/siren.svg %}<p><b>장애</b>는 파일, UI, API, 장애 도구, 영향 신호에서 옵니다.</p></li>
  <li>{% include icons/target.svg %}<p><b>정탐:</b> 장애 직전이나 장애 중에 시작하고 라벨이 일치합니다.</p></li>
  <li>{% include icons/circle-question-mark.svg %}<p><b>기록이 없으면 판정하지 않습니다.</b> 어떤 장애도 잡지 못했고 주변 기록도 없는 알림은 세기만 합니다.</p></li>
</ul>

<p class="go more"><a href="{{ '/docs/how-it-judges/' | relative_url }}">기준 전체 (영어)</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/cloud.svg %}호환</p>

## 알림이 있는 곳에서 그대로 {#works-where-your-alerts-are}

Prometheus 호환 API, 로그는 Loki, 클라우드 자체 알람까지.

<div class="rows">
<ul class="chips"><li>Prometheus</li><li>Thanos</li><li>Mimir</li><li>VictoriaMetrics</li><li>Loki</li><li>Grafana</li></ul>
<ul class="chips"><li>CloudWatch</li><li>Azure Monitor</li><li>Cloud Monitoring</li><li>OCI Monitoring</li><li>Datadog</li><li>New Relic</li></ul>
</div>

<p class="go more"><a href="{{ '/docs/verdict/#any-prometheus-compatible-api' | relative_url }}">Prometheus 호환 API (영어)</a> · <a href="{{ '/docs/loki/' | relative_url }}">로그 규칙 (영어)</a> · <a href="{{ '/docs/cloud-alarms/' | relative_url }}">클라우드 알람 (영어)</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/git-merge.svg %}내 환경</p>

## 지금 있는 것에서 시작하세요 {#start-from-what-you-have}

먼저 옮길 것은 없습니다. <a href="{{ site.repo }}/tree/main/recipes">recipes</a> 스크립트나 플래그로 시작합니다.

<div class="grid tiles">
  <div>{% include icons/git-pull-request.svg %}<h3>저장소에 있는 규칙</h3><p>규칙을 바꾸는 PR에 백테스트가 댓글로 달립니다.</p><p class="go"><a href="{{ '/docs/pr-backtests/' | relative_url }}">백테스트 (영어)</a> · <a href="{{ site.repo }}/tree/main/recipes/backtest"><code>recipes/backtest</code></a></p></div>
  <div>{% include icons/siren.svg %}<h3>도구에 있는 장애</h3><p>PagerDuty, Jira, GitHub 등에서 복사합니다.</p><p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">장애 (영어)</a> · <a href="{{ site.repo }}/tree/main/recipes/incidents"><code>recipes/incidents</code></a></p></div>
  <div>{% include icons/cloud.svg %}<h3>클라우드 알람 이력</h3><p>CloudWatch, Azure Monitor, Cloud Monitoring, OCI, Datadog, New Relic.</p><p class="go"><a href="{{ '/docs/cloud-alarms/' | relative_url }}">클라우드 알람 (영어)</a> · <a href="{{ site.repo }}/tree/main/recipes/firings"><code>recipes/firings</code></a></p></div>
  <div>{% include icons/file-clock.svg %}<h3>그 시점의 규칙</h3><p>git, Argo CD, Flux에서 가져옵니다.</p><p class="go"><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">규칙 버전 (영어)</a> · <a href="{{ site.repo }}/tree/main/recipes/versions"><code>recipes/versions</code></a></p></div>
  <div>{% include icons/git-merge.svg %}<h3>PR로 나가는 변경</h3><p>승인된 변경은 규칙이 있는 곳에 PR로 열립니다.</p><p class="go"><a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">규칙 변경 (영어)</a> · <a href="{{ site.repo }}/tree/main/recipes/changes"><code>recipes/changes</code></a></p></div>
  <div>{% include icons/list-checks.svg %}<h3>트래커의 작업</h3><p>Jira, Linear, GitHub, GitLab 등.</p><p class="go"><a href="{{ '/docs/serve-connecting/#tasks-kept-in-step-with-a-tracker' | relative_url }}">트래커 (영어)</a> · <a href="{{ site.repo }}/tree/main/recipes/trackers"><code>recipes/trackers</code></a></p></div>
</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/shield-check.svg %}신뢰</p>

## 믿고 쓸 수 있게 {#built-to-be-trusted}

<ul class="lines two">
  <li>{% include icons/user-check.svg %}<p><b>승인이 먼저.</b> 사람이 승인한 것만 바꾸고 기본은 읽기만 합니다. <a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">규칙 변경 (영어)</a></p></li>
  <li>{% include icons/lock-keyhole.svg %}<p><b>비밀 값은 제자리에.</b> 파일에서 읽고 보이지 않습니다. <a href="{{ '/docs/faq/#does-it-send-data-anywhere' | relative_url }}">FAQ (영어)</a></p></li>
  <li>{% include icons/badge-check.svg %}<p><b>점검한 릴리스.</b> govulncheck, 변경 불가, 검증 가능한 빌드 출처. <a href="https://github.com/lapilli-project/lapilli/blob/main/SECURITY.md#checking-a-release">릴리스 확인 (영어)</a></p></li>
  <li>{% include icons/eye.svg %}<p><b>열린 곳에서.</b> 비공개 보안 권고, CodeQL, OpenSSF Scorecard.</p></li>
  <li>{% include icons/circle-person-arms-spread.svg %}<p><b>온콜 모두를 위해.</b> WCAG 2.2 AA는 목표이고 CI가 점검합니다. <a href="https://github.com/lapilli-project/lapilli/blob/main/ACCESSIBILITY.md">접근성 (영어)</a></p></li>
</ul>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/users.svg %}참여</p>

## 함께 만들기 {#help-build-it}

Lapilli는 메인테이너가 한 명이고 더 찾고 있습니다. AWS·Azure 계정, Loki, 장애 관리 도구가 필요한 영역이 열려 있습니다.

<ul class="cards">
  <li>{% include icons/map.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/ROADMAP.md">로드맵</a><span>아직 하지 않는 것</span></li>
  <li>{% include icons/sprout.svg %}<a href="https://github.com/lapilli-project/lapilli/labels/good%20first%20issue">첫 기여 이슈</a><span>작은 변경, <a class="second" href="https://github.com/lapilli-project/lapilli/labels/help%20wanted">help wanted</a></span></li>
  <li>{% include icons/users.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/MAINTAINERS.md">메인테이너</a><span>기여에서 메인테이너로</span></li>
  <li>{% include icons/scale.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/GOVERNANCE.md">거버넌스</a><span>원칙과 결정</span></li>
  <li>{% include icons/code.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/CONTRIBUTING.md">기여 안내</a><span>빌드, 테스트, 변경 보내기</span></li>
  <li>{% include icons/messages-square.svg %}<a href="https://github.com/lapilli-project/lapilli/discussions">Discussions</a><span>질문, 아이디어, 내 알림</span></li>
</ul>

<p class="callout">가장 쓸모 있는 제보는 실제로 울린 것과 다르게 백테스트되는 규칙입니다.</p>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/download.svg %}써 보기</p>

## 설치 {#install}

<div class="ways">
<div markdown="1">
<h3>{% include icons/terminal.svg %}Go</h3>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```
</div>
<div markdown="1">
<h3>{% include icons/download.svg %}바이너리</h3>

Linux와 macOS용 [릴리스]({{ site.repo }}/releases{% if site.version %}/tag/{{ site.version }}{% endif %})에서:

```sh
os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
{% if site.version %}curl -fsSL {{ site.repo }}/releases/download/{{ site.version }}/lapilli-{{ site.version }}-$os-$arch.tar.gz | tar -xz
./lapilli-{{ site.version }}-$os-$arch/lapilli demo{% else %}gh release download -R lapilli-project/lapilli -p "lapilli-*-$os-$arch.tar.gz"{% endif %}
```
</div>
<div markdown="1">
<h3>{% include icons/container.svg %}컨테이너 이미지</h3>

```sh
docker run --rm ghcr.io/lapilli-project/lapilli{% if site.version %}:{{ site.version }}{% endif %} demo
```
</div>
<div markdown="1">
<h3>{% include icons/ship-wheel.svg %}Helm 차트</h3>

주 1회 CronJob, 또는 `mode=serve`로 매시간:

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
```
</div>
</div>

릴리스는 게시 전에 점검합니다 ([릴리스 확인 (영어)]({{ site.repo }}/blob/main/SECURITY.md#checking-a-release)). [시작하기]({{ '/ko/docs/getting-started/' | relative_url }})에서 첫 리포트로.

</section>

<section class="sec close" markdown="1">

<p class="kicker">왜 돌인가</p>

## 이름 {#the-name}

<div class="amph">{% include icons/amphora.svg %}</div>

<div class="ovid" markdown="1">

> *mos erat antiquus niveis atrisque lapillis,*<br>
> *his damnare reos, illis absolvere culpa*
>
> 흰 조약돌과 검은 조약돌로 판결하는 것이 옛 관습이었다. 검은 돌은 피고를 유죄로,
> 흰 돌은 무죄로 했다.
>
> — 오비디우스, *변신 이야기* XV.41–42

*Lapilli*는 작은 돌이라는 뜻입니다. 알림 하나하나가 한 표이고 일주일에 한 번 항아리를
비워 돌을 셉니다.

</div>

<div class="strip again" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

</section>
