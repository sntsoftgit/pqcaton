#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
# SPDX-License-Identifier: BUSL-1.1
#  확장 — 실행 중인 pqcota 디스커버리 데모에 3-상태 대조 + 거버넌스 토폴로지를 얹고,
#  판정한 계획을 **상류의 승인 → 생성 → 적용 → 되돌림까지** 실제로 돌린다.
# 전제: pqcota/demo/scripts/{up,demo}.sh로 환경이 떠 있고 디스커버리(/work/results)가 끝난 상태.
#       빌드 기계에 Go와 python3. pqcota v0.5.0부터 모듈 경로가 리포 주소와 같아 `go build`가
#       계약을 스스로 받아온다 — 형제 체크아웃도 gen 생성도 필요 없다.
#       Go가 없는 호스트에서는 미리 빌드한 둘을 PQCATON_BIN_DIR로 준다(pqcaton-report · pqcaton-decide).
#
# 판정과 실행 승인은 다른 단계다. pqcaton-decide close가 내는 계획은 IN_REVIEW이고 승인 칸이
# 비어 있다. 상류의 pqcota-approve가 FINALIZED로 올리며 서명해야 생성기가 받는다. 그 사이가
# 끊겨 있으면 여기서 드러나야 한다 — v0.16.0은 close에서 이미 끊겨 있었는데 아무도 돌리지 않아
# 몰랐다(조치 종류를 고르지 않은 항목이 확정을 막게 됐는데, 이 스크립트는 고르지 않았다).
set -euo pipefail
DEMO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"   # pqcaton/demo

# 기대 산출물을 쓰는 자리. **픽스처로 돌릴 때는 여기에 쓰지 않는다.** 픽스처는 선언에서 자산을
# 빼고 노드 하나를 별칭으로 바꾸므로, 그 결과를 기본 데모의 「예상 결과」로 올리면 공개 산출물에
# 토폴로지에 없는 노드 이름이 들어가고, 읽는 사람은 그것이 기본 실행의 결과라고 믿는다.
SAMPLE_DIR="$DEMO_DIR/expected-output"
if [ -n "${PQCATON_E2E_TRACE:-}" ]; then
  SAMPLE_DIR="$(mktemp -d)/expected-output"
  mkdir -p "$SAMPLE_DIR"
fi
REPO_DIR="$(cd "$DEMO_DIR/.." && pwd)"                        # pqcaton

# pqcota 리포를 찾는다 - 없으면 무엇을 어떻게 주라는지 알리고 멈춘다.
PQCOTA_DIR="${PQCOTA_DIR:-$REPO_DIR/../pqcota}"
TOPO="$PQCOTA_DIR/demo/topology/topology.yaml"
[ -f "$TOPO" ] || TOPO="$PQCOTA_DIR/demo/topology/topology.example.yaml"
if [ ! -f "$TOPO" ]; then
  echo "❌ pqcota repo not found: $PQCOTA_DIR"
  echo "   The declaration is generated from its demo/topology/topology.yaml, so it cannot drift from the environment."
  echo "   PQCOTA_DIR=/path/to/pqcota ./demo/scripts/extend.sh"
  exit 1
fi

docker inspect pqcota-ctl >/dev/null 2>&1 || { echo "❌ no pqcota-ctl — run pqcota/demo/scripts/{up,demo}.sh first"; exit 1; }
docker exec pqcota-ctl bash -lc 'ls /work/results/*.json >/dev/null 2>&1' || { echo "❌ no collected results — run pqcota/demo/scripts/demo.sh first"; exit 1; }

# ── pqcota 이력의 세 역할(운영자 안내서 9절 「기존 이력을 세 역할로 옮기기」) ─────────────────────────────────────────
# 상류 데모는 슈퍼유저(postgres)로 적재해 그 계정이 표를 소유한다. 운영 배치는 셋으로 나눈다: 스키마를 만들고 표를 소유하는
# 역할(pqcota_schema), 적재 · 생성 기록을 쓰는 역할(pqcota_ingest, PQCOTA_AUTO_DDL=0), 화면이 읽는 역할(pqcaton_ui, SELECT만).
# 데모도 그 모양으로 돌아야 화면 · 명령이 읽기 권한만으로 서는지, 적재가 표를 소유하지 않고도 되는지가 드러난다. 그래서 상류 데모가
# 만든 이력을 기존 설치로 보고 안내서의 전환 절차를 그대로 밟는다. postgres는 여기서 관리자 계정 자리만 맡는다.
# 비밀번호는 실행마다 새로 뽑아 pqcota-ctl의 ~/.pgpass(0600)에만 두고, 역할에는 psql 표준 입력으로 건넨다. 연결 정보(DSN)에는
# 비밀이 없다. 다시 돌려도 된다(있는 역할은 두고 비밀번호만 바꾼다).
SCHEMA_DSN="postgres://pqcota_schema@pqcota-demo-pg:5432/pqcota"
INGEST_DSN="postgres://pqcota_ingest@pqcota-demo-pg:5432/pqcota"
UI_DSN="postgres://pqcaton_ui@pqcota-demo-pg:5432/pqcota"
# pqcaton 기록 저장소(PQCATON_DSN)는 pqcota 이력과 다른 데이터베이스다. 활성 정책과 확정 기록이 여기 있다. 표는 소유자가
# pqcaton-decide prepare-store로 만들고, 명령은 읽기와 추가만 되는 역할로 돈다.
RECORD_OWNER_DSN="postgres://pqcaton_owner@pqcota-demo-pg:5432/pqcaton"
RECORD_DSN="postgres://pqcaton_app@pqcota-demo-pg:5432/pqcaton"
pgadmin() { docker exec -i pqcota-demo-pg psql -q -X -v ON_ERROR_STOP=1 -U postgres -d "$1" "${@:2}"; }
echo "▶ 0/8 pqcota history: three roles (schema owner · ingest · screen), moving the demo's history as an existing install…"
docker exec pqcota-ctl bash -c 'umask 077; for r in pqcota_schema pqcota_ingest pqcaton_ui; do
  echo "pqcota-demo-pg:5432:pqcota:$r:$(python3 -c "import secrets; print(secrets.token_hex(24))")"; done > ~/.pgpass
  for r in pqcaton_owner pqcaton_app; do
  echo "pqcota-demo-pg:5432:pqcaton:$r:$(python3 -c "import secrets; print(secrets.token_hex(24))")"; done >> ~/.pgpass'
