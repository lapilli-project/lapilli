<!-- translated from docs/README.md at blob 1a0c50f7d170dd3451b3b562d9d5f01b3cb7974d -->

# Lapilli 문서

Lapilli가 알림 규칙의 정탐·오탐을 어떻게 가리는지, 그리고 어떻게 돌리는지를
설명합니다. 기간을 정해 `lapilli verdict`로 한 번 돌리거나, `lapilli serve`로
매시간 돌립니다. 같은 문서가 [lapilli.dev/docs](https://lapilli.dev/docs/)와
[위키](https://github.com/lapilli-project/lapilli/wiki)에도 있습니다. 위키는
docs/를 변경할 때마다 다시 써서 만든 사본입니다. Lapilli가 무엇이고 어떻게
설치하는지는 [README](../../README.md)에 있습니다.

아직 일부 페이지만 한국어로 옮겼습니다(시작하기, 용어, 자주 묻는 질문). 나머지는
영어 페이지로 연결됩니다. 한국어로 옮긴 뒤 영어 페이지가 바뀌었으면 해당 한국어
페이지에 그렇게 적어 둡니다.

## 시작

- [시작하기](getting-started.md): `lapilli demo`로 샘플 데이터에서 첫 리포트를
  보고, 설치한 뒤 인시던트를 한두 건 적어 두고, 내 알림으로 첫 리포트를 읽습니다.
  그다음 `lapilli serve`로 계속 정탐·오탐을 가립니다
- [용어](glossary.md): 알림, 발송, 인시던트, 미탐, 기록 저장소 등 이 문서와 화면이 쓰는 말
- [자주 묻는 질문](faq.md): 무엇이 필요한지, 무엇을 기록하는지, 무엇을
  어디로 보내는지
- [읽는 것, 보관하는 것, 보내는 것](../data.md): 명령마다 읽는 것, `serve`가
  보관하는 것과 기간, 누가 접근할 수 있는지, 무엇을 어디로 보내는지, 무엇을
  바꿀 수 있는지

## 기간을 정해 가리기

- [정탐·오탐을 가르는 기준](../how-it-judges.md): 알림과 인시던트가 어디서 오는지,
  알림이 언제 인시던트를 탐지한 것인지, 노이즈 규칙과 바꿀 것, 사람이 한 일, 규칙이 더하는 것, 알림이
  언제 울렸는지, 니어 미스, 바뀐 규칙
- [`lapilli verdict` 사용법](../verdict.md): 명령, 만들어 주는 리포트, 읽는 데이터
  소스와 속도, 실패하는 경우
- [질문별 백테스트](../backtest-questions.md): 매주, 병합 전, 새 규칙, 인시던트 회고,
  임계값과 `for` 고르기, 변경이 매주 같은지, 그리고 Lapilli가 답하지 않는 것
- [숫자의 의미](../numbers.md): 각 숫자가 무엇인지, 그리고 Lapilli 없이 리포트에서
  다시 세는 방법
- [알림이 울렸을 때 사람이 한 일](../responses.md): `--responses`, `--rollouts`,
  `--deploys`, 알림별 대응, 알림이 유용했는지로 노이즈 규칙을 가리는 방법
- [클라우드 자체 알람](../cloud-alarms.md): CloudWatch, Azure Monitor, Google
  Cloud, OCI 알람이 울린 것과, Datadog 모니터와 New Relic 알림 조건의 정탐·오탐
  가리기
- [New Relic의 NRQL 조건](../verdict.md#new-relics-nrql-conditions): 정적 조건을 New
  Relic 자체 데이터로 백테스트
- [로그 규칙: Loki](../loki.md): Loki를 대상으로 LogQL 규칙 백테스트
- [알림이 누구에게 갔는지, 계산한 값](../notifications-worked-out.md): Alertmanager
  설정으로, 울린 알림이 어느 리시버에 닿고 어떤 알림이 호출이 되는지, 무엇이
  억제했는지 계산합니다. 기록된 값은 아닙니다
- [백테스트가 맞는지 확인하기](../check-replay.md): `--check-replay`, 실제로 울린
  알림과 나란히 놓은 백테스트
- [알림 내용 점검](../check-content.md): `--check-content`, 규칙이 울릴 때 무엇을
  말하는지와 어떻게 쓰여 있는지

## 변경하기 전에

- [병합 전에 비교하기](../compare.md): `--compare`, 제안한 규칙을 지금 쓰는 규칙과
  나란히 놓기, 그리고 규칙에서 기대하는 동작(`--expect`)
- [CI의 PR 백테스트](../pr-backtests.md): 알림 규칙을 바꾸는 PR마다 댓글로 다는
  백테스트와, 병합을 막을 수 있는 커밋 상태

## 인시던트 기록

- [다른 도구에 있는 인시던트 기록](../incidents.md): 인시던트 기록을 보관된 곳에서
  복사해 오기, 그리고 그 도구가 인시던트마다 연결해 둔 알림
- [기록되지 않은 인시던트](../impact.md): `--impact`, 사용자 영향 신호에서 찾은 인시던트.
  `lapilli impact suggest`는 내 이력에 어떤 신호가 있는지 알려 줍니다
- [의존하는 서비스의 알림](../dependencies.md): `--depends`, 어느 서비스가 어느
  서비스를 호출하는지 담은 그래프. DB 알림이 그 DB를 호출하는 서비스의 인시던트를
  탐지한 것으로 칩니다

## 리포트

- [주간 리포트](../every-week.md): Helm 차트의 주간 리포트를 Slack과 Pushgateway로
  보내기
- [외부에 보여 줄 리포트](../redact.md): `--redact`, 모든 이름을 별칭으로 바꾼
  리포트

## 매시간: `lapilli serve`

- [매시간 정탐·오탐 가리기](../serve.md): 이력 DB와 대시보드, 규칙과 변경 제안,
  측정값과 목표, 규칙에 거는 기대치
- [팀과 리포트](../serve-teams.md): 팀과 팀이 맡는 것, 주간 다이제스트, 예약
  리포트, 누구에게 무엇을 알리는지
- [lapilli serve 운영](../serve-running.md): 배포하기 전에 점검하기, 설치와
  업그레이드, Postgres의 이력 DB, 여러 복제본, 로그인과 권한
- [lapilli serve 연동](../serve-connecting.md): 풀 리퀘스트 백테스트, New Relic과
  Datadog, 다른 곳에 기록된 알림, 트래커와 맞춰 두는 작업
- [알림에서 바로 여는 링크](../firing-links.md): 알림에 담는 링크. 받은 사람이
  조치가 필요했는지 답합니다
- [실제 발송 내역](../notifications.md): 알림과 함께 보관하는 발송 기록, 그리고
  알림이 울렸는데 아무도 호출하지 않은 이유
- [규칙 변경](../changing-rules.md): 변경 제안, 승인, 규칙을 보관하는 곳에서 이루어지는
  변경
- [MCP로 묻기](../mcp.md): `/mcp`의 MCP

## 참고 자료

- [명령](../commands.md): `lapilli verdict`, `serve`, `preflight`, `ledger`,
  `impact`, `demo`의 모든 옵션, `-h`가 출력하는 그대로
- [HTTP API](../api.md): `lapilli serve`가 응답하는 모든 엔드포인트와 각각에 필요한
  역할
- [메트릭](../metrics.md): `lapilli serve`가 `/metrics`로 내보내는 모든 메트릭
- [업그레이드](../upgrading.md): 어느 버전에서 이력 DB가 바뀌었는지, 그리고 되돌리기

## 그 밖에

- [문제 해결](../troubleshooting.md): 오류나 이상한 숫자가 무슨 뜻인지, 어떻게
  해야 하는지
- [아직 안 되는 것](../limits.md): 백테스트가 아직 재현하지 못하는 쿼리, 상태,
  타이밍, 그리고 일부만 읽는 것
- Helm 차트: [charts/lapilli](../../charts/lapilli/README.md)
- 인시던트, 알림, 작업, 이전 버전의 규칙을 복사해 오고, 승인된 변경으로 PR을 열고, CI에서
  백테스트를 돌리는 스크립트: [recipes](../../recipes)
- 각 부분을 어떻게 설계했는지: [design](../design)
