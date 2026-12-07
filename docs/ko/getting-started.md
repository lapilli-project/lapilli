<!-- translated from docs/getting-started.md at blob bdc3b1ddc9c9f475ab5f547062ef287c85375ed0 -->

# 시작하기

Lapilli를 설치하는 것부터 내 알림으로 첫 리포트를 읽는 것까지 다룹니다. 지금 쓰는
규칙과, 그 규칙의 이력을 가진 Prometheus 호환 API가 있으면 됩니다.
`lapilli verdict`는 이력과 파일을 읽기만 하고, 리포트는 지정한 곳 외에는 어디로도
보내지 않습니다.

## 샘플 데이터로 먼저 보기

```sh
lapilli demo
```

작은 쇼핑몰의 알림 규칙 일곱 개를 지어낸 일주일치 이력에 백테스트하고, 그 쇼핑몰의
인시던트에 맞춰 정탐·오탐을 가립니다. `lapilli verdict`와 같은 코드를 씁니다. 이력은
그 자리에서 지어내므로 연결할 것이 없고, 읽거나 보내는 것도 없습니다. 리포트에는
이 페이지의 나머지가 내 알림에서 찾아 주는 것이 모두 들어 있습니다. 노이즈 규칙과 그
규칙을 조용하게 만들 더 긴 `for`, 인시던트를 탐지한 규칙, 미탐 인시던트와 거의
탐지할 뻔한 규칙, 사람이 자는 동안 울린 알림입니다. `--json`은 리포트 전체를 JSON으로
주고, `--tz`는 샘플의 일주일을 놓을 시간대를 정합니다. Go만 있고 Lapilli는 설치하지
않았다면 `go run lapilli.dev/cmd/lapilli@latest demo`로 같은 결과를 볼 수 있습니다
([docs/design/demo.md (영어)](../design/demo.md)).
`lapilli demo --write sample/`은 샘플의 규칙과 인시던트를 `rules.yaml`과
`incidents.yaml`로 그 디렉터리에 써 줍니다. 두 형식을 보고 내 것에 맞게 베껴 쓸 수
있습니다.

```sh
lapilli demo --serve
```

같은 일주일을 `lapilli serve`의 화면으로 보여 줍니다. 정탐·오탐은 serve의 매시간
작업이 가립니다. 열어 볼 URL을 알려 주며, 이 머신에서만 열리고(`--listen`, 기본은
루프백 주소의 빈 포트) 읽기 전용입니다. 이력 DB는 임시 디렉터리에 두었다가 Ctrl-C로
끝내면 지웁니다. 시계는 샘플 일주일의 끝에 맞춰져 있고, 그곳이 화면이 보여 주는
마지막 온전한 일주일입니다. 팀이 셋 있어서 개요에서 고른 뒤 팀 화면을 볼 수 있고,
승인을 기다리는 변경 제안이 하나 있습니다. 리포트가 제안하는 더 긴 `for`와 그
백테스트이며, 읽기 전용이라 승인하지 않고 읽어 보기만 할 수 있습니다.

## 설치

```sh
go install lapilli.dev/cmd/lapilli@latest
```