pgadmin postgres <<'SQL'
SELECT format('CREATE ROLE %I LOGIN', r) FROM unnest(ARRAY['pqcota_schema', 'pqcota_ingest', 'pqcaton_ui', 'pqcaton_owner', 'pqcaton_app']) r
  WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) \gexec
REVOKE ALL ON DATABASE pqcota FROM PUBLIC;
GRANT CONNECT ON DATABASE pqcota TO pqcota_schema, pqcota_ingest, pqcaton_ui;
SELECT 'CREATE DATABASE pqcaton OWNER pqcaton_owner' WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'pqcaton') \gexec
REVOKE ALL ON DATABASE pqcaton FROM PUBLIC;
GRANT CONNECT ON DATABASE pqcaton TO pqcaton_app;
SQL
docker exec -i pqcota-ctl sh -c 'awk -F: -f /dev/stdin ~/.pgpass' <<'AWK' | pgadmin postgres
{ printf "ALTER ROLE %s PASSWORD '%s';\n", $4, $5 }
AWK
echo "   roles: pqcota_schema · pqcota_ingest · pqcaton_ui, and pqcaton_owner · pqcaton_app for the pqcaton record store (passwords only in pqcota-ctl:~/.pgpass, 0600)"
# 소유자를 옮기고 권한을 준다(안내서 9절 2 · 3과 같은 문장).
pgadmin pqcota <<'SQL'
GRANT USAGE, CREATE ON SCHEMA public TO pqcota_schema;
SELECT format('ALTER TABLE %I OWNER TO pqcota_schema', tablename) FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'pqcota\_%' \gexec
GRANT USAGE ON SCHEMA public TO pqcota_ingest, pqcaton_ui;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO pqcota_ingest;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO pqcota_ingest;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO pqcaton_ui;
ALTER DEFAULT PRIVILEGES FOR ROLE pqcota_schema IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO pqcota_ingest;
ALTER DEFAULT PRIVILEGES FOR ROLE pqcota_schema IN SCHEMA public GRANT USAGE ON SEQUENCES TO pqcota_ingest;
ALTER DEFAULT PRIVILEGES FOR ROLE pqcota_schema IN SCHEMA public GRANT SELECT ON TABLES TO pqcaton_ui;
SQL
# 스키마는 스키마 역할만 만든다(안내서 9절 4). 이력과 생성 기록 둘 다다(7/8의 pqcota-provision --dsn이 기록을 쓴다).
docker exec -e PQCOTA_DSN="$SCHEMA_DSN" pqcota-ctl pqcota-inventory -init-schema 2>&1 | sed 's/^/   pqcota-inventory -init-schema (pqcota_schema): /'
docker exec -e PQCOTA_DSN="$SCHEMA_DSN" pqcota-ctl pqcota-records -init-schema 2>&1 | sed 's/^/   pqcota-records -init-schema (pqcota_schema): /'
# 나눈 대로인지 값으로 본다: 표는 모두 스키마 역할의 것이고, 적재 역할은 스키마에 표를 만들 수 없으며, 화면 역할은 어느 표에도
# 쓸 수 없다. 그리고 적재 역할이 PQCOTA_AUTO_DDL=0 없이 적재하면 거절된다(안내서 9절 4의 설명).
ROLECHECK="$(pgadmin pqcota -tA <<'SQL'
SELECT 'tables not owned by pqcota_schema: ' || count(*) FILTER (WHERE tableowner <> 'pqcota_schema') || ' of ' || count(*)
  FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'pqcota\_%';
SELECT 'pqcota_ingest may create in schema public: ' || has_schema_privilege('pqcota_ingest', 'public', 'CREATE');
SELECT 'tables pqcaton_ui may write: ' || count(*) FILTER (WHERE has_table_privilege('pqcaton_ui', format('%I', tablename), 'INSERT,UPDATE,DELETE,TRUNCATE'))
  || ' · tables it may read: ' || count(*) FILTER (WHERE has_table_privilege('pqcaton_ui', format('%I', tablename), 'SELECT')) || ' of ' || count(*)
  FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'pqcota\_%';
SQL
)"
echo "$ROLECHECK" | sed 's/^/   /'
grep -q '^tables not owned by pqcota_schema: 0 of ' <<<"$ROLECHECK" || { echo "❌ a pqcota table is not owned by pqcota_schema"; exit 1; }
grep -q '^pqcota_ingest may create in schema public: false$' <<<"$ROLECHECK" || { echo "❌ pqcota_ingest may create tables"; exit 1; }
grep -Eq '^tables pqcaton_ui may write: 0 · tables it may read: ([0-9]+) of \1$' <<<"$ROLECHECK" || { echo "❌ pqcaton_ui may write a table, or may not read every table"; exit 1; }
if NODDL="$(docker exec -e PQCOTA_DSN="$INGEST_DSN" -e PQCOTA_ORG=pqcaton-roles-check pqcota-ctl pqcota-ingest /work/results 2>&1)"; then
  echo "❌ pqcota_ingest ingested without PQCOTA_AUTO_DDL=0 although it owns no table"; exit 1
fi
grep -q 'permission denied for schema public' <<<"$NODDL" || { echo "$NODDL" | tail -3; echo "❌ the ingest without PQCOTA_AUTO_DDL=0 failed for another reason"; exit 1; }
echo "   pqcota_ingest without PQCOTA_AUTO_DDL=0: refused (permission denied for schema public); every load below runs with PQCOTA_AUTO_DDL=0"

