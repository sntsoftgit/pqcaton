#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
# SPDX-License-Identifier: BUSL-1.1
#  종단 검증 — 자산 스코프 정책 활성화(IC-U152). `make e2e-demo`가 부른다.
#
# pqcota 데모를 처음부터 띄우고, 화면 작업 폴더에서 03을 옛 정책으로 확정한 뒤, 자산 스코프 화면에서 새 정책을 확정하고,
# ui.sh apply-scope(pqcota 재적재만)를 거쳐 **두 길로** 활성화한다: 작업 폴더 복사본에서 명령(pqcaton-decide activate-scope),
# 그리고 작업 폴더에서 화면(01의 확인 → 활성화). 둘 다 pqcota 이력 대조를 거친다. 실패 경로(재적재 전 · 손으로 고친 후보 ·
# -confirm-ingest)마다 정책 · 세션 · 계획 · 처리 기록의 바이트와 pqcota 스냅샷 수가 그대로인지 보고, 성공 뒤에는 세 지문(활성
# 정책 · 새 세션 · 활성화 처리 기록)이 같은지, 근거가 upstream-verified이고 보고서에 upstream_check가 있는지, 04가 옛 계획을
# 막는지, 03에 지난 결론이 참고값으로만 보이는지 본다. 마지막으로 v0.25.0 태그로 빌드한 옛 바이너리가 이 작업 폴더의
# 복사본에서 시작하지 않고 아무것도 바꾸지 않는지 본다. 끝나면(실패해도) 화면 · 데모 컨테이너를 내린다.
#
# E2E_KEEP_WS=<폴더>를 주면 정리하기 전에(실패해도) 작업 폴더를 그 폴더로, /work 전체를 <폴더>.work로 꺼내 둔다.
# 성공한 작업 폴더는 옛 판 거절 시험에 쓴다. 성공했는지는 로그의 마지막 ✅ 줄로 가린다.
#
# 전제: PQCOTA_DIR = go.mod 가 고정한 판의 상류 pqcota 체크아웃(옆에 pqcota-common · -inventory · -discovery · -provisioning). docker · go.
#
# **따로 띄운 Docker 데몬 안에서 돈다.** 상류 데모는 컨테이너 · 볼륨 · 네트워크에 고정 이름(pqcota-ctl 등)을 쓴다. 같은
# 호스트에서 pqcota 쪽이 데모를 띄워 쓰고 있으면 이름이 부딪힌다. 그래서 이 스크립트는 먼저 이번 실행만의 dind 컨테이너
# (pqcaton-e2e-<시각>-<pid>)를 띄우고, 상류 데모는 그 안의 데몬에 띄운다. 호스트의 자원은 이름이 같아도 건드리지 않는다.
# 안쪽 데몬은 TCP를 열지 않고, 실행한 사용자만 들어갈 수 있는 임시 폴더(0700)의 유닉스 소켓으로만 받는다. 끝나면(실패해도)
# 그 컨테이너와 익명 볼륨(안쪽 /var/lib/docker)을 지운다. 지울 것의 ID는 `e2e-dind:` 줄로 밝혀 두고, demo/e2e가 그것이
# 남지 않았는지 본다. 안쪽 데몬은 베이스 이미지를 처음부터 받는다(상류 Dockerfile이 다이제스트로 고정한 공식 이미지).
#
# 안쪽에서도 정리는 상류 down.sh를 쓰지 않는다. 이번 실행의 생성 파일로 만든 컨테이너(compose 라벨 config_files)와 그것이
# 쓰는 볼륨 · 네트워크의 ID만 기록해 그것만 지운다.
set -euo pipefail
DEMO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "$DEMO_DIR/.." && pwd)"
: "${PQCOTA_DIR:?PQCOTA_DIR must point at the upstream pqcota checkout}"
PQCOTA_DIR="$(cd "$PQCOTA_DIR" && pwd)"
export PQCOTA_DIR

if [ -z "${E2E_INNER_DOCKER:-}" ]; then
  DIND="pqcaton-e2e-$(date +%Y%m%d%H%M%S)-$$"
  SOCK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pqcaton-e2e.XXXXXX")"
  chmod 700 "$SOCK_DIR"
  dind_down() {
    local rc=$?
    if docker inspect "$DIND" >/dev/null 2>&1; then
      docker rm -f -v "$DIND" >/dev/null 2>&1 || true
    fi
    rm -rf "$SOCK_DIR" 2>/dev/null || true
    if docker inspect "$DIND" >/dev/null 2>&1; then
      echo "❌ e2e: the dind container $DIND could not be removed"
      rc=1
    fi
    exit $rc
  }
  trap dind_down EXIT
  # 상류 up.sh는 토폴로지 파일과 생성 폴더(둘 다 PQCOTA_DIR 아래)를 docker run -v로 건넨다. 안쪽 데몬이 같은 경로를
  # 보도록 PQCOTA_DIR을 같은 자리에 마운트한다.
  docker run -d --privileged --name "$DIND" --label pqcaton-e2e=1 -v "$SOCK_DIR:/run/e2e" -v "$PQCOTA_DIR:$PQCOTA_DIR" \
    docker:dind dockerd --host=unix:///run/e2e/docker.sock >/dev/null
  DIND_ID="$(docker inspect "$DIND" --format '{{.Id}}')"
  DIND_VOL="$(docker inspect "$DIND" --format '{{range .Mounts}}{{if eq .Destination "/var/lib/docker"}}{{.Name}}{{end}}{{end}}')"
  echo "e2e-dind: container $DIND_ID volume $DIND_VOL"
  for _ in $(seq 60); do
    docker exec "$DIND" test -S /run/e2e/docker.sock 2>/dev/null && break
    sleep 1
  done
  docker exec "$DIND" chown "$(id -u):$(id -g)" /run/e2e/docker.sock
  # 안쪽 데몬 주소는 안쪽 실행에만 준다. 이 셸의 docker는 끝까지 호스트를 가리켜야 dind_down이 dind를 지운다.
  INNER="unix://$SOCK_DIR/docker.sock"
  for _ in $(seq 60); do DOCKER_HOST="$INNER" docker info >/dev/null 2>&1 && break; sleep 1; done
  DOCKER_HOST="$INNER" docker info >/dev/null 2>&1 || { echo "❌ e2e: the dind daemon did not come up"; exit 1; }
  # **docker exec의 umask를 호스트와 맞춘다.** 호스트에서는 containerd가 systemd 서비스(UMask=0022)로 떠서 docker exec로
  # 띄운 프로세스가 0022를 받는다. dind의 dockerd는 containerd를 직접 데리고 umask 0000으로 띄우므로, 셸 리다이렉트로 만든
  # 파일이 0666이 되고 pqcaton의 파일 권한 검사가 그것을 막는다. 검사를 끄지 않고 기본값만 호스트와 같게 되돌리려고, 안쪽
  # 실행의 PATH 맨 앞에 docker 감싸개를 둔다. exec의 명령 앞에 umask 022만 붙이고 나머지는 그대로 넘긴다.
  # E2E_UBUNTU_MIRROR=<미러 이름>을 주면, 안쪽 빌드가 archive.ubuntu.com · security.ubuntu.com을 그 미러의 주소로 푼다.
  # 안쪽 데몬은 이미지를 처음부터 빌드하므로 기본 미러가 느린 곳에서 쓴다. 감싸개가 이번 실행의 생성 compose 파일
  # (PQCOTA_DIR/demo/.generated, 끝나면 지운다)의 build 항목에 extra_hosts만 더한다. 상류 Dockerfile은 그대로이고 apt의
  # 서명 검증도 그대로다.
  E2E_MIRROR_IP=""
  if [ -n "${E2E_UBUNTU_MIRROR:-}" ]; then
    E2E_MIRROR_IP="$(getent ahostsv4 "$E2E_UBUNTU_MIRROR" | awk 'NR==1{print $1}')"
    [ -n "$E2E_MIRROR_IP" ] || { echo "❌ e2e: cannot resolve E2E_UBUNTU_MIRROR=$E2E_UBUNTU_MIRROR"; exit 1; }
    echo "e2e-mirror: archive.ubuntu.com · security.ubuntu.com -> $E2E_UBUNTU_MIRROR ($E2E_MIRROR_IP) for builds inside dind"
  fi
  mkdir -p "$SOCK_DIR/bin"
  cat > "$SOCK_DIR/bin/docker" <<'WRAP'
#!/usr/bin/env bash
if [ "${1:-}" = exec ]; then
  shift
  opts=()
  while [ $# -gt 0 ] && [ "${1#-}" != "$1" ]; do
    case "$1" in
      -e|--env|-u|--user|-w|--workdir|--env-file|--detach-keys) opts+=("$1" "$2"); shift 2 ;;
      *) opts+=("$1"); shift ;;
    esac
  done
  c="$1"; shift
  exec "$E2E_REAL_DOCKER" exec "${opts[@]}" "$c" sh -c 'umask 022; exec "$@"' sh "$@"
fi
if [ "${1:-}" = compose ] && [ -n "${E2E_MIRROR_IP:-}" ]; then
  f="" prev=""
  for a in "$@"; do [ "$prev" = -f ] && f="$a"; prev="$a"; done
  if [ -n "$f" ] && [ -f "$f" ] && ! grep -q 'extra_hosts' "$f"; then
    sed -i.e2e-bak "s|build: { |build: { extra_hosts: [\"archive.ubuntu.com:$E2E_MIRROR_IP\", \"security.ubuntu.com:$E2E_MIRROR_IP\"], |" "$f"
    rm -f "$f.e2e-bak"
  fi
fi
exec "$E2E_REAL_DOCKER" "$@"
WRAP
  chmod 700 "$SOCK_DIR/bin/docker"
  E2E_REAL_DOCKER="$(command -v docker)" E2E_MIRROR_IP="$E2E_MIRROR_IP" \
    PATH="$SOCK_DIR/bin:$PATH" DOCKER_HOST="$INNER" E2E_INNER_DOCKER=1 bash "${BASH_SOURCE[0]}" "$@"
  exit $?
fi
CTL=pqcota-ctl
WS=/work/ui
ORG=demo-corp
# pqcota 이력의 세 역할(extend.sh 0/8이 나눈다). 명령의 대조 · 활성화는 화면과 같이 읽기만 하는 역할로, 01 결과의 적재는 표를
# 소유하지 않는 적재 역할로(PQCOTA_AUTO_DDL=0) 한다. 비밀번호는 pqcota-ctl의 ~/.pgpass에만 있다. 아래 psql은 검증용 관리자 조회다.
DSN="postgres://pqcaton_ui@pqcota-demo-pg:5432/pqcota"
INGEST_DSN="postgres://pqcota_ingest@pqcota-demo-pg:5432/pqcota"
UI="$DEMO_DIR/scripts/ui.sh"
CKEYS=/work/ui-collector-keys # ui.sh 가 만드는 01 수집기 서명 키 자리

fail() { echo "❌ e2e: $*"; exit 1; }
step() { echo; echo "■ $*"; }

# 상류 데모의 고정 이름 자원(남아 있으면 이 실행은 시작하지 않는다). 이름에 pqcota만 들어간 무관한 자원은 보지 않는다.
existing() {
  {
    docker ps -a --filter name='^/pqcota-ctl$' --filter name='^/pqcota-demo-pg$' --format 'container {{.Names}}'
    docker ps -a --filter label=pqcota-demo --format 'container {{.Names}}'
    docker volume ls --filter name='^pqcota-demo-topo_' --format 'volume {{.Name}}'
    docker network ls --filter name='^pqcota-topo-' --format 'network {{.Name}}'
  } | sort -u
}
PRE="$(existing)"
if [ -n "$PRE" ]; then
  echo "❌ e2e: demo resources with the fixed names already exist (another run or session?). Nothing was started or removed:"
  echo "$PRE" | sed 's/^/   /'
  exit 1
fi