`go.mod`에 적힌 대로 Go 1.26.11 이상이 필요합니다. 아니면
[릴리스](https://github.com/lapilli-project/lapilli/releases)에서 바이너리(macOS와
Linux, amd64와 arm64)를 받거나, 엔트리포인트가 `lapilli`인
`ghcr.io/lapilli-project/lapilli` 이미지를 쓰면 됩니다.
받은 것을 오프라인으로도 확인하는 방법은
[릴리스 확인하기 (영어)](../../SECURITY.md#checking-a-release)에 있습니다.

## 인시던트를 한두 건 적어 두기

알림은 하나하나 무엇이 잘못됐는지에 맞춰 정탐·오탐을 가리므로, Lapilli에는 그
기록이 필요합니다. 가장 간단한 것은 YAML 파일입니다.

```yaml
incidents:
  - id: INC-100
    title: Login slow
    start: 2026-11-03T08:10:00Z
    end: 2026-11-03T08:50:00Z
    labels: {service: login}
  - id: INC-101
    title: Checkout errors
    start: 2026-11-11T10:02:00Z
    end: 2026-11-11T10:45:00Z
    labels: {service: checkout}
  - id: INC-102
    title: Search timeouts
    start: 2026-11-13T15:30:00Z
    labels: {service: [search, catalog]}
  - id: INC-103
    title: Orders stuck
    start: 2026-11-14T03:05:00Z
    end: 2026-11-14T03:30:00Z
    labels: {service: orders}
```

- `id`와 `start`는 필수입니다. `id`는 파일 안에서 한 번씩만 나와야 하고, `start`는
  오프셋이 붙은 RFC 3339 시각(`Z`, `+09:00`)입니다.
- `end`, `title`, `labels`는 선택입니다. `end`가 없으면 인시던트가 한 시간 이어진 것으로
  봅니다. `end`는 `start`보다 앞설 수 없습니다. `labels`는 어디가 잘못됐는지를
  나타내며, 라벨 하나에 값 하나 또는 값 목록을 씁니다. `--match service`를 주면
  `service` 라벨이 있는 알림은 그 값을 목록에 올린 인시던트나 `service` 라벨이 없는
  인시던트만 탐지합니다. 라벨이 없는 알림이나 인시던트에는 이 조건을 적용하지 않습니다.

대상 기간 앞 2주의 인시던트도 적어 두세요. 인시던트를 탐지하지 못한 알림은 그 알림 앞 2주
안에 어느 한 시점에라도 인시던트가 있었거나, 그 시간에 걸쳐 `--impact`를 읽은
경우에만 정탐·오탐을 가립니다. 그렇지 않으면 세기만 하고 가리지 않습니다
([기록 없음 (영어)](../numbers.md#no-record)). INC-100이 그 때문에 있습니다.
아래에서 정탐·오탐을 가리는 주 앞이라 목록에는 나오지 않지만, 그 주의 모든
알림은 정탐·오탐이 가려집니다.

`incidents` 키가 없는 파일은, 비어 있는 파일도 포함해 거부합니다. 실패한 작업이
"아무 일도 없던 주"로 읽히지 않게 하려는 것입니다. 인시던트가 없다면
`incidents: []`라고 쓰세요. 다른 방법으로 인시던트를 가져와도 됩니다.

- [다른 도구에 있는 인시던트 기록 (영어)](../incidents.md): PagerDuty, incident.io,
  Jira, GitHub 이슈 등 여러 도구에서 이 파일을 만들어 주는 스크립트.
- [기록되지 않은 인시던트 (영어)](../impact.md): `--impact PROMQL`, 사용자 영향 신호의
  구간을 인시던트로 봅니다. 파일과 함께 쓸 수도, 혼자 쓸 수도 있습니다.

### 적어 둔 인시던트가 없다면? 여기서 시작

`lapilli impact suggest --prometheus http://prometheus:9090`은 서비스 앞단 스택
중 [기록되지 않은 인시던트 (영어)](../impact.md#which-of-them-your-history-has)에
나열된 것 가운데 내 Prometheus에 메트릭이 있는 것을 묻습니다. Istio, Linkerd,
Envoy, ingress-nginx, Traefik, OpenTelemetry의 HTTP 서버 메트릭이 대상입니다.
찾은 스택마다 시리즈가 몇 개인지, 지난 한 주 동안 `--impact`가 사용자 영향
구간을 몇 개 찾는지, 그리고 `--incidents` 대신 `lapilli verdict`에 줄
`--impact '...'`를 알려 줍니다. 읽기만 하고 아무것도 고르지 않습니다. 라벨과
임계치를 먼저 확인하세요.

## 지난주 정탐과 오탐 가리기

```sh
lapilli verdict --rules alert-rules/ --prometheus http://prometheus:9090 \
  --incidents incidents.yaml --match service
```

`--rules`의 규칙을 `--prometheus`의 이력에 백테스트합니다. Prometheus 규칙 파일,
`PrometheusRule` 리소스, Grafana 알림 프로비저닝 파일, `grafana_rule_group`의 Terraform JSON
([docs/verdict.md (영어)](../verdict.md#rules-kept-in-terraform)), 이것들을 담은
ConfigMap, 또는 이것들이 든 디렉터리를 줄 수 있습니다. 기간은 지난 7일(`--since 7d`)이거나,
RFC 3339로 준 `--from`부터 `--to`까지이며, 시각은 머신의 시간대나 `--tz`로
보여 줍니다. `--match service`는 한 서비스의 알림이 같은 시간에 났다는 이유만으로
다른 서비스의 인시던트를 탐지한 것으로 치지 않게 합니다. 이 옵션이 없으면 시간만 맞는
알림이면 모두 인시던트를 탐지한 것으로 칩니다.

`--rules alert-rules/` 대신 이렇게 줄 수도 있습니다.

- `--loaded-rules`: `--prometheus`의 API가 로드해 둔 규칙.
- `--grafana https://grafana.example.com --grafana-token-file grafana-token`:
  Grafana가 가진 규칙을 Viewer 서비스 계정 토큰으로 읽습니다. `--prometheus`도
  여전히 줘야 합니다.
- `--alerts`: Prometheus가 울린 알림을 `ALERTS` 시리즈에서 읽습니다. 백테스트는
  하지 않으므로 더 긴 `for`를 제안하지 않고 니어 미스도 찾지 않습니다.

클라우드의 관리형 Prometheus에는 `--auth aws`, `azure`, `google`이 머신이나 파드가
이미 가진 자격 증명을 보내고, `--prometheus-token-file FILE`은 토큰을 보냅니다.
클라우드별 URL과 필요한 권한은 [`lapilli verdict` 사용법 (영어)](../verdict.md)에
있습니다.

## 리포트 읽기

지어낸 일주일을 `--from`, `--to`, `--tz UTC`로 주고, 위의 인시던트와 규칙 세 개
(`CheckoutErrors`, `NodeLoadHigh`, `QueueBacklog`), 그리고 Prometheus 역할을
하는 시험용 서버로 위 명령을 돌리면 다음이 나옵니다. 세 부분은 뺐습니다.

```
Lapilli  2026-11-09 00:00 → 2026-11-16 00:00 UTC
14 firings, 3 incidents written down

RULE            SEVERITY  FIRED  ○ CAUGHT  ● NOTHING  PRECISION  REFIRED
NodeLoadHigh    warning   13     1         12         8%         0
CheckoutErrors  critical  1      1         0          100%       0

Noisy rules that a longer "for" would quiet, still catching every incident they caught:
RULE          FOR       FIRED   INCIDENTS  CAUGHT LATER BY
NodeLoadHigh  1m → 10m  13 → 1  1          up to 9m

INCIDENT                 START             LASTED  CAUGHT BY
INC-101 Checkout errors  2026-11-11 10:02  43m     CheckoutErrors +3m
INC-102 Search timeouts  2026-11-13 15:30  –       NodeLoadHigh -9m (noisy)
INC-103 Orders stuck     2026-11-14 03:05  25m     ✗ nothing fired

✗ 1 of 3 incidents had no alert.
! 1 of 3 incidents were caught only by noisy rules, which fire whatever happens
  (10 or more firings, under 20% of them catching anything).

Rules that nearly caught them: their condition held, but not for their "for", or fired too late; or their value came within a fifth of their threshold.
INCIDENT  RULE          HELD         CHANGE        WOULD FIRE  FIRED  ● NOTHING
INC-103   QueueBacklog  7m from -5m  for 10m → 6m  +1m         0 → 1  0 → 0
```

위에서부터 봅니다.

- **기간**과 그 안의 알림 수, 인시던트 수. 정탐·오탐을 가릴 기록이 없는 알림이 있으면
  그 아래 한 줄에 몇 건인지 나옵니다.
- **알림이 울린 규칙마다**: 알림 수, 정탐(○, 인시던트를 탐지한 알림), 오탐(●,
  아무것도 탐지하지 못한 알림), 정탐률(정탐·오탐을 가린 알림 중
  정탐의 비율), 그리고 같은 알림이 해소된 뒤 `--refire`(1h) 안에 다시 울린 알림.
- **노이즈 규칙**: 알림이 10건 이상이고 그중 정탐이 20% 미만인 규칙을 더
  긴 `for`로 백테스트합니다. 그 규칙이 탐지했던 인시던트를 모두 그대로 탐지하면서 알림이
  절반 이하로 줄어드는 가장 짧은 `for`입니다.
- **인시던트**: 각 인시던트가 얼마나 이어졌는지(끝이 적혀 있지 않으면 `–`), 무엇이
  탐지했는지, 시작 뒤 얼마 만에(`+3m`) 또는 시작 전 얼마에(`-9m`) 탐지했는지.
  `(noisy)`는 노이즈 규칙이 탐지한 것이고, `✗ nothing fired`는 미탐입니다.
- **거의 탐지할 뻔한 규칙**: 조건은 맞았지만 `for`를 채우지 못했거나, 값이 임계치와의
  차이가 5분의 1 안으로 들어온 규칙입니다. 그 인시던트를 탐지했을 변경과, 그러면 알림이 얼마나
  자주 울렸을지를 함께 보여 줍니다. `for`가 6m였다면 `QueueBacklog`는 INC-103이
  시작하고 1분 뒤에 울렸을 것이고, 그 주에 한 번이었을 것입니다.

표마다 각 열이 말하는 것:

| 표 | 열 | 뜻 |
|---|---|---|
| 알림이 울린 규칙 | RULE | 규칙 이름 |
| | SEVERITY | 규칙의 `severity` 라벨. 같은 이름의 버전이나 규칙마다 다르면 `/`로 이어 여러 개를 보여 줍니다. 어느 규칙에도 없으면 이 열은 빠집니다 |
| | FIRED | 기간 안의 알림 수 |
| | ○ CAUGHT | 그중 인시던트를 탐지한 알림(정탐) |
| | ● NOTHING | 가린 알림 중 아무것도 탐지하지 못한 알림(오탐). 인시던트가 끝난 뒤에 온 알림도 여기에 들어갑니다 |
| | ? NOT JUDGED | 정탐·오탐을 가릴 기록이 없어 세기만 하고 판정하지 않은 알림(판정 안 됨). 규칙 하나라도 있으면 이 열이 나옵니다 |
| | PRECISION | 정탐률. 정탐·오탐을 가린 알림 중 정탐의 비율이고, 가린 알림이 없으면 `–` |
| | REFIRED | 같은 알림이 마지막으로 해소된 뒤 `--refire`(기본 1h) 안에 다시 울린 알림(재발생 알림) |
| 더 긴 `for` | FOR | 지금 규칙의 `for`와, 규칙이 탐지한 인시던트를 모두 그대로 탐지하는 가장 짧은 더 긴 `for` |
| | FIRED | 지금 `for`일 때와 바꾼 `for`일 때의 알림 수 |
| | INCIDENTS | 규칙이 탐지한 인시던트 수, 바꿔도 여전히 탐지하는 인시던트 수 |
| | CAUGHT LATER BY | 그 인시던트들을 가장 늦게는 얼마나 더 늦게 탐지하는지. 인시던트가 없으면 `–` |
| 규칙이 더하는 것 | INCIDENTS | 규칙이 탐지한 인시던트 |
| | FIRST | 그중 다른 어느 규칙보다 먼저 탐지한 인시던트 |
| | ALONE | 다른 규칙은 탐지하지 못한 인시던트 |
| 인시던트 | INCIDENT | 인시던트의 id와 제목 |
| | START | 시작 시각(`--tz` 기준) |
| | LASTED | 시작부터 끝까지. 끝이 적혀 있지 않으면 `–` |
| | CAUGHT BY | 인시던트를 탐지한 규칙. 규칙마다 첫 알림이 인시던트 시작 뒤 얼마 만에(`+3m`) 또는 시작 전 얼마에(`-9m`) 왔는지를 붙입니다. `(noisy)`는 노이즈 규칙이 탐지한 것, `(linked)`는 인시던트에 연결된 알림이 탐지한 것입니다 |

CAUGHT BY의 `✗ nothing fired`는 그 인시던트에 대해 어떤 규칙도 울리지 않았다는 뜻입니다.
`✗ nothing in time; after its end`는 제때 울린 규칙은 없지만, 인시던트 동안 조건이 맞았던
규칙이 인시던트가 끝난 뒤에 울렸다는 뜻이고, 규칙마다 인시던트가 끝나고 얼마 뒤였는지를 붙입니다.
그 알림들도 오탐으로 셉니다. `? not known`은 백테스트한 규칙 가운데 그 인시던트에 울린 규칙은
없지만, 백테스트하지 못해 울렸을 수도 있는 규칙이 있었다는 뜻입니다. 표 아래 줄이 그런
인시던트를 따로 세고(`? N of M incidents ...`), `--json`에서는 인시던트마다
`"not_known": true`가 붙습니다.

위에서 뺀 것은 이렇습니다. 오탐인 알림을 `--tz` 기준으로 울린 시각에
따라 나눈 것(사람이 자는 동안, 근무 시간 외, 근무 중), 규칙이 더하는 것(각 규칙이
처음으로 또는 혼자 탐지한 인시던트와 중복 규칙), 그리고 한 번도 울리지 않았거나 백테스트할
수 없었던 규칙과 그 이유입니다.
리포트가 무엇에 근거하는지는 [정탐·오탐을 가르는 기준 (영어)](../how-it-judges.md)에,
각 숫자의 정의와 알림 전부가 든 리포트 전체인 `--json`에서 다시 세는 방법은
[숫자의 의미 (영어)](../numbers.md)에 있습니다.

## 다음 단계

규칙을 바꾸기 전에 `--compare`가 제안한 규칙을 지금 쓰는 규칙과 나란히 놓고, 같은 기간에
같은 인시던트에 맞춰 백테스트합니다([병합 전에 비교하기 (영어)](../compare.md)).

```sh
lapilli verdict --rules proposed/ --compare alert-rules.yaml --prometheus http://prometheus:9090 \
  --incidents incidents.yaml
```

Helm 차트는 매주 월요일 09:00에 `lapilli verdict`를 돌려 직전 한 주를 백테스트하고,
리포트는 Slack으로, 메트릭은 Pushgateway로 보냅니다
([주간 리포트 (영어)](../every-week.md)).

`lapilli serve`는 매시간 정탐·오탐을 가려 웹 UI가 있는 이력 DB에 계속 쌓습니다
([매시간 정탐·오탐 가리기 (영어)](../serve.md)). `lapilli preflight`는 같은 플래그를
받아 앞으로 만나게 될 것을 알려 줍니다. 규칙, 이력, 그리고 백테스트가 쓸 요청량과
메모리입니다. 아무것도 쓰거나 백테스트하지 않고, 문제가 없으면 0으로 끝납니다
([배포하기 전에 (영어)](../serve.md#before-it-is-deployed)).

```sh
lapilli preflight --rules alert-rules/ --prometheus http://prometheus:9090 \
  --incidents incidents.yaml --match service
```

같은 플래그로 `lapilli serve`를 띄우면 처음 시작할 때 지난 28일을 백테스트하고
(`--backfill`), 이력 DB는 `lapilli-ledger`에 두며, `127.0.0.1:8080`에서 받습니다.
거기에 접속하는 사람은 누구나 admin입니다. Kubernetes에서는
[차트](../../charts/lapilli/README.md)에 이만큼만 주면 됩니다.

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
kubectl -n monitoring port-forward svc/lapilli 8080
```

`rules.configMaps`에는 릴리스의 네임스페이스에 있는 규칙 ConfigMap 이름을 줍니다.
`incidents`는 파일과 같은 목록을 받고, UI에서 사람이 직접 적어도 됩니다. 역할을
정하지 않으면 파드에 접속하는 사람은 누구나 보기만 할 수 있습니다
([사람을 구분하는 방법 (영어)](../../charts/lapilli/README.md#who-people-are)).