echo "▶ 1/8  build (pqcaton-report · pqcaton-decide)…"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
# 픽스처가 고른 별칭을 bash로 넘기는 자리. TMP와 함께 지워진다.
export PQCATON_E2E_ALIAS_FILE="$TMP/e2e-alias"
ALIAS_FILE="$PQCATON_E2E_ALIAS_FILE"
if [ -n "${PQCATON_BIN_DIR:-}" ]; then
  echo "   using prebuilt binaries from $PQCATON_BIN_DIR"
  cp "$PQCATON_BIN_DIR/pqcaton-report" "$PQCATON_BIN_DIR/pqcaton-decide" "$TMP/"
else
  # **컨테이너용으로 빌드한다.** 둘은 호스트가 아니라 pqcota-ctl 안에서 돈다. 호스트의 기본값으로
  # 빌드하면 macOS에서 darwin 바이너리가 나와 3/8에서 「Exec format error」로 멈춘다(Linux 호스트에서만
  # 돌려 보던 동안 드러나지 않았다). 아키텍처도 호스트가 아니라 컨테이너에 묻는다.
  case "$(docker exec pqcota-ctl uname -m)" in
    x86_64|amd64)  CTL_ARCH=amd64 ;;
    aarch64|arm64) CTL_ARCH=arm64 ;;
    *) echo "❌ unsupported pqcota-ctl architecture: $(docker exec pqcota-ctl uname -m)"; exit 1 ;;
  esac
  echo "   target: linux/$CTL_ARCH (pqcota-ctl)"
  ( cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH=$CTL_ARCH go build -o "$TMP/pqcaton-report" ./inventory/cmd/pqcaton-report )
  ( cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH=$CTL_ARCH go build -o "$TMP/pqcaton-decide" ./inventory/cmd/pqcaton-decide )
fi
docker cp "$TMP/pqcaton-report" pqcota-ctl:/usr/local/bin/pqcaton-report
docker cp "$TMP/pqcaton-decide" pqcota-ctl:/usr/local/bin/pqcaton-decide
# 미리 빌드한 둘(PQCATON_BIN_DIR)도 컨테이너에서 실행되는지 여기서 본다. 셸을 거쳐 실행해야
# 실행할 수 없는 파일이 126으로 나온다(docker exec로 바로 부르면 Docker 판에 따라 255가 나온다).
# 인자 없이 부르면 둘 다 사용법을 찍고 2로 끝나며 아무것도 쓰지 않는다.
for b in pqcaton-report pqcaton-decide; do
  rc=0; docker exec pqcota-ctl bash -c "/usr/local/bin/$b >/dev/null 2>&1" || rc=$?
  if [ "$rc" -eq 126 ] || [ "$rc" -eq 127 ] || [ "$rc" -eq 255 ]; then
    echo "❌ $b does not run inside pqcota-ctl (exit $rc) — it must be a linux/$(docker exec pqcota-ctl uname -m) binary"
    exit 1
  fi
done

echo "▶ 2/8 generate the declaration (topology.yaml -> declaration) and inject node↔IP…"
echo "   topology: $TOPO"
# **선언을 환경에서 끌어온다.** 노드 이름을 우리 파일에 적어 두면 상류가 토폴로지를 고칠 때
# 표시 없이 어긋난다. 규칙(무엇을 선언하고 무엇을 일부러 뺄지)은 declare.py에 있다.
DECL="$TMP/declaration.json"
python3 "$DEMO_DIR/scripts/declare.py" "$TOPO" > "$TMP/declaration.gen.json"
docker exec pqcota-ctl bash -lc 'cat /work/nodes.json' > "$TMP/nodes.json"
python3 - "$TMP/declaration.gen.json" "$TMP/nodes.json" "$DECL" <<'PYIN'
import json, os, sys
decl  = json.load(open(sys.argv[1]))
nodes = json.load(open(sys.argv[2]))
decl["nodes"] = nodes
# PQCATON_E2E_TRACE — **되짚기 사슬을 재는 전용 픽스처다. 데모 서사가 아니다.**
#
# 선언에서 자산을 전부 빼면, 정책이 관리 대상으로 남긴 관측이 모두 UNDECLARED(그림자 자산)가 되어
# 리뷰 큐에 오르고 계획 칸을 든다. 그래야 **pqcaton이 만든 계획으로** 승인 → 생성 → 레코드 →
# 실제 스냅샷 id까지 한 바퀴를 돌 수 있다.
#
# 데모의 선언을 왜곡해 없는 자산을 지어내지 않는다. 빼기만 한다 — 빼면 관측된 것이 그대로 그림자가
# 되고, 그것은 실제로 있을 수 있는 상태다(선언을 아직 안 적은 조직).
if os.environ.get("PQCATON_E2E_TRACE"):
    decl["assets"] = []
    print("   [e2e fixture] declared assets cleared: every managed observation becomes UNDECLARED so the plan has something to carry")
    # **별칭 노드**(D9). 선언이 부르는 이름과 관측(봉투)이 부르는 이름이 다른 구성이다. 실제로
    # 흔하다 - collector는 호스트명이나 자기가 붙인 id로 보내고, CMDB는 자기 이름을 쓴다.
    # 그 둘이 다르면 조치는 선언 이름을 겨누고 스냅샷은 봉투 이름으로 저장돼 있어야 한다.
    orig = os.environ.get("PQCATON_E2E_ALIAS_NODE", "pay-db")
    if orig in decl.get("scope", []):
        alias = orig + "-cmdb"
        decl["scope"] = [alias if n == orig else n for n in decl["scope"]]
        for n in decl["nodes"]:
            if n["name"] == orig:
                n["name"] = alias
                n["observed_as"] = sorted(set(n.get("observed_as", []) + [orig]))
        for e in decl.get("edges", []):
            for k in ("src", "dst"):
                if e.get(k) == orig:
                    e[k] = alias
        open(os.environ["PQCATON_E2E_ALIAS_FILE"], "w").write("%s %s\n" % (alias, orig))
        print("   [e2e fixture] node %s is declared as %s and linked by observed_as" % (orig, alias))