GEN_CFG="$PQCOTA_DIR/demo/.generated/docker-compose.yml"
# 실행 전의 자원 ID. 정리는 이것에 없던 것 가운데 이번 실행의 것임을 확인한 것만 지운다.
ids() { docker ps -aq --no-trunc | sort; docker volume ls -q | sed 's/^/v:/' | sort; docker network ls -q --no-trunc | sed 's/^/n:/' | sort; }
BEFORE="$(mktemp)"
ids > "$BEFORE"
# cleanup: up.sh가 끝까지 돌지 못하고 일부만 만들었어도 그것만 지운다.
#   - 컨테이너: 이번 실행의 생성 파일 라벨(config_files)이 붙고 실행 전에는 없던 것.
#   - 볼륨 · 네트워크: 실행 전에는 없었고, 위 컨테이너가 실제로 쓰는 것.
#   실행 전에 없던 자원 가운데 소유를 확인하지 못한 것은 남기고 실패로 알린다.
cleanup() {
  local rc=$? own="" vols="" nets="" c left
  for c in $(docker ps -aq --no-trunc --filter "label=com.docker.compose.project.config_files=$GEN_CFG"); do
    grep -qx "$c" "$BEFORE" && continue
    own="$own $c"
    vols="$vols $(docker inspect "$c" --format '{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}} {{end}}{{end}}')"
    nets="$nets $(docker inspect "$c" --format '{{range $k, $v := .NetworkSettings.Networks}}{{$v.NetworkID}} {{end}}')"
  done
  if [ -n "$own" ]; then
    # 지우기 전에 작업 폴더를 꺼낸다(실패해도). 성공했는지는 로그의 마지막 ✅ 줄로 가린다.
    if [ -n "${E2E_KEEP_WS:-}" ]; then
      mkdir -p "$E2E_KEEP_WS"
      docker cp "$CTL:$WS/." "$E2E_KEEP_WS/" >/dev/null 2>&1 && echo "   workspace kept at $E2E_KEEP_WS (exit $rc)"
      docker cp "$CTL:/work/." "$E2E_KEEP_WS.work/" >/dev/null 2>&1 || true
    fi
    "$UI" stop >/dev/null 2>&1 || true
    docker rm -f $own >/dev/null 2>&1 || true
  fi
  for c in $vols; do grep -qx "v:$c" "$BEFORE" || docker volume rm "$c" >/dev/null 2>&1 || true; done
  for c in $nets; do grep -qx "n:$c" "$BEFORE" || docker network rm "$c" >/dev/null 2>&1 || true; done
  rm -rf "$PQCOTA_DIR/demo/.generated"
  # 실행 전에 없던 데모 이름의 자원이 아직 있으면 소유를 확인하지 못한 것이다. 지우지 않고 알린다.
  left="$(existing)"
  rm -f "$BEFORE"
  if [ -n "${COLL_ROOT:-}" ]; then rm -rf -- "$COLL_ROOT"; fi
  if [ -n "$left" ]; then
    echo "❌ e2e: these demo resources were not removed (their owner could not be confirmed; remove them by hand if they are yours):"
    echo "$left" | sed 's/^/   /'
    rc=1
  fi
  exit $rc
}
# **up.sh보다 먼저 건다.** up.sh가 중간에 멈춰도 만든 것만 정리한다.
trap cleanup EXIT

# 정책 · 세션 · 계획 · 후보 · 영수증의 바이트(파일 해시와 영수증 목록).
snap() {
  docker exec "$CTL" bash -c "cd $WS && sha256sum scope-assets.csv session.json plan.json asset-scope.csv 2>/dev/null;
    find .pqcaton/receipts -type f 2>/dev/null | sort | xargs -r sha256sum"
}
# 상류 스냅샷 수.
count() { docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc 'select count(*) from pqcota_snapshots' | tr -d '[:space:]'; }
# 작업 폴더의 JSON 하나를 python으로 고친다(컨테이너 안).
edit_json() { docker exec -i "$CTL" python3 - "$1"; }
# 바뀌지 않았어야 하는 실패 경로를 견준다.
unchanged() {
  [ "$(snap)" = "$1" ] || fail "$3: a file or receipt changed"
  [ "$(count)" = "$2" ] || fail "$3: the pqcota history changed"
  echo "   unchanged ($3): files $(sha256sum <<<"$1" | cut -c1-16) · upstream snapshots $2"
}

step "0) the official collectors: fetch the pinned release assets and verify them (inventory/cmd/pqcaton-collectors, gh attestation)"
# 화면이 고정한 판: go.mod 가 정한 상류 판이어야 한다. 데모의 수집기는 이 판의 공식 릴리스 자산뿐이다(다른 길이 없다).
PIN="$(awk '$1=="github.com/randyinthedev-hash/pqcota-discovery"{print $2}' "$REPO_DIR/go.mod")"
[ -n "$PIN" ] || fail "cannot read the pinned upstream version from go.mod"
COLL_ROOT="$(mktemp -d)"
export PQCATON_COLLECTORS="$COLL_ROOT/collectors-$PIN"
# 대상은 데모 컨테이너가 도는 데몬의 OS · 아키텍처다(데모는 아직 없다). ui.sh가 컨테이너와 다시 견준다.
case "$(docker info --format '{{.Architecture}}')" in
  x86_64|amd64)  E2E_TARGET=linux-amd64 ;;
  aarch64|arm64) E2E_TARGET=linux-arm64 ;;
  *) fail "the demo's Docker architecture $(docker info --format '{{.Architecture}}') is not supported" ;;
esac
echo "   target: $E2E_TARGET (the inner Docker daemon)"
if ! ( cd "$REPO_DIR" && go run ./inventory/cmd/pqcaton-collectors fetch -arch "$E2E_TARGET" -out "$PQCATON_COLLECTORS" -tag "$PIN" ) 2>&1 | sed 's/^/   /'; then
  fail "the official $PIN collectors could not be fetched and verified"
fi

step "1) pqcota demo (up · demo) and the pqcaton extension"
(cd "$PQCOTA_DIR" && ./demo/scripts/up.sh) >/dev/null
(cd "$PQCOTA_DIR" && ./demo/scripts/demo.sh) >/dev/null
# extend.sh의 출력은 남겨 둔다. 그 7/8의 생성(pqcota-provision, 기본 조직의 이력)이 근거를 실제 스냅샷으로 풀었는지 직접 본다.
"$DEMO_DIR/scripts/extend.sh" >"$COLL_ROOT/extend.log" 2>&1 || { tail -20 "$COLL_ROOT/extend.log"; fail "extend.sh failed"; }
grep -q "every spot filled — the evidence resolved to real snapshots" "$COLL_ROOT/extend.log" || { tail -20 "$COLL_ROOT/extend.log"; fail "extend.sh: pqcota-provision did not resolve the evidence"; }
grep -q "into the pqcota history of the judgment organization ($ORG)" "$COLL_ROOT/extend.log" || fail "extend.sh did not load the first policy into $ORG"
echo "   extend.sh: pqcota-provision resolved the plan's evidence in the default organization's history; the first policy is loaded into $ORG"
# 이력의 세 역할: 스키마 역할이 초기화했고(이력 · 생성 기록), 표는 모두 그 역할의 것이며, 적재 역할은 표를 만들 수 없고
# PQCOTA_AUTO_DDL=0 없이는 거절되며, 화면 역할은 모든 표를 읽기만 한다. 판정 조직 적재와 생성 기록이 적재 역할로 됐다.
for want in "pqcota-inventory -init-schema (pqcota_schema): schema ready:" "pqcota-records -init-schema (pqcota_schema): " \
    "tables not owned by pqcota_schema: 0 of " "pqcota_ingest may create in schema public: false" "tables pqcaton_ui may write: 0 · " \
    "pqcota_ingest without PQCOTA_AUTO_DDL=0: refused (permission denied for schema public)" "($ORG) as pqcota_ingest"; do
  grep -qF -- "$want" "$COLL_ROOT/extend.log" || { sed -n '/0\/8/,/1\/8/p' "$COLL_ROOT/extend.log"; fail "extend.sh did not show: $want"; }
done
sed -n '/▶ 0\/8/,/▶ 1\/8/p' "$COLL_ROOT/extend.log" | sed '1d;$d'
# 준비한 뒤 바뀐 폴더: 실행 파일 한 바이트를 바꾼 사본으로는 ui.sh 가 화면을 띄우지 않고 작업 폴더도 만들지 않는다.
TAMPERED="$COLL_ROOT/tampered"
cp -a "$PQCATON_COLLECTORS" "$TAMPERED"
python3 -c 'import sys; p=sys.argv[1]; b=bytearray(open(p,"rb").read()); b[len(b)//2]^=1; open(p,"wb").write(b)' \
  "$TAMPERED/collectors/linux-amd64/pqcota-nodescan"
if PQCATON_COLLECTORS="$TAMPERED" "$UI" start >"$COLL_ROOT/tampered.log" 2>&1; then fail "ui.sh started the screen with a tampered collectors folder"; fi
grep -q "does not match the release manifest" "$COLL_ROOT/tampered.log" || { cat "$COLL_ROOT/tampered.log"; fail "ui.sh did not say why the tampered folder was refused"; }
if docker exec "$CTL" pgrep -x pqcaton-ui >/dev/null; then fail "the screen is running after the tampered folder was refused"; fi
if docker exec "$CTL" test -e "$WS"; then fail "the workspace was created although the tampered folder was refused"; fi
echo "   ui.sh refused a prepared folder with one byte of pqcota-nodescan changed; nothing was started or created"
"$UI" start
"$UI" stop
# 끊긴 설치의 복구(실제 경로): 새 collectors를 들인 뒤 보관본을 지우기 전에 끊긴 자리를 만든다. 다음 ui.sh start가 지금
# 것을 해시 목록으로 다시 확인해 그대로 두고 보관본만 지워야 한다(파일 연산마다 끊는 시험은 IC-CF8 · IC-CF9).
installed() { docker exec "$CTL" bash -c "cd $WS/collectors && find . -type f | LC_ALL=C sort | xargs sha256sum"; }
INSTALLED="$(installed)"
docker exec "$CTL" bash -c "cp -a $WS/collectors $WS/.collectors.old && cp $WS/.collectors.sha256 $WS/.collectors.old.sha256"
"$UI" start >"$COLL_ROOT/recover.log" 2>&1 || { cat "$COLL_ROOT/recover.log"; fail "ui.sh did not start after an interrupted install"; }
grep -q "kept the current collectors" "$COLL_ROOT/recover.log" || { cat "$COLL_ROOT/recover.log"; fail "ui.sh did not keep the current collectors after an interrupted install"; }
if docker exec "$CTL" bash -c "ls -d $WS/.collectors.old* $WS/.collectors.incoming* 2>/dev/null" | grep -q .; then fail "the earlier copy is left after recovering"; fi
[ "$(installed)" = "$INSTALLED" ] || fail "the collectors changed while recovering an interrupted install"
"$UI" stop
echo "   interrupted install (renamed, the earlier copy not yet removed): ui.sh kept the current collectors and removed the earlier copy"

step "2) 03 under the old policy: judge and finalize from the command line"
edit_json "$WS/session.json" <<'PY'
import json, sys
p = sys.argv[1]; s = json.load(open(p))
for k in s.get("policy_decisions", {}):
    s["policy_decisions"][k] = "e2e: replace"
s["reviewer"], s["signature"] = "e2e", "e2e-signature"
json.dump(s, open(p, "w"), ensure_ascii=False, indent=2)
PY
docker exec "$CTL" pqcaton-decide close "$WS/session.json" -o "$WS/plan.json" -scope-assets "$WS/scope-assets.csv" -org "$ORG" >/dev/null
docker exec "$CTL" test -f "$WS/plan.json" || fail "03 did not write plan.json"

# 새 정책은 **어느 노드에서도 처음 보는 스냅샷**을 내야 한다. 두 가지를 피한다.
#   - 아무것도 바꾸지 못하는 규칙: 스냅샷 지문이 옛 정책과 같아, 다시 적재하지 않아도 확인이 통과한다(4c가 통과해 버린다).
#   - 예전 상태로 되돌리는 규칙: 상류 저장소는 같은 지문의 스냅샷이 이력에 있으면 새로 만들지 않고, 노드의 최신(seq가 가장
#     큰 것)은 옛 정책 스냅샷으로 남는다. 다시 적재해도 대조가 거절한다(이 판은 이전 정책 복귀를 막는다).
# 그리고 **한 노드의 관리 자산을 0개로 만든다.** 관리 자산이 없는 노드도 확인 대상인지(4c)를 보려는 것이다. 옛 정책 뒤에
# JCA 제외를 더하면 pay-app은 관리 자산 0개 · 2건 제외라는 처음 보는 상태가 되고, pay-db(03의 libssl 정책)와 web-gw는
# 그대로다.
step "3) the asset scope screen: finalize a new policy (the old rules, then drop JCA: pay-app is left with no managed assets)"
TMPB="$(mktemp -d)"
( cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH="$(docker exec "$CTL" uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')" \
    go build -o "$TMPB/pqcaton-scope" ./inventory/cmd/pqcaton-scope )
