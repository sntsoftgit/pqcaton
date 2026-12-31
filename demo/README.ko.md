[English](README.md) · 한국어

# 데모: pqcota 위에 얹는 거버넌스

[개요](../README.ko.md) · [릴리스 노트](../RELEASE_NOTES.ko.md) · [여정](../docs/journey.ko.md) · [설계](../docs/developers.ko.md) · [검증 기준](../docs/testcases.ko.md) · **데모** · [구조 그림](../README.ko.md#한-그림으로)

📊 **실행 전 예상 결과**는 [`expected-output/`](expected-output/)에 있습니다. 확장 리포트와 거버넌스 토폴로지 샘플, 그리고 차이점 설명이 들어 있습니다.

## 이 데모가 세우는 환경

pqcota 데모를 처음 보는 사람을 위해 적습니다. **결제 서비스를 흉내 낸 3노드**가 도커로 뜨고,
그 위에서 관측이 이뤄집니다.

| 노드 | 무엇이 도나 | 왜 그렇게 두었나 |
|---|---|---|
| `web-gw` | 최신 OpenSSL 3 · 클라이언트 | 트래픽을 보내는 쪽. SSH 등급은 클라이언트가 정합니다 |
| `pay-app` | JVM(JCA provider를 런타임에 등록) | **정적 스캔으로는 안 보이고** attach로만 잡힙니다 |
| `pay-db` | 레거시 OpenSSL 1.1.1 · 서버 · 앱 둘이 한 libssl 공유 | 양자취약이 어디까지 번지는지(영향 반경) |

망은 둘로 갈라져 있습니다. `corp`(웹·앱·DB가 닿는 곳)와 `db`(격리 tier). 그래서 어떤 통신은
관측되고 어떤 통신은 원리상 안 보입니다. **그 차이가 「없다」와 「못 봤다」를 구분합니다.**

환경 자체는 pqcota의 `demo/topology/topology.yaml` 하나가 정의합니다. 그 파일을 고치면 노드와
망이 달라지고, **선언은 거기서 만들어지므로 우리 쪽은 손댈 것이 없습니다**(아래).

## 무엇을 얹나

이 데모는 **독립 스택이 아니라 확장**입니다. [pqcota의 디스커버리 데모](https://github.com/randyinthedev-hash/pqcota/tree/v0.30.0/demo)를
그대로 띄운 뒤, 그 위에 이 리포의 기능, 곧 **선언 대비 3-상태 대조(CONFIRMED/UNDECLARED/UNOBSERVED) +
리뷰 큐 + 거버넌스 토폴로지**를 얹습니다.

```
관측 등급 (pqcota)              →   + 선언 대비 reconciliation (pqcaton)
🟢 web-gw→pay-app MLKEM                🟢 web-gw→pay-app  TLS  CONFIRMED
🔴 web-gw→pay-db  고전                 🔴 web-gw→pay-db   TLS  CONFIRMED
🟢 web-gw→pay-app SSH sntrup761        🟢 web-gw→pay-app  SSH  UNDECLARED ← 선언 안 된 통신!
🔴 web-gw→pay-db  SSH curve25519       🔴 web-gw→pay-db   SSH  UNDECLARED
                                       ⚪ pay-app→web-gw  TLS  UNOBSERVED (선언했으나 미관측 ≠ 부재)
```

## 실행

이 절을 마치면 상류 데모의 관측 결과에 선언을 대조한 3-상태 인벤토리와 거버넌스 토폴로지(`demo/topology-governance.svg`)가
만들어지고, 판정 · 승인 · 생성 · 적용 · 되돌림까지 명령으로 한 바퀴 돕니다([extend.sh가 하는 일](#extendsh가-하는-일)).

**실행하는 자리.** 이 리포와 상류 pqcota 리포 다섯 개를 한 폴더 아래에 나란히 두고, 아래 명령을 `pqcaton/demo`에서
실행합니다(받는 방법은 [빠른 시작](../README.ko.md#데모로-써-보기)에 있습니다). Docker · Go · python3이
필요합니다([요구 사항](#요구-사항)). 데모의 종단 검증은 Linux x86-64에서 했고, macOS는 검증하지 않았습니다.

```bash
# 1) OSS 디스커버리 데모를 먼저 띄운다 (환경 + 수집)
../../pqcota/demo/scripts/up.sh
../../pqcota/demo/scripts/demo.sh

# 2) pqcaton의 대조·토폴로지를 그 위에 확장
./scripts/extend.sh          # 산출: demo/topology-governance.svg

# 3) 정리 (core 데모가 환경 소유)
../../pqcota/demo/scripts/down.sh
```

- **처음 실행은 오래 걸립니다.** `up.sh`가 노드 이미지를 빌드합니다. `extend.sh`가 「Done」으로 끝나면 데모가 준비된 것입니다.
### 화면으로 보기

같은 데모를 검토 화면(`pqcaton-ui`)으로 01~04까지 지나는 절차와 그 종단 검증은 화면과 함께 화면 리포로 옮겼습니다. 화면은
v0.33.0까지 이 리포에 있었고, 그 판의 절차는 [v0.33.0 태그의 이 문서](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/demo/README.ko.md#화면을-차례로-지나기)에 있습니다.

### extend.sh가 하는 일

`extend.sh`는 새 컨테이너를 만들지 않습니다. 실행 중인 `pqcota-ctl`에 이 리포의 `pqcaton-report`를 주입하고,
core가 이미 수집한 `/work/results`에 **선언(declaration.json)**을 대조해 3-상태 인벤토리 + 거버넌스
토폴로지를 만들고, **그 결과를 판정해 계획을 만든 뒤, 상류의 승인 → 생성 → 적용 → 되돌림까지
실제로 돌립니다.**

**대조에서 멈추지 않습니다.** 관측 → 대조 → 판정 → 승인 → 생성 → 적용 → 되돌림이 한 바퀴로
이어집니다. 그 사이가 끊겨 있으면 데모에서 드러나야 합니다. 실제로 두 번 그랬습니다. v0.9.0 전에는
데모가 대조에서 멈춰 아무도 몰랐고, v0.16.0은 조치 종류를 고르지 않은 항목이 확정을 막게 됐는데
데모가 고르지 않아 `close`에서 끊긴 채 릴리스에 나갔습니다. 그리고 그 끊긴 데모를 다시 돌려서야
JVM 수집기의 결과 파일(`*.jsonl`)을 이 리포가 읽지 않고 있었다는 것이 드러났습니다.

**판정한 사람과 실행을 승인하는 사람이 다릅니다.** `pqcaton-decide close`가 내는 `/work/plan.json`은
`IN_REVIEW`이고 승인 칸이 비어 있습니다. 데모는 거버넌스 쪽 승인자(`governance-1`)가 자기 키를
만들어 등록하고 `pqcota-approve`로 `FINALIZED`로 올리는 것까지 보입니다. 판정자 표시(「데모 판정자」)는
판정 원장에 남고, 실행 승인 서명은 상류가 등록된 키로 검증합니다. 계획 id가 세션 id를 담으므로
`/work/judgments.jsonl`에서 그 세션의 판정을 되짚을 수 있습니다.

**`pay-app`의 JVM은 관측과 판정만 하고 계획에 넣지 않습니다.** JCA는 설정 변경만으로 하이브리드 그룹을 켤 수 없고, 이 관측만으로는 JVM에 어떤
조치가 필요한지 정할 수 없습니다. `web-gw→pay-app`의 X25519MLKEM768은 JVM이 아니라 같은 노드에서 도는 상류 데모의 Go 프로그램(`pqc-echo`)이 협상한
것입니다. 스크립트는 이 사유를 세션의 결론 칸에 남깁니다. **계획에 없다는 것이 전환을 마쳤다는 뜻은 아닙니다.** 근거 확인 · 배치 · 되돌림은 `pay-db`의
OpenSSL 조치로 보이고, 설정 조각이 놓였는지와 되돌린 뒤 지워졌는지를 확인합니다.

**계획에 조치가 없으면 데모는 실패합니다.** 데모가 채택한 정책 그대로면 `pay-db`의 OpenSSL 조치가 있는지까지 봅니다. 다른 정책을 활성화해 관리할
자산이 남지 않았을 때만 사유를 알리고 정상으로 끝납니다. `PQCATON_E2E_TRACE=1`은 정책과 상관없이 조치가 있어야 합니다.

Go가 없는 호스트에서는 `PQCATON_BIN_DIR=<dir>`로 미리 빌드한 `pqcaton-report`·`pqcaton-decide`를 줍니다.

**되짚기 사슬을 재는 전용 픽스처**가 따로 있습니다. `PQCATON_E2E_TRACE=1`을 주면 선언에서 자산을
전부 빼서, 정책이 관리 대상으로 남긴 관측이 모두 UNDECLARED가 됩니다. 그래야 **이 리포가 만든 계획으로**
승인 → 생성 → 레코드 → 실제 스냅샷 id까지 사슬이 한 바퀴 돕니다. **데모 서사가 아니라 검증용입니다.**
없는 자산을 지어내는 대신 선언만 비우며, 이는 선언을 아직 작성하지 않은 조직에서 실제로 생길 수
있는 상태입니다. 기본 실행은 현실적인 선언 그대로 돌아, 정책이 관리 대상에서 뺀 자산에는 조치를
세우지 않는다는 것을 보입니다.

### 자산 스코프 정책과 기록 저장소

정책은 적재할 때가 아니라 **읽을 때** 적용합니다(v0.44.0부터). `extend.sh`는 같은 Postgres에 pqcaton 기록 저장소(데이터베이스
`pqcaton`)를 만들고, 상류 데모가 쓴 정책 파일을 활성 정책으로 한 번 기록합니다. 그 뒤의 보고서 · 세션 · 확정에는 정책 파일을 주지
않습니다.

| 역할 | 데모에서 하는 일 |
|---|---|
| `pqcaton_owner` | 데이터베이스를 소유하고 `pqcaton-decide prepare-store`로 표를 만듭니다 |
| `pqcaton_app` | `activate-scope` · `pqcaton-report` · `open` · `close`를 돌립니다. 머지 표에 읽기와 추가 권한만 있습니다 |

### 이력의 세 역할

**이력은 세 역할로 나눕니다.** 상류 데모는 관리자 계정(`postgres`)으로 적재하므로 그 계정이 표를 소유합니다. `extend.sh`는
맨 앞(0/8)에서 이 이력을 이미 쓰던 설치로 보고, 운영자 안내서 9절 「기존 이력을 세 역할로 옮기기」를 그대로 밟습니다.

| 역할 | 데모에서 하는 일 |
|---|---|
| `pqcota_schema` | 표를 소유하고 `pqcota-inventory -init-schema` · `pqcota-records -init-schema`를 돌립니다 |
| `pqcota_ingest` | 판정 조직 적재, `extend.sh`의 생성 기록(`pqcota-provision --dsn`)을 `PQCOTA_AUTO_DDL=0`으로 합니다 |
| `pqcaton_ui` | `pqcaton-decide close`가 이 역할로 이력을 읽어 계획의 근거를 확인합니다(화면을 쓰면 화면도 이 역할로 읽습니다). 모든 표에 읽기 권한만 있습니다 |

`extend.sh`는 표가 모두 `pqcota_schema`의 것인지, `pqcota_ingest`가 표를 만들 수 없는지, `pqcaton_ui`가 어느 표에도 쓸 수 없는지를
확인합니다. `pqcota_ingest`가 `PQCOTA_AUTO_DDL=0` 없이 적재하면 거절된다는 것도 확인합니다. 비밀번호는 실행마다 새로 만들어
`pqcota-ctl`의 `~/.pgpass`(0600)에만 두므로 연결 정보에는 비밀이 없습니다.

**판정 조직에는 정책 없이 따로 적재합니다.** 상류 데모의 `demo.sh`는 자산 스코프를 보이려고 기본 조직에 정책으로 걸러 적재합니다.
계획의 근거는 정책 없이 적재한 스냅샷을 가리키므로, `extend.sh`는 같은 결과를 판정 조직(`demo-corp`)에 `-scope-assets` 없이
적재합니다. 확정할 때의 근거 확인과 생성(`pqcota-provision`)은 모두 판정 조직의 이력을 봅니다.

## 요구 사항
- **pqcota 리포 체크아웃**: 선언을 그쪽 `topology.yaml`에서 만듭니다. 형제 디렉터리
  (`../pqcota`)에 두거나 `PQCOTA_DIR=/경로`로 알려 줍니다.
- **pqcota는 v0.30.0으로 받습니다.** 상류 데모는 다섯 리포를 나란히 받아 한 이미지로 묶으므로, 다섯 리포를
  모두 같은 태그로 이 리포 옆에 받습니다. 다른 판을 받으면 상류가 다른 규칙 묶음으로 이력을 쌓아, 이 리포가
  만든 계획의 근거를 상류 이력에서 찾지 못할 수 있습니다. pqcaton 판마다 함께 쓰는 판은
  [판별 표](../docs/compatibility.ko.md)에 있습니다.

  ```bash
  for r in pqcota pqcota-common pqcota-inventory pqcota-discovery pqcota-provisioning; do git clone --branch v0.30.0 https://github.com/randyinthedev-hash/$r; done
  ```
- 실행 중인 pqcota 디스커버리 데모(위 1단계).
- 이 기계의 **Docker**: 상류 데모가 노드 · 제어 컨테이너 · 데이터베이스를 Docker로 띄웁니다.
- 빌드 기계에는 **Go**와 **python3**만 있으면 됩니다. pqcota v0.5.0부터 모듈 경로가 리포 주소와 같아져
  `go build`가 계약을 스스로 받아옵니다. 형제 체크아웃도 `replace`도 필요 없습니다.
- **Graphviz(`dot`)는 이 기계에 없어도 됩니다.** 토폴로지 SVG는 `pqcota-ctl` 컨테이너 안에서
  그립니다. 없으면 DOT 원문만 회수하고 나머지는 그대로 됩니다
  ([데모로 써 보기](../README.ko.md#데모로-써-보기)).

## 바꿔 보기

| 무엇을 바꾸나 | 어디를 고치나 |
|---|---|
| **환경**: 노드·망·버전·provider | pqcota의 `demo/topology/topology.yaml`. 고친 뒤 `up.sh`부터 다시 |
| **선언 규칙**: 무엇을 선언하고 무엇을 뺄지 | [`scripts/declare.py`](scripts/declare.py)의 `ASSETS`·`DECLARED_PROTOS` |

예를 들어 `DECLARED_PROTOS`에 `ssh`를 넣으면 UNDECLARED가 사라지고 전부 CONFIRMED가 됩니다.
**선언이 완벽한 조직**이 어떻게 보이는지가 그것입니다.