known   = {n["name"] for n in decl["nodes"]}  # 픽스처가 이름을 바꿨으면 바뀐 이름으로 본다
missing = [n for n in decl.get("scope", []) if n not in known]
if missing:
    # 토폴로지에서 만든 선언인데 실행 중 환경과 다르다 - 파서가 어긋났거나, up.sh를 돌린
    # 뒤에 topology.yaml을 고쳤다는 뜻이다. 어느 쪽이든 그대로 두면 결과가 거짓이 된다.
    sys.exit("❌ 선언의 노드가 이 환경에 없다: %s\n   환경의 노드: %s\n"
             "   topology.yaml 을 고쳤다면 up.sh 부터 다시 돌리라." % (missing, sorted(known)))
json.dump(decl, open(sys.argv[3], "w"), ensure_ascii=False, indent=2)
print("   " + " · ".join("%s=%s" % (n["name"], ",".join(n["ips"])) for n in nodes))
PYIN
docker cp "$DECL" pqcota-ctl:/work/declaration.json

# 별칭으로 적용하려면 인벤토리가 그 이름을 알아야 한다. 원래 호스트의 줄을 이름만 바꿔 더한다 -
# 현실에서 CMDB 이름을 인벤토리가 실제 주소로 잇는 것과 같은 일이다.
#
# **전달 파일은 이 실행의 임시 디렉터리에 둔다.** 고정 경로에 두면 실패한 픽스처 실행이 남긴
# 파일을 다음 기본 실행이 읽어, 픽스처를 켜지도 않았는데 별칭이 섞인다. 그리고 **픽스처를 켠
# 실행에서만 읽는다** - 조건 둘을 다 걸어야 한쪽이 틀려도 기본 실행이 오염되지 않는다.
if [ -n "${PQCATON_E2E_TRACE:-}" ] && [ -f "$ALIAS_FILE" ]; then
  read -r E2E_ALIAS E2E_ORIG < "$ALIAS_FILE"
  docker exec pqcota-ctl bash -lc "grep -q '^$E2E_ALIAS ' /work/ansible/targets.ini || sed -n 's/^$E2E_ORIG /$E2E_ALIAS /p' /work/ansible/targets.ini >> /work/ansible/targets.ini"
  docker exec pqcota-ctl bash -lc "grep -c '^$E2E_ALIAS ' /work/ansible/targets.ini" >/dev/null \
    || { echo "❌ could not add the alias $E2E_ALIAS to the inventory"; exit 1; }
  echo "   [e2e fixture] inventory now maps $E2E_ALIAS to the same host as $E2E_ORIG"
fi

echo "▶ 3/8 inventory reconciliation + governance topology (pqcaton-report)…"
# **콘솔 출력을 기대 파일로 그대로 갖고 온다.** 손으로 한 번 만들어 두면 그 순간부터
# 어긋난다 - 실제로 그렇게 낡아 있었고, 명령의 출력이 영어가 된 날에도 한국어인 채
# 남아 있었다. 스크립트가 뜨면 어긋날 수가 없다.
# **자산 스코프 정책은 읽을 때 적용한다(v0.44.0).** 적재에는 정책을 주지 않고, 정책은 pqcaton 기록 저장소의 활성 정책 하나다. 보고서 ·
# 세션 · 확정이 모두 그것을 읽으므로 아래 명령 어디에도 정책 파일을 주지 않는다. pqcota 데모가 쓴 정책 파일을 처음 한 번 채택한다.
JUDGE_ORG=demo-corp
SCOPE=/work/scope-assets.csv
docker exec pqcota-ctl bash -lc "test -f $SCOPE" || { echo "❌ $SCOPE not in pqcota-ctl — pqcota/demo/scripts/demo.sh writes it"; exit 1; }
docker exec -e PQCATON_DSN="$RECORD_OWNER_DSN" pqcota-ctl bash -lc "pqcaton-decide prepare-store -org $JUDGE_ORG" 2>&1 | sed 's/^/   prepare-store (pqcaton_owner): /'
# 권한은 표 이름을 밝혀 준다. 머지 표에는 읽기와 추가만 필요하다.
pgadmin pqcaton <<'SQL'
GRANT USAGE ON SCHEMA public TO pqcaton_app;
SELECT format('GRANT SELECT, INSERT ON %I TO pqcaton_app', tablename) FROM pg_tables
  WHERE schemaname = 'public' AND tablename LIKE 'pqcaton\_merge\_%' \gexec
SELECT format('GRANT USAGE ON SEQUENCE %I TO pqcaton_app', sequencename) FROM pg_sequences
  WHERE schemaname = 'public' AND sequencename LIKE 'pqcaton\_merge\_%' \gexec
SQL
# 채택은 처음 한 번이다. 데모를 띄워 둔 채 다른 정책을 활성화했으면 그 정책으로 다시 돈다.
ACTIVE="$(docker exec -e PQCATON_DSN="$RECORD_DSN" pqcota-ctl bash -lc "pqcaton-decide scope-status -org $JUDGE_ORG")"
if grep -qx 'activation none' <<<"$ACTIVE"; then
  docker exec -e PQCATON_DSN="$RECORD_DSN" pqcota-ctl bash -lc "pqcaton-decide activate-scope -adopt $SCOPE -operator demo-operator -org $JUDGE_ORG" 2>&1 | sed 's/^/   activate-scope (pqcaton_app): /'
else
  echo "   the active policy recorded before stays: $(sed -n 's/^activation /activation /p; s/^active //p' <<<"$ACTIVE" | paste -sd' ' -)"
fi
# **기대 산출물은 기본 정책으로 돈 결과만 받는다.** 픽스처와 같은 까닭이다: 다른 정책의 결과를 여기에 쓰면 읽는 사람이 기본 실행의 결과로
# 읽는다. 기본은 데모가 채택한 첫 활성화 그대로다. 같은 정책으로 되돌려 활성화한 것도 보고서의 활성화 번호와 승인자가 달라 여기 들지 않는다.
ACTIVE="$(docker exec -e PQCATON_DSN="$RECORD_DSN" pqcota-ctl bash -lc "pqcaton-decide scope-status -org $JUDGE_ORG")"
SCOPE_SHA="$(docker exec pqcota-ctl sha256sum "$SCOPE" | cut -d' ' -f1)"
if [ "$(grep -E '^(activation|file|approver) ' <<<"$ACTIVE")" != "$(printf 'activation 1\nfile %s\napprover demo-operator' "$SCOPE_SHA")" ]; then
  if [ "$SAMPLE_DIR" = "$DEMO_DIR/expected-output" ]; then
    SAMPLE_DIR="$(mktemp -d)/expected-output"
    mkdir -p "$SAMPLE_DIR"
  fi
  echo "   not the policy the demo adopts: the results go to $SAMPLE_DIR, and demo/expected-output is left alone"