docker cp -q "$TMPB/pqcaton-scope" "$CTL:/usr/local/bin/pqcaton-scope"
rm -rf "$TMPB"
docker exec "$CTL" bash -c "mkdir -p $WS/layers && { cat $WS/scope-assets.csv; echo 'exclude,jca,*,*,e2e: JCA is managed elsewhere'; } > $WS/layers/demo.csv"
docker exec "$CTL" bash -c "pqcaton-scope open $WS/layers/demo.csv -base $WS/scope-assets.csv -org $ORG > $WS/scope-session.json"
edit_json "$WS/scope-session.json" <<'PY'
import json, sys
p = sys.argv[1]; s = json.load(open(p))
s["layer_decisions"] = {c["layer"]: "e2e: approved" for c in s.get("changes", [])}
s["reviewer"], s["signature"] = "e2e", "e2e-signature"
json.dump(s, open(p, "w"), ensure_ascii=False, indent=2)
PY
docker exec "$CTL" pqcaton-scope close "$WS/scope-session.json" -o "$WS/asset-scope.csv" -org "$ORG" -state-dir "$WS/.pqcaton" >/dev/null
OLD_ID="$(docker exec "$CTL" pqcaton-decide scope-status "$WS/session.json" -scope-assets "$WS/scope-assets.csv" | awk '$1=="session_id"{print $2}')"
OLD_DIGEST="$(docker exec "$CTL" pqcaton-decide scope-status "$WS/session.json" -scope-assets "$WS/scope-assets.csv" | awk '$1=="active"{print $2}')"
[ -n "$OLD_ID" ] && [ -n "$OLD_DIGEST" ] || fail "no session id or active digest before activation"

# 01의 활성화를 화면이 보내는 그대로 보낸다. $1이 ok면 확인 페이지(「확인 시점에 일치」)를 거쳐 활성화까지 하고, 아니면 확인
# 요청이 그 거절 종류로 막히는지 본다.
screen_activate() {
  docker exec -i "$CTL" python3 - "$1" <<'PY'
import html, re, sys, urllib.error, urllib.parse, urllib.request, http.cookiejar
want = sys.argv[1]
base = "http://127.0.0.1:8765"
jar = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None
stay = urllib.request.build_opener(NoRedirect, urllib.request.HTTPCookieProcessor(jar))
def get(path):
    return op.open(base + path).read().decode()
def post(path, data):
    req = urllib.request.Request(base + path, data=urllib.parse.urlencode(data, doseq=True).encode(),
        headers={"Origin": base, "Content-Type": "application/x-www-form-urlencoded"})
    try:
        r = op.open(req)
        return r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()
def form(page, action):
    m = re.search(r'<form[^>]*action="' + re.escape(action) + r'"[^>]*>(.*?)</form>', page, re.S)
    if not m:
        sys.exit("no form posting to " + action)
    fields = {}
    for tag in re.findall(r"<input[^>]*>", m.group(1)):
        name = re.search(r'name="([^"]*)"', tag)
        value = re.search(r'value="([^"]*)"', tag)
        if name and 'type="hidden"' in tag:
            fields[name.group(1)] = html.unescape(value.group(1)) if value else ""
        elif name and 'type="checkbox"' in tag:
            sys.exit("the activation takes an operator statement: " + name.group(1))
    return fields
# 활성화 양식은 02 대조 화면의 「재적재와 활성화」 구역에 있고, 모든 노드의 최신 참조가 확정 정책의 것일 때만 나온다. 03 판정
# 화면에는 양식이 없다.
if "/review/scope-activate/confirm" in get("/review?lang=en"):
    sys.exit("03 still carries the activation form; it belongs to 02")
page = get("/survey?lang=en")
if 'id="scope-activate"' not in page:
    sys.exit("02 does not show the finalized policy that waits for activation")
if want != "ok":
    # 재적재 전이라 단추가 없어야 한다. 단추 없이 직접 보낸 요청도 그 거절 종류로 막혀야 한다.
    if "/review/scope-activate/confirm" in page:
        sys.exit("02 offers the activation although the history does not match")
    # 재적재 전의 02에는 양식이 없다. 요청 보호 토큰과 rev(활성화의 rev는 판정 화면의 입력이다)는 03의 양식에서 읽는다.
    src = get("/review?lang=en")
    def hidden(name):
        m = re.search(r'name="' + name + r'" value="([^"]*)"', src)
        return html.unescape(m.group(1)) if m else ""
    st, body = post("/review/scope-activate/confirm?lang=en", {"csrf_token": hidden("csrf_token"), "rev": hidden("rev"), "from": "observe"})
    if st < 400 or want not in body or "The policy was not activated" not in body:
        sys.exit("confirm = %d, want the refusal %s headed as an activation refusal" % (st, want))
    print("   02: no activation button; a direct request is refused %s (%d)" % (want, st))
    sys.exit(0)
st, body = post("/review/scope-activate/confirm?lang=en", form(page, "/review/scope-activate/confirm"))
if st != 200 or "At the time of checking, the pqcota history matched" not in body:
    sys.exit("confirm = %d without the reconciliation line" % st)
# 활성화 요청은 따라가지 않고 보낸다: 끝난 뒤 02의 「자산 스코프와 이력 적재」 구역으로 돌아가는지 본다.
req = urllib.request.Request(base + "/review/scope-activate?lang=en", data=urllib.parse.urlencode(form(body, "/review/scope-activate"), doseq=True).encode(),
    headers={"Origin": base, "Content-Type": "application/x-www-form-urlencoded"})
try:
    stay.open(req)
    sys.exit("the activation did not redirect")
except urllib.error.HTTPError as e:
    loc = e.headers.get("Location", "")
    if e.code != 303 or not loc.startswith("/survey?") or not loc.endswith("#observe-scope-ingest"):
        sys.exit("activate = %d to %s, want 303 back to the asset scope section of 02" % (e.code, loc))
if "/review/scope-activate/confirm" in get("/survey?lang=en"):
    sys.exit("the activation is still offered on 02")
print("   02: activated through the screen after the pqcota history reconciliation; back on the asset scope section of 02")
PY
}

# 처리 기록과 보고서: 세 지문이 같고, 근거가 upstream-verified이며, 보고서에 upstream_check(비밀값 없음)가 있다.
activated() {
  local ws="$1" what="$2"
  STATUS="$(docker exec "$CTL" pqcaton-decide scope-status "$ws/session.json" -scope-assets "$ws/scope-assets.csv")"
  ACTIVE="$(awk '$1=="active"{print $2}' <<<"$STATUS")"
  SESSION="$(awk '$1=="session"{print $2}' <<<"$STATUS")"
  LOCK="$(awk '$1=="lock"{print $2}' <<<"$STATUS")"
  [ "$ACTIVE" != "$OLD_DIGEST" ] || fail "$what: the active policy did not change"
  [ "$ACTIVE" = "$SESSION" ] && [ "$LOCK" = "none" ] || fail "$what: active $ACTIVE, session $SESSION, lock $LOCK"
  RECEIPT="$(docker exec "$CTL" cat "$ws/.pqcaton/receipts/scope-activation/$ORG/$OLD_ID.json")"
  REPORT="$(docker exec "$CTL" python3 -c "import json,os; d='$ws'; s=json.load(open(os.path.join(d,'session.json'))); print(open(os.path.join(d,s['scope_change']['report'])).read())")"
  RECEIPT_JSON="$RECEIPT" REPORT_JSON="$REPORT" python3 - "$ACTIVE" "$OLD_DIGEST" "$SESSION" "$what" "$DSN" "$ORG" <<'PY' || fail "$what: the activation record does not match"
import json, os, sys
r = json.loads(os.environ["RECEIPT_JSON"])
assert r["format"] == 2 and r["scope_policy"] == sys.argv[1], r
assert r["round"]["from_policy"] == sys.argv[2] and r["round"]["basis"] == "upstream-verified", r
rep = json.loads(os.environ["REPORT_JSON"])
u = rep.get("upstream_check") or {}
assert u.get("checked_at") and u.get("org") == sys.argv[6] and u.get("snapshots"), u
assert sys.argv[5] not in os.environ["REPORT_JSON"] and sys.argv[5] not in os.environ["RECEIPT_JSON"], "the DSN is in the record"
print("   %s:" % sys.argv[4])
print("     active policy  %s" % sys.argv[1])
print("     new session    %s" % sys.argv[3])
print("     record basis   %s (format %d)" % (r["round"]["basis"], r["format"]))
print("     upstream check %s · org %s · %d snapshots" % (u["checked_at"], u["org"], len(u["snapshots"])))
PY
}

ACT="activate-scope $WS/session.json -decl $WS/declaration.json -results $WS/results -scope-assets $WS/scope-assets.csv \
  -candidate $WS/asset-scope.csv -scope-session $WS/scope-session.json -org $ORG"

step "4a) the screen before the pqcota re-ingest: the judgment organization holds no snapshot under policy B, so the activation is refused"
"$UI" start
B="$(snap)"; C="$(count)"
screen_activate upstream-missing || fail "the screen did not refuse an activation without the re-ingest"
unchanged "$B" "$C" "screen, pqcota not re-ingested"
"$UI" stop

step "4b) the command before the re-ingest, with -confirm-ingest, and with a hand-edited candidate: all refused"
B="$(snap)"; C="$(count)"
if docker exec -e PQCOTA_DSN="$DSN" "$CTL" bash -c "pqcaton-decide $ACT"; then fail "the command activated without the re-ingest"; fi
if docker exec -e PQCOTA_DSN="$DSN" "$CTL" bash -c "pqcaton-decide $ACT -confirm-ingest"; then fail "-confirm-ingest activated"; fi
if docker exec "$CTL" env -u PQCOTA_DSN bash -c "pqcaton-decide $ACT"; then fail "the command activated without PQCOTA_DSN"; fi
unchanged "$B" "$C" "command, pqcota not re-ingested"
docker exec "$CTL" cp "$WS/asset-scope.csv" /tmp/e2e-candidate.bak
docker exec "$CTL" bash -c "echo 'exclude,*,*,/opt/*,hand edit' >> $WS/asset-scope.csv"
B="$(snap)"; C="$(count)"
if docker exec -e PQCOTA_DSN="$DSN" "$CTL" bash -c "pqcaton-decide $ACT"; then fail "the command activated a hand-edited candidate"; fi
unchanged "$B" "$C" "hand-edited candidate"
docker exec "$CTL" bash -c "cp /tmp/e2e-candidate.bak $WS/asset-scope.csv && rm /tmp/e2e-candidate.bak"

step "5) apply-scope: re-ingest pqcota only (no activation)"
# 재적재는 **터미널 경로**다(ui.sh apply-scope → pqcota-ingest). 데모의 화면은 조회용 연결만 받아 01 관측 화면의 적재 단추가 없다.
echo "   re-ingest path: terminal (ui.sh apply-scope → pqcota-ingest); the screen ingest button is not used in this demo"
# pqcota 이력(판정 조직)의 노드마다 최신 참조: 가장 최근 관측 기록이 가리키는 스냅샷. 재적재 전이 정책 A, 뒤가 B다.
latest_refs() {
  docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc "select node_id||' '||snapshot_id from (select node_id, snapshot_id,
    row_number() over (partition by node_id order by seq desc) r from pqcota_observations where org='$ORG') x where r=1 order by node_id"
}
org_snapshots() { docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc "select count(*) from pqcota_snapshots where org='$ORG'" | tr -d '[:space:]'; }
# 판정 조직의 처음 적재(정책 A)는 extend.sh가 해 두었다. 그 최신 참조가 A1이다.
REFS_A="$(latest_refs)"
A_DIGEST="$OLD_DIGEST"
[ -n "$REFS_A" ] || fail "no latest snapshots of $ORG under policy A (extend.sh loads them)"
B="$(snap)"
"$UI" apply-scope
[ "$(snap)" = "$B" ] || fail "apply-scope changed the workspace (it only re-ingests pqcota)"
REFS_B="$(latest_refs)"
[ "$REFS_B" != "$REFS_A" ] || fail "the re-ingest under policy B did not move the latest snapshots"
echo "   latest snapshots of $ORG under policy A (A1) and after re-ingesting policy B (B):"
paste -d' ' <(sed 's/^/     A1 /' <<<"$REFS_A") <(sed 's/^[^ ]* /| B /' <<<"$REFS_B")

