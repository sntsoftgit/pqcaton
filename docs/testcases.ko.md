[English](testcases.md) · 한국어

# 테스트케이스: 인벤토리 거버넌스

[개요](../README.ko.md) · [릴리스 노트](../RELEASE_NOTES.ko.md) · [여정](journey.ko.md) · [설계](developers.ko.md) · **검증 기준** · [데모](../demo/README.ko.md) · [구조 그림](../README.ko.md#한-그림으로)

케이스 번호가 곧 테스트 파일 링크입니다. **그 대응은 `make check-cases`가 잽니다**
(§M). 설계는 [developers.ko.md](developers.ko.md)에 있습니다.

**문서 성격**: [설계](developers.ko.md) §1(인벤토리 엔진)을 **검증할 수 있는 인수 기준**으로 풀어 적습니다.
구현은 이 테스트를 통과하는 것을 목표로 합니다. 대상은 `pkg/inventory/*`와
`inventory/cmd/*`입니다.
**검증 대상**: 3-상태 대조·신뢰도·리뷰 큐·리뷰-확정 상태기계·판정 영속화·확정 계획·핸드오프 관문·엣지 대조.
**실행 방침**: 대조·상태기계·관문은 순수 로직이라 실물이 필요 없고, 판정 영속화와 행 수준 보안은 Postgres 통합.

> 적재·이력·보존·자산 스코프 등 **pqcota가 구현하는 부분**의 인수 기준은
> [pqcota 인벤토리 테스트케이스](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/inventory/testcases.md)에 있습니다.

---

검토 화면(`pqcaton-ui`)의 케이스는 화면 리포(pqcaton-ui)의 케이스 표에 있습니다. 화면은 v0.33.0까지 이 리포에 있었고, 그때의 화면 케이스는 [v0.33.0 태그의 이 문서](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/testcases.ko.md)에 있습니다.

## 1. 테스트케이스

### R. 3-상태 대조 (§3.3①) ✅
| TC | Given → When | Then |
|---|---|---|
| [IC-R1](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 자산이 선언 ∩ 관측 | CONFIRMED |
| [IC-R2](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 관측 only(선언 안 됨) | **UNDECLARED**, NeedsReview |
| [IC-R3](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 선언 only(관측 안 됨) | UNOBSERVED, NeedsReview(기계 확정 불가) |
| [IC-R4](../pkg/inventory/reconcile/edge_test.go) ✅ | UNOBSERVED + 같은 노드에서 그 자산을 관측할 계층의 **갭**(openssl: PROCESS · jca: JVM_INTROSPECTION · cng: CNG_INTROSPECTION) | "재수집 후보"로 표시(갭이면 미관측일 뿐). 갭 아니면 실존/stale 사람 판정(§3.3) |
| [IC-R5](../pkg/inventory/reconcile/fingerprint_test.go) ✅ | 같은 관측을 다시 읽기 · 스냅샷 id와 규칙 판만 다른 관측 · 관측 없음 | 지문이 같다. **재수집만으로는 흔들리지 않는다.** 흔들리면 안 바뀐 관측이 매번 델타 큐에 올라오고, 그런 큐는 읽히지 않는다. 관측이 없으면 지문도 없다 |
| **[IC-R20](../pkg/inventory/reconcile/managed_test.go) ✅** | 관리 근거만 · 제외 근거만 · 둘 다 없음 | **관리 축은 근거의 구성에서 파생한다.** 관리 근거 ≥ 1이면 `MANAGED`. 관측은 있으나 전부 정책이 뺐으면 대조 축은 그대로(보았다)이고 관리 축이 `EXCLUDED_BY_POLICY`이며, 대표 근거는 비고 신뢰도는 미평가이고 사람 판정을 요구하지 않는다. 관측이 없으면 `UNOBSERVED` + `NOT_EVALUATED`이고 신뢰도는 상태 기본값이되 미평가다. 전에는 제외된 finding이 정규화 안에서 사라져 선언 자산이 「보지 못했다」로 읽혔다 |
| **[IC-R21](../pkg/inventory/reconcile/managed_test.go) ✅** | 같은 자산을 원천 노드 둘이 봤고 한쪽만 정책에 걸림 | **`MANAGED`다.** 관리할 근거가 있는데 관리하지 않으면 실재하는 관리 대상을 놓친다. 대표값·신뢰도는 **관리 근거에서만**, 제외 근거는 따로 보존해 「관리 n · 제외 m」으로 알린다. 제외 근거의 순서는 입력이 아니라 원천 노드·finding 순이다 |
| **[IC-R22](../pkg/inventory/reconcile/managed_test.go) ✅** | 정책 없이 정규화한 스냅샷 + 정책 | **정책 판정은 상류 `scope.AssetPolicy.Managed`가 한다.** 거짓인 finding만 제외 근거가 되고, 앱 식별자는 **전부** 실리며(공유 `.so` 하나를 여러 앱이 로드하면 그 목록 전부가 함께 빠진 것이다), 조직이 찍힌다. 정책이 nil이면 아무것도 빠지지 않는다 |
| **[IC-R23](../pkg/inventory/report/managed_test.go) ✅** | 선언은 `openssl/libcrypto`를 적었고 정책은 그것을 관측한 앱(`sshd`)을 뺌 · 데모의 모양 | `UNOBSERVED`가 **아니라** `CONFIRMED` + `EXCLUDED_BY_POLICY`다. 리포트가 선언·정책의 어긋남을 **자산 식별자·원천 노드·앱 식별자 전부·같은 정책 코드가 뺐다는 사실**로 경고한다. 어느 규칙인지는 말하지 않는다 - 상류 `Managed`는 bool만 돌려준다. 리뷰 큐에는 오르지 않는다. 정책을 걸지 않으면 관리 대상이고 어긋남도 없다 |
| **[IC-R24](../pkg/inventory/report/managed_test.go) ✅** | 정책을 걸고 대조 | 관리 근거는 정책을 건 스냅샷에서만 나오고 지문이 있다. 제외 근거에는 **지문이 없다** - 적재되지 않은 스냅샷의 지문은 아무것도 가리키지 않는다 |
| **[IC-R25](../pkg/inventory/report/managed_test.go) ✅** | 관리 자산 하나 · 정책이 뺀 자산 하나 · 미관측 자산 하나 | **관측 자산 수는 정책이 뺀 것도 센다**(2). 관리 수는 따로 든다(1). 머리의 관측 수와 런타임별 합계가 같다 | 관리 근거의 수로 세면 머리에서 「관측 2」라 하고 바로 아래 합계는 5라고 하는 리포트가 나온다. 제외를 부재로 세는 것이고, 이 판이 닫으려는 바로 그 결함이다 |
| **[IC-R26](../pkg/inventory/reconcile/path_test.go) ✅** | 한 노드에 같은 이름의 OpenSSL 셋(경로 둘 · 경로 모름 하나) | 한 자산 키 아래 근거 셋이 되고 **근거마다 설치 경로를 든다.** 모르는 경로는 빈 값이다 | 자산 키에는 경로가 없다. 근거에서 경로를 잃으면 사람이 두 설치를 가르지 못한다 |
| **[IC-R27](../pkg/inventory/report/jca_test.go) ✅** | JCA 결과가 있고 PQC 서비스 목록이 없는 노드 · 목록이 있는(비어 있어도) 노드 · JCA 결과가 없는 노드 | **첫째만** 「v0.10.6 JCA 수집 결과임을 확인할 수 없음」으로 알린다 | JCA를 관측하지 않은 것과 옛 수집기일 수 있는 것을 같은 경고로 섞으면 어느 쪽인지 알 수 없다. 판은 단정하지 않는다 |
| **[IC-R28](../pkg/inventory/review/scope_policy_test.go) ✅** | 세션의 정책 지문과 확정할 때의 정책 지문: 지문 없음 · 다름(정책으로 열고 없이 닫음 · 반대) · 같음 · 둘 다 정책 없음 | 같을 때만 통과한다. 지문이 없으면 `ErrScopePolicyMissing`이고 **빈 정책으로 읽지 않는다.** 다르면 `ErrScopePolicy`다. 정책 없음도 지문이 있다 |
| **[IC-R29](../pkg/inventory/report/report_test.go) ✅** | `web → db:5432`를 web(여는 쪽)과 db(받는 쪽)가 각자 선언 · 등록하지 않은 주소에서 db가 받는 통신을 db가 선언 · db의 수집기만 두 연결을 기록 | **대조는 선언의 줄마다 어느 노드의 기대인지를 읽고, 통신은 한 건으로 센다.** `web → db`는 한 줄이고 여는 쪽은 UNOBSERVED, 받는 쪽은 CONFIRMED이며 한 줄 상태는 UNOBSERVED다. 등록하지 않은 주소에서 받는 통신은 CONFIRMED다. 선언한 통신도 관측된 통신도 두 건으로 센다(같은 통신의 두 줄을 따로 세지 않는다) |
| [IC-R30](../pkg/inventory/reconcile/reconcile_test.go) ✅ | ARTIFACT만 빠진 노드의 UNOBSERVED openssl 자산(상류 v0.20.0 openssl 수집기는 ARTIFACT를 맡는다고 선언하지만 덮지 않는다) · 무관한 계층이 빠진 jca · cng 자산 | **재수집 후보가 아니다.** 후보로 두면 다시 관측해도 ARTIFACT가 빠지므로 표시가 영영 남는다 |
| [IC-R31](../pkg/inventory/reconcile/reconcile_test.go) ✅ | web과 db에 같은 openssl 자산을 선언하고 PROCESS는 db에서만 빠짐 | db의 자산만 후보다. 다른 노드의 갭은 이 노드의 자산을 후보로 만들지 않는다 |
| [IC-R32](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 관측할 계층을 특정할 수 없는 런타임(openssl · jca · cng가 아님, 예: 외부 CBOM)의 UNOBSERVED 자산, 같은 노드에 갭이 있음 | 후보로 두지 않고 사람이 판정한다 |
| [IC-R33](../pkg/inventory/report/gaps_test.go) ✅ | 선언 노드 `db`의 `observed_as`가 `db-host`, `db-host`의 결과에서만 PROCESS가 빠짐, `web`과 `db`에 미관측 openssl 자산을 하나씩 선언, `report.BuildWith`로 읽음 | 갭은 `db-host`가 아니라 **선언 노드 ID** `db`에 붙는다. db의 자산만 재수집 후보다. IC-R31은 엔진만 보므로 보고서가 수집기의 이름을 그대로 써도 통과한다 |
| **[IC-R34](../pkg/inventory/report/merged_test.go) ✅** | 수집기가 자기 id(`node:ab12`)로 보낸 노드와 상대 노드가 같은 통신에서 다른 그룹(고전 · PQC)을 봄. `observed_as`로 이음 · 봉투의 fqdn으로 이음 · 그 노드의 다른 결과만 이름을 들고 있음. 두 그룹을 바꾼 것과 통신의 방향을 바꾼 것 | **결과 폴더와 머지의 엣지가 같다.** 선언한 통신 한 건이 섞인 고전으로 CONFIRMED이고 PQC 합계는 0이다. 스냅샷은 원천 노드의 이름과 지문 그대로다. 통신의 관측 노드를 잇지 않으면 같은 통신이 PQC로 확인된 엣지와 미선언 고전 엣지로 나뉜다 |
| **[IC-R35](../inventory/cmd/pqcaton-report/merged_test.go) ✅** | 같은 관측 id의 결과 둘이 서로 다른 선언 노드로 이어지는 fqdn을 들고 있음(`web-01.example`과 `web-02.example`, 한쪽이 다른 쪽의 앞부분인 `web.prod.example`과 `web.prod`, 한쪽은 fqdn으로 다른 쪽은 줄인 이름으로 이어지는 `web.prod.example`과 `web.dev.example`). 파일 순서 넷, 결과 폴더와 머지. 선언의 `observed_as`에 그 id를 적은 것. 이름이 하나로 모이는 결과와 fqdn · 짧은 이름이 각각 선언된 것 | **어느 순서에서도 고르지 않고 알린다.** 그 노드의 자산과 통신은 관측 id로 남고, 보고서와 세션 경고가 이름마다 이어지는 노드와 할 일을 적는다. 관측 id가 `observed_as`나 이름과 같으면 다른 이름보다 앞서고 섞인 엣지 하나로 모인다. 한 결과 안에서는 fqdn이 이어지면 그것을 줄인 이름은 다투지 않지만, 다른 결과의 이름은 빼지 않는다 |
| **[IC-R6](../pkg/inventory/reconcile/fingerprint_test.go) ✅** | **`finding_id`는 같은데 버전·검출 방법·증거 강도·강화 판정·알고리즘·로드한 앱이 달라진 관측** | **지문이 달라진다.** 상류의 id는 `sha256(노드\|이름\|런타임\|fork)`라 자산이 같으면 같아서, id만 보면 이 변화가 통째로 「그대로」로 읽힌다. 대조가 그 지문을 세션까지 들고 간다 |

### O. 대조의 조직 축 (설계 §1.1) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-O1](../pkg/inventory/reconcile/reconcile_test.go) ✅** | 다른 조직의 자산이 선언·관측 어느 레인에든 섞임 | **대조하지 않고 중단한다**(`ErrOrgMismatch`). 그냥 두면 오류가 아니라 그럴듯한 결과가 나온다 |
| [IC-O2](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 식별자에 조직이 빔 / 빈 조직으로 엔진 열기 | 둘 다 거부한다. 빈 것은 「아무 조직」이 아니라 「모른다」다 |
| [IC-O3](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 스냅샷에서 관측 자산을 뽑음 | 엔진이 조직을 붙인다. 붙이는 자리가 하나여야 조직 없는 식별자가 안 생긴다 |
| [IC-O4](../pkg/inventory/reconcile/edge_test.go) ✅ | 다른 조직의 선언 엣지 | 자산과 같은 규칙으로 중단한다 |
| [IC-O5](../pkg/inventory/reconcile/edge_test.go) ✅ | 관측 엣지(조직 없음) | 엔진이 붙인다. 안 붙이면 선언과 영영 안 맞아 전부 UNDECLARED로 올라온다 |

### L. 행 수준 보안 (설계 §2.2) ✅: Postgres
| TC | Given → When | Then |
|---|---|---|
| **[IC-L1](../pkg/inventory/decision/rls_test.go) ✅** | 앱 롤로 붙어 **org 조건 없는 날것의 질의** (핸들 격리가 우회된 상황) | 남의 조직 행이 **0건**이다. DB가 막는다. 이 케이스가 통과하지 않으면 더한 한 겹은 없는 것이다 |
| [IC-L2](../pkg/inventory/decision/rls_test.go) ✅ | 남의 조직 이름으로 INSERT | 거부한다(`WITH CHECK`). 읽기만 막으면 안 보이는 행이 들어와 쌓인다 |
| [IC-L3](../pkg/inventory/decision/rls_test.go) ✅ | 자기 조직 판정 조회 | 그대로 보인다. 막는 것만 재면 전부 막아도 통과한다 |
| **[IC-L4](../pkg/inventory/decision/rls_test.go) ✅** | 슈퍼유저로 붙고 `PQCATON_REQUIRE_RLS=1` | **저장소가 열리지 않고, 빈 스키마에 표를 만들지도 않는다**. 걸어 놓고 안 무는 것이 가장 위험한 거짓 안심이다 |

> **실행**: `PQCOTA_TEST_DSN`이 있을 때만 실행됩니다. 케이스가 슈퍼유저 DSN으로 앱 롤(`NOSUPERUSER NOBYPASSRLS`)을
> 만들어 그 롤로 다시 붙습니다. **슈퍼유저로는 무엇을 걸어도 통과하므로 그 조건에서는 아무것도 재지 못합니다.**

### LS. 로컬 스캔의 정직성 (`pkg/inventory/localscan`) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-L5](../pkg/inventory/localscan/localscan_test.go) ✅** | `/proc`을 열 수 없음(비-리눅스) | **중단하고 대안을 알려 준다**. 그 상태로 대조하면 선언 자산이 전부 UNOBSERVED로 나오고 리포트에 「관측이 완전합니다(`not seen: nothing`)」라고까지 적힌다 |
| [IC-L6](../pkg/inventory/localscan/localscan_test.go) ✅ | `/proc`은 열렸으나 접근 가능 0(권한) | 결과는 보여 주되 **「없는 것이 아니라 못 본 것」**이라고 알려 준다 |
| [IC-L7](../pkg/inventory/localscan/localscan_test.go) ✅ | 정상 스캔 | 조용하다. 막는 것만 재면 전부 막아도 통과한다 |
| **[IC-L8](../pkg/inventory/localscan/localscan_test.go) ✅** | 기본이 아닌 노드 이름을 줌 | **경고한다**. 이름표일 뿐 관측 대상이 아니다. 이름이 맞으면 대조까지 되어 **다른 기계의 관측으로 CONFIRMED가 나온다** |

### S. 자산 스코프 거버넌스 (설계 §1.6) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-S1](../pkg/inventory/scope/scope_test.go) ✅** | 상위 계층 exclude 뒤에 하위 계층 include | **하위 계층의 것이 적용된다**. pqcota의 「매치되는 마지막 규칙이 결정한다」가 그대로 상속 규칙이다. 순서를 뒤집으면 결과도 뒤집힌다 |
| [IC-S2](../pkg/inventory/scope/scope_test.go) ✅ | 지금 정책 vs 제안된 계층 합본 | **바뀐 규칙만** 리뷰에 올린다. exclude 추가는 근거 필수 |
| [IC-S3](../pkg/inventory/scope/scope_test.go) ✅ | 규칙이 사라짐 | 리뷰에는 올리되 근거 필수는 아니다. 넓어지는 방향은 성격이 다르다 |
| [IC-S4](../pkg/inventory/scope/scope_test.go) ✅ | note만 고친 규칙 | 같은 규칙으로 본다. 설명을 다듬었다고 재승인을 받으면 리뷰가 잡음으로 찬다 |
| **[IC-S5](../pkg/inventory/scope/scope_test.go) ✅** | 확정된 정책을 CSV로 냄 | **pqcota `LoadAssetPolicy`가 그대로 읽는다**. 우리 형식을 만들면 「거버넌스가 확정한 정책을 pqcota가 집행한다」가 거짓이 된다 |
| [IC-S6](../pkg/inventory/scope/scope_test.go) ✅ | 정책이 뺀 자산 | **이름으로** 보여 준다(pqcota는 수만 센다). 관측을 걸러낸 것이므로 지금도 실재하는 것이다 |
| **[IC-S7](../pkg/inventory/scope/scope_test.go) ✅** | 제외 자산을 뺀 규칙의 마지막 기록이 유효한 승인 · 만료된 승인 · 철회 · 철회 뒤 재추가 · 종류 없는 옛 기록인 경우, 그 자산의 판정만 있는 경우, 기록이 없는 경우 | **제외는 영구 면제가 아니다.** 유효한 승인만 올라오지 않는다. 만료는 「승인 만료」, 철회는 「유효한 승인 없음」, 옛 기록은 「확인할 수 없음」이다. 자산의 판정은 제외의 승인이 아니다. 다시 추가하면 새 승인 시각으로 본다 |
| [IC-S8](../inventory/cmd/pqcaton-scope/main_test.go) ✅ | 계층 파일을 쓰고 다시 읽음 | 같은 규칙이 나오고 **계층 이름은 파일 이름에서** 온다. 어긋나면 저장할 때마다 규칙이 조금씩 달라진다 |
| [IC-S9](../inventory/cmd/pqcaton-scope/main_test.go) ✅ | 계층 파일 저장 | 쓰다 만 파일을 남기지 않는다. 잘린 CSV가 남으면 다음에 열 때 규칙이 통째로 사라진 것처럼 보인다 |
| **[IC-S10](../inventory/cmd/pqcaton-scope/main_test.go) ✅** | note만 고치고 세션 재개 | 적어 둔 판정이 남는다(동일성은 `RuleID`, note는 넣지 않는다). 고칠 때마다 다시 적게 하면 아무도 화면에서 안 고친다 |
| **[IC-S11](../inventory/cmd/pqcaton-scope/main_test.go) ✅** | 계층에 **못 보던 변경**이 생김 | 그 계층의 일괄 결론을 **지운다.** 그대로 두면 방금 넣은 exclude가 **누가 승인한 적 없는 근거를 달고** 확정을 통과한다 |
| [IC-S12](../inventory/cmd/pqcaton-scope/main_test.go) ✅ | 정책이 그대로인 채 세션 재개 | 서명도 그대로다. 새로고침마다 지우면 사람이 서명 칸을 계속 다시 채운다 |
| [IC-S13](../inventory/cmd/pqcaton-scope/main_test.go) ✅ | 빈 조직으로 `open` | 열리지 않는다. 저장소들과 같은 규칙이다 |
| [IC-S14](../inventory/cmd/pqcaton-scope/main_test.go) ✅ | 계층 파일 경로 | **계층 이름은 파일 이름에서 온다**. 그 이름이 곧 일괄 판정의 식별자라, 어긋나면 승인 단위가 흩어진다 |
| **[IC-S15](../pkg/inventory/scope/scope_test.go) ✅** | 원장에 그 규칙의 **계획 선택 행만** 있는 제외, 승인 뒤에 계획 선택 행이 쌓인 제외 | 앞의 것은 「승인이 아예 없다」로 올라오고, 뒤의 것은 승인이 그대로 유효하다. **계획 선택 행은 판정이 아니다.** 종류를 보지 않고 대상으로 덮으면 결론이 빈 행이 승인을 대신한다 |
| [IC-S16](../pkg/inventory/scope/digest_test.go) ✅ | 정책 지문: note · 주석 줄 · 빈 줄 · 머리글 · 칸 앞 공백만 다른 두 정책 | 지문이 같다. 판정에 쓰이지 않는 것이 지문을 바꾸면 설명을 다듬을 때마다 「정책이 바뀌었다」가 뜬다 |
| **[IC-S17](../pkg/inventory/scope/digest_test.go) ✅** | 같은 규칙을 순서만 바꾼 두 정책(exclude와 include) | 지문이 다르다. 상류가 고르는 자산도 실제로 다르다(매치되는 마지막 규칙이 결정한다) |
| [IC-S18](../pkg/inventory/scope/digest_test.go) ✅ | 빈 칸과 `*` · 패턴의 대소문자 | 빈 칸과 `*`는 지문이 같다. 대소문자가 다르면 지문이 다르다(상류 glob이 가린다) |
| **[IC-S19](../pkg/inventory/scope/digest_test.go) ✅** | 정책 파일 없음 · 빈 경로 · 규칙 0개 파일 · 읽을 수 없는 파일 · 형식이 틀린 파일 | 앞의 셋은 지문이 같다. 뒤의 둘은 **빈 정책이 되지 않고 오류다.** 빈 정책으로 읽으면 깨진 정책이 「제한 없음」으로 비교를 통과한다 |
| **[IC-S20](../pkg/inventory/report/provenance_test.go) ✅** | 같은 결과 폴더를 정책을 걸고 대조 · 상류에 정책을 걸어 적재 · 정책 없이 적재 | **대조한 근거의 v1 지문은 정책을 걸어도 정책 없이 적재한 상류의 것과 바이트까지 같다(이슈 #15).** 정책으로 걸러 적재한 상류의 지문과는 다르다. 관리 여부는 읽을 때 정하므로 정책을 바꿔도 다시 적재하지 않는다 |
| **[IC-S21](../pkg/inventory/upstream/upstream_test.go) ✅** | 정책 B로 걸러 적재한 상류 이력에서 B로 대조한 근거를 찾음 · 정책 없이 적재한 뒤 · 그 뒤 B로 다시 적재 · 근거 없음 · 한 노드의 관리 자산이 0개인 정책으로 대조하고 그 노드만 적재하지 않음 · 적재한 뒤 | **정책 없이 적재한 스냅샷이 노드의 최신일 때만 통과한다(이슈 #15).** 찾는 지문은 대조한 정책에 따라 달라지지 않는다. B로만 적재했으면 모두 빠진 것으로 나오고, 정책 없이 적재하면 모두 찾힌다. B로 다시 적재하면 남아 있어도 **노드의 최신이 아니므로** 빠진 것으로 나온다. 근거가 없으면 증명된 것이 아니다. **확인 대상은 결과 폴더의 모든 원천 노드다.** 관리 자산이 0개인 노드도 적재하지 않았으면 거절한다 |
| **[IC-S22](../pkg/inventory/upstream/reconcile_test.go) ✅** | 정책 없이 적재한 pqcota 이력을 B로, 정책 없이 대조 · B로 걸러 적재한 이력을 B로 대조 · 정책 없이 적재한 뒤 B로 다시 적재하고 대조 · 근거 없는 결과 폴더 | **화면과 명령이 함께 쓰는 판정(`upstream.Reconcile`)이다.** 차례로 통과(확인 시각 · 조직 · 노드별 지문의 기록, 정책이 달라도 같은 스냅샷) · `ErrMissing`(`-scope-assets`로 적재했을 수 있다고 알린다) · `ErrMissing`과 `ErrRevert`(있지만 최신이 아님) · `ErrNothingToVerify`다 |
| **[IC-S23](../pkg/inventory/upstream/reconcile_test.go) ✅** | 조회 하나하나는 제한보다 짧지만 합이 넘는 이력 · 제한 안에 끝나는 이력 | **대조 전체가 제한 시간 하나에 묶인다.** 앞은 제한 시간에 바로 `ErrUnreachable`(timed out)로 돌아오고, 뒤는 통과한다. 노드마다 시간을 새로 주지 않는다 |
| **[IC-S24](../pkg/inventory/upstream/reconcile_test.go) ✅** | 호스트 · 사용자 · 비밀번호를 실은 오류로 실패하는 이력에 Reconcile · Probe, 읽히는 이력에 Probe, 빈 DSN · 닿지 않는 DSN으로 OpenPg | **조회 오류는 연결 정보 없이 분류만 남긴다.** 실패는 모두 `ErrUnreachable`이고 그 값들이 없다. 읽히는 이력은 통과한다. 빈 DSN은 `ErrNoDSN`이다 |
| **[IC-S25](../pkg/inventory/upstream/upstream_test.go) ✅** | 같은 결과를 한 규칙 판으로 두 번 정규화 · 옛 판과 v5로 정규화 · v3 이력(pqcota v0.11.0)과 v4 이력(v0.12.0 ~ v0.28.0)을 이 판의 근거(v5)로 확인 · 그 뒤 v5로 다시 적재 | **규칙 판은 스냅샷 지문의 입력이다.** 같은 규칙 판이면 지문이 같고(알고리즘은 호환된다), 판이 다르면 지문도 다르다. v3 · v4 이력에서는 모든 참조가 빠진 것으로 나오고, v5로 다시 적재하면 옛 스냅샷이 남아 있어도 통과한다 |
| **[IC-S26](../pkg/inventory/upstream/reconcile_pg_test.go) ✅** | 실제 pqcota Postgres 이력(`PQCOTA_TEST_DSN`)에 정책 없이(A) → 정책 B → 같은 결과를 A로 → web-01을 다시 수집해 두 노드를 B로 → 옛 결과를 A로 → 새 결과를 A로 적재 · 다른 조직의 이력 | **노드의 최신은 마지막 관측이다.** A 뒤 최신은 A이고 A의 대조가 통과한다. B 뒤 A는 `ErrMissing` · `ErrRevert`이고 두 노드가 `Reload`(이 결과를 다시 적재하면 풀림)다. 같은 결과를 A로 다시 적재하면 새 관측이 생기고(pqcota v0.27.0, X → Y → X) 스냅샷 본체는 새로 만들지 않으며 처음의 A가 다시 최신이 된다. 대조는 A로든 B로든 통과한다(찾는 스냅샷이 정책에 따라 달라지지 않는다, 이슈 #15). web-01을 다시 수집해 두 노드를 B로 적재한 뒤 옛 결과를 든 폴더로 A를 대조하면 web-01은 `Newer`(이미 A로 적재돼 다시 보내도 풀리지 않음), db-01은 `Reload`이고, 새 결과를 든 폴더로 대조하면 둘 다 `Reload`다. 옛 결과를 A로 보내도 web-01의 최신은 옮겨지지 않고, 새 결과를 적재하면 A가 통과한다. 다른 조직의 이력은 찾지 못하고(`ErrMissing`만) `SameOrg`는 `ErrOrg`다 |
| **[IC-S27](../pkg/inventory/upstream/classify_test.go) ✅** | 상류 스키마 점검이 낸 「없음」(표 · 열) · 「권한 없음」(SELECT · USAGE, 없는 표가 함께 있어도) · 열고 난 뒤 조회의 SQLSTATE 42501 · 그 밖의 서버 오류 | **시작 점검은 스키마가 없는 것과 읽을 권한이 없는 것을 가른다.** 없으면 스키마 소유 역할로 `pqcota-inventory -init-schema`를 권하고, 권한이 없으면 초기화로 고쳐지지 않는다고 밝히며 초기화를 권하지 않는다. 42501도 권한 없음이다. 어느 분류에도 상류 문구의 표 · 스키마 이름을 싣지 않는다 |
| **[IC-S28](../pkg/inventory/upstream/classify_test.go) ✅** | 실제 Postgres(`PQCOTA_TEST_DSN`)에서 새 스키마와 화면 역할: 빈 스키마 · 표는 있고 SELECT 없음 · SELECT는 있고 스키마 USAGE 없음 · SELECT와 USAGE만 | **화면 계정의 시작 점검(pqcota v0.16.0).** 빈 스키마는 「스키마 없음」, 나머지 둘은 「권한 없음」이고 모두 `ErrUnreachable`이며 오류에 사용자 · 비밀번호 · 호스트가 없다. 이력 표 전부의 SELECT와 스키마 USAGE만 가진 계정은 연결과 Probe를 통과한다(조회 계정에 DDL 권한이 필요 없다) |
| **[IC-S29](../pkg/inventory/upstream/topology_test.go) ✅** | 경우를 다 든 이력 하나(양쪽에서 본 연결 · 받은 쪽만 본 연결 · 역할 미확인 · 등록되지 않은 주소 · 등록 노드 둘이 함께 쓰는 IP · IP가 아닌 주소 · 기록이 노드 ID를 든 상대 · 같은 앱 키의 라이브러리)를 등록 목록이 있을 때와 없을 때로. 그리고 메모리 이력에서 읽기 · 노드를 늘어놓지 못하는 저장소 | **이력의 요약 표는 상류가 그린 그림과 같은 것을 센다.** 그림은 상류 `RenderTopology`가 그리고 표는 같은 입력에서 만든다. 기록 수와 노드로 잇지 못한 상대의 수가 상류가 센 수와 같고, 표의 앱 · 라이브러리 · 상대가 모두 DOT에 있다. 상대는 그 IP가 등록 엔드포인트 하나에만 속할 때만 노드이고, 등록 목록이 없으면 IP로는 어느 노드에도 잇지 않는다. 노드를 늘어놓지 못하는 저장소는 거절한다 |
| **[IC-S30](../pkg/inventory/upstream/provenance_test.go) ✅** | 상류 적재(`ingest.IngestWith`)로 메모리 저장소와 실제 pqcota Postgres 이력에 넣은 결과: 서명 필드만 다른 같은 결과 두 사본(실제 서명이 아닌 시험 문자열), 한 노드의 수집 시각이 다른 결과 둘 | **pqcaton이 계산한 원천 결과 식별은 상류가 원장에 둔 식별과 같다.** 규칙 이름이 `history.ResultHashRule`과 같다. 노드마다 관측에 이어진 (규칙, 해시) 집합이 `SourceOf`로 계산한 집합과 같고, 하나하나가 `SourceResult`로 찾힌다. 두 사본은 식별 하나다. 서명 필드가 식별 계산에서 빠짐을 확인한다. 상류가 이 계산을 공개하지 않으므로 이름이 아니라 이 비교가 지킨다 |
| **[IC-S31](../pkg/inventory/upstream/revert_test.go) ✅** | 메모리 저장소와 실제 pqcota Postgres 이력: web-01은 정책 없이(A) 적재한 뒤 정책 B로, db-01은 A로 적재한 적 없음 · 그 뒤 지금 결과를 A로 · 그 뒤 web-01을 다시 수집해 두 노드를 B로 · 그 뒤 새 결과를 A로 적재 | **되돌림과 미적재가 섞이면 노드를 갈라 안내를 모두 낸다.** A의 대조는 `MissingError`(`ErrMissing` · `ErrRevert`)로 web-01을 「적재했지만 최신 아님」이면서 `Reload`로, db-01을 「적재 안 됨」으로 싣고, `Remedy`가 web-01의 이 결과를 다시 적재하라는 안내와 db-01의 결과를 적재하라는 안내를 함께 낸다. 지금 결과를 A로 적재하면 통과한다(pqcota v0.27.0). web-01을 다시 수집해 두 노드를 B로 적재한 뒤에는 옛 결과를 든 폴더가 web-01을 `Newer`(가장 최근 관측의 결과를 적재하라는 안내), db-01을 `Reload`로 싣고, 새 결과를 든 폴더는 둘 다 `Reload`로 싣는다. 새 결과를 A로 적재하면 통과한다 |
| **[IC-S32](../pkg/inventory/scope/node_test.go) ✅** | `node` 칸이 있는 정책과 없는 정책: 빈 node, 실제 노드 ID `*`, 쉼표가 든 note, 칸에 node 규칙의 동일성처럼 보이는 글자가 든 옛 규칙, 같은 규칙을 검토 세션에 거침 | **도구가 `node` 칸을 지우지 않는다(pqcota v0.27.0).** node 규칙이 있는 정책은 여섯 칸 머리글로 쓰고, 상류 파서로 다시 읽으면 그대로다. 없는 정책은 다섯 칸 그대로다. node가 없는 규칙의 `RuleID`는 바뀌지 않는다. node 규칙은 별도 형식(`node-rule/v1:`과 JSON 배열)이라 칸에 무엇이 들었든 옛 규칙과 동일성이 겹치지 않고 칸 경계도 섞이지 않는다. node만 다른 규칙(빈 값과 `*` 포함)은 다른 규칙이고, 옛 규칙을 node 규칙으로 바꾸면 리뷰에서 변경 두 건이다. 검토 세션을 거쳐도 node가 남는다 |
| **[IC-S33](../pkg/inventory/scope/node_test.go) ✅** | 같은 제외 규칙에 node가 없는 것과 `db-01` · `db-02` · `*`인 것, 여섯 칸 정책 파일 | **node 규칙이 있는 정책의 지문은 새 판이고, 없으면 그 전 값 그대로다.** node 규칙이 없으면 지문이 `scope-policy-v1:` 그대로라 영수증 · 세션에 이미 적힌 지문이 맞는다. 있으면 `scope-policy-v2:`이고, node만 다르거나 빈 값과 `*`만 다른 정책은 지문이 다르다. 파일 지문은 정책 지문과 같다 |
| **[IC-S34](../pkg/inventory/upstream/revert_test.go) ✅** | 메모리 저장소와 실제 pqcota Postgres 이력: 내용이 같고 수집 시각만 다른 web-01의 결과 r1 · r2를 정책 없이(A) 적재한 뒤 r2를 B로 적재, r1을 든 폴더를 A로 대조 | **되돌림은 대조한 폴더의 결과로 가른다.** r1과 r2의 A 관측이 같은 스냅샷을 쓰지만, r1을 든 폴더는 web-01을 `Reload`가 아니라 `Newer`로 싣는다. 실제로 r1을 A로 다시 보내도 최신은 B 그대로이고 A는 여전히 되돌림이다. 가장 최근 관측의 결과 r2를 A로 적재하면 통과한다 |
| [IC-S35](../inventory/cmd/pqcaton-scope/hint_test.go) ✅ | 공백 · 작은따옴표 · `$(…)` · `;`가 든 폴더에서 `close -o`, 기본 자리와 다른 상태 디렉토리 | 출력한 활성화 명령을 셸에 그대로 넣으면 후보 · 세션 · 조직 · 상태 디렉토리가 각각 한 인자로 전달된다. 인용할 글자가 없으면 따옴표 없이 적는다 |
| [IC-S36](../pkg/inventory/scope/scope_test.go) ✅ | 넓은 규칙과 좁은 규칙의 두 순서 · node 규칙 · include로 되돌렸다가 다시 뺀 자산 · 일치하지 않는 include가 뒤에 있는 정책 · include로 끝난 자산 | 제외한 자산마다 실제로 뺀 규칙(뒤에서부터 처음 일치하는 exclude)의 ID가 붙는다. node 규칙은 그 노드에만 걸린다. include로 끝난 자산은 제외가 아니다 |
| [IC-S37](../inventory/cmd/pqcaton-scope/review_test.go) ✅ | `close -judgments`가 쓴 원장을 그대로 `review`에: 승인 · 유효기간 경과 · 결론 없는 철회 · 재승인 · 자산의 판정만 있는 원장 · v0.44.0이 쓴 원장을 `-base` 있이, 없이 갱신 | 승인한 제외는 올라오지 않는다. 만료 · 철회 · 승인 없음 · 확인할 수 없음이 각각의 사유로 올라온다. v0.44.0의 원장은 `-base` 없이 다시 열어 확정하면 풀리고, `-base`를 주면 올라올 규칙이 없어 풀리지 않는다 |
| [IC-S38](../inventory/cmd/pqcaton-scope/review_test.go) ✅ | v0.44.0의 실행 파일이 확정한 세션 · 정책 · 원장 · 영수증(원장을 쓴 것 · 쓰지 않은 것 · 결론 없는 철회 · 라이브러리 칸에 `/`가 든 규칙)을 다시 `close` | 모두 「이미 확정함」이고 파일이 바뀌지 않는다. 세션의 내용을 고치면 거절한다. **원장의 행이 바뀌어도 지문은 앞 판과 같다** |
| [IC-S39](../pkg/inventory/scope/scope_test.go) ✅ | 라이브러리 `libcrypto.so.3/` · 앱 키 `usr/bin/x`인 제외와 라이브러리 `libcrypto.so.3` · 앱 키 `/usr/bin/x`인 제외. 서로 바꿈, 한쪽만 승인, v0.44.0이 두 규칙에 함께 쓰던 키의 기록 | 식별값이 다르고, 바꾸면 추가와 철회 두 건이다. **한쪽의 승인은 다른 쪽의 승인이 아니다.** v0.44.0까지 옛 키로 쓴 기록은 「확인할 수 없음」이고, 이 판이 다른 규칙에 쓴 기록은 보지 않는다. 앞의 두 칸에 `/`가 없는 규칙의 식별값은 그대로다 |
| [IC-S40](../pkg/inventory/scope/scope_test.go) ✅ | v0.44.0까지의 꼴인 세션: 라이브러리 칸에 `/`가 든 규칙 · 그것과 겹칠 수 있는 규칙 · 변경으로 오르지 못한 교체 · 철회 · `node` 조건이 있는 경로 규칙 · 겹칠 수 없는 규칙. 새 확정, `SaveJudgments`, 지문, 다시 세우기 | 앞의 넷은 새로 확정하지 않고 원장 파일도 생기지 않으며, 이미 확정한 것을 알아보는 지문은 구해진다. **다시 세울 때 결론 · 계층 결론 · 서명을 다른 규칙으로 옮기지 않는다.** 겹칠 수 없는 세션과 이 판의 세션은 확정된다 |
| [IC-S41](../inventory/cmd/pqcaton-scope/review_test.go) ✅ | v0.44.0의 실행 파일이 연 세션을 영수증 없이 처음 `close` | 규칙을 가릴 수 없으면 거절하고, 정책 · 원장은 생기지 않으며 세션도 그대로다. **다른 규칙의 식별값으로 승인이 남지 않는다.** 겹칠 수 없는 규칙만 든 세션은 확정된다 |

### C. confidence 스코어링 (§3.5): 부분
| TC | Given → When | Then |
|---|---|---|
| [IC-C1](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 상태별 | CONFIRMED > UNDECLARED > UNOBSERVED |
| [IC-C2](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 관측 finding의 evidence_strength=inferred-low | confidence 상한 하향(불확실 관측은 신뢰 낮춤) |
| IC-C3 ⏳ | 관측빈도·기간·선언신선도 실측 | f(...) 캘리브레이션(설계 §1.2, Phase 1 데이터 필요) |

### Q. 리뷰 큐 (§3.3②) ✅ / 부분
| TC | Given → When | Then |
|---|---|---|
| [IC-Q1](../pkg/inventory/reconcile/reconcile_test.go) ✅ | CONFIRMED + 고신뢰 | 자동통과 후보(일괄 승인 제안, 승인은 사람) |
| [IC-Q2](../pkg/inventory/reconcile/reconcile_test.go) ✅ | UNDECLARED | 필수 개별 리뷰, **최우선** |
| [IC-Q3](../pkg/inventory/reconcile/reconcile_test.go) ✅ | 저신뢰 CONFIRMED | 큐에 오르는 선택 판정. 필수가 아니므로 판정하지 않아도 확정된다 |
| IC-Q4 🔜 | 우선순위 = 위험도 × 영향 범위 × 데이터민감도 | 실측 프록시(현재 상태 기반 P1~3은 임시) |
| **[IC-Q5](../pkg/inventory/review/build_test.go) ✅** | 관측이 갱신되어 큐를 다시 세움 | 적어 둔 판정과 계획 표시가 남는다. 그때마다 다시 적게 하면 아무도 화면을 안 쓴다 |
| **[IC-Q6](../pkg/inventory/review/build_test.go) ✅** | 정책에 **못 보던 항목**이 생김 | 그 정책의 일괄 결론과 서명을 **지운다.** 새로 관측된 UNDECLARED는 사람이 본 적이 없다 |
| [IC-Q7](../pkg/inventory/review/build_test.go) ✅ | 사라진 항목 | 판정이 따라오지 않는다. 더는 올라온 것이 아니다 |
| **[IC-Q8](../pkg/inventory/reconcile/managed_test.go) ✅** | 제외 전용 · 혼합 · `NOT_EVALUATED` + `UNOBSERVED` | **큐는 관리 축을 신뢰도보다 먼저 본다.** 제외 전용은 신뢰도가 미평가라 `≥ 0.8` 비교에 넣으면 0으로 읽혀 필수 리뷰에 올라간다 - 관리하지 않기로 한 자산을 판정하라고 올리는 것이다. 큐에도 자동통과에도 넣지 않는다. 혼합은 관리 근거의 신뢰도로 가고, `NOT_EVALUATED` + `UNOBSERVED`는 지금대로 필수 리뷰다 |

### F. 리뷰-확정 상태기계 (§3.3③, 설계 §1.4) ✅: 핵심
| TC | Given → When | Then |
|---|---|---|
| [IC-F1](../pkg/inventory/decision/session_test.go) ✅ | 신규 판정 대상 | 상태 = **draft** |
| [IC-F2](../pkg/inventory/decision/session_test.go) ✅ | draft → in-review 전이 | 허용 |
| [IC-F3](../pkg/inventory/decision/session_test.go) ✅ | in-review에서 finalize (전 필수항목 판정 + 판정자 서명 有) | **finalized**. 이 리포의 finalized는 판정 세션이 닫혔다는 뜻이고 계약의 `FINALIZED`(실행 승인 완료)와 다르다 |
| [IC-F4](../pkg/inventory/decision/session_test.go) ✅ | 필수 항목 미판정 상태로 finalize 시도 | **거부**(전 필수 판정 전 불가) |
| [IC-F5](../pkg/inventory/decision/session_test.go) ✅ | 판정자 서명 없이 finalize | **거부** |
| [IC-F6](../pkg/inventory/decision/session_test.go) ✅ | 링/도메인 단위 부분 확정 | 허용(부분 finalize, §3.3③) |
| [IC-F7](../pkg/inventory/decision/session_test.go) ✅ | 정책 단위 판정(버전×링크모드 템플릿) | 동종 자산 일괄 적용(§3.4) / 예외만 엣지 단위 |
| [IC-F8](../inventory/cmd/pqcaton-decide/approval_test.go) ✅ | 승인자가 비었거나 공백뿐, 서명이 공백뿐, 둘 다 빔, 정상. 판정 세션과 자산 스코프 세션의 `close`, 앞 판이 빈 승인자로 확정한 세션을 같은 내용으로 다시 확정 | **승인자와 서명을 함께 요구하고 빈 칸만 알린다**(이슈 #11). 거절 코드는 `reviewer` · `signature`이고, 거절하면 세션 · 출력 · 원장 · 영수증이 그대로다. 앞 판의 확정은 영수증을 먼저 보므로 「이미 확정함」 그대로다 |

### D. 판정 영속화 (§3.6, 설계 §1.5) ✅: 파일과 Postgres
| TC | Given → When | Then |
|---|---|---|
| [IC-D1](../pkg/inventory/decision/judgment_test.go) ✅ | 판정 후 재수집(새 스냅샷) | 판정(사람의 결론)이 **그대로 붙어 있다**. 엣지 상태가 바뀌어도 결론은 남는다 |
| [IC-D2](../pkg/inventory/decision/judgment_test.go) ✅ | 근거 증거(BasisHash) 실질 변화 | **해당 판정만** 재검토 플래그(델타 리뷰), 나머지 유지 |
| [IC-D3](../pkg/inventory/decision/judgment_test.go) ✅ | 근거 불변 | 판정 유지(재리뷰 안 함) |
| [IC-D4](../pkg/inventory/decision/judgment_test.go) ✅ | stale 판정 + 만료 경과 | 신뢰도 감쇠 + 주기 재확인 플래그 |
| [IC-D5](../pkg/inventory/decision/pg_test.go) ✅ | 영속화(Postgres) 라운드트립 | Decision 보존(append-only, §1.2) |
| [IC-D6](../pkg/inventory/decision/file_test.go) ✅ | 같은 대상을 다시 판정 | **파일 원장도 쌓기만 한다**. 덮어쓰면 「언제 무엇으로 바뀌었나」가 사라진다(§1.2) |
| [IC-D7](../pkg/inventory/decision/file_test.go) ✅ | 다른 조직의 판정이 섞인 파일 | 읽지 않는다. 파일은 누구나 이어 쓸 수 있어, 거르지 않으면 격리가 파일 권한에만 기댄다 |
| [IC-D8](../pkg/inventory/decision/file_test.go) ✅ | 조직 없이 열기 · 아직 아무것도 없는 파일 | 조직 없이는 열리지 않는다(Mem·Pg와 같은 규칙). 빈 파일은 오류가 아니다 |
| [IC-D19](../pkg/inventory/review/basis_test.go) ✅ | 같은 관측을 두 번 · 규칙 판·대조 상태·신뢰도·정책·관측 지문·재수집 후보 여부를 하나씩 바꾸기 | 같으면 근거 해시가 같고, **여섯 가운데 하나라도 움직이면 달라진다.** 근거를 세는 자리는 `BasisOf` 하나다 |
| **[IC-D20](../pkg/inventory/review/basis_test.go) ✅** | **규칙 판은 그대로인데 관측 지문(또는 신뢰도)만 달라진 세션을 다시 열기** | **승인 서명이 지워진다.** 전에는 id와 상태만 비교해서, 델타 리뷰에는 올라오는 변화가 서명은 그대로 지나갔다. 승인자가 본 적 없는 근거에 이름이 남는 자리다 |
| [IC-D21](../pkg/inventory/review/basis_test.go) ✅ | 항목이 하나도 없는 세션에서 규칙 판만 바뀌기 | 서명이 지워진다. 항목별 비교만 하면 빈 큐에서는 전부 참이라 규칙 변경이 지나간다 |
| **[IC-D22](../pkg/inventory/decision/session_id_test.go) ✅** | **두 세션의 판정과 옛 빌드의 행(세션 id 없음)을 한 원장에 · 계획 id에서 세션 id를 읽어 원장을 찾기** | `BySessionID`가 그 세션의 판정만 돌려주고 다른 세션 것은 섞이지 않는다. **메모리·파일·Postgres 셋이 같은 답이다.** 빈 id로 찾으면 거절한다. 옛 행의 값이 비어 있어서, 그것으로 찾으면 세션이 아니라 「세션을 모르는 판정 전부」가 나온다. Postgres는 열과 `(org, session_id, seq)` 인덱스를 `ALTER TABLE … IF NOT EXISTS`로 더한다 |
| **[IC-D23](../pkg/inventory/decision/judgment_test.go) ✅** | 만료된 판정이 평가됨 · 미평가 · 계획 선택 행 | 평가된 것은 `Stale`·재확인이 서고 **숫자가 감쇠**한다. **미평가는 표시만 서고 숫자는 그대로다** - 재지 않은 값을 줄이면 「재 봤더니 더 낮아졌다」로 읽힌다. 계획 선택 행은 만료 계산에 아예 들어가지 않는다 |
| **[IC-D24](../pkg/inventory/decision/judgment_test.go) ✅** | 같은 자산에 판정 행 뒤에 계획 선택 행이 쌓임 · 계획 선택 행만 있는 자산 | **최신 판정과 델타 판정의 결과가 달라지지 않는다.** `LatestPerSubject`는 판정 행을 돌려주고, `DeltaReview`는 계획 선택 행에 재검토 표시를 붙이지 않는다. 옛 행(빈 종류)은 판정으로 읽는다 |
| **[IC-D25](../pkg/inventory/decision/file_test.go) ✅** | 파일 원장의 옛 줄(`ConfidenceEvaluated` 칸 없음) · 새 미평가 줄 · 계획 선택 줄 | 옛 줄은 **평가된 판정**으로 읽히고, 새 줄의 명시적 `false`는 그대로 보존된다. 새로 쓴 줄에는 부재가 없다. `Judgment`에 json 태그가 없어 `bool`로 두면 옛 줄의 부재가 `false`로 읽히고, 그러면 옛 판정 전부가 미평가로 둔갑해 만료 시 신뢰도가 감쇠되지 않는다 - wire 형식이 포인터로 받는다 |
| **[IC-D26](../pkg/inventory/decision/migrate_pg_test.go) ✅** | v0.17 모양의 Postgres 원장(`record_kind` · `confidence_evaluated` 열 없음)을 이 판이 엶 · 옛 행 하나 · 새 미평가 행 · 계획 선택 행 | 두 열이 `ADD COLUMN IF NOT EXISTS … DEFAULT`로 더해지고, **옛 행은 평가된 판정으로 이행**된다(기본값 `TRUE`). 새 행은 명시적으로 저장된다. 최신 판정은 계획 선택 행을 세지 않는다. 전용 스키마에서 돌아 공유 표의 모양을 흔들지 않는다. `PQCOTA_TEST_DSN`이 있을 때만 |
| **[IC-D27](../pkg/inventory/decision/schema_pg_test.go) ✅** | 같은 데이터베이스의 두 스키마에 같은 이름의 표(하나는 이 판의 모양, 하나는 옛 모양) · 각각을 보는 연결 | 옛 표를 보는 연결은 **준비되지 않았다**, 새 표를 보는 연결은 **준비됐다**. `to_regclass`가 고른 관계의 OID를 `pg_attribute`에 맞댄다 | 표 이름으로만 세면 앞은 다른 스키마의 열을 보고 준비됐다고 하고, 뒤는 열이 넷이라 준비되지 않았다고 한다. `PQCOTA_TEST_DSN`이 있을 때만 |
| **[IC-D28](../pkg/inventory/review/installations_test.go) ✅** | 근거 하나의 설치 경로만 바꿈 · 경로 칸을 비운 근거 | 경로가 바뀌면 **근거 해시가 바뀐다.** 경로를 모르는 근거의 해시는 칸이 생기기 전과 같다 | 경로가 다르면 다른 설치를 본 것이라 지난 판정 · 확인의 근거가 아니다 |
| **[IC-D29](../inventory/cmd/pqcaton-decide/scope_policy_test.go) ✅** | 정책 지문이 없는 옛 세션 파일을 `close`(-o · 표준출력) | 거절하고 새 세션을 열라고 안내한다. 계획도 세션도 쓰지 않는다 |
| **[IC-D30](../inventory/cmd/pqcaton-decide/scope_policy_test.go) ✅** | 정책 A로 연 세션을 정책 B로 · `-scope-assets` 없이 · 정책 A로 `close` | 앞의 둘은 거절하고 아무것도 쓰지 않는다. A면 확정하고 영수증이 형식 2로 A의 지문을 적는다 |
| [IC-D31](../inventory/cmd/pqcaton-decide/scope_policy_test.go) ✅ | 정책 없이 연 세션을 `-scope-assets` 없이 `close` | 확정하고 영수증이 형식 2로 규칙 0개의 지문을 적는다 |
| **[IC-D32](../inventory/cmd/pqcaton-decide/scope_policy_test.go) ✅** | `open`을 `-scope-assets`와 함께 · 없이 | 세션에 실제로 읽은 정책의 지문(없으면 규칙 0개의 지문)이 적힌다. 지문 칸이 빈 세션은 나오지 않는다 |
| **[IC-D33](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅** | `activate-scope`를 인자가 모자라거나 겹치게 · 옛 인자로 · 손으로 고친 후보나 세션 파일로 · 다른 조직으로 · 확정된 그대로 · 같은 정책으로 다시 · `PQCATON_DSN` 없이 | **자산 스코프 세션이 확정한 정책만 활성화한다.** 고친 파일과 다른 조직은 `ErrNoCandidate`이고, 거절하면 기록이 늘지 않는다. 확정된 그대로면 두 지문 · 승인자(세션의 검토자) · 세션 ID가 한 줄로 남는다. pqcota 이력은 열지 않고, 판정 세션과 `-scope-assets` 파일은 그대로다. 같은 정책이면 아무것도 쓰지 않는다 |
| **[IC-D34](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅** | `baseline`을 pqcota에 닿지 못하는 상태로 | **대조하지 못하면 기준선 회차를 열지 않는다.** `ErrUnreachable`이고 정책 · 세션이 그대로다 |
| **[IC-D35](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅** | `baseline`을 `-confirm-ingest`로 · 지문 있는 세션에서 · pqcota가 다른 정책으로 적재됨 · 지금 정책으로 적재됨 | **기준선도 같은 대조를 거친다.** 지원 종료 오류 · `ErrNotBaseline` · `ErrMissing`(아무것도 쓰지 않음)이고, 마지막은 새 세션이 지금 정책의 지문을 들고 basis가 upstream-verified다 |
| **[IC-D36](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅** | 활성화 기록이 없는 저장소에서 `activate-scope -dry-run`과 `scope-status`, 이어서 채택 · 같은 정책 채택 · 다른 정책 채택 · 후보 활성화, 그리고 `PQCATON_DSN` 없이 `scope-status` | `-dry-run`은 쓰지 않는다. 채택하기 전의 후보는 `-dry-run`이든 아니든 `ErrNoActivePolicy`다. 다른 정책의 채택은 `ErrPolicyAdopted`다. `scope-status`는 활성화 번호 · 적용 지문 · 파일 지문 · 승인자 · 시각과, 세션을 주면 세션 지문 · 세션 ID · 잠금을 한 줄씩 적는다. 기록이 없으면 `none`이다 |
| **[IC-D37](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅** | 대조하는 동안 결과 폴더에 파일이 생기는 pqcota 이력으로 `baseline` | **입력 스냅샷은 대조보다 먼저 뜬다.** 대조가 통과해도 잠금 안에서 `ErrStale`로 거절하고 정책 · 세션 · 처리 기록이 그대로다. 대조하지 않은 입력으로 upstream-verified를 쓰지 않는다 |
| **[IC-D38](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅** | `baseline`에 `-org`와 다른 `-upstream-org` · 다른 조직의 판정 세션 | **pqcota 이력의 조직은 판정 조직이다.** 앞은 이력을 열지 않고, 뒤는 조회하지 않고 `ErrOrg`이며 정책 · 세션이 그대로다 |
| **[IC-D39](../pkg/inventory/decl/decl_test.go) ✅** | `expect_at`이 없는 줄 · `src` · `dst`인 줄 · 등록하지 않은 주소가 여는 쪽인 `dst` 줄을 저장하고 다시 읽음 → `expect_at`을 모르는 값으로 고침 | **통신 엣지는 어느 노드의 기대인지를 적을 수 있고, 적지 않은 줄은 전과 같은 바이트다.** 왕복에서 값이 그대로 남고 값이 없는 줄에는 칸이 생기지 않는다. 모르는 값은 「어느 쪽에서든」으로 읽지 않고 읽기를 멈춘다. 받는 노드의 기대는 여는 쪽이 등록하지 않은 주소여도 「보내는 쪽 노드가 관리 대상이 아닙니다」로 짚지 않고, 쪽을 적지 않은 줄과 여는 쪽 줄은 전처럼 짚는다 |

### W. 저장 안전성 (`pkg/inventory/store`) 🔶: 저장소 계층 완료, 화면 연결 전
화면과 명령이 파일을 바꿀 때 지나가는 한 길입니다. 상용 지원은 Linux 로컬 파일시스템뿐입니다.

| TC | Given → When | Then |
|---|---|---|
| [IC-W1](../pkg/inventory/store/state_test.go) ✅ | 상태 디렉토리를 처음 엶 | 디렉토리(0700)와 무작위 상태 ID(0600)를 만든다. 다시 열면 같은 ID를 읽고, 다른 상태 디렉토리는 다른 ID를 받는다 |
| [IC-W2](../pkg/inventory/store/state_test.go) ✅ | 상태 디렉토리가 0700보다, 안의 파일이 0600보다 넓음 | **열지 않고 `chmod`를 안내한다.** 권한을 고쳐 주지도 않는다. 넓은 권한은 이미 누가 읽었을 수 있다는 뜻이라 아무 표시 없이 좁히면 그 사실이 묻힌다 |
| [IC-W3](../pkg/inventory/store/state_test.go) ✅ | 심볼릭 링크인 상태 디렉토리 · 하드 링크가 둘인 상태 파일 · 안에 든 심볼릭 링크 | 모두 거부한다. 다른 이름을 거쳐 바뀌면 이쪽이 모르는 변경이 된다 |
| [IC-W4](../pkg/inventory/store/state_test.go) ✅ | 다른 사용자가 소유한 상태 디렉토리 | 거부한다. rename으로 교체하면 소유자가 바뀐다 |
| [IC-W5](../pkg/inventory/store/state_test.go) ✅ | 서버가 실행 잠금을 쥔 채 명령이 같은 상태 디렉토리를 씀 | 명령은 **기다리지 않고** 거부된다. 서버가 놓으면 잡힌다. 같은 상태 디렉토리로 서버 둘도 같은 이유로 막힌다 |
| [IC-W6](../pkg/inventory/store/state_test.go) ✅ | 대상 디렉토리를 다른 상태 디렉토리로 씀 · 상태 디렉토리와 함께 옮긴 데이터 | 잠금 파일에 적힌 상태 ID가 다르면 거부하고 `-state-dir`를 안내한다. 함께 옮긴 데이터는 그대로 열린다. 경로가 아니라 ID로 본다 |
| [IC-W7](../pkg/inventory/store/state_test.go) ✅ | 다른 요청이 대상 잠금을 쥠 | 정해진 시간까지 기다린다. 그 안에 풀리면 잡고, 못 잡으면 「다른 저장이 진행 중」으로 끝나며 그동안 잡은 잠금도 놓는다 |
| [IC-W8](../pkg/inventory/store/platform_test.go) ✅ | NFS · CIFS · SMB 위의 상태 디렉토리 | 시작하지 않는다. 잠금과 rename의 원자성을 믿을 수 없다. 로컬 파일시스템은 지나간다 |
| [IC-W9](../pkg/inventory/store/file_test.go) ✅ | 파일 교체 | 준비 파일을 다 쓰고 fsync한 뒤 rename으로 바꿔 끼운다. 있던 파일의 권한은 이어받고 새 파일은 0600이다. 끝나면 준비 파일이 남지 않는다. 남이 읽을 수 있는 파일은 경고만 한다 |
| [IC-W10](../pkg/inventory/store/file_test.go) ✅ | 심볼릭 링크 · 하드 링크 둘 · 남의 소유 · group/other 쓰기 권한인 대상 | 쓰지 않고, 대상은 한 바이트도 바뀌지 않는다. 쓰기 권한이 열린 파일은 남이 이미 바꿨을 수 있다 |
| [IC-W11](../pkg/inventory/store/file_test.go) ✅ | 준비 파일 쓰기 · fsync · rename · 디렉토리 fsync 앞에서 멈춤 | 대상은 옛 내용이거나 새 내용이다. 반쯤 쓴 내용은 보이지 않는다. 남은 준비 파일은 지우지 않는다(누가 만든 것인지는 기록이 정한다) |
| [IC-W12](../pkg/inventory/store/file_test.go) ✅ | 준비 파일 자리에 파일이나 심볼릭 링크가 있음 | 만들지 않고 따라가지도 않는다. 있던 것은 그대로 남는다 |
| [IC-W13](../pkg/inventory/store/txn_test.go) ✅ | 확정 한 번(계획 교체와 백업 · 세션 교체 · 원장 추가 · 영수증 생성) | 함께 끝난다. 끝나면 준비 파일도 트랜잭션 기록도 남지 않는다. 기록과 준비 파일은 0600이다 |
| **[IC-W14](../pkg/inventory/store/txn_test.go) ✅** | 기록 쓰기 · 준비 파일 · PREPARED 전환 · 항목마다 · rename · 원장 절반 · 기록 삭제 앞에서 멈춘 뒤 다시 엶 | **확정 전이거나 확정 후다. 그 중간은 없다.** PREPARED 전에 멈추면 기록에 적힌 준비 파일만 걷고, 그 뒤면 끝까지 간다. 확정 전으로 돌아간 뒤에는 같은 확정을 다시 할 수 있다 |
| [IC-W15](../pkg/inventory/store/txn_test.go) ✅ | 기록에 없는 준비 파일 | 지우지 않고 멈추며 그 파일을 이름으로 알린다. 누가 만든 것인지 가릴 수 없다. 복구는 기록에 열거된 것만 걷는다 |
| **[IC-W16](../pkg/inventory/store/txn_test.go) ✅** | 원장에 추가분이 반만 쓰이고 멈춤 | **자르지 않고** 남은 바이트를 이어 쓴다. 원장은 한 번도 짧아지지 않고, 추가분은 정확히 한 번 들어간다. 상태 보기는 판정 `partial`로 보인다 |
| [IC-W17](../pkg/inventory/store/txn_test.go) ✅ | 반만 쓰인 원장의 넘친 바이트가 다름 · 기준 길이 앞부분이 바뀜 · 추가분 뒤에 남의 바이트 | 복구 필요로 멈춘다. 원장은 한 바이트도 바뀌지 않는다 |
| **[IC-W18](../pkg/inventory/store/txn_test.go) ✅** | 확정 도중 대상이 밖에서 바뀜 | 덮어쓰지 않고 복구 필요로 멈추며, 뒤의 항목(원장, 영수증)도 적용하지 않는다. 상태 보기는 파일 · 기대 해시 · 지금 해시 · 준비 파일을 보이고, 진단 묶음을 0600으로 새로 내보낸다(파일 내용은 담지 않는다). 그동안 그 디렉토리의 다른 저장은 막힌다 |
| [IC-W19](../pkg/inventory/store/txn_test.go) ✅ | 같은 원장에 동시에 쓰는 요청 여럿 | 차례로 들어간다. 줄이 섞이거나 빠지거나 두 번 들어가지 않는다 |
| **[IC-W20](../pkg/inventory/store/receipt_test.go) ✅** | 같은 세션을 같은 내용으로 다시 확정 · 서버를 다시 띄운 뒤 다시 확정 | 첫 확정이 영수증(0600)을 남긴다. 다시 확정하면 아무것도 다시 쓰지 않고 이전 결과를 돌려준다. **원장에 판정이 두 번 쌓이지 않는다.** 동일성은 종류 · 조직 · 세션 ID이고 내용은 영수증에 해시로만 적는다 |
| [IC-W21](../pkg/inventory/store/receipt_test.go) ✅ | 같은 세션을 다른 내용으로 다시 확정 | 거부하고 새 세션을 열라고 알린다. 아무것도 바뀌지 않는다 |
| [IC-W22](../pkg/inventory/store/receipt_test.go) ✅ | 확정된 세션의 일반 저장 | 막는다. 확정한 뒤에 세션이 바뀌면 영수증이 가리키는 것과 화면이 다르다. 다른 세션의 저장은 지나간다 |
| [IC-W23](../pkg/inventory/store/receipt_test.go) ✅ | 다른 세션이 뒤에 같은 출력을 확정한 뒤 앞 세션을 다시 확정 | 「다른 세션의 후속 확정으로 대체됨」으로 알리고 다시 쓰지 않는다. 오류가 아니다 |
| [IC-W24](../pkg/inventory/store/receipt_test.go) ✅ | 확정한 출력을 손으로 고침 · 원장 구간이 영수증과 다름 | 복구 필요로 알리고 다시 쓰지 않는다 |
| **[IC-W25](../pkg/inventory/store/receipt_test.go) ✅** | 영수증을 쓰기 직전에 멈춤 · 같은 세션을 동시에 두 번 확정 | 다시 열어 복구하면 영수증까지 끝나고, 그 뒤 같은 확정은 이전 결과다. 동시에 두 번이면 한쪽만 쓰고 다른 쪽은 이전 결과를 받는다. 어느 쪽이든 판정은 원장에 한 번만 들어간다 |
| [IC-W26](../pkg/inventory/store/receipt_test.go) ✅ | 종류 · 조직 · 세션 ID에 경로 구분자 · 「..」 · 빈 값 | 받지 않는다. 영수증 경로가 상태 디렉토리 밖으로 나가지 않는다 |
| **[IC-W27](../pkg/inventory/store/rev_test.go) ✅** | 세션 · 레이어 · 관측 파일의 한 바이트, 관측 파일의 추가 · 이름 바꿈, 입력의 자리, 「없음」과 「빈 파일」 | 하나라도 다르면 rev(화면이 본 입력의 지문)가 다르다. 입력이 같으면 rev가 같다. 저장 요청의 rev가 지금과 다르면 화면이 오래된 것이다 |
| [IC-W28](../pkg/inventory/store/rev_test.go) ✅ | 읽는 동안 입력이 바뀜 | 다시 읽어 바뀐 뒤의 rev를 낸다. 계속 바뀌면 「읽는 동안 바뀌었다」로 끝난다. 반쯤 바뀐 상태의 rev는 내지 않는다 |
| [IC-W29](../pkg/inventory/store/rev_test.go) ✅ | 크기와 수정 시각은 그대로 두고 내용만 바꿈 | rev가 바뀐다. 캐시하지 않고 매번 내용을 읽는다 |
| **[IC-W30](../pkg/inventory/store/check_test.go) ✅** | 같은 오래된 화면에서 동시에 저장 · rev 없음 · 확인한 것과 다른 확정 내용 · 잠근 대상 밖의 파일 | **rev는 저장 잠금 안에서 견준다.** 동시에 저장하면 하나만 쓰이고 나머지는 「화면이 오래됐다」로 거부된다. rev가 없거나 다르면, 확정 내용이 확인한 것과 다르면, 잠그지 않은 파일을 쓰려 하면 쓰지 않는다. 이미 같은 내용으로 확정됐으면 rev가 낡았어도 이전 결과다 |
| [IC-W31](../pkg/inventory/store/check_test.go) ✅ | 링크는 그대로인 채 대상 파일만 바뀜 · 링크가 끊김 · 입력 디렉토리 자체가 링크 · 안쪽의 디렉토리 링크 | 앞의 셋은 rev가 바뀐다. 링크가 가리키는 파일의 내용까지 본다. 안쪽의 디렉토리 링크는 따라가지 않고 거부한다 |
| [IC-W32](../pkg/inventory/store/check_test.go) ✅ | 영수증의 벽시각이 거꾸로 적힘 | 확정의 앞뒤는 영수증 순번으로 가린다. 뒤에 확정한 세션이 대체한 쪽이다 |
| **[IC-W33](../inventory/cmd/pqcaton-decide/main_test.go) ✅** | `pqcaton-decide close`에 `-judgments`만 주고 `-o`는 안 줌 | 거부하고 아무것도 쓰지 않는다. 원장과 표준출력은 한 트랜잭션으로 묶이지 않는다. 둘 다 없으면 예전처럼 표준출력으로만 계획을 내고 원장 · 영수증은 쓰지 않는다 |
| **[IC-W34](../inventory/cmd/pqcaton-decide/main_test.go) ✅** | `close -o plan.json -judgments …`를 두 번 | 세션 · 계획 · 판정 원장 · 영수증을 화면과 같은 트랜잭션으로 쓴다. 두 번째는 아무것도 다시 쓰지 않는다. 표준출력은 비어 있다 |
| [IC-W35](../inventory/cmd/pqcaton-decide/main_test.go) ✅ | 화면이 떠 있는 동안 `close -o` | 기다리지 않고 거부되며 아무것도 쓰지 않는다 |
| [IC-W36](../inventory/cmd/pqcaton-scope/main_test.go) ✅ | `pqcaton-scope close`(`-judgments`만 · `-o`로 두 번) | 리뷰 확정과 같은 규칙이다. `open`이 세션 ID를 박는다 |
| **[IC-W38](../pkg/inventory/store/check_test.go) ✅** | 처음 rev를 견준 뒤, 저장 · 확정이 입력을 읽는 사이에 손 편집이 입력을 바꿈 | 첫 기록을 쓰기 직전에 다시 견주어 「화면이 오래됐다」로 멈춘다. 기록도 쓰지 않고, 밖에서 바꾼 내용은 그대로 남는다. 그 뒤에 바뀐 대상 파일은 기록의 적용 전 해시가 막는다 |
| **[IC-W39](../pkg/inventory/store/verify_test.go) ✅** | 확정 전 · 확정 뒤 · 계획을 손으로 고침 · 원장 구간을 잘라 냄 | **확정 상태는 영수증이 있는지가 아니라 출력 해시와 원장 구간으로 판정한다**(`VerifyFinalized`). 미확정 · 확정됨 · 복구 필요 · 복구 필요다. 판정은 아무 파일도 바꾸지 않고 기록도 남기지 않는다 |
| [IC-W40](../pkg/inventory/store/verify_test.go) ✅ | 출력 디렉토리에 잠금 파일이 없음 | 만들지 않고 잠그지 않은 채 판정한다. 읽기가 남의 디렉토리에 파일을 남기면 안 된다 |
| **[IC-W41](../pkg/inventory/store/verify_test.go) ✅** | 확정 뒤 다른 요청이 대상 잠금을 쥠 · 끝나지 않은 기록이 그 디렉토리를 건드림 | 기다리다 `ErrTargetBusy` · `ErrInProgress`다. 어느 쪽도 「복구 필요」로 단정하지 않는다 |
| **[IC-W42](../pkg/inventory/store/verify_test.go) ✅** | 뒤 세션이 같은 계획을 다시 확정 · 뒤 영수증의 순번을 앞보다 작게 고침 | 앞 세션은 대체됨, 뒤 세션은 확정됨이다. 순번이 설명되지 않으면 앞 세션은 복구 필요다 |
| **[IC-W43](../pkg/inventory/store/verify_test.go) ✅** | 영수증이 아직 없는데 다른 요청이 대상 디렉토리를 쥠 | **대상 잠금은 영수증을 처음 읽기 전에 잡는다.** 기다리다 `ErrTargetBusy`다. 읽고 나서 잠그면 그 사이 끝난 확정을 놓친 「미확정」이 나간다 |
| **[IC-W44](../pkg/inventory/store/verify_test.go) ✅** | 두 세션이 같은 계획을 번갈아 확정하는 동안 판정을 거듭함 | 확정됨 · 대체됨 · 확인할 수 없음만 나온다. 「복구 필요」나 「미확정」으로 잘못 판정하지 않는다 |
| **[IC-W45](../pkg/inventory/store/txn_test.go) ✅** | 없는 파일만 만들기(Create)에 이미 있는 파일을 섞음 | `ErrExists`이고 아무것도 쓰지 않는다. 있는 파일은 그대로, 없던 파일도 생기지 않는다 |
| **[IC-W46](../pkg/inventory/store/round_test.go) ✅** | 확정한 세션에서 새 회차를 열고, 새 세션을 저장해 세션 파일이 또 바뀜 · 옛 세션의 같은 확정을 다시 보냄 | 새 회차는 확정한 세션에서만, 한 번만 열린다. 새 세션 파일과 회차 표지가 함께 남고, 옛 세션은 「복구 필요」가 아니라 「대체됨」이다. 옛 확정을 다시 보내도 아무것도 쓰지 않는다. 넘겨받지 않은 출력(계획)이 밖에서 바뀌면 여전히 복구 필요다 |
| **[IC-W47](../pkg/inventory/store/round_test.go) ✅** | 새 회차를 여는 트랜잭션의 각 자리에서 멈추고 다시 열어 복구 | 세션 파일과 회차 표지가 함께 있거나 함께 없다. 옛 세션은 어느 경우에도 복구 필요로 읽히지 않는다 |
| **[IC-W48](../pkg/inventory/store/platform_test.go) ✅** | macOS에서 상태 디렉토리를 엶(Intel · Apple Silicon) | Intel(amd64)은 검증한 지원 플랫폼이라 경고하지 않는다. Apple Silicon(arm64)은 검증하지 않았다는 경고를 남긴다. 네트워크 파일시스템 거부는 그대로다 |
| **[IC-W49](../pkg/inventory/store/move_test.go) ✅** | 여러 파일의 이름 바꾸기(`MoveChecked`)가 준비 · 기록 · 적용 · 완료 직전에 멈춤 · 새 이름 하나가 이미 있음 | 다시 열어 복구하면 모두 옮겨졌거나 모두 그대로다. 새 이름을 다 만든 뒤에 옛 이름을 지운다. 새 이름이 있으면 `ErrExists`이고 아무것도 옮기지 않는다 |
| **[IC-W50](../pkg/inventory/store/move_test.go) ✅** | 다른 요청이 폴더를 쥔 동안 일반 트랜잭션(`Do`)으로 지우기 | 만들기 · 지우기의 폴더도 잠근다. 기다리다 `ErrTargetBusy`이고 아무것도 지우지 않는다 |
| **[IC-W51](../pkg/inventory/store/ruleset_round_test.go) ✅** | 규칙 전환 회차를 기록 · 준비 · 적용의 자리마다 멈춘 뒤 다시 열어 복구 | 보관본 · 새 세션 · 보고서 · 회차 표지가 **넷 다 있거나 넷 다 없다.** 넷 다 없으면 옛 세션 파일이 바이트 그대로다 |
| **[IC-W52](../pkg/inventory/store/ruleset_round_test.go) ✅** | 확정된 세션에서 규칙 전환 · 같은 전환을 다시 · 보관 자리가 이미 있음 · 확정 전 세션에서 새 세션을 다른 자리에 | 영수증은 그대로이고 **회차 표지가 옛 영수증 해시 · 옛 세션 해시 · 새 세션 ID를 잇는다.** 옛 세션은 「대체됨」, 보관본은 옛 바이트 그대로다. 다시 보내면 ErrStale이고 아무것도 더 만들지 않는다. 보관 자리가 있으면 ErrExists이고 아무것도 쓰지 않는다. 다른 자리에 쓰면 옛 파일은 제자리에 남는다 |
| **[IC-W53](../inventory/cmd/pqcaton-decide/newround_test.go) ✅** | 명령 `new-round`를 -o 없이 · 다른 자리의 -o로 · 같은 명령을 다시 · 옛 세션 자리의 -o로 | -o가 없으면 아무것도 하지 않는다. 다른 자리면 옛 파일이 **바이트 그대로 남고** 새 세션과 보고서가 생긴다. 다시 돌리면 거절되고 파일이 늘지 않는다. 옛 자리면 옛 바이트가 보관본으로 옮겨진다 |
| **[IC-W58](../pkg/inventory/store/receipt_test.go) ✅** | 정책 지문을 주어 확정 · 지문의 모양이 아닌 값을 주어 확정 · 확정한 계획 파일로 영수증 찾기 | 지문을 주면 영수증이 형식 2이고 그 지문을 적으며, 출력과 같은 트랜잭션의 마지막 항목이다. **형식 2는 지문 없이 쓸 수 없다**: 모양이 아니면 ErrPolicyDigest이고 계획도 영수증도 쓰지 않는다. 계획 파일은 그것을 지금 내용 그대로 쓴 세션의 영수증으로만 이어진다(다른 세션 · 바뀐 파일 · 쓸 수 없는 동일성은 거절) |
| **[IC-W59](../pkg/inventory/store/receipt_test.go) ✅** | 형식 1 영수증 · 지문을 담은 형식 1 · 형식 2(지문 있음 · 칸 없음 · 빈 칸) · 더 새 형식을 이 판으로 읽음 | 형식 1과 2는 읽히고 같은 확정을 다시 보내면 「이미 확정됨」이다. 정책 지문은 형식 2에 값이 있을 때만 나온다. **지문이 없는 것을 규칙 0개의 지문으로 읽지 않는다.** 더 새 형식은 손상이다 |
| **[IC-W61](../pkg/inventory/rulesetround/baseline_test.go) ✅** | 기준선 회차를 적용 중 · 끝난 자리에서 멈춘 뒤 다시 열어 복구 | 보관본 · 새 세션 · 보고서 · 표지 · scope-baseline 영수증이 **다 있거나 다 없다** |
| **[IC-W62](../pkg/inventory/rulesetround/activation_test.go) ✅** | 활성화를 적용 중 · 끝난 자리에서 멈춘 뒤 복구 · 정책 보관 자리가 이미 있음 | 정책 보관본 · 활성 정책 교체 · 옛 세션 보관본 · 새 세션 · 보고서 · 표지 · 영수증이 **다 있거나 다 없다.** 보관 자리가 있으면 `ErrExists`이고 아무것도 쓰지 않는다 |
| **[IC-W63](../pkg/inventory/store/receipt_test.go) ✅** | 새 상태 디렉토리 · 옛 판(형식 1)의 상태 디렉토리에서 형식 1 영수증만 씀 · 정책 지문을 담은 확정(올리는 자리에서 멈춤 · 끝까지) · 형식 1 · 2가 아닌 상태 문서 | 새 상태 디렉토리는 형식 2다. 형식 1 영수증만 쓰는 동안 옛 상태는 형식 1로 남는다. **형식 2 영수증을 쓰기 직전에 상태 문서를 형식 2로 올린다**(ID와 0600 그대로). 올리는 자리에서 멈추면 영수증도 출력도 쓰지 않는다. 형식 1 · 2가 아니면 손상이다. v0.25.x 이하는 형식 1이 아니면 상태 디렉토리를 열지 않는다 |
| [IC-W64](../inventory/cmd/pqcaton-decide/journey_test.go) ✅ | 여정의 「명령으로 한 바퀴」 절에 적힌 명령 블록을 두 언어 모두 그대로 이어서 셸로 실행(리눅스) | 열기 · 판정 채우기 · 확정 · 변화 보기가 모두 성공하고 계획과 `acme`의 판정 원장이 남는다. 안내의 명령이 도구와 어긋나면 여기서 막힌다 |
| **[IC-W65](../pkg/inventory/store/status_test.go) ✅** | 파일을 옮기다(만들기 뒤 지우기) 멈춰 기록이 남음: 적용하기 전 · 새 이름만 생김 · 옛 파일이 없음 · 옛 파일을 밖에서 바꿈 | **상태와 진단을 읽는다.** 지우기 항목에는 준비 파일이 없으므로 읽지 않고, `prepared_present` · `prepared_matches`는 거짓, `abs_prepared`는 비어 있다. 판정은 복구가 하는 일과 같다: 없으면 `done`, 적용 전 해시면 `pending`, 그 밖은 `mismatch`(복구 필요). 같은 기록의 만들기 항목도 함께 나온다 |
| **[IC-W66](../pkg/inventory/store/status_test.go) ✅** | 저장 기록이 잘림 · 비었음 · 값의 종류가 다름 · 모르는 형식 · 이름과 다른 TxID · 남이 읽을 수 있는 권한. 읽을 수 있는 기록이 곁에 있음 · 없음 | **진단이 나온다.** 읽지 못한 기록의 경로 · 크기 · SHA-256 · 까닭과 읽은 기록의 상태를 함께 주고, 기록의 내용은 싣지 않는다(권한 때문에 열지 않은 파일은 SHA-256이 비어 있다). `Status`는 채운 보고서와 `ErrUnreadableRecords`를 함께 돌려주어 「남은 기록이 없다」로 보이지 않는다. 저장과 복구는 그대로 막히고 아무 파일도 바뀌지 않는다 |
| **[IC-W67](../pkg/inventory/store/status_test.go) ✅** | 정상 기록 뒤에, JSON은 맞지만 값이 손상된 기록이 있음: 모르는 상태 · 모르는 항목 종류 · 항목 없음 · 경로 없음이나 작업 공간 밖 · 해시가 아닌 값 · 음수 길이 · 항목과 다른 준비 파일 목록 · 뒤바뀐 항목 차례 · 만들기나 추가에 적힌 적용 전 해시 · 한 파일을 바꾸는 두 항목 · 짝이 없는 백업 | **읽지 못한 기록으로 본다**(`invalid_content`). 까닭만 알리고 기록의 값은 싣지 않는다. **복구는 앞선 정상 기록도 적용하지 않고 멈춘다.** 손상된 기록을 치우면 정상 기록은 끝까지 간다 |
| **[IC-W68](../pkg/inventory/store/status_test.go) ✅** | 원장 추가의 길이가 꼴은 맞지만 실제와 다름: 기준 길이가 파일보다 큼 · 추가분 길이가 준비 파일과 다름. 아직 추가하지 않음 · 절반만 추가함 · 추가분보다 많이 쓰임 | 진단은 `mismatch`이고 준비 파일과 길이가 다르면 `prepared_matches`는 거짓이다. 복구는 복구 필요로 멈추고 원장은 바뀌지 않는다. 기록의 길이만큼 메모리를 잡지 않으므로 비정상 종료하지 않는다 |
| **[IC-W69](../pkg/inventory/store/status_test.go) ✅** | 옮기다 멈춘 기록이 손상되고, 옮길 자리에 다른 파일이 생김: 지우기가 만들기보다 앞섬 · 만들기에 그 파일의 해시가 적용 전 해시로 적힘 | **원본을 지우지 않고 그 파일도 덮어쓰지 않는다.** 두 기록 모두 읽지 못한 기록이다. 손상되지 않은 기록은 같은 상황에서 복구 필요로 멈추고 두 파일이 그대로다 |
| [IC-W70](../pkg/inventory/store/status_test.go) ✅ | 한 파일을 바꾸면서 지우는 저장 · 바꿀 것이 없는 저장 · 빈 추가 · 한 파일을 두 이름으로 옮김 | 저장도 읽을 때와 같은 검사를 거친다. 앞의 둘은 아무것도 쓰지 않고 거절하고, 뒤의 둘은 된다. 저장이 쓴 기록이 다시 읽을 때 손상으로 보이는 일이 없다 |

> IC-W37(`pqcaton-ui -recover-status`)은 화면이 재므로 화면 리포의 케이스 표에 있습니다.

### P. 확정 계획 & 핸드오프 (§3.7, §5, [인벤토리 설계 §4](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/inventory/design.md)) ✅
| TC | Given → When | Then |
|---|---|---|
| [IC-P1](../pkg/inventory/decision/plan_test.go) ✅ | finalized 계획 생성 | PlanItem[]: node·remediation_class·**deploy_automation_level**·provider_choice |
| [IC-P2](../pkg/inventory/decision/plan_test.go) ✅ | deploy_automation_level 판정 | 자산별로 리뷰어가 판정한다(§4.7 MANUAL). 전사 일괄이 아니다 |
| [IC-P3](../pkg/inventory/decision/plan_test.go) ✅ | 규제 대상 자산(fips_validation 요구) | **FIPS 검증 provider로 라우팅 강제**([pqcota 프로비저닝 설계 §4.2](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/provisioning/design.md#42-jca-브랜치-jcago-jdk-세대와-provider가-kind를-결정한다), Java=BC-FJA) · **CNG는 빈 값이다**. 갈아 끼울 provider가 관측에 없고 FIPS 여부는 알 수 없다(§2.5). 이름을 지어내면 계획을 받는 쪽이 검증된 선택으로 읽는다 |
| **[IC-P4](../pkg/inventory/decision/plan_test.go) ✅** | **판정이 끝나지 않은 세션에서 계획을 만들거나, 판정자 표시 없는 계획을 넘기려 한다** | **거부한다**(`ErrNotJudged`, §5. 반드시 거쳐야 하는 관문). 이 관문은 실행을 허용하는 것이 아니라 **계약으로 넘길 수 있는지**를 본다(`ReadyForApproval`). 실행 허용은 상류의 `Executable`과 승인 검증이 한다 |
| [IC-P5](../pkg/inventory/decision/plan_test.go) ✅ | 판정이 끝난 세션에서 계획 | 만들어진다(`JudgedPlan`). 실행 근거가 되는 것은 상류의 승인이 `FINALIZED`로 올린 뒤다(§3.7) |
| **[IC-P6](../pkg/inventory/review/review_test.go) ✅** | 스코프가 URI인 노드(`host://local`)를 계약 형식으로 | **겨눈 노드와 런타임이 그대로 간다**. v0.1.0은 id를 쪼개 `host:`를 겨누고 런타임을 기본값으로 떨어뜨렸다 |
| [IC-P7](../pkg/inventory/review/review_test.go) ✅ | node가 빈 항목을 계획에 | 확정 직전에 거부하고 `open`을 다시 돌리라고 알려 준다. 이름 없는 노드에 조치를 걸지 않는다 |
| **[IC-P8](../pkg/inventory/review/session_id_test.go) ✅** | **판정이 끝난 세션을 계약으로** | 상태는 **`IN_REVIEW`**, `approval_signatures`와 `finalized_at`은 **비어 있다.** 계획 id는 `pqcaton:<스코프>:<세션 id>`이고 검토자가 적은 문자열은 들어가지 않는다. 판정과 실행 승인은 다른 단계라 승인 칸은 상류가 채운다. 전에는 검증되지 않는 판정자 문자열을 승인 칸에 넣고 `FINALIZED`를 달아, 아무것도 증명하지 않는 값이 상류 구조 관문의 「승인 항목 있음」을 충족하는 모양이 됐다 |
| [IC-P9](../pkg/inventory/review/session_id_test.go) ✅ | 세션 id 없는 세션(옛 빌드)을 확정 · 세션을 다시 열기 · 같은 내용의 새 세션 · 앞 세션에 id가 없는 채로 다시 열기 | 첫째는 **거부하고 다시 열라고 안내한다.** 여기서 새로 찍으면 계획은 세션을 가리키는데 원장에는 그 세션이 없다. 다시 열면 같은 id, 새 세션이면 다른 id, 앞 세션에 id가 없으면 새 id를 지킨다 |
| **[IC-P10](../pkg/inventory/review/evidence_test.go) ✅** | 근거 둘인 항목을 계약으로 · 보조 근거를 빼거나 지문을 바꾸거나 순서를 바꾸거나 스냅샷 지문을 바꿈 · 지문 없는 근거(옛 세션) | `evidence_sources`가 둘, 주 근거가 앞이고 호환 `finding_id`와 같다. 참조는 내용 지문(규격 판·지문·**스냅샷의** 규칙 판)에 원천 노드. 보조 근거가 빠지거나 바뀌면 **근거 해시가 달라지고**, 순서와 스냅샷 지문에는 흔들리지 않는다. 지문 없는 근거는 finding만 내고 참조를 지어내지 않는다 | 주 근거만 보면 보조 근거가 바뀌어도 판정 서명이 살아남는다. 스냅샷 지문은 위치이지 근거가 아니다. 말없이 빼면 상류가 알릴 기회가 없다 |
| **[IC-P11](../pkg/inventory/review/axes_test.go) ✅** | 리뷰 항목은 판정만 하고, **자동통과 항목만** 계획에 고름 | **실제 계획이 생긴다.** 자동통과에는 결론을 요구하지 않는다. 전에는 자동통과가 식별자 문자열 목록이라 계획 칸을 들 자리가 없었고, `Finalize`는 `Items`만 봐서 켜도 아무 알림 없이 빠졌다 | 자동통과는 「사람이 볼 필요가 없다」이지 「바꿀 필요가 없다」가 아니다. 확인된 자산이야말로 조치 대상이 되기 쉽다 |
| **[IC-P12](../pkg/inventory/review/axes_test.go) ✅** | `EXCLUDED_BY_POLICY` 항목을 세션 파일을 손으로 고쳐 계획에 넣음 | **확정이 막는다.** `Pending`도 그 항목의 계획 선택을 알린다(`plan-field`). 관리 축이 세션 파일에 있어야 이 검사가 가능하다 | 정책을 무시하던 동안 뺀 자산에 조치 계획을 세우던 결함으로 돌아가지 않는다 |
| **[IC-P13](../pkg/inventory/review/axes_test.go) ✅** | 옛 세션 파일(`autopass_candidates`가 문자열 배열) · 새 형식 · 모르는 형식 · 저장 뒤 다시 읽기 | 옛 목록은 **열리되 표시용으로만** 남고(`autopass_candidates_legacy`), 계획에 넣을 수 없다. 새 형식은 그대로 읽힌다. 모르는 형식은 **오류**다. 저장은 새 형식만 쓴다 | 형을 바로 바꾸면 `json.Unmarshal`이 형 오류로 먼저 실패해 변환 코드에 닿지 못한다. 빈 칸의 일반 항목으로 말없이 올리면 사람이 새 후보로 읽는다 |
| **[IC-P14](../pkg/inventory/review/axes_test.go) ✅** | 같은 자산이 자동통과에서 리뷰 항목으로(확신 하락) 옮겨 가며 지문도 바뀜 · 아무것도 안 바뀜 · 자동통과의 근거만 바뀜 · 옛 식별자 중 하나만 새 세션에 있음 | 계획 선택값(포함·종류·수준·목표·되돌림 메모)이 **따라온다.** 근거가 바뀌면 서명이 지워지고, 그대로면 남는다. **자동통과의 근거만 바뀌어도** 서명이 무효다. 옛 식별자는 같은 ID가 있으면 치환된 셈이고 없는 것만 남는다 | `sameBasis`는 자리(index)가 아니라 **ID**로 맞춘다. 항목이 컬렉션을 옮기면 길이도 자리도 어긋난다. `All`은 복사본이라 쓰는 자리는 `update`로 실제 컬렉션을 찾는다 |
| **[IC-P15](../pkg/inventory/review/axes_test.go) ✅** | v3 규칙 판에서 관리 판정·제외 근거·미평가 여부를 바꿈 · 같은 것을 v2 판에서 | **v3 해시는 셋 다 덮는다.** v2 해시는 그 칸을 보지 않는다 | 관리 근거만 덮으면 정책이 바뀌어 근거 구성이 달라져도 서명이 살아남는다. v2 세션의 원장 행·델타 비교와 어긋나면 안 된다 |
| **[IC-P16](../pkg/inventory/review/axes_test.go) ✅** | v2 세션의 빈 되돌림 메모 · v3 세션의 빈 되돌림 메모 · 적은 되돌림 메모 | v2는 결론으로 채워지고, **v3은 빈 값 그대로**, 적은 것은 그대로 나간다 | `rollback_note`는 계획 축의 값이다. 결론은 「어떻게 판정했나」이고 이것은 「어떻게 되돌리나」다. v3 사용자가 일부러 비운 자리에 결론이 다시 들어가면 사람의 선택을 덮는 것이다 |
| **[IC-P17](../pkg/inventory/review/axes_test.go) ✅** | 같은 ID가 리뷰 항목과 자동통과 양쪽에 있음 | **확정이 구조 오류로 중단한다**(판정 미완이 아니다) | 한 자산은 한 컬렉션에만 있다. 양쪽에 있으면 대조의 결함이고, 그대로 두면 `Carry`가 한쪽에만 쓰고 다른 쪽이 덮는다 |
| **[IC-P18](../pkg/inventory/review/axes_test.go) ✅** | v2 규칙 판의 세션을 그대로 확정 · 같은 세션을 v3으로 다시 열어 `Carry` | 확정은 **막히지 않고** 계획의 규칙 판은 세션의 것(v2)이며, 옛 규칙 판이라는 **경고**가 두 판을 값으로 적어 난다. 다시 열어 `Carry` 하면 서명은 지워진다 | 막으면 검토 중인 세션이 도구 교체로 버려져 사람이 한 일이 사라진다. 다만 그 근거 해시와 서명은 옛 규칙의 것이다 |
| **[IC-P19](../pkg/inventory/review/axes_test.go) ✅** | 상류 규칙 판만 다른 세션을 결론 · 서명까지 채워 확정 · 같은 세션을 지금 규칙 판으로 | 상류 판이 다르면 **계획을 내지 않고** `ErrRulesetChanged`로 거절하며, 거절문이 두 판을 값으로 적는다. 지금 판이면 확정된다 | 상류 규칙 판이 바뀌면 자산 ID와 스냅샷 지문이 달라져 옛 근거가 상류 이력에서 찾히지 않는다. 계획 규칙 판만 낮은 경우(IC-P18)와 달리 한 계획에 두 규칙 판이 섞인다 |
| **[IC-P20](../pkg/inventory/review/upstream_ruleset_test.go) ✅** | 상류 규칙 판이 다른 저장 세션을 결과에서 다시 세운 세션에 `Carry` · 계획 규칙 판만 다른 경우 | 상류 판이 다르면 **옮기지 않고 저장된 세션을 그대로** 돌려준다(규칙 판 · 세션 ID · 서명 그대로). 계획 규칙 판만 다르면 결론을 옮기고 서명을 지운다 | 옛 결론이 새 근거에 실리면 그 항목은 판정된 것이 되어 서명만으로 확정을 지나간다 |
| **[IC-P21](../pkg/inventory/review/installations_test.go) ✅** | 설치가 둘인 항목을 확인 없이 · 지금 목록으로 확인하고 · 확인 뒤 경로가 바뀐 채 · 「설치마다 다름」으로 확정 · 설치가 하나인 항목 | 확인이 지금 목록과 맞을 때만 확정되고 **두 설치가 모두 계획의 근거로 간다.** 나머지 셋은 계획을 내지 않는다. 설치가 하나면 확인이 필요 없다 | 확인 없이 지나가면 서로 다른 설치에 조치 하나가 말없이 간다. 이 판은 설치마다 다른 조치를 표현하지 못한다 |
| **[IC-P22](../pkg/inventory/review/installations_test.go) ✅** | 경로와 확인이 든 세션을 파일로 쓰고 읽은 뒤 다시 세운 세션에 `Carry` | 경로와 확인이 남고, 확인은 목록째 옮겨져 지금 목록과 맞는다 | 다시 열 때마다 확인이 사라지면 사람이 같은 확인을 되풀이하고, 경로가 사라지면 확인할 근거가 없다 |
| **[IC-P23](../pkg/inventory/review/installations_test.go) ✅** | 같은 경로를 원천 노드 둘이 봄 · 경로 없는 서로 다른 finding 둘을 확인 없이 · 확인하고 · 확인 뒤 한 finding id가 바뀜 | 같은 경로는 **설치 하나**라 확인 없이 확정되고, 원천 노드는 관측 출처로만 남는다. 경로 없는 둘은 설치 후보 둘이라 확인이 있어야 확정되며, finding id가 바뀌면 확인은 무효다 | 원천 노드는 관측 봉투의 이름이고 계획은 항목의 노드 하나로 나간다. 출처 둘을 설치 둘로 부르면 사실과 어긋나고 필요 없는 확인을 요구한다 |
| **[IC-P24](../pkg/inventory/review/ruleset_round_test.go) ✅** | 상류 규칙 판이 다른 판정 세션을 지금 규칙으로 다시 세운 세션에 넘김 · 서명과 검토자만 넣고 확정 | 새 세션은 새 ID에 서명 · 검토자가 비고, **옛 결론 · 계획 칸 · 정책 결론은 참고값(previous)에만 있고 현재 칸은 빈다.** 서명만으로는 확정되지 않는다 | 옛 결론이 현재 값이 되면 그 항목은 판정된 것이라 서명만으로 다른 규칙의 근거를 확정한다 |
| **[IC-P25](../pkg/inventory/review/ruleset_round_test.go) ✅** | 참고값이 있는 항목과 없는 항목을 다시 채택 · 정책 결론을 다시 채택 · 다시 세워 `Carry` · 같은 입력으로 보고서를 두 번 | 채택은 **그 항목 하나만** 옮기고 다설치 확인은 옮기지 않는다. 참고값과 전환 기록은 다시 세워도 남는다. 보고서는 같은 바이트이고, 사라진 항목 · 새 항목 · 설치가 갈린 항목과 맨 위 문장을 적는다 | 한꺼번에 옮기면 자동 이월이다. 보고서가 흔들리면 멈춘 뒤 복구한 결과와 처음 결과를 견줄 수 없다 |
| **[IC-P26](../pkg/inventory/rulesetround/rulesetround_test.go) ✅** | 공통 규칙 전환 함수로 끊김 없이 회차를 엶 · 적용 도중과 끝에서 멈춘 뒤 복구 · 같은 요청을 다시 · 이미 지금 판인 세션 | 멈췄다 복구한 새 세션 · 보고서 · 보관본이 **끊김 없이 연 것과 바이트까지 같다.** 다시 보내면 거절되고 파일이 늘지 않는다. 이름에 규칙 판 문자열이 없다 | 화면과 명령이 다른 함수를 쓰거나 복구 결과가 달라지면, 같은 전환이 어느 길로 갔느냐에 따라 다른 기록이 남는다 |
| **[IC-P27](../pkg/inventory/rulesetround/rulesetround_test.go) ✅** | 옛 세션 · 선언 · 결과 폴더 · 자산 스코프 정책의 지문을 재어 넘기고, 다시 세우는 도중에 하나씩 바꿈 | 넷 모두 **ErrStale이고 보관본 · 새 세션 · 보고서 · 회차 표지가 하나도 생기지 않는다** | 서로 다른 시점의 입력으로 새 세션과 보고서가 만들어지면 무엇을 보고 넘겼는지 되짚지 못한다 |
| **[IC-P28](../pkg/inventory/rulesetround/rulesetround_test.go) ✅** | 같은 항목 ID에 요청한 조직이 다름 · 다시 세운 세션만 다른 조직 | 둘 다 ErrOrgMismatch이고 파일이 생기지 않는다 | 다른 조직의 결론이 참고값으로라도 넘어가면 조직의 경계가 무너진다 |
| **[IC-P29](../pkg/inventory/rulesetround/rulesetround_test.go) ✅** | 세션 ID가 없는 옛 파일 둘을 한 상태 폴더에서 차례로 전환 | 둘 다 회차가 열린다 | 내부 이름이 하나(`unnamed-session`)면 첫 회차의 표지가 둘째를 막는다 |
| **[IC-P30](../pkg/inventory/review/plan_ruleset_test.go) ✅** | 지금 판의 계획 · 관측 근거가 없는 조치 · 최상위가 옛 판 · 근거 하나만 옛 판 · 근거에 스냅샷이 없음 · 근거의 규칙 판이 빔 · finding은 있는데 근거가 없음 | 앞의 둘은 지나가고, 나머지는 사유(최상위 · 근거 · 되짚을 수 없음)를 갈라 **거절한다** | 최상위만 보면 근거 하나만 옛 판인 섞인 계획이 서명된다. 되짚을 수 없는 근거로 만든 플레이북은 근거를 대지 못한다 |
| **[IC-P40](../pkg/inventory/review/scope_policy_test.go) ✅** | 저장된 세션과 다시 세운 세션의 정책 지문: 같음 · note만 바뀜 · 저장된 쪽에 없음 · 다름 | 앞의 둘은 결론을 옮긴다. 뒤의 둘은 **옮기지 않고 저장된 세션을 그대로 돌려준다**(규칙 판과 같은 기준) |
| **[IC-P41](../pkg/inventory/rulesetround/baseline_test.go) ✅** | 지문 없는 옛 세션에서 기준선 회차 · 같은 옛 세션에서 다시 | 새 세션은 지금 정책의 지문과 기준선 기록을 들고, 남은 항목은 옛 결론이 참고값으로만 붙으며 현재 결론은 빈다. 새 정책에서 빠진 항목은 보고서에만 남는다. 옛 세션은 바이트 그대로 보관되고, scope-baseline 형식 2 영수증이 조직 · 옛 세션 해시 · 정책 지문 · 새 세션 ID를 잇는다. 다시 열면 거절되고 파일이 늘지 않는다 |
| [IC-P42](../pkg/inventory/rulesetround/baseline_test.go) ✅ | 지문이 이미 있는 세션에서 기준선 · 확인한 정책과 다시 세운 세션의 정책이 다름 | `ErrNotBaseline` · `ErrStale`이고 아무것도 쓰지 않는다 |
| **[IC-P43](../pkg/inventory/rulesetround/baseline_test.go) ✅** | 지문 없는 세션에서 규칙 전환 · 다시 세운 세션의 지문이 다른 규칙 전환 | 기준선 잠금 · 승인되지 않은 변경으로 거절한다. **규칙 전환이 정책을 운영자 확인 없이 채택하지 않는다** |
| **[IC-P44](../pkg/inventory/rulesetround/activation_test.go) ✅** | 정책 A로 판정한 세션 · 활성 정책 A · 자산 스코프 화면에서 확정한 정책 B로 활성화 · 같은 요청 다시 | 활성 정책이 B의 바이트로 바뀌고 A는 보관된다. 새 세션은 B의 지문과 활성화 기록을 들고 옛 결론은 참고값으로만, 빠진 항목은 보고서에만 남는다. scope-activation 형식 2 영수증이 조직 · 옛 세션 해시 · 옛 지문 · 새 지문 · 새 세션 ID를 잇는다. 다시 보내면 거절되고 파일이 늘지 않는다 |
| **[IC-P45](../pkg/inventory/rulesetround/activation_test.go) ✅** | 두 정책이 의미상 같음 · 후보 없음 · 후보가 깨짐 · 활성 정책 파일 없음 | 같으면 `ErrSamePolicy`, 후보가 없거나 깨지면 `ErrNoCandidate`이고 아무것도 쓰지 않는다. 활성 정책 파일이 없으면 규칙 0개 정책에서 활성화하고 보관할 옛 정책은 없다 |
| **[IC-P46](../pkg/inventory/rulesetround/activation_test.go) ✅** | 활성화 영수증을 같은 것 · 다른 조직 · 다른 세션 · 다른 세션 바이트 · 다른 옛 지문 · 다른 새 지문으로 증거 판정 | **정확히 이을 때만 증거다.** 나머지는 모두 아니다. 영수증이 없으면 아니다 |
| **[IC-P47](../pkg/inventory/review/ruleset_round_test.go) ✅** | 정책 회차로 연 세션을 지금 입력에서 다시 세움 | **정책 회차 기록(근거 포함)이 그대로 남는다.** 빠지면 03이 그 회차를 운영자 진술로 열었는지 보이지 못하고, 화면이 세션을 다시 쓰면 기록이 사라진다 |
| **[IC-P48](../pkg/inventory/review/plan_fields_test.go) ✅** | 목표 알고리즘 · 근거 관측 · 활성화 훅 · 설정 산출물 · 되돌림 메모에 NUL을 넣어 계약으로 · NUL 없음 | **계약을 만들지 않고 상류 `sign.CheckPlanText`의 ErrNUL로 거절한다.** 확정(화면 · 명령의 close)이 이 함수를 거치므로 그런 계획은 파일과 영수증이 되지 않는다. NUL이 없으면 그대로다 |
| **[IC-P49](../pkg/inventory/rulesetround/activation_test.go) ✅** | 대조 기록 없이 활성화 · 대조 기록 없이 기준선 · 대조 기록과 함께 활성화 | **정책 회차는 pqcota 이력 대조 기록 없이 열리지 않는다.** 앞의 둘은 `ErrNoUpstreamCheck`이고 아무것도 쓰지 않는다. 마지막은 처리 기록의 basis가 upstream-verified이고 전환 보고서에 `upstream_check`가 실리며, 보고서 형식 판은 1 그대로라 v0.27.x의 해석이 읽는다 |
| **[IC-P50](../pkg/inventory/review/ruleset_round_test.go) ✅** | 형식 판 1 보고서: upstream_check 없음(v0.27.x 이하) · 있음 · 이 판이 모르는 선택 필드까지 · 다른 형식 판 | **형식 판 1은 모르는 필드를 무시하는 계약이다.** 앞의 셋은 읽히고 아는 필드는 그대로이며, upstream_check는 없으면 nil이고 있으면 다시 써도 남는다. 다른 형식 판은 거절한다 |
| **[IC-P51](../pkg/inventory/review/upstream_v4_test.go) ✅** | 이 판의 결합 규칙 판 · 판정과 서명을 마친 v3 · v4 세션 · 최상위가 v3이나 v4인 계획 · 근거 하나가 v3이나 v4인 v5 계획 · v5 계획 | **이 판은 상류 규칙 판 v5에 묶인다**(`pqcota-enrich/v5+pqcaton-plan/v4`). v3 · v4 세션은 확정하지 않고(`ErrRulesetChanged`), 옛 판 계획은 사유를 갈라 거절하며, v5 계획은 지나간다 |
| **[IC-P52](../pkg/inventory/review/upstream_v4_test.go) ✅** | JCA 결론이 있는 v3 세션을, JCA 자산이 배포본 둘(새 finding id)에 기대는 v4로 다시 세움 · 사라진 항목 하나 · 새 항목 하나 | **JCA 식별이 바뀐 항목의 결론은 현재 결론으로 넘어가지 않는다.** `Carry`는 아무것도 옮기지 않는다. 규칙 전환 회차는 현재 결론을 비우고 옛 결론을 참고값으로만 둔다. 보고서는 JCA 항목을 changed(근거 변경, 옛 finding과 새 finding, 옛 결론)로, 사라진 항목을 only-old로, 새 항목을 only-new로 가른다. 서명만으로는 확정되지 않는다. 옛 id와 새 id를 잇는 규칙은 없다 |
| **[IC-P53](../pkg/inventory/rulesetround/rulesetround_test.go) ✅** | 상태 폴더 옆의 v0.28.0(v3) 세션 파일과 v0.40.0(v4) 세션 파일로 각각 회차를 엶 · 같은 요청을 다시 | **옛 세션 파일로 v5 회차를 연다.** 세션 파일은 v5 새 세션이 되고(새 ID, 현재 결론 비움, 옛 결론은 참고값), 보관본은 옛 바이트 그대로이며, 보고서는 규칙 판이 옛 판에서 v5로 바뀌었다고 적는다. 같은 요청을 다시 보내면 아무것도 쓰지 않는다 |
| [IC-P54](../pkg/inventory/jcareg/jcareg_test.go) ✅ | java.security 조각 스물네 가지: 구분자 · 주석 · CRLF, 비어 있음, 클래스 없음, 자리표시자, 겹친 번호, 줄 이어쓰기 · 이스케이프 · 템플릿 · `include`, `013` 같은 번호 | **조각은 JDK가 읽는 규칙으로 읽고, 그대로 읽히지 않는 것은 풀이하지 않는다.** 경우마다 코드가 다르다. 빠진 번호는 막지 않고 알린다 |
| [IC-P55](../pkg/inventory/review/jca_test.go) ✅ | L3의 JCA provider 주입에 문제 있는 조각 여덟 가지 · 같은 항목을 L2로 | **조각이 provider를 등록해야 확정된다.** 남은 일에 `jca:` 뒤로 까닭이 나오고, 서명 · 생성 검사(`CheckPlanProviders`)도 같은 까닭으로 거절한다. L2에서는 막지 않는다 |
| [IC-P56](../pkg/inventory/review/jca_test.go) ✅ | 맞는 조각에 자리 확인 없음 · 확인함 · 확인한 뒤 조각이나 관측 목록이나 JVM 수가 바뀜 · 관측 목록 없음 · 회차 넘김과 재검토 | **그 번호를 노드의 java.security와 견주었다는 확인이 있어야 확정된다.** 확인은 조각과 관측한 목록에 묶인다. 끝 줄바꿈이나 JVM 수만 달라지면 그대로다. 새 회차에는 클래스만 옮기고 확인은 옮기지 않는다 |
| [IC-P57](../pkg/inventory/review/jca_test.go) ✅ | 클래스를 적지 않은 세션 · 적은 세션 · OpenSSL 항목 · v0.44.2가 확정하던 세션 | **계획에 등록 클래스를 적는다.** 적지 않으면 이름에서 아는 클래스를 채우고 BouncyCastle 1.80 이상을 전제한다고 알린다. v0.44.2 세션의 지문은 v0.44.2가 낸 값과 같고 그 계획에는 채우지 않는다. 관측 목록은 근거 해시를 바꾸지 않는다 |
| [IC-P58](../pkg/inventory/jcareg/jcareg_test.go) ✅ | 앞자리에 provider를 동적으로 더한 JVM · 정적 관측 · 목록을 보지 못한 관측에서 2번 자리 | **밀려날 provider는 추정으로 보인다.** JVM마다 다르면 모두 보이고 실행 중 목록인지 밝힌다. 목록을 보지 못했으면 추정하지 않았다고 알린다 |
| [IC-P59](../pkg/inventory/jcareg/jcareg_test.go) ✅ | 적용 전과 다시 관측한 뒤의 배포본 열네 가지: 모두 등록 · 일부만 재시작 · 기존 provider가 빠짐 · JVM 수가 다름 · 정적 관측 · 클래스 모름 · 다른 JAVA_HOME | **등록은 확인됨 · 어긋남 · 확인하지 못함으로 답한다.** 모든 JVM을 실행 중에 읽었고 새 provider가 있고 기존 provider가 그대로일 때만 확인됨이다. 일부 JVM의 성공을 확인으로 적지 않고, 배포본마다 따로 답한다 |
| [IC-P60](../pkg/inventory/review/jca_test.go) ✅ | 수준이 없는 조치를 L2와 L3 기본값으로 · 모르는 provider · 같은 노드의 기본 조각 · 겹친 조치 id | **서명 · 생성 검사는 실제로 생성할 수준으로 본다.** 수준이 없으면 부르는 쪽의 기본 수준을 따른다. 같은 노드의 다른 JCA 조치가 기본 조각을 쓰거나 조치 id가 겹쳐도 막는다 |
| [IC-P61](../pkg/inventory/review/jca_test.go) ✅ | JCA의 설정 변경을 L1 · L2 · L3로, 그룹을 직접 적은 조각으로 · OpenSSL · 계획에 넣지 않은 항목 · 지문만 구함 | **하이브리드 그룹이 켜지지 않는다고 알리고 확정은 막지 않는다.** L3에는 활성화 · 재시작 명령이 실행된다는 말을 더한다. L1과 다른 항목에는 알리지 않는다. 지문은 v0.45.0이 구한 값과 같다 |

> IC-P34 ~ IC-P39(04 화면은 이 작업 폴더에서 확정한 계획에만 서명한다)는 화면이 재므로 화면 리포의 케이스 표에 있습니다.

### E. 통신 엣지 대조와 토폴로지 ([인벤토리 설계 §6](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/inventory/design.md)) 🔶: 엔진·렌더·저장 완료(unit); 라이브 관측은 network-collector([디스커버리 설계 §2.3](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/discovery/design.md))가 공급
| TC | Given → When | Then |
|---|---|---|
| [IC-E1](../pkg/inventory/reconcile/edge_test.go) ✅ | 관측 엣지(TLS/SSH 협상) vs 선언 엣지 | 엣지 3-상태(CONFIRMED/UNDECLARED/UNOBSERVED) + 등급 부착 |
| [IC-E2](../pkg/inventory/reconcile/topology_test.go) ✅ | 토폴로지 렌더 | 색=등급(🟢PQC/🔴취약/⚪불명), 미관측=점선(≠부재, [인벤토리 설계 §6.2](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/inventory/design.md) 정직성) |
| [IC-E3](../pkg/inventory/reconcile/edge_test.go) ✅ | 스코프 밖 관측 상대 | 토폴로지와 엣지 글에 「off-scope peer」로 적는다. **판정을 요구하지 않는다.** 엣지는 판정 큐에 들어가지 않는다(§1.4) |
| [IC-E4](../pkg/inventory/reconcile/edge_test.go) ✅ | 관측 엣지가 들어오는 순서만 다르다 · 출발지가 같은 엣지가 여럿이다 | 결과의 순서가 같다. 출발지 → 도착지 → 포트 → 프로토콜 순이고 선언만 있는 엣지도 한 줄로 섞인다(보고서와 토폴로지 SVG의 엣지 번호가 실행마다 달라지지 않는다) |
| [IC-E5](../pkg/inventory/reconcile/edge_test.go) ✅ | 같은 연결을 연 노드의 기록과 받은 노드의 기록(상류 v0.18.0부터, `role = SERVER`) · 받은 노드만 본 연결 · 등재되지 않은 상대에서 받은 연결 · v0.18.0 전의 연 쪽 기록에 SERVER가 적힌 것(`dst_addr`에 포트가 있다) | **받은 쪽 기록은 「연 쪽 → 받은 쪽」으로 뒤집어 연 쪽 기록과 한 엣지로 합친다.** 양쪽에서 본 연결은 한 줄이고 두 기록의 협상 그룹을 모두 싣는다(IC-E10). 받은 노드만 본 연결도 선언과 맞으면 CONFIRMED이고, 등재되지 않은 상대는 보내는 쪽이 off-scope다. 포트가 붙은 옛 기록은 뒤집지 않는다. 뒤집지 않으면 거꾸로 된 미선언 엣지가 생긴다 |
| [IC-E6](../pkg/inventory/reconcile/edge_test.go) ✅ | 역할을 확인하지 못한 기록(`role` 없음 · 포트 0) 둘과 그 중복, 역할 없이 포트가 있는 옛 연 쪽 기록 | **방향을 모르는 기록은 3-상태 대조에 넣지 않고 (관측 노드 · 상대 · 프로토콜)마다 한 줄로 따로 모은다.** 포트가 있는 옛 기록은 연 쪽 기록으로 대조한다. 토폴로지는 화살표 없는 점선으로 그리고, 그런 기록이 없으면 범례에 적지 않는다 |
| **[IC-E7](../pkg/inventory/reconcile/edge_test.go) ✅** | 통신 `A → B:443/TLS` 하나에 쪽별 선언 네 경우(없음 · 여는 쪽 · 받는 쪽 · 양쪽) × 쪽별 관측 네 경우(없음 · 여는 쪽 · 받는 쪽 · 양쪽) | **통신은 한 건으로 세고, 선언과 관측은 노드별로 판정한다.** 쪽별 결과는 그쪽의 선언과 그쪽의 관측만으로 정한다: 있음 · 있음은 CONFIRMED, 있음 · 없음은 UNOBSERVED, 없음 · 있음은 UNDECLARED, 없음 · 없음은 결과 없음(화면은 줄표로 적는다)이다. 한 줄 상태는 결과가 없는 쪽을 빼고 UNDECLARED → UNOBSERVED → CONFIRMED 순으로 앞선 것이다. 여는 쪽만 선언했는데 받는 쪽만 봤으면 UNDECLARED이고 여는 쪽은 UNOBSERVED, 받는 쪽은 UNDECLARED다. 어느 경우든 엣지는 한 줄이고, 누가 선언했고 누가 봤는지를 엣지가 든다 |
| **[IC-E8](../pkg/inventory/reconcile/edge_test.go) ✅** | 쪽을 적지 않은 선언(쪽별 선언 전의 줄)에 여는 쪽만 · 받는 쪽만 · 양쪽 · 관측 없음 · 등록하지 않은 주소에서 받는 통신을 받는 노드가 선언 · 노드에 귀속되지 않은 갭 · 노드별 갭(여는 노드 · 받는 노드 · 다른 노드) | **쪽을 적지 않은 선언은 어느 쪽에서든 관측되면 맞고, 받는 쪽 선언은 등록하지 않은 상대에서 받는 통신도 적는다.** 옛 줄은 한쪽만 봐도 CONFIRMED이고 보지 못한 쪽은 결과 없음이다. 등록하지 않은 주소에서 받는 통신은 받는 노드의 기록만으로 CONFIRMED이고(스코프 밖 표시는 남는다), 선언하지 않으면 UNDECLARED다. **재수집 후보는 노드별 근거로 건다.** 여는 노드의 네트워크 수집이 불완전했으면 받는 노드가 같은 통신을 봤어도 여는 쪽이 후보이고, 다른 노드의 수집 누락은 근거가 아니다. 노드에 귀속되지 않은 갭은 어느 쪽에서도 보지 못한 엣지에만 건다 |
| **[IC-E9](../pkg/inventory/reconcile/edge_test.go) ✅** | 같은 엣지에 쪽을 적지 않은 줄과 쪽별 줄(여는 쪽 · 받는 쪽 · 양쪽)이 함께 있는 여덟 경우 | **쪽을 적지 않은 줄과 쪽별 줄이 함께 있으면, 쪽별 줄이 있는 쪽은 그 노드의 기록이 있어야 맞는다.** 쪽을 적지 않은 줄과 여는 쪽 줄이 있고 받는 노드만 봤으면, 받는 쪽은 쪽을 적지 않은 줄이 덮어 CONFIRMED이고 여는 쪽은 UNOBSERVED라 한 줄 상태는 UNOBSERVED다. 쪽별 줄이 없는 쪽은 보면 CONFIRMED, 보지 못하면 결과 없음이다(UNDECLARED가 되지 않는다). 쪽별 선언만 다룬 IC-E7과 따로 본다 |
| **[IC-E10](../pkg/inventory/reconcile/edgegroup_test.go) ✅** | 엣지 하나에 PQC만 · 고전만 · 불명만 · 둘씩 섞임 · 셋이 섞임 · 두 노드가 같은 통신을 봄 · 두 쪽이 다른 그룹을 봄 · 한쪽이 그룹을 읽지 못함 · 같은 등급의 그룹 둘 · 줄이면 이름이 같아지는 그룹 둘. 경우마다 입력의 모든 순서 | **협상된 그룹을 모두 싣고, 대표 등급은 가장 약한 것이다(고전 → 불명 → PQC).** PQC와 고전이 섞이면 고전이고 섞였다고 알린다. PQC와 불명이 섞이면 불명이다. 대표 그룹은 그 등급에서 이름순으로 처음 것이다. 연 쪽과 받은 쪽의 횟수는 따로 싣고 더하지 않는다. 그림은 섞인 엣지를 등급 색의 나란한 선으로 그리고 그룹을 모두 적는다. 줄인 이름이 겹치면 원래 이름으로 적는다. 순서가 달라도 결과와 그림이 같다 |
| [IC-E11](../pkg/inventory/reconcile/edgegroup_test.go) ✅ | 관측 방법이 다른 기록이 섞인 엣지(모름과 추정 낮음 · 확정과 추정 낮음 · 셋 모두), 입력의 모든 순서 | 신뢰도는 가장 높아지는 근거의 것이다. 모름과 추정 낮음이 섞이면 모름의 것이다. 기록이 더해져 내려가지 않는다 |
| [IC-E12](../pkg/inventory/reconcile/edgegroup_test.go) ✅ | 받은 쪽에서만 관측됐는데 여는 쪽이 선언해 UNOBSERVED인 엣지 · 어느 쪽에서도 보지 못한 엣지 | 앞은 점선에 등급의 색과 그룹이 나오고 선언한 쪽에서 보지 못했다고 적는다. 뒤는 회색 점선이다 |
| [IC-E13](../pkg/inventory/report/edgetext_test.go) ✅ | PQC만 · 섞임 · 고전만 · PQC와 불명 · 고전과 불명인 엣지 다섯, 두 입력 순서 | 합계는 PQC 1 · 고전 3 · 불명 1이고, 고전 가운데 PQC도 관측된 엣지가 1이라고 적는다. 글 보고서의 등급 · 그룹 · 횟수가 대조 결과와 같고 순서가 달라도 글이 같다 |

### X. 라이선스 관문 (`tools/checklicenses`) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-X1](../tools/checklicenses/main_test.go) ✅** | 금지 목록의 라이선스를 **전부** | 하나도 통과하지 못하고 **왜 막혔는지** 알려 준다. 한 종류만 재면 나머지가 새는지 알 수 없다 |
| **[IC-X2](../tools/checklicenses/main_test.go) ✅** | 금지 목록에도 허용 목록에도 없는 라이선스 | 막는다. 모르는 것을 통과시키면 관문이 아니라 블랙리스트다 |
| [IC-X3](../tools/checklicenses/main_test.go) ✅ | `licenses.txt`에 적히지 않은 모듈 | 막는다. `go get` 한 번이면 새 의존성이 들어온다 |
| [IC-X4](../tools/checklicenses/main_test.go) ✅ | 허용적 라이선스 | 통과한다. 막는 것만 재면 전부 막아도 케이스는 통과한다 |
| [IC-X5](../tools/checklicenses/main_test.go) ✅ | 허용 목록의 주석·빈 줄·형식이 깨진 줄 | 앞 둘은 건너뛰고 깨진 줄은 **중단한다**(넘기면 그 모듈이 목록에서 사라진다) |
| [IC-X6](../tools/checklicenses/main_test.go) ✅ | `licenses.txt` 자체가 없음 | 열리되 **전부 「모름」으로 막힌다**. 파일이 없다고 관문이 열리지 않는다 |
| **[IC-X7](../tools/checklicenses/main_test.go) ✅** | 링크 모듈 목록 | 메인 모듈이 섞이지 않고 **0개가 아니다.** 0개를 통과로 보면 하위 폴더에서 돌렸을 때 아무것도 검사하지 않고 초록이 된다 |
| **[IC-X8](../tools/checklicenses/main_test.go) ✅** | 리포에 놓인 `.js`·`.css`·`.mjs` | 확장자로 훑고 `.git`·`node_modules`·`testdata`는 뺀다. 배포물이 아니다. **디렉터리 규약을 믿지 않는 이유**는 규약을 어긴 사람이 아니라 모르고 다른 곳에 놓은 사람이 지나가기 때문이다 |
| **[IC-X9](../tools/checklicenses/main_test.go) ✅** | `licenses.txt`에 적히지 않은 웹 자산 | 모듈과 똑같이 막는다. 관문을 넓힌 이유가 여기다. 예전에는 프런트 라이브러리를 받아 넣어도 초록이었다 |
| [IC-X10](../tools/checklicenses/main_test.go) ✅ | 카피레프트 `.js` | 막는다. 프런트에는 GPL 라이브러리가 흔하다 |

> IC-X11(싣고 있는 htmx의 기록)은 화면이 재므로 화면 리포의 케이스 표에 있습니다.

### T. 말의 경계 (`tools/checktext`) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-T1](../tools/checktext/main_test.go) ✅** | 한국어 주석과 한국어 문자열이 함께 있는 파일 | **문자열만 잡고 주석은 건드리지 않는다**. 주석까지 막으면 이 리포가 판단 근거를 적어 두는 방식이 통째로 막힌다 |
| **[IC-T2](../tools/checktext/main_test.go) ✅** | URL 안에 `//`가 있는 문자열 · 여러 줄 백틱 문자열 | 둘 다 잡는다. **정규식이 놓친 실제 세 자리**를 케이스로 남겨 둔 것이다. 그래서 `go/ast`로 본다 |
| [IC-T3](../tools/checktext/main_test.go) ✅ | 봐주는 파일(카탈로그·토글·테스트·생성물)과 그 옆 파일 | 목록에 적힌 것만 넘어간다. 규약으로 두면 새 파일이 슬그머니 예외가 된다 |
| **[IC-T4](../tools/checktext/main_test.go) ✅** | 봐주는 목록 `allowed.txt`: 맞는 목록 · 주석만 · 없는 파일 · 디렉터리 · 리포 밖 · 정규형이 아닌 경로 · 설정 파일 없음 | **목록은 리포마다 둔 설정 파일에서 읽는다.** 같은 엔진을 공개 코어와 화면 리포가 쓰므로 목록이 코드에 있으면 안 된다. 적힌 파일이 없으면 막는다: 옮긴 파일의 줄이 남으면 같은 경로의 새 파일이 아무 표시 없이 예외가 된다 |

### U. 관측 실행부(`pkg/inventory/observerun`) ✅

검토 화면이 부르는 01 관측 실행부입니다. 화면 자체의 케이스는 화면 리포의 케이스 표에
있습니다. 양쪽 모두 옮기기 전의 번호를 그대로 씁니다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-U123](../pkg/inventory/observerun/observerun_test.go) ✅** | 노드 ID `cmdb://web-1`, 공백 · 작은따옴표 · `{{ }}`가 든 이름 · 계정 · 키 경로 · 줄바꿈이나 탭이 든 노드 ID | 인벤토리의 호스트 이름은 별칭(n1)이고 값은 모두 `!unsafe` 문자열이라 한 줄을 벗어나거나 템플릿으로 풀리지 않는다. 제어 문자는 화면이 저장하지 않고(422), 손으로 넣은 파일이면 실행 전 점검이 막는다(409) |
| **[IC-U124](../pkg/inventory/observerun/observerun_test.go) ✅** | 관측 도중 서버 종료 · 실행 자리를 남긴 비정상 종료 뒤 다시 시작 | 종료는 관측을 멈추고 인벤토리가 지워진 뒤에 돌아온다. 다시 시작하면 남은 인벤토리를 지우고 받던 것을 `partial/`로 옮기고 「중단됨」으로 적으며 01 화면이 그것을 보인다. results/는 그대로다 |
| **[IC-U127](../pkg/inventory/observerun/observerun_test.go) ✅** | 받은 결과에 수집기 오류 문구 · 다른 노드의 결과 · 다른 수집기의 결과가 섞임 | 상류 디코더로 모두 읽어 하나라도 어긋나면 「불완전」이고, 어느 노드의 어느 결과가 왜 맞지 않는지 보인다. results/는 그대로이고 받은 것은 `partial/`로 간다 |
| **[IC-U128](../pkg/inventory/observerun/observerun_test.go) ✅** | 맞바꾸기 실패 · 맞바꾼 뒤 이전 결과 옮기기 실패 · 맞바꾼 직후 화면이 끊김 | 맞바꾼 순간이 커밋이다. 맞바꾸기 실패는 지금 결과를 그대로 둔다. 그 뒤의 실패는 실행을 성공으로 두고 이전 결과의 보관만 「정리 필요」로 남겨 다음 시작이 마친다. 끊긴 자리도 다음 시작이 results/의 기록으로 알아보고 마친다 |
| **[IC-U129](../pkg/inventory/observerun/observerun_test.go) ✅** | 감독이 살아 있는 중단 · 감독이 죽고 표지를 가진 프로세스가 남은 중단 · PID가 다른 프로세스에 다시 쓰인 기록 · 인벤토리가 없는 기록에서 다시 시작 | 살아 있는 감독은 마무리를 기다렸다가 끝낸다. 이 실행의 표지를 가진 프로세스를 모두 끝내고, 남은 인벤토리로 노드 정리를 돌리고, 인벤토리를 지우고, `partial/`로 옮기고, 「중단됨」으로 적는다. 시작 시각이 다른 프로세스와 다른 실행의 프로세스는 건드리지 않는다. 노드에 닿지 못했으면 01 화면이 남았을 스테이징 폴더를 실행 ID와 함께 적는다 |
| **[IC-U131](../pkg/inventory/observerun/observerun_test.go) ✅** | 관측 도중 화면이 사라짐(감독과 이은 표준 입력이 닫힘) | 감독은 자기를 기록한 뒤에야 Ansible을 띄웠다. 화면이 사라지면 감독이 이 실행의 프로세스를 모두 끝내고, 노드를 정리하고, 인벤토리를 지우고, `partial/`로 옮기고, 「중단됨」으로 적은 뒤 끝난다. 표지를 가진 프로세스가 남지 않고 results/는 그대로다 |
| **[IC-U132](../pkg/inventory/observerun/observerun_test.go) ✅** | 다시 시작할 때 이 실행의 프로세스를 끝내지 못함 | 노드 정리를 겹쳐 돌리지 않고, 인벤토리를 지우지 않고, 받던 것을 옮기지 않고, 「회수 필요」로 적는다. 01 화면이 PID와 스테이징 폴더를 보이고 새 관측은 409(`run-not-ready`)다. 프로세스가 사라진 뒤 다시 시작하면 남은 것을 회수한다 |
| **[IC-U133](../pkg/inventory/observerun/observerun_test.go) ✅** | 세션을 떼어 나간 자식을 남기는 관측의 정상 종료와 중지 | Ansible은 `ControlMaster=no`로 돌고 실행 표지를 물려받는다. 끝난 뒤 표지를 가진 프로세스가 하나도 없다 |
| **[IC-U134](../pkg/inventory/observerun/observerun_test.go) ✅** | 프로세스 목록이나 이 사용자 프로세스의 환경을 읽지 못함(관측을 마칠 때 · 다시 시작할 때) | 「확인할 수 없음」은 「남은 것 없음」이 아니다. 노드 정리 · 인벤토리 삭제 · 결과 이동을 하지 않고 「회수 필요」로 닫으며, 화면이 그 까닭을 보이고 새 관측은 409다. 덤프를 막아 환경을 읽을 수 없는 같은 사용자의 프로세스는 부모가 이 실행의 것이거나 같은 묶음에 지금 표지 프로세스가 있을 때 이 실행의 것으로 본다 |
| **[IC-U135](../pkg/inventory/observerun/observerun_test.go) ✅** | 노드 정리 플레이북이 세션을 떼어 나간 자식을 남기고 0으로 끝남 · 그 자식을 끝내지 못함 | 정리 뒤에도 실행 표지로 찾아 끝낸 다음에야 인벤토리를 지운다. 끝내지 못하면 인벤토리를 지우지 않고 「회수 필요」로 닫는다 |
| **[IC-U136](../pkg/inventory/observerun/observerun_test.go) ✅** | 찾은 뒤 PID가 시작 시각이 다른 프로세스에 다시 쓰임 | 신호를 보내기 직전에 같은 프로세스인지 다시 보고(Linux는 pidfd를 연 뒤), 시작 시각이 다르면 보내지 않는다. 찾은 그 프로세스에는 보낸다 |
| **[IC-U137](../pkg/inventory/observerun/reuse_linux_test.go) ✅** | 지난 감독의 묶음 번호가 다른 묶음에 다시 쓰이고, 그 묶음의 같은 사용자 프로세스가 덤프 금지라 환경을 읽을 수 없음 · 표지 프로세스가 있는 묶음의 덤프 금지 구성원 | 기록해 둔 묶음 번호로는 아무것도 끝내지 않아 재사용된 묶음의 프로세스를 끝내지 않는다. 증명되지 않는 프로세스가 기록된 묶음에 남았으므로 없다고 치지도 않고 「회수 필요」로 멈춘다. 묶음은 지금 표지 프로세스가 있을 때만 이 실행의 것이며, 그때는 덤프 금지 구성원도 찾는다. 감독도 표지를 갖고 뜬다 |
| **[IC-U138](../pkg/inventory/observerun/procargs_darwin_test.go) ✅** | macOS에서 Apple 플랫폼 바이너리(`/bin/sleep`)에 표지를 주고 띄움 · 그 바이너리가 표지 프로세스의 묶음에 듦 | `kern.procargs2`가 환경을 빼고 돌려주므로 「표지 없음」이 아니라 「읽을 수 없음」이다. 홀로 있으면 증명되지 않아 기록된 묶음이면 의심 프로세스로 잡히고, 환경이 읽히는 표지 프로세스의 묶음에 들면 이 실행의 것으로 찾힌다 |
| **[IC-U202](../pkg/inventory/observerun/reap_test.go) ✅** | 넣은 검색 결과: 빈 결과 → 표지가 있는 자식이 늦게 나타남(`exec` 도중 환경이 빈 채로 읽힘) → 끝냄 · 처음부터 없음 · 끝낼 때마다 다시 나타남 · 검색 오류 | **회수는 한 번 비었다고 끝내지 않는다.** 간격을 둔 연속 두 번의 검색이 모두 비었을 때만 마치고, 늦게 나타난 것은 끝낸 뒤 다시 안정을 확인한다. 계속 나타나면 정해진 횟수 뒤 끝내지 못한 것(「회수 필요」)으로 유한한 시간 안에 돌려준다. 검색 오류는 「남은 것 없음」이 아니다 |
| **[IC-U203](../pkg/inventory/observerun/reap_test.go) ✅** | 관측 프로세스가 끝난 뒤 회수 단계를 붙잡음(마무리 중인 틈) · 그 뒤 풂 | **관측은 정리 · 회수 · 마지막 기록이 끝나야 끝난다.** 마무리 중에는 01이 「마무리 중」을 보이고 시작 양식을 내놓지 않으며 계속 다시 받고, 새 관측은 409 `run-busy`이며, 기록은 아직 「실행 중」이다. 풀면 기록이 최종 상태로 쓰인 뒤에야 시작 양식과 새 관측이 돌아온다 |
| **[IC-U204](../pkg/inventory/observerun/reap_test.go) ✅** | 마지막 실행 기록 쓰기 실패(넣음, 오류 원문에 경로와 비밀값이 듦) · 복구도 쓰지 못하는 재시작 · 디스크가 쓸 수 있게 된 뒤의 재시작 | **기록을 쓰지 못하면 끝난 것으로 치지 않는다.** 실행은 끝나지만(기다리다 멈추지 않는다) 안전한 까닭(디스크 공간 없음)만 보이며 「회수 필요」이고, 경로와 비밀값은 화면 · 상태 · 로그 어디에도 없다. 시작 양식이 없고 새 관측은 409 `run-not-ready`이며, 디스크의 기록은 「실행 중」으로 남는다. 복구도 쓰지 못하는 재시작은 같은 방식으로 막고, 디스크가 쓸 수 있게 된 뒤 다시 시작하면 그 실행을 마무리하고 시작 양식과 새 관측이 돌아온다 |
| **[IC-U205](../pkg/inventory/observerun/main_test.go) ✅** | 시작 때의 기록 · 결과 교체 직전의 기록 · 감독의 기록 쓰기 실패(넣음, 오류 원문에 경로와 가짜 비밀값이 듦). 표 형식 시험 하나로 세 경로를 잰다 | **기록 쓰기 실패의 원문은 어디에도 나오지 않는다.** 화면 · 상태 · 실행 로그에 경로와 비밀값이 없고 안전한 분류(디스크 공간 없음)는 있다. 그 실행은 「실패」로 끝나 디스크의 기록도 「실패」이고 지금 결과는 그대로다. 남은 것이 없으므로 시작 양식이 보이고, 실패를 걷어 낸 뒤의 다음 관측은 받아들여져 끝까지 간다 |
| **[IC-U209](../pkg/inventory/observerun/sudocheck_test.go) ✅** | 실험실에서 모은 sudoers 18가지 변형의 `LC_ALL=C sudo -n -l` 출력과, 실제로 sudo가 입출력을 기록했는지 | **sudo 점검은 입출력을 기록하는 정책을 통과시키지 않는다.** 기록되는 변형은 하나도 통과하지 않고, 통과는 기본 정책과 `log_servers`만 둔 정책뿐이다. 켜는 설정은 거절, `requiretty`는 거절, 켜고 끄는 것이 섞였거나 명령별 · runas별 설정이 있거나 비밀번호를 묻거나 다른 규칙이 있으면 확인 불가다. 통과는 「지원하는 출력 꼴에서 찾지 못했다」로만 밝히고, 거절 · 확인 불가는 까닭과 정책 줄을 보인다 |
| **[IC-U212](../pkg/inventory/observerun/runkeys_test.go) ✅** | sudo가 입출력을 기록하는 노드 · 답이 없는 노드 | **모든 노드가 점검을 통과해야 키를 만든다.** 임시 키 폴더를 만들지 않고 관측 플레이북을 부르지 않는다. 실행은 실패이고 지금 결과는 그대로이며, 로그는 노드 · 까닭 · 정책 줄 · 노드에서 확인할 명령을 보인다. 관측이 노드에서 시작되지 않았으므로 노드 정리는 「불필요」다(정리 플레이북을 부르지 않고 화면도 실패로 보이지 않는다). 시작 표지가 없는 옛 판의 기록은 시작한 것으로 본다 |
| **[IC-U213](../pkg/inventory/observerun/runkeys_test.go) ✅** | 운영자의 `ANSIBLE_*` 변수가 있는 실행, root 노드와 sudo 노드 | **서명 키는 작업 폴더 밖의 임시 파일로만 간다.** 키 폴더는 0700, 파일은 0600이고 작업 폴더 밖이다. 플레이북은 키 기록만 받는다. Ansible이 받은 환경과 명령줄에는 개인 키도 `PQCOTA_SIGN_KEY`도 없고, 환경은 허용 목록과 이 실행의 설정뿐이다. root 노드는 sudo 없이 통과한다. 서명된 결과는 검증되어(키 지문이 로그에) 지금 결과가 되고, 끝나면 키 폴더와 그 기록이 없으며 로그에 키가 없다 |
| **[IC-U214](../pkg/inventory/observerun/runkeys_test.go) ✅** | 서명이 없는 결과 · 다른 ID의 키로 서명한 결과 · 서명 뒤 바꾼 결과 | **서명 검증을 지나지 못한 결과가 하나라도 있으면 지금 결과가 되지 않는다.** 까닭을 가르고(다른 ID의 키는 그 키로 검증될 때만), 받은 것은 partial/로 가며 이전 결과는 그대로다 |
| **[IC-U215](../pkg/inventory/observerun/runkeys_test.go) ✅** | 감독도 화면도 지울 수 없는 키 폴더 | **남은 임시 키는 「회수 필요」로 보이고 복구 전까지 새 관측을 막는다.** 기록은 상태(끝남)를 그대로 두고 `KeysLeft`에 까닭을 적는다. 01이 막고 시작을 받지 않는다. 지울 수 있게 되면 재시작 복구가 지우고 까닭을 비우며 상태는 건드리지 않는다 |
| **[IC-U216](../pkg/inventory/observerun/runkeys_test.go) ✅** | 관측 중에 멈춘 실행 · 키 기록과 키가 남은 실행 자리 · pqcaton이 만들지 않은 폴더를 가리키는 기록 | **멈춘 실행과 복구도 임시 키를 지운다.** 멈춘 뒤 키가 없고, 복구가 키와 기록을 지우며 상태는 그대로다. 다른 폴더를 가리키는 기록은 건드리지 않고 알린다 |
| **[IC-U217](../pkg/inventory/observerun/runkeys_test.go) ✅** | 내장 플레이북 · 실행 설정 · 환경 · 추가 변수 | **01은 검증한 실행 조건만 쓴다.** 내장 모듈만, 연결은 ansible.builtin.ssh, 권한 상승은 ansible.builtin.sudo로 고정하고, 키는 no_log 작업의 `stdin`에 내장 file 조회로만 넣으며, 결과는 stdout · stderr · rc로만 쓰고, debug · to_json · Windows 작업이 없다. 설정은 모든 플러그인 · 컬렉션 경로를 비우고 pipelining을 켜며 원격 파일 · 출력 수준 · 인자 표시 · `become_allow_same_user`를 고정하고, 빈 callbacks_enabled를 적지 않는다. 환경은 `ANSIBLE_*` · `PQCOTA_*`를 물려주지 않는다 |
| **[IC-U218](../pkg/inventory/observerun/runkeys_test.go) ✅** | 정리 플레이북의 멈춤 스크립트를, 이 실행의 스테이징 자리에서 띄운 프로세스와 다른 실행의 자리에서 띄운 프로세스에 돌림 | **멈추거나 실패한 관측의 정리는 노드에 남은 이 실행의 수집기를 끝낸다.** pipelining과 sudo로 띄운 원격 수집기는 컨트롤러가 Ansible과 ssh를 끝내도 신호를 받지 않아, 실험실에서 root로 남았다. 정리는 스테이징 자리를 지우기 전에 명령줄이 이 실행의 자리로 시작하는 프로세스를 끝내고, 남으면 실패한다. 다른 실행의 프로세스는 남는다 |
| **[IC-U286](../pkg/inventory/observerun/records_test.go) ✅** | v0.33.0이 남긴 실행 자리 셋(잘 끝난 실행 · 멈춘 실행 · 「회수 필요」로 남긴 실행)과 results/의 세대 표지를 그대로 두고, 공개 패키지로 옮긴 실행부를 새로 만들어 복구 | **공개 패키지로 옮긴 관측 실행부가 v0.33.0의 실행 기록을 그대로 읽는다.** results/를 만든 실행(잘 끝난 실행)의 노드 · 받은 파일 수, 가장 최근 실행(멈춘 실행)의 상태 · 노드 · 종료 코드, 「회수 필요」 기록의 남긴 프로세스가 기록 그대로 나온다(복구 전에는 새 관측을 막는다). 복구는 프로세스가 남지 않은 「회수 필요」 기록을 「중단됨」으로 마무리하고, 끝난 실행의 기록은 바이트까지 바꾸지 않는다 |
| **[IC-U287](../pkg/inventory/observerun/api_test.go) ✅** | 실행부의 Config에서 LoadHosts만 · CheckHosts만 · 둘 다 빼고 Start, 이어서 둘 다 넣고 Start | **선언된 노드를 관측하는 실행부는 접근 정보를 다시 읽는 함수와 선언 대조 함수를 둘 다 받아야 시작한다.** 하나라도 빠지면 설정 오류이고, 실행 자리 · 감독을 만들지 않으며 ansible-playbook도 부르지 않는다. 둘 다 있으면 끝까지 돈다 |
| **[IC-U288](../pkg/inventory/observerun/api_test.go) ✅** | Playbooks가 돌려준 플레이북 세 개의 바이트를 모두 고친 뒤 다시 부름 | **실행부가 내주는 플레이북은 사본이다.** 다시 부르면 원문 그대로이고, 실행에 쓰는 원문도 바뀌지 않는다 |
| **[IC-U291](../pkg/inventory/observerun/api_test.go) ✅** | FindMarked · KillMarked · Reap에 빈 표지, 실행 ID가 빠졌거나 모양이 다른 표지, 다른 환경 변수를 넘김. 이어서 NewRunID로 만든 실행의 표지 | **프로세스를 다루는 공개 함수는 표지의 형식이 다르면 찾거나 끝내기 전에 거절한다.** 앞의 것은 모두 ErrMark이고 아무것도 찾거나 끝내지 않는다. 형식만 보며, 그 실행을 누가 시작했는지는 호출 조건으로 둔다. 실행 ID의 표지는 받고, 그 실행의 프로세스가 없으면 빈 결과다 |
| **[IC-US1](../pkg/inventory/observerun/carry_test.go) ✅** | 세 노드(web · db · app)를 모두 관측 → web만 → 직전에 이어 받은 db만 | **마지막 세대의 출처는 web 둘째, db 셋째, app 첫째 실행이다.** 고르지 않은 노드는 점검 · 관측 인벤토리에 없다. 직전에 c1이던 db가 이번에는 n1이다. Received는 이번에 받은 파일만 세고 이어 받은 수는 CarriedFiles에 따로 센다. 두 번 이어 받은 app의 관측 시각은 첫째 실행의 것 그대로다 |
| **[IC-US2](../pkg/inventory/observerun/carry_test.go) ✅** | app만 골랐는데(별칭 n1) app의 네트워크 결과가 이번에 빠짐. 직전 세대에는 그 파일이 있음 | **「불완전」이다.** 예전 파일이 이번 관측의 실패를 가리지 못한다(이어 받은 자리는 c…라 n… 자리를 채울 수 없다). results/는 그대로이고 받은 것은 `partial/`로 간다 |
| **[IC-US3](../pkg/inventory/observerun/carry_test.go) ✅** | 빈 선택 · 접근 정보에 없는 노드 · 실행 기록이 없는 지금 결과로 StartNodes. 이어서 첫 관측에서 모든 노드를(중복 포함) 고름 | **실행을 만들기 전에 거절한다**(RefusedError: 까닭과 노드 ID). 실행 자리도 상태도 생기지 않는다. 모든 노드를 고르면 지금 결과가 없어도 Start와 같은 결과다(노드 · 받은 수 · results/의 파일) |
| **[IC-US4](../pkg/inventory/observerun/carry_test.go) ✅** | 고르지 않은 노드 둘(app · cache)이 지금 결과에 없음. 이어서 그 둘을 선택에 더함. 그 뒤 db를 접근 정보에서 빼고 web만 다시 관측 | **시작 전에 그 노드를 모두 돌려준다**(차례대로). 선택에 더하면 시작한다. 접근 정보에서 뺀 노드는 새 세대에서 빠진다 |
| **[IC-US5](../pkg/inventory/observerun/carry_test.go) ✅** | 일부 관측이 도는 동안 이어 받을 db의 파일을 바꿈 · 더함 · 지움(실행 ID는 그대로) | **새 세대를 올리지 않는다.** 맞바꾸기 직전에 실행 ID와 이어 받을 노드의 파일 목록 · 내용을 시작 때와 견준다. results/는 그때의 것으로 남고 까닭이 로그에 나온다 |
| **[IC-US6](../pkg/inventory/observerun/carry_test.go) ✅** | 시작 때 실행 자리의 `carry/`에 복사한 파일을 실행 도중 고침 | **「불완전」이다.** 합칠 때 시작 때의 지문과 견주어, 어느 노드의 어느 파일이 바뀌었는지 보인다 |
| **[IC-US7](../pkg/inventory/observerun/carry_test.go) ✅** | 신뢰할 공개 키(와 서명 키)를 바꾼 뒤 web만 관측 | **세대를 올리지 않는다.** 이어 받은 결과도 끝날 때 신뢰하는 키로 검증한다. 새로 받은 web은 통과하고, 실패한 쪽은 「db (openssl) carried over from run …」처럼 이어 받은 노드로 보인다(그 노드를 다시 골라 관측하면 된다) |
| **[IC-US8](../pkg/inventory/observerun/carry_test.go) ✅** | 일부 관측이 실패 · 중지로 끝남 | **이어 받은 파일을 합치지 않는다.** Received는 이번에 받은 것뿐이고 CarriedFiles는 0이다. 노드 정리 인벤토리에도 고른 노드만 있다. results/는 그대로다 |
| **[IC-US9](../pkg/inventory/observerun/carry_test.go) ✅** | 이 기능 전의 전체 관측 기록(carried · run 칸이 없고 노드 항목은 alias · node · os뿐, 노드별 파일 지문 없음)이 지금 결과의 기록 | **그대로 읽힌다.** 모든 노드의 출처는 그 실행과 그 완료 시각이다. 그 기록에서 일부 관측을 이어 가면 새 세대의 이어 받은 노드는 처음 관측한 실행 · 시각을 지키고, 이번에 읽은 파일의 지문이 생긴다 |
| **[IC-US10](../pkg/inventory/observerun/carry_test.go) ✅** | 기록에는 db · app이 있지만 results/에서 그 결과 파일만 모두 지운 뒤 web만 고름 | **시작 전에 db · app을 모두 돌려준다**(RefuseNotCarried). 실행 자리가 생기지 않는다. 점검 뒤에 파일이 사라지면 지금처럼 실행 안의 「실패」다 |
| **[IC-US11](../pkg/inventory/observerun/carry_test.go) ✅** | 세대 사이에 이어 받을 db의 파일을 서명이 맞는 다른 결과로 바꿈(지난 세대에서 이어 받은 자리 c… · 관측한 자리 n… 두 경우) | **새 세대를 올리지 않는다.** 지난 세대가 기록한 파일 이름과 지문으로 복사할 바이트를 견주므로, 바뀐 바이트가 처음 관측한 실행의 출처를 물려받지 못한다. results/는 그대로다 |
| **[IC-US12](../pkg/inventory/observerun/carry_test.go) ✅** | web은 새로 관측하고 db는 이어 받은 실행이 결과를 맞바꾼 직후에 끊김(실행 기록의 두 수가 빈 경우 포함) | **다음 시작의 복구 뒤 실행 기록 · 상태와 ResultsSource의 받은 수 · 이어 받은 수가 각각 같다.** 복구가 지금 세대의 기록에서 두 수를 채운다 |
| **[IC-US13](../pkg/inventory/observerun/drift_test.go) ✅** | 관측 직후 · 이어 받은 세대 직후 ResultsDrift, 기록이 없는 results/ | **모든 노드가 「기록과 같음」(same)이다.** 기록이 없으면 nil이다. Source.Files는 노드마다 이름과 지문을 돌려주고, 지문은 그 파일의 바이트와 같다 |
| **[IC-US14](../pkg/inventory/observerun/drift_test.go) ✅** | 기록된 파일의 내용을 바꿈(이름 · 개수 그대로). 같은 노드에 파일 추가 · 삭제를 겹침. 이어 받은 노드(c…)의 파일 내용을 바꿈 | **그 노드가 「내용이 다름」(changed)이다.** 여러 가지가 겹치면 상태는 changed > missing > extra > unverifiable > same 가운데 앞선 하나이고, 해당 파일 목록은 모두 채운다 |
| **[IC-US15](../pkg/inventory/observerun/drift_test.go) ✅** | 그 노드의 별칭으로 파일을 더함. 기록된 파일을 지우거나 그 이름 자리에 디렉터리 · 심볼릭 링크를 둠 | **「기록 밖 파일」(extra) · 「기록에 있는데 없음」(missing)이다.** 보통 파일이 아닌 것은 결과 로더도 읽지 않으므로 없는 것이다 |
| **[IC-US16](../pkg/inventory/observerun/drift_test.go) ✅** | 노드별 파일과 지문이 없는 옛 기록(이름은 기록의 files에만 있음) | **이름이 모두 맞으면 「내용 확인 불가」(unverifiable)이다.** 더하거나 지우면 지금처럼 이름으로 extra · missing이다. Source.Files는 이름과 노드만 있고 지문이 비어 있다 |
| **[IC-US17](../pkg/inventory/observerun/drift_test.go) ✅** | 기록에 없는 별칭(old-openssl.json · n9-net.json), 이름 끝이 맞지 않는 파일(x.json · n1-notes.json), 로더가 읽지 않는 파일(.hidden.json · notes.txt) | **앞의 두 부류는 노드가 아니라 Unknown에 모인다.** 로더가 읽지 않는 파일은 보지 않는다. 노드의 상태는 바뀌지 않는다 |
| **[IC-US18](../pkg/inventory/observerun/drift_test.go) ✅** | 결과 파일을 읽지 못함(읽기 함수를 바꿔 끼워 만든 실패) | **오류를 돌려준다.** 「내용이 다름」으로 치지 않고 ErrResultsChanged와도 구분된다 |
| **[IC-US19](../pkg/inventory/observerun/drift_test.go) ✅** | 대조하는 동안 세대가 다른 실행으로 맞바뀜(늘 · 한 번). 맞바뀜이 읽기 오류(앞 세대에만 있던 이름의 「파일 없음」)로 나타나는 경우 포함 | **한 번 다시 센다.** 그래도 바뀌면 ErrResultsChanged이고, 한 번만 바뀌었으면 다시 센 세대의 결과를 돌려준다. 읽기 오류가 나도 실행 ID가 바뀌었으면 읽기 오류가 아니라 맞바뀜으로 다룬다 |
| **[IC-OR1](../pkg/inventory/observerun/runkeys_test.go) ✅** | 노드에 수집기를 놓는 작업 | **대상 JVM의 계정이 에이전트에 닿는다.** 스테이징 폴더는 0711이라 다른 계정이 지나갈 수 있고, 목록을 읽거나 쓰지는 못한다. `collector.jar`는 0644다. 노드에 놓는 것은 수집기 셋과 `collector.jar`뿐이고 서명 키는 놓지 않는다 |
| **[IC-OR2](../pkg/inventory/observerun/runkeys_test.go) ✅** | JVM에 붙지 못해 정적 관측으로 넘어간 관측이 잘 끝남 | 수집기가 표준 오류에 적은 까닭이 노드와 수집기 이름을 달고 실행 로그에 남는다 |

### K. 문체의 경계 (`tools/checkprose`): 엔진은 상류에

문서와 화면 문구의 한국어를 잰다. **한 번 없앤 말이 다시 들어오지 않게** 막는 것이 전부다.
지금 있는 것은 `baseline.tsv`에 파일마다 적어 두고 **늘어나는 것만** 막는다.

**엔진과 그 케이스(IC-K1~18)는 2026-09-17에 상류 pqcota `tools/checkprose`로 옮겼다.** 코드를
리포마다 복사해 두면 HTML 주석 덮기 같은 공통 수정을 세 곳에 같은 커밋으로 맞춰야 했고, 어느
쪽이 원본인지가 라이선스 문제가 됐다. 이 리포에는 설정만 둔다: `rules.tsv`(무엇을 막나. `게이트`·
`머신`처럼 이 리포만의 낱말은 여기서 정한다) · `notices.tsv`(알림) · `overlap.txt`(잘못 잡는 말) ·
`files.txt`(마크다운 밖에서 볼 화면 문구 파일) · `baseline.tsv`(기준선). Makefile이 상류의 판을 고정해
이 설정으로 돌린다(`PROSE_CHECKER`). 케이스 관문(IC-M8)은 이 절에 번호가 없으므로 아무것도 재지
않는다.

### B. 두 말의 짝 (`tools/checklang`) ✅

공개 사이트 두 장(`docs/*.html`)은 문구를 두 벌 적어 두고 CSS 두 줄로 한쪽을 숨긴다. 이
방식은 **한쪽 말로 볼 때는 멀쩡해 보이는 고장**을 만든다. `<span lang="ko">`를 닫지 않은
자리가 아홉 곳 있었는데, 닫는 태그가 없으니 파서가 뒤따르는 `<span lang="en">`을 그 안으로
넣었고, 영어로 열면 바깥 한국어가 숨겨질 때 안쪽 영어까지 함께 사라져 표 머리글 여섯과 표
셀 셋이 통째로 빈칸이 됐다. 한국어로 보면 아홉 자리가 다 멀쩡했다.

**위의 관문 넷이 그것을 하나도 잡지 못했다.** 사람이 사이트를 영어로 열어 본 날에야 드러났다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-B1](../tools/checklang/main_test.go) ✅** | `</span>`이 빠져 한국어가 영어를 품은 자리 | 잡는다. **2026-08-27에 실제로 난 고장의 모양이다.** 한국어로 보면 멀쩡해서 사람 눈으로는 걸러지지 않던 자리다 |
| [IC-B2](../tools/checklang/main_test.go) ✅ | 한 말만 적힌 자리 | 잡는다. 다른 말로 열면 그 자리가 빈다 |
| **[IC-B3](../tools/checklang/main_test.go) ✅** | 나란히 적힌 올바른 짝 | 통과시킨다. 두 장의 요소 오백두 개가 모두 이 모양이라, 오탐을 내면 관문을 아무도 켜지 않는다 |
| [IC-B4](../tools/checklang/main_test.go) ✅ | `<html lang="ko">` | 세지 않는다. 문서 전체의 초깃값이라 짝이 없는 것이 맞다. 스크립트가 막혀도 한국어가 보이게 하는 자리다 |
| **[IC-B5](../tools/checklang/main_test.go) ✅** | `lang="kr"` 같은 오타 | 잡는다. CSS 두 줄은 `ko`·`en`에만 걸리므로 그 값은 **두 말에서 모두 보인다**. 숨겨지는 고장보다 알아채기 어렵다 |
| **[IC-B6](../tools/checklang/main_test.go) ✅** | 중첩된 자리 | **바깥만 짚는다.** 안쪽까지 세면 아홉 자리가 열여덟 줄로 나와 무엇을 고쳐야 하는지 흐려진다. 바깥의 닫는 태그를 넣으면 둘 다 풀린다 |
| **[IC-B7](../tools/checklang/main_test.go) ✅** | 「정의」처럼 짧고 흔한 낱말이 앞쪽에도 있는 원본 | 앞쪽이 아니라 **실제 자리의 줄**을 짚는다. 품은 글자를 원본에서 되찾는 첫 판은 437을 357로, 438을 242로 짚었다. 그래서 토크나이저로 태그가 나온 줄을 센다 |
| [IC-B8](../tools/checklang/main_test.go) ✅ | 원본의 태그 순서와 트리 순서가 어긋남 | 줄을 통째로 버리고 파일 이름만 낸다. **어긋난 줄은 없는 줄보다 나쁘다** |
| [IC-B9](../tools/checklang/main_test.go) ✅ | `docs/`에 장이 하나도 없음 | 통과가 아니라 오류다. 경로가 어긋난 날 아무것도 재지 않으면서 통과 표시만 내면, 막을 것을 못 막는 관문이 된다 |

> **글자를 세는 검사로는 안 됩니다.** 닫는 태그가 빠져도 글자는 그대로 남아 있어서, 문자열을
> 세는 방식은 아홉 자리를 모두 통과시킵니다. 고장이 브라우저가 그 HTML을 **어떻게 읽는가**에서
> 생기므로 같은 규칙으로 읽는 파서(`golang.org/x/net/html`)라야 보입니다. `tools/checktext`가
> `go/ast`를 쓰는 것과 같은 이유입니다(IC-T2).

### M. 번호와 테스트의 대응 (`tools/checkcases`) ✅

이 문서 첫머리가 **「케이스 번호가 곧 테스트 파일 링크입니다」**라고 약속한다. 그 약속을
사람이 지키게 두었더니 백일흔넷 가운데 링크가 하나도 없었고, 두 주 동안 아무도 몰랐다.
그래서 **약속을 지키는 일을 기계에 맡긴다.** 링크는 `-write`가 만든다.

**이 리포의 케이스 표는 둘이다.** 인벤토리는 이 문서에, 러너는
[`saas/runner/README.md`](../saas/runner/README.md)에 있다. 코드가 거기 있으니 케이스도 거기
있어야 한다. 관문이 둘을 함께 읽고, 문서마다 맡는 접두어(`IC` · `RUN`)만 그 문서에서 찾는다.
같은 접두어를 표 둘이 나눠 맡을 때는 표마다 읽는 시험 자리를 적고, 테스트 파일은 더 깊은 자리를
적은 표에 속한다. 화면 리포(pqcaton-ui)는 같은 엔진에 자기 표와 자리를 준다. 화면을 옮기며 표를 나눴고, 번호는 그대로다.

**문서와 접두어의 목록은 코드가 아니라 [`tools/checkcases/docs.tsv`](../tools/checkcases/docs.tsv)에
있다.** 엔진은 리포마다 같고 다른 것은 이 목록뿐이기 때문이다. 문서마다 접두어를 둘로 나눠 적는다.
`owned`는 이 리포의 테스트가 재는 것이고, `external`은 다른 리포가 재므로 여기서는 테스트를
요구하지 않는 것이다. 경로는 리포 루트 기준이다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-M1](../tools/checkcases/main_test.go) ✅** | 테스트가 `// IC-R1·R2·R3`로 번호를 축약해 적음 | 셋으로 펴서 읽는다. 못 펴면 「✅ 인데 테스트가 없다」가 거짓으로 뜬다. 이 도구를 만들기 전에 손으로 세다가 실제로 여섯 건을 그렇게 잘못 셌다 |
| [IC-M2](../tools/checkcases/main_test.go) ✅ | 번호 칸의 두 모양(굵은 것·안 굵은 것)과 이미 링크가 붙은 것 | 셋 다 읽는다. 하나라도 못 읽으면 그 케이스만 관문 밖이 된다 |
| **[IC-M3](../tools/checkcases/main_test.go) ✅** | `-write`로 링크를 찍음 | **굵게와 상태 표시를 그대로 둔다.** 모양이 달라지면 사람이 diff를 못 읽고, 못 읽으면 다음부터 안 돌린다 |
| [IC-M4](../tools/checkcases/main_test.go) ✅ | 찍은 문서를 다시 찍음 | 달라지지 않는다. 링크가 겹쳐 쌓이면 문서가 망가진다 |
| [IC-M5](../tools/checkcases/main_test.go) ✅ | 한 번호를 두 파일이 잼(엣지판·본판) | 둘 다 잡고 정렬해 첫 파일로 링크한다. 어긋남으로 세지 않는다 |
| **[IC-M6](../tools/checkcases/main_test.go) ✅** | **함께 나가는 문서와 테스트** | 실제로 맞는다. 위 다섯은 만들어 낸 입력으로 재는 것이라, 진짜 리포를 재는 이 케이스가 이 도구의 존재 이유다 |
| **[IC-M7](../tools/checkcases/main_test.go) ✅** | 픽스처로 케이스 표 한 줄을 문자열에 담은 테스트 파일 | **주석의 번호만 잡는다.** 파일 전체를 정규식으로 훑었더니 그 문자열 때문에 미구현 케이스 하나가 이 도구의 테스트 파일로 링크됐다. `IC-T2`와 같은 답을 쓴다 |
| **[IC-M8](../tools/checkcases/main_test.go) ✅** | 케이스 표가 `external`로 적은 접두어의 행을 가짐 | **케이스로 읽지 않는다.** 테스트가 다른 리포에 있는 행을 읽으면 남의 리포에 있는 테스트를 「없다」고 막는다. 목록에서 빼지 않고 `external`로 적어서, 왜 재지 않는지를 설정에 남긴다 |
| [IC-M9](../tools/checkcases/main_test.go) ✅ | `docs/`의 표와 테스트 바로 옆의 표 | 링크가 **그 문서에서 본 상대 경로**다. 한 가지로 적으면 한쪽이 깨진다 |
| **[IC-M10](../tools/checkcases/main_test.go) ✅** | 케이스 표에 `owned`에도 `external`에도 없는 접두어의 행이 있음 | **막는다.** 예전에는 아무 표시 없이 건너뛰었다. 그러면 새 접두어가 들어와도 아무도 모르고, 그 행들은 처음부터 관문 밖에 있다 |
| **[IC-M11](../tools/checkcases/main_test.go) ✅** | `docs.tsv`의 잘못된 행(칸 수, 리포 밖이나 정규형이 아닌 경로, 같은 경로 둘, 엔진이 모르는 접두어, 빈 항목·중복 항목, 아무 접두어도 다루지 않는 행, 빈 설정, 없는 파일) | **고쳐 읽지 않고 막는다.** 설정이 틀렸는데 관문이 통과하면, 그 통과는 아무것도 재지 않은 결과일 수 있다 |
| **[IC-M12](../tools/checkcases/main_test.go) ✅** | 한 접두어를 `owned`와 `external`에 함께 적음(한 행 안이든 두 행에 걸쳐서든) | **막는다.** 이 리포가 재면서 남도 잰다는 말은 둘 중 하나가 틀렸다는 뜻이다. 두 문서가 같은 접두어를 `external`로 적는 것은 된다 |
| [IC-M13](../tools/checkcases/main_test.go) ✅ | `docs.tsv`가 `tools/checkcases/`에 있음 | 경로를 **리포 루트 기준**으로 읽는다. 설정 파일 자리에서 이어 붙이면 문서를 못 찾는다. 링크도 그 경로에서 계산한다 |
| **[IC-M14](../tools/checkcases/main_test.go) ✅** | 축약한 번호의 행(`CP-TOKEN-4·5·6` 꼴)에서 링크를 벗기고 `-write` | **링크를 다시 찍는다.** 관문은 링크를 첫 번호로 걸고 `-write`는 행의 글자 전체로 테스트를 찾아서, 축약한 행만 복구되지 않았다. 그 행만 손으로 붙여야 했다 |
| **[IC-M15](../tools/checkcases/main_test.go) ✅** | 번호 칸이 `[번호]`처럼 괄호만 씌워져 있고 링크가 없음 | **아직 링크되지 않은 케이스 행으로 읽는다.** 못 읽으면 그 행이 아무 표시 없이 관문 밖으로 나가 테스트 없는 ✅ 행도 막히지 않는다. `-write`가 링크를 붙인다 |
| **[IC-M16](../tools/checkcases/main_test.go) ✅** | 같은 `IC` 접두어를 표 둘이 맡고, 넷째 칸에 리포 전체(`.`)와 `ui`를 적음. 세 칸으로 적은 표도 함께 | **더 깊은 자리를 적은 표가 그 테스트를 맡고, 링크도 그 표에서 본 경로로 찍는다.** 세 칸 설정은 예전처럼 리포 전체를 읽는다. 화면 번호를 공개 표에 두면 막는다 |
| **[IC-M17](../tools/checkcases/main_test.go) ✅** | 한 번호가 두 표에 있음 | **막는다.** 행을 옮기다 원래 표에 남겨 두면 두 표가 같은 번호를 서로 다른 뜻으로 적게 된다 |
| **[IC-M18](../tools/checkcases/main_test.go) ✅** | 번호를 단 테스트가 어느 표의 시험 자리에도 없음 · 같은 깊이로 두 표에 걸침 · 없는 디렉터리를 시험 자리로 적음 | **셋 다 막는다.** 시험 자리를 좁히다 빠뜨린 테스트가 아무 표시 없이 관문 밖으로 나가지 않게 한다 |

> **막는 것은 셋이다.** ✅ 인데 테스트에 번호가 없는 것, 테스트에 있는데 문서에 없는 것,
> 그리고 ⏳·🔜 인데 테스트가 있는 것(표시가 낡았다는 뜻이다).
> 여기에 더해 설정 자체가 틀린 것(IC-M11·M12)과 어느 쪽으로도 분류하지 않은 접두어의
> 행(IC-M10)도 막는다.

### DC. 문서의 짝과 링크 (`tools/checkdocs`) ✅

문서는 영어가 기본(`x.md`)이고 한국어는 짝(`x.ko.md`)이다(pqcota와 같은 형상). 두 판이 따로 고쳐지면 한쪽만 낡고, 문서를
옮기면 링크가 아무 표시 없이 끊긴다. 그래서 짝 · 링크 · 두 판의 사실을 기계가 잰다(`make check-docs`). 짝이 없어도 되는 문서는
[`tools/checkdocs/single.txt`](../tools/checkdocs/single.txt)에 까닭과 함께 적는다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-DC1](../tools/checkdocs/main_test.go) ✅** | 짝의 첫 줄이 서로를 가리키고 링크 · 앵커 · 판 번호 · 케이스 ID · 셸 명령이 맞는 리포 | 통과한다. 주석 줄 · 줄 끝 주석은 빼고 `<…>` 자리 표시는 하나로 본다. single.txt의 문서는 짝이 없어도 된다 |
| **[IC-DC2](../tools/checkdocs/main_test.go) ✅** | 없는 파일로의 링크 · 없는 제목의 앵커 · 코드 안의 링크 꼴 · 바깥 URL | 앞의 둘을 줄 번호와 함께 막고, 뒤의 둘은 보지 않는다 |
| **[IC-DC3](../tools/checkdocs/main_test.go) ✅** | 한국어 판만 있음 · 영어 문서에 짝도 single.txt 항목도 없음 · 언어 전환 줄이 틀림 | 셋 다 막는다 |
| **[IC-DC4](../tools/checkdocs/main_test.go) ✅** | 두 판의 판 번호 · 케이스 ID · 셸 명령이 다름 | **막는다.** 한쪽만 고친 판 번호나 명령이 남지 않는다 |
| **[IC-DC5](../tools/checkdocs/main_test.go) ✅** | 한국어 문서가 영어 판을, 영어 문서가 한국어 판을 가리킴 | 막는다. 언어 전환 줄과 짝이 없는 문서로의 링크는 그대로 두고, 글자가 언어 이름이거나 파일 이름인 링크(일부러 다른 말의 판을 가리킴)는 받는다. single.txt에 ko로 적은 문서는 한국어 문서로 본다 |
| [IC-DC6](../tools/checkdocs/main_test.go) ✅ | 영어 · 한국어 · 엠대시 · 괄호 · 강조 · 같은 제목 | 앵커를 GitHub의 규칙으로 센다(`a--b`, `-1` · `-2`) |
| **[IC-DC7](../tools/checkdocs/main_test.go) ✅** | `docs/` 페이지의 `./` · 같은 페이지 앵커 · 같은 폴더 파일 · 바깥 URL · `docs/` 밖을 가리키는 상대 경로 · 없는 파일 · 없는 앵커 | **Pages 산출물 기준으로 잰다.** 앞의 넷은 받고, 뒤의 셋은 막는다 |
| **[IC-DC8](../tools/checkdocs/main_test.go) ✅** | 이 리포 `main`의 절대 URL이 있는 경로 · 없는 경로 · 없는 앵커를 가리킴, 태그의 URL | 없는 경로와 없는 앵커를 막고, 태그 URL은 보지 않는다 |
| **[IC-DC9](../tools/checkdocs/main_test.go) ✅** | summary.txt에 적은 영어판이 원문과 명령이 다름(요약임을 밝힘 · 밝히지 않음), 적지 않은 짝 | 요약임을 밝히면 받고, 밝히지 않으면 막는다. 적지 않은 짝은 그대로 견준다 |
| **[IC-DC10](../tools/checkdocs/main_test.go) ✅** | ID로 짝지은 두 판의 행: 첫 칸 · 열 개수(인라인 코드 안의 세로 막대는 칸을 나누지 않음) · 행 안의 링크 대상이 같음 · 다름 | **두 판의 케이스 표는 행마다 같은 사실이다.** 같으면 통과하고, 첫 칸 · 열 개수 · 링크가 다르면 막는다 |
| **[IC-DC11](../tools/checkdocs/main_test.go) ✅** | 한쪽에만 있는 케이스 · 한 판 안의 중복 ID · 차례가 다름 · 제목 수가 다름 | 모두 막는다. 케이스는 케이스 관문이 영어판에서 한 번만 세고, 이 관문은 두 판이 같은지만 본다 |
| **[IC-DC12](../tools/checkdocs/main_test.go) ✅** | 케이스 관문이 영어판 링크를 다시 찍은 뒤 `-sync-cases` | 한국어판의 같은 ID 행 첫 칸만 영어판대로 바뀌고 나머지 칸은 그대로다 |
| **[IC-DC13](../tools/checkdocs/main_test.go) ✅** | 짝 문서의 한쪽에만 있는 링크 · 한쪽에만 있는 절 · 옛 앵커를 `<a id="…">`로 남김 | **모든 짝은 같은 파일을 가리키고 같은 짜임이다.** 링크 집합과 수준별 제목 수가 다르면 막고, `<a id>`는 앵커로 센다 |
| **[IC-DC14](../tools/checkdocs/main_test.go) ✅** | 링크 글자가 줄을 넘김(인용 줄 포함) · 한쪽 판에서만 줄을 넘김 | **여러 줄에 걸친 링크도 잰다.** 대상이 없으면 막고, 두 판의 링크 집합은 같게 센다 |
| **[IC-DC15](../tools/checkdocs/main_test.go) ✅** | 릴리스 노트 짝(`notes.txt`): 영어판의 판 절이 한국어판 앞부분과 같음 · 함께 있는 판의 날짜 · 차례 · Apache-2.0 전환일 · 판 번호 · 케이스 ID · 링크한 파일이 다름 · 한국어판에 없는 판 | **두 언어의 릴리스 노트는 영어판에 있는 판마다 같은 사실을 적는다.** 한국어판에는 옛 판의 절이 더 있어도 되고, 적은 차이는 모두 막는다 |
| **[IC-DC16](../tools/checkdocs/main_test.go) ✅** | 아직 발행한 판이 없는 리포의 노트: 두 판이 같은 판 번호의 작성 중 절만 둠 · 판 절이 없음 · 작성 중 판이 다름 · 한쪽에만 발행한 판 | **앞의 것은 받고 나머지는 막는다.** 발행 이력이 없는데 이력처럼 보이는 절을 지어 넣지 않게 한다 |

### V. 선언 형식과 자체 검사 (`pkg/inventory/decl`) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-D9](../pkg/inventory/decl/decl_test.go) ✅** | IP 없는 노드 / 스코프에만 있고 IP 표에 없는 노드 | **둘 다 짚고 결과를 같게 알려 준다**. IP가 노드로 이어지지 않으면 선언 엣지는 미관측으로, 관측 엣지는 UNDECLARED로 구분된다 |
| [IC-D10](../pkg/inventory/decl/decl_test.go) ✅ | 같은 IP를 노드 둘이 주장 | 짚는다. IP가 뒤에 오는 노드로 이어져 통신이 엉뚱한 노드에 붙는다 |
| **[IC-D17](../pkg/inventory/decl/decl_test.go) ✅** | 같은 관측 이름을 노드 둘이 주장 | 짚는다. IP를 겹쳐 주장하는 것과 같은 사태다. 한쪽만 이기므로 그 기계의 자산이 남의 노드에 붙고, 진 노드의 선언은 미관측으로 남는다. 대소문자는 가리지 않는다 |
| **[IC-D18](../pkg/inventory/decl/decl_test.go) ✅** | 다른 노드의 이름을 관측 이름으로 적음 | 짚는다. 어느 쪽에 붙을지를 적은 순서가 정하게 된다. 겹치지 않으면 짚지 않는다 |
| [IC-D11](../pkg/inventory/decl/decl_test.go) ✅ | IP 자리에 `10.0.0.1:8443` · `db.internal` | 둘 다 짚는다. 잇기는 문자열이 정확히 맞을 때만 된다 |
| [IC-D12](../pkg/inventory/decl/decl_test.go) ✅ | 스코프 밖을 가리키는 자산·엣지 | 짚는다. 늘 미관측으로 남고 그것이 「없다」로 읽힌다 |
| [IC-D13](../pkg/inventory/decl/decl_test.go) ✅ | 포트 0인 엣지 | 짚는다. 엣지 동일성에 포트가 들어간다 |
| [IC-D14](../pkg/inventory/decl/decl_test.go) ✅ | 앞뒤가 맞는 선언 | **조용하다**. 막는 것만 재면 전부 짚어도 통과한다 |
| [IC-D15](../pkg/inventory/decl/decl_test.go) ✅ | 파일 왕복 | 화면이 쓴 것을 명령이 그대로 읽는다 |
| [IC-D16](../pkg/inventory/decl/decl_test.go) ✅ | 조직을 안 적음 | `local` |

### CV. 수집기 판 확인 (`pkg/inventory/collectorver`) ✅

수집기를 실행하지 않고 Go 빌드 정보와 JAR의 manifest · `pom.properties`만 읽는다. 픽스처는 리포에 바이너리를 넣지 않고 시험
중에 상류와 같은 모양(의존 모듈을 옆 폴더 replace로 가리키고 태그를 단 git 체크아웃)으로 빌드한다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-CV1](../pkg/inventory/collectorver/collectorver_test.go) ✅** | 깨끗한 태그 체크아웃에서 빌드(의존은 옆 폴더 replace) | **확인 불가(replace 의존)**. 수집기 자신의 판 · 커밋은 읽히지만 replace한 의존의 실제 소스는 알 수 없다. 지금의 상류 빌드가 모두 이렇다 |
| **[IC-CV2](../pkg/inventory/collectorver/collectorver_test.go) ✅** | 옛 판(v0.10.6) 태그에서 빌드 | **맞지 않음**. v0.26.2 때의 옛 `pqcota-jvmscan` 위험을 막는다 |
| **[IC-CV3](../pkg/inventory/collectorver/collectorver_test.go) ✅** | `-buildvcs=false` · 고친 트리 · 태그 뒤 커밋 | 모두 **확인 불가**(devel · dirty · 의사 판). 판이 찍혀 있어도 그대로 믿지 않는다 |
| **[IC-CV4](../pkg/inventory/collectorver/collectorver_test.go) ✅** | 상류 데모처럼 다른 모듈에서 replace로 끌어와 빌드 | 선언된 판이 맞아도 **확인 불가**(로컬 replace), 선언된 판은 보인다. 로컬 replace가 옛 소스여도 통과시키지 않는다 |
| [IC-CV5](../pkg/inventory/collectorver/collectorver_test.go) ✅ | Windows 교차 빌드(PE) | 같은 빌드 정보로 읽는다(의존이 replace라 리눅스와 같이 확인 불가). Windows 수집기도 같은 기준으로 본다 |
| [IC-CV6](../pkg/inventory/collectorver/collectorver_test.go) ✅ | 빌드 정보 없는 파일 · 다른 모듈 · 고정 판을 모르는 화면 | **확인 불가**. 읽을 수 없는 것을 통과로 세지 않는다 |
| **[IC-CV7](../pkg/inventory/collectorver/collectorver_test.go) ✅** | `collector.jar`: 지금 상류처럼 판 없음 · `Implementation-Version` · `pom.properties` · 다른 판 · 깨진 파일 | 판 없음은 확인 불가(판 없음), 같은 판이라도 커밋 · 수정 여부가 없으면 확인 불가(커밋 정보 없음), 다른 판은 맞지 않음, 깨진 파일은 확인 불가. JAR은 실행하지 않고 판을 읽는다 |
| [IC-CV8](../pkg/inventory/collectorver/collectorver_test.go) ✅ | 수집기끼리 다른 정식 판 | 섞였다고 알린다. 하나하나가 맞아 보여도 섞인 묶음은 막는다 |
| **[IC-CV9](../pkg/inventory/collectorver/collectorver_test.go) ✅** | 옆 `pqcota-common`을 v0.10.6으로 바꿔 빌드 | **결코 확인됨이 되지 않는다**(확인 불가, replace 의존). 빌드 정보에 실제 소스 판이 드러나지 않는다는 실물의 한계를 시험으로 고정한다 |
| **[IC-CV10](../pkg/inventory/collectorver/collectorver_test.go) ✅** | replace 없이 의존을 그 판으로 받아 태그 체크아웃에서 빌드 | **확인 불가(h1 없음)**. 의존에 replace가 없고 커밋은 읽히지만, VCS 빌드는 빌드 정보에 주 모듈의 h1이 없어 고정한 h1과 견줄 수 없다 |
| **[IC-CV11](../pkg/inventory/collectorver/module_test.go) ✅** | 상류 v0.14.0 릴리스 모양의 빌드(수집기 모듈을 의존 모듈로 받아 빌드: 주 모듈에 판과 h1, replace · VCS 없음) · 고정 h1이 다름 · 고정 h1 모름 · 같은 판 이름에 내용만 바꾼 모듈 | **h1이 고정한 값과 같을 때만 확인됨**. 고정 h1이 다르거나 내용만 바꾼 모듈로 빌드했으면 **맞지 않음(판은 같지만 내용 해시가 다름)**이라 override로 풀리지 않는다. 고정 h1을 모르면 확인 불가 |
| **[IC-CV12](../pkg/inventory/collectorver/collectorver_test.go) ✅** | 상류 v0.14.0 `collector.jar`: 판 · 커밋 · `X-Pqcota-Dirty: false` / `true` / 다른 판에 `true` · 직접 빌드한 판(`devel` · `git describe` 꼴 · `-dirty`) · 임의 문자열 · 500자 판 · 커밋 꼴이 아닌 값 | 커밋을 읽고 확인됨. `X-Pqcota-Dirty: true`는 Go의 dirty 빌드처럼 **확인 불가(dirty)**, 정식 판이 다르면 그보다 먼저 맞지 않음. 직접 빌드한 판은 다른 판이 아니라 **확인 불가**(devel · 태그 뒤 커밋 · dirty)이고 본 판으로 세지 않는다. 수정 여부가 `false` · `true`가 아니거나(`unknown`) 커밋이 꼴이 틀리면 확인 불가(커밋 정보 없음). 화면에 옮기는 판은 64자에서 자르고, 커밋은 40 · 64자 16진수만 받는다 |
| **[IC-CV13](../pkg/inventory/collectorver/module_test.go) ✅** | 생성 코드 `pin_gen.go`의 고정 값과 리포의 `go.mod` · `go.sum` | **같아야 한다**. go.mod를 올리고 `go run ./tools/genpin`을 돌리지 않으면 막힌다(`make verify-generated`도 잰다). 수집기 모듈의 고정 값이 반드시 있다 |
| **[IC-CV14](../tools/genpin/main_test.go) ✅** | 생성기(`tools/genpin`)에 준 `go.mod` · `go.sum`: 정상 · 모듈 zip의 h1 없이 `/go.mod` 줄만 · 같은 모듈 · 판에 h1 둘 · go.mod가 모듈을 요구하지 않음 | 모듈 zip의 h1만 고르고 생성물에 **판과 h1을 함께** 적는다(`/go.mod` 줄의 해시를 고르지 않는다). h1이 없거나, 둘로 모순되거나, 요구하지 않으면 **생성하지 않는다** |

### CF. 공식 릴리스 수집기 자산 (`inventory/cmd/pqcaton-collectors`) ✅

데모와 종단 검증이 쓰는 유일한 수집기 경로다. 받은 파일은 실행하지 않는다. 시험은 가짜 릴리스(묶음 · JAR · manifest ·
SHA256SUMS)와, 증명 묶음이 파일의 다이제스트에 묶인 것을 흉내 내는 가짜 출처 증명으로 돈다. 실제 자산과 `gh attestation`은
데모 종단 검증(IC-U152)이 쓴다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-CF1](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | 온전한 릴리스를 받음 | **여덟 단계를 순서대로 거쳐**(받기 · 자산의 출처 증명 · SHA256SUMS · 안전한 풀기 · manifest 대조 · 꺼낸 실행 파일의 출처 증명 · 예상한 파일만 · 원자적 이동) 대상에 정해진 파일만 둔다. 다시 확인해도 통과하고 임시 폴더가 남지 않는다 |
| **[IC-CF2](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | go.mod가 고정한 판이 아닌 태그 | **받기 전에 거절한다**. 아무것도 내려받지 않고 아무것도 만들지 않는다 |
| **[IC-CF3](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | 묶음 안 파일 빠짐 · 실행 파일 한 바이트 다름 · 다른 태그의 자산 · 경로 탈출(`..`) · 절대 경로 · 심볼릭 링크 · 하드 링크 · manifest에 없는 파일 · 같은 경로 두 번 · 대소문자 충돌 · 예상 밖 폴더 · SHA256SUMS에 자산 빠짐 · 자산 · 실행 파일의 출처 증명 실패 · JAR 커밋이 manifest와 다름 · 상류 h1이 고정 값과 다름 | **모두 막고**, 대상 폴더와 부분 파일 · 임시 폴더를 남기지 않는다 |
| **[IC-CF4](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | 대상이 이미 있음(같은 내용 / 바뀐 내용) | **덮어쓰지 않는다**. 같은 내용으로 확인되면 그대로 쓰고, 바뀌었으면 실패하며 그 폴더를 고치지 않는다 |
| **[IC-CF5](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | 준비한 뒤 실행 파일 한 바이트가 바뀜 · 파일이 더해짐 · 빠짐 · 다른 태그로 준비됨 · manifest가 SHA256SUMS와 어긋남 · 증명 묶음이 바뀜 | **쓰기 직전의 다시 확인(verify)이 막는다**. 보관한 증명 묶음으로 출처 증명도 다시 확인한다 |
| **[IC-CF6](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | http 주소 · 다른 호스트 · http로 가는 리디렉션 | **HTTPS와 정해진 호스트만** 받는다 |
| **[IC-CF7](../inventory/cmd/pqcaton-collectors/main_test.go) ✅** | 대상 linux-arm64로 받음 · 그 폴더를 linux-amd64로 다시 확인 · 지원하지 않는 대상(darwin-arm64) · Go 빌드 정보의 GOOS · GOARCH가 대상과 다른 프로그램 | 대상은 **늘 명시하고** `provenance/TARGET`에 적는다(`collectors/linux-arm64`). 다른 대상으로 다시 확인하면 **파일 목록보다 먼저** 막는다. 지원하지 않는 대상은 받기 전에 거절한다. 빌드 정보의 OS · 아키텍처가 다르면 실행하기 전에 막는다 |
| **[IC-CF8](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | 작업 폴더에 들이기: 정상 · 복사본이 해시 목록과 다름 · 들이는 rename 실패 · install의 파일 연산마다 끊김 · 새 rename 뒤 보관본을 지우기 전에 끊김 | **반쯤 바뀌지 않는다**. 복사본이 다르면 버리고 기존 것은 바이트까지 그대로, rename이 실패하면 기존 것을 되돌린다. 어느 연산에서 끊겨도 recover 뒤 collectors는 기존 것이나 새 것 가운데 하나와 정확히 같고, 확정(rename) 뒤에 끊겼으면 새 것이다. 새 rename 뒤 끊긴 경우는 새 것을 그대로 두고 보관본만 지운다 |
| **[IC-CF9](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | recover: 복사본만 있음 · 보관본만 있음 · 둘 다 있고 지금 것이 해시 목록과 다름 · 어느 쪽도 해시 목록과 같지 않음 | 복사본은 버리고, 보관본만 있으면 되돌리고, 지금 것이 다르면 **격리하고**(지우지 않는다) 보관본을 되돌린다. 어느 쪽도 확인할 수 없으면 **아무것도 지우거나 덮어쓰지 않고** 실패한다 |
| **[IC-CF10](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | install -from <작업 폴더 밖 source>: 지난 실행이 남긴 복사본 · 새 rename 뒤 끊긴 보관본이 함께 있음 / 해시 목록과 다른 source | **한 번에 끝난다**: 잠금 안에서 옛 중단 상태를 정리하고, source를 작업 폴더 안의 고유 복사본으로 복사해 다시 검증한 뒤 들인다. 작업 폴더 안의 복사본은 잠금을 쥔 실행만 만들므로 잠금을 얻었을 때 남은 것은 중단 흔적이라 버린다. source는 그대로 두고, 무엇을 버리고 · 두고 · 채택했는지 로그에 남는다. 해시 목록과 다른 source는 아무것도 바꾸지 않는다 |
| **[IC-CF11](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | 두 install이 함께 시작함(한쪽이 잠금을 쥔 채 머무는 동안 다른 쪽 시작) | **하나만 반영된다**. 작업 폴더 실행 잠금은 기다리지 않아, 다른 쪽은 아무것도 바꾸지 않고 실패한다. 끝난 collectors는 이긴 쪽의 복사본과 정확히 같다 |
| **[IC-CF12](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | 화면이 작업 폴더 실행 잠금을 쥐고 있음(`store.AcquireRun`) | install도 recover도 **「화면을 먼저 멈추라」고 거절하고** 작업 폴더는 바이트까지 그대로다. 화면이 내려간 뒤에는 들인다 |
| **[IC-CF13](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | source: 작업 폴더 안(복사본 자리 · 보관본 · collectors 자신 포함) · 심볼릭 링크 · 폴더가 아님 · 해시 목록이 없음 · 해시 목록이 심볼릭 링크 · 작업 폴더로 가는 경로가 심볼릭 링크 | **실제 경로로 따져 모두 막고**(잠금을 잡기 전에) 작업 폴더에 아무 흔적도 남기지 않는다. source는 작업 폴더 밖의 진짜 폴더이고 옆에 일반 파일인 해시 목록이 있어야 한다 |
| **[IC-CF14](../inventory/cmd/pqcaton-collectors/install_test.go) ✅** | install이 source를 작업 폴더 안으로 복사하는 도중의 recover · 1차 검사와 잠금 사이에 source가 다른 폴더로 바뀜 · 같은 inode의 파일과 해시 목록이 함께 제자리에서 고쳐짐 · 복사 도중 source 파일이 바뀜 | recover는 **잠금을 얻지 못해 거절되고** 복사 중인 복사본도 source도 건드리지 않으며, 그 install은 끝까지 들인다. 최종 기준은 **잠금 전에 읽은 내용 스냅샷**(파일 목록 · 종류 · 모드 · 크기 · SHA-256, 해시 목록의 바이트)이다. 바뀐 폴더와 제자리 변경은 잠금 안의 재검사가, 복사 중 변경은 복사본과 스냅샷의 대조가 막고, 어느 경우든 기존 collectors는 그대로이며 복사본은 남지 않는다 |

### R2. 여러 노드 대조 (`pkg/inventory/report`) ✅
| TC | Given → When | Then |
|---|---|---|
| **[IC-R8](../pkg/inventory/decl/decl_test.go) ✅** | 관측 IP → 스코프 노드 잇기(포트 붙은 주소 · 망 둘에 걸친 노드 · 스코프 밖 · `::ffff:`가 붙은 IPv4 · 이미 이어진 것) | 맞는 것만 잇고 나머지는 그대로 둔다. **잘못 이으면 CONFIRMED여야 할 엣지가 UNDECLARED로 올라온다**(그럴듯한 오답) |
| [IC-R9](../pkg/inventory/report/report_test.go) ✅ | NETWORK 계층이 커버 vs 강등 | 강등을 커버로 세지 않는다. 세면 **못 본 노드가 「봤다」가 되어** 토폴로지 점선이 실선이 된다 |
| [IC-R10](../pkg/inventory/report/report_test.go) ✅ | 한 노드를 collector 둘이 봄 | 중복은 지우되 **처음 순서를 지키고 입력을 덮지 않는다** |
| [IC-R11](../pkg/inventory/report/report_test.go) ✅ | 깨진 결과 파일 | 나머지는 읽되 **건너뛴 것을 이름으로 알려 준다**. 모르면 「관측 안 됨」과 「못 읽음」이 뒤섞인다 |
| [IC-R12](../pkg/inventory/report/report_test.go) ✅ | 관측 결과가 하나도 없음 | 선언만으로 대조가 돌고 **전부 미관측**이 된다. 그것이 「없다」가 아니라 「아직 못 봤다」다 |
| **[IC-R17](../pkg/inventory/report/report_test.go) ✅** | **JSON Lines 결과(`*.jsonl`, JVM 수집기)와 단일 객체(`*.json`)가 한 디렉터리에** | 셋 다 읽힌다. 건너뛴 것이 없다. `*.json`만 고르면 그 노드의 JCA 자산이 아무것도 실패하지 않은 채 「관측 안 됨」이 된다. 실제로 그랬고 종단 데모에서야 드러났다. 상류의 공식 디코더(`resultio.LoadDir`)를 쓴다 |
| **[IC-R18](../pkg/inventory/report/provenance_test.go) ✅** | **같은 결과 디렉터리를 상류 `ingest.IngestWith`(메모리 이력)와 이 리포의 대조가 각각 읽음** · 결과 파일 순서를 섞음 | 근거의 스냅샷 지문이 **상류가 저장한 스냅샷의 v1 지문과 같고**, 상류 이력이 그 지문으로 찾는다. 원천 노드는 봉투의 이름, 규칙 판은 상류 것. 순서를 섞어도 같다 | 되짚기의 전제다. 전에는 결과 하나마다 정규화하고 네트워크 결과를 비켜 두어 어떤 경우에도 같은 지문이 나올 수 없었다. 이제 원천 노드별로 모아 상류와 같은 함수로 정규화한다 |
| **[IC-R19](../pkg/inventory/report/provenance_test.go) ✅** | 원천 노드 둘이 `observed_as`로 선언 노드 하나에 걸리고 같은 자산을 봄. 파일 순서는 약한 증거가 앞 | 근거가 **둘 다** 실리고, 주 근거는 **가장 강한 증거**(`confirmed`)이며 `FindingID`가 `Sources[0]`과 같다 | 전에는 같은 자산의 첫 관측만 남아 둘째 원천의 근거가 사라졌고, 주 근거가 입력 순서에 달렸다 |
| **[IC-R16](../pkg/inventory/reconcile/reconcile_test.go) ✅** | CNG 관측(상류 v0.6.0) | **자산이 된다**. 런타임 `cng` · 컴포넌트 `cng-providers`. 갈래를 안 더하면 Windows 노드의 암호 자산이 인벤토리에서 통째로 사라진다. **모르는 런타임은 그대로 버린다**. 이름을 지어내면 선언과 영영 맞지 않는 자산이 생긴다 |
| **[IC-R15](../pkg/inventory/report/report_test.go) ✅** | 관측 이름이 겹치거나 이름과 부딪힘 | **이름이 이기고, 겹친 관측 이름은 먼저 적힌 쪽이 가진다**. 뒤에 적힌 것으로 뒤집히면 파일 순서만 바뀌어도 자산이 다른 노드에 붙는다 |
| **[IC-R14](../pkg/inventory/report/report_test.go) ✅** | 관측 노드 id가 선언 이름과 다름 | **선언 노드로 잇는다**. 호스트명(짧은 이름 포함)이 같으면 알아서, 아니면 적어 둔 「관측 이름」으로. 대소문자는 가리지 않는다. **어디에도 안 걸리면 관측이 부른 이름을 그대로 둔다**. 억지로 고르면 남의 노드 자산이 붙는다 |
| **[IC-R13](../pkg/inventory/report/report_test.go) ✅** | 못 본 계층을 화면·콘솔에 보여 줌 | 상류 enum 상수(`COLLECTION_LAYER_ARTIFACT`)를 그대로 보여 주지 않고 **관측이 어디서 오는지**를 적되 원래 이름을 괄호에 남긴다. **모르는 값은 바꾸지 않고 그대로 보여 준다**. 상류에 계층이 늘었을 때 뭉개면 못 본 것이 화면에서 사라진다 |

### PR. 04 실행의 판정 (`pkg/inventory/provrun`) ✅

04가 플레이북을 노드에 돌릴 때 쓰는 판정이다. 화면도 Ansible도 모른다: 생성된 플레이북에서 기대하는 작업을 읽고, 실행 기록에서
노드별 상태를 정하고, 미리 보기가 낸 적용 권한의 유효 여부를 가린다. 모듈의 메시지는 어디에도 싣지 않는다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-PR1](../pkg/inventory/provrun/provrun_test.go) ✅** | 생성기가 낸 설정 배치 플레이북. provider 모듈 · 무결성 확인 · L3 훅 · 수동 단계 주석이 든 플레이북 | **화면이 돌리는 플레이북은 설정 파일만 놓는 것이다.** 앞의 것은 노드마다 기대하는 작업 이름이 순서대로 읽히고 막는 것이 없다. 파일 내용 안의 `src:`는 모듈 인자로 읽지 않는다. 뒤의 것은 저마다의 까닭으로 막힌다 |
| **[IC-PR2](../pkg/inventory/provrun/provrun_test.go) ✅** | 생성기가 내지 않는 줄(다른 키 · 다른 모듈 · 작업 없는 play). 패턴 문자가 든 노드 이름 | **모르는 꼴은 돌리지 않는다** |
| **[IC-PR3](../pkg/inventory/provrun/provrun_test.go) ✅** | 모든 작업이 changed인 기록 · 모두 ok인 기록 · 하나를 건너뛴 기록 · 하나가 빠진 기록 · 종료 코드가 0이 아니거나 감독이 끝낸 실행 | **미리 보기의 판정은 셋이다.** 준비됨 · 적용할 변경 없음 · 미완료. changed가 0이라는 것만으로 뒤의 둘을 합치지 않는다 |
| **[IC-PR4](../pkg/inventory/provrun/provrun_test.go) ✅** | 앞서 미리 본 실행의 기록 · 줄이 빠진 기록 · 끝줄이 없는 기록 · 줄 중간에서 끊긴 기록 · 끝 뒤에 줄이 더 있는 기록 · 적용 실행의 기록 · 다른 노드나 작업 이름 · 기록 없음 | **이 실행의 온전한 기록만 승인한다** |
| **[IC-PR5](../pkg/inventory/provrun/provrun_test.go) ✅** | 첫째 완료 → 둘째 실패 → 셋째 미시작. 접속 불가 · 상한 초과 · 중지 · 화면 사라짐 · 기록 중단 · 원격 작업 없음 | **노드의 상태는 실행 기록에서만 온다.** 시작한 작업의 결과가 없으면 「결과를 알 수 없음」이고 이유는 감독이 끝낸 까닭을 따른다. 까닭 없이 작업 사이에서 끊긴 기록의 노드도 「결과를 알 수 없음」이다 |
| **[IC-PR6](../pkg/inventory/provrun/provrun_test.go) ✅** | 권한을 끝난 지 10분 직전 · 정각에 읽음. 묶음의 자리 하나를 바꿈. 여덟이 동시에 씀. 만료 · 달라진 권한을 씀 | **적용 권한은 미리 본 묶음에 묶이고, 10분 살고, 한 번만 쓴다** |
| **[IC-PR7](../pkg/inventory/provrun/provrun_test.go) ✅** | 첫 줄만 있는 기록 · 다른 실행의 준비 신호 · 끝나지 않은 줄. 시작만 있고 결과가 없는 작업 | **감독이 읽는 두 가지.** 준비 신호는 이 실행의 ID로 쓴 둘째 줄일 때만 준비됨이다. 결과를 기다리는 작업은 시작이 있고 결과가 없는 것이다 |
| **[IC-PR8](../pkg/inventory/provrun/provrun_test.go) ✅** | 기록을 쓰지 못해 끝난 실행: 시작만 있는 작업 · 작업 사이 · 쓰다 만 끝줄. 가운데에 읽을 수 없는 줄. 기록 없음(감독이 결과를 못 남김 · 원격 작업을 허용하지 않음) | **「실행하지 않음」은 근거가 있을 때만이다.** 기록이 읽을 수 있는 데까지가 전부이면 사건이 없는 노드는 실행하지 않은 것이다. 읽을 수 없는 줄이 있거나 기록이 없으면 「결과를 알 수 없음」이다. 허용하지 않은 실행은 기록이 없어도 「실행하지 않음」이다 |
| [IC-PR9](../pkg/inventory/provrun/reason_test.go) ✅ | ansible-core 2.16.3이 격리 노드에서 실제로 낸 실패 열여섯(sudo 비밀번호 요구 · 틀린 sudo 비밀번호 · 없는 become 사용자 · sshpass 없음 · 키 · 계정 · 비밀번호 인증 거부 · 모르는 호스트 키 · 바뀐 호스트 키 · 연결 거부 · 이름 풀이 실패 · 접속 시간 초과 · 작업 시간 초과 · 모듈 실패 · 파이썬 없음)을 callback에 넣음 | **실패한 까닭은 닫힌 목록의 코드 하나로만 남는다**(이슈 #12). sudo 비밀번호 요구(`become-password`)와 sshpass 없음(`sshpass-missing`)은 둘 다 Gathering Facts의 `failed`지만 다른 코드다. `other`를 뺀 여덟 코드가 모두 실측 결과에서 나오고, 결과 줄에는 정해진 칸만 있다. 고정된 실측 자료에 대한 분류 회귀를 검출할 뿐, 앞으로의 문장 변경은 잡지 못한다(판을 올릴 때 다시 실측한다) |
| [IC-PR10](../pkg/inventory/provrun/reason_test.go) ✅ | 비밀값을 메시지 · 모듈 출력 · 명령에 넣은 실패, 노드 출력에 정해진 문장이 든 실패, 모듈 결과의 `msg`가 권한 상승 · sshpass · 시간 초과 문장과 같은 실패, 맞는 문장이 없는 실패와 접속 실패 | **분류에 쓴 문장과 결과의 값은 기록 어디에도 없다.** 맞는 문장이 없으면 `other`, 모듈이 노드에서 돈 칸이 있으면 `msg`를 보지 않고 `module`이다. 노드 출력의 문장으로 분류하지 않는다 |
| [IC-PR11](../pkg/inventory/provrun/reason_test.go) ✅ | 까닭이 붙은 기록, 까닭 칸이 없는 옛 기록, 목록에 없는 까닭 | **기록을 읽는 쪽은 작업 · 노드의 까닭을 코드 그대로 받는다.** 옛 기록은 빈 값, 모르는 값은 `other`, 성공한 작업에는 까닭이 없고, 노드의 까닭은 처음 실패한 작업의 것이다. 노드 상태와 실행 판정은 까닭과 무관하게 같다 |
| [IC-PR12](../pkg/inventory/provrun/l3_test.go) ✅ | 상류 생성기 v0.29.0이 낸 L3 · provider 플레이북 | **작업의 종류와 L3 명령의 원문을 돌려준다**(이슈 #16). 여러 줄 명령이 들여쓰기 · 빈 줄 · 주석까지 그대로이고 JSON으로 나가지 않는다. L3와 provider는 부르는 쪽이 밝힌 것만 열리고, 수동 단계는 밝혀도 열리지 않는다 |
| [IC-PR13](../pkg/inventory/provrun/l3_test.go) ✅ | 명령 스물넷과 ansible-core 2.16.3의 파서가 그것을 읽은 값, 템플릿 · 다른 줄바꿈 글자가 든 명령, `creates=` · `\N{이름}`이 든 적용의 실측 기록 | **Ansible이 고쳐 읽는 명령은 지원하지 않는다.** 옵션으로 떼어 가는 조각, 푸는 이스케이프, 지우는 `\`와 공백이 그렇다. 적힌 명령이 돌지 않아도 기록은 모두 성공이므로 적용을 완료로 판정하지도 않는다. 셸에서 뜻이 같은 줄 잇기와 보통의 명령은 막지 않는다 |
| [IC-PR14](../pkg/inventory/provrun/l3_test.go) ✅ | ansible-core 2.16.3의 L3 미리 보기 기록(파일이 바뀜 · 모두 같음)과, `skip`을 지우거나 바꾸거나 · 파일 배치를 건너뛰거나 · 줄을 빼거나 · 끝줄을 자르거나 · 실패나 종료 코드를 넣은 것 | **`check_mode`로 건너뛴 L3 명령만 허용하고 확인하지 못했다고 적는다.** 결과는 `ready-commands`이고 파일이 모두 같아도 `no-change`가 아니다. 고친 기록과 밝히지 않은 판정은 `incomplete`다. L3도 provider도 없는 플레이북의 판정은 전과 같다 |
| [IC-PR15](../pkg/inventory/provrun/l3_test.go) ✅ | provider 둘의 미리 보기 · 재확인 기록. 해시를 검증했다고 둘 다 · 하나만 · 아무것도 알리지 않음. 확인의 `skip`을 바꾸거나 배치를 건너뛰거나 실패시킴. L3와 함께 있는 기록 | **provider 확인의 건너뛰기는 그 provider의 해시를 배치 전에 검증했을 때만 허용한다.** 결과는 파일이 바뀌는지로 정하고, `ready`와 `no-change` 모두 확인하지 못한 것의 목록에 노드와 작업이 있다. L3와 함께면 두 조건을 모두 만족해야 한다 |
| [IC-PR16](../pkg/inventory/provrun/l3_test.go) ✅ | L3 · provider의 적용 기록, 명령을 건너뛴 기록, 해시 변수 없이 한 적용, `pre` 뒤에 배치가 실패한 적용 | **적용에서는 어떤 건너뛰기도 허용하지 않는다.** 부르는 쪽이 다룬다고 밝히지 않은 작업이 있으면 모두 성공한 기록도 `applied`가 아니다. 명령과 노드의 해시 확인까지 성공이 기록돼야 `applied`다. 중간에 멈춘 노드는 끝난 명령과 시작되지 않은 명령을 가릴 수 있다. 실행 기록에 명령의 원문이 없다 |
| [IC-PR17](../pkg/inventory/provrun/l3_test.go) ✅ | L1 · L2 · L3 · provider 배치의 되돌리기 플레이북과 그 미리 보기 · 실행 기록 | **되돌리기도 적용과 같은 규칙으로 판정한다.** 작업이 없는 play는 되돌리기에서만 받는다. 적용 플레이북을 되돌리기로 읽지 않는다 |
| [IC-PR18](../pkg/inventory/provrun/l3_test.go) ✅ | 이름이 `a-b` · `a_b`인 provider, 같은 이름의 `.so` · `.jar`, 같은 provider를 놓는 노드 둘, 템플릿이 든 이름 | **서로 다른 provider가 같은 변수를 쓰면 지원하지 않는다.** 같은 provider를 여러 노드에 놓는 것은 막지 않는다 |
| [IC-PR19](../pkg/inventory/provrun/jca_test.go) ✅ | JDK 21의 실제 JVM에 L3로 BouncyCastle을 등록한 플레이북과 그 미리 보기 · 적용 기록, 되돌리기, v0.44.2가 내던 플레이북 | **L3 명령과 JCA provider가 함께 있는 노드는 계획과 대조한 확인이 있어야 돌린다.** L3와 provider를 지원한다고 밝힌 것만으로는 열리지 않는다. 적용이 끝나도 등록은 확인하지 않았다고 노드를 알린다. 되돌리기에는 걸지 않는다 |
| [IC-PR20](../pkg/inventory/provrun/jca_test.go) ✅ | 계획이나 플레이북의 조각 · 경로 · 모듈 · 모듈의 원본 파일 이름과 변수 · 해시 확인(읽는 파일 · 결과를 담는 변수 · 견주는 식) · 더 적은 인자 · 노드가 하나씩 다른 스물여섯 가지 · 영숫자가 아닌 글자가 든 provider 이름 · 조각이 둘인 노드 | **플레이북이 놓는 조각과 모듈이 계획과 정확히 같아야 한다.** 끝 줄바꿈만 다른 것은 같고, 줄 안의 공백은 다르다. 더 있어도 덜 있어도 거절한다. 모듈은 원본 파일 이름 · 목적지 · 원본 변수 · SHA-256 변수가 모두 같고, 놓은 바로 뒤에 해시를 확인해야 같다 |
| [IC-PR21](../pkg/inventory/provrun/jca_test.go) ✅ | 확인한 뒤 명령 · 훅 · 기본 수준이 바뀜 · 계획이 없음 · 확인은 그대로인데 돌리는 플레이북의 조각 · 명령 · 모듈 · 주석이 바뀜(저장했다 읽은 것도) · JAR의 내용이 바뀜 | **확인은 계획 · 수준 · 플레이북의 내용에 묶인다.** 하나라도 바뀌면 다시 막힌다. 돌리거나 판정하는 플레이북은 확인받은 것과 원문까지 같아야 한다. JAR은 묶음에 넣는 모듈의 해시로 드러난다 |
| [IC-PR22](../pkg/inventory/provrun/jca_test.go) ✅ | L3 명령과 provider가 함께 있는 플레이북 둘(JCA · OpenSSL)을 v0.44.2가 읽어 쓴 JSON과 그 실제 미리 보기 · 적용 기록 · 같은 플레이북을 다시 읽은 것 | **앞 판이 저장한 기록은 플레이북을 다시 읽기 전까지 완료로 판정하지 않는다.** 그 판은 모듈이 JCA의 것인지 적지 않았으므로 원문이 필요한 노드로 알리고, 저장한 플레이북으로도 열리지 않는다. 다시 읽으면 OpenSSL은 전처럼 완료이고 JCA는 확인까지 있어야 한다 |
| [IC-PR23](../pkg/inventory/provrun/generator_test.go) ✅ | 상류 생성기 v0.29.0과 v0.30.0이 같은 계획 열여섯에서 낸 적용 · 되돌리기 플레이북: BouncyCastle · BC-FJA, 잘못된 조각 셋, 기본 조각, 한 노드의 조각 둘, 수준이 다르거나 없는 조치, JCA 설정 변경, OpenSSL 조각 넷 | **두 판의 플레이북을 같게 판정한다.** 바른 L3 주입은 확인하면 열리고, 잘못된 조각과 기본 조각은 그 까닭으로 막힌다. L3 주입이 없으면 확인받을 것이 없다. 되돌리기는 모두 읽힌다. 생성기의 종료 상태와 경고는 재지 않는다 |

> **구현 위치**: 이 리포에는 엣지 대조 `pkg/inventory/reconcile/edge.go`와 토폴로지 DOT `pkg/inventory/reconcile/topology.go`가 있습니다. 등급 분류 pqcota-common의 `pkg/kernel/posture/`, 저장 pqcota-inventory의 `pkg/inventory/history`(Snapshot.Edges, Postgres `edges` JSONB), 관측 엣지 스키마 pqcota-common 계약의 `ObservedEdge`(CollectionResult.observed_edges)는 pqcota에 있습니다. 이 계약을 채우는 **network-collector(디스커버리 설계 §2.3, AF_PACKET)가 라이브 관측을 공급합니다**(대조 엔진은 합성 데이터로도 검증됩니다).

---

### RC. 공개 문서의 판 (`tools/releasecheck`) ✅

README · 판별 표 · 데모 안내 · `go.mod`가 같은 판을 가리키는지 잰다. 화면이 있을 때는 화면 시험이 함께 쟀고(v0.33.0 태그의
IC-U112 · U144), 화면이 화면 리포로 간 뒤 공개 코어의 몫을 여기로 옮겼다. 발행 관문(`make release-check`)도 이 둘을 부른다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-RC1](../tools/releasecheck/versions_test.go) ✅** | 두 판 README의 `git clone --branch`와 릴리스 노트 맨 위 절의 판 | **같다.** 새 판을 내며 README를 두면 옛 판을 받게 된다 |
| **[IC-RC2](../tools/releasecheck/versions_test.go) ✅** | 판별 표의 `main(미발행)` 줄과 첫 판 줄, `go.mod`의 pqcota 계열 모듈, README · 데모 안내 · 맨 위 릴리스 노트 절이 적은 pqcota 판 | **판별 표는 개발 트리와 마지막 발행판을 따로 적는다.** 첫 판 줄은 마지막 발행판이다: 그 pqcaton 판은 맨 위 릴리스 노트 절의 판이고, README · 데모 안내 · 그 노트 절은 그 줄의 pqcota 판을 적는다. `go.mod`의 pqcota 계열 모듈은 한 판이고, 그 판은 미발행 줄이 있으면 그 줄의 판, 없으면 첫 판 줄의 판이다. 모듈 하나만 다른 판이면 상류가 검증하지 않은 조합이 된다 |
| **[IC-RC3](../tools/releasecheck/license_test.go) ✅** | 발행할 판과 두 사용권 파일(`LICENSE` · `LICENSES/BUSL-1.1.txt`). 옛 판 번호가 남음 · 「or later」가 다시 붙음 · 두 파일이 다름 · 줄이 없음 | **Licensed Work가 발행할 판의 문구(v0.34.0이면 「pqcaton Version 0.34.0.」)와 꼭 같고 두 파일이 바이트까지 같아야 통과한다.** 아니면 실패하고 파일 · 기대값 · 실제값을 적는다. v0.34.0부터 판을 특정하므로 발행마다 바뀌는 값이다 |
| **[IC-RC4](../tools/releasecheck/compat_test.go) ✅** | 발행할 판의 판별 표(두 판)에 `main (unreleased)`나 `main(미발행)` 줄이 남은 경우, 그 줄을 판 줄로 바꾼 경우, 그 낱말을 설명하는 문장 | **rc compat(release-check 전용)은 판별 표에 미발행 줄이 남은 발행을 막고 파일을 적는다.** 판 줄로 바꾸면 통과하고, 그 낱말을 적은 문장은 줄이 아니므로 막지 않는다 |

### MG. 머지 기록 (`pkg/inventory/merge`) ✅: 저장과 흡수

최신 머지가 pqcaton 쪽에 남기는 기록(이슈 #5): 결과 · 처리 · 검출 · 흡수 · 흡수한 원천 결과 · 실행 출처 · 제거 기록이고, 모두 추가만
한다. 이 단계는 표, 메모리 · Postgres 저장소, 상류 관측 하나의 흡수까지다. 머지 계산, 제거의 효력, 확정 판정과의 연계는 다음 단계다.

| TC | Given → When | Then |
|---|---|---|
| **[IC-MG1](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 관측 하나를 두 번 흡수 | **같은 관측을 다시 흡수해도 행은 한 벌이다.** 두 번째는 아무것도 쓰지 않고 「이미 흡수됨」으로 끝나며, 행은 그대로다 |
| **[IC-MG2](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 한 조직의 Postgres 연결 풀 둘: 관측 하나를 동시에 흡수 | **한쪽만 쓴다.** 다른 쪽은 「이미 흡수됨」으로 끝나고 행은 한 벌이다 |
| **[IC-MG3](../pkg/inventory/merge/absorb_test.go) ✅** | 같은 저장소들: 관측 P(S1)와 관측 Q(S1 · S2)를 동시에 흡수, 둘 다 재현 | **공유 행은 한 벌이고 흡수 기록은 둘 다 남는다.** S1의 결과 · 처리 행은 하나씩이고, 흡수한 원천 결과는 P: S1, Q: S1 · S2다 |
| **[IC-MG4](../pkg/inventory/merge/absorb_test.go) ✅** | 같은 저장소들: 쓰기 네 단계 뒤마다 실패를 끼운 뒤 같은 흡수를 다시 | **실패한 흡수는 제 행을 하나도 남기지 않는다.** 어느 단계에서 실패해도 남는 행이 없고, 다시 흡수하면 끝까지 쓴다 |
| **[IC-MG5](../pkg/inventory/merge/absorb_test.go) ✅** | Postgres 연결 풀 둘: P와 Q를 동시에 흡수하는데 P가 결과 행을 쓴 뒤 실패 | **실패한 흡수의 행은 남지 않는다.** P의 흡수 기록과 원천 결과 행이 없고, P의 커밋되지 않은 공유 행을 기다리던 Q가 그 행을 스스로 쓴다 |
| **[IC-MG6](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 같은 정책으로 · 정책 파일 없이 · 규칙 순서가 다른 정책으로 흡수, 정책 없이 적재한 관측, 다른 규칙 판의 관측, 출처 없는 옛 관측 | **규칙 판이 같을 때만 처리 · 검출 행을 쓴다.** 어느 정책으로 적재했든, 그 정책 파일이 있든 없든 정책 없이 처리한 행을 쓴다(이슈 #15). 규칙 판이 다르면 흡수 기록에 이유를 남기고 공유 행은 쓰지 않는다. 옛 관측은 스냅샷을 원천 결과 하나처럼 남긴다: 스냅샷 지문을 식별로, 전용 처리 조건으로 쓰고 검출은 스냅샷에서 다시 계산한다. 관측의 원천 결과 · 처리 조건으로는 쓰지 않는다 |
| **[IC-MG7](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소: 검출 0건으로 처리한 결과, 재현하지 못하고 흡수한 결과, 흡수한 적 없는 결과 | **세 상태가 갈린다.** 「처리, 0건」, 「복원 불가」(이유와 함께), 「그 조건으로 흡수한 관측 없음」이다. 마지막은 「처리한 적 없음」이 아니다. 상류에는 이미 있는데 아직 흡수하지 않았을 수 있다 |
| **[IC-MG8](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 같은 원천 결과를 담은 P는 정책 파일 없이, Q는 정책을 주고 흡수. P 다음 Q · Q 다음 P · 동시 | **공유 행은 흡수 순서와 무관하다.** 세 실행의 최종 결과 · 처리 · 검출 행이 같고, 두 관측 모두 처리된다 |
| **[IC-MG9](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: v0.43.0이 맞는 정책 없이 흡수한 꼴의 관측을 다시 흡수. 그 뒤 재처리하고 다시 흡수 | **흡수를 다시 불러도 처리하지 않고, 재처리하라고 알린다.** 행은 그대로이고 안내는 `reprocess`를 가리킨다. 재처리한 뒤에는 처리한 관측으로 알리고 안내가 없다 |
| **[IC-MG10](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 나노초 시각과 봉투에 다른 노드 이름이 있는 openssl 결과, 강한 키와 약한 키의 jvm 결과, 배포본을 알 수 없는 jvm 실패 | **결과 기록은 기준 단위와 시각을 그대로 담는다.** jvm 단위는 배포본 키까지이고 약한 키를 표시한다. 실패는 어느 배포본에도 붙지 않는다. 시각은 Postgres를 거쳐도 나노초까지 남는다. 봉투의 다른 노드 이름(fqdn · 짧은 호스트명 · machine-id · 수집기가 붙인 id)은 대상 노드 id와 같은 것과 빈 값을 빼고 그 순서로 남는다 |
| **[IC-MG11](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소: libssl을 빼는 정책으로 적재한 Q를 흡수 | **검출 행은 관측 쪽 키를 쓰고, 모든 자산을 정책 판정에 쓸 값과 함께 남긴다.** 자산 둘(관리 여부는 비어 있음)과, 상류 `EdgeIdentity`를 키로 횟수 · 시각 · 그룹을 담은 통신 하나다. 그 정책으로 판정하면 libssl만 빠진다 |
| **[IC-MG12](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 제거, 그 취소, 두 번째 취소, 취소의 취소와 없는 제거의 취소, 범위 없는 제거 | **취소는 유효한 제거 하나에만, 한 번만 걸린다.** 취소는 대상 제거의 항목을 그대로 담고, 나머지는 거절한다 |
| **[IC-MG13](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 실행 출처 둘을 두 번 연결, 연결한 사람이 없는 것 하나 | **실행 출처는 (실행, 원천 결과)마다 한 번 쓴다.** 다시 연결하면 새로 쓴 것이 없고, 연결한 사람이 없는 행은 거절한다 |
| **[IC-MG14](../pkg/inventory/merge/pg_test.go) ✅** | Postgres: 쓰기 롤(INSERT · SELECT)과 조회 롤(SELECT), 다른 조직의 행 | **권한과 조직 축이 데이터베이스에서 지켜진다.** 쓰기 롤은 DDL 없이 열어 흡수하고 UPDATE · DELETE는 거절된다. 조건 없는 질의에도 제 조직의 행만 보이고, 다른 조직의 행을 쓰려 하면 거절된다. 조회 롤은 읽기만 된다 |
| **[IC-MG15](../pkg/inventory/merge/pg_test.go) ✅** | Postgres: 검색 경로의 스키마에 열이 빠진 옛 머지 표, DDL 권한 없는 롤로 열기 | **갖춰지지 않은 스키마로는 열지 않는다.** 갖춰지지 않은 표를 알리고 소유자로 돌릴 SQL을 준다 |
| **[IC-MG16](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 다른 조직의 상류 원장을 머지 저장소에 연결 | **다른 조직의 상류 원장은 흡수하지 않고 아무것도 쓰지 않는다.** 관측 하나 흡수와 노드 단위 흡수 모두 읽거나 쓰기 전에 거절한다 |
| **[IC-MG17](../pkg/inventory/merge/absorb_test.go) ✅** | 메모리 저장소와 Postgres: 같은 라이브러리가 두 경로에 있는 결과 하나, 한 자산의 근거 둘 가운데 정책이 하나만 빼는 경우 | **한 자산의 근거는 모두 남는다.** 두 경로는 행 둘로 남고, 정책으로 판정하면 관리 근거와 제외 근거가 함께 있다. 근거는 상류 finding id로 가르고, 제외 근거도 설치 경로를 가진다 |
| **[IC-MG18](../pkg/inventory/merge/absorb_test.go) ✅** | 읽을 때마다 내용이 바뀌는 정책 파일 | **정책의 해시와 규칙은 같은 바이트에서 나온다.** 파일은 한 번만 읽고, 해시와 처리 조건 식별은 처음 읽은 내용의 것이다 |
| **[IC-MG19](../pkg/inventory/merge/compute_test.go) ✅** | 사흘에 걸친 단위 하나의 결과 기록(가장 옛 결과를 마지막에 적재), 같은 기록을 거꾸로 놓은 것 | **최근 결과는 단위마다 collected_at으로 고르고, 거기에 없는 항목도 빠지지 않는다.** 가장 최근 결과에 없는 libssl은 「확인 못 함」(최근 결과에 없음)으로 남고 마지막 검출 시각을 가진다. 늦게 적재한 옛 결과는 최근 결과를 밀어내지 않는다. 기록 순서가 달라도 머지는 같다 |
| **[IC-MG20](../pkg/inventory/merge/compute_test.go) ✅** | 단위 하나에 같은 시각 다른 해시의 결과 둘, 1나노초 차이의 결과 둘 | **같은 시각 다른 해시는 충돌이고 나노초 차이는 충돌이 아니다.** 충돌한 단위의 항목은 「확인 못 함」(같은 시각 결과 충돌)이고 두 결과가 모두 근거로 남는다. 어느 쪽으로도 미검출을 정하지 않는다 |
| **[IC-MG21](../pkg/inventory/merge/compute_test.go) ✅** | collected_at 없는 결과, 현재 처리 조건을 재현하지 못한 채 흡수한 최근 결과, 다른 처리 조건 | **시각 없는 결과나 현재 조건으로 처리하지 못한 최근 결과는 미검출을 만들지 않는다.** 시각 없는 결과에만 있는 항목은 「확인 불가」다. 처리하지 못한 최근 결과는 「확인 못 함」(최근 결과 미처리)을 만들고 상태와 이유와 함께 목록에 나온다. 다른 처리 조건의 검출은 쓰지 않는다 |
| **[IC-MG22](../pkg/inventory/merge/compute_test.go) ✅** | 강한 · 약한 배포본 키의 JVM 결과, 배포본 불명 실패, 하나는 이어 받은 실행 출처 | **JVM은 배포본마다 단위이고 배포본 불명 실패는 노드 경고다.** 약한 키는 단위에 표시된다. 실패는 단위를 만들지 않고 어느 배포본에도 붙지 않는다. 이어 받은 근거는 실제로 관측한 실행으로 보인다 |
| **[IC-MG23](../pkg/inventory/merge/compute_test.go) ✅** | 결과 둘에 걸친 통신 하나, finding 둘을 가진 자산 하나(그 가운데 하나는 결과 둘에) | **근거는 머지 규칙대로 합친다.** 통신은 횟수를 더하고 처음 · 마지막 시각을 넓히며 협상 그룹은 빈 값이어도 가장 늦은 근거의 것이다. 자산은 finding id마다 가장 늦은 결과가 현재 값이고, finding id가 다르면 각각 남는다 |
| **[IC-MG24](../pkg/inventory/merge/compute_test.go) ✅** | 메모리 저장소와 Postgres: 통신 하나를 제거한 뒤 늦게 적재한 결과(더 이른 시각 · 경계와 같은 시각 · 경계 뒤), 취소, 다시 제거 | **제거는 제거 당시 근거 범위에만 걸린다(예시 3 · 8).** 늦게 적재한 옛 결과로는 다시 나타나지 않는다. 경계와 같은 시각의 결과는 확인 필요로, 경계 뒤의 결과는 다시 나타남으로 보인다. 취소하면 근거가 모두 보이고, 다시 빼면 새 제거다 |
| **[IC-MG25](../pkg/inventory/merge/compute_test.go) ✅** | 다른 처리 조건에서 만든 제거, 시각 없는 결과, 범위에 시각이 없는 제거 | **견줄 시각이 없으면 숨기지 않고, 근거의 동일성은 처리 조건과 무관하다.** 견줄 수 없는 근거는 「시각 비교 불가」로 보인다. 다른 처리 조건에서 만든 제거도 같은 (원천 결과, finding)을 숨긴다. 원천 결과만 적은 참조는 그 결과의 근거 전부를 덮는다 |
| **[IC-MG26](../pkg/inventory/merge/compute_test.go) ✅** | 메모리 저장소와 Postgres: 상류에 적재 · 흡수한 openssl 결과 둘, 더 최근 것에 libssl 없음 | **검출 없는 최근 결과가 항목을 「확인 못 함」으로 지킨다(예시 5).** 더 최근 결과가 그 단위의 최근 결과이고 libssl은 마지막 검출 시각과 함께 「확인 못 함」이다. 머지는 흡수한 기록만 읽으므로 상류의 보존 정리로 달라지지 않는다 |
| **[IC-MG27](../pkg/inventory/merge/view_test.go) ✅** | 상류 원장과 머지 저장소를 둘 다 메모리로, 둘 다 Postgres로: 출처가 한 번 · 늘 비어 오는 읽기, 목록 조회 실패, 두 읽기 사이의 실제 정리 | **읽는 동안 이력이 바뀐 읽기는 버리고 다시 읽는다(예시 4).** 한 번 어긋난 읽기는 다시 읽어 같은 버전을 낸다. 사이에 실제로 정리되어도 버전은 그대로이고(버전은 흡수 기록 전부로 센다) 흡수한 항목은 남는다. 세 번 다 어긋나도 머지는 기록 저장소만으로 만들고, 미반영 확인은 「조회하는 동안 이력이 바뀜, 다시 시도」를 까닭으로 「확인하지 못함」이다. 조회 실패는 다시 시도하지 않고 「조회 실패」를 까닭으로 둔다 |
| **[IC-MG28](../pkg/inventory/merge/view_test.go) ✅** | 상류 원장과 머지 저장소를 둘 다 Postgres로(상류 메모리 원장은 출처 없이 적재한 관측을 목록에 넣지 않는다): 상류의 옛 적재 경로로 출처 없이 적재하고 흡수한 뒤, 더 최근 결과를 적재하고 상류가 정리한 관측 | **옛 관측은 흡수하면 그 항목이 「확인 불가」로 머지에 남고, 상류가 정리해도 사라지지 않는다(예시 6).** 출처가 비어 오는 것이 정상이므로 첫 읽기로 끝난다. 흡수하기 전에는 「흡수하지 않은 관측」일 뿐 항목이 없다. 흡수하면 근거는 스냅샷 지문으로 식별된다. 정리한 뒤에도 항목과 근거는 그대로이고, 기록 저장소에 보존한 스냅샷이 있어 「원문 조회 불가」가 붙지 않으며, 제거 범위에 든다 |
| **[IC-MG29](../pkg/inventory/merge/view_test.go) ✅** | 상류 원장과 머지 저장소를 둘 다 메모리로, 둘 다 Postgres로: 흡수한 뒤 상류가 정리한 결과 둘, 같은 것을 흡수하기 전에 정리한 경우 | **상류가 정리해도 흡수한 기록으로 머지가 남고, 흡수 전에 정리된 관측은 알린다(예시 1 · 5).** 흡수 뒤 정리하면 libssl은 「확인 못 함」으로 남고, S1은 기록 저장소에 원문을 보존해 「원문 조회 불가」가 아니며, 최근 결과는 여전히 S2다. 먼저 정리하면 libssl은 없고, 정리 뒤에 흡수했어도 노드에 「흡수하기 전에 정리된 관측이 있을 수 있음」이 붙는다 |
| **[IC-MG30](../pkg/inventory/merge/view_test.go) ✅** | 상류 원장과 머지 저장소를 둘 다 메모리로, 둘 다 Postgres로: 대상 노드 · 처리 조건 · 조직 · 새 결과 흡수 · 정리 · 제거 · 그 취소로 바뀌는 머지 | **머지 버전은 정리를 뺀 입력 여섯 각각에 따라 바뀌고, 같은 입력이면 같다.** 같은 상태를 두 번 읽으면 같은 버전이다. 적재만 하고 흡수하지 않은 관측은 머지에 쓰이지 않으므로 버전을 바꾸지 않는다. 정리도 버전을 바꾸지 않는다. 버전은 흡수 기록 전부로 센다(이슈 #9) |
| **[IC-MG31](../pkg/inventory/merge/view_test.go) ✅** | 두 쌍 모두: 앞 규칙 판으로 적재한 결과를 흡수하고, 같은 결과를 지금 규칙 판으로 다시 적재(흡수 안 함). 지금 조건, 적재한 적 없는 규칙 판의 조건, 정책만 바꾼 조건으로 머지 | **「현재 조건으로 적재된 관측 없음」은 상류를 정상 조회한 뒤에만 표시한다.** 조건은 규칙 판이다(이슈 #15). 지금 판으로는 「흡수하지 않은 관측 있음」, 적재한 적 없는 판으로는 「적재된 관측 없음」이고, 정책만 바꾸면 그대로다. Compute만으로는 상류 상태를 표시하지 않는다 |
| **[IC-MG32](../pkg/inventory/report/merged_test.go) ✅** | web-01에 openssl 자산 셋을 선언, libcrypto · libssl · 미선언 libfoo가 든 지난 결과와 libcrypto만 든 최근 결과 | **머지 기반 대조는 「최근 결과에서 검출」인 항목만 관측으로 넣는다(설계안 5.11 결정 1 · 2).** libcrypto는 CONFIRMED다. 지난 결과에만 있던 선언 자산 libssl은 UNOBSERVED에 「최근 결과에 없음」 이유가 달리고 필수 판정에 남는다. 한 번도 보지 못한 libgnutls는 이유 없는 UNOBSERVED다. 두 UNOBSERVED의 합이 전체와 같다. 미선언 libfoo는 대조에 들지 않고 「과거 검출 · 미선언」 목록에 마지막 검출 시각 · 지금 상태와 함께 오른다 |
| **[IC-MG33](../pkg/inventory/report/merged_test.go) ✅** | 자기 id(`node:<해시>`)로 보내고 봉투에 fqdn이 있는 수집기, 한 호스트에 그런 id가 둘이고 한쪽만 아직 검출하는 경우, 다른 조직의 선언 | **머지 기반 대조도 노드를 스냅샷 보고서와 같은 규칙으로 잇는다.** 흡수할 때 남긴 이름으로 그 노드를 찾아 `observed_as` 없이 web-01에 잇는다. 이름 둘 가운데 한쪽이 아직 검출하면 관측된 것이고 지난 목록에 오르지 않는다. 다른 조직의 머지는 대조하지 않는다 |
| **[IC-MG34](../pkg/inventory/report/merged_test.go) ✅** | web-01에서 db-01로 가는 선언 통신 둘(443, 5432), 둘과 미선언 상대가 든 지난 network 결과와 443만 든 최근 결과 | **통신도 최근 결과에서 관측한 것만 관측이다.** 443은 CONFIRMED, 5432는 UNOBSERVED에 「최근 결과에 없음」이 달린다. 지난 결과의 미선언 통신은 대조의 키와 함께 지난 목록에 오른다. 최근 결과가 네트워크 계층을 덮었으므로 web-01은 미관측 노드가 아니다 |
| **[IC-MG35](../pkg/inventory/report/merged_test.go) ✅** | 앱 키에 「\|」가 든 상류 통신 키, 칸이 모자란 키, 모르는 열거형 이름 | **상류 EdgeIdentity는 같은 관측 기록으로 되살아난다.** 앱 키에 「\|」가 있어도 되살린 기록의 키가 원래 키와 같다. 칸이 모자라거나 열거형 이름을 모르면 거절한다 |
| **[IC-MG36](../pkg/inventory/report/merged_test.go) ✅** | jvm 실패만 있는 노드의 선언 jca 자산, 다른 jvm 결과가 그 계층을 덮은 노드의 선언 jca 자산 | **노드의 빠진 계층은 기준 단위마다 최근 결과와 jvm 실패에서 센다.** 실패만 있으면 선언 자산은 재수집 후보다. 같은 노드의 다른 jvm 결과가 그 계층을 덮었으면 빠진 계층이 아니다(상류 정규화와 같이 덮은 계층을 뺀다) |
| **[IC-MG37](../pkg/inventory/report/merged_test.go) ✅** | 선언한 libssl, 관리 근거 libssl(/usr/lib)과 정책 제외 근거 libssl.so.3(/opt/app)이 든 지난 결과와 제외 근거만 든 최근 결과 | **대조에 넣는 근거는 기준 단위의 최근 결과에서 검출된 것뿐이다.** 선언한 libssl은 CONFIRMED이되 관리 축은 정책 제외(EXCLUDED_BY_POLICY)이고 정책 충돌로 안내된다. 지난 관리 근거는 머지에 이력으로 남는다 |
| **[IC-MG38](../pkg/inventory/report/merged_test.go) ✅** | 여는 쪽 수집기가 node:ab12(fqdn web-01), 받는 쪽 수집기가 node:cd34(fqdn db-01)로 보냄, 5432의 지난 여는 쪽 기록 | **통신의 관측 노드도 자산과 같은 규칙으로 선언 노드에 잇는다.** 두 기록은 선언한 통신 web-01 → db-01:443 한 건으로 합쳐져 양쪽에서 관측된 CONFIRMED다. 지난 별칭 통신 5432도 같은 규칙으로 이어져 선언한 통신에 「최근 결과에 없음」이 달리고, 다른 통신은 생기지 않는다 |
| **[IC-MG39](../pkg/inventory/report/merged_test.go) ✅** | 같은 libssl을 두 수집기(두 기준 단위)가 봄: 정상 단위의 최근 결과에는 정책 제외 근거만, 다른 단위는 같은 시각의 서로 다른 결과 둘이 충돌하며 둘 다 관리 근거를 담음 | **같은 시각 결과가 충돌한 기준 단위의 근거는 대조에 넣지 않는다.** 항목은 정상 단위에서 검출되어 대조에 들지만 관리 축은 정책 제외(EXCLUDED_BY_POLICY)다. 충돌 단위의 관리 근거는 머지에 이력으로 남고 충돌은 단위에 표시된다 |
| **[IC-MG40](../pkg/inventory/merge/pg_test.go) ✅** | Postgres에서 관측 하나는 흡수, 하나는 흡수하지 않음. 조회 롤과 슈퍼유저로 연 조회 전용 핸들로 머지 보고서를 만든 뒤 각 핸들로 흡수를 시도. 따로, 머지 표 일부만 있는 스키마 | **보고서는 머지 저장소를 조회 전용으로 연다.** 보고서를 만들어도 행이 늘지 않고 표도 생기지 않으며, 흡수하지 않은 관측은 흡수하지 않고 목록으로 보인다. 조회 전용 핸들로 흡수하면 거절된다: 조회 롤은 권한으로, 슈퍼유저는 읽기 전용 트랜잭션으로 막힌다. 표가 갖춰지지 않은 곳에서는 DDL 권한이 있어도 아무것도 만들지 않고 ErrSchemaNotReady로 멈춘다 |
| **[IC-MG41](../pkg/inventory/report/merged_test.go) ✅** | 머지 저장소가 빔. 상류 이력에 `node:ab12`로 보내고 봉투에 호스트명 WEB-01.corp.example만 실은 결과와, `node:zz99`(mail-01.corp.example) 결과가 있음 | **머지 저장소가 비어 있어도 흡수 대상을 찾는다.** 흡수한 기록이 없으면 MergeTargets는 `node:ab12`를 잇지 못한다. Targets는 상류 이력의 결과 봉투를 읽어 그 노드를 web-01에 잇는다. `node:zz99`는 대상이 아니다. 그 대상으로 흡수하면 libcrypto는 web-01의 CONFIRMED이고 흡수하지 않은 관측은 남지 않는다 |
| **[IC-MG42](../inventory/cmd/pqcaton-decide/absorb_test.go) ✅** | 빈 머지 저장소에서 `pqcaton-decide absorb`: `node:ab12`(호스트명 web-01)에 정책 없이 적재한 관측, 정책으로 적재한 관측, 앞 규칙 판의 관측이 있음. 정책 파일 없이 한 번, 준 채 한 번. 이어서 PQCATON_DSN이 빈 경우, 이어지는 노드가 없는 선언, 다른 -upstream-org | **흡수 명령은 새로 흡수한 수 · 이미 흡수된 수 · 재현하지 못한 수를 나눠 적는다.** 첫 실행은 `node:ab12`를 찾아 새로 흡수 3, 재현 실패 1(ruleset-differs, 기록으로 보존, 검출은 머지에 들지 않음)로 적는다. 정책으로 적재한 관측은 정책 파일 없이 처리한다(이슈 #15). 둘째 실행은 정책 파일이 필요 없다고 알리고 새로 0, 이미 흡수 3, 재현 실패 여전히 1로 적는다. 빈 설정은 그 이름만 알리고, 이어지는 노드가 없으면 ErrNoTargets로 멈추며, 다른 상류 조직은 거절한다 |
| **[IC-MG43](../inventory/cmd/pqcaton-report/merged_test.go) ✅** | `pqcaton-report -merged`에 결과 폴더와 선언을 함께, 폴더만, 연결 설정 없이, 비밀번호가 든 설정으로 주고 관측 하나는 흡수하지 않음. 이어서 다른 조직의 선언 | **머지 보고서는 명시해 고르고, 흡수하지 않으며, 흡수를 안내한다.** -merged에 결과 폴더나 폴더를 주면 거절하고, 빠진 설정은 둘 다 이름을 알린다. 흡수하지 않은 관측이 있어도 흡수하지 않고, 노드 · 관측 · 조직 · 정책과 `pqcaton-decide absorb` 명령을 안내한다. 비밀번호와 호스트는 어디에도 나오지 않는다. 다른 조직의 선언은 거절한다 |
| **[IC-MG44](../pkg/inventory/report/merged_test.go) ✅** | 빈 머지 저장소. `node:ab12`는 결과 봉투의 호스트명으로만 web-01에 이어짐. 원천 결과의 원문을 한 번 읽지 못함(읽는 도중 정리), 이어서 계속 읽지 못함 | **대상을 고르는 동안 원천 결과가 사라져도 아무 표시 없이 노드를 빼지 않는다.** 한 번 읽지 못하면 처음부터 다시 읽어 `node:ab12`를 대상에 넣는다. 계속 읽지 못하면 merge.ReadAttempts번 읽은 뒤 merge.ErrHistoryChanged로 끝나고, BuildMerged는 기록 저장소만으로 보고서를 만들되 `node:ab12`는 없고, 미반영 확인은 같은 까닭으로 「확인하지 못함」이다(이슈 #9) |
| **[IC-MG45](../inventory/cmd/pqcaton-report/merged_test.go) ✅** | 결과 하나. (가) v0.43.0이 맞는 정책 없이 흡수한 꼴의 기록. (나) 앞 규칙 판과 지금 판으로 적재하고 앞의 것만 흡수. (다) 앞 규칙 판으로만 적재하고 흡수 | **현재 처리 조건으로 처리하지 못한 결과를 상태 · 이유와 함께 결과마다 보인다.** 조건은 규칙 판이다(이슈 #15). (가)는 복원 불가(no-matching-policy)이고, 흡수하지 않은 관측이 없어도 「모두 처리했다」로 끝내지 않는다. (나)는 현재 조건으로 흡수한 관측 없음(상류에 있음), (다)는 현재 조건으로 적재된 관측 없음이다. 흡수 안내는 pqcota 이력에는 조회 권한, pqcaton 기록 저장소에는 쓰기 권한을 요구한다 |
| **[IC-MG46](../pkg/inventory/review/merged_test.go) ✅** | 머지 기록이 없는 세션과 merge-v1 세션. 같은 항목에 확인 못 함 이유와 제거가 있고 없음, 제거 하나를 취소함. 모르는 계산식 판이나 정렬되지 않은 노드를 적은 세션 파일 | **머지 세션의 근거는 확인 못 함 이유와 제거를 세고, 옛 세션의 해시는 그대로다(설계안 5.11 셋째 단계).** 머지 기록이 없으면 머지 칸이 차 있어도 해시가 시험에 적어 둔 옛 계산식과 같다. merge-v1에서는 이유 · 제거 · 제거 취소가 해시를 바꾸고, 서명도 그 해시를 따른다. 모르는 계산식 판이나 꼴이 맞지 않는 머지 기록의 세션 파일은 읽지 않는다 |
| **[IC-MG47](../pkg/inventory/report/merged_test.go) ✅** | 선언한 libssl을 머지에서 제거함. 같은 제거를 취소함 | **머지 보고서는 자산에 걸린 유효한 제거를 싣는다.** 제거 순번이 선언 libssl에 실린다(머지에서 빠져 UNOBSERVED다). 취소한 제거는 싣지 않고 libssl은 CONFIRMED다 |
| **[IC-MG48](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | `node:ab12`(호스트명 web-01)를 흡수한 뒤 `pqcaton-decide open -merged`. 이어서 결과 폴더, 이 기계의 이름표, 다른 조직의 선언을 함께 줌 | **머지로 연 세션은 머지를 기록한다.** 머지 버전 · 선언 지문 · 처리 조건 · 대상 노드(선언 이름과 이어진 상류 id) · 근거 계산식 판 merge-v1을 들고, 정책 지문은 결과 폴더 세션과 같은 규칙으로 실린다. 리뷰 큐는 머지 보고서가 대조한 것(미선언 libssl)이다. 기록은 세션 파일을 거쳐도 남는다. -merged에 결과 폴더나 이름표를 함께 주면 거절하고, 다른 조직의 선언도 거절한다 |
| **[IC-MG49](../pkg/inventory/review/merged_test.go) ✅** | a · b · d에 결론, p · q · s에 정책 결론이 있는 머지 세션을 b의 이유가 바뀌고 c가 새로 생기고 d가 빠지고 s의 항목 하나가 바뀐 머지로 다시 셈. 선언만 바뀐 경우, 아무것도 바뀌지 않은 경우, 규칙 판이나 조직이 다르거나, 한쪽만 머지 세션이거나, 정책 기록이 없는 경우 | **재검토는 근거가 같은 항목의 결론만 그대로 둔다.** a는 결론이 남고, b는 결론이 참고값(previous)으로 가고, c는 비고, d는 빠진 수로 센다. 정책 결론은 소속 항목이 같고 모두 근거가 같은 p만 남고, q와 s는 참고값으로 간다. 세션 id와 검토자는 남고 서명은 지운다. 선언이 바뀌면 결론 전체가 참고값으로 가고, 아무것도 바뀌지 않으면 서명까지 남는다. 규칙 판이나 조직이 다르거나, 한쪽만 머지 세션이거나, 정책 기록이 없으면 거절한다 |
| **[IC-MG50](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | 내용이 같은 결과를 더 흡수한 뒤 `pqcaton-decide rereview`. 이어서 libssl을 선언한 선언으로 새 파일에 씀. 결과 폴더 세션, -decl 없음 | **재검토 명령은 세션을 한 트랜잭션으로 다시 쓴다.** 머지 버전만 바뀌었으므로 libssl과 그 정책의 결론은 남고, 서명은 지워지고, 세션 id는 같다. 덮어쓴 옛 바이트는 .prev로 남는다. 선언이 바뀌면 현재 결론이 하나도 남지 않고 정책 결론은 참고값으로 간다. -results 없는 결과 폴더 세션과 -decl 없는 호출은 거절한다 |
| **[IC-MG51](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | 머지 세션에 `pqcaton-decide close`. -decl 없이, 머지가 그대로일 때, 상류에 새 관측이 생긴 뒤(-o로도), 그것을 흡수한 뒤, 재검토하고 다시 서명한 뒤, 선언이 바뀌었을 때, 상류를 조회하지 못할 때 | **머지 세션의 확정은 조회 전용으로 다시 만든 머지와 견준다.** -decl이 없으면 거절한다. 머지가 그대로면 확정하되 -o가 있어야 한다. 흡수하지 않은 관측이 있으면 흡수 명령을 안내하며 거절하고, close -o는 계획을 쓰지 않는다. 흡수해 머지 버전이 바뀌면 재검토를 안내하며 거절하고, 재검토하고 다시 서명하면 확정한다. 선언이 바뀌면 거절한다. 이력에 닿지 못해도 확정하고, 영수증에 머지 버전과 `history-unreachable`을 연결 정보 없이 남긴다(이슈 #9). 기록 저장소가 실패하면 거절한다 |
| **[IC-MG52](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | 근거가 흡수한 관측 하나에서 나온 머지 세션. 같은 세션에서 그 관측의 스냅샷을 상류에서 더 읽을 수 없고(기록 저장소에 보존한 경우와 보존 없이 흡수한 경우), 항목을 계획에 넣은 경우와 뺀 경우 | **계획의 근거는 상류 스냅샷을 가리킨다.** 근거에는 현재 처리 조건으로 재현해 흡수했고 같은 finding을 담은 가장 늦은 관측의 스냅샷 지문 · 규칙 판 · 원천 노드가 실리고, 계획도 그 지문을 싣는다. 이력이 그 스냅샷에 v2 지문을 저장했으면(pqcota v0.29.0) 근거에 그 값도 실리고, 계획은 v2로 스냅샷을 가리킨다. 지문은 기록 저장소가 보존한 스냅샷에서 오므로 상류에서 읽을 수 없어도 남는다. 보존한 스냅샷이 없고 상류에서도 읽을 수 없으면 지문이 비고, Pending이 PlanNoSnapshot을 알리며, 그 항목을 계획에 넣은 확정은 거절한다. 계획에서 빼면 확정한다 |
| **[IC-MG53](../pkg/inventory/review/merged_test.go) ✅** | 머지 세션을 결과 폴더로 다시 세운 세션, 더 새 머지, 같은 머지에 Carry | **다시 그리기(Carry)는 머지 세션을 다른 머지로 넘기지 않는다.** 결과 폴더로 다시 세운 세션이나 더 새 머지에 얹으면 저장된 세션을 머지 기록째 그대로 돌려준다(넘어가는 길은 재검토다). 같은 머지면 서명까지 전처럼 옮긴다 |
| **[IC-MG54](../pkg/inventory/review/merged_test.go) ✅** | 계획 항목에 근거가 하나도 없는 머지 세션. 같은 항목의 결과 폴더 세션, 스냅샷을 가리키는 근거가 있을 때, 계획에서 뺐을 때 | **머지 세션에서는 근거가 없는 계획 항목을 거절한다.** 근거마다 보는 검사만 두면 빈 목록이 그대로 통과해, 스냅샷 참조가 없는 계획이 나간다. 확정이 거절하고 Pending이 PlanNoSnapshot을 알린다. 결과 폴더 세션은 전처럼 계획에 넣고, 머지 세션도 스냅샷을 가리키는 근거가 있거나 계획에서 빼면 확정한다 |
| **[IC-MG55](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | 두 수집기가 같은 libssl을 다른 판으로 본 결과를 한 관측으로 상류에 적재(finding id는 같고 내용은 다름). 이어서 옛 판 결과를 따로도 적재 | **근거가 가리키는 스냅샷은 그 근거를 같은 내용으로 담아야 한다.** 상류는 한 관측의 결과들을 함께 정규화하고 같은 id의 finding은 최근 것만 남기므로, 옛 판 결과는 관측에 이어져 있어도 그 내용이 스냅샷에 없다. 그 근거는 지문이 비고, 그 항목을 계획에 넣은 확정은 거절한다(PlanNoSnapshot). 옛 판 내용을 담은 스냅샷이 생기면 그것을 가리키고 확정한다 |
| **[IC-MG56](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | 머지 세션에서 확정한 판정 원장. 같은 입력으로 `delta -merged`, libcrypto의 판만 바뀐 뒤, 같은 원장을 결과 폴더 계산식으로 견줄 때, 결과 폴더 원장에 -merged를 줄 때, 이 기계의 이름표나 -results와 함께 준 -merged | **델타도 머지를 대조할 수 있고, 다른 계산식으로 센 판정과는 견주지 않는다.** 머지 세션의 원장 행은 merge-v1을 든다. 입력이 같으면 다시 볼 것이 없고, libcrypto만 바뀌면 그 항목만 잡는다. 그 원장을 결과 폴더 계산식으로 견주려 하면 -merged를 안내하며 멈추고, 결과 폴더 원장에 -merged를 주면 빼고 돌리라고 안내하며 멈춘다. 이름표나 -results와 함께 준 -merged는 거절한다 |
| **[IC-MG57](../pkg/inventory/decision/basis_rule_test.go) ✅** | 계산식 판 칸이 생기기 전의 줄 · 결과 폴더 행 · 머지 행이 든 파일 원장. 모르는 판을 파일 · 메모리 저장소와 줄 인코더에 쓸 때, 파일 줄에 적혀 있을 때. 델타의 계산식 검사에서 같은 판, 양방향 불일치, 섞인 원장 | **판정 원장은 근거 계산식 판을 보존하고, 델타는 실제로 견줄 판정만 본다.** 옛 줄은 결과 폴더 계산식으로 해시 그대로 읽히고, 결과 폴더 행은 그 칸 없이 전처럼 쓰이며, 머지 행은 merge-v1로 다시 읽힌다. 모르는 판은 쓰지도 읽지도 않는다. 델타는 견줄 대상의 최신 판정이 다른 계산식이면 양방향 모두 멈추고, 옛 행이나 더 견주지 않는 대상의 행은 막지 않는다. 계산식이 같으면 바뀐 근거만 잡는다 |
| **[IC-MG58](../pkg/inventory/decision/basis_rule_pg_test.go) ✅** | basis_rule 열이 없고 옛 행이 든 Postgres 원장. 머지 행 저장과 재조회, 모르는 판의 저장과 표에 적힌 경우 | **Postgres 원장도 근거 계산식 판을 보존한다.** 열면 열이 더해지고, 옛 행은 결과 폴더 계산식으로 해시 그대로 읽히며, 머지 행은 All과 Get 모두 merge-v1로 돌아온다. 모르는 판은 저장하지 않고, 그런 행은 읽지 않는다 |
| **[IC-MG59](../pkg/inventory/merge/workfolder_test.go) ✅** | 작업 폴더의 같은 노드 결과 A · B. 아무것도 적재하지 않았을 때, A와 B를 각각 다른 관측으로 적재했을 때, {A, B}를 한 관측으로 적재한 뒤(파일 순서 바꿈 · 같은 결과 두 번), 적재한 정책과 다른 정책이나 정책 없이 볼 때, 저장 안 된 결과 C가 섞였을 때 | **노드 결과 집합은 그 집합 전체를 현재 규칙 판으로 처리한 관측이 있을 때만 적재됨이다(이슈 #5 요구 5).** 아무것도 없으면 미적재이고 결과마다 미저장이며 항목은 현재 처리 조건의 미적재 근거로 나온다. A와 B가 각각 다른 관측에만 있으면 원천 결과만 저장됨이고, 두 결과의 항목은 그래도 미적재 근거로 나온다. 저장됐다고 현재 조건으로 처리된 것은 아니다. 한 관측으로 적재하면 그 관측 번호와 함께 적재됨이고 미적재 근거가 없다. 파일 순서나 중복은 관측 키를 바꾸지 않는다. 적재한 정책과 지금 정책이 달라도 적재됨이다(이슈 #15). 저장 안 된 결과 C가 섞이면 C만 미저장이고, 세 결과의 항목이 모두 미적재 근거다 |
| **[IC-MG60](../pkg/inventory/merge/workfolder_test.go) ✅** | 출처 없이 적재된 옛 관측만 있는 Postgres 상류. 같은 내용의 작업 폴더 결과, 다른 내용의 결과 | **옛 이력에서는 적재 여부를 「확인 불가」로 두고 내용이 같은지만 알린다.** 같은 내용이면 SameContent가 참, 다르면 거짓이고 둘 다 확인 불가다. 옛 관측에는 결과 시각이 없어 시각 비교도 불가다 |
| **[IC-MG61](../pkg/inventory/merge/workfolder_test.go) ✅** | 시각 있는 관측이 하나 있는 상류. 더 이른 · 더 늦은 · 시각 없는 작업 폴더 결과. 이력에 OpenSSL 500 · 배포본 pay의 JVM 300이 있고 폴더에 OpenSSL 100 · pay JVM 900 · 배포본 batch JVM 900이 있는 노드 | **작업 폴더 결과가 이력보다 오래됐는지, 비교할 수 없는지를 단위별로 가른다(요구 5-f).** 더 이르면 「이력보다 오래됨」, 늦으면 오래되지 않음, 결과에 시각이 없으면 「시각 비교 불가」다. 섞인 노드에서는 OpenSSL 단위가 오래됨, pay는 오래되지 않음, batch는 이력 없음이고, 폴더의 가장 늦은 시각이 이력보다 늦어도 노드는 오래됨이다 |
| **[IC-MG62](../pkg/inventory/merge/workfolder_test.go) ✅** | web-01만 적재된 작업 폴더(파일 둘). 관측할 노드를 대소문자를 바꿔 고를 때, 적재된 노드만 고를 때. 연결 설정 둘의 조합 | **관측 시작 전에 이번에 바뀔 노드 가운데 미적재가 있는지 돌려주고, DB 없는 설치를 알린다(소비자 결과 5 · 6).** 폴더에서 읽어도 같고, 경고는 적재 안 된 db-01만이다. 적재된 노드만 고르면 경고가 없다. 머지 기능은 두 설정이 다 있을 때만 켜지고, 빈 설정의 이름만 알린다 |
| **[IC-MG63](../pkg/inventory/merge/compute_test.go) ✅** | 노드 app의 JVM 배포본 둘이 실행 run-1에서, 그 가운데 하나만 run-2에서 수집됨. 실행 출처 없는 외부 JVM 결과. openssl 항목이 옛 결과에만 있고 최근 결과에는 없음. 기록 순서를 뒤집음 | **실행 출처가 있으면 JVM 배포본을 노드의 최근 실행으로 가리고, 없으면 참여 여부만 확인 불가다(요구 4-h).** run-2에 없는 배포본은 「확인 못 함」(최근 실행에 없음)이고 마지막 검출 시각은 그대로다. 외부 결과는 검출 · 시각을 그대로 두고 RunUnverifiable만 참이다. 최신 확인 시각은 마지막 검출 시각과 따로이고, 근거는 흡수한 관측 번호와 수집기를 든다 |
| **[IC-MG64](../pkg/inventory/observerun/runsources_test.go) ✅** | 관측 실행 기록이 없는 결과 폴더. 끝난 실행의 기록에 새 파일 · 실행 뒤 바뀐 새 파일 · 다른 노드의 결과가 든 새 파일 · 원래 실행이 적힌 이어 받은 파일 · 지문이 달라진 이어 받은 파일이 있을 때. 같은 기록에 파일 지문이 없을 때(옛 기록). 실행이 미완료 · 실패 · 진행 중이거나 상태가 없을 때 | **실행 기록이 보증하는 결과만 실행 출처로 잇는다.** 기록이 없으면 아무것도 잇지 않는다(외부 결과). 새 파일은 이 실행, 이어 받은 파일은 원래 실행에서 나온 것으로 잇는다. 새 파일이든 이어 받은 파일이든 지문이 기록과 다르면, 또 결과의 노드가 그 자리의 노드와 다르면 잇지 않고 알린다. 지문이 없는 옛 기록과 끝나지 않은 실행은 아무것도 잇지 않고 까닭을 알린다 |
| **[IC-MG65](../inventory/cmd/pqcaton-decide/absorb_test.go) ✅** | `absorb -results`에 기록 없는 폴더와 기록 있는 폴더를 줌. 같은 폴더로 두 번 | **흡수 명령이 결과 폴더의 실행 기록으로 실행 출처를 잇는다.** 기록이 없으면 확인할 수 없다고 적는다. 있으면 새로 이은 수를 적고, 두 번째는 이미 이은 것으로 센다 |
| **[IC-MG66](../pkg/inventory/merge/compute_test.go) ✅** | 한 자산을 openssl 수집기(옛 결과만)와 외부 CBOM(cbom-import)이 각각 검출. openssl의 최근 결과에는 없음 | **외부 CBOM과 실행 관측의 상태를 단위마다 따로 남긴다(요구 4-i).** 항목은 검출이고, 단위별 상태에서 CBOM은 검출, openssl은 「확인 못 함」(최근 결과에 없음)으로 각자의 시각과 함께 남는다 |
| **[IC-MG67](../pkg/inventory/report/merged_test.go) ✅** | web-01만 network 결과가 있고 db-01은 없음. 443은 최근 결과에, 5432는 옛 결과에만 있음 | **통신은 양 끝의 확인 상태를 따로 보인다(요구 4-j).** 443은 연 쪽 검출 · 받은 쪽 결과 없음, 5432는 연 쪽 최근 결과에 없음 · 받은 쪽 결과 없음이다. 결과 없는 쪽도 확인 못 함이다 |
| **[IC-MG68](../pkg/inventory/merge/view_test.go) ✅** | libssl을 흡수하고 제거함. 그 뒤 같은 결과를 다른 정책으로 다시 처리 · 흡수, 상류 보존 정리, 관측을 고정하지 않은 제거 기록(v0.35.0과 같은 꼴). 메모리와 Postgres | **지금 머지의 항목 조회는 보존된 근거와 「보존 정리로 근거 조회 불가」, 제거 기록과 그 대상 관측을 함께 돌려준다(요구 6-b · 6-d).** 제거로 빠진 항목도 찾고, 근거는 정리 뒤에도 남고, 원문은 기록 저장소에서 읽으므로 「조회 불가」인 원천 결과가 없다. 제거의 대상 관측은 기록할 때 고정한 번호이고, 뒤의 재처리로 늘지 않으며 그 관측은 관련 관측으로만 보인다. 고정하지 않은 제거는 대상을 모른다고 알린다. 없는 항목은 찾지 못한다 |
| **[IC-MG69](../pkg/inventory/merge/compute_test.go) ✅** | 외부에서 적재된 cng 결과 둘. 옛 결과에만 있는 항목과 둘 다에 있는 항목 | **따로 적재된 cng 결과는 다른 수집기와 같은 규칙으로 머지된다(열린 과제 2).** 최근 결과에 있는 항목은 검출, 옛 결과에만 있는 항목은 「확인 못 함」이다 |
| **[IC-MG70](../pkg/inventory/merge/view_test.go) ✅** | 한 실행의 JVM 배포본 둘, 다음 실행에는 하나만. 머지를 만든 뒤 실행 출처를 이음. 메모리와 Postgres | **실행 출처를 이어 배포본의 상태가 바뀌면 머지 버전도 바뀌어, 그 전에 연 세션은 재검토로 간다(요구 4-h).** 잇기 전에는 빠진 배포본이 검출(참여 확인 불가)이고, 이은 뒤에는 「확인 못 함」(최근 실행에 없음)이다. 버전이 달라지고 확정 검사가 먼저 연 세션을 막는다. 같은 상태는 같은 버전이다 |
| **[IC-MG71](../pkg/inventory/merge/view_test.go) ✅** | libssl을 흡수하고 그 근거를 확정 세션 파일이 남기는 꼴로 고정함(원천 결과 · 처리 조건 · 관측 번호). 그 뒤 같은 결과를 다른 정책으로 다시 처리, 같은 finding id · 내용 지문의 새 결과, 내용이 다른 결과, 상류 보존 정리. 메모리와 Postgres | **확정한 판정의 근거는 세션이 고정한 보존 기록으로만 찾는다(요구 7-d).** 같은 finding id · 지문의 다른 기록이 있어도, 조회는 고정한 기록 하나를 같은 검출 · 관측 번호 · 수집 시각으로 돌려준다. 정리된 원천 결과도 보존한 원문으로 읽으므로 「조회 불가」로 표시하지 않는다. 고정하지 않은 근거(옛 세션)는 찾지 않고 그렇다고 알리며, 지문이 다르면 기록을 돌려주지 않는다 |
| **[IC-MG72](../inventory/cmd/pqcaton-decide/merged_test.go) ✅** | 머지 세션을 열고 `close`로 확정함. 그 뒤 같은 결과를 다른 정책으로 다시 처리, 같은 내용의 새 결과, 내용이 다른 결과, 흡수, 상류 보존 정리 | **확정한 머지 세션은 근거를 고정하고, 그 판정의 근거는 그 뒤에도 같다(요구 7-d).** 세션 파일의 근거마다 원천 결과 · 처리 조건 · 관측 번호가 실린다. 바뀐 뒤 세션 파일로 조회하면 같은 검출 · 관측 번호 · 수집 시각을 돌려주고, 정리된 원천 결과도 기록 저장소에서 읽는다 |
| **[IC-MG73](../pkg/inventory/merge/view_test.go) ✅** | 대상 관측을 고정한 제거 기록. 그 뒤 `AppendRemoval`에 넘긴 입력, 돌려받은 값, 다시 읽은 행을 바꿈. 메모리와 Postgres | **저장한 제거 기록의 대상 관측은 바깥에서 바꿀 수 없다(요구 6-b).** 어느 쪽을 바꿔도 다시 읽은 기록은 기록할 때 고정한 대상 그대로다 |
| **[IC-MG74](../pkg/inventory/rulesetround/merge_test.go) ✅** | 지금 규칙으로 결과 폴더에서 연 세션. 머지에 finding과 지문이 같은 근거로 나오는 항목과 머지에 없는 항목에 결론이 있음. 미리 보기, 열기, 쓰기가 정해지기 전과 뒤에 멈춤, 같은 요청을 다시 | **결과 폴더 세션을 같은 규칙 · 정책에서 머지 기반 새 회차로 넘긴다(이슈 #6).** 미리 보기는 쓰지 않고 자리 · 판정 대상 수 · 머지 버전을 알린다. 새 세션은 새 id와 머지 기록을 들고, 근거가 같아도 결론 · 계획 칸 · 정책 결론 · 검토자 · 서명이 비며 옛 값은 참고값으로만 있다. 머지에 없는 항목은 보고서에만 남는다. 세션 · 보고서 · 회차 표지에 따로 둔 까닭(`merge-input`)이 적힌다. 복구하면 끊김 없이 연 것과 같은 바이트이거나 이전 상태 그대로다 |
| **[IC-MG75](../pkg/inventory/rulesetround/merge_test.go) ✅** | 이미 머지 기반인 세션, 다른 상류 규칙 판, 정책 지문이 없거나 다름, 다른 조직, 이 기계 스캔, 흡수하지 않은 관측, 머지로 세우지 않은 세션, 확인한 머지 버전 없음, 정책 회차와 함께 씀. 계획 규칙 판만 다른 세션 | **입력만 바뀌는 경우가 아니면 입력 전환 회차를 거절한다(이슈 #6).** 미리 보기와 열기가 같은 오류를 내고 파일 · 표지를 남기지 않는다. 계획 규칙 판만 다른 세션은 갈 다른 회차가 없으므로 열린다 |
| **[IC-MG76](../pkg/inventory/rulesetround/merge_test.go) ✅** | 미리 보기와 열기 사이에 이전 세션 · 선언 · 자산 스코프 정책 · 머지 가운데 하나가 바뀜 | **확인한 뒤 입력이 바뀌었으면 아무것도 쓰지 않는다(이슈 #6).** 잠금 안에서 파일은 지문으로, 머지는 확인한 버전으로 견준다 |
| **[IC-MG77](../inventory/cmd/pqcaton-decide/newround_merged_test.go) ✅** | 실제 결과 폴더에서 열어 원장까지 확정한 세션. 같은 결과를 적재하고 흡수함. `new-round -merged`, `delta -merged`, `rereview`, `close` | **명령이 확정한 결과 폴더 세션을 머지로 넘기고, 새 세션이 다시 확정된다(이슈 #6).** 흡수하기 전에는 거절한다. 옛 세션과 원장의 옛 행은 그대로다. `delta -merged`는 새 세션을 먼저 확정하라고 안내하며 멈추고, 확정한 뒤에는 돈다. 회차의 기록은 재검토해도 남는다 |
| **[IC-MG78](../pkg/inventory/merge/exclusion_test.go) ✅** | 제외할 관측의 결과와 흡수한 결과의 시각 · 계층 · 단위 · 완전성 기록 · 근거 종류를 바꾼 조합 서른 가지 가까이. 메모리와 Postgres | **제외할 결과를 대신하는 결과의 조건(이슈 #7).** 흡수한 결과 하나가 노드 · 단위가 같고 현재 조건으로 처리됐고 시각이 엄격히 더 늦고 충돌이 없고 지켜야 할 계층을 모두 덮어야 한다. 그래도 일부에 접근하지 못했는지는 모르므로 감수할 범위에 둔다. 잃는 근거가 없다는 판단은 자산 · 통신 · 원시 포집이 모두 없을 때만 한다 |
| **[IC-MG79](../pkg/inventory/merge/exclusion_test.go) ✅** | 앞 규칙 판으로 적재해 재현할 수 없는 관측을 미리 보고, 사유 · 운영자 · 지문을 빼거나 틀리게 주고, 제외하고, 취소하고, 다시 제외함. 메모리와 Postgres | **제외는 확인한 판단 그대로일 때만 남고 흡수 기록을 만들지 않으며, 취소하면 다시 막는다(이슈 #7).** 미리 보기와 거절은 아무것도 쓰지 않는다. 제외와 취소는 머지 버전을 바꾸고, 쓰지 않으면 그대로다. 취소는 한 번만 걸리고 기록은 둘 다 남는다 |
| **[IC-MG80](../pkg/inventory/merge/exclusion_test.go) ✅** | 이미 흡수한 관측, 규칙 판이 같은 관측(정책 없이 · 현재 정책 · 가지지 않은 정책으로 적재), 출처 없는 옛 관측, 없는 번호, 읽을 수 없는 원천 결과, 다른 조직의 이력, 규칙 판이 다른 관측 | **흡수할 수 있거나 대상이 아닌 관측은 제외하지 않는다(이슈 #7).** 거절하고 아무것도 쓰지 않는다. 규칙 판이 다른 관측은 제외할 수 있다 |
| **[IC-MG81](../pkg/inventory/merge/exclusion_test.go) ✅** | 미리 본 뒤 대신하는 결과와 시각 · 계층 · 이유 · 현재 처리 조건 · 시도한 정책 가운데 하나만 바뀜. 감수할 단위의 목록은 같음. 메모리와 Postgres | **확인한 뒤 판단의 입력이 하나라도 바뀌면 쓰지 않는다(이슈 #7).** 다시 미리 본 지문으로는 쓴다 |
| **[IC-MG82](../pkg/inventory/merge/exclusion_test.go) ✅** | 더 늦은 openssl · network 결과를 담은 관측을 제외함. network만 더 늦은 결과가 있음. 그 뒤 알맞은 openssl 결과를 흡수하고, 정책과 규칙 판을 차례로 바꿈. 메모리와 Postgres | **대신할 결과가 없는 단위의 항목은 「검출」이 아니다(이슈 #7).** 「확인 못 함」(newer-result-excluded)이 된다. 대신하는 결과가 있는 단위는 그대로이고 「확인 못 함」이 「검출」로 오르지 않는다. 판단은 머지를 만들 때마다 다시 세고(정책만 바뀌면 그대로다) 기록의 판단은 남는다 |
| **[IC-MG83](../pkg/inventory/merge/exclusion_test.go) ✅** | 제외한 관측이 있는 노드를 흡수함, 그 관측만 흡수함, 같은 원천 결과를 담은 다른 관측, 같은 관측의 흡수와 제외를 동시에 여덟 번. 메모리와 Postgres | **흡수와 제외는 한 관측에 함께 남지 않는다(이슈 #7).** 노드 흡수는 건너뛴 것으로 알리고, 하나만 흡수하면 오류다. 동시에 하면 하나만 남는다. 다른 관측을 거친 항목은 머지에 그대로 있다 |
| **[IC-MG84](../pkg/inventory/merge/exclusion_test.go) ✅** | 제외한 관측이 상류에서 정리됨, 그 뒤 취소함, 제외와 흡수 기록이 함께 있는 행. 메모리와 Postgres | **제외한 관측이 정리되면 따로 센다(이슈 #7).** 「정리된 제외」가 되고 흡수하기 전에 잃은 관측으로 알리지 않는다. 항목 상태는 남는다. 취소해도 미반영은 늘지 않고 손실 알림이 다시 나온다. 흡수 기록이 있으면 제외는 효력이 없다 |
| **[IC-MG85](../pkg/inventory/merge/exclusion_test.go) ✅** | 제외한 뒤 돌려받은 값과 읽은 행을 바꿈. Postgres의 쓰기 롤 · 조회 롤 · 다른 조직. 제외 표만 없고, 재현할 수 없는 관측을 흡수하지 않은 채 둔 앞 판의 저장소 | **제외 기록은 추가만 되고 조직으로 나뉜다(이슈 #7).** 바깥에서 바꿔도 기록은 그대로다. 고치기 · 지우기는 권한으로 막히고 다른 조직은 보지도 취소하지도 못한다. 표가 없으면 「제외 0건」으로 읽지 않고 멈춘다. 소유자가 열기만 하면 표가 생기고 흡수 기록은 그대로이며, 그 관측을 제외할 수 있다 |
| **[IC-MG86](../pkg/inventory/report/merged_test.go) ✅** | 선언한 libcrypto, 미선언 libfoo, 다른 수집기도 본 libz, 선언한 통신 443이 있는 노드의 더 늦은 관측을 제외함 | **제외는 대조 · 통신의 쪽별 상태 · 미반영 수에 같은 값으로 나타난다(이슈 #7).** libcrypto는 이유가 달린 UNOBSERVED, libfoo는 지난 목록, 통신의 여는 쪽은 newer-result-excluded다. libz는 검출로 남되 대신할 결과가 없는 단위의 근거는 섞이지 않는다 |
| **[IC-MG87](../inventory/cmd/pqcaton-decide/exclusion_test.go) ✅** | 앞 규칙 판으로 적재한 관측이 막은 머지 세션에서 `exclude-observation`(-dry-run · -confirm), `rereview`, `close`, `absorb`, `cancel-exclusion`, `prepare-store`. 제외가 든 보고서 출력 | **명령으로 제외하면 막힌 확정이 열리고, 취소하면 다시 막힌다(이슈 #7).** 보고서와 확정은 제외를 미반영과 따로 사유 · 판단과 함께 알린다. 흡수는 건너뛴 관측으로 세어 알린다. `prepare-store`는 흡수하지 않는다. 실패해도 연결 문자열은 나오지 않는다 |
| **[IC-MG88](../pkg/inventory/merge/match_test.go) ✅** | 같은 조직의 이력을 새로 만들어 번호가 다시 1부터 매겨진 일곱 경우: 다른 일반 관측, 내용이 다른 옛 관측, 옛 관측 자리의 일반 관측, 다른 노드로 간 번호(일반 관측 · 옛 관측), 다른 노드에서 온 번호, 반영 제외의 번호. 머지 만들기 · 흡수 · 제외를 부름 | **흡수한 적 없는 관측을 흡수했다고 세지 않는다(이슈 #8).** 흡수 · 제외는 저장소 불일치(`ErrHistoryMismatch`)로 멈추고 조직 · 번호 · 기록의 노드 · 지금 노드를 알린다. 머지 만들기는 기록 저장소만으로 머지를 내고, 같은 불일치를 미반영 확인에 실패한 까닭으로 둔다(이슈 #9). 「이미 흡수됨」이나 「제외됨」보다 앞선다. 기록 저장소의 행은 그대로다 |
| **[IC-MG89](../pkg/inventory/merge/match_test.go) ✅** | 흡수 기록이나 유효한 제외가 있는 번호에 노드 · 관측 키 · 처리 조건 · 규칙 판이 하나씩 다른 관측을 저장소에 바로 씀. 같은 관측도 다시 씀 | **저장소는 쓰는 트랜잭션 안에서도 견준다(이슈 #8).** 다른 관측이면 불일치이고 아무것도 쓰지 않는다. 같은 관측이면 전과 같이 「이미 흡수됨」 · 「제외됨」이다 |
| **[IC-MG90](../pkg/inventory/merge/match_test.go) ✅** | 같은 내용으로 되살린 이력, 번호나 스냅샷이 정리된 이력, 읽는 사이에 정리되거나 관측이 들어온 이력, 취소한 제외의 번호 | **정상인 저장소는 전과 같다(이슈 #8).** 머지 버전까지 같고 불일치로 보지 않는다. 읽는 사이에 바뀌면 다시 읽는다 |
| **[IC-MG91](../inventory/cmd/pqcaton-decide/mismatch_test.go) ✅** | 머지 세션을 확정하고 다음 세션에 서명한 뒤 이력을 교체함. `open` · `rereview` · `close` · `new-round` · `delta`(모두 `-merged`) · `absorb` · `exclude-observation`과 보고서를 돌림 | **`absorb` · `exclude-observation`은 저장소 불일치로 멈추고 파일 · 원장 · 기록 저장소를 바꾸지 않는다(이슈 #8).** 재검토하라고 안내하지 않는다. `absorb`는 앞 노드를 먼저 흡수하지 않고, 선언 노드가 새 이력에 없어도 불일치를 알린다. **머지 세션 명령(open · delta · close)과 보고서는 멈추지 않는다(이슈 #9).** 머지는 기록 저장소만으로 만들어 버전이 그대로이고, 미반영 확인은 「확인하지 못함」(`history-mismatch`)이며, 확정 영수증에 그것이 남는다. 기록 저장소는 그대로다 |
| **[IC-MG92](../inventory/cmd/pqcaton-decide/store_error_test.go) ✅** | 기록 저장소에 쓸 권한이나 읽을 권한이 없는 계정, 이력을 읽을 권한이 없는 계정으로 `absorb` · 머지 세션 · 보고서를 돌림. Postgres에서는 `INSERT`가 없는 롤로 흡수함 | **권한 오류는 권한이 빠진 저장소를 가리킨다.** 기록 저장소에 쓰지 못하는데 pqcota 이력의 권한을 고치라고 하지 않는다. 흡수 · 제외가 이력을 읽다 실패하면 `ErrQueryFailed`로 가린다. 머지 세션은 멈추지 않고 그것을 미반영 확인에 실패한 까닭으로 둔다(이슈 #9). 드라이버 문구의 표 · 계정 이름은 나오지 않는다 |
| **[IC-MG93](../pkg/inventory/resultid/resultid_test.go) ✅** | 원장 행이 없는 결과, v2 행 · v1 행만 · 둘 다 있는 결과, v1 · v2 행이 섞인 묶음, 모르는 규칙, 실패하는 조회 | **원천 결과 식별은 상류 적재와 같은 순서로 고른다(pqcota v0.26.1).** 새 규칙은 v2이고 해시가 v1과 다르다. 행이 없으면 v2이고 저장되지 않은 것이다. v2 행을 먼저 고르고, 없으면 v1 행(옛 판이 저장한 결과)을 고른다. 섞인 묶음도 결과마다 따로 고른다. 모르는 규칙과 실패한 조회는 오류다 |
| **[IC-MG94](../pkg/inventory/resultid/resultid_test.go) ✅** | 저장된 결과의 내용이 다른 v2 행 · v1 행, 서명 필드(시험 문자열)만 다른 저장본 | **해시가 같아도 저장된 내용이 다르면 같은 결과로 보지 않는다.** 어느 행을 고르든 저장된 결과를 받은 결과와 v2 정준형으로 맞대고, 다르면 `ConflictError`(`ErrConflict` · `history.ErrSourceConflict`)다. 문구에는 노드와 저장된 식별만 있고 결과 본문은 없다. 서명만 다른 저장본은 같은 결과다 |
| **[IC-MG95](../pkg/inventory/merge/keys_test.go) ✅** | 정책 없음, node 규칙이 없는 정책, 옛 단일 키, db-01 또는 db-02에 node 규칙이 있는 정책 | **처리 조건은 노드마다 고르고, node 규칙이 없으면 대표 값이 그 전과 같다(pqcota v0.27.0).** node 규칙이 없으면 모든 노드가 상류와 같은 키 하나이고 대표 값이 그 키다(v0.38.0 세션에 적힌 값과 같은 바이트). node 규칙이 있으면 그 노드만 상류 `ProcessingKey(…, node, …)`가 주는 다른 키를 쓴다. 이때 대표 값은 별도 표지를 달아 어느 노드 키와도 같지 않고, 같은 입력이면 같으며, 한 노드의 키가 바뀌면 바뀐다 |
| **[IC-MG96](../pkg/inventory/merge/keys_test.go) ✅** | web은 기본 키로, db는 자기 노드 키로 처리한 기록을 노드별 키와 키 하나로 각각 머지 | **머지는 원천 결과마다 그 노드의 키로 처리 여부를 본다.** 노드별 키로 계산하면 두 결과가 모두 처리되고 두 항목이 검출이다. 모든 노드에 키 하나를 쓰면 db의 결과는 미처리다(다른 노드의 키로 보지 않는다) |
| **[IC-MG97](../pkg/inventory/observerun/runsources_test.go) ✅** | 한 결과는 v1 행, 다른 결과는 v2 행으로 저장된 원장을 잇는 실행 기록, 둘째 결과에서 실패하는 조회, 내용이 다른 저장 행 | **실행 출처는 원장의 식별로 잇고, 조회 실패와 내용 충돌은 일부만 잇지 않고 멈춘다.** 결과마다 자기 행(v1 또는 v2)으로 잇는다. 조회 실패는 `ErrSourceLookup`, 저장된 내용이 다르면 `resultid.ErrConflict`이고, 어느 경우든 이미 고른 결과까지 아무것도 돌려주지 않는다 |
| **[IC-MG98](../inventory/cmd/pqcaton-decide/hashrule_test.go) ✅** | v1 행만 쓰는 원장(pqcota v0.26.0까지처럼), v2 행만 쓰는 원장, 섞인 원장(하나를 v1로 저장한 뒤 둘을 함께 적재)에 든 한 노드의 결과 둘, 끝난 실행 기록이 든 결과 폴더로 흡수 | **v1 · v2 · 섞인 원장에서 흡수 · 작업 폴더 · 실행 출처가 같은 식별을 쓴다.** 흡수한 결과 기록, 폴더에서 이은 실행 출처, 작업 폴더의 결과(모두 저장됨, 노드는 적재됨)가 모두 원장의 식별(v1, v2, 또는 첫째는 v1 · 둘째는 v2)을 든다 |
| **[IC-MG99](../inventory/cmd/pqcaton-decide/hashrule_test.go) ✅** | v1 행만 가진 원장에 결과 폴더로 `absorb`를 돌리되 v2 행 조회가 연결 정보가 든 문구로 실패함: 흡수는 저장된 v1 행을 읽어 성공하고, v2 행부터 찾는 실행 출처 연결에서만 실패한다 | **흡수 명령은 실행 출처를 잇다가 원장을 읽지 못하면 멈추고, 이미 끝난 일을 밝힌다.** 흡수는 끝나 센 수가 출력된다. 그 뒤 명령은 실패하고, 문구는 위에 센 관측은 썼고 실행 출처는 하나도 잇지 않았다고 말하며 연결 정보를 싣지 않는다. 흡수한 기록은 남고 실행 출처 기록은 생기지 않는다 |
| **[IC-MG100](../inventory/cmd/pqcaton-decide/baseline_test.go) ✅** | v0.38.0에 준 것과 같은 입력(선언, node 규칙 없는 정책, 그 정책으로 적재한 결과 둘, 다른 정책으로 적재한 결과 하나)을 v1 행 원장에, v0.38.0이 쓴 세션 파일(`testdata`) | **node 규칙이 없는 정책은 같은 규칙 묶음 안에서 v0.38.0과 같은 값을 내고, v0.38.0의 기준값은 그대로 둔다.** 규칙 묶음 v4로 구한 정책 지문과 대표 처리 조건은 v0.38.0 코드로 구한 값과 같다. v4의 머지 버전 · 머지 기록 · 반영 제외 지문은 v0.38.0의 상수로 남기고, v5 값과 다르다는 것만 본다. v5에서 같은 입력은 IC-MG118의 값을 낸다. v0.38.0의 세션 파일은 읽히고 노드별 키가 없다. 규칙 묶음이 바뀌었으므로 확정 검사는 처리 조건에서 멈추고 재검토로 보낸다 |
| **[IC-MG101](../inventory/cmd/pqcaton-decide/nodepolicy_test.go) ✅** | node:ab12에만 걸리는 규칙이 든 정책으로 적재 · 흡수 · 세션 열기 · 파일로 쓰고 읽기 · 확정 검사, 규칙을 다른 노드로 옮김, 그 정책으로 다시 적재 · 흡수해 세션 열기, 두 정책에서의 반영 제외. 둘 다 libgnutls를 검출한 두 원천 노드(node:ab12 · node:cd34)를 선언 web-01 · db-01로 잇고, node:ab12에서만 libgnutls를 빼는 규칙과 규칙 없는 정책으로 각각 봄 | **노드별 정책이 보고서 · 세션 · 확정 검사 · 반영 제외까지 이어지고, 그 노드에서만 뺀다.** 그 노드의 키로 보면 미처리가 없다. 세션의 머지 기록은 대표 값(노드별 표지)과 노드별 키를 들고, 파일을 거쳐도 그대로이며 확정 검사를 지난다. 규칙을 옮기면 확정 검사가 `ErrMergeStale`이고, 다시 적재 · 흡수해 연 세션은 새 대표 값과 노드별 키를 들고 지난다. 반영 제외는 지금 정책에서 그 노드의 키로 판단한다. 머지 보고서에서 web-01의 libgnutls는 `EXCLUDED_BY_POLICY`이고 대기열에 들지 않으며, db-01의 같은 자산은 관리 대상이고 대기열에 든다. 규칙이 없으면 둘 다 관리 대상이다 |
| [IC-MG102](../pkg/inventory/merge/absorbed_at_test.go) ✅ | 정책 없이 흡수(재현 실패)한 관측과 정책으로 흡수한 관측, 둘을 맞는 정책으로 다시 흡수. 메모리 · Postgres 저장소 | **반영 시각은 저장소가 처음 쓴 시각이고, 다시 흡수해도 바뀌지 않는다**(이슈 #10). 재현하지 못한 관측을 맞는 정책으로 다시 불러도 처음 시각 그대로다 |
| [IC-MG103](../pkg/inventory/merge/absorbed_at_test.go) ✅ | 흡수 기록이 없는 머지, 재현 실패 하나와 재현 하나를 흡수한 머지, 다른 노드의 머지 | **머지 한 벌이 흡수 기록 수 · 재현한 수 · 마지막 반영 시각을 준다**(이슈 #10). 처리하지 못한 관측도 기록 수에 든다. 다른 노드의 기록은 세지 않고, 기록이 없으면 0과 영 시각이다 |
| [IC-MG104](../pkg/inventory/merge/history_behind_test.go) ✅ | 흡수 기록 · 반영 제외가 가리키는 번호보다 앞에서 끝나는 이력(예전 백업에서 되돌린 것), 관측 1 · 3만 흡수하고 1 · 2만 남긴 이력, 그 노드의 관측이 하나도 없는 이력. 남은 관측을 하나씩 직접 흡수. 메모리 · Postgres | **이력이 기록보다 뒤처지면 그 이력을 어디에도 쓰지 않는다**(이슈 #9). 머지는 기록 저장소만으로 만들고, 미반영 확인은 그 까닭으로 「확인하지 못함」이다. 이력 확인 · 노드 흡수 · 단건 흡수(이미 흡수한 관측도, 흡수한 적 없는 관측도) · 제외 미리 보기가 `ErrHistoryMismatch`(`history-behind`, 이력의 그 노드 가장 큰 번호를 담음)이고 기록 저장소가 그대로다. 다른 노드의 머지는 막지 않는다 |
| [IC-MG105](../pkg/inventory/merge/workfolder_test.go) ✅ | 같은 결과를 처리 조건 X → Y → X로 적재한 이력에서 X로 작업 폴더를 본다 | 마지막 X의 되돌림 관측(pqcota v0.28.0의 키)을 X의 적재로 보고 그 번호를 낸다. 첫 X의 번호를 내지 않는다 | 상류가 되돌림 키를 바꿔도 작업 폴더가 「적재됨」을 놓치지 않는다 |
| [IC-MG106](../pkg/inventory/merge/preserve_test.go) ✅ | 원천 결과 둘로 적재한 관측과 출처 없는 옛 관측을 흡수 | **원천 결과 원문 · 스냅샷 · 관측 메타데이터 · 적재 시도를 함께 보존한다.** 원문은 다시 계산한 식별 · 내용 지문이 기록과 같고, 메타는 이력의 값과 같다. 옛 관측은 스냅샷과 메타만 | 이력이 바뀌거나 사라져도 반영한 관측을 기록 저장소만으로 다시 읽을 수 있다(#9 요구 1) |
| [IC-MG107](../pkg/inventory/merge/preserve_test.go) ✅ | 같은 원천 결과를 다른 처리 조건으로 두 번 적재해 둘 다 흡수 | 원문은 한 번만 저장하고 관측 메타는 관측마다 남는다 | 같은 내용을 digest로 한 번만 저장한다(#9 요구 2) |
| [IC-MG108](../pkg/inventory/merge/preserve_test.go) ✅ | 보존 자료를 쓰다 실패하게 함 | 흡수 기록도 원문도 남지 않는다 | 반영 기록만 있고 원문이 없는 상태가 생기지 않는다(#9 요구 3) |
| [IC-MG109](../pkg/inventory/merge/preserve_test.go) ✅ | 보존 자료 없이 흡수한 기록(이 판 전의 흡수)에서 같은 관측을 다시 흡수 | 이력에서 읽어 보존 자료만 채운다. 흡수 기록 · 반영 시각은 그대로다 | 「이력 필요」 기록을 다시 흡수로 옮길 수 있다 |
| [IC-MG110](../pkg/inventory/merge/preserve_test.go) ✅ | 보존한 원천 결과와 스냅샷의 저장 바이트를 바꿈 | 읽을 때 `ErrPreservedCorrupt`로 거절한다 | 저장한 원문의 digest를 다시 계산해 기록과 견준다 |
| [IC-MG111](../pkg/inventory/merge/preserve_test.go) ✅ | 같은 결과를 조건 X → Y → X로 적재해 흡수 | 마지막 X의 보존 메타에 키를 만든 근거(직전 관측의 키)가 있고, 기본 키 관측은 비어 있다 | 복원할 때 되돌림 관측의 키를 지킬 근거가 남는다 |
| [IC-MG112](../pkg/inventory/merge/preserve_test.go) ✅ | 보존 자료 없이 흡수한 기록(이 판 전의 흡수). 그 뒤 이력에 닿지 못함, 이력을 정리함 | 머지가 그 번호를 「이력 필요」로 알린다. 이력을 읽을 수 있으면 근거를 이력에서 읽고, 읽을 수 없으면 머지는 기록 저장소만으로 만들고 미반영 확인은 「확인하지 못함」이다. 정리한 뒤에는 그 원문이 「조회 불가」다 | 아직 이력이 필요한 기록을 보존한 기록으로 잘못 보지 않는다(#9 요구 4) |
| [IC-MG113](../pkg/inventory/merge/restore_test.go) ✅ | 조건 X → Y → X로 적재한 관측, 다른 노드의 관측, 보존 없이 흡수한 관측, 반영 제외한 관측. 이력을 빈 이력으로 바꾸고 기록 저장소에서 복원함. 메모리와 Postgres(새 스키마, 번호가 1부터) | 보존한 관측을 모두 노드별 원래 순서와 원래 키로 복원하고, 나머지 둘은 까닭과 함께 뺀다. 복원 뒤 확인이 통과하고, 복원한 이력으로 만든 머지는 버전 · 항목 · 근거가 원래와 같다. 다시 돌려도 바뀌지 않는다. 그 뒤 적재한 관측은 기록 번호와 겹치지 않는 번호로 흡수되고, 작업 폴더가 낸 번호는 `RecordNumbers`로 그 기록 번호로 옮긴다. 원래 이력은 이제 뒤처져 `history-mismatch`로 알린다 | 잃은 이력을 기록 저장소에서 관측 키 · digest · 순서를 지켜 복원한다(#9 요구 6) |
| [IC-MG114](../inventory/cmd/pqcaton-decide/restore_test.go) ✅ | 이력을 빈 이력으로 바꾼 뒤 `pqcaton-decide restore-history`를 `-dry-run`으로, 실제로, 한 번 더 돌림. 그 뒤 복원한 이력으로 머지 세션을 엶 | `-dry-run`은 복원할 관측을 적고 이력에도 기록 저장소에도 쓰지 않는다. 실제로 돌리면 복원하고 확인이 통과했다고 적는다. 다시 돌리면 이미 복원했다고 적는다. 세션의 머지 버전 · 근거 지문이 원래 이력에서와 같고 미반영 확인을 마친다 | 운영자가 명령 하나로 잃은 이력을 복원하고 뺀 것을 확인한다(#9 요구 6) |
| [IC-MG115](../pkg/inventory/merge/restore_test.go) ✅ | 복원 뒤 새 결과를 적재 · 흡수하고, 복원한 관측이 하나도 남지 않게 정리함. 그 뒤 다시 적재. 메모리와 Postgres | 그 이력을 여전히 복원한 이력으로 알아본다. 머지는 미반영 확인을 마치고(뒤처짐 · 불일치로 오판하지 않는다) 이력 확인도 통과한다. 그 뒤 적재한 관측은 겹치지 않는 번호로 미반영에 나오고 흡수된다 | 복원한 이력의 판별은 정리 뒤에도 남는 pqcota 복원 기록으로 한다 |
| [IC-MG116](../pkg/inventory/merge/restore_test.go) ✅ | 같은 기록 저장소를 빈 이력 둘에 잇달아 복원(그 사이 흡수 없음), 둘째 이력에서 재실행, 이력마다 새 적재. 그 뒤 첫째 · 둘째 · 다시 첫째 이력에서 차례로 흡수. 첫 복원 직후 원래 이력에 새로 적재하고 거기서 흡수(노드 · 관측 하나) · 제외 미리 보기. 메모리와 Postgres | 둘째 복원의 Base는 첫 복원보다 크고, 번호 짝이 같아도 pqcota의 복원 시각으로 두 이력을 가른다. 둘째의 재실행은 Base를 바꾸지 않는다. 첫째 이력은 이제 앞선 복원 이력(`superseded-restore`)이다: 흡수 · 제외 미리 보기 · 이력 확인 · 복원 · `RecordNumbers`가 쓰기 전에 멈추고, 머지는 기록 저장소로 만들되 미반영 확인이 「확인하지 못함」(`history-mismatch`)이다. 둘째는 흡수하고 확인을 마치며, 기록 저장소에는 그 기록만 남는다. 첫 복원 직후의 원래 이력도 같은 까닭(복원 번호 0)으로 거절하고 아무것도 쓰지 않으며, 머지는 `history-mismatch`다 | 가장 최근에 복원한 이력만 새 흡수 · 반영 제외를 받으므로, 두 복원 이력의 새 적재가 같은 기록 번호가 되지 않는다 |
| [IC-MG117](../pkg/inventory/merge/restore_test.go) ✅ | 조건 X → Y → X로 흡수한 기록이 pqcota v0.27.0 꼴(되돌림 키를 직전 관측의 번호로 만듦). 다른 노드의 관측이 먼저 있는 빈 이력에 복원하고 X로 작업 폴더를 봄 | 작업 폴더는 옛 되돌림 키를 원래 번호(`OriginalSeq`)로 계산해 되돌림 관측을 적재로 낸다. 첫 X나 「적재 안 됨」을 내지 않는다. 그 번호는 `RecordNumbers`로 원래 번호가 된다 | v0.27.0 되돌림 키가 있는 복원 이력에서도 작업 폴더 판정이 맞다 |
| [IC-MG118](../inventory/cmd/pqcaton-decide/baseline_test.go) ✅ | IC-MG100의 입력을 v0.38.0이 쓴 것을 흉내 낸 원장에 규칙 묶음 v5로 적재하고 흡수 | 대표 처리 조건은 v0.41.0의 기준값과 같다. 머지 버전, 세션의 머지 기록(JSON 바이트까지), 반영 제외 판단 지문은 머지 버전 계산식 v2(이슈 #15)의 기준값과 같다 | 기준값을 v0.38.0의 값 옆에 고정해 두어, 어느 쪽이 바뀌어도 드러난다 |
| [IC-MG119](../pkg/inventory/merge/edgekey_test.go) ✅ | v0.40.0이 옛 통신 키(`\|` 이음)로 쓴 기록: 앱 키에 `\|`가 든 통신, 다른 통신, Postgres에서는 옛 관측의 통신도. `\|` 통신은 제거함. 원문을 보존한 경우와 이력만 있는 경우 | 검출과 제거가 새 키(JSON 배열)로 옮겨진다. 항목 · 제거된 항목 · 머지 버전이 새 키로 쓴 같은 기록의 것과 같고, 옮기지 못한 것이 없다 | 옛 키를 되읽을 수 있으면 v0.41.0으로 올려도 머지가 바뀌지 않는다 |
| [IC-MG120](../pkg/inventory/merge/edgekey_test.go) ✅ | 결과 둘: A에는 통신 하나(앱 키 `a\|b`, 종류 `c`), B에는 그 통신과 앱 키 `a` · 종류 `b\|c`인 통신(옛 키가 같다). v0.40.0이 첫 통신을 제거했고, 그 제거를 취소한 뒤 새 키로 다시 제거 | B의 검출은 빠지고(`ambiguous-edge`), 제거는 후보 키 둘을 붙잡는다. 첫 통신은 관리 항목이 아니라 `Held`에 있고 확정 검사는 멈춘다(`ErrMergeStale`). 취소하면 통신이 다시 보이고, 새 키로 제거하면 제거된 항목이 된다 | 통신 둘로 읽힐 수 있는 옛 키를 짐작으로 옮기지 않고, 운영자가 풀 길이 있다 |
| [IC-MG121](../pkg/inventory/merge/edgekey_test.go) ✅ | 보존 원문이 없는 옛 키 기록을 이력에 닿지 못한 채 읽음 | 검출과 제거가 `original-unavailable`이다. 제거는 후보가 없어 그 노드(web-01)를 붙잡는다. 결과 대신 관측 스냅샷을 쓰지 않는다 | 옛 키는 그 키가 나온 결과에서만 옮긴다 |
| [IC-MG122](../inventory/cmd/pqcaton-decide/removal_test.go) ✅ | 통신(새 키)과 자산에 `remove-item`. 옛 키, 모르는 종류, 머지에 없는 항목, 사유 없음, 선언 없음. 이미 제거된 항목. `cancel-removal`을 번호로, 번호가 아닌 값으로, 사유 없이, 취소 기록에, 두 번 | 제거는 지금 보이는 근거 전부를 범위로 기록하고 되돌리는 법을 알린다. 잘못된 입력은 거절하고 아무것도 쓰지 않는다. 취소는 한 번만 기록한다 | 화면 없이도 제거와 취소를 할 수 있다. IC-MG120에서 푸는 길도 여기에 있다 |
| [IC-MG123](../pkg/inventory/merge/fingerprint_v2_test.go) ✅ | 같은 결과의 관측 셋. 스냅샷은 v1이 덮지 않는 JCA 칸만 다르다. 둘은 저장된 v2가 있고 하나는 없다(pqcota v0.29.0 전에 씀). 흡수한 뒤 각 관측의 복원 입력 | v1 지문은 같다. 저장된 v2마다 원문이 따로 있고, v1 칸에는 저장된 v2가 없는 셋째 스냅샷만 남는다. 저장된 v2는 관측마다 남고(셋째는 빈 값), 셋째를 포함해 각 복원 입력은 저장된 v2를 그대로 넘기고 그 관측의 스냅샷을 싣는다 | v1이 한데 접는 스냅샷도 따로 보존하고 복원한다. 없던 v2를 지어 넣지 않는다 |
| [IC-MG125](../pkg/inventory/merge/fingerprint_v2_test.go) ✅ | IC-MG123의 관측 셋을 출처 없이 적재한 옛 관측으로 흡수하고 머지를 만듦 | 저장된 v2가 있는 스냅샷 둘은 `pqcaton-legacy-snapshot/v2` 근거 둘이 되고, 셋째는 `pqcaton-legacy-snapshot/v1` 근거로 남으며, 근거마다 검출이 있다. 원문은 모두 보존된 것으로 보이고, 머지는 셋 모두 옛 관측 근거로 다룬다 | v1이 가르지 못하는 옛 관측 근거를 한 근거로 접지 않고, v0.41.0 전의 기록은 v1 근거를 그대로 쓴다 |
| [IC-MG126](../pkg/inventory/merge/match_test.go) ✅ | 출처 없는 옛 관측 1번을 흡수한 뒤 이력을 새로 만들고, 1번에 v1은 같고 v2가 다른(JCA 칸만 다른) 옛 관측을 둠. 같은 내용일 때, v2를 보존하지 않은 기록일 때 | 머지 만들기 · 이력 확인 · 노드 흡수 · 관측 흡수가 모두 스냅샷 불일치로 멈춘다. 같은 내용이면 통과하고, v2가 없는 기록은 종전대로 v1만 견주어 통과한다 | v1이 가르지 못한다고 교체된 이력을 같은 이력으로 받아들이지 않는다 |
| [IC-MG124](../pkg/inventory/merge/fingerprint_v2_test.go) ✅ | JCA 칸만 다른 스냅샷 둘을 저장된 v2로, 저장된 v2 없이, v2 없이, 같은 내용이 둘일 때 찾음 | 판정 지문은 다르고 v1은 같으며 v2는 다르다. 저장된 v2가 있으면 그것으로 찾고, 없으면 v1 후보를 계산한 v2로 가른다. v2가 없으면 v1만 쓴다. 같은 내용이 둘이면 고르지 않는다. v2까지 같아야 같은 내용이다 | v1이 가르지 못하는 스냅샷을 상류 조회와 대조에서 가른다 |
| [IC-MG127](../pkg/inventory/merge/replay_test.go) ✅ | 흡수, 같은 관측 다시 흡수, 제거, 그 취소, 실행 출처 연결을 두 번 | 장부 줄은 흡수 · 제거 · 제거 취소 · 실행 출처의 넷이고 순번은 1부터 4다. 다시 흡수와 다시 연결은 줄을 남기지 않는다. 1번 줄의 대상은 노드 web-01과 그 관측, 2번 줄의 대상은 제거한 항목이다 | 머지를 바꿀 수 있는 쓰기마다 빈틈 없는 순번이 남고, 줄마다 무엇을 더했는지 읽힌다 |
| [IC-MG128](../pkg/inventory/merge/replay_test.go) ✅ | 보존 자료 없이 흡수한 관측을 다시 흡수 | 두 번째 흡수는 「이미 흡수됨」이지만 장부에 `preserve` 줄이 남는다 | 줄의 종류는 반환값이 아니라 실제로 더한 행으로 정한다 |
| [IC-MG129](../pkg/inventory/merge/replay_test.go) ✅ | 결과 둘을 흡수하고 항목 하나를 제거한 뒤 취소. 쓰기마다 이력 없이 만든 머지를 적어 두고, 뒤에 순번마다 재현 | 순번마다 재현한 버전과 항목이 그때 적어 둔 것과 같다. 미반영 확인은 `replay-no-history`이고, 식별에 조직 · 순번 · 계산식 판 둘 · 처리 조건 지문 · 대상 노드가 든다. 처리 조건이 다르면 지문이 다르다 | 과거 머지를 기록 저장소만으로 다시 만들 수 있고, 무엇으로 만든 머지인지 값으로 가리킨다 |
| [IC-MG130](../pkg/inventory/merge/replay_test.go) ✅ | 재현한 머지의 항목으로 제거 기록을 만들어 저장 | 머지(`View.Replay`)와 항목에 재현 표지가 있고 저장소가 `ErrReplayReadOnly`로 거절하며 장부가 늘지 않는다. 지금 머지에는 표지가 없고 같은 항목이 제거된다 | 지난 머지를 보고 지금 기록을 바꾸지 않는다 |
| [IC-MG131](../pkg/inventory/merge/replay_test.go) ✅ | web-01 흡수, web-02 흡수, web-01 흡수 둘. web-01을 대상으로 타임라인을 한 번에, 그리고 두 칸씩 나눠 읽음 | 칸은 4, 3, 1~2이고 web-02 흡수(2번)는 1번 칸에 접힌다. 칸마다 시작 줄과 접힌 줄의 번호 · 종류 · 행 수 · 시각 · 대상(접힌 줄은 web-02와 그 관측)과 끝 순번 재현의 식별이 실린다. 마지막 칸의 끝은 Head다. 나눠 읽은 칸을 이으면 한 번에 읽은 것과 같고, 칸마다 끝 순번의 재현이 그 칸의 버전이다 | 머지가 바뀐 지점과 그 사이의 기록을 고를 수 있고, 쪽을 넘겨도 칸의 경계가 같다 |
| [IC-MG132](../pkg/inventory/merge/replay_test.go) ✅ | 빈 장부에서 1, 줄 하나인 장부에서 0 · 2 · -1을 재현. 쪽 크기 0으로 타임라인 | 모두 `ErrReplaySeq`이고, 쪽 크기 0은 `ErrInvalid`다 | 장부에 없는 시점을 재현했다고 하지 않는다 |
| [IC-MG133](../pkg/inventory/merge/replay_test.go) ✅ | Postgres 연결 여덟이 같은 조직에 동시에 실행 출처를 씀 | 장부 줄 여덟, 순번 1부터 8, 빈틈 없음 | 동시에 써도 순번이 커밋 순서를 따른다 |
| [IC-MG134](../pkg/inventory/merge/replay_test.go) ✅ | 두 조직의 기록을 v0.41.0의 표 꼴로 둔 Postgres 스키마. 일반 소유자, 소유자이면서 `BYPASSRLS`인 롤, 슈퍼유저로 전환 | 옛 표는 쓰기 · 조회 열기 모두 전환이 필요하다고 멈춘다. 일반 소유자는 `ErrTransitionRole`이고 표가 그대로다. 나머지 둘은 전환한다: 조직마다 1번 `transition` 줄(행 수와 같음), 기록은 전환 전과 같고, 1번 재현은 전환 전 머지와 같다. 다시 전환할 것이 없고, 다음 쓰기는 2번이며, `merge_seq` 없는 옛 판의 쓰기는 막힌다 | 기존 기록을 잃거나 순서를 지어내지 않고 장부로 옮기며, 권한이 모자라면 아무것도 바꾸지 않는다 |
| [IC-MG135](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | `PQCOTA_DSN` 없이, 결과 둘을 흡수한 기록 저장소로 `-merged -at 1`, `-at 2`, `-at 3`, `-timeline -limit 1`. 그 뒤 `PQCOTA_DSN`을 두고 `-at 2` | 이력을 열지 않고 재현한다. 1번 보고서는 몇 번째 줄인지 · 식별 · 이력을 읽지 않았다는 것 · 열람 전용이라는 것을 적고 미반영 안내를 하지 않는다. 그 보고서, 재현한 View로 `FromMerge`를 다시 부른 보고서, `Replay` 칸을 비운 보고서 모두 `FromReport` · `FromMerged` · `MergeRefOf`가 `ErrReplayReadOnly`로 거절한다. 2번(최신)은 `PQCOTA_DSN`이 없으면 견주지 않았다고 적고, 있으면 지금 머지와 견주어 같다. 3번은 거절한다. 타임라인은 칸마다 식별(선언 · 정책 지문 포함)과 장부 줄의 번호 · 종류 · 행 수 · 시각 · 대상을 적고 다음 쪽 명령을 안내한다. 연결 문자열은 나오지 않는다 | 운영자가 기록 저장소만으로 과거 머지를 보고, 그것으로 세션을 열지 못한다 |
| [IC-MG136](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | web-01로 결과 하나를 흡수하고 1번을 재현 · 타임라인을 읽은 뒤, 수집기 id `node:ab12`(fqdn web-01)의 결과를 흡수 | 1번의 재현 버전 · 식별과 1번 칸은 그대로다. 2번의 대상은 `node:ab12`와 web-01이다 | 재현의 대상 노드를 그 순번까지의 기록으로 골라, 나중의 흡수가 지난 재현을 바꾸지 않는다 |
| [IC-MG137](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | 1번을 재현한 뒤, 지금 머지를 만들려고 이력을 여는 사이에 흡수가 하나 커밋됨. 그 뒤 2번을 재현 | 1번 재현은 지금 머지와 견주지 않고, 장부가 1에서 2로 움직였다고 알린다. 「지금 머지가 다르다」고 적지 않는다. 2번 재현은 같은 순번의 지금 머지와 견주어 같다 | 다른 장부 순번의 차이를 이력의 영향으로 잘못 설명하지 않는다 |
| [IC-MG138](../pkg/inventory/merge/range_test.go) ✅ | 흡수 · 제거 · 흡수 · 제거 취소 뒤, 장부의 모든 E에서 구간 1 ~ E와 순번 E의 재현을 견줌 | 구간 사본이 `At(E)`와 같고, 구간 재현의 버전 · 항목 · 식별(시작 순번 1)이 `BuildAt(E)`와 같다 | 처음부터의 구간은 지금의 순번 재현과 같은 머지다 |
| [IC-MG139](../pkg/inventory/merge/range_test.go) ✅ | 결과 r1 흡수(1), r1 실행 연결(2), r1 · r2를 담은 관측 흡수(3), r2 실행 연결(4). 구간 3 ~ 3, 3 ~ 4, 4 ~ 4 | 3 ~ 3에 r1 · r2의 결과와 r1의 검출 · 실행 연결(2번)이 있고 r2의 연결(4번)은 없다. 3 ~ 4에는 둘 다 있다. 4 ~ 4에는 흡수 · 결과가 없고 그 구간에 커밋한 연결만 있다 | S 전에 처음 쓴 공유 행 때문에 구간 안의 반영이 제 결과를 잃지 않는다 |
| [IC-MG140](../pkg/inventory/merge/range_test.go) ✅ | 흡수(1), libssl 제거(2), 다른 관측 반영 제외(3), libssl을 다시 담은 관측 흡수(4), 제거 취소(5), 제외 취소(6). 구간 4 ~ 4와 4 ~ 6 | 4 ~ 4에서 libssl은 제거됐고 반영 제외는 유효하다. 4 ~ 6에서는 libssl이 나오고 반영 제외가 풀렸다. 옛 통신 키 사례: 통신 하나를 담은 결과 r1 흡수(1), 그 통신 제거(2), 같은 통신을 담은 다른 결과 r2 흡수(3)를 옛 키 기록으로 보고 구간 3 ~ 3을 재현하면, 제거가 r1의 보존 원문으로 새 키에 옮겨져 그 통신에 걸리고, 옮기지 못한 제거 · 붙잡은 항목이 없으며, 항목 · 제거 효력이 새 키 기록과 같고, r1은 근거에 없다 | 구간을 골랐다는 이유로 지난 제거 · 제외가 되살아나거나 사라지지 않는다 |
| [IC-MG141](../pkg/inventory/merge/range_test.go) ✅ | 앞 판(v0.43.0)의 꼴로 결과 r1을 정책 A(없음)로 흡수(1), r1을 담은 관측을 정책 B로 흡수(2). 구간 2 ~ 2를 정책 A로 재현 | 1 ~ 2에는 r1의 처리가 A · B 둘이고 2 ~ 2에는 B뿐이며 A의 검출이 없다. A로 본 2 ~ 2에서 r1은 처리한 결과이고, B가 뺐던 libssl은 관리 대상으로 읽는다 | 구간 밖의 처리 조건으로 만든 검출이 구간 재현에 섞이지 않는다 |
| [IC-MG142](../pkg/inventory/merge/range_test.go) ✅ | web-01 흡수(1), web-02 흡수(2). 대상 web-01 · web-02로 구간 2 ~ 2와 1 ~ 2 | 2 ~ 2의 대상은 둘이고 `NoAbsorbInRange`는 web-01이다. 1 ~ 2에서는 비어 있다 | 「이 구간에만 반영이 없음」을 「한 번도 관측되지 않음」과 가른다 |
| [IC-MG143](../pkg/inventory/merge/range_test.go) ✅ | 흡수 셋 뒤 구간 2 ~ 3, 그 뒤 흡수 하나를 더하고 다시 2 ~ 3. 3 ~ 2, 0 ~ 2, 2 ~ 9, -1 ~ 1. 구간 항목으로 제거 | 식별의 시작 순번 2 · 끝 3 · 규칙 v3이고, 뒤의 흡수에도 버전 · 식별이 같으며 1 ~ 3과는 다르다. 잘못된 구간은 `ErrReplaySeq`다. 항목에 재현 표지가 있고 제거는 `ErrReplayReadOnly`다 | 같은 구간 · 조건이면 언제 만들어도 같은 머지이고, 구간 재현은 열람 전용이다 |
| [IC-MG144](../pkg/inventory/merge/replay_test.go) ✅ | 전환한 Postgres 저장소에 실행 연결 하나를 더해(2) 구간 1 ~ 2와 2 ~ 2 | 1 ~ 2는 `At(2)`와 같다(전환 전 행이 든다). 2 ~ 2에는 전환 전 흡수 · 결과가 없다 | 전환 전 기록(순번 0)을 장부 1번 칸으로 다룬다 |
| [IC-MG145](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | `PQCOTA_DSN`을 두고 결과 둘을 흡수한 뒤 `-from 2 -at 2`, `-from 1 -at 2`, `-from 3 -at 2` | 2 ~ 2는 이력을 열지 않고 견주지 않으며, 구간 · 첫 줄 · 식별(commits 2-2)과 「제거 · 반영 제외는 끝 순번 기준」을 적고, 세션을 거절한다. 1 ~ 2는 지금 머지와 견준다. 3 ~ 2는 거절한다 | 운영자가 구간 재현을 명령으로 보고, 그것으로 세션을 열지 못한다 |
| [IC-MG146](../pkg/inventory/merge/policyread_test.go) ✅ | 정책 A로 적재 · 흡수한 자산(앱 키가 다른 OpenSSL, provider가 여럿인 JCA)과 통신을 규칙 꼴 열 가지로 읽음. 지금 머지 · 순번 1 · 구간 2 ~ 2. 메모리와 Postgres | 항목 · 관리 여부 · 근거가 처음부터 그 정책으로 적재한 것과 같고, 재현도 지금 머지와 같게 판정한다. A로 되돌리면 버전이 처음과 같다. 통신과 최신 확인 시각은 그대로이고, 처리 · 재처리하지 못한 것이 없으며 기록은 늘지 않는다 | 정책을 바꾸면 다시 적재하지 않고도 바로 적용된다(이슈 #15) |
| [IC-MG147](../pkg/inventory/merge/policyread_test.go) ✅ | 규칙 꼴 열 가지를 원문 finding과, 기록의 판정 값에 각각 적용. 상류 `AssetRule`의 필드 목록 | 두 판정이 언제나 같고, 상류 규칙의 필드는 Exclude · Runtime · Lib · AppKey · Note · Node다 | 기록한 값만으로 상류와 같은 판정이 나온다. 상류가 규칙의 칸을 늘리면 드러난다 |
| [IC-MG148](../pkg/inventory/merge/policyread_test.go) ✅ | 원문 없이 정책 A로 흡수한 앞 판의 기록을, 이력 없이 A · 다른 정책 · 정책 없음 · 다른 노드만 겨냥한 규칙 · 이 노드를 겨냥한 규칙 · 다시 A로 읽음 | A면 기록된 값, 규칙이 없거나 다른 노드만 겨냥하면 관리, 그 밖은 「확인할 수 없음」이다. 어느 쪽이든 검출한 항목으로 남고 통신은 관리다. 재처리할 것으로 세지 않는다 | 앞 판의 기록으로 알 수 없는 것을 짐작하지 않는다 |
| [IC-MG149](../pkg/inventory/merge/policyread_test.go) ✅ | 앞 판 꼴의 관측 다섯: 정책 없이 적재, A로 적재, 맞는 정책 없이 흡수, 원문 없음, 앞 규칙 판. 나누기, 두 곳에서 도중에 멈춘 재처리, 재처리 두 번, 다시 흡수 | 앞의 셋은 재처리 대상, 넷째는 이력에서 채울 수 있음, 다섯째는 대상이 아니다. 멈추면 남는 것이 없다. 재처리는 커밋 하나이고 옛 기록은 그대로이며, 두 번째는 쓰지 않는다. 다시 흡수하면 원문 채우기와 재처리가 이어지고, 머지는 이 판으로 흡수한 것과 같다 | 한 번의 전환으로 옛 관측에도 지금 정책이 적용되고, 몇 번을 돌려도 결과가 같다 |
| [IC-MG150](../pkg/inventory/merge/policyread_test.go) ✅ | 앞 판 꼴의 관측 둘(1 · 2)을 따로 재처리(3 · 4)하고, 둘째의 원천 결과를 새 관측이 다시 가져옴(5). 구간 1 ~ 2와 1 ~ 5를 재처리 순번 0 · 3 · 4로 재현. 1 · 5 · 9 · -1을 순번으로 줌 | 0과 3의 재현은 뒤의 커밋에도 식별 · 버전 · 항목이 같다. 1 ~ 5는 새 관측의 처리로 둘째 원천을 읽는다. 기본값은 4다. 재처리 커밋이 아닌 순번은 `ErrReplaySeq`다 | 재처리를 고정한 재현은 나중에 또 재처리해도 같다 |
| [IC-MG151](../pkg/inventory/merge/policyread_test.go) ✅ | 앞 판이 원문 없이 흡수한 통신과 libssl을 제거(통신은 옛 키로도)한 뒤, 다시 흡수해 원문을 채우고 재처리. 정책 셋으로 지금 머지와 재처리를 고정한 재현 | 둘 다 제거된 채이고, 옛 통신 키의 제거도 나중에 채운 원문으로 옮겨진다. 재처리를 쓰지 않는 재현에서는 옮기지 못한 제거로 남는다 | 재처리가 사람의 제거를 되살리지 않는다 |
| [IC-MG152](../pkg/inventory/merge/policyread_test.go) ✅ | 정책이 자산 하나를 뺀 채 출처 없이 적재된 옛 관측을 앞 판의 꼴로 흡수하고, 다른 정책으로 읽음. 재처리하고 다시 읽음 | 재처리 전에는 「확인할 수 없음」이고, 뒤에는 정책으로 정해진다. 적재할 때 빠진 자산은 「내용을 알 수 없는 제외」 1건이다. 원천 식별은 그대로다 | 스냅샷에 남은 자산에는 지금 정책을 적용하고, 남지 않은 것은 수로만 알린다 |
| [IC-MG153](../pkg/inventory/merge/policyread_test.go) ✅ | 앞 판이 맞는 정책이 없어 제외한 관측과, 규칙 판이 달라 제외한 관측. 앞의 제외를 취소하고 흡수 | 둘 다 효력이 있고, 앞의 것만 이제 흡수할 수 있다고 나온다. 취소하면 흡수되고 처리된다 | 사람이 정한 제외를 저절로 풀지 않는다 |
| [IC-MG154](../pkg/inventory/merge/transition44_test.go) ✅ | v0.43.0의 표 꼴로 둔 Postgres 스키마를 이 판으로 열기, 소유자가 아닌 롤 · 소유자로 전환, 두 번째 전환. v0.43.0이 검출을 읽는 문장과 장부에 줄을 넣는 문장(종류마다) | 열기는 전환을 안내하며 멈추고, 소유자가 아니면 `ErrTransitionOwner`이며 표가 그대로다. 소유자는 `BYPASSRLS` 없이 전환하고 기록과 머지가 같다. 옛 판의 문장은 모두 실패한다. 그 뒤 재처리한다 | 표 소유자만으로 올릴 수 있고, 옛 판이 새 기록을 잘못 읽거나 섞어 쓰지 못한다 |
| [IC-MG155](../pkg/inventory/merge/transition44_test.go) ✅ | 장부 표의 검사가 받는 종류와 `CommitKinds` | 같다 | 장부 종류를 더할 때 표의 검사를 빠뜨리지 않는다 |
| [IC-MG156](../pkg/inventory/merge/transition44_test.go) ✅ | 앞 판의 처리 조건으로 근거를 고정한 판정을, 재처리한 뒤 정책 둘로 되짚음 | 검출 · 관측 번호 · 수집 시각이 재처리 전과 같다 | 이미 확정한 세션의 근거가 전환 뒤에도 남는다 |
| [IC-MG157](../pkg/inventory/reconcile/managed_test.go) ✅ | 관리 여부를 모르는 근거만, 제외 근거와 함께, 관리 근거와 함께 있는 자산을 대조하고 대기열을 만듦 | 앞의 둘은 UNKNOWN이고 필수 판정이며 선언과 견준 상태는 그대로다. 관리 근거가 있으면 관리이고 자동통과다 | 모르는 것을 제외로도 관리로도 치지 않고 사람에게 보낸다 |
| [IC-MG158](../pkg/inventory/report/merged_test.go) ✅ | UNKNOWN인 선언 자산으로 머지 세션을 세워, 결론만 내고 확정, 계획에 넣고 확정 | 대조는 CONFIRMED · UNKNOWN이고 필수 판정이다. 결론만으로는 확정하고, 계획에 넣으면 거절하며 남은 일에 `management-unknown`이 나온다 | 관리하는지 모르는 자산이 실행 계획에 들어가지 않는다 |
| [IC-MG159](../inventory/cmd/pqcaton-decide/reprocess_test.go) ✅ | 앞 판이 맞는 정책 없이 흡수한 관측(원문이 기록 저장소에 있음, 이력에만 있음)이 있는 조직에서 `close`, `reprocess -dry-run`, `reprocess`, `absorb`, 다시 `reprocess`와 `close`. 이력을 열지 못함, 설정 없음, 다른 조직 | 재처리 전에는 확정이 `reprocess`를 안내하며 멈춘다. `-dry-run`은 조회 전용이고 쓰지 않는다. 원문이 있으면 `reprocess`가, 이력에만 있으면 안내대로 `absorb`가 처리하며 장부 한 줄이 남는다. 두 번째는 쓰지 않고, 그 뒤 확정한다. 연결 문자열은 나오지 않는다 | 관리자가 한 번의 명령으로 전환하고, 전환하지 않은 채 확정하지 못한다 |
| [IC-MG160](../inventory/cmd/pqcaton-decide/reprocess_test.go) ✅ | libssl을 빼는 정책으로 적재한 결과를 흡수하고 정책 없이 세션을 열어 둘 다 계획에 넣음. 같은 결과를 정책 없이 다시 적재 · 흡수하고 다시 엶 | 처음에는 libssl만 `no-snapshot`이고 확정이 거절된다. 다시 적재한 뒤에는 둘 다 스냅샷 지문이 있고 확정한다 | 걸러 적재한 이력의 한계를 확정 전에 알리고, 한 번의 재적재로 풀린다 |
| [IC-MG161](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | 맞는 정책 없이 흡수(1)한 관측을 재처리(2)하고 `-at 1`, `-at 1 -transition 0`, `-at 2 -transition 2`, `-at 1 -transition 1` | 기본은 2로 읽고 그 순번을 적는다. 0이면 처리하지 못한 결과가 있다. 고정하면 지금 머지와 견주지 않는다. 재처리 커밋이 아니면 `ErrReplaySeq`다 | 나중에 또 재처리해도 같은 보고서를 다시 얻을 수 있다 |
| [IC-MG162](../pkg/inventory/merge/policyread_test.go) ✅ | 원천 결과가 둘인 앞 판의 관측에 맞는 관측 하나를 붙여, 하나만 처리한 것 · 다른 관측의 원천 · 겹친 원천 · 다른 규칙 판의 키와 기록 · 알 수 없는 제외 수 · 처리할 수 없는 규칙 판의 관측으로 저장소에 재처리를 씀. 원천 일부만 처리한 흡수. 메모리와 Postgres | 모두 `ErrInvalid`이고 함께 준 맞는 관측까지 아무것도 남지 않으며, 두 관측은 재처리 대상으로 남는다 | 일부만 처리한 관측이 재처리 완료로 기록되지 않는다 |
| [IC-MG163](../pkg/inventory/merge/policyread_test.go) ✅ | 앞 판이 원문 없이 흡수한 관측(1)에 원문을 채우고(2) 재처리(3). 순번 1 · 2 · 3까지를 재처리 3으로, 1까지를 0으로 재현. 출처 없는 옛 관측도. 메모리와 Postgres | 3으로 고정하면 스냅샷 위치(저장된 v2 포함)가 지금 머지와 같고 「이력 필요」가 없다. 0이면 「이력 필요」이고 위치가 없다. 옛 관측은 지금 머지처럼 위치 없이 「이력 필요」만 같게 정해진다 | 재현이 원문과 관측 메타데이터를 같은 기준으로 가져온다 |
| [IC-MG164](../pkg/inventory/review/merged_test.go) ✅ | 관리 근거와 관리 여부를 모르는 근거가 함께 있는 자산의 세션을 파일로 쓰고 읽은 뒤, 모르던 근거가 관리로 확인된 세션과 그대로인 세션으로 재검토 | 항목은 둘 다 MANAGED다. 확인되면 결론은 참고값으로 가고 서명이 지워지며, 그대로면 남는다. 표지 없는 근거의 파일과 해시는 그대로이고, 화면은 모르는 근거를 따로 센다 | 항목의 관리 축에 드러나지 않는 근거의 변화도 다시 보게 한다 |
| [IC-MG165](../pkg/inventory/merge/activepolicy_test.go) ✅ | 기록 없는 조직에 정책 없음 · 규칙 0개 파일 · 정책 · 메모만 다른 정책 · 같은 정책을 차례로 활성화하고, 승인자 없는 것 · 출처가 맞지 않는 것 · 형식이 틀린 것 · 두 번째 채택 · 도중 실패도 시도. 메모리와 Postgres | 기록 전에는 `ErrNoActivePolicy`이고, 채택보다 먼저 활성화한 후보도 그렇다. 네 기록이 1~4번으로 남고 원문이 바이트 그대로 읽힌다. 정책 없음과 규칙 0개, 메모만 다른 둘은 적용 지문이 같다. 지문으로 찾으면 먼저 활성화한 것이다. 거절 · 실패 · 같은 정책은 아무것도 남기지 않는다 | 서로 다른 승인 파일이 하나로 접히지 않는다 |
| [IC-MG166](../pkg/inventory/merge/activepolicy_test.go) ✅ | 한 번 흡수한 관측에 정책을 활성화하고, 메모만 다른 정책과 libssl을 빼는 정책을 차례로 활성화. 첫 정책의 지문으로 재현. 메모리와 Postgres | 메모만 다르면 머지 버전이 그대로다. libssl을 빼면 다시 적재하지 않아도 제외로 바뀐다. 첫 지문의 재현은 식별 · 버전이 같다. 머지 기록과 커밋 장부는 바뀌지 않는다 | 정책은 읽을 때 적용되고, 옛 정책의 재현도 다시 얻는다 |
| [IC-MG167](../pkg/inventory/merge/activepolicy_test.go) ✅ | Postgres에서 여덟 활성화를 동시에, 조회 롤 · 쓰기 롤의 수정과 삭제 · 다른 조직의 조회, 원문을 손으로 바꾼 뒤 읽기 | 번호가 1~9로 이어진다. 조회 롤은 읽기만 되고, 쓰기 롤도 고치거나 지우지 못한다. 다른 조직에는 한 줄도 보이지 않는다. 바뀐 원문은 `ErrPreservedCorrupt`다 | 활성화 기록은 추가만 되고 조직마다 격리된다 |
| [IC-MG168](../inventory/cmd/pqcaton-decide/activepolicy_test.go) ✅ | 활성화 기록이 없는 저장소에서 머지 명령 일곱과 준비 명령을 실행. 같은 이력을 활성화한 저장소에도 흡수 | 앞의 명령은 `ErrNoActivePolicy`로 채택 명령을 안내하고 파일을 쓰지 않는다. 준비 명령은 된다. 흡수 · 재처리한 기록은 시각을 빼면 두 저장소가 같다 | 판을 올린 뒤 모든 자산이 알림 없이 관리 대상으로 바뀌는 일이 없다 |
| [IC-MG169](../inventory/cmd/pqcaton-decide/activepolicy_test.go) ✅ | 머지 세션을 활성 정책이 아닌 파일로 · 다른 정책을 활성화한 뒤 · 적용 지문이 같은 정책을 활성화한 뒤 `close`, 확정한 다음 정책을 바꾸고 다시 `close` | 차례로 `ErrPolicyFileDiffers` · `ErrScopePolicy`(재검토 안내) · 확정이다. 다시 닫으면 저장소를 열지 않고 「이미 확정함」이며 계획이 그대로다 | 확정은 활성 정책으로만 하고, 확정한 것은 정책이 바뀌어도 그대로다 |
| [IC-MG170](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | 활성화 기록 없이, 그리고 활성화한 뒤 파일 없음 · 같은 파일 · 메모만 다른 파일 · 다른 정책 · 없는 파일을 주고 현재 · 재현 · 타임라인 보고서 | 기록이 없으면 셋 다 멈추고 채택 명령을 안내한다. 뒤의 다섯은 통과 · 통과 · 통과 · `ErrPolicyFileDiffers` · 파일 오류다. 오류에 연결 문자열이 없다 | 파일은 정책을 고르지 않는다 |
| [IC-MG171](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | 정책을 바꾼 뒤 `-policy`로 옛 지문 · 생략 · 활성화한 적 없는 지문을 주고 재현 | 옛 지문이면 바꾸기 전과 식별 · 버전이 같고 지금 머지와 견주지 않는다. 생략하면 새 정책이다. 기록에 없는 지문은 `ErrPolicyNotActivated`다. 보고서가 활성화 번호와 승인자를 적는다 | 같은 식별의 보고서를 정책이 바뀐 뒤에도 얻는다 |
| [IC-MG172](../inventory/cmd/pqcaton-decide/scope_cmd_test.go) ✅ | `activate-scope -dry-run`을 끝나지 않은 저장이 없을 때 · 화면이 떠 있을 때 · 잠금 파일이 없을 때 · 저장이 준비만 되거나 적용하다 멈췄을 때 · 상태 디렉토리가 없을 때. 멈춘 뒤에는 `-dry-run` 없이도 | 앞의 셋은 통과한다. 끝나지 않은 저장이 있으면 `ErrInProgress`, 상태 디렉토리가 없으면 `ErrNoCandidate`다. 어느 경우에도 파일이 하나도 바뀌거나 생기지 않는다. `-dry-run` 없이 돌리면 복구하고 활성화한다 | 미리 보기가 파일을 바꾸지 않는다 |
| [IC-MG173](../inventory/cmd/pqcaton-report/replay_test.go) ✅ | 재현한 뒤 지금 머지를 만들기 전에 다른 정책을 활성화 · 메모만 다른 정책을 활성화 | 앞은 견주지 않았다고 새 활성화 번호와 함께 알리고, 뒤는 견주어 같다고 나온다 | 장부 순번이 같아도 정책이 다르면 지금 머지와 같다고 적지 않는다 |
| [IC-MG174](../pkg/inventory/review/merged_test.go) ✅ | 정책 A의 세션을 정책 B로 다시 센 세션에 재검토로 넘김: 한 항목만 관리 여부가 바뀜 · 모두 그대로 · 정책도 그대로. 머지 세션과 결과 폴더 세션 | 바뀐 항목만 결론을 잃고 서명은 지워진다. 모두 그대로여도 서명이 지워져 다시 서명하기 전에는 확정하지 못한다. 정책까지 그대로면 서명이 남는다 | 정책이 바뀌면 사람이 다시 승인한다 |
| [IC-MG175](../pkg/inventory/merge/finalization_test.go) ✅ | 활성화 기록 없이 · 활성 정책이 아닌 지문으로 · 활성 정책으로 확정을 고정, 같은 고정과 같은 키의 다른 내용, 메모만 다른 정책을 활성화한 뒤의 고정, 쓰는 도중 실패 | 앞의 둘은 거절한다. 고정하면 그때의 활성화 번호와 원문 지문, 항목별 관리 여부와 근거가 남는다. 같은 고정은 처음 것을 돌려주고 다른 내용은 거절한다. 뒤에 정책을 바꿔도 처음 기록이 같고, 실패하면 남지 않는다. 머지 기록은 바뀌지 않는다 | 확정한 때의 정책과 관리 여부를 남긴다. 메모리와 Postgres가 같다 |
| [IC-MG176](../pkg/inventory/merge/finalization_test.go) ✅ | 고정이 활성 정책을 확인하고 쓰기 전에 멈춘 동안 다른 연결로 활성화 · 활성화가 커밋하기 전에 멈춘 동안 고정(Postgres) | 뒤에 온 쪽이 기다린다. 앞은 확인한 활성화 번호로 고정된 뒤 활성화되고, 뒤는 새 정책을 보고 거절한다 | 확인과 커밋 사이에 활성화가 끼어들지 못한다 |
| [IC-MG177](../inventory/cmd/pqcaton-decide/finalize_test.go) ✅ | 정책 A의 확정을 고정 기록을 커밋하기 전 · 커밋한 뒤 파일이 준비되기 전(두 자리) · 준비된 뒤에 멈추고, 정책 B를 활성화한 다음 다시 `close` | 준비되기 전이면 재검토를 안내하며 거절하고 계획도 영수증도 없다(커밋했으면 영수증 없는 고정 기록만 남는다). 준비된 뒤면 기록 저장소를 열지 않고 A의 확정을 끝내며, 영수증의 활성화가 A이고 `scope-status`는 `unactivated`다 | 어디에서 멈춰도 정책이 섞인 확정이 생기지 않는다 |
| [IC-MG178](../inventory/cmd/pqcaton-decide/finalize_test.go) ✅ | 메모만 다른 정책 둘 가운데 뒤의 것이 활성일 때 확정, 그 뒤 다른 정책을 활성화하고 관측을 더 흡수, 정책 파일도 DB도 없이 다시 `close`, 결론을 고치고 `close` | 고정 기록이 확정한 때의 원문을 가리키고 영수증의 활성화와 짝이 맞는다. 정책과 관측이 바뀌어도 고정 기록이 같다. 다시 닫으면 「이미 확정함」이고, 고친 내용은 `ErrSessionFinalized`다 | 확정한 것은 나중의 정책에 흔들리지 않는다 |
| [IC-MG179](../inventory/cmd/pqcaton-decide/finalize_test.go) ✅ | 기록 저장소가 있을 때 결과 폴더 세션: 정책을 바꾼 뒤 `close` · `rereview`(`-results` 없이, 있이) · 다시 서명한 뒤 `close`. 활성화 기록이 없을 때, `PQCATON_DSN`이 없을 때 | 차례로 `ErrScopePolicy`(`rereview -results` 안내) · 거절 · 관리 여부가 바뀐 항목만 결론을 잃음 · 확정하고 고정 기록이 남음. 활성화 기록이 없으면 `ErrNoActivePolicy`다. DSN이 없으면 파일의 정책으로 확정하고 고정 기록은 없다 | 결과 폴더 세션도 같은 활성 정책을 쓴다 |
| [IC-MG180](../inventory/cmd/pqcaton-decide/finalize_test.go) ✅ | 정책으로 걸러 적재한 이력을 두고 결과 폴더 세션을 확정 · 계획에 고른 항목 없이 · 정책 없이 적재한 뒤 · 다른 결과가 최신이 된 뒤 · 이력에 닿지 못할 때 · `PQCOTA_DSN` 없이 | 처음은 `ErrPlanEvidence`이고 `-scope-assets` 없이 적재하라고 안내한다. 닿지 못하면 `ErrUnreachable`이다. 나머지는 확정한다. 거절하면 계획을 쓰지 않는다 | pqcota가 받지 않을 계획을 확정하지 않는다 |
| [IC-MG181](../pkg/inventory/rulesetround/baseline_test.go) ✅ | 규칙 판과 정책이 함께 바뀐 결과 폴더 세션으로 활성 정책의 규칙 회차를 엶. 정책 기록이 없는 세션 | 앞은 열리고 결론이 모두 참고값으로 가며 전환 보고서가 두 정책을 적는다. 뒤는 기준선 회차로 보낸다 | 재검토도 새 회차도 되지 않는 세션이 없다 |
| [IC-MG182](../inventory/cmd/pqcaton-report/merged_test.go) ✅ | 결과 폴더 보고서를 `PQCATON_DSN` 없이 · 있고 활성화 기록이 없을 때 · 활성 정책이 있을 때 · 다른 파일을 주고 · 저장소에 닿지 못할 때 | 파일의 정책이며 활성화한 정책이 아니라고 적는다 · `ErrNoActivePolicy` · 활성화 번호와 승인자를 적는다 · `ErrPolicyFileDiffers` · 연결 정보 없는 오류다 | 어느 정책의 보고서인지 읽는 사람이 안다 |
| [IC-MG183](../inventory/cmd/pqcaton-decide/finalize_test.go) ✅ | acme의 결과 폴더 세션을 `-org` 없이 · 다른 조직을 명시해 `close`, 그 뒤 `scope-status`와 `delta`. v0.43.0까지 `-org` 없이 확정해 `local`로 남은 영수증과 원장. 이 기계를 스캔한 세션 | 고정 기록 · 영수증 · 판정 원장이 모두 acme다. 다른 조직(`local`도)을 명시하면 `ErrSessionOrg`이고 아무것도 쓰지 않는다. `local`로 남은 확정은 「이미 확정함」이고 `rereview`도 `ErrSessionFinalized`로 거절한다. `local` 원장은 `delta`가 거절하고 `-legacy-local-ledger`로 지정할 때만 견주며, 그 원장에 acme의 새 확정을 덧붙이는 것은 고정하기 전에 거절한다. 스캔한 세션은 적어 둔 조직을 쓴다 | 확정 하나의 기록이 두 조직에 나뉘지 않는다 |
| [IC-MG184](../inventory/cmd/pqcaton-decide/finalize_test.go) ✅ | 활성 정책으로 연 결과 폴더 세션을 `-o` 없이 `close` · `PQCATON_DSN` 없이 `close` · `rereview` · `new-round`(활성 정책과 같은 파일을 주고). 파일의 정책으로 연 세션을 `PQCATON_DSN`을 두고 `-o` 없이 `close`. 확정한 뒤 `PQCATON_DSN` 없이 다시 `close` | `-o`가 없으면 `ErrNeedOutput`이고 계획을 내지 않는다. `PQCATON_DSN`이 없으면 `ErrScopePolicy`이고 아무것도 쓰지 않는다. 이미 확정한 세션은 「이미 확정함」이다. 세션을 다시 그려도 정책의 출처가 남는다 | 활성 정책으로 한 확정에는 언제나 고정 기록이 있다 |
| [IC-MG185](../pkg/inventory/merge/workfolder_test.go) ✅ | 원천이 둘인 관측에서 원천 조회가 빈 목록 · 하나 · 둘을 낼 때의 작업 폴더 | 둘을 낼 때만 적재됨이다. 나머지는 원천 결과만 저장됨이고 항목이 미적재 근거로 나온다 | 상류의 정리와 겹쳐 덜 읽은 관측을 적재됨으로 보지 않는다 |
| [IC-MG186](../inventory/cmd/pqcaton-decide/restore_pg_test.go) ✅ | 실제 Postgres에서 표를 소유한 일반 롤로 `restore-history -dry-run`: 이력을 잃은 저장소 · 표 하나가 없는 저장소 · v0.43.0과 v0.41.0의 꼴인 저장소 | 표 · 열 · 제약 · 권한 · RLS 정책(oid까지) · 시퀀스 · 모든 행이 돌리기 전과 같다. 표가 없거나 옛 꼴이면 만들거나 바꾸지 않고 `prepare-store`를 안내하며 멈춘다. `-dry-run` 없이 돌리면 복원한다 | 미리 보기가 표를 만들거나 정책을 다시 걸지 않는다 |
| [IC-MG187](../inventory/cmd/pqcaton-decide/journey_test.go) ✅ | 여정의 「옛 기록 닫기」 SQL(두 언어) | `REVOKE`와 행 수 확인이 다루는 표가 이 판의 머지 표 전체와 같다 | 표를 더하고 안내를 두면 닫은 저장소에 계속 쓸 수 있다 |
| [IC-MG188](../inventory/cmd/pqcaton-decide/restore_pg_test.go) ✅ | `PQCATON_REQUIRE_RLS=1`과 슈퍼유저로 `prepare-store`: 빈 스키마 · 갖춘 저장소 · v0.43.0과 v0.41.0의 꼴. 이어서 일반 소유자로, 그리고 그 값을 빼고 | 거절하고, 표 · 정책 · 행이 돌리기 전과 같다. v0.43.0의 꼴은 일반 소유자가 그 값을 둔 채 전환하고, v0.41.0의 꼴은 슈퍼유저가 그 값을 뺀 한 번으로 전환한다 | 명령은 실패했는데 저장소는 바뀌어 있는 상태를 만들지 않는다 |
| [IC-MG189](../pkg/inventory/report/merged_test.go) ✅ | 같은 배포본의 JVM 결과 둘을 흡수한 머지 세션 · 같은 결과의 폴더 세션 · 보존 스냅샷의 위치를 찾지 못한 머지 | 머지 세션이 최근 결과의 provider 목록을 들고, 폴더 세션의 목록과 같다. 위치를 찾지 못하면 목록이 없다 | 머지로 판정해도 밀려날 provider를 추정할 수 있고, 짐작한 목록을 보이지 않는다 |
| [IC-MG190](../pkg/inventory/report/merged_test.go) ✅ | 한 통신을 사흘 동안 관측한 결과(고전만 → 고전과 PQC → PQC만)와 받은 쪽의 결과를 흡수한 머지, 두 적재 순서. 최근 결과에 둘 다 있는 머지. 최근 결과가 PQC를 봤지만 횟수를 적지 않은 머지. 최근 결과에 통신이 없는 머지 | 등급은 최근 결과의 협상만으로 정해 PQC다. 고전 협상은 누적 횟수와 마지막으로 본 때를 가지고 따로 남는다. 최근 횟수와 누적 횟수가 다른 칸이고 두 쪽을 더하지 않는다. 둘 다 있으면 섞인 고전이다. 횟수가 없어도 최근에 본 것은 봤다고 적고 지난 횟수를 따로 적는다. 통신이 없으면 등급이 없고 지난 협상만 남는다 | 전환을 마친 엣지가 지난 기록 때문에 고전으로 남지 않고, 지난 고전 협상도 사라지지 않는다 |

## 2. 구현 순서 (pure 먼저)

| # | 대상 | TC | 상태 |
|---|---|---|---|
| 1 | 3-상태 대조 + 리뷰 큐 + confidence | R1~3, Q1~3, C1 | ✅ |
| 2 | **리뷰-확정 상태기계** | F1~7 | ✅ pure |
| 3 | **확정 계획 + 핸드오프 관문**(finalized-only) | P1~5 | ✅ pure |
| 4 | UNOBSERVED×완전성 갭 연동 + evidence_strength confidence | R4, C2 | ✅ pure |
| 5 | **판정 영속화**(Decision 저장소, Postgres) + 델타 리뷰 | D1~5 | ✅ integration |
| 6 | 통신 엣지 reconciliation + 토폴로지 | E1~3 | 🔶 unit ✅ / 라이브 관측은 pqcota의 network collector |
| 7 | **대조의 조직 축**(엔진이 조직을 들고 섞인 입력을 끊음) | O1~5 | ✅ pure |
| 8 | **자산 스코프 거버넌스**(계층 상속·변경 승인·감사·제외분 재검토) | S1~7 | ✅ pure |
| 9 | **행 수준 보안**(핸들 격리가 우회돼도 DB가 막음) | L1~4 | ✅ integration |
| 10 | **명령 계층**(관문·잇기·집계가 명령에서 실제로 실행되는가) | S8~14, P6~7 | ✅ |
| 11 | **라이선스 관문**(카피레프트가 링크되면 빌드가 멈추는가) | X1~7 | ✅ |
| 12 | **리뷰 화면**(명령과 같은 파일·같은 관문) | U1~8 | ✅ |
| 13 | **화면 공용 패키지 + 선언 편집**(두 배포 형태가 같은 화면) | UI1~6, D9~16, U9~12 | ✅ |
| 14 | **여러 노드 대조 + 대조 화면**(계산은 하나, 글과 표가 같은 답) | R8~12, U13~15 | ✅ |
| 15 | **자산 스코프 화면**(명령과 같은 파일·같은 관문) | U16~18, UI7~8 | ✅ |
| 16 | **로컬 스캔의 정직성**(못 본 것을 「없다」로 내지 않음) | L5~8 | ✅ |
| 17 | **인벤토리 조회 화면**(찾아보는 자리이지 절차의 한 단계가 아니다) | UI24~25 | ✅ |
| 18 | **선언 화면을 적는 자리로**(노드마다 자산 · 제거 · 후보 · 접은 설명) | U10, U24, UI9, UI27, UI29~36 | ✅ |
| 19 | **관측과 선언의 이름을 잇는다 + 상류 v0.6.3**(CNG 자산 · 플랫폼 조치) | R14~16, D17~18, UI37~39, P3 | ✅ |
| 20 | **문체 관문**(한 번 없앤 말이 다시 들어오는가) | 상류 pqcota의 케이스. 이 리포는 설정만 | ✅ |
| 21 | **케이스 관문**(번호와 테스트가 실제로 대응하는가) | M1~9 | ✅ |

**핵심 인수 기준**: **IC-P4**(판정이 끝나지 않으면 계획을 넘기지 않는다. 반드시 거쳐야 하는 관문)와 **IC-F3~F5**(판정자 서명·전 필수 판정 없으면 확정 불가), 그리고 **IC-P8**(판정이 끝난 계획은 `IN_REVIEW`로 나가고 승인 칸은 상류가 채운다).

## 3. 데이터 모델 매핑 (구현 위치)

| TC 그룹 | 구현 위치 |
|---|---|
| 대조·큐·confidence | `pkg/inventory/reconcile/` |
| 상태기계·확정 계획·관문 | `pkg/inventory/decision/` |
| 판정 영속화 | `pkg/inventory/decision/` + pqcota-inventory `pkg/inventory/history`의 PgStore 패턴 |
| 엣지·토폴로지 | `pkg/inventory/reconcile/{edge,topology}.go` |
| Decision·FinalizedPlan 스키마 | pqcota `contracts/` (공개 스키마) |