fi
docker exec -e PQCATON_DSN="$RECORD_DSN" pqcota-ctl bash -lc 'pqcaton-report /work/results /work/declaration.json /work/topology-governance.dot' \
  | tee "$TMP/report.txt"
# 끝까지 돈 출력만 기대 파일로 옮긴다. tee로 바로 쓰면 명령이 실패해도 기대 파일이 먼저 비워진다.
cp "$TMP/report.txt" "$SAMPLE_DIR/report.txt"
# **판정 조직(demo-corp)의 pqcota 이력에 같은 결과를 정책 없이 적재한다.** 상류 데모(demo.sh)는 기본 조직에, 정책으로 걸러 적재했다.
# 계획의 근거는 정책 없이 적재한 스냅샷을 가리키므로 그 이력에는 없다. 아래 확정의 근거 확인과 7/8의 생성은 모두 판정 조직의 이력을
# 본다. 정책을 바꿔도 다시 적재하지 않는다.
docker exec -e PQCOTA_DSN="$INGEST_DSN" -e PQCOTA_AUTO_DDL=0 -e PQCOTA_ORG="$JUDGE_ORG" pqcota-ctl bash -lc "pqcota-ingest /work/results" >/dev/null \
  || { echo "❌ could not load the results into the pqcota history of $JUDGE_ORG"; exit 1; }
echo "   loaded the same results without a policy into the pqcota history of the judgment organization ($JUDGE_ORG) as pqcota_ingest"

echo "▶ 4/8 judgment → judged plan, IN_REVIEW (pqcaton-decide)…"
# **대조에서 멈추지 않는다.** 여기까지만 돌리면 「관측을 판정으로 잇는다」가 데모에서
# 증명되지 않는다 - 실제로 그 구간이 v0.9.0 전까지 끊겨 있었고, 데모가 대조에서 멈춰서
# 아무도 몰랐다.
docker exec -e PQCATON_DSN="$RECORD_DSN" pqcota-ctl bash -lc \
  "pqcaton-decide open /work/declaration.json -results /work/results -org $JUDGE_ORG > /work/session.json"
# 사람이 하는 자리를 데모에서는 정책 단위 일괄 판정으로 대신한다. **확정은 사람이 한다**는
# 원칙은 그대로다 - 여기서는 그 사람 역할을 스크립트가 맡는다.
# 화면에서 사람이 고르는 것을 여기서 대신 고른다. 결론만이 아니라 **조치 종류 · 목표 알고리즘 ·
# 위임 수준**까지다 — 비면 확정이 막힌다(v0.16.0).
#
# **실제로 관측된 자산**(CONFIRMED·UNDECLARED)만 계획에 넣는다. 조치는 있는 것을 바꾸는 일이다.
# UNOBSERVED는 「없다」가 아니라 「못 봤다」라(§2.6) 조치 대상이 아니다 — 재수집이 먼저다. 그리고
# 여기 드는 자산은 정책이 관리 대상으로 남긴 것이다. 그 근거가 이력에 실제로 있는지는 아래 close가 확인한다.
#
# **자동통과 항목도 계획에 넣는다**(v0.18.0). 선언과 맞고 확인된 자산이야말로 조치 대상이다 —
# 「사람이 볼 필요가 없다」는 「바꿀 필요가 없다」가 아니다. 판정 칸은 없고 계획 칸만 채운다. 전에는
# 자동통과가 식별자 목록이라 계획에 들 자리가 없어, 현실적인 선언에서는 계획이 비었다.
# 제외 전용(EXCLUDED_BY_POLICY)은 큐에도 후보에도 없다 — 관리하지 않기로 한 자산에 조치를 세우지 않는다.
docker exec pqcota-ctl bash -lc 'python3 - <<PY
import json
s = json.load(open("/work/session.json"))
s["reviewer"], s["signature"] = "데모 판정자", "demo-judged"
for k in s["policy_decisions"]:
    s["policy_decisions"][k] = "PQC 라이브러리로 교체한다"
# **JCA 자산은 관측과 판정만 하고 계획에 넣지 않는다.** JCA의 설정 변경은 하이브리드 그룹을 켜지 못한다(JDK의 TLS는 java.security의
# 그룹 설정을 읽지 않는다). 같은 노드의 하이브리드 연결은 JVM이 아니라 상류 데모의 Go 프로그램(pqc-echo)의 것이라, 이 관측으로는
# JVM에 무엇이 필요한지 정할 수 없다. 계획에 없다는 것만 남으면 전환이 끝난 것으로 읽히므로 사유를 결론에 적는다.
JCA_REASON = "이 JVM에 필요한 조치를 정할 근거가 부족해 계획에 넣지 않는다. 전환이 끝났다는 뜻이 아니다"
def pick(it):
    if it.get("runtime") == "jca":
        it["conclusion"], it["include_in_plan"] = JCA_REASON, False
        print("   %s: judged, not planned - nothing observed shows what this JVM needs, and that does not mean it is migrated" % it["id"])
        return 0
    it["include_in_plan"] = True
    it["remediation_kind"] = "REMEDIATION_KIND_CONFIG_ONLY"
    it["target_algorithm"] = "ML-KEM (FIPS 203)"
    it["deploy_level"] = "L2"
    it["rollback_note"] = "remove the staged config fragment"
    # 설치가 둘 이상이면 한 조치가 그 전부에 간다는 확인이 있어야 확정된다(IC-P21). 사람이 화면에서 하는 확인을
    # 여기서 대신한다. 목록은 review.Installations와 같은 꼴이다: 경로(모르면 「finding:」 + finding id), 정렬.
    # 원천 노드는 설치가 아니다 - 같은 경로를 원천 이름 둘이 봤으면 설치 하나다.
    ins = sorted({s.get("path") or "finding:" + s["finding_id"] for s in it.get("evidence_sources") or []})
    if len(ins) > 1:
        it["installations_confirmed"] = ins
    return 1