step "5a) the command path, on a copy of the workspace: reconcile and activate"
CMDWS=/work/ui-command
docker exec "$CTL" bash -c "rm -rf $CMDWS && cp -a $WS $CMDWS"
docker exec -e PQCOTA_DSN="$DSN" "$CTL" bash -c "pqcaton-decide ${ACT//$WS/$CMDWS} -verify-upstream" | sed 's/^/   /' \
  || fail "the command did not activate after the re-ingest"
activated "$CMDWS" "command"
docker exec "$CTL" rm -rf "$CMDWS"

step "5b) the screen path, on the workspace: confirm (reconciled at that time) and activate (reconciled again)"
"$UI" start
# 화면은 읽기만 하는 역할로 떠 있다(그 역할은 어느 이력 표에도 쓸 수 없다. extend.sh 0/8이 확인했다).
SCREEN_DSN="$(docker exec "$CTL" sh -c 'for p in $(pgrep -x pqcaton-ui); do tr "\000" "\n" < /proc/$p/environ | sed -n "s/^PQCOTA_DSN=//p"; done')"
[ "$SCREEN_DSN" = "$DSN" ] || fail "the screen does not run as pqcaton_ui (PQCOTA_DSN user: $(sed -n 's#^postgres://\([^@:]*\).*#\1#p' <<<"$SCREEN_DSN"))"
echo "   the screen runs as pqcaton_ui (SELECT only)"
screen_activate ok || fail "the screen did not activate after the re-ingest"
"$UI" stop
activated "$WS" "screen"

step "6) the screen: 04 refuses the plan made under the old policy; 03 shows earlier conclusions only as references"
START_OUT="$("$UI" start)"
echo "$START_OUT"
grep -q "adopted the new verified collectors in place of the earlier ones" <<<"$START_OUT" || fail "ui.sh did not say which collectors it adopted"
# 데모의 수집기는 0)에서 확인한 공식 릴리스 자산이다. 01은 Go 수집기와 collector.jar를 모두 「확인됨」으로 보이고, 허용
# 상태(*-allowed)도 확인 불가 경고도 없으며, override 없이 시작 양식을 내놓아야 한다. 화면의 명령줄과 로그에도 override가 없다.
OBSERVE="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/observe?lang=en')"
# 절차 카드는 넷이고 선언과 자산 스코프는 카드가 아니다. 자산 스코프는 02 대조에 있다: 02 대조 → 「규칙 고치기」 → 자산 스코프
# 화면 → 「02 대조로 돌아가기」가 링크로 이어진다. 01에는 자산 스코프 구역이 없다.
[ "$(grep -o 'class="step-num"' <<<"$OBSERVE" | wc -l)" -eq 4 ] || fail "the screen does not show four step cards"
if grep -q 'id="observe-scope"' <<<"$OBSERVE"; then fail "01 still carries the asset scope section; it belongs to 02"; fi
SURVEY_PAGE="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/survey?lang=en')"
grep -q 'id="observe-scope"' <<<"$SURVEY_PAGE" || fail "02 has no asset scope section"
grep -q '<a class="quiet" href="/scope?lang=en" data-scope-edit>' <<<"$SURVEY_PAGE" || fail "02 does not lead to the asset scope screen (Edit the rules)"
SCOPE_PAGE="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/scope?lang=en')"
grep -q 'href="/survey?lang=en#observe-scope" data-scope-back' <<<"$SCOPE_PAGE" || fail "the asset scope screen has no way back to 02"
grep -o 'aria-current="step"[^>]*>.\{0,300\}' <<<"$(tr -d '\n' <<<"$SCOPE_PAGE")" | grep -q '<span class="step-num">02</span>' || fail "on the asset scope screen the 02 card is not the current step"
echo "   02 → Edit the rules → /scope → Back to 02 Reconciliation: the links are there, four step cards, no asset scope section on 01"
LINES="$(grep -oE 'data-collector-state="[a-z]+"[^>]*><code>[^<]*</code>[^<]*' <<<"$OBSERVE" | sed -E 's/^data-collector-state="([a-z]+)"[^>]*><code>([^<]*)<\/code>/\1 \2/')"
echo "$LINES" | sed 's/^/   01 collector: /'
for f in linux-amd64/pqcota-nodescan linux-amd64/pqcota-netcap linux-amd64/pqcota-jvmscan collector.jar; do
  grep -q "^verified $f " <<<"$LINES" || fail "01 does not show $f as verified"
done
if grep -qvE '^verified ' <<<"$LINES"; then fail "a collector row on 01 is not verified"; fi
grep -q 'data-check="collector-version"' <<<"$OBSERVE" || fail "01 does not show the collector version check as passed"
if grep -qE 'data-check="[a-z-]*-(allowed|unverified|mismatch)"' <<<"$OBSERVE"; then fail "01 shows an allowance, an unverified or a mismatch check"; fi
grep -q 'action="/observe/run"' <<<"$OBSERVE" || fail "01 does not offer to start with the official collectors"
CMDLINE="$(docker exec "$CTL" sh -c 'for p in $(pgrep -x pqcaton-ui); do tr "\0" " " < /proc/$p/cmdline; echo; done')"
[ -n "$CMDLINE" ] || fail "cannot read the command line of pqcaton-ui"
if grep -q -- "-allow-unverified-collectors" <<<"$CMDLINE"; then fail "pqcaton-ui runs with -allow-unverified-collectors"; fi
if docker exec "$CTL" grep -q -- "-allow-unverified-collectors" /work/ui.log; then fail "the screen log mentions -allow-unverified-collectors"; fi
grep -o 'data-check="collector-version".\{0,300\}' <<<"$OBSERVE" | grep -q "<code>$PIN</code>" || fail "01 does not show the pinned version $PIN"
# 작업 폴더의 collectors: 정상 경로에는 임시 · 보관 · 격리 자리가 남지 않고, 지금 것과 그 해시 목록이 같으며, 모두 일반
# 파일이고 수집기는 실행 권한을 지닌다.
WSCHECK="$(docker exec "$CTL" bash -c "cd $WS
  ls -d .collectors.incoming* .collectors.old* .collectors.rejected-* 2>/dev/null | sed 's/^/leftover /'
  cd collectors
  if [ \"\$(find . -type f | LC_ALL=C sort)\" = \"\$(awk '{print \$2}' ../.collectors.sha256)\" ] && sha256sum -c --quiet ../.collectors.sha256 >/dev/null; then
    echo 'hash list: match'; else echo 'hash list: MISMATCH'; fi
  find . ! -type f ! -type d | sed 's/^/not-regular /'
  find ./linux-* -type f ! -perm -u+x | sed 's/^/not-executable /'")"
docker exec "$CTL" bash -c "ls -d /tmp/pqcaton-collectors-* 2>/dev/null | sed 's/^/leftover source /'" >>"$COLL_ROOT/srcleft" || true
WSCHECK="$WSCHECK$(printf '\n'; cat "$COLL_ROOT/srcleft")"
echo "$WSCHECK" | sed 's/^/   workspace collectors: /'
if grep -qE '^(leftover|not-regular|not-executable)|MISMATCH' <<<"$WSCHECK"; then fail "the workspace's collectors are not clean"; fi
# 컨테이너에 넣은 도구(pqcaton-collectors · pqcaton-ui)도 컨테이너의 OS · 아키텍처로 빌드됐다(호스트가 아니다).
for b in pqcaton-collectors pqcaton-ui; do
  docker cp -q "$CTL:/usr/local/bin/$b" "$COLL_ROOT/$b.bin"
  BUILT="$(go version -m "$COLL_ROOT/$b.bin" | awk '$2 ~ /^GOOS=/{sub("GOOS=","",$2); os=$2} $2 ~ /^GOARCH=/{sub("GOARCH=","",$2); arch=$2} END{print os"/"arch}')"
  echo "   $b in $CTL: built for $BUILT"
  [ "$BUILT" = "$(docker exec "$CTL" uname -s | tr '[:upper:]' '[:lower:]')/$(docker exec "$CTL" uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')" ] || fail "$b is built for $BUILT, not the container's OS and architecture"
done
# 화면이 떠 있는 동안: 같은 수집기면 ui.sh가 그대로 재사용하고, 다르면 거절한다. 도구를 직접 불러도 작업 폴더 실행 잠금 때문에
# 거절된다. 어느 쪽이든 작업 폴더는 바이트까지 그대로다. 화면을 멈춘 뒤에만 바꿔 넣는다(위의 6) 시작이 그 경로다).
wsbytes() { docker exec "$CTL" bash -c "cd $WS && find collectors .collectors.sha256 -type f | LC_ALL=C sort | xargs sha256sum"; }
BYTES="$(wsbytes)"
REUSE_OUT="$("$UI" start)" || fail "ui.sh did not reuse the running screen with the same collectors"
grep -q "already running in $CTL with these collectors" <<<"$REUSE_OUT" || fail "ui.sh did not say it reused the running screen"
docker exec "$CTL" bash -c "cp -p $WS/collectors/collector.jar /tmp/pqcaton-e2e-jar && printf x >> $WS/collectors/collector.jar"
if "$UI" start >"$COLL_ROOT/running-other.log" 2>&1; then fail "ui.sh went on while the screen runs with other collectors"; fi
grep -q "stop the screen first" "$COLL_ROOT/running-other.log" || { cat "$COLL_ROOT/running-other.log"; fail "ui.sh did not ask to stop the screen first"; }
docker exec "$CTL" bash -c "cp -p /tmp/pqcaton-e2e-jar $WS/collectors/collector.jar && rm -f /tmp/pqcaton-e2e-jar"
DIRECT="$(docker exec "$CTL" mktemp -d /tmp/pqcaton-e2e-direct-XXXXXXXX)"
docker cp -q "$PQCATON_COLLECTORS/collectors" "$CTL:$DIRECT/"
( cd "$PQCATON_COLLECTORS/collectors" && find . -type f | LC_ALL=C sort | while read -r f; do sha256sum "$f"; done ) | docker exec -i "$CTL" bash -c "cat > $DIRECT/collectors.sha256"
if docker exec "$CTL" pqcaton-collectors install -ws "$WS" -from "$DIRECT/collectors" >"$COLL_ROOT/direct.log" 2>&1; then fail "the install tool changed collectors while the screen runs"; fi
grep -q "stop the screen first" "$COLL_ROOT/direct.log" || { cat "$COLL_ROOT/direct.log"; fail "the install tool did not refuse while the screen runs"; }
docker exec "$CTL" rm -rf -- "$DIRECT"
[ "$(wsbytes)" = "$BYTES" ] || fail "the workspace's collectors changed while the screen was running"
echo "   running screen: reused with the same collectors; refused other collectors (ui.sh) and a direct install (the run lock); collectors byte for byte unchanged"
PREPARED="$(cat "$PQCATON_COLLECTORS/provenance/TARGET")"
CONTAINER="$(docker exec "$CTL" uname -s | tr '[:upper:]' '[:lower:]')/$(docker exec "$CTL" uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
[ "$PREPARED" = "$CONTAINER" ] || fail "the prepared collectors are for $PREPARED but $CTL is $CONTAINER"
OVERRIDES="$( { grep -o -- '-allow-unverified-collectors' <<<"$CMDLINE"; docker exec "$CTL" grep -o -- '-allow-unverified-collectors' /work/ui.log; } | grep -c . || true)"
[ "$OVERRIDES" = 0 ] || fail "$OVERRIDES mentions of -allow-unverified-collectors"
ROWS="$(grep -c . <<<"$LINES")"; VERIFIED="$(grep -c '^verified ' <<<"$LINES")"
echo "   01: prepared assets $PREPARED · container $CONTAINER · same; overrides 0; $VERIFIED of $ROWS collector rows verified (pinned $PIN)"
APPROVE="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/approve?lang=en')"
grep -q "was made under an asset-scope policy other than the active one" <<<"$APPROVE" || fail "04 does not say the plan is under another policy"
if grep -q 'action="/approve/sign/confirm"' <<<"$APPROVE"; then fail "04 offers to sign the old plan"; fi
REVIEW="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/review?lang=en')"
grep -q "Earlier policy conclusion (from the previous round; a reference value)" <<<"$REVIEW" || fail "03 does not show the earlier conclusions as references"
grep -q "At the time of checking, the pqcota history matched" <<<"$REVIEW" || fail "03 does not show the pqcota history reconciliation as the basis of this round"
# 02에서 여는 「이력에서 앱별 통신 보기」(IC-U227). 화면 계정(pqcaton_ui, SELECT만)으로 판정 조직의 이력을 읽어 조직 · 노드별
# 비교 · 요약 표를 보이고 DOT을 준다. 방금 이 정책으로 대조한 이력이므로 노드마다 작업 폴더와 「same」이다. 화면은 그림을
# 기다리지 않는다. 그림을 그리는지는 여기서 재지 않는다(Graphviz는 선택 사항이고 따로 시험한다).
SURVEY="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/survey?lang=en')"
grep -q 'href="/survey/history"' <<<"$SURVEY" || fail "02 has no link to the history topology"
HIST="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/survey/history?lang=en')"
grep -q "data-hist-org>$ORG<" <<<"$HIST" || fail "the history topology does not name the judgment organization $ORG"
HNODES="$(grep -o 'data-hist-node=' <<<"$HIST" | grep -c . || true)"
HSAME="$(grep -o 'data-compare="same"' <<<"$HIST" | grep -c . || true)"
[ "$HNODES" -ge 1 ] || fail "the history topology lists no node"
[ "$HSAME" = "$HNODES" ] || fail "the history topology: $HSAME of $HNODES nodes match the workspace by digest, want all"
grep -q 'data-hist-counts' <<<"$HIST" || fail "the history topology has no summary"
grep -q 'data-hist-summary=' <<<"$HIST" || fail "the history topology has no per-node table"
if grep -q '<svg' <<<"$HIST"; then fail "the history topology screen carries the picture instead of fetching it apart"; fi
HDOT="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/survey/history.dot')"
[ "$(head -1 <<<"$HDOT")" = "digraph pqcota_topology {" ] || fail "the DOT download is not the upstream topology"
HTYPE="$(docker exec "$CTL" curl -fsS -o /dev/null -w '%{content_type}' 'http://127.0.0.1:8765/survey/history.dot')"
case "$HTYPE" in text/vnd.graphviz*) ;; *) fail "the DOT download is served as $HTYPE" ;; esac
echo "   02 → history: organization $ORG · $HNODES nodes, all the same as the workspace by digest · per-node table · DOT $(grep -c . <<<"$HDOT") lines (read as pqcaton_ui)"
"$UI" stop

