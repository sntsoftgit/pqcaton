[English](journey.md) · 한국어

# 여정

[개요](../README.ko.md) · [릴리스 노트](../RELEASE_NOTES.ko.md) · **여정** · [설계](developers.ko.md) · [검증 기준](testcases.ko.md) · [데모](../demo/README.ko.md) · [구조 그림](../README.ko.md#한-그림으로)

이 문서는 관측부터 확정까지를 **처음부터 끝까지** 따라갑니다. **명령을 어떤 차례로 돌리고
무엇을 넣는지도 여기 있습니다.** 왜 그렇게 만들었는지는 [설계](developers.ko.md)에 있습니다.

**이 문서는 직접 설치를 따라갑니다.** 관측도 대조도 판정도 전부 고객 인프라 안에서
끝납니다. 밖으로 보낼 것도, 밖에서 받을 것도 없습니다.

> **호스팅으로 쓰면 다릅니다.** 관측 결과가 고객망을 나와 컨트롤 플레인으로 올라가고, 그것을
> 내보내는 자리가 [`saas/runner`](../saas/runner/README.md)입니다. 무엇을 보내고 무엇을 보내지
> 않는지가 그 문서에 표로 있습니다.

> **§ 표기**: 별도 언급이 없으면 pqcota
> [규정서(v0.9.1)](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/docs/regulation.md)의 절 번호입니다.
> 구조 그림은 [docs/index.html](index.html)에 있습니다.

---

## 한눈에

**pqcota의 여정 그대로입니다.** 그림의 번호와 상자는 그쪽
[여정](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/journey.md)의 것이라
**아래 이 문서의 절 번호와 다릅니다.** 이 리포가 더하는 것은 **굵은 상자 하나**입니다.

```mermaid
flowchart TB
    A["0 · 운영 방식 선택"] --> B

    subgraph inside["자기 인프라"]
      B["1 · 준비"] --> C["2 · 접근 준비<br/>(여러 노드일 때만)"]
      C --> D["3 · 관측"]
      D --> E["4 · 적재"]
      W["3′ · 위임 수신<br/>CI가 만든 CycloneDX"] --> E
      E --> F["5 · 조회"]
      F -->|"손으로 쓴 계획"| G["6 · 확정 계획"]
      G --> H["7 · 생성"]
      H --> I["8 · 적용 · 되돌림"]
      I --> J["9 · 계속"]

      E --> K["pqcaton<br/>선언 대비 3-상태 · 리뷰 큐 · 확정"]
      K -->|"FinalizedPlan"| G
    end

    J -.->|"재관측 · 변화 diff"| D
    D -.->|"한 노드를 그 자리에서"| F
    J -.->|"근거가 바뀐 판정만"| K

    classDef us stroke:#2f9e94,stroke-width:2.5px;
    class K us;
```

**6번이 이 리포가 들어오는 자리입니다.** pqcota는 확정 계획을 **입력으로만** 받습니다.
*무엇을 언제 바꿀지는 그 도구가 정하지 않고*, 손으로 쓴 계획으로도 끝까지 진행됩니다.
굵은 상자가 그 자리를 채웁니다.

| | |
|---|---|
| **`4 → pqcaton`** | 이 리포는 pqcota가 쌓은 것을 **읽습니다.** 관측을 다시 하지 않습니다. pqcota 이력에 쓰는 명령은 잃은 이력을 복원하는 [`restore-history`](#pqcota-이력을-잃었을-때) 하나입니다 |
| **`손으로 쓴 계획`** | pqcaton이 없어도 파이프라인은 끊기지 않습니다. **없으면 사람이 매번 씁니다** |
| **`9 ⇢ pqcaton`** | 재관측은 3번으로, **근거가 바뀐 판정만** 리뷰 큐로 갑니다. 돌아오는 경로가 둘로 나뉩니다 |

굵은 상자 안은 이 문서의 [2](#2-선언-조직이-이렇게-알고-있다고-적은-것)·[4](#4-대조-3-상태)·[5](#5-리뷰--확정)절입니다.

### 명령과 화면이 하는 일

이 리포의 명령들이 **어떤 차례로 돌고, 무엇을 넣으면 무엇이 나오는지**입니다. 각 단계를
왜 그렇게 만들었는지는 [설계](developers.ko.md)에 있습니다.

```mermaid
flowchart TB
  subgraph P["pqcota — 관측"]
    COL["collector<br/>대상 노드에서 실행"]
    ING["pqcota-ingest"]
    PRV["pqcota-provision"]
  end

  subgraph C["pqcaton — 대조·판정·확정"]
    DECL["① 선언<br/>declaration.json"]
    SCOPE["② 자산 스코프<br/>pqcaton-scope open → close"]
    REP["③ 대조<br/>pqcaton-report"]
    ACT["정책 활성화<br/>pqcaton-decide activate-scope"]
    DEC["④ 판정<br/>pqcaton-decide open -results"]
    FIN["⑤ 확정<br/>pqcaton-decide close"]
  end

  DECL --> SCOPE
  SCOPE -->|"asset-scope.csv"| ACT
  ACT -->|"읽을 때 적용"| REP
  COL -->|"results/*.json"| ING
  ING --> REP
  DECL --> REP
  REP -->|"같은 계산"| DEC
  DEC -->|"session.json<br/>사람이 채운다"| FIN
  FIN -->|"plan.json"| PRV
  FIN -->|"judgments.jsonl"| LED["판정 원장<br/>append-only"]
```

| 명령 | 하는 일 | 입력 | 출력 |
|---|---|---|---|
| [`pqcaton-scope open`](../inventory/cmd/pqcaton-scope) | 계층을 겹쳐 **바뀐 규칙만** 승인 대상으로 올립니다 | 계층 CSV 여럿 · `-base` 현재 정책 | 스코프 세션(바뀐 규칙만) |
| `pqcaton-scope close` | 승인을 확인하고 **정책을 배포 형태로** 만듭니다 | 사람이 채운 스코프 세션 | **`asset-scope.csv`** · 판정 원장 |
| `pqcaton-decide activate-scope` | 확정한 정책을 **활성 정책**으로 기록합니다. 대조와 판정이 읽을 때 적용합니다(v0.44.0부터) | `asset-scope.csv` · 확정한 스코프 세션 | 기록 저장소의 활성화 기록 |
| `pqcaton-scope review` | 빼 둔 자산과 뺀 규칙을 **이름으로** 알리고, 유효한 승인이 없는 것의 목록을 냅니다. 리뷰 큐에 넣거나 파일에 쓰지 않습니다 | 정책 CSV · 관측 결과 · 스코프 확정이 쓴 판정 원장(`-judgments`) | 다시 볼 제외분(승인 없음 · 만료 · 철회 · 확인할 수 없음) |
| [`pqcaton-report`](../inventory/cmd/pqcaton-report) | 여러 노드의 관측을 선언과 **대조해 보여 줍니다** | 관측 결과 · 선언 | 콘솔 리포트 · 토폴로지 DOT |
| [`pqcaton-decide open`](../inventory/cmd/pqcaton-decide) | 대조 결과에서 **사람이 판정할 것만** 골라 냅니다 | 선언 · **관측 결과**(`-results`) | 리뷰 세션(판정 대상) |
| `pqcaton-decide open` *(지름길)* | **명령을 실행한 그 기계 자신**을 스캔해 같은 일을 합니다 | 선언 CSV | 리뷰 세션 |
| `pqcaton-decide close` | **확정 관문**입니다. 결론과 서명이 다 있어야 계획이 나갑니다 | 사람이 채운 리뷰 세션 | **`plan.json`**(계약 형식) · 판정 원장 |
| `pqcaton-decide delta` | 재관측 뒤 **근거가 바뀐 판정만** 골라 냅니다 | 판정 원장 · 지금 관측 | 근거가 바뀐 판정만 |
| [`pqcaton-ui`](https://github.com/sntsoftgit/pqcaton/tree/v0.33.0/inventory/cmd/pqcaton-ui) | 위 전부를 **화면에서** 다룹니다. 선언과 스코프 규칙을 고치고, 대조를 보고, 판정·확정하고, 인벤토리를 찾아봅니다. **세션도 화면이 엽니다** | 선언 · 관측 결과 · 계층 CSV · 판정 원장 | 같은 파일에 씁니다. **같은 관문입니다** |

**사람이 하는 자리는 두 곳뿐입니다.** 스코프 세션과 리뷰 세션을 채우는 일입니다. 나머지 자리에서는
앞 명령이 남긴 파일이 다음 명령의 입력이 됩니다. 그 파일들이 곧 감사 기록입니다.

> 위 그림은 **명령 사용 절차**입니다. 화면(`pqcaton-ui`)은 같은 다섯 단계를 같은 파일과
> 같은 관문으로 지납니다. 입력 파일만 주면 세션까지 화면이 만듭니다. 왜 그렇게 했는지는
> [설계 「세션은 입력 파일에서 나옵니다」](developers.ko.md)에 있습니다. **명령의 출력은 영어이고,
> 화면에 쓸 말은 한국어와 English 중에서 고릅니다**([CONTRIBUTING 「어느 말로 쓰나」](../CONTRIBUTING.ko.md#어느-말로-쓰나)).

**화면은 사용자가 준 파일만 엽니다.** 세션 파일이 없어도 됩니다. 아래 항목을 주면 화면이 세션까지
만듭니다. 왜 그렇게 했는지는 [설계 §0](developers.ko.md)에 있습니다.

| 화면 단계 카드 | 무엇에서 나오나 | 화면에 무엇을 주면 되나 |
|---|---|---|
| 대상 노드와 기대 상태(카드 없음. 01 관측의 첫 구역에서 엽니다) | 사람이 처음 씁니다(데모는 `declare.py`) | `-decl declaration.json` |
| 암호 자산 스코프(카드 없음. 02 대조의 「자산 스코프」 구역에서 「규칙 고치기」로 엽니다. 선언이 없어 02가 열리지 않으면 01의 줄로, 선언도 작업 폴더도 없으면 위쪽 링크로 엽니다) | **계층 CSV**를 `-base`와 맞대 **바뀐 규칙만** | `-layers corp.csv,prod.csv -base asset-scope.csv` |
| 01 관측 | 관측할 노드의 접근 정보(`hosts.csv`)를 화면에서 적고 관측을 실행합니다 | 작업 폴더 모드에서만 열립니다 |
| 02 대조 | 만들 것이 없습니다. 결과 디렉터리를 읽습니다 | `-results <디렉터리>` |
| 03 판정(리뷰 큐) | **선언 + 관측 결과** | `-decl`과 `-results` |
| 04 프로비저닝 | 03에서 확정한 `plan.json` | `-plan`(기본 `plan.json`)과 `-approval-key` |
| 인벤토리·판정 이력 | 만들 것이 없습니다. 지금 있는 파일을 읽습니다 | `-results` · `-judgments` · `-scope-out` |

---

## 0. 시작하기 전에

**전부 고객 인프라 안에서 돕니다.** 관측 결과는 고객이 모아 둔 자리에 그대로 있고, 대조와
판정·확정은 그 옆에서 파일로 남습니다. 명령과 화면이 그 파일들을 읽고 씁니다. 밖으로
내보내는 자리가 없습니다.

**프로덕션 관리 노드 3대까지 기간 제한 없이 무료입니다.** [BUSL-1.1](../LICENSE)의 Additional Use
Grant이고, 평가·개발·테스트는 규모 제한도 없습니다([라이선스 안내](licensing.ko.md)).

### 보안팀이 먼저 묻는 것

| 질문 | 답 |
|---|---|
| 무엇이 대상 노드에 남나 | **정상적으로 끝나면 아무것도 남지 않습니다.** collector를 밀어 넣고 실행하고 결과를 가져온 뒤 지웁니다. 에이전트도 데몬도 없습니다. 실행이 중간에 끊기면 정리를 한 번 더 돌리지만, 그 정리마저 닿지 못한 노드에는 스테이징 폴더가 남을 수 있고 로그가 그 노드를 적습니다 |
| 접속 정보는 어디에 | pqcota 인벤토리에는 담을 자리가 **타입에 아예 없습니다**(`MachineEndpoint`). pqcaton 화면(01 관측)을 쓰면 작업 폴더의 `hosts.csv`(소유자 전용)에 남고, 비밀번호를 적었다면 그 파일과 백업에도 남습니다. 실행용 인벤토리는 실행하는 동안에만 있습니다 |
| 파일 원문·패킷 페이로드는 | 보내지 않습니다. 핸드셰이크의 협상 그룹만 봅니다. 복호화하지 않습니다 |
| 관측하지 못한 것은 | **못 봤다고 적습니다.** 완전성 맵이 그 자리입니다. 아무 표시 없이 빠지면 *"그 노드엔 없다"*로 읽힙니다 |

---

## 1. 준비: pqcota 1

필요한 것은 셋입니다.

| | |
|---|---|
| **pqcota** | 관측 도구. [pqcota 리포](https://github.com/randyinthedev-hash/pqcota)를 체크아웃합니다. 이 리포는 그 공개 모듈을 Go 패키지로 가져다 씁니다 |
| **Go** | 두 리포를 빌드합니다. `make`가 라이선스 · 문구 · 문체 · 케이스 · 서식 관문 → 빌드 → 테스트를 차례로 실행합니다 |
| **Ansible** | collector 반입·실행·회수를 pqcota의 참조 플레이북이 합니다. **자체 원격 실행 엔진을 두지 않습니다** |

> **여러 노드를 대조하려면 pqcota의 관측이 있어야 합니다.** 이 리포만으로 되는 것은 명령을 실행한 기계 하나를 스캔하는
> [체험](#명령으로-한-바퀴)까지입니다. 반대쪽은 제약이 없습니다. **pqcota만으로도 전 과정을 끝낼 수 있습니다.**

---

## 2. 선언: 조직이 「이렇게 알고 있다」고 적은 것

**대조는 맞댈 것이 둘이어야 합니다.** 한쪽은 관측이고 도구가 만듭니다. 다른 한쪽이
선언이고, 그것은 조직이 적습니다. CMDB에서 뽑아도 되고, 없으면 손으로 적어도 됩니다.

맞대면 두 가지가 드러납니다. **선언에 없는데 관측된 것**(`UNDECLARED`)과 **선언에 있는데
관측되지 않은 것**(`UNOBSERVED`)입니다. 그 둘을 사람이 판정하는 것이 이
리포가 하는 일입니다. 세 상태는 [4절](#4-대조-3-상태)에 있습니다.

선언은 파일 하나입니다.

```
declaration.json     scope · nodes · assets · edges
```

| | 무엇을 적나 |
|---|---|
| **`scope`** | 어느 노드를 볼 것인가(§1.4). 여기 없는 노드의 결과가 결과 폴더에 있으면 버리지 않고 `UNDECLARED`로 대조하며, 필수 판정에 오릅니다 |
| **`nodes`** | 노드↔IP. 관측에 기록된 IP를 이 이름과 잇는 근거입니다(§1.4) |
| **`assets`** | 그 노드에서 쓴다고 아는 암호 런타임·컴포넌트 |
| **`edges`** | 그 노드가 어디와 어떻게 통신한다고 아는가 |

**선언이 비어 있어도 됩니다.** 그러면 전부 `UNDECLARED`로 나옵니다. 「우리가 아는 것이 하나도
없었다」가 첫 리포트입니다.

### 「무엇을 볼 것인가」가 두 층입니다

말이 겹치기 쉬운 자리라 적어 둡니다. 둘 다 관측 범위를 정하지만 **층이 다릅니다.**

| | 무엇을 정하나 | 어디에 | 화면에서 |
|---|---|---|---|
| **관리 대상 노드** | **어느 노드**를 볼 것인가 | 선언의 `scope`(노드 이름 목록) | 01 관측의 「대상 노드와 기대 상태」 |
| **자산 스코프** | 그 노드 **안에서 무엇**을 계속 볼 것인가 | 정책 CSV(glob 규칙) | 02 대조의 「자산 스코프」 구역 → 「규칙 고치기」 |

노드를 등재해도 그 안에서 관측되는 것이 전부 관리 대상은 아닙니다. 시스템 기본 라이브러리나
패키지 매니저가 딸려 넣은 런타임이 섞이면 인벤토리가 잡음에 묻힙니다([설계 §1.6](developers.ko.md#16-자산-스코프-거버넌스)). 그래서 층이 둘입니다.

> 코드와 이 문서는 pqcota의 `scope.AssetPolicy`를 따라 **「자산 스코프」**라고 씁니다.
> 화면은 무엇의 스코프인지가 드러나게 **「암호 자산 스코프」**로 적고, 선언 안의 노드
> 목록은 **「관리 대상 노드」**로 불러 겹치지 않게 합니다.

---

## 3. 관측 · 적재: pqcota 2·3·3′·4·5

pqcota의 참조 플레이북이 대상 노드에 collector를 반입·실행·회수합니다.

```bash
ansible-playbook -i inventory.ini discovery/ansible/discover.yml
```

| collector | 무엇을 보나 |
|---|---|
| **openssl** | 어떤 암호 라이브러리·알고리즘이 실제로 쓰이는가 |
| **jvm** | JCA provider 구성 |
| **cng** | Windows CNG에 등록된 provider와 알고리즘 (상류 v0.6.0) |
| **network** | 핸드셰이크에서 **협상된 키교환 그룹**입니다. 여기서 양자내성 등급이 나옵니다 |

산출은 `results/*.json`(`CollectionResult`)입니다. **관측하지 못한 것도 함께 나옵니다.**
완전성 맵이 「원리상 못 봄」과 「실제 없음」을 구분해 둡니다.

### 그림의 나머지 상자들

「한눈에」 그림의 상자는 굵은 것 하나만 빼고 전부 pqcota 여정의 것입니다. **이 문서는 그것을 다시
설명하지 않습니다.** 어디로 가서 읽을지만 적어 둡니다.

| 상자 | 무엇 | 어디에 |
|---|---|---|
| **접근 준비**(pqcota 2) | 접속 정보 CSV 하나에서 Ansible 인벤토리와 노드 표가 나옵니다. **여러 노드를 훑을 때만** 필요합니다 | pqcota 여정 §2 |
| **위임 수신**(pqcota 3′) | CI가 만든 CycloneDX를 관측 대신 받습니다. 빌드 시점의 자산은 런타임에서 안 보이는 것이 있습니다 | pqcota 여정 §3′ |
| **적재**(pqcota 4) | `pqcota-ingest`가 결과를 히스토리에 쌓습니다. **이 리포가 읽는 것이 이 저장소입니다** | pqcota 여정 §4 |
| **조회**(pqcota 5) | `pqcota-inventory`가 최신·이력·diff를 보여 줍니다. 사람이 눈으로 보는 자리이고 **대조와는 다른 일**입니다 | pqcota 여정 §5 |

**한 노드만 보려면 접근 준비와 적재를 건너뜁니다**(그림의 `관측 → 조회` 점선). 그때는 이 리포도
필요 없습니다. 대조할 선언이 없고, 화면 출력에서 끝납니다.

### 두 갈래: 주경로와 지름길

| | 관측을 어디서 | 언제 쓰나 |
|---|---|---|
| **주경로** | pqcota가 여러 노드에서 모은 `results/` | 실제 운영. `pqcaton-decide open -results` |
| **지름길** | **명령을 실행한 그 기계 자신**(`/proc`) | 체험. `pqcaton-decide open decl.csv` |

**지름길은 대상을 고르지 못합니다.** 원격 접속도 노드 선택도 없이 자기가 실행된 기계의 `/proc`
하나만 읽습니다. 다른 노드를 관측하려면 pqcota의 collector를 그 노드에서 돌려야 합니다.
그래서 두 가지가 따라옵니다.

- **Linux에서만** 됩니다. `/proc`이 없으면 명령이 중단됩니다.
- 노드 이름은 결과에 붙이는 **이름표일 뿐**입니다. `pqcaton-decide open decl.csv web-gw`는
  `web-gw`를 관측하지 않고 **이 기계를 관측해 `web-gw`라고 적습니다.** 이름이 맞으면 선언과 대조까지
  되어 **다른 기계의 관측으로 CONFIRMED가 나옵니다.** 그래서 다른 이름을 주면 경고합니다.

---

## 4. 대조: 3-상태

관측과 선언을 맞대는 자리가 **이 리포**입니다.

```bash
pqcaton-report <results-dir> <declaration.json> [topology.dot]
```

| 상태 | 정의 | 등급 | 뜻 |
|---|---|---|---|
| **CONFIRMED** | 선언 ∩ 관측 | AUTO | 신뢰도 최상 |
| **UNDECLARED** | 관측만 | AUTO | **조직이 모르는 통신**입니다. 이 도구가 주는 첫 번째 쓸모입니다 |
| **UNOBSERVED** | 선언만 | **MANUAL** | 실재하는데 못 본 것인지, 이미 없어진 것인지 사람만 압니다. **기계가 확정하지 않습니다** |

신뢰도(`confidence`)는 지금 **대조 상태와 `evidence_strength`** 둘로 정해집니다([설계 §1.2](developers.ko.md#12-confidence-스코어링-35)).
`inferred-low`는 값을 크게 낮춥니다. **약한 근거가 높은 신뢰도로 올라가지 못하게** 막는 자리입니다. 관측 빈도 · 기간 · 선언
신선도 · 소스 일치도는 아직 넣지 않았고, 향후 설계입니다.

산출은 둘입니다: **3-상태 뷰**와 **거버넌스 토폴로지**(DOT). 토폴로지는 색으로 양자내성
등급을, 선으로 대조 상태를 나타냅니다. 등급이 다른 협상이 섞인 엣지는 나란한 선이고 그룹을 모두 적습니다. 정직성 규정을 그래프 문법으로 강제합니다([인벤토리 설계 §6.2](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/inventory/design.md)).

---

## 5. 리뷰 · 확정

**대조 엔진은 정답을 주지 않습니다.** 판정 대상을 구조화해 사람에게 넘깁니다(§3.1).

### 사람이 하는 일: 판정 · 승인 · 확정

셋은 서로 다른 일입니다. 화면과 명령이 같은 말을 씁니다.

| | 무엇 | 없으면 |
|---|---|---|
| **판정** | 대상 하나(또는 정책·계층 하나)에 **결론**을 다는 것 | 필수 항목이 남아 확정되지 않습니다 |
| **승인** | **승인자와 서명**을 채우는 것. 누가 책임지는가 | 승인자나 서명이 비어 확정되지 않습니다 |
| **확정** | 관문을 지나 **산출물이 나가는 것**(계획·정책) | 판정과 승인이 다 있어도 이 단계를 밟아야 나갑니다 |

```bash
pqcaton-decide open declaration.json -results results/ -org acme > session.json
#  … 사람이 정책별 결론 · 승인자 · 서명을 채운다
pqcaton-decide close session.json -o plan.json -judgments j.jsonl -org acme
pqcaton-decide delta j.jsonl declaration.json -results results/ -org acme   # 근거가 바뀐 것만
```

**파일 왕복인 것이 요점입니다.** 대화형으로 물으면 무엇을 근거로 무엇을 정했는지가 화면에서
사라집니다. 편집한 파일이 그대로 감사 기록입니다.

| 리뷰 큐 | |
|---|---|
| **자동통과 후보** | CONFIRMED이고 신뢰도 0.8 이상 → 일괄 승인 묶음. **승인은 사람이 합니다** |
| **필수 판정** | UNDECLARED(최우선) · UNOBSERVED 전부 · 관리 여부를 확인할 수 없는 CONFIRMED |
| **선택 판정** | 신뢰도 0.8 미만인 CONFIRMED. 큐에 오르지만 판정하지 않아도 확정됩니다 |
| 우선순위 | 상태로 정한 고정값입니다(3 · 2 · 1). 위험도 × 영향 범위 × 데이터민감도는 향후 설계입니다 |

**판정 큐에는 암호 자산만 오릅니다.** 통신(엣지)의 대조 결과는 보고서와 토폴로지에서 봅니다.

```mermaid
stateDiagram-v2
    [*] --> draft
    draft --> in_review: 리뷰 큐에 올림
    in_review --> finalized: 전 필수항목 판정 + 승인 서명
    finalized --> [*]
```

**리뷰 단위는 정책이 기본입니다**(§3.4). 같은 정책으로 묶인 동종 자산은 일괄로 판정하고, 예외인 자산만 항목마다 결론을
답니다. **수천 대를 한 건씩 보는 리뷰는 끝나지 않습니다.** 정책 예외나 고위험 통신을 엣지마다 판정하는 것은 향후 설계입니다.

판정은 **대조 상태가 아니라 사람의 결론**이라, 재수집으로 관측이 바뀌어도 대상에 붙어 남습니다.
`BasisHash`가 근거를 추적하고, **근거가 실질적으로 바뀌면 그 판정만** 재검토 플래그를 답니다.
`delta`가 그것을 골라 줍니다. 관측이 그대로면 몇 번을 돌려도 다시 볼 것이 없다고 알려 줍니다.

---

## 6. 생성 · 적용 · 되돌림: pqcota 6·7·8

여기서부터 다시 pqcota입니다(그쪽 여정 6·7·8). 이 리포가 넘기는 것은 **`FinalizedPlan` 하나**입니다.

```
5 · 확정 ──▶ FinalizedPlan ──▶ pqcota-provision ──▶ ansible-playbook
```

**finalized 전에는 적용이 돌지 않습니다.** 이것이 이 제품에서 반드시 거쳐야 하는 관문입니다(§3.7).
링·도메인 단위 부분 확정은 허용합니다. 전부 확정될 때까지 아무것도 못 하면 큰 조직에서
영영 시작하지 못합니다.

적용 전 상태 캡처와 실행 기록은 pqcota가 남깁니다(`pqcota_provisioning_record`). 되돌릴 근거가
거기 있습니다.

> **적용은 두 번 돌리면 안 되는 유일한 단계입니다.** 관측과 대조는 몇 번을 돌려도 대상이
> 바뀌지 않지만, 적용은 대상을 바꿉니다. 두 번째 `before` 캡처는 **이미 바뀐 상태**를 찍어 되돌릴
> 근거가 망가집니다.

---

## 7. 계속: pqcota 9

도입이 끝나도 같은 과정이 되풀이됩니다.

| | |
|---|---|
| **재관측 → 델타 리뷰**(`pqcaton-decide delta`) | 근거가 바뀐 판정만 다시 봅니다. **전면 재리뷰가 아닙니다** |
| **오래된 판정 만료** | **자산 스코프의 제외 승인에만 유효기간이 있습니다**(`pqcaton-scope review`, 기본 180일). 자산의 판정은 시간이 지나도 저절로 만료되지 않고, `delta`는 근거가 바뀐 것만 고릅니다. 판정의 주기 재확인은 향후 설계입니다 |
| **제외분 재검토**(`pqcaton-scope review`) | "이 자산은 안 본다"는 제외는 영구 면제가 아닙니다. 주기적으로 돌려 **제외한 자산 가운데 유효한 승인이 없는 것**의 목록을 받습니다. 목록을 낼 뿐 리뷰 큐에 넣지 않습니다([제외 승인을 다시 보기](#제외-승인을-다시-보기)) |
| **판정 이력** | 누가·언제·무엇을 근거로 정했는지가 append-only로 남습니다. 사고 뒤에 답해야 하는 것이 이것입니다 |

---

## 명령으로 한 바퀴

화면도 pqcota도 없이, 지름길은 **이 기계 자신**(`/proc`, 리눅스)을 스캔해 `pqcaton-decide`로 열기 → 판정 → 확정 → 변화 보기를
한 바퀴 돕니다. 단계를 보기 위한 것이고, 실제 관측은 pqcota의 `results/`로 합니다(`pqcaton-decide open -results`).
`go build -o bin/ ./inventory/cmd/...` 뒤에 리포 폴더에서 실행합니다.

```bash
umask 022
printf 'node,runtime,component\nlocal,openssl,libssl\nlocal,jca,jca-provider-chain\n' > decl.csv
./bin/pqcaton-decide open decl.csv local -org acme > session.json
```

`umask 022`가 필요한 까닭은 `close`가 다른 사용자가 쓸 수 있는 세션 파일을 거절하기 때문입니다(Ubuntu의 기본 umask 002로는
0664가 됩니다). `open`과 `close` 사이에 사람이 `session.json`을 채웁니다. `policy_decisions` 아래에 정책마다 결론을 하나씩 적고,
`reviewer`와 `signature`를 적습니다. 둘 다 필수이고 공백만 적으면 빈 것으로 봅니다. 필수 항목이 모두 판정되기 전에도, 승인자나
서명이 비어 있어도 `close`가 거절하고 무엇이 남았는지 알려 줍니다. 체험할
때는 이렇게 채울 수 있습니다.

```bash
python3 - <<'PY'
import json
s = json.load(open("session.json"))
s["reviewer"] = s["signature"] = "me"
for p in s["policy_decisions"]:
    s["policy_decisions"][p] = "trial run: keep as is"
json.dump(s, open("session.json", "w"), indent=2)
PY
./bin/pqcaton-decide close session.json -o plan.json -judgments judgments.jsonl -org acme
./bin/pqcaton-decide delta judgments.jsonl decl.csv local -org acme
```

`close`는 판정을 `judgments.jsonl`에 덧붙이고 `plan.json`(`IN_REVIEW`)을 씁니다. `delta`는 그 뒤로 바뀐 것만 보입니다. 계획의
승인과 생성에는 pqcota(`pqcota-approve` · `pqcota-provision`)가 필요하고, 데모가 그것까지 돕니다.

### 머지로 한 바퀴(v0.35.0부터)

여러 번 나눠 관측한 노드를 한 번에 판정하려면, pqcota 이력에 쌓인 관측을 pqcaton 기록 저장소로 흡수해 노드 · 수집기별 최신 결과
(JVM은 배포본 키별 최신 결과)를 합친 **머지**를 씁니다. 새 OpenSSL 관측이 이전 JVM 관측을 대신하지 않습니다. 두 저장소의 연결 정보를 `PQCOTA_DSN`(pqcota 이력)과 `PQCATON_DSN`(pqcaton 기록 저장소)에 둡니다
([환경 변수](environment-variables.ko.md)). `open`과 `close` 사이에 판정을 채우는 일은 위와 같습니다.

```bash
./bin/pqcaton-decide activate-scope -adopt scope-assets.csv -operator kim -org acme   # 조직마다 한 번. 정책이 없으면 -adopt-none
./bin/pqcaton-decide absorb declaration.json -org acme
./bin/pqcaton-report -merged -org acme declaration.json
./bin/pqcaton-decide open declaration.json -merged -org acme > session.json
./bin/pqcaton-decide rereview session.json -decl declaration.json -org acme
./bin/pqcaton-decide close session.json -decl declaration.json -o plan.json -judgments judgments.jsonl -org acme
./bin/pqcaton-decide delta judgments.jsonl declaration.json -merged -org acme
```

- **`absorb`:** 선언에 이어지는 노드의 관측을 흡수합니다. v0.44.0부터는 자산 스코프 정책을 적용하지 않고 모든 자산을 기록하므로 정책
  파일이 필요 없습니다. 규칙 판이 지금과 다른 관측은 기록으로만 남고 검출을 만들지 않습니다. 출처 없이 적재된 옛 관측(상류
  v0.21.0 전)은 스냅샷에 남은 자산과 통신을 「확인 불가」 근거로 보존합니다. 노드마다 새로 흡수한 수 · 이미 흡수된 수 · 재현하지 못한 수와 그 이유를 적습니다.
- **자산 스코프 정책:** 보고서 · 세션 · 확정은 머지를 읽을 때 기록 저장소에 적힌 **활성 정책**을 적용합니다(v0.44.0부터). 첫 정책은
  `activate-scope -adopt`로 적습니다. 그 전에는 이 명령들이 멈추고, 흡수는 됩니다. 정책을 바꿔도 다시 적재하거나 흡수하지
  않습니다([자산 스코프 정책 바꾸기](#자산-스코프-정책-바꾸기)).
- 이 명령들에 정책 파일(`-scope-assets`, 보고서는 `PQCATON_SCOPE_ASSETS`)을 주어도 그 파일이 정책을 고르지는 않습니다. 활성 정책과
  같은지만 확인하고, 다르면 멈춥니다.
- **`pqcaton-report -merged`:** 머지를 읽기만 하고 흡수하지 않습니다.
- **`open -merged`:** 세션에 머지 버전 · 선언 지문 · 처리 조건 · 대상 노드를 남깁니다. `-results`나 이 기계의 이름표와 함께 주면
  거절합니다.
- **`rereview`:** 머지나 활성 정책이 바뀐 뒤 같은 세션을 다시 대조합니다. 근거가 같은 항목만 결론을 남기고, 무엇이든 바뀌면 서명을
  지웁니다. 정책이 바뀌었으면 항목이 모두 그대로여도 서명을 지웁니다. 결과 폴더로 연 세션에는 `-results <결과 폴더>`를 함께
  줍니다(v0.44.0부터).
- **`close`:** 머지 세션은 `-decl`과 `-o`가 있어야 하고, 머지를 다시 만들어 세션과 같을 때만 확정합니다. 다르면 `rereview`와 `absorb`
  가운데 무엇을 먼저 할지 알려 줍니다. 근거가 하나도 없거나, 근거를 같은 내용으로 담은 pqcota 스냅샷이 없는 계획 항목은
  `no-snapshot`으로 거절합니다.
- **`delta -merged`:** 머지 세션에서 확정한 판정은 `-merged`로 견줍니다. 판정 원장은 판정마다 근거를 센 계산식을 남기므로, 입력이
  다르면 올바른 입력을 알리며 멈춥니다.

#### 결과 폴더 세션과 정책(v0.44.0부터)

- `PQCATON_DSN`이 있으면 결과 폴더의 세션과 보고서, 이 기계를 스캔한 세션도 활성 정책을 씁니다. 없으면 `-scope-assets` 파일을 쓰고,
  보고서가 그 사실을 적습니다.
- 활성 정책으로 확정할 때는 `-o`가 있어야 합니다. 기록 저장소의 확정 기록이 영수증과 짝을 이루기 때문입니다. 활성 정책으로 판정한
  세션은 `PQCATON_DSN` 없이 확정하거나 다시 검토하거나 새 회차로 넘기지 못합니다. 같은 정책 파일을 주어도 그렇습니다.
- `close` · `rereview` · `scope-status` · `delta`는 세션을 연 조직을 쓰므로 `-org`를 생략할 수 있습니다. 다른 조직을 주면 거절합니다.
  v0.43.0까지는 `-org` 없이 확정하면 판정을 `local`로 적었습니다. 그런 원장이 있으면 다른 조직의 다음 확정에는 `-judgments`로 새 파일을
  줍니다. 그 원장을 `delta`로 견줄 때는 `-legacy-local-ledger`를 붙입니다. 실제 `local` 조직의 원장과 구분되지 않으므로, 앞 판이 그렇게
  적은 원장이 확실할 때만 씁니다.
- 결과를 pqcota에 적재할 때는 `-scope-assets`를 **주지 않습니다**. 계획은 그렇게 적재한 스냅샷을 가리킵니다. `PQCOTA_DSN`이 있으면
  결과 폴더로 연 세션의 `close`가 이력에 근거가 없는 계획을 거절합니다. 전에 `-scope-assets`로 적재했다면 최신 결과를 정책 없이 한 번 적재합니다.

#### 자산 스코프 정책 바꾸기

자산 스코프 세션(`pqcaton-scope`)에서 변경을 확정한 뒤, 확정된 파일을 활성화합니다.

```bash
./bin/pqcaton-decide activate-scope -candidate asset-scope.csv -scope-session scope-session.json -org acme
```

```bash
./bin/pqcaton-decide scope-status -org acme
```

- 기록 저장소에 정책 파일 · 번호 · 승인자(자산 스코프 세션의 검토자) · 시각을 한 줄로 더합니다. 다시 적재하거나 대조하거나 새 회차를
  열지 않습니다. `-dry-run`은 같은 검사를 하고 아무것도 쓰지 않습니다. 끝나지 않은 파일 저장이 있으면 복구하지 않고 멈춥니다.
- 첫 정책은 `-adopt`나 `-adopt-none`으로 적습니다. 그 전에는 확정한 정책도 활성화하지 못합니다.
- 확정한 뒤 손으로 고친 파일이나 세션은 거절합니다.
- 그때부터 머지는 모든 기록에 새 정책을 적용합니다. 다른 정책으로 판정한 세션은 `rereview`로 다시 검토해야 확정할 수 있습니다. 이미
  확정한 세션은 확정된 그대로입니다.
- 확정하면 그때의 정책, 판정한 항목마다의 관리 여부와 근거를 기록 저장소에 남기고 영수증에 활성화 번호를 적습니다. 나중에 정책을 바꿔도
  이 기록은 바뀌지 않습니다. v0.43.0까지의 확정과 `PQCATON_DSN` 없이 한 확정에는 이 기록이 없습니다.
- 메모나 서식만 다른 파일도 새 활성화로 적지만, 머지와 세션은 그대로입니다.
- 과거 머지를 옛 정책으로 다시 보려면 보고서가 적어 준 지문을 줍니다: `pqcaton-report -merged -at <순번> -policy <지문>`.

#### 제외 승인을 다시 보기

`pqcaton-scope review`는 정책이 뺀 자산마다 **실제로 뺀 규칙**을 찾고, 스코프 확정이 쓴 판정 원장에서 그 규칙의 마지막 기록을
봅니다(v0.44.1부터).

```bash
./bin/pqcaton-scope review asset-scope.csv results/ -judgments scope-judgments.jsonl -org acme
```

| 그 규칙의 마지막 기록 | 결과 |
|---|---|
| 유효기간(`-ttl`, 기본 180일) 안의 제외 승인 | 목록에 올리지 않습니다 |
| 유효기간을 넘긴 제외 승인 | 승인 만료(`approval_stale`) |
| 철회 | 유효한 승인 없음(`approval_withdrawn`) |
| 없음. 그 자산의 판정만 있을 때도 같습니다 | 승인 없음(`never_judged`) |
| v0.44.0까지의 기록 | 확인할 수 없음(`approval_unverifiable`). 추가를 승인한 것인지 철회한 것인지 적혀 있지 않습니다. 런타임이나 라이브러리 칸에 `/`가 든 규칙은 어느 규칙의 기록인지도 알 수 없습니다 |

승인을 갱신할 때와 규칙을 바꿀 때는 여는 방법이 다릅니다.

**규칙은 그대로 두고 승인만 갱신할 때**는 지금과 같은 계층 파일을 `-base` **없이** 엽니다. 모든 규칙이 다시 승인 대상으로 오릅니다.
`-base`를 주면 바뀐 규칙이 없어 올라오는 것도 없습니다. 정책이 활성 정책과 같으므로 다시 활성화하지 않아도 됩니다.

```bash
./bin/pqcaton-scope open org.csv prod.csv -org acme > scope-renewal.json
```

**규칙을 더하거나 거둘 때**는 `-base`에 지금 쓰는 정책을 **반드시** 줍니다. 없으면 사라진 규칙을 알 수 없어 철회가 원장에 남지
않습니다. 확정한 뒤 위의 `activate-scope`로 활성화합니다.

```bash
./bin/pqcaton-scope open org.csv prod.csv -base asset-scope.csv -org acme > scope-change.json
```

두 경우 모두 세션에 결론 · 승인자 · 서명을 적고, 같은 판정 원장에 확정합니다.

```bash
./bin/pqcaton-scope close scope-renewal.json -o asset-scope.csv -judgments scope-judgments.jsonl -org acme
```

- v0.44.0까지 쓴 승인은 처음 한 번 모두 「확인할 수 없음」으로 나옵니다. 위의 갱신을 한 번 하면 풀립니다.
- v0.44.0까지의 판으로 열어 두고 확정하지 않은 세션은, `node` 조건이 없는 규칙의 런타임 · 라이브러리 · 앱 키에 `/`가 들어
  있으면 `close`가 거절합니다. 같은 계층 파일로 다시 엽니다. 이미 확정한 세션은 상관없습니다.
- 승인은 규칙에 답니다. 승인한 규칙이 나중에 새로 관측된 자산까지 빼도 따로 알리지 않습니다. 빠진 자산의 이름은 이 명령이 모두
  적으므로 거기서 확인합니다.

결과 폴더로 이미 연 세션의 입력은 사람이 새 회차를 열 때만 머지로 바뀝니다(v0.37.0부터). 먼저 흡수한 뒤 엽니다.

```bash
./bin/pqcaton-decide new-round session.json -decl declaration.json -merged -o merged.json -org acme
```

- 상류 규칙 판 · 자산 스코프 정책 · 조직이 이전 세션과 같아야 하고, 흡수하지 않은 관측이 없어야 합니다. 규칙 판이나 정책이
  바뀌었으면 그 회차를 먼저 엽니다.
- 옛 결론은 근거가 같아 보여도 참고값으로만 옮깁니다. 머지는 근거를 다른 계산식으로 세기 때문입니다. 머지에 없는 항목은 새 세션
  옆의 보고서에만 남습니다.
- 이 기계를 스캔해 연 세션은 넘길 수 없습니다. 조직이 아니라 기계에 붙인 이름표를 기록하기 때문입니다. `open -merged`로 새
  세션을 엽니다.
- `delta -merged`는 새 세션을 원장에 확정한 뒤에 견줄 수 있습니다.

지금과 다른 규칙 판으로 적재해 재현하지 못하는 관측은 확정을 계속 막습니다. 사람이 그 관측을 머지에
쓰지 않기로 정하면 **흡수하기 전에** 반영에서 제외합니다(v0.37.0부터). 관측 번호는 `pqcaton-report -merged`가 알려 줍니다.

```bash
./bin/pqcaton-decide exclude-observation 12 -dry-run -org acme
```

```bash
./bin/pqcaton-decide exclude-observation 12 -confirm <지문> -operator <이름> -reason <사유> -org acme
```

```bash
./bin/pqcaton-decide cancel-exclusion <제외 번호> -operator <이름> -reason <사유> -org acme
```

- `-dry-run`은 아무것도 쓰지 않고, 그 관측의 결과마다 이미 흡수한 결과가 대신하는지와 확인 지문을 보여 줍니다. `-confirm`은 지문이
  그대로일 때만 기록합니다. 그 사이에 판단이 바뀌었으면 다시 미리 봅니다.
- **제외를 먼저 하고 `absorb`를 돌립니다.** `absorb`는 재현하지 못하는 관측도 「재현하지 못함」으로 기록합니다. 그렇게 흡수한 관측은
  제외할 수 없습니다.
- 지금 흡수할 수 있는 관측은 제외할 수 없습니다. v0.43.0까지 정책 파일이 없어 제외한 관측은 v0.44.0부터 흡수할 수 있습니다. 제외는
  그대로 유효하고 보고서가 흡수할 수 있다고 알리므로, 쓰려면 제외를 취소하고 `absorb`를 돌립니다.
- 같은 노드 · 단위의 더 늦은 결과를 흡수했어도 수집기가 일부에 접근하지 못했는지는 기록에 없습니다. 그래서 감수할 범위로
  보여 줍니다.
- 대신할 결과가 없는 단위의 항목은 「검출」로 두지 않고 「확인 못 함」(`newer-result-excluded`)으로 보입니다. 다시 관측해 흡수하면
  대개 풀립니다. 배포본 키가 약하거나 무엇을 덮었는지 적지 않은 결과의 단위는 다시 관측해도 풀리지 않고, 제외를 취소해야 풀립니다.
- 선언하지 않은 항목이 「확인 못 함」이 되면 지난 목록으로 가고 필수 판정에서 빠집니다.

머지 항목은 화면 없이도 제거할 수 있고, 제거도 취소할 수 있습니다(v0.41.0부터). 통신은 `pqcaton-report -merged`가 찍는 키(JSON
배열)로, 자산은 노드 · 런타임 · 구성 요소로 지정합니다.

```bash
./bin/pqcaton-decide remove-item edge '<키>' -decl declaration.json -operator <이름> -reason <사유> -org acme
```

```bash
./bin/pqcaton-decide remove-item asset <노드> <런타임> <구성 요소> -decl declaration.json -operator <이름> -reason <사유> -org acme
```

```bash
./bin/pqcaton-decide cancel-removal <제거 번호> -operator <이름> -reason <사유> -org acme
```

- 제거는 지금 보이는 그 항목의 근거 전부를 범위로 삼고, 되돌리는 명령을 알려 줍니다. 머지에 없거나 이미 제거된 항목은 거절합니다.
- 제거와 취소는 머지 버전을 바꾸므로, 열어 둔 머지 세션은 `rereview`가 필요합니다.
- 제외와 취소는 머지 버전을 바꾸므로 열어 둔 머지 세션은 `rereview`해야 합니다. 제외한 사실과 사유는 보고서와 확정 출력에 계속
  나옵니다. 흡수한 관측으로 세지 않습니다.
- 취소해도 기록은 남습니다. 관측이 pqcota 이력에 있으면 흡수할 때까지 다시 확정을 막습니다.

**v0.37.0으로 올릴 때**는 제외를 쓰지 않아도 표 하나(`pqcaton_merge_absorb_exclusions`)를 먼저 만들어야 합니다. `PQCATON_DSN`에
표 소유자의 연결을 두고 아래 명령을 한 번 돌립니다. 표만 갖추고 아무것도 흡수하지 않습니다. `absorb`로 대신하지 않습니다: 제외하려던
관측까지 흡수합니다.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

소유자의 연결로 명령을 돌릴 수 없으면 쓰기 롤로 같은 명령을 돌립니다. 소유자가 실행할 SQL을 알려 주고 멈춥니다. 소유자가 아닌 롤로
쓰면 그 롤에 권한을 줍니다.

```sql
GRANT SELECT, INSERT ON pqcaton_merge_absorb_exclusions TO pqcaton_app;
GRANT USAGE ON SEQUENCE pqcaton_merge_absorb_exclusions_seq_seq TO pqcaton_app;
-- 조회 전용 롤에는 SELECT만 줍니다
```

v0.36.0 이하의 명령은 제외 기록을 모릅니다. 같은 기록 저장소를 쓰는 설치는 함께 올립니다.

**v0.40.0으로 올릴 때**도 같은 방법으로 `prepare-store`를 한 번 더 돌립니다. **v0.40.0 명령으로** 돌립니다. v0.39.0 이하의 명령은 새 표를 만들지 않습니다. 흡수할 때 원문을 보존하는 표
(`pqcaton_merge_observations`, `pqcaton_merge_source_originals`, `pqcaton_merge_snapshot_originals`)와 복원의 번호 짝을 남기는 표
(`pqcaton_merge_epoch_pairs`)를 만듭니다. 소유자가 아닌 롤로 쓰면 그 롤에 권한을 줍니다.

```sql
GRANT SELECT, INSERT ON pqcaton_merge_observations, pqcaton_merge_source_originals,
  pqcaton_merge_snapshot_originals, pqcaton_merge_epoch_pairs TO pqcaton_app;
-- 조회 전용 롤에는 SELECT만 줍니다
```

v0.40.0 전에 흡수한 관측은 기록 저장소에 원문이 없어서 보고서가 「이력 필요」로 알립니다. 이력에 그 관측이 남아 있을 때 `absorb`를
다시 돌리면 원문을 채웁니다. 흡수 기록과 반영 시각은 그대로입니다.

v0.39.0까지는 머지 버전에 흡수한 관측 가운데 상류 이력에 남아 있는 것만 넣었고, v0.40.0은 흡수 기록 전부를 넣습니다. 보존 정리로
흡수한 관측이 이력에서 지워진 적이 있다면 올리는 것만으로 버전이 달라져, 열어 둔 머지 세션이 재검토로 갈 수 있습니다.

**v0.41.0으로 올릴 때**(상류 pqcota v0.29.0, 규칙 묶음 `pqcota-enrich/v5`)는 이 순서를 따릅니다.

1. pqcaton의 흡수 관련 명령 · 화면 · 예약 작업을 멈춥니다.
2. v0.41.0 명령을 설치하고, **v0.41.0의** `prepare-store`를 표 소유자의 연결로 돌립니다. 흡수한 스냅샷마다 이력이 저장한 v2
   지문을 남기는 표(`pqcaton_merge_observation_fingerprints`)와 그 지문으로 보존하는 스냅샷 표(`pqcaton_merge_snapshot_originals_v2`)를
   만듭니다.
3. 화면과 예약 작업도 v0.41.0 코어를 쓰는 판으로 올립니다. 아직 다시 시작하지 않습니다.
4. 상류 컨트롤러를 모두 함께 v0.29.0으로 올리고, 스키마 소유자로 상류 `-init-schema`를 돌립니다. 칸 하나만 더하므로 상류 권한은
   그대로입니다.
5. 같은 이력을 읽는 다른 프로그램(pqcaton 화면, 상류 v0.29.0 스냅샷을 읽는 도구)이 모두 올라갔는지 확인합니다.
6. 1에서 멈춘 작업을 다시 시작합니다.
7. JVM 수집기(`pqcota-jvmscan` · `collector.jar`)도 함께 올립니다. JCA 새 칸은 그 뒤로 적재한 결과부터 생깁니다.

소유자가 아닌 롤로 쓰면 그 롤에 권한을 줍니다.

```sql
GRANT SELECT, INSERT ON pqcaton_merge_observation_fingerprints, pqcaton_merge_snapshot_originals_v2 TO pqcaton_app;
-- 조회 전용 롤에는 SELECT만 줍니다
```

- 규칙 묶음은 처리 조건에 들어가므로, v4로 적재한 관측은 머지에서 빠집니다. 다시 적재해 흡수하고, 열어 둔 세션은 규칙 판 회차를
  엽니다. 그대로 두면 확정 검사에서 멈춥니다.
- 상류를 올린 뒤 첫 적재는 내용이 같아도 새 스냅샷을 만듭니다.
- 통신 키가 `|`로 이은 값에서 JSON 배열로 바뀌었습니다. v0.40.0이 쓴 검출과 제거는 v0.41.0이 원천 결과의 원문을 다시 읽어 새 키로
  옮깁니다. 옮기지 못하면(옛 키가 통신 둘에 맞거나, 보존 원문에도 이력에도 그 결과가 없으면) 그 검출은 머지에서 빠지고, 그 제거는
  덮었을 수 있는 항목을 붙잡아 세션을 확정하지 못하게 합니다. `pqcaton-report -merged`가 그 목록을 보여 줍니다. 그 제거를
  `cancel-removal`로 취소하고, 여전히 뺄 항목은 새 키로 `remove-item edge`를 돌려 제거합니다.
- 이력이 v2 지문을 저장한 스냅샷은 계획이 v2로 가리킵니다. 상류 v0.29.0 전에 쓴 스냅샷에는 v2가 없어서 지금처럼 v1로 가리킵니다.

**v0.42.0으로 올릴 때**(상류 판과 규칙 묶음은 v0.41.0과 같습니다)는 기록 저장소에 커밋 장부를 더하고, 기존 기록을 장부의 첫 칸으로
옮기는 전환을 한 번 합니다. 이 순서를 따릅니다.

1. 같은 기록 저장소를 쓰는 **모든 조직**의 흡수 관련 명령 · 화면 · 예약 작업을 멈춥니다. 전환은 DB 전체에 한 번이고, 전환한 뒤에는
   v0.41.0 이하의 명령이 기록 저장소에 쓰지 못합니다.
2. v0.42.0 명령을 설치하고, **v0.42.0의** `prepare-store`를 슈퍼유저의 연결이나, 머지 표를 소유하면서 `BYPASSRLS`인 롤의 연결로
   돌립니다. `PQCATON_REQUIRE_RLS=1`을 쓰면 그런 연결을 거절하므로, 이 명령 한 번만 그 값을 빼고 돌립니다.
3. 명령 · 화면 · 예약 작업이 소유자가 아닌 롤로 쓰면, 그 롤에 장부 표의 권한을 줍니다(읽고 쓰는 계정은 `SELECT, INSERT`, 조회
   전용 계정은 `SELECT`만).
4. 화면과 예약 작업도 v0.42.0 코어를 쓰는 판으로 올린 뒤에 다시 시작합니다.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

```sql
GRANT SELECT, INSERT ON pqcaton_merge_commits TO pqcaton_app;
-- 조회 전용 롤에는 SELECT만 줍니다
```

- 머지 표는 행 수준 보안을 강제하므로, 일반 소유자는 다른 조직의 기록을 보지 못해 전환하지 못합니다. 그때는 아무것도 바꾸지 않고
  멈춥니다. 운영 롤에는 `BYPASSRLS`를 주지 않습니다. 그 권한은 전환할 때만 씁니다.
- 전환은 한 트랜잭션입니다. 기존 표를 잠그고, 조직마다 기록의 지문을 구한 뒤, 표마다 `merge_seq` 칸을 더하고, 기록이 있는 조직마다
  장부 1번 줄(`transition`)을 넣습니다. 1번 칸으로 다시 읽은 기록의 지문이 전환 전과 다르면 전부 되돌립니다. 이미 전환했으면
  아무것도 하지 않습니다.
- 전환 전 기록끼리의 순서는 기록된 적이 없어서 짐작하지 않습니다. 그 기록은 모두 1번 칸에 들고, 그보다 앞의 상태는 재현하지 않습니다.

**v0.44.0으로 올릴 때**(상류 판과 규칙 묶음은 v0.43.0과 같습니다)는 표를 바꾸고, 이미 흡수한 관측을 한 번 재처리합니다. 이 순서를
따릅니다.

1. 같은 기록 저장소를 쓰는 **모든 조직**의 명령 · 화면 · 예약 작업을 멈춥니다. 표를 바꾼 뒤에는 v0.43.0 이하의 명령이 기록 저장소를
   읽지도 쓰지도 못합니다.
2. v0.44.0 명령을 설치하고, **v0.44.0의** `prepare-store`를 머지 표 소유자의 연결로 돌립니다. v0.41.0 이하에서 바로 올리면
   v0.42.0의 전환도 함께 하므로 슈퍼유저의 연결이나, 소유자이면서 `BYPASSRLS`인 롤의 연결이 필요합니다.
   `PQCATON_REQUIRE_RLS=1`을 쓰면 그런 연결을 거절하므로, 그때는 이 명령 한 번만 그 값을 빼고 돌립니다. v0.44.0까지는 표를 바꾼
   **뒤에** 거절했습니다. 명령이 실패했어도 전환은 끝나 있을 수 있으니, 그 값을 빼고 `prepare-store`를 다시 돌려 확인합니다.
   v0.42.0 · v0.43.0에서 올릴 때는 `BYPASSRLS`가 없는 소유자로 돌리면 되고, 이 값을 뺄 필요가 없습니다.
3. 소유자가 아닌 롤로 쓰면 그 롤에 새 표의 권한을 줍니다. **v0.41.0 이하에서 바로 올리면 건너뛴 판이 만든 표의 권한도 함께
   줍니다.** 아래 두 번째 SQL에서 지금 판에 해당하는 줄을 모두 돌립니다.
4. 조직마다 `reprocess`를 돌립니다. 먼저 `-dry-run`으로 몇 건을 처리하는지 봅니다.
5. 「the originals are only in the pqcota history」인 관측이 있으면 그 조직의 `absorb`를 돌립니다. 원문을 채우고 이어서 재처리합니다.
6. 지금 쓰는 자산 스코프 정책을 조직마다 한 번 활성 정책으로 적습니다. 정책을 쓰지 않으면 `-adopt <파일>` 자리에 `-adopt-none`을
   줍니다. 그 전에는 머지의 보고서와 세션이 멈춥니다.
7. pqcota 적재 명령과 예약 작업에서 `-scope-assets`를 뺍니다. 결과 폴더로 여는 세션의 계획을 확정하려면 최신 결과를 정책 없이 한 번
   적재합니다.
8. 화면과 예약 작업도 v0.44.0 코어를 쓰는 판으로 올린 뒤에 다시 시작합니다. 열어 둔 머지 세션은 `rereview`합니다.
   확정할 때 기록 저장소에 쓰므로, `close`를 돌리는 계정에도 아래의 쓰기 권한이 필요합니다.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

```sql
GRANT SELECT, INSERT ON pqcaton_merge_processed_observations, pqcaton_merge_policy_originals,
  pqcaton_merge_policy_activations, pqcaton_merge_finalizations TO pqcaton_app;
-- 조회 전용 롤에는 SELECT만 줍니다
```

v0.41.0 이하에서 바로 올릴 때만 더 돌리는 SQL입니다. 줄 끝의 판이 지금 쓰는 판과 같거나 더 새것이면 그 문장을 돌립니다. 이미 준
권한을 다시 줘도 달라지는 것은 없습니다.

```sql
GRANT SELECT, INSERT ON pqcaton_merge_commits TO pqcaton_app;                      -- v0.41.0 이하에서 올릴 때
GRANT SELECT, INSERT ON pqcaton_merge_observation_fingerprints,
  pqcaton_merge_snapshot_originals_v2 TO pqcaton_app;                             -- v0.40.0 이하에서 올릴 때
GRANT SELECT, INSERT ON pqcaton_merge_observations, pqcaton_merge_source_originals,
  pqcaton_merge_snapshot_originals, pqcaton_merge_epoch_pairs TO pqcaton_app;     -- v0.39.0 이하에서 올릴 때
GRANT SELECT, INSERT ON pqcaton_merge_absorb_exclusions TO pqcaton_app;           -- v0.36.0 이하에서 올릴 때
GRANT USAGE ON SEQUENCE pqcaton_merge_absorb_exclusions_seq_seq TO pqcaton_app;   -- v0.36.0 이하에서 올릴 때
-- 조회 전용 롤에는 표마다 SELECT만 주고, 시퀀스 권한은 주지 않습니다
```

```bash
./bin/pqcaton-decide reprocess -dry-run -org acme
```

```bash
./bin/pqcaton-decide reprocess -org acme
```

```bash
./bin/pqcaton-decide activate-scope -adopt scope-assets.csv -operator kim -org acme
```

- `reprocess`는 기록 저장소에 보존한 원문으로 관측을 정책 없이 다시 처리합니다. 옛 기록은 고치지 않고 새 기록을 더하며, 조직 하나가
  장부 한 줄입니다. 도중에 멈추면 아무것도 남지 않고, 다시 돌리면 남은 것만 처리합니다.
- 재처리할 수 있는데 하지 않은 관측이 있어도 보고서는 나오지만, 머지 세션은 확정하지 못합니다.
- 원문이 어디에도 없는 관측은 앞 판의 검출 기록으로 읽습니다. 지금 정책으로 관리 여부를 알 수 없는 자산은 「확인할 수 없음」이 되고,
  사람이 반드시 판정해야 하며 계획에는 넣지 못합니다. 그 노드에 적용되는 규칙이 없거나 정책이 흡수할 때와 같으면 알 수 있습니다.
- 정책으로 걸러 적재한 관측에서 그 정책이 뺐던 자산은, 관리 대상으로 바뀌어도 pqcota 스냅샷에 없어서 계획에 넣으면 `no-snapshot`으로
  거절됩니다. 같은 결과를 정책 없이 한 번 다시 적재하고 흡수하면 풀립니다.
- v0.43.0까지 확정한 세션과 그 근거는 그대로 되짚습니다.

### 과거 머지 보기

v0.42.0부터 기록 저장소는 머지 기록을 더한 쓰기마다 장부에 순번을 남깁니다. 흡수, 보존 자료 채우기, 재처리, 제거와 그 취소, 관측 반영
제외와 그 취소, 실행 출처 연결, 복원의 번호 짝이 그런 쓰기입니다. 그 순번으로 그때의 머지를 다시 볼 수 있습니다.

```bash
./bin/pqcaton-report -merged -timeline -org acme declaration.json
```

```bash
./bin/pqcaton-report -merged -at <순번> -org acme declaration.json
```

- 타임라인은 머지 버전이 같은 순번 구간을 한 칸으로 보여 줍니다. 대상 밖 노드의 흡수처럼 버전을 바꾸지 않은 줄은 앞 칸에 접힙니다.
  한 쪽에 20칸이고, 더 오래된 칸은 안내하는 `-before`로 읽습니다.
- 두 명령은 기록 저장소만으로 동작합니다. `PQCATON_DSN`(조회 계정이면 됩니다)만 있으면 됩니다. 재현 자체는 pqcota 이력을 읽지
  않습니다. `-at`으로 최신 순번을 재현하면서 `PQCOTA_DSN`이 있을 때만, 지금 머지를 만들어 견주려고 이력을 함께 읽습니다. 타임라인은
  이력을 읽지 않습니다.
- 타임라인은 칸마다 재현의 식별과, 그 칸의 장부 줄마다 번호 · 종류 · 더한 행 수 · 기록 시각 · 대상(노드 · 관측 · 항목)을 보여 줍니다.
- 재현은 그 순번까지 기록 저장소에 쓴 것으로 만듭니다. **그 뒤의 기록이 드는 자리는 둘입니다**: 관리 · 제외를 정하는 정책과,
  v0.43.0까지 흡수한 관측의 재처리입니다(아래 두 항목). pqcota 이력을 읽지 않으므로 흡수하지 않은 관측을 찾지 않고, 대상 노드는
  선언과 그 순번까지의 기록으로 정합니다. 그래서 최신 칸의 재현은 지금 머지와 다를 수 있습니다. 지금 머지는 이력으로 대상 노드를
  넓히거나 옛 통신 키를 옮기기 때문입니다. 최신 순번을 재현할 때 `PQCOTA_DSN`이 있으면 보고서가 지금 머지와 견주어 그 차이를
  알리고, 없으면 견주지 않았다고 적습니다. 재현한 뒤 다른 쓰기가 커밋돼 장부 순번이 달라졌으면 견주지 않고 두 순번을 알립니다.
  새 최신 순번으로 다시 재현하면 됩니다. `-policy`로 활성 정책이 아닌 정책을 골랐거나 `-transition`으로 재처리를
  고정했을 때도 견주지 않습니다.
- 관리 · 제외는 지금의 활성 정책으로 정합니다. 그 뒤에 정책을 바꿨다면 그때와 다른 정책으로 본 머지입니다. 전에 활성화한
  정책으로 보려면 보고서가 찍는 정책 지문을 `-policy <지문>`으로 줍니다.
- v0.43.0까지 흡수한 관측은 마지막 재처리의 결과로 읽고, 보고서가 그 순번을 적습니다. 나중에 또 재처리해도 같은 재현을 얻으려면
  `-transition <순번>`을 함께 줍니다. `0`은 재처리를 쓰지 않습니다(v0.44.0부터).
- 재현한 보고서는 열람 전용입니다. 세션을 열거나 재검토 · 확정 · 제거의 기준으로 쓰지 못합니다.

v0.43.0부터 `-from`으로 시작 순번을 주면, 그 순번부터 `-at` 순번까지 커밋된 기록만으로 재현합니다.

```bash
./bin/pqcaton-report -merged -from <시작 순번> -at <끝 순번> -org acme declaration.json
```

- 구간 안에 흡수한 관측과 그 관측이 가져온 원천 결과 · 처리 · 검출을 씁니다. 같은 원천을 구간 전에 처음 흡수했어도 그 결과는
  빠지지 않고, 그 원천의 실행 연결도 끝 순번까지 듭니다. 처리 · 검출은 구간 안 흡수의 처리 조건으로 만든 것만 씁니다.
- 제거와 반영 제외는 끝 순번에 유효한 것을 겁니다. 구간 전에 제거한 항목이 되살아나지 않습니다.
- 대상 노드 가운데 구간에 흡수가 없는 노드는 「no observation absorbed in this range」로 따로 적습니다. 한 번도 관측되지 않은
  노드와 다릅니다.
- 구간 재현은 지금 머지와 견주지 않고, 이력도 읽지 않습니다. `-from 1`은 `-from` 없이 쓴 것과 같습니다. 1번 칸에는 전환 전 기록이
  모두 들어 있으므로, 전환 전 기록끼리 구간을 나눌 수는 없습니다.

### 기록 저장소와 pqcota 이력이 맞지 않는다고 할 때

`the pqcaton record store and the pqcota history do not belong together`는 기록 저장소가 가리키는 번호의 관측이 지금 이력에서는 다른
관측이라는 뜻입니다(v0.38.0부터). 흡수 · 제외는 아무것도 쓰지 않고 멈춥니다. v0.40.0부터 보고서 · 세션 · 확정은 기록 저장소만으로
계속하고, 흡수하지 않은 관측을 확인하지 못했다고(`history-mismatch`) 알립니다. 확정한 세션의 영수증에도 그것이 남습니다.

1. `PQCOTA_DSN`과 `PQCATON_DSN`이 전부터 함께 쓰던 두 데이터베이스인지 봅니다. 잘못 연결했으면 바로잡고 같은 명령을 다시 돌립니다.
2. 이력을 백업에서 되살렸어야 하는데 새로 만들었으면, 백업을 되살립니다. 같은 이력의 복원본이면 주소가 달라도 그대로 씁니다.
3. 이력을 정말로 교체했으면 그 기록 저장소를 이어 쓰지 않고, 아래 「이력을 교체한 조직의 재시작」을 따릅니다. 표의 행을 지우거나
   고쳐 맞추지 않습니다. 이력을 잃었고 새 이력에 아직 아무것도 적재하지 않았으면, 그 대신 기록 저장소에서 복원합니다(아래 「pqcota
   이력을 잃었을 때」).

**번호가 겹치지 않는 교체는 알아내지 못합니다.** 새 이력에 그 번호의 관측이 없으면 보존 정리로 사라진 것과 구별할 수 없습니다. 다른
조직이 그 번호를 썼을 때도 그렇습니다. 그래서 이력을 교체했으면 이 오류가 나지 않아도 아래 절차를 따릅니다.

### pqcota 이력을 잃었을 때

v0.40.0부터는 흡수할 때 원문을 기록 저장소에 보존하므로, 잃은 pqcota 이력을 거기서 다시 채울 수 있습니다. 새 결과를 적재하기 전에 빈
이력으로 복원하고, `PQCOTA_DSN`에는 이력에 적재할 수 있는 계정을 둡니다.

```bash
./bin/pqcaton-decide restore-history -org acme -dry-run
```

```bash
./bin/pqcaton-decide restore-history -org acme
```

- `-dry-run`은 복원할 관측과 뺄 관측을 적고 아무것도 쓰지 않습니다.
- 노드마다 원래 순서와 원래 관측 키로 복원합니다. pqcota가 번호를 새로 매기지만 기록 저장소가 그 짝을 남기므로, 세션 · 계획 · 판정
  원장은 지금 번호를 그대로 씁니다.
- 출처 없이 적재한 관측, v0.40.0 전에 흡수한 관측, 키의 근거를 보존하지 못한 관측, 원문 일부가 빠진 관측, 반영 제외한 관측은 까닭과
  함께 뺍니다. 그 항목은 머지에 기록 저장소로 남습니다.
- 도중에 멈추면 다시 돌립니다. 멈춘 자리부터 이어 갑니다.
- 복원한 뒤에는 가장 최근에 복원한 이력만 쓸 수 있습니다. 복원하기 전의 이력과, 이력을 다시 잃어 또 복원했을 때의 앞선 복원 이력에서는
  흡수 · 반영 제외가 `superseded-restore`로 멈추고, 보고서는 확인하지 못했다고(`history-mismatch`) 알립니다. `PQCOTA_DSN`은 복원한
  이력을 가리키게 합니다.
- 끝나면 복원한 관측마다 키 · 스냅샷 · 순서가 맞는지, 그 노드들에 흡수하지 않은 관측이 없는지 확인합니다. 확인이 실패하면 무엇이
  어긋나는지 알려 줍니다. 그것을 풀기 전에는 새 결과를 적재하지 않습니다.
- `-allow-before-retention`은 이력의 보존 정리 경계보다 오래된 관측도 복원합니다.

### 이력을 교체한 조직의 재시작

옛 기록을 한 벌로 닫아 보관하고, 빈 데이터베이스와 새 작업 폴더에서 다시 시작합니다. 머지 표 · 판정 원장 · 세션과 계획 파일 · 상태
디렉토리(`.pqcaton`)가 한 벌입니다. **머지 표만 비우지 않습니다.** 옛 원장을 남기고 새 머지와 견주면 `delta`가 멈추지 않고 「바뀐 것이
없다」고 답할 수 있습니다.

1. **이력을 교체한 조직의** 화면 · 명령 · 예약 실행을 멈춥니다. 다른 조직의 것은 그대로 둡니다.
2. 기록 데이터베이스와 작업 폴더를 백업하고, 다른 데이터베이스에 되살려 읽히는지 봅니다. `pg_dump`는 슈퍼유저나 `BYPASSRLS` 롤로
   돌립니다. 표 소유자로 돌리면 행 수준 보안 때문에 실패합니다. 옛 pqcota 이력의 백업이 있으면 함께 둡니다. `pqcaton-report
   -merged`로 옛 머지를 다시 보려면 그 이력도 있어야 합니다.
3. 옛 기록에 그 조직이 쓰지 못하게 합니다(아래 「옛 기록 닫기」).
4. 새 데이터베이스와 그 조직의 계정을 만들고, 그 조직의 `PQCATON_DSN`만 바꿉니다. 새 작업 폴더에는 **선언과 지금 쓰는 자산 스코프 정책
   파일만** 복사합니다. `.pqcaton` · `.pqcaton.lock` · 세션 · 계획 · 판정 원장은 복사하지 않습니다.
5. 새 폴더에서 표 소유자의 연결로 `prepare-store`를 돌리고 권한을 줍니다. 그 뒤 그 조직의 계정으로 흡수하고 세션을 엽니다. 제외할 관측이
   있으면 흡수하기 전에 제외합니다.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

```sql
GRANT USAGE ON SCHEMA public TO pqcaton_acme;
GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO pqcaton_acme;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO pqcaton_acme;
```

```bash
./bin/pqcaton-decide activate-scope -adopt scope-assets.csv -operator kim -org acme
./bin/pqcaton-decide absorb declaration.json -org acme
./bin/pqcaton-decide open declaration.json -merged -org acme > session.json
```

판정은 처음부터 다시 합니다. 옛 결론은 자동으로 옮기지 않으므로 보관본을 보며 정합니다. 새 데이터베이스에는 활성 정책이 없으므로 지금 쓰는
정책을 `-adopt`로 한 번 적습니다(정책이 없으면 `-adopt-none`).

#### 옛 기록 닫기

| 배포 | 닫는 방법 |
|---|---|
| 그 조직만 쓰는 데이터베이스 | 쓰기 계정의 `INSERT`를 거둡니다. 데이터베이스 이름을 바꿔도 됩니다 |
| 데이터베이스는 함께 쓰고 계정은 조직마다 다름 | 그 조직의 쓰기 계정에서만 `INSERT`를 거둡니다. 데이터베이스 이름과 다른 조직의 계정은 그대로 둡니다 |
| 데이터베이스와 계정을 모두 함께 씀 | 권한으로 그 조직만 막을 수 없습니다. 아래처럼 옛 연결을 쓰는 자리를 모두 바꿉니다 |

```sql
REVOKE INSERT ON pqcaton_merge_absorb_exclusions, pqcaton_merge_absorbed_sources,
  pqcaton_merge_absorptions, pqcaton_merge_commits, pqcaton_merge_detections,
  pqcaton_merge_epoch_pairs, pqcaton_merge_finalizations, pqcaton_merge_observation_fingerprints,
  pqcaton_merge_observations, pqcaton_merge_policy_activations, pqcaton_merge_policy_originals,
  pqcaton_merge_processed_observations, pqcaton_merge_processing, pqcaton_merge_removals,
  pqcaton_merge_results, pqcaton_merge_run_sources, pqcaton_merge_snapshot_originals,
  pqcaton_merge_snapshot_originals_v2, pqcaton_merge_source_originals
  FROM pqcaton_acme_old;
REVOKE INSERT ON pqcota_judgments FROM pqcaton_acme_old;  -- 이 표를 쓰는 설치만
```

계정까지 함께 쓰면 행 수준 보안도 막아 주지 않습니다. 공유 계정은 어느 조직으로든 접속할 수 있기 때문입니다. 그 조직의 화면 · 명령 · 예약
실행에서 옛 `PQCATON_DSN`을 모두 바꾸고, 새 데이터베이스에는 전용 계정을 씁니다. 옛 기록의 행 수를 적어 두었다가 나중에 다시 세어 늘지
않았는지 봅니다. 늘었으면 옛 연결을 쓰는 자리가 남은 것입니다. 권한으로 막으려면 먼저 계정을 조직마다 나눕니다.

```sql
SELECT set_config('pqcaton.org', 'acme', false);
SELECT 'absorb_exclusions' AS merge_table, count(*) FROM pqcaton_merge_absorb_exclusions WHERE org = 'acme'
UNION ALL SELECT 'absorbed_sources', count(*) FROM pqcaton_merge_absorbed_sources WHERE org = 'acme'
UNION ALL SELECT 'absorptions', count(*) FROM pqcaton_merge_absorptions WHERE org = 'acme'
UNION ALL SELECT 'commits', count(*) FROM pqcaton_merge_commits WHERE org = 'acme'
UNION ALL SELECT 'detections', count(*) FROM pqcaton_merge_detections WHERE org = 'acme'
UNION ALL SELECT 'epoch_pairs', count(*) FROM pqcaton_merge_epoch_pairs WHERE org = 'acme'
UNION ALL SELECT 'finalizations', count(*) FROM pqcaton_merge_finalizations WHERE org = 'acme'
UNION ALL SELECT 'observation_fingerprints', count(*) FROM pqcaton_merge_observation_fingerprints WHERE org = 'acme'
UNION ALL SELECT 'observations', count(*) FROM pqcaton_merge_observations WHERE org = 'acme'
UNION ALL SELECT 'policy_activations', count(*) FROM pqcaton_merge_policy_activations WHERE org = 'acme'
UNION ALL SELECT 'policy_originals', count(*) FROM pqcaton_merge_policy_originals WHERE org = 'acme'
UNION ALL SELECT 'processed_observations', count(*) FROM pqcaton_merge_processed_observations WHERE org = 'acme'
UNION ALL SELECT 'processing', count(*) FROM pqcaton_merge_processing WHERE org = 'acme'
UNION ALL SELECT 'removals', count(*) FROM pqcaton_merge_removals WHERE org = 'acme'
UNION ALL SELECT 'results', count(*) FROM pqcaton_merge_results WHERE org = 'acme'
UNION ALL SELECT 'run_sources', count(*) FROM pqcaton_merge_run_sources WHERE org = 'acme'
UNION ALL SELECT 'snapshot_originals', count(*) FROM pqcaton_merge_snapshot_originals WHERE org = 'acme'
UNION ALL SELECT 'snapshot_originals_v2', count(*) FROM pqcaton_merge_snapshot_originals_v2 WHERE org = 'acme'
UNION ALL SELECT 'source_originals', count(*) FROM pqcaton_merge_source_originals WHERE org = 'acme';
SELECT count(*) FROM pqcota_judgments WHERE org = 'acme';  -- 이 표를 쓰는 설치만
```

## 지금 어디까지 됐나

| 무엇 | 어디에 | 상태 |
|---|---|---|
| 관측 | pqcota | **끝**. 이 리포 밖입니다 |
| 대조(3-상태 · 신뢰도 · 리뷰 큐 · 토폴로지) | [`pkg/inventory/reconcile`](../pkg/inventory/reconcile) | **끝** |
| 리뷰-확정 상태기계 · 판정 영속 | [`pkg/inventory/decision`](../pkg/inventory/decision) | **끝** |
| 실행 도구 | [`inventory/cmd`](../inventory/cmd) | **끝**. `pqcaton-report` · `pqcaton-decide` · `pqcaton-scope` · `pqcaton-collectors` |
| 적용 | pqcota `provisioning` | **끝**. 이 리포 밖입니다 |
| 자산 스코프 거버넌스(리뷰 · 감사 · 정책 상속) | [`pkg/inventory/scope`](../pkg/inventory/scope) · `pqcaton-scope` | **끝** |
| 사람이 쓰는 화면 | [`pkg/inventory/ui`](https://github.com/sntsoftgit/pqcaton/tree/v0.33.0/pkg/inventory/ui) · `pqcaton-ui`(v0.33.0까지. 그 뒤로는 화면 리포에 있습니다) | **끝**. 선언 · 암호 자산 스코프 · 대조 · 판정 · 인벤토리 조회 |

**엔진도 화면도 모두 동작합니다.** [데모](../demo/README.ko.md)가 pqcota의 디스커버리 데모 위에 그대로 얹혀
3-상태 대조와 거버넌스 토폴로지를 보여 줍니다.

---

## 이 문서가 정하지 않는 것

| | 어디에 |
|---|---|
| 화면의 구조와 문구 | 이 문서에 없습니다. [설계](developers.ko.md)와 릴리스 노트에 있습니다 |
| 관측의 내부 | pqcota의 [디스커버리 설계](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/discovery/design.md) |
| 무엇을 어떤 순서로 바꿀지 | **이 도구가 정하지 않습니다.** 판정 대상을 구조화할 뿐, 확정은 사람이 합니다 |