n = m = 0
for it in s["items"]:
    if it["state"] not in ("CONFIRMED", "UNDECLARED") or it.get("managed") == "EXCLUDED_BY_POLICY":
        continue
    n += pick(it)
for it in s.get("autopass_candidates") or []:
    if not isinstance(it, dict):
        continue  # an older session lists ids only; those cannot be planned
    m += pick(it)
json.dump(s, open("/work/session.json", "w"), ensure_ascii=False, indent=2)
print("   %d reviewed + %d auto-passed asset(s) go into the plan · session %s" % (n, m, s.get("session_id", "?")))
PY'
# close는 활성 정책이 세션의 것과 같은지 다시 보고, PQCOTA_DSN이 있으면 계획에 고른 항목의 근거가 판정 조직의 이력에 있는지도 본다.
# 확정한 정책 · 항목 · 근거는 기록 저장소에 남는다.
docker exec -e PQCATON_DSN="$RECORD_DSN" -e PQCOTA_DSN="$UI_DSN" pqcota-ctl bash -lc \
  "pqcaton-decide close /work/session.json -org $JUDGE_ORG -judgments /work/judgments.jsonl -o /work/plan.json"
# **계획이 비었는데 성공으로 끝나지 않게 한다.** 데모가 채택한 정책 그대로면 pay-db의 OpenSSL 조치가 계획에 있어야 하고, 근거 추적
# 픽스처는 정책과 상관없이 조치가 있어야 한다. 없으면 관측 · 자동통과 · 별칭 가운데 하나가 끊긴 것이고, 여기서 멈추지 않으면 배치와
# 되돌림의 검사까지 가지 않는다. 정책을 바꾼 실행에서만 빈 계획을 받는다(아래). 기대 산출물을 덮어쓰기 전에 본다.
# pay-db가 없는 토폴로지로 바꿔 띄웠으면 조치가 하나라도 있는지만 본다.
if grep -qx "file $SCOPE_SHA" <<<"$ACTIVE"; then DEMO_POLICY=1; else DEMO_POLICY=; fi
if [ -n "$DEMO_POLICY" ] || [ -n "${PQCATON_E2E_TRACE:-}" ]; then
  EXPECT_NODE=pay-db
  if [ "${E2E_ORIG:-}" = pay-db ]; then EXPECT_NODE="$E2E_ALIAS"; fi
  docker exec -i pqcota-ctl python3 - "$DEMO_POLICY" "$EXPECT_NODE" <<'PYPLAN'
import json, sys
demo_policy, node = sys.argv[1:]
acts = json.load(open("/work/plan.json")).get("actions") or []
if not acts:
    sys.exit("❌ the judged plan has no action, although this run must have one: an observation, an auto-passed item or a node name was lost on the way")
if demo_policy and node in json.load(open("/work/declaration.json"))["scope"] and \
        not any(a.get("targetNodeId") == node and a.get("cryptoRuntime") == "CRYPTO_RUNTIME_OPENSSL" for a in acts):
    sys.exit("❌ the judged plan has no OpenSSL action for %s, although the demo policy keeps it managed" % node)
PYPLAN
fi
docker cp pqcota-ctl:/work/plan.json "$SAMPLE_DIR/plan.json" 2>/dev/null || true
# **공백과 세션 id를 고른다.** protojson은 콜론 뒤 공백을 일부러 흔들고, 계획 id에는 실행마다
# 새로 뽑는 세션 UUID가 들어 있다. 그대로 두면 데모를 돌릴 때마다 기대 파일이 더러워져
# **진짜 달라진 날을 알아볼 수 없다.** 세션 id는 자리만 보이면 되므로 고정값으로 바꾼다 -
# 실제 실행의 id는 콘솔과 판정 원장에 남는다.
# **근거의 스냅샷 지문도 고정값으로 바꾼다.** 상류 v0.18.0부터 netcap은 받은 연결도 기록하는데, 상류 데모는 연결을 여는
# 노드에서만 캡처와 트래픽의 순서를 맞춘다. 받는 노드가 그 연결을 보는지는 실행마다 달라서, 받는 노드의 스냅샷 지문이
# 돌릴 때마다 바뀐다. 실제 지문은 /work/plan.json 과 상류 이력에 남는다.
python3 - "$SAMPLE_DIR/plan.json" <<'PYFMT' || true
import json, re, sys
p = sys.argv[1]
d = json.load(open(p))
FIXED = "00000000-0000-4000-8000-000000000000"
uuid = r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
if isinstance(d.get("id"), str):
    d["id"] = re.sub(uuid, FIXED, d["id"])
for a in d.get("actions") or []:
    for ev in a.get("evidenceSources") or []:
        content = (ev.get("snapshot") or {}).get("content")
        if isinstance(content, dict) and "digest" in content:
            content["digest"] = "0" * 64
json.dump(d, open(p, "w"), indent=2, ensure_ascii=False, sort_keys=False)
open(p, "a").write("\n")
PYFMT

echo "▶ 5/8 render the topology SVG and collect it…"
# **SVG도 기대 산출물로 그대로 가져온다.** report.txt·plan.json은 스크립트가 떴는데 SVG만 손으로
# 옮기던 자리라, 범례가 영어가 된 날에도 한국어인 채 남아 있었다(2026-09-18에 고쳤다).
if docker exec pqcota-ctl bash -lc 'command -v dot >/dev/null && dot -Tsvg /work/topology-governance.dot -o /work/topology-governance.svg'; then
  docker cp pqcota-ctl:/work/topology-governance.svg "$DEMO_DIR/topology-governance.svg"
  cp "$DEMO_DIR/topology-governance.svg" "$SAMPLE_DIR/topology-governance.svg"
  echo "   → $DEMO_DIR/topology-governance.svg (and $SAMPLE_DIR/)"