# 지금 활성 정책으로 만든 계획은 04에서 서명되고 플레이북이 만들어져야 한다. 상류 v0.10.7의 승인 정규형 검사
# (sign.CheckPlanText)를 지난 계획이 실제로 서명 · 생성까지 가는지를 화면 요청으로 잰다. 새 회차를 데모 확장과 같은 방식으로
# 판정해 확정하고, 04 화면의 서명 양식 → 확인 페이지 → 서명, 생성 양식 → 생성을 화면이 보내는 그대로 보낸다.
step "6b) 03 → 04 under the new policy: finalize the new round, then sign and generate through the screen"
edit_json "$WS/session.json" <<'PY'
import json, sys
p = sys.argv[1]; s = json.load(open(p))
s["reviewer"], s["signature"] = "e2e", "e2e-signature"
for k in s.get("policy_decisions", {}):
    s["policy_decisions"][k] = "e2e: replace"
def pick(it):
    it["include_in_plan"] = True
    it["remediation_kind"] = "REMEDIATION_KIND_CONFIG_ONLY"
    it["target_algorithm"] = "ML-KEM (FIPS 203)"
    it["deploy_level"] = "L2"
    it["rollback_note"] = "remove the staged config fragment"
    ins = sorted({e.get("path") or "finding:" + e["finding_id"] for e in it.get("evidence_sources") or []})
    if len(ins) > 1:
        it["installations_confirmed"] = ins
for it in s.get("items", []):
    if it["state"] in ("CONFIRMED", "UNDECLARED") and it.get("managed") != "EXCLUDED_BY_POLICY":
        pick(it)
for it in s.get("autopass_candidates") or []:
    if isinstance(it, dict):
        pick(it)
json.dump(s, open(p, "w"), ensure_ascii=False, indent=2)
PY
docker exec "$CTL" pqcaton-decide close "$WS/session.json" -o "$WS/plan.json" -scope-assets "$WS/scope-assets.csv" -org "$ORG" >/dev/null
N_ACTIONS="$(docker exec "$CTL" python3 -c "import json; print(len(json.load(open('$WS/plan.json')).get('actions', [])))")"
[ "$N_ACTIONS" -gt 0 ] || fail "the new round's plan has no actions to sign"
"$UI" start
docker exec -i "$CTL" python3 - <<'PY' || fail "04 did not sign and generate the plan made under the active policy"
import html, re, sys, urllib.parse, urllib.request, http.cookiejar
base = "http://127.0.0.1:8765"
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def get(path):
    return op.open(base + path).read().decode()
def post(path, data):
    req = urllib.request.Request(base + path, data=urllib.parse.urlencode(data, doseq=True).encode(),
        headers={"Origin": base, "Content-Type": "application/x-www-form-urlencoded"})
    r = op.open(req)
    return r.status, r.read().decode()
def form(page, action):
    m = re.search(r'<form[^>]*action="' + re.escape(action) + r'"[^>]*>(.*?)</form>', page, re.S)
    if not m:
        sys.exit("no form posting to " + action)
    fields = {}
    for tag in re.findall(r"<input[^>]*>", m.group(1)):
        name = re.search(r'name="([^"]*)"', tag)
        if not name:
            continue
        value = re.search(r'value="([^"]*)"', tag)
        if 'type="hidden"' in tag or 'type="text"' in tag:
            fields[name.group(1)] = html.unescape(value.group(1)) if value else ""
        elif 'type="checkbox"' in tag:
            fields[name.group(1)] = "on"
    return fields
page = get("/approve?lang=en")
f = form(page, "/approve/sign/confirm")
f["approver"] = "e2e-approver"
st, confirm = post("/approve/sign/confirm?lang=en", f)
st, _ = post("/approve/sign?lang=en", form(confirm, "/approve/sign"))
page = get("/approve?lang=en")
g = form(page, "/approve/generate")
g["level"] = "l2"
st, _ = post("/approve/generate?lang=en", g)
print("   04: signed and generated through the screen")
PY
# 데모는 -approval-key 로 키를 명시한다. 명시하면 기본 위치(사용자 설정 폴더)는 읽지 않으므로 화면 로그에 기본 위치 줄이 없어야
# 한다. 개인 키 내용은 04 화면에도, 서명한 계획에도, 화면 로그에도 없어야 한다(키 경로와 지문만 보인다).
if docker exec "$CTL" grep -q "default location" /work/ui.log; then fail "the screen looked at the default key location although -approval-key was given"; fi
PRIV="$(docker exec "$CTL" sed -n 's/^PQCOTA_SIGN_KEY=//p' /work/ui-approval.key)"
[ -n "$PRIV" ] || fail "cannot read the demo approval key"
APPROVE_SIGNED="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/approve?lang=en')"
grep -q "The approval key given at start is used." <<<"$APPROVE_SIGNED" || fail "04 does not say the explicit approval key is used"
if grep -qF -- "$PRIV" <<<"$APPROVE_SIGNED"; then fail "the private key is on the 04 screen"; fi
if docker exec "$CTL" grep -qF -- "$PRIV" /work/ui.log "$WS/plan.signed.json"; then fail "the private key is in the screen log or the signed plan"; fi
echo "   04: explicit -approval-key used, no default-location lookup, the private key appears nowhere"
"$UI" stop
SIGNED_STATUS="$(docker exec "$CTL" python3 -c "import json; p=json.load(open('$WS/plan.signed.json')); print(p['status'], len(p.get('approvalSignatures', [])))")"
[ "$SIGNED_STATUS" = "PLAN_STATUS_FINALIZED 1" ] || fail "the signed plan is $SIGNED_STATUS"
docker exec "$CTL" bash -c "test -s $WS/plan.provision.yml && test -s $WS/plan.rollback.yml" || fail "04 wrote no playbooks"
echo "   signed plan: $SIGNED_STATUS · actions $N_ACTIONS · playbooks written"

# 옛 판은 형식 2 영수증을 읽기 전까지 멈추지 않아 활성화 전 계획에 서명 양식까지 낸다. 그래서 이 판은 형식 2 영수증을 쓰기
# 직전에 상태 문서를 형식 2로 올린다. 그것이 실제로 옛 바이너리를 막는지, 이 저장소의 v0.25.0 태그로 빌드한 바이너리를
# 성공한 작업 폴더의 복사본에 돌려 본다: 화면은 시작하지 않고(듣는 포트가 없으니 03 · 04의 어떤 양식도 없다), 상태를 쓰는
# 명령도 멈추며, 파일 · 영수증 · 트랜잭션 기록 · 준비 파일이 하나도 바뀌거나 늘지 않는다.
step "6c) A → B → A: back to policy A — refused before the re-ingest, activated after it with no new snapshot bodies, and B is then refused"
# 판정 조직 하나(demo-corp)로만 적재 · 대조한다. 이 단계에서 다른 조직의 관측 기록이 생기면 실패다. 이 검사는 이 DB가 데모
# 전용(dind 안의 pqcota-demo-pg)이라 이 실행 말고는 아무도 적재하지 않는다는 전제에서만 뜻이 있다.
# 변하지 않아야 하는 것은 판정 조직의 스냅샷 본체 수다. 재적재마다 관측 기록은 늘어난다(재지 않는다).
T0="$(docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc 'select now()' | tr -d '\n')"
B_DIGEST="$(docker exec "$CTL" pqcaton-decide scope-status "$WS/session.json" -scope-assets "$WS/scope-assets.csv" | awk '$1=="active"{print $2}')"
[ "$B_DIGEST" != "$A_DIGEST" ] || fail "policy B is not the active policy before going back"
# finalize_policy <정책 파일>: 자산 스코프 화면에서 그 정책을 확정한다(기준은 지금 활성 정책). 확정 후보는 asset-scope.csv다.
finalize_policy() {
  docker exec "$CTL" bash -c "cp $1 $WS/layers/demo.csv && pqcaton-scope open $WS/layers/demo.csv -base $WS/scope-assets.csv -org $ORG > $WS/scope-session.json"
  edit_json "$WS/scope-session.json" <<'PY'
import json, sys
p = sys.argv[1]; s = json.load(open(p))
s["layer_decisions"] = {c["layer"]: "e2e: approved" for c in s.get("changes", [])}
s["reviewer"], s["signature"] = "e2e", "e2e-signature"
json.dump(s, open(p, "w"), ensure_ascii=False, indent=2)
PY
  docker exec "$CTL" pqcaton-scope close "$WS/scope-session.json" -o "$WS/asset-scope.csv" -org "$ORG" -state-dir "$WS/.pqcaton" >/dev/null
}
# 정책 A의 원문은 데모가 처음 넣은 /work/scope-assets.csv다. 정책 B는 그것에 JCA 제외를 더한 것이다(3단계).
docker exec "$CTL" bash -c "cp /work/scope-assets.csv /work/policy-a.csv && { cat /work/scope-assets.csv; echo 'exclude,jca,*,*,e2e: JCA is managed elsewhere'; } > /work/policy-b.csv"
finalize_policy /work/policy-a.csv
OLD_ID="$(docker exec "$CTL" pqcaton-decide scope-status "$WS/session.json" -scope-assets "$WS/scope-assets.csv" | awk '$1=="session_id"{print $2}')"
OLD_DIGEST="$B_DIGEST"
C_BEFORE="$(org_snapshots)"

