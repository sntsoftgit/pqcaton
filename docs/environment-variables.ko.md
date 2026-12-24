[English](environment-variables.md) · 한국어

# 환경 변수

[개요](../README.ko.md) · [운영자 안내서(v0.33.0)](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.ko.md) · [빌드](build.ko.md)

pqcaton이 읽는 환경 변수입니다. 운영자 안내서로 가는 링크는 화면이 이 리포에 있던 마지막 판(v0.33.0)의 것이고, 그 판의 화면 번호는
지금과 다릅니다(01 관측은 그 판의 03 관측입니다. 대응은 [판별 표](compatibility.ko.md)). 비밀값은 환경 변수(또는 아래에 적은 파일)로만 받고, 작업 폴더 · 처리 기록 · 로그 · 오류 문구 ·
화면에 적지 않습니다.

## 실행

| 변수 | 읽는 쪽 | 뜻 |
|---|---|---|
| `PQCOTA_DSN` | `pqcaton-decide`의 `restore-history`(이력에 씁니다. 적재할 수 있는 계정이 필요합니다), `baseline` · `absorb` · `exclude-observation` · `remove-item` · `reprocess`(있을 때만), 머지를 쓰는 `pqcaton-decide`(`open -merged` · `new-round -merged` · `rereview` · 머지 세션의 `close` · `delta -merged`), `pqcaton-report -merged`, 결과 폴더 세션의 `close` | pqcota 이력의 연결 정보입니다. 결과 폴더 세션의 `close`는 이 값이 있을 때만 계획의 근거가 이력에 있는지 확인합니다. 검토 화면(`pqcaton-ui`)도 이 변수를 읽습니다(화면 리포의 안내). 관측 실행부가 띄우는 관측 프로세스에는 넘기지 않습니다 |
| `PQCOTA_ORG` | `pqcota-ingest`(상류) | pqcota가 적재할 조직입니다. 판정 조직과 같아야 03의 대조가 그 적재를 찾습니다 |
| `PQCOTA_VERIFY_KEY` | `pqcota-ingest`(상류) | 수집기 결과를 확인할 공개 키입니다. `<수집기 ID>:<공개 키>`를 쉼표로 이은 결합 형식이고, 01이 신뢰하는 `verify.pub`의 값과 같게 줍니다. `-verify-keys`로 먼저 확인한 뒤 같은 값으로 적재합니다([운영자 안내서 6절](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.ko.md#6-하루-절차)). pqcaton은 이 변수를 읽지 않고 `verify.pub` 파일을 읽습니다 |
| `PQCOTA_AUTO_DDL` | 상류 쓰는 명령 | 적재 계정은 `0`으로 둡니다. 표를 소유하지 않은 계정이 이 값 없이 적재하면 스키마 문장을 돌리려다 실패합니다. 스키마는 `pqcota-inventory -init-schema`로 만듭니다([운영자 안내서 2절](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.ko.md#pqcota-준비)) |
| `PQCATON_DSN` | `pqcaton-decide`의 `prepare-store` · `activate-scope` · `absorb` · `reprocess` · `exclude-observation -confirm` · `cancel-exclusion` · `remove-item` · `cancel-removal` · `restore-history` · 활성 정책으로 하는 `close`(쓰기. `-dry-run`이 있는 명령에 그것을 주면 조회 전용), 나머지 `pqcaton-decide`와 `pqcaton-report`(조회 전용) | pqcaton 기록 저장소(머지 표 `pqcaton_merge_*`)의 연결 정보입니다. 이 값이 있으면 결과 폴더의 세션과 보고서도 여기 적힌 활성 정책을 씁니다. 쓰는 명령은 DDL 권한이 있으면 표를 만들고, 없으면 표 소유자가 돌릴 문장을 알리고 멈춥니다. 표만 갖추려면 `prepare-store`를 씁니다. 조회 전용으로 여는 명령은 표를 만들지 않습니다 |
| `PQCATON_SCOPE_ASSETS` | `pqcaton-report` | 자산 스코프 정책 파일입니다. `PQCATON_DSN`이 있으면 정책을 고르지 않고, 활성 정책(`pqcaton-decide activate-scope`, v0.44.0부터)과 같은지만 확인합니다. 없으면 결과 폴더의 보고서가 이 파일의 정책을 쓰고 그 사실을 적습니다 |
| `PQCATON_REQUIRE_RLS` | pqcaton 기록 저장소(`PQCATON_DSN`을 읽는 명령 전부, 조회 전용 포함)와 Postgres의 판정 원장 | `1`이면 행 수준 보안이 걸리지 않는 연결(슈퍼유저나 `BYPASSRLS` 롤)을 거절합니다. v0.44.1부터는 표를 만들거나 바꾸기 전에 거절합니다([설계 §2.2](developers.ko.md#22-행-수준-보안-db가-막는-한-겹)). **v0.41.0 이하의 기록 저장소를 전환하는 `prepare-store`에는 그런 롤이 필요하므로, 그 한 번만 이 값을 빼고 돌립니다**([여정](journey.ko.md)의 「v0.42.0으로 올릴 때」 · 「v0.44.0으로 올릴 때」) |
| `PQCATON_RUN` | 관측 실행부(`pkg/inventory/observerun`)가 붙임 | 실행부가 띄우는 관측 프로세스에 붙이는 표지입니다. 실행부는 이 표지로 자기 것임이 증명된 프로세스만 끝냅니다. 손으로 두지 않습니다 |
| `XDG_RUNTIME_DIR` | 관측 실행부(`pkg/inventory/observerun`, 01 관측) | 이 사용자만 들어갈 수 있는 폴더이면 관측마다 만드는 임시 서명 키(`pqcaton-keys-<실행 ID>`)를 그 아래에 둡니다. 아니면 시스템 임시 폴더(`TMPDIR`) 아래에 둡니다 |

**01 관측은 `ANSIBLE_*` 환경 변수를 물려주지 않습니다.** Ansible에는 실행마다 만든 설정 파일(`ANSIBLE_CONFIG`)과 허용한 변수(`PATH` ·
`HOME` · `USER` · `LOGNAME` · `LANG` · `LANGUAGE` · `LC_*` · `TZ` · `TMPDIR` · `SSH_AUTH_SOCK`, macOS의 `OBJC_DISABLE_INITIALIZE_FORK_SAFETY`)만 넘깁니다([운영자 안내서 2절](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.ko.md#03이-쓰는-ansible-설정)).
서명 키는 환경 변수로 넘기지 않습니다.

01의 수집기 서명 키도 환경 변수가 아니라 파일입니다(`collector-keys/<ID>.key` · `verify.pub`. 자리는 실행부를 부르는 쪽이 정합니다).
내용은 `pqcota-keygen -collector <ID>`의 출력입니다. 수집기는 `PQCOTA_SIGN_KEY`를 읽지만, 01은 그 값을 노드 수집기의 표준 입력으로 넘기고
부르는 쪽 환경에는 두지 않습니다.

## 데모와 검증

| 변수 | 읽는 쪽 | 뜻 |
|---|---|---|
| `PQCOTA_DIR` | 데모 스크립트 | 상류 `pqcota` 체크아웃입니다(`go.mod`가 고정한 판으로 다섯 리포를 나란히) |
| `PQCATON_BIN_DIR` | 데모 스크립트 | Go로 빌드하는 대신 쓸, 미리 빌드한 리눅스 바이너리입니다 |
| `PQCATON_E2E_TRACE` | `demo/scripts/extend.sh` | `1`이면 되짚기 사슬을 재는 전용 픽스처로 돌립니다 |
| `PQCOTA_TEST_DSN` | 시험 | Postgres가 필요한 시험이 쓰는 DB입니다. 없으면 그 시험은 건너뜁니다 |