fi

# 계약으로 나간 계획은 IN_REVIEW이고 승인 칸이 비어 있어야 한다. 그렇지 않으면 이 리포가
# 실행 승인의 자리에 무언가를 넣은 것이다.
docker exec pqcota-ctl bash -lc 'python3 - <<PY
import json, sys
p = json.load(open("/work/plan.json"))
st, sigs, at = p.get("status"), p.get("approvalSignatures", []), p.get("finalizedAt")
print("   status=%s approvals=%d finalizedAt=%s id=%s" % (st, len(sigs), at, p.get("id")))
if st != "PLAN_STATUS_IN_REVIEW" or sigs or at:
    sys.exit("❌ a judged plan must leave IN_REVIEW with the approval slot and finalized_at empty")
PY'

# 계획에 조치가 없으면 승인부터는 돌 것이 없다. **정책을 바꾼 실행에서만 여기까지 온다**(그 밖에는 4/8에서 실패한다). 바꾼 정책이
# 관리 대상에서 뺀 것을 빼고 나니 조치할 자산이 남지 않은 것이라 실패가 아니다. 억지로 조치를 만들면 관리하지 않기로 한 자산에
# 계획을 세우게 된다.
#
# v0.18.0 전에는 여기서 드러난 것이 있었다: **자동통과(CONFIRMED·고신뢰)한 자산을 조치로 가져가는 길이 없었다.** 자동통과가
# 리뷰 큐에 항목으로 들어가지 않아 계획 칸을 들지 못했다. 자동통과는 「사람이 볼 필요가 없다」는
# 뜻이지 「바꿀 필요가 없다」가 아니라, 지금은 계획 칸을 들고 위 판정 단계에서 계획에 넣는다.
ACTIONS=$(docker exec pqcota-ctl bash -lc 'python3 - <<PY
import json
print(len(json.load(open("/work/plan.json")).get("actions", [])))
PY' | tr -d '[:space:]')
if [ "$ACTIONS" = "0" ]; then
  echo
  echo "ℹ  no action in the judged plan — under the policy you activated, nothing observed is both managed and selectable."
  echo "   UNOBSERVED is 'not seen', not 'not there' (§2.6); EXCLUDED_BY_POLICY is 'seen, not managed' and cannot be planned."
  echo "   Approval → generation → resolution is exercised by pqcota's own demo (it resolves its evidence against the history of its own organization)."
  echo "   clean up: pqcota/demo/scripts/down.sh"
  exit 0
fi

echo "▶ 6/8 execution approval (pqcota-approve, upstream) — a second approver, with their own key…"
# 판정한 사람과 실행을 승인하는 사람은 다르다. 데모 승인자(reviewer-1)는 pqcota 데모가 만들었고,
# 거버넌스 쪽 승인자는 여기서 키를 만들어 등록한다. 등록하지 않으면 생성기가 「확인할 수 없다」로
# 거절한다 — 그것이 맞는 동작이다.
GOV_KEYS=$(docker exec pqcota-ctl bash -lc 'pqcota-keygen')
GOV_PRIV=$(echo "$GOV_KEYS" | grep '^PQCOTA_SIGN_KEY=' | cut -d= -f2-)
GOV_PUB=$(echo "$GOV_KEYS" | grep '^PQCOTA_VERIFY_KEY=' | cut -d= -f2-)
# 같은 환경에서 다시 돌려도 되게, 앞서 등록한 governance-1은 걷어내고 다시 넣는다. 한 id에 키가
# 둘이면 상류가 「어느 것이 그 사람의 키인지 말할 수 없다」며 거절한다 — 그것이 맞는 동작이다.
docker exec pqcota-ctl bash -lc "sed -i -e 's|,governance-1=[^,]*||g' -e 's|^export PQCOTA_APPROVAL_KEYS=\(.*\)\$|export PQCOTA_APPROVAL_KEYS=\1,governance-1=$GOV_PUB|' /etc/profile.d/pqcota-approval.sh"
docker exec -e PQCOTA_APPROVAL_KEY="$GOV_PRIV" pqcota-ctl bash -lc \
  'pqcota-approve --approver governance-1 /work/plan.json > /work/plan.approved.json' 2>&1 | sed 's/^/   /'
docker exec pqcota-ctl bash -lc 'python3 - <<PY
import json, sys
p = json.load(open("/work/plan.approved.json"))
print("   status=%s approvals=%d finalizedAt=%s" % (p["status"], len(p["approvalSignatures"]), p.get("finalizedAt")))
if p["status"] != "PLAN_STATUS_FINALIZED" or not p.get("finalizedAt"):
    sys.exit("❌ approval must raise the plan to FINALIZED and stamp finalized_at")
PY'

echo "▶ 7/8 generate (pqcota-provision, §3.7 gate) — resolve the plan's evidence in the history, then actually apply…"
ANS="cd /work/ansible && ansible"
INV="-i /work/ansible/targets.ini -i /work/ansible/groups.ini"
# 조직은 판정 조직이다. 근거가 가리키는 스냅샷이 그 조직의 이력에 있다.
# --dsn을 준다: 조치의 근거(원천 노드 · v1 지문 · 규칙 판)를 중앙 이력에서 **실제로 찾아** 레코드에
# 남긴다. 못 찾으면 종료 3이다 — 이 데모가 보이려는 것이 바로 그 고리다. 기록은 적재 역할이 쓴다(표를 소유하지 않으므로
# PQCOTA_AUTO_DDL=0). 기록을 읽는 pqcota-records는 화면 역할(읽기만)로 돌린다.
set +e
docker exec -e PQCOTA_AUTO_DDL=0 -e PQCOTA_ORG="$JUDGE_ORG" pqcota-ctl bash -lc "pqcota-provision --level l2 --dsn '$INGEST_DSN' /work/plan.approved.json > /work/ansible/provision-gov.yml" 2>&1 | sed 's/^/   /'
st=${PIPESTATUS[0]}
set -e
case "$st" in
  0) echo "   ✓ every spot filled — the evidence resolved to real snapshots";;
  3) echo "❌ exit 3: the generator names a blank above. Evidence that does not resolve is the thing this demo must catch"; exit 1;;
  *) echo "❌ pqcota-provision refused (exit $st)"; exit 1;;