"$UI" start
B6="$(snap)"; C6="$(count)"
screen_activate upstream-revert || fail "the screen did not refuse going back to policy A before the re-ingest"
unchanged "$B6" "$C6" "screen, back to A before the re-ingest"
"$UI" stop

"$UI" apply-scope | sed 's/^/ /'
[ "$(org_snapshots)" = "$C_BEFORE" ] || fail "re-ingesting policy A made new snapshot bodies ($C_BEFORE → $(org_snapshots))"
REFS_A2="$(latest_refs)"
echo "   latest snapshots of $ORG: A1 (first A) · B · A2 (after re-ingesting A):"
paste -d' ' <(sed 's/^/     A1 /' <<<"$REFS_A") <(sed 's/^[^ ]* /| B /' <<<"$REFS_B") <(sed 's/^[^ ]* /| A2 /' <<<"$REFS_A2")
# 노드마다: 모든 노드에서 A1 = A2. 정책 B가 바꾸는 것은 JCA 제외뿐이라 JCA 자산이 있는 pay-app만 B ≠ A1이고,
# pay-db · web-gw는 B에서도 A1과 같은 스냅샷이다.
ref() { awk -v n="$2" '$1==n{print $2}' <<<"$1"; }
for n in pay-app pay-db web-gw; do
  a1="$(ref "$REFS_A" "$n")"; b="$(ref "$REFS_B" "$n")"; a2="$(ref "$REFS_A2" "$n")"
  [ -n "$a1" ] && [ "$a1" = "$a2" ] || fail "$n: A2 $a2 is not A1 $a1"
  if [ "$n" = pay-app ]; then
    [ "$b" != "$a1" ] || fail "pay-app: B is the same snapshot as A1 although policy B drops its JCA assets"
  else
    [ "$b" = "$a1" ] || fail "$n: B $b is not A1 $a1 although policy B does not change it"
  fi
done
[ "$(grep -c . <<<"$REFS_A")" = 3 ] || fail "want three nodes in $ORG, got: $REFS_A"
echo "   every node A1 = A2; pay-app B ≠ A1; pay-db and web-gw B = A1. Snapshot bodies in $ORG: $C_BEFORE before and after re-ingesting A (observation records grow, bodies do not)"

"$UI" start
screen_activate ok || fail "the screen did not activate policy A after the re-ingest"
"$UI" stop
activated "$WS" "screen (back to policy A)"
[ "$ACTIVE" = "$A_DIGEST" ] || fail "the active policy after going back is $ACTIVE, not policy A $A_DIGEST"

# 이제 B는 과거 결과다: 이력에 있지만 노드의 최신이 아니다.
finalize_policy /work/policy-b.csv
"$UI" start
B6="$(snap)"; C6="$(count)"
screen_activate upstream-revert || fail "the screen did not refuse policy B after going back to A"
unchanged "$B6" "$C6" "screen, policy B after going back to A"
"$UI" stop
OTHER_ORGS="$(docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc "select count(*) from pqcota_observations where observed_at >= '$T0' and org <> '$ORG'" | tr -d '[:space:]')"
OWN="$(docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc "select count(*) from pqcota_observations where observed_at >= '$T0' and org = '$ORG'" | tr -d '[:space:]')"
[ "$OTHER_ORGS" = 0 ] && [ "$OWN" -gt 0 ] || fail "the loads in this step were not all in $ORG (others $OTHER_ORGS, $ORG $OWN)"
echo "   A → B → A in $ORG only ($OWN observation records, none in another organization of this demo-only DB): A $A_DIGEST active again; B refused as a past result"

step "7) the old version (v0.25.0, built from its tag) on a copy of this workspace: does not start, changes nothing"
git -C "$REPO_DIR" rev-parse -q --verify 'refs/tags/v0.25.0^{commit}' >/dev/null || fail "the tag v0.25.0 is not in $REPO_DIR (git fetch --tags)"
OLDB="$(mktemp -d)"
git -C "$REPO_DIR" archive v0.25.0 | tar -x -C "$OLDB"
OLD_ARCH="$(docker exec "$CTL" uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
( cd "$OLDB" && CGO_ENABLED=0 GOOS=linux GOARCH="$OLD_ARCH" go build -o "$OLDB/bin/pqcaton-ui" ./inventory/cmd/pqcaton-ui \
    && CGO_ENABLED=0 GOOS=linux GOARCH="$OLD_ARCH" go build -o "$OLDB/bin/pqcaton-decide" ./inventory/cmd/pqcaton-decide )
docker cp -q "$OLDB/bin/pqcaton-ui" "$CTL:/usr/local/bin/pqcaton-ui-v025"
docker cp -q "$OLDB/bin/pqcaton-decide" "$CTL:/usr/local/bin/pqcaton-decide-v025"
rm -rf "$OLDB"
OLDWS=/work/ui-v025
docker exec "$CTL" bash -c "rm -rf $OLDWS && cp -a $WS $OLDWS"
FMT="$(docker exec "$CTL" python3 -c "import json; print(json.load(open('$OLDWS/.pqcaton/state.json'))['format'])")"
[ "$FMT" = 2 ] || fail "the state document is format $FMT after the activation, want 2"
old_measure() {
  docker exec "$CTL" bash -c "cd $OLDWS && echo tree \$({ find . -type f -print0 | sort -z | xargs -0 sha256sum; find . \( -type f -o -type d \) -printf '%p %m %s\n' | sort; } | sha256sum | cut -c1-16) \
    files \$(find . -type f | wc -l) receipts \$(find .pqcaton/receipts -type f | wc -l) txn \$(find .pqcaton/txn -type f 2>/dev/null | wc -l) \
    prepared \$(find . -name '*.pqcaton-*.tmp' | wc -l)"
}
B="$(old_measure)"
set +e
OUT="$(docker exec "$CTL" timeout 20 pqcaton-ui-v025 -workspace "$OLDWS" -no-browser -addr 127.0.0.1:8799 2>&1)"; RC=$?
set -e
[ "$RC" != 0 ] && [ "$RC" != 124 ] || fail "v0.25.0 pqcaton-ui did not refuse to start (exit $RC): $OUT"
grep -q "damaged or from another version" <<<"$OUT" || fail "v0.25.0 pqcaton-ui refused for another reason: $OUT"
if docker exec "$CTL" curl -fsS -o /dev/null http://127.0.0.1:8799/approve 2>/dev/null; then fail "something answers on the v0.25.0 screen port"; fi
echo "   v0.25.0 pqcaton-ui: exit $RC, $(grep -m1 -o 'state.json is damaged or from another version' <<<"$OUT")"
set +e
OUT="$(docker exec "$CTL" bash -c "a=\$(ls $OLDWS/session.scope-activation-*.json | grep -v report); timeout 20 pqcaton-decide-v025 close \$a -o $OLDWS/plan.json -org $ORG -state-dir $OLDWS/.pqcaton" 2>&1)"; RC=$?
set -e
[ "$RC" != 0 ] && grep -q "damaged or from another version" <<<"$OUT" || fail "v0.25.0 pqcaton-decide close did not stop at the state document (exit $RC): $OUT"
echo "   v0.25.0 pqcaton-decide close: exit $RC"
A="$(old_measure)"
[ "$A" = "$B" ] || fail "the old version changed the workspace copy: before $B, after $A"
echo "   unchanged (v0.25.0): $A"
docker exec "$CTL" rm -rf "$OLDWS" /usr/local/bin/pqcaton-ui-v025 /usr/local/bin/pqcaton-decide-v025

# 8) 01에서 실제 관측을 화면이 보내는 그대로 돌린다: 노드 하나를 멈춰 실패하는 관측, 그 노드를 되살려 성공하는 관측.
# 둘 다 끝난 뒤 이 실행의 표지(PQCATON_RUN=)를 가진 프로세스가 컨트롤러에 하나도 남지 않아야 하고, 「회수 필요」로 닫히지도
# 않아야 한다(v0.29.1, IC-U202: 한 번 비었다고 회수를 끝내지 않는다). 성공한 관측은 결과 폴더를 바꾸므로 맨 끝에 둔다.
step "8) real observations from 01: a failing one and a successful one leave no process of the run behind"
marked() {
  docker exec "$CTL" sh -c 'for e in /proc/[0-9]*/environ; do tr "\000" "\n" < "$e" 2>/dev/null | grep -q "^PQCATON_RUN=" && echo "${e%/environ}"; done' || true
}
observe_run() {  # observe_run <want state> — 01의 시작 양식을 보내고, 그 실행이 끝날 때까지 기다려 상태를 견준다.
  docker exec -i "$CTL" python3 - "$1" "$WS" <<'PY'
import html, json, os, re, sys, time, urllib.parse, urllib.request, http.cookiejar
want, ws = sys.argv[1], sys.argv[2]
base = "http://127.0.0.1:8765"
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
page = op.open(base + "/observe?lang=en").read().decode()
m = re.search(r'<form[^>]*action="/observe/run"[^>]*>(.*?)</form>', page, re.S)
if not m:
    sys.exit("01 offers no observation to start")
fields = {}
for tag in re.findall(r"<input[^>]*>", m.group(1)):
    name, value = re.search(r'name="([^"]*)"', tag), re.search(r'value="([^"]*)"', tag)
    if name:
        fields[name.group(1)] = html.unescape(value.group(1)) if value else ""
fields["window"] = "5"
runs = os.path.join(ws, "observations")
before = set(os.listdir(runs)) if os.path.isdir(runs) else set()
req = urllib.request.Request(base + "/observe/run?lang=en", data=urllib.parse.urlencode(fields).encode(),
    headers={"Origin": base, "Content-Type": "application/x-www-form-urlencoded"})
op.open(req).read()
# 끝남은 두 가지가 다 될 때다: 실행 기록(manifest)이 더는 running이 아니고, 화면이 다시 시작 양식을 내놓는다. 화면은 실행이
# 끝나자마자(정리 · 회수 전) 시작 양식을 내놓지만, 기록은 정리와 회수가 끝난 뒤 마지막으로 한 번 쓰이고 그 전까지 running이다.
# 그래서 기록이 running이 아닐 때 읽은 상태가 최종이다(회수가 끝내지 못했으면 그때 「회수 필요」로 적힌다).
deadline = time.time() + 600
while time.time() < deadline:
    time.sleep(2)
    new = sorted(set(os.listdir(runs)) - before) if os.path.isdir(runs) else []
    if not new:
        continue
    mf = os.path.join(runs, new[-1], "manifest.json")
    st = json.load(open(mf)).get("state") if os.path.exists(mf) else "running"
    if st == "running" or 'action="/observe/run"' not in op.open(base + "/observe?lang=en").read().decode():
        continue
    if st != want:
        sys.exit("observation %s ended %s, want %s" % (new[-1], st, want))
    print("   01: observation %s ended %s" % (new[-1], st))
    sys.exit(0)
sys.exit("the observation did not end in 10 minutes")
PY
}
"$UI" start >/dev/null
# 접근 정보(hosts.csv)는 ui.sh가 쓴 것이고 화면에서 저장한 적이 없다(밖에서 만든 파일). 아래 관측은 그 파일을 다시 저장하지
# 않고 돈다. 끝까지 바이트가 그대로인지 본다.
hosts_sha() { docker exec "$CTL" sha256sum "$WS/hosts.csv" | cut -d' ' -f1; }
HOSTS_SHA="$(hosts_sha)"
docker stop -t 2 pay-db >/dev/null
observe_run failed || fail "the observation with a stopped node did not end as failed"
# 실패한 실행은 01에 남는다: 끝난 뒤의 상태 조각은 화면을 새로 받게 할 뿐 02로 옮기지 않고, 01이 다시 하는 법을 적는다.
HDR_FAIL="$(docker exec "$CTL" curl -s -D - -o /dev/null 'http://127.0.0.1:8765/observe/run?lang=en&part=live&state=running' | tr -d '\r')"
grep -qi '^hx-refresh: true' <<<"$HDR_FAIL" || fail "after a failed observation the status part does not refresh 01"
if grep -qi '^hx-redirect:' <<<"$HDR_FAIL"; then fail "after a failed observation the screen is sent to 02"; fi
docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/observe?lang=en' | grep -q 'run it again' || fail "01 does not keep the failed run and how to run it again"
echo "   a failed observation stays on 01 (refresh, no move to 02) with how to run it again"
LEFT="$(marked)"; [ -z "$LEFT" ] || fail "processes of the failed observation were left: $LEFT"
echo "   after the failed observation: no process with the run marker"
docker start pay-db >/dev/null
# 준비 완료: 컨테이너가 돈다는 것만으로는 모자란다. hosts.csv의 모든 노드에서 sshd가 응답하고, 그 호스트 키(키 종류 · 값의
# 정규화한 집합)가 비지 않았으며 이미 받아 둔 키 집합에 모두 들어 있어야 성공 관측을 시작한다(관측은 SSH로 접속한다).
# 출력 줄의 순서에는 기대지 않는다.
nodes_ready() {
  docker exec "$CTL" sh -c 'tail -n +2 '"$WS"'/hosts.csv | while IFS=, read -r _ _ ip port _; do
    h=$ip; [ "$port" = 22 ] || h="[$ip]:$port"
    got=$(ssh-keyscan -T 2 -p "$port" "$ip" 2>/dev/null | awk "!/^#/ && NF>=3{print \$2\" \"\$3}" | sort -u)
    known=$(ssh-keygen -F "$h" 2>/dev/null | awk "!/^#/ && NF>=3{print \$2\" \"\$3}" | sort -u)
    [ -n "$got" ] || exit 1
    printf "%s\n" "$known" > /tmp/pqcaton-known.$$
    extra=$(printf "%s\n" "$got" | comm -23 - /tmp/pqcaton-known.$$)
    rm -f /tmp/pqcaton-known.$$
    [ -z "$extra" ] || exit 1
  done'
}
READY=""
for _ in $(seq 1 60); do nodes_ready && { READY=yes; break; }; sleep 1; done
[ -n "$READY" ] || fail "the nodes did not come back (sshd answering with the known host key) within 60 seconds"
echo "   pay-db is back: every node answers SSH with its known host key"
# 성공 관측 동안 컨트롤러와 노드마다 모든 프로세스의 명령줄을 모은다(서명 키가 명령줄에 실리지 않는지 본다). ps가 없는 노드도
# 있어 /proc를 읽는다.
NODES="$(docker exec "$CTL" sh -c "tail -n +2 $WS/hosts.csv | cut -d, -f1")"
cmdlines='while [ ! -e /tmp/pqcaton-e2e-stop ]; do for p in /proc/[0-9]*/cmdline; do tr "\000" " " < "$p" 2>/dev/null; echo; done >> /tmp/pqcaton-e2e-cmdlines; sleep 0.05; done'
for n in $CTL $NODES; do docker exec "$n" rm -f /tmp/pqcaton-e2e-cmdlines /tmp/pqcaton-e2e-stop; docker exec -d "$n" sh -c "$cmdlines"; done
observe_run done || fail "the observation with every node up did not end as done"
# 잘 끝난 실행은 02 대조의 「마지막 관측 실행」으로 옮겨 간다. 02가 대조에 쓴 결과와 그 실행을 적는다.
HDR_DONE="$(docker exec "$CTL" curl -s -D - -o /dev/null 'http://127.0.0.1:8765/observe/run?lang=en&part=live&state=running' | tr -d '\r')"
grep -qi '^hx-redirect: /survey?lang=en#last-run$' <<<"$HDR_DONE" || fail "after a successful observation the status part does not move to the last run on 02: $HDR_DONE"
SURVEY_DONE="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/survey?lang=en')"
grep -q 'id="last-run"' <<<"$SURVEY_DONE" && grep -q 'data-used="run"' <<<"$SURVEY_DONE" && grep -q 'Last observation run' <<<"$SURVEY_DONE" \
  || fail "02 does not show the results it used and the last observation run"