esac
echo "   ── the record now points back at the snapshot (pqcota-records) ──"
NODE0=$(docker exec pqcota-ctl bash -lc 'python3 -c "import json; print(json.load(open(\"/work/plan.approved.json\"))[\"actions\"][0][\"targetNodeId\"])"' | tr -d '[:space:]')
docker exec -e PQCOTA_DSN="$UI_DSN" -e PQCOTA_ORG="$JUDGE_ORG" pqcota-ctl bash -lc "pqcota-records $NODE0" 2>&1 | grep -E 'snapshot:|plan=' | sed 's/^/   /'
docker exec -e PQCOTA_DSN="$UI_DSN" -e PQCOTA_ORG="$JUDGE_ORG" pqcota-ctl bash -lc "pqcota-records $NODE0" 2>&1 | grep -q 'snapshot: ingest-' \
  || { echo "❌ the record does not name a resolved snapshot"; exit 1; }
NODES=$(docker exec pqcota-ctl bash -lc 'python3 -c "import json; print(\" \".join(sorted({a[\"targetNodeId\"] for a in json.load(open(\"/work/plan.approved.json\"))[\"actions\"]})))"')
echo "   target nodes: $NODES"
docker exec pqcota-ctl bash -lc "$ANS-playbook $INV provision-gov.yml" | grep -E "ok=|changed=|failed=" | sed 's/^/   /'
# 별칭은 컨테이너 이름이 아니다. 파일을 확인할 때는 원래 이름으로 들어간다.
host_of() { if [ -n "${E2E_ALIAS:-}" ] && [ "$1" = "$E2E_ALIAS" ]; then echo "$E2E_ORIG"; else echo "$1"; fi; }
for n in $NODES; do
  docker exec "$(host_of "$n")" sh -lc 'ls -l /etc/pqcota/ 2>/dev/null' | sed "s/^/   $n │ /"
  docker exec "$(host_of "$n")" sh -c 'test -f /etc/pqcota/openssl-pqc.cnf' \
    || { echo "❌ the config fragment was not placed on $n"; exit 1; }
done

# ★ 별칭 사슬(D9)을 값으로 확인한다: 조치는 선언 별칭을 겨누고, 근거는 봉투 이름을 들고,
# 해결된 스냅샷은 그 봉투 이름의 것이다. 셋이 어긋나면 별칭을 쓴 정상 구성에서 되짚기가 실패한다.
if [ -n "${E2E_ALIAS:-}" ]; then
  echo "   ── the alias chain: declared name ≠ envelope name, and the snapshot resolves under the envelope name ──"
  docker exec pqcota-ctl bash -lc "ALIAS=$E2E_ALIAS ORIG=$E2E_ORIG python3 - <<PY
import json, os, sys
alias, orig = os.environ[\"ALIAS\"], os.environ[\"ORIG\"]
p = json.load(open(\"/work/plan.approved.json\"))
hit = [a for a in p[\"actions\"] if a[\"targetNodeId\"] == alias]
if not hit:
    sys.exit(\"the plan has no action targeting the declared alias %s\" % alias)
a = hit[0]
e = a[\"evidenceSources\"][0][\"snapshot\"]
print(\"   action %s targetNodeId=%s (declared alias)\" % (a[\"id\"], a[\"targetNodeId\"]))
print(\"   evidence sourceNodeId=%s (envelope name)\" % e[\"sourceNodeId\"])
if e[\"sourceNodeId\"] != orig:
    sys.exit(\"the evidence names %s, not the envelope name %s\" % (e[\"sourceNodeId\"], orig))
if a[\"targetNodeId\"] == e[\"sourceNodeId\"]:
    sys.exit(\"target and source are the same - this fixture is not exercising the alias\")
PY" || { echo "❌ the alias chain is broken"; exit 1; }
  # 레코드는 **조치의 노드**, 곧 별칭 아래 쌓인다. 그 레코드가 원천 노드의 스냅샷을 가리켜야 한다.
  docker exec -e PQCOTA_DSN="$UI_DSN" -e PQCOTA_ORG="$JUDGE_ORG" pqcota-ctl bash -lc "pqcota-records $E2E_ALIAS" 2>&1 \
    | grep 'snapshot:' | sed 's/^/   resolved /' \
    || { echo "❌ no record under the alias names a resolved snapshot"; exit 1; }
  docker exec -e PQCOTA_DSN="$UI_DSN" -e PQCOTA_ORG="$JUDGE_ORG" pqcota-ctl bash -lc "pqcota-records $E2E_ALIAS" 2>&1 \
    | grep -q "snapshot: .*:$E2E_ORIG\$" \
    || { echo "❌ the resolved snapshot is not the source node's"; exit 1; }
fi

echo "▶ 8/8 roll back (--rollback) — remove what this plan staged…"
docker exec pqcota-ctl bash -lc 'pqcota-provision --level l2 --rollback /work/plan.approved.json > /work/ansible/provision-gov-rollback.yml' 2>/dev/null || true
docker exec pqcota-ctl bash -lc "$ANS-playbook $INV provision-gov-rollback.yml" | grep -E "ok=|changed=|failed=" | sed 's/^/   /'
for n in $NODES; do
  docker exec "$(host_of "$n")" sh -lc 'ls /etc/pqcota/ 2>/dev/null | wc -l' | sed "s/^/   $n │ files left: /"
  docker exec "$(host_of "$n")" sh -c 'test ! -e /etc/pqcota/openssl-pqc.cnf' \
    || { echo "❌ the config fragment is still on $n after the rollback"; exit 1; }
done

echo
echo "✅  Done. observation (pqcota) → reconciliation → judgment (IN_REVIEW) → approval (FINALIZED) → generate → apply → roll back, one full turn."
echo "   judged plan: /work/plan.json · approved: /work/plan.approved.json"
echo "   clean up: pqcota/demo/scripts/down.sh"