if grep -q 'data-last-run-other' <<<"$SURVEY_DONE"; then fail "02 says the last run is not the one whose results are used right after that run"; fi
docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/observe?lang=en' | grep -q 'href="/survey?lang=en#last-run" data-last-run-link' || fail "01 has no way to the last observation on 02"
echo "   a successful observation moves to the last run on 02, which names the results it used"
for n in $CTL $NODES; do docker exec "$n" touch /tmp/pqcaton-e2e-stop; done; sleep 1
LEFT="$(marked)"; [ -z "$LEFT" ] || fail "processes of the successful observation were left: $LEFT"
echo "   after the successful observation: no process with the run marker"

# 01의 실제 경로(v0.31.0): 노드 점검 → 작업 폴더 밖 임시 키 → 노드 표준 입력 → 서명 검증 → 결과 교체 → 임시 키 회수.
RUN="$(docker exec "$CTL" sh -c "ls -t $WS/observations | head -1")"
RLOG="$(docker exec "$CTL" cat "$WS/observations/$RUN/log.txt")"
grep -q "sudo check passed\|passed: the node is reached as root" <<<"$RLOG" || fail "01 did not check the nodes before making keys"
KDIR="$(sed -n 's/.*temporary signing keys for this run are in \([^ ]*\) (outside the workspace.*/\1/p' <<<"$RLOG")"
[ -n "$KDIR" ] || fail "01 did not say where the temporary signing keys were"
case "$KDIR" in "$WS"/*) fail "the temporary signing keys were inside the workspace: $KDIR" ;; esac
docker exec "$CTL" test ! -e "$KDIR" || fail "the temporary signing keys are still in $KDIR after the run"
docker exec "$CTL" test ! -e "$WS/observations/$RUN/run-keys.json" || fail "the key record is still in the run directory"
SIGNED="$(grep -c "signature checked (key " <<<"$RLOG")"
FILES="$(docker exec "$CTL" sh -c "ls $WS/results | grep -c '\.json'")"
[ "$SIGNED" -ge 1 ] && [ "$SIGNED" = "$FILES" ] || fail "signatures checked for $SIGNED files, $FILES results are current"
echo "   01: every node checked, keys made in $KDIR (outside the workspace) and removed, $SIGNED results signature-checked and current"
# 키 값이 어디에도 없어야 한다: 모은 명령줄(컨트롤러 · 노드), 노드의 임시 폴더 · Ansible 자리, 작업 폴더 전체, 화면 로그.
PRIVS="$(docker exec "$CTL" sh -c "sed -n 's/^PQCOTA_SIGN_KEY=//p' $CKEYS/*.key")"
[ "$(wc -l <<<"$PRIVS")" -ge 3 ] || fail "cannot read the demo collector keys"
docker exec -i "$CTL" sh -c "cat > /tmp/pqcaton-e2e-privs" <<<"$PRIVS"
docker exec "$CTL" sh -c "grep -rlFf /tmp/pqcaton-e2e-privs /tmp/pqcaton-e2e-cmdlines $WS /work/ui.log 2>/dev/null" && fail "a collector signing key was found on the controller (command lines, workspace or screen log)"
for n in $NODES; do
  docker exec -i "$n" sh -c "cat > /tmp/pqcaton-e2e-privs" <<<"$PRIVS"
  docker exec "$n" sh -c 'grep -rlFf /tmp/pqcaton-e2e-privs /tmp /root/.ansible 2>/dev/null | grep -v "^/tmp/pqcaton-e2e-privs$"' && fail "a collector signing key was found on node $n (command lines, /tmp or ~/.ansible)"
  docker exec "$n" sh -c 'ls -d /tmp/pqcaton-observe-* 2>/dev/null' && fail "a staging folder was left on node $n"
  docker exec "$n" rm -f /tmp/pqcaton-e2e-privs /tmp/pqcaton-e2e-cmdlines /tmp/pqcaton-e2e-stop
done
docker exec "$CTL" rm -f /tmp/pqcaton-e2e-privs /tmp/pqcaton-e2e-cmdlines /tmp/pqcaton-e2e-stop
echo "   no collector signing key in the command lines collected during the run (controller, $(wc -w <<<"$NODES") nodes), node /tmp or ~/.ansible, the workspace or the screen log"
# 상류 적재도 같은 판정: 01 결과는 결합 형식으로 통과하고, 서명 뒤 바꾼 사본은 거절한다(저장하지 않는 -verify-keys).
VK="$(docker exec "$CTL" sed -n 's/^PQCOTA_VERIFY_KEY=//p' "$CKEYS/verify.pub")"
docker exec -e PQCOTA_VERIFY_KEY="$VK" "$CTL" pqcota-ingest -verify-keys "$WS/results" >/dev/null || fail "pqcota-ingest -verify-keys refused the results 01 made"
docker exec "$CTL" sh -c "rm -rf /tmp/pqcaton-e2e-tamper && cp -r $WS/results /tmp/pqcaton-e2e-tamper"
docker exec -i "$CTL" python3 - <<'PY' || fail "could not make the changed copy"
import glob, json
p = sorted(glob.glob("/tmp/pqcaton-e2e-tamper/*-net.json"))[0]
d = json.load(open(p))
e = d["envelope"]
k = "collectorVersion" if "collectorVersion" in e else "collector_version"
e[k] = str(e.get(k, "")) + "-changed"
json.dump(d, open(p, "w"))
PY
if docker exec -e PQCOTA_VERIFY_KEY="$VK" "$CTL" pqcota-ingest -verify-keys /tmp/pqcaton-e2e-tamper >/dev/null 2>&1; then fail "pqcota-ingest -verify-keys passed a result changed after signing"; fi
docker exec "$CTL" rm -rf /tmp/pqcaton-e2e-tamper
echo "   pqcota-ingest -verify-keys (bound to collector IDs) passes the results 01 made and refuses a copy changed after signing"
# 확인을 통과한 그 결과를 실제로 적재한다: 적재 역할 · PQCOTA_AUTO_DDL=0 · 같은 공개 키 · 판정 조직 · 활성 정책. 결과는 모두
# 받아들여지고(서명 거절 0), 관측한 노드마다 판정 조직에 관측 기록이 하나씩 늘며, 다른 조직에는 늘지 않아야 한다.
T8="$(docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc 'select now()' | tr -d '\n')"
ING8="$(docker exec -e PQCOTA_DSN="$INGEST_DSN" -e PQCOTA_AUTO_DDL=0 -e PQCOTA_ORG="$ORG" -e PQCOTA_VERIFY_KEY="$VK" "$CTL" \
  pqcota-ingest -scope-assets "$WS/scope-assets.csv" "$WS/results")" || { echo "$ING8" | tail -5; fail "the results 01 made were not ingested"; }
SUM8="$(grep -o 'ingest result: .*' <<<"$ING8")"
echo "   $SUM8"
ACC8="$(sed -n 's/^ingest result: accepted \([0-9]*\) .*/\1/p' <<<"$SUM8")"
REJ8="$(sed -n 's/.* signature-rejected \([0-9]*\) .*/\1/p' <<<"$SUM8")"
NODES8="$(sed -n 's/.* → \([0-9]*\) nodes observed.*/\1/p' <<<"$SUM8")"
[ "$ACC8" = "$FILES" ] && [ "$REJ8" = 0 ] && [ -n "$NODES8" ] || fail "ingest of the results 01 made: accepted ${ACC8:-?} of $FILES, signature-rejected ${REJ8:-?}"
OWN8="$(docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc "select count(*) from pqcota_observations where observed_at >= '$T8' and org = '$ORG'" | tr -d '[:space:]')"
OTHER8="$(docker exec pqcota-demo-pg psql -U postgres -d pqcota -tAc "select count(*) from pqcota_observations where observed_at >= '$T8' and org <> '$ORG'" | tr -d '[:space:]')"
[ "$OWN8" = "$NODES8" ] && [ "$OTHER8" = 0 ] || fail "ingesting the results 01 made added $OWN8 observation records to $ORG (want $NODES8, one per node) and $OTHER8 elsewhere"
echo "   ingested as pqcota_ingest (PQCOTA_AUTO_DDL=0, the same trusted keys): $ACC8 results accepted, $OWN8 observation records in $ORG (one per node), none elsewhere"
# 8b) 접근 정보의 노드 ID는 지금 선언에 있어야 한다.
#   - 위의 두 관측은 밖에서 만든 hosts.csv를 다시 저장하지 않고 돌았고, 파일은 바이트까지 그대로다.
#   - 화면을 연 뒤 선언에서 노드 이름을 바꾸면, 예전 화면이 보낸 시작 요청은 지금 선언으로 다시 검사돼 409로 막힌다. 실행 자리가
#     생기지 않고(노드에 접속하지 않았다) 이 실행의 프로세스도 없으며, hosts.csv는 그대로다. 시험이 끝나면 선언을 되돌린다.
[ "$(hosts_sha)" = "$HOSTS_SHA" ] || fail "hosts.csv changed during the observations although nothing was saved"
OBSERVE8="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/observe?lang=en')"
if grep -q 'data-targets="orphans"' <<<"$OBSERVE8"; then fail "01 shows a row outside the declaration for the demo hosts.csv"; fi
READY8="$(grep -o 'data-target-access="true"' <<<"$OBSERVE8" | wc -l | tr -d ' ')"
[ "$READY8" = "$(wc -w <<<"$NODES" | tr -d ' ')" ] || fail "01 shows $READY8 declared nodes with access details, hosts.csv has $(wc -w <<<"$NODES")"
echo "   01: the external hosts.csv was used as it is ($READY8 declared nodes ready, no save) and is byte-identical after a failed and a successful observation"
docker exec -i "$CTL" python3 - "$WS" <<'PY' || fail "a start request sent after a declared node was renamed was not refused before any remote work"
import html, json, os, re, sys, urllib.error, urllib.parse, urllib.request, http.cookiejar
ws = sys.argv[1]
base = "http://127.0.0.1:8765"
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
# 예전 화면: 이름을 바꾸기 전에 받은 시작 양식.
page = op.open(base + "/observe?lang=en").read().decode()
m = re.search(r'<form[^>]*action="/observe/run"[^>]*>(.*?)</form>', page, re.S)
if not m:
    sys.exit("01 offers no observation to start before the rename")
fields = {}
for tag in re.findall(r"<input[^>]*>", m.group(1)):
    name, value = re.search(r'name="([^"]*)"', tag), re.search(r'value="([^"]*)"', tag)
    if name:
        fields[name.group(1)] = html.unescape(value.group(1)) if value else ""
fields["window"] = "5"
node = open(os.path.join(ws, "hosts.csv")).read().splitlines()[1].split(",")[0]
dpath = os.path.join(ws, "declaration.json")
original = open(dpath, "rb").read()
runs = os.path.join(ws, "observations")
before = set(os.listdir(runs))
d = json.loads(original)
if not any(n.get("name") == node for n in d["nodes"]):
    sys.exit("the declaration has no node named " + node)
for n in d["nodes"]:
    if n.get("name") == node:
        n["name"] = node + "-renamed"
try:
    with open(dpath, "w") as f:
        json.dump(d, f)
    req = urllib.request.Request(base + "/observe/run?lang=en", data=urllib.parse.urlencode(fields).encode(),
        headers={"Origin": base, "Content-Type": "application/x-www-form-urlencoded"})
    try:
        r = op.open(req)
        sys.exit("the start request was accepted (%d) although %s is no longer declared" % (r.status, node))
    except urllib.error.HTTPError as e:
        body = e.read().decode()
        if e.code != 409 or "run-hosts-undeclared" not in body:
            sys.exit("start = %d without run-hosts-undeclared" % e.code)
    after = set(os.listdir(runs))
    if after != before:
        sys.exit("a run directory was created: %s" % sorted(after - before))
    page = op.open(base + "/observe?lang=en").read().decode()
    edit = op.open(base + "/decl?lang=en").read().decode()
    if 'data-targets="orphans"' not in page or 'data-orphan-id="%s"' % node not in edit or 'action="/observe/run"' in page:
        sys.exit("01 does not tell of a row outside the declaration, the edit screen does not show it, or 01 still offers to start")
    print("   01: after renaming %s in the declaration, the start request from the earlier screen is refused run-hosts-undeclared (409); no run directory was created" % node)
finally:
    with open(dpath, "wb") as f:
        f.write(original)
PY
LEFT="$(marked)"; [ -z "$LEFT" ] || fail "processes were started by the refused observation: $LEFT"
[ "$(hosts_sha)" = "$HOSTS_SHA" ] || fail "hosts.csv changed after the refused start"
docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/observe?lang=en' | grep -q 'action="/observe/run"' || fail "01 does not offer to start again after the declaration was restored"
echo "   hosts.csv is byte-identical after the refused start ($HOSTS_SHA); the declaration was restored"

# 8c) 운영자의 경로로 노드 이름을 바꾼다: 노드를 고치는 화면에서 노드 ID를 바꿔 저장한 뒤, 실제 서명 관측을 돌리고 02 대조를
# 본다.
#   - 노드를 고치는 화면의 저장 한 번이 선언의 노드 이름 · 그 노드의 통신 엣지 양끝 · 접근 정보의 그 행을 함께 새 ID로 바꾼다.
#   - 관측 결과가 새 노드 ID로 선언에 붙는다: 옛 이름의 자산 줄이 없고, 새 이름의 자산이 이름을 바꾸기 전과 같은 상태다.
#     이름 변경 때문에 UNDECLARED · UNOBSERVED 쌍이 생기지 않는다(자산의 세 수가 바꾸기 전과 같다).
survey_assets() {  # 02 대조의 자산 줄을 「상태 노드 런타임 컴포넌트」로. 컴포넌트 칸의 덧붙은 표시는 뺀다.
  docker exec -i "$CTL" python3 - <<'PY'
import html, re, urllib.request
page = urllib.request.urlopen("http://127.0.0.1:8765/survey?lang=en").read().decode()
rows = re.findall(r'<tr><td[^>]*>([A-Z_]+)</td><td>[0-9.]+</td><td><code>([^<]*)</code></td><td>([^<]*)</td><td>\s*([^<]*?)\s*(?:<span|</td>)', page)
for st, node, rt, comp in sorted(rows):
    print(st, html.unescape(node), html.unescape(rt), html.unescape(comp))
PY
}
ASSETS_BEFORE="$(survey_assets)"
[ -n "$ASSETS_BEFORE" ] || fail "02 shows no asset rows before the rename"
RENAME_FROM="pay-db"; RENAME_TO="pay-db-01"
grep -q " $RENAME_FROM " <<<"$ASSETS_BEFORE" || fail "02 has no asset of $RENAME_FROM before the rename"
docker exec -i "$CTL" python3 - "$WS" "$RENAME_FROM" "$RENAME_TO" <<'PY' || fail "renaming a node on the node screen did not move its edges and its access row in one save"
import hashlib, html, http.cookiejar, os, re, sys, urllib.error, urllib.parse, urllib.request
ws, old, new = sys.argv[1], sys.argv[2], sys.argv[3]
base = "http://127.0.0.1:8765"
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
hosts = os.path.join(ws, "hosts.csv")
sha = lambda: hashlib.sha256(open(hosts, "rb").read()).hexdigest()

def form(page, action):
    m = re.search(r'<form[^>]*action="' + re.escape(action) + r'"[^>]*>(.*?)</form>', page, re.S)
    if not m:
        sys.exit("no form posting to " + action)
    out = {}
    for tag in re.findall(r"<input[^>]*>", m.group(1)):
        n, v = re.search(r' name="([^"]*)"', tag), re.search(r' value="([^"]*)"', tag)
        if n and 'type="checkbox"' not in tag:
            out[html.unescape(n.group(1))] = html.unescape(v.group(1)) if v else ""
    for name, body in re.findall(r'<select[^>]* name="([^"]*)"[^>]*>(.*?)</select>', m.group(1), re.S):
        opts = re.findall(r'<option value="([^"]*)"( selected)?', body)
        pick = [o for o, sel in opts if sel] or [o for o, _ in opts[:1]]
        out[html.unescape(name)] = html.unescape(pick[0]) if pick else ""
    return out

def post(path, fields):
    req = urllib.request.Request(base + path, data=urllib.parse.urlencode(fields).encode(),
        headers={"Origin": base, "Content-Type": "application/x-www-form-urlencoded"})
    try:
        r = op.open(req)
        return r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()

import json
before, raw = sha(), open(hosts).read()
dpath = os.path.join(ws, "declaration.json")
ends = lambda name: sum((e["src"] == name) + (e["dst"] == name) for e in json.load(open(dpath))["edges"])
had = ends(old)
# 노드 하나를 고치는 화면에서 노드 ID만 바꿔 저장한다. 통신 엣지와 접속 행은 화면이 같은 저장에서 옮긴다.
page = op.open(base + "/decl?lang=en&node=" + urllib.parse.quote(old)).read().decode()
if had and 'data-rename-edges=' not in page:
    sys.exit("the node screen does not say how many edges follow a new node ID")
decl = form(page, "/decl/save")
hit = [k for k, v in decl.items() if k.startswith("node.was.") and v == old]
if len(hit) != 1:
    sys.exit("the node form has %d nodes that were %s" % (len(hit), old))
decl["node.name." + hit[0][len("node.was."):]] = new
st, body = post("/decl/save?lang=en", decl)
if st != 200:
    sys.exit("saving the node = %d" % st)
if ends(old) != 0 or ends(new) != had:
    sys.exit("the edges did not follow the new node ID: %d ends still name %s, %d name %s, want %d" % (ends(old), old, ends(new), new, had))
after = open(hosts).read()
want = "\n".join((new + l[len(old):]) if l.startswith(old + ",") else l for l in raw.split("\n"))
if after != want or after == raw:
    sys.exit("the save changed more than the ID of that access row:\n%s\nwant\n%s" % (after, want))
page = op.open(base + "/observe?lang=en").read().decode()
if 'data-targets="orphans"' in page or 'data-host-node="%s" data-host-access="true"' % new not in page or 'action="/observe/run"' not in page:
    sys.exit("after the rename 01 shows a row outside the declaration, lacks the new node with access, or does not offer to start")
print("   01: %s renamed to %s on the node screen in one save: %d edge ends and the access row followed, only the ID of that row changed in hosts.csv" % (old, new, had))
PY
observe_run done || fail "the observation after the rename did not end as done"
ASSETS_AFTER="$(survey_assets)"
if grep -q " $RENAME_FROM " <<<"$ASSETS_AFTER"; then echo "$ASSETS_AFTER" | sed 's/^/   /'; fail "02 still has an asset row under the old name $RENAME_FROM"; fi
EXPECT_AFTER="$(sed "s/ $RENAME_FROM / $RENAME_TO /" <<<"$ASSETS_BEFORE" | sort)"
if [ "$(sort <<<"$ASSETS_AFTER")" != "$EXPECT_AFTER" ]; then
  diff <(echo "$EXPECT_AFTER") <(sort <<<"$ASSETS_AFTER") | sed 's/^/   /'
  fail "after the rename the assets of 02 are not the ones from before with the node renamed"
fi
SURVEY8="$(docker exec "$CTL" curl -fsS 'http://127.0.0.1:8765/survey?lang=en')"
if grep -o 'data-survey-absent[^<]*<' <<<"$SURVEY8" | grep -q "$RENAME_TO"; then fail "02 says $RENAME_TO is not in the results used"; fi
grep -q 'data-used="run"' <<<"$SURVEY8" || fail "02 does not say which observation its results came from"
echo "   02: the results are tied to $RENAME_TO; $(wc -l <<<"$ASSETS_AFTER" | tr -d ' ') asset rows, the same states as before the rename ($(grep -c '^CONFIRMED ' <<<"$ASSETS_AFTER") confirmed · $(grep -c '^UNDECLARED ' <<<"$ASSETS_AFTER") undeclared · $(grep -c '^UNOBSERVED ' <<<"$ASSETS_AFTER") unobserved), none under $RENAME_FROM"
"$UI" stop >/dev/null

echo
echo "✅ e2e: policy activation passed (A $A_DIGEST → B $B_DIGEST → A again)"
