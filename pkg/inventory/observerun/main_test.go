// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package observerun

// 실행부 시험의 준비. 화면 없이 Runner를 직접 몬다. 가짜 ansible-playbook과, 감독 · 서명 도우미로 다시 뜨는 이 시험 바이너리를 쓴다.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/sign"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestMain(m *testing.M) {
	// 가짜 ansible-playbook은 FAKE_* 변수로 움직인다. 제품의 허용 목록에는 없으므로 시험 바이너리에서만 더한다. 임시 키 자리는
	// 감독(다른 프로세스)까지 닿도록 환경 변수로 바꾼다.
	EnvKeepPrefixes = append(EnvKeepPrefixes, "FAKE_")
	if base := os.Getenv("PQCATON_TEST_KEY_BASE"); base != "" {
		runKeyBase = func() string { return base }
	}
	if len(os.Args) == 4 && os.Args[1] == SuperviseFlag {
		beforeSupervise()
		os.Exit(Supervise(os.Args[2], os.Args[3]))
	}
	if len(os.Args) >= 5 && os.Args[1] == "-test-sign" {
		os.Exit(testSign(os.Args[2], os.Args[3], os.Args[4], os.Args[5:]))
	}
	if len(os.Args) == 2 && testModes[os.Args[1]] != nil {
		testModes[os.Args[1]]()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// beforeSupervise: 감독으로 다시 뜬 시험 바이너리가 감독을 돌기 전에 부른다. 시험 파일이 채운다(IC-U205).
var beforeSupervise = func() {}

// testModes: 시험이 이 시험 바이너리를 다른 모양의 프로세스로 띄울 때 쓰는 모드(플랫폼별 시험 파일이 더 채운다).
// -test-sleep은 오래 도는 프로세스다. /bin/sleep과 달리 플랫폼 바이너리가 아니라 macOS에서도 환경(표지)이 읽힌다.
var testModes = map[string]func(){"-test-sleep": func() { time.Sleep(300 * time.Second) }}

// testSign: 가짜 ansible-playbook이 수집기 대신 서명된 결과를 내게 하는 도우미(`-test-sign <키 파일> <수집기 ID> <노드> [tamper]`).
func testSign(keyFile, collector, node string, rest []string) int {
	priv, err := os.ReadFile(keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "test-sign: cannot read the key file")
		return 2
	}
	r := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{CollectorId: collector, CollectorVersion: "v0.16.0", TargetNodeId: node}}
	if len(rest) > 0 && rest[0] == "other" {
		r.Envelope.CollectorVersion = "v0.16.1" // 서명이 맞는 다른 결과
	}
	if err := sign.SignAll(string(priv), []*discoveryv1.CollectionResult{r}); err != nil {
		fmt.Fprintln(os.Stderr, "test-sign: cannot sign")
		return 2
	}
	if len(rest) > 0 && rest[0] == "tamper" {
		r.Envelope.CollectorVersion = "v9.9.9"
	}
	b, _ := protojson.Marshal(r)
	fmt.Println(string(b))
	return 0
}

// fakeAnsible: ansible-playbook 대신 부를 스크립트. 화면(감독)이 넘긴 인자 그대로 받아 vars.json에서 자리를 읽는다.
//
//   - check.yml: 별칭(n1, n2…)마다 `sudo -n -l` 결과를 점검 자리에 쓴다. FAKE_MODE가 sudolog면 n2가 입출력 기록을 켠 정책,
//     noanswer면 n2의 답이 없다.
//   - observe.yml: run-keys.json에서 임시 키 파일의 경로를 읽어, 별칭마다 모드대로 **서명된** 결과를 쓴다(서명은 시험 바이너리의
//     -test-sign). unsigned · wrongkey(다른 ID의 키) · tamper(서명 뒤 변조)는 서명 검증을 지나지 못하는 결과를 쓴다.
//
// 받은 인자와 환경 전체, 임시 키 폴더 · 파일의 권한을 FAKE_OUT에 가리지 않은 채 남긴다(키가 환경 · 명령줄에 없는지 시험이 본다).
// 비밀번호가 든 인벤토리 줄은 **일부러 그대로 찍는다**(화면이 가리는지 본다).
const fakeAnsible = `#!/bin/sh
# orphan: 세션을 떼어 나간(가능하면) 자식을 남긴다. 시험 바이너리를 쓴다 — /bin/sleep은 macOS에서 환경이 안 보이는
# 플랫폼 바이너리라 표지로 증명되지 않는다(그 경우는 IC-U138이 따로 잰다).
orphan() {
  if command -v setsid >/dev/null; then setsid "$FAKE_HELPER" -test-sleep >/dev/null 2>&1 &
  else "$FAKE_HELPER" -test-sleep >/dev/null 2>&1 & fi
}
[ "$1" = "-i" ] && [ "$2" = "targets.yml" ] && [ "$3" = "-e" ] && [ "$4" = "@vars.json" ] || { echo "bad args: $*"; exit 9; }
book=$5; keys=""
if [ "$5" = "-e" ]; then keys=${6#@}; book=$7; fi
{ echo "BOOK=$book ARGS=$*"; env; echo "---"; } >> "$FAKE_OUT/env.txt"
echo "BOOK=$book NODES=$(sed -n "s/.*pqcaton_node: !unsafe '\(.*\)'\$/\1/p" targets.yml | tr '\n' ' ')" >> "$FAKE_OUT/targets.txt"
aliases=$(sed -n 's/^    \(n[0-9]*\):$/\1/p' targets.yml)
if [ "$book" = "cleanup.yml" ]; then
  grep -q 'state: absent' cleanup.yml && echo "CLEANUP ran"
  if [ -n "${PQCOTA_DSN:-}" ]; then echo "CLEANUP DSN_ENV=set"; else echo "CLEANUP DSN_ENV=none"; fi
  if [ "$FAKE_CLEANUP" = "orphan" ]; then orphan; fi
  exit 0
fi
if [ "$book" = "check.yml" ]; then
  cd=$(sed -n 's/.*"check_dir":"\([^"]*\)".*/\1/p' vars.json)
  echo "CHECK ran CONFIG=$(basename "$ANSIBLE_CONFIG")"
  [ "$FAKE_MODE" = "hang-check" ] && { echo "HANGING"; sleep 300 & wait; }
  for a in $aliases; do
    if [ "$FAKE_MODE" = "noanswer" ] && [ "$a" = "n2" ]; then continue; fi
    if [ "${FAKE_ROOT:-}" = "$a" ]; then printf 'uid=0\n\n\n\n' > "$cd/$a.txt"; continue; fi
    extra=""; [ "$FAKE_MODE" = "sudolog" ] && [ "$a" = "n2" ] && extra=", log_input"
    printf 'uid=1000\n0\nMatching Defaults entries for ops on node:\n    env_reset%s\n\nUser ops may run the following commands on node:\n    (ALL) NOPASSWD: ALL\n\n' "$extra" > "$cd/$a.txt"
  done
  exit 0
fi
[ "$book" = "observe.yml" ] || { echo "bad playbook: $book"; exit 9; }
[ -n "$keys" ] && [ -f "$keys" ] || { echo "no key record"; exit 9; }
rd=$(sed -n 's/.*"results_dir":"\([^"]*\)".*/\1/p' vars.json)
win=$(sed -n 's/.*"netcap_window":\([0-9]*\).*/\1/p' vars.json)
kdir=$(sed -n 's/.*"pqcaton_key_dir": *"\([^"]*\)".*/\1/p' "$keys")
ko=$(sed -n 's/.*"openssl-collector": *"\([^"]*\)".*/\1/p' "$keys")
kn=$(sed -n 's/.*"network-collector": *"\([^"]*\)".*/\1/p' "$keys")
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }
{ echo "KEYDIR=$kdir"; echo "DIRMODE=$(mode "$kdir")"; echo "OPENSSL_MODE=$(mode "$ko")"; echo "NETWORK_MODE=$(mode "$kn")"; } > "$FAKE_OUT/keys.txt"
echo "PLAY [pqcaton observation] window=$win"
echo "INI_MODE=$(mode targets.yml)"
grep 'ansible_ssh_pass' targets.yml
grep -q 'name: pqcaton observation' observe.yml && echo "PLAYBOOK=embedded"
echo "SSH_ARGS=$(sed -n 's/^ssh_args = //p' "$ANSIBLE_CONFIG") MARKED=${PQCATON_RUN:+yes}"
if [ -n "${PQCOTA_DSN:-}" ]; then echo "OBSERVE DSN_ENV=set"; else echo "OBSERVE DSN_ENV=none"; fi
if [ "$FAKE_MODE" = "escape" ]; then orphan; fi
[ -n "${FAKE_SLEEP:-}" ] && sleep "$FAKE_SLEEP"
res() { printf '{"envelope":{"collectorId":"%s","targetNodeId":"%s"}}' "$1" "$2"; }
sign() { "$FAKE_HELPER" -test-sign "$@"; }
for a in $aliases; do
  node=$(sed -n "/^    $a:\$/{n;s/.*pqcaton_node: !unsafe '\(.*\)'\$/\1/p;}" targets.yml)
  sign "$ko" openssl-collector "$node" > "$rd/$a-openssl.json"
  case "$FAKE_MODE" in
  fail) echo "fatal: [$a]: UNREACHABLE!"; exit 2 ;;
  hang) echo "HANGING"; sleep 300 & wait ;;
  badjson) echo 'ERROR: collector crashed' > "$rd/$a-openssl.json" ;;
  wrongnode) sign "$ko" openssl-collector other-node > "$rd/$a-openssl.json" ;;
  wrongcollector) sign "$kn" network-collector "$node" > "$rd/$a-openssl.json" ;;
  unsigned) [ "$a" = "n2" ] && res openssl-collector "$node" > "$rd/$a-openssl.json" ;;
  wrongkey) [ "$a" = "n2" ] && sign "$kn" openssl-collector "$node" > "$rd/$a-openssl.json" ;;
  tamper) [ "$a" = "n2" ] && sign "$ko" openssl-collector "$node" tamper > "$rd/$a-openssl.json" ;;
  jvmstatic)
    ld=$(sed -n 's/.*"logs_dir":"\([^"]*\)".*/\1/p' vars.json)
    echo "[jvmscan] native attach failed for pid=41: agent load failed → retrying with the JDK client" > "$ld/$a-jca.txt"
    echo "[jvmscan] static fallback pid=41: 12 providers (dynamic registrations are a blind spot — not observed)" >> "$ld/$a-jca.txt" ;;
  esac
  [ "$FAKE_MODE" = "incomplete" ] && [ "$a" = "${FAKE_SKIP:-n2}" ] && continue
  sign "$kn" network-collector "$node" > "$rd/$a-net.json"
  echo "collector note for $a" > "$(sed -n 's/.*"logs_dir":"\([^"]*\)".*/\1/p' vars.json)/$a-openssl.txt"
done
: > "$rd/n1-jca.jsonl"
echo "PLAY RECAP"
`

// oldResult: 관측을 돌리기 전부터 results/에 있던 결과(직접 넣은 것).
const oldResult = "old-openssl.json"

// hostsCSV: 시험 접근 정보. web은 키, db는 비밀번호로 붙는다.
const hostsCSV = "node_id,name,ip,port,ssh_user,ssh_key,ssh_pass,os,connection\n" +
	"web,Web,10.0.0.2,22,deploy,/home/me/.ssh/id_ed25519,,linux,ssh\n" +
	"db,DB,10.0.0.9,22,deploy,,s3cret-pw,linux,ssh\n"

// testRun: 시험용 실행부와 그 자리들.
type testRun struct {
	*Runner
	ws, results, hosts string
}

// runReady: 관측을 시작할 수 있게 갖춘 실행부. 작업 폴더(results/ · hosts.csv), 가짜 ansible-playbook과 Linux 수집기 폴더,
// 이전 결과 하나, 수집기 서명 키와 신뢰할 공개 키, 임시 키 자리를 둔다.
func runReady(t *testing.T, mode string) *testRun {
	t.Helper()
	tr := &testRun{ws: t.TempDir()}
	tr.results = filepath.Join(tr.ws, "results")
	tr.hosts = filepath.Join(tr.ws, "hosts.csv")
	if err := os.MkdirAll(tr.results, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tr.hosts, []byte(hostsCSV), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tr.results, oldResult), []byte(`{"envelope":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fake := filepath.Join(bin, "ansible-playbook")
	if err := os.WriteFile(fake, []byte(fakeAnsible), 0o755); err != nil {
		t.Fatal(err)
	}
	oldAnsible := ansibleCommand
	ansibleCommand = fake
	t.Setenv("FAKE_MODE", mode)
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_HELPER", helper)
	collectors := t.TempDir()
	linux := filepath.Join(collectors, "linux-amd64")
	if err := os.MkdirAll(linux, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"pqcota-nodescan", "pqcota-netcap", "pqcota-jvmscan"} {
		if err := os.WriteFile(filepath.Join(linux, n), []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	keys, verify := collectorKeyDir(t, idOpenSSL, idNetwork, idJVM)
	base := t.TempDir()
	oldBase := runKeyBase
	runKeyBase = func() string { return base }
	t.Setenv("PQCATON_TEST_KEY_BASE", base)
	t.Setenv("FAKE_OUT", t.TempDir())
	tr.Runner = New(Config{
		ResultsDir: tr.results, Collectors: collectors, CollectorKeys: keys, CollectorVerify: verify, KeyHome: tr.ws,
		LoadHosts: func() ([]inventory.Host, error) {
			b, err := os.ReadFile(tr.hosts)
			if err != nil {
				return nil, err
			}
			return inventory.ParseHosts(bytes.NewReader(b))
		},
		CheckHosts: func([]inventory.Host) error { return nil },
		Ansible:    func() string { return ansibleCommand },
		Log:        &bytes.Buffer{},
	})
	t.Cleanup(func() {
		tr.Shutdown()
		runKeyBase = oldBase
		ansibleCommand = oldAnsible
	})
	return tr
}

// waitRun: 실행이 끝나고 정리까지 마치기를 기다린다(최대 15초).
func waitRun(t *testing.T, r *Runner) *Status {
	t.Helper()
	r.mu.Lock()
	j := r.job
	r.mu.Unlock()
	if j == nil {
		t.Fatal("nothing ran")
	}
	select {
	case <-j.done:
	case <-time.After(15 * time.Second):
		t.Fatal("the observation did not finish")
	}
	return r.Status()
}

// startAndWait: 관측 구간 5초로 시작하고 끝나기를 기다린다.
func startAndWait(t *testing.T, r *Runner) *Status {
	t.Helper()
	if err := r.Start(5); err != nil {
		t.Fatal(err)
	}
	return waitRun(t, r)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// runDir: 마지막 실행의 작업 자리.
func runDir(t *testing.T, r *Runner) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job.dir
}

// keygenV016: pqcota-keygen v0.16.0의 출력 꼴(서명 키 줄과, 수집기 ID에 묶인 검증 줄).
func keygenV016(t *testing.T, collector string) (text, pub string) {
	t.Helper()
	pub, priv, err := sign.Generate()
	if err != nil {
		t.Fatal(err)
	}
	text = "# sign on the node scanner: export PQCOTA_SIGN_KEY=<priv>\nPQCOTA_SIGN_KEY=" + priv + "\n\n" +
		"# verify at central ingest, bound to the collector ID (comma-separated for several): export PQCOTA_VERIFY_KEY=<collector-id>:<pub>\n"
	return text + "PQCOTA_VERIFY_KEY=" + collector + ":" + pub + "\n", pub
}

// collectorKeyDir: 수집기 서명 키 폴더(0700, 작업 폴더 밖)에 ID마다 키를 두고, 그 공개 키들을 결합 형식으로 적은 신뢰할 공개 키
// 파일을 둔다. 폴더와 그 파일의 경로를 돌려준다.
func collectorKeyDir(t *testing.T, ids ...string) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "collector-keys")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var line []string
	for _, id := range ids {
		text, pub := keygenV016(t, id)
		if err := os.WriteFile(filepath.Join(dir, id+collectorKeyExt), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		line = append(line, id+":"+pub)
	}
	verify := filepath.Join(dir, "verify.pub")
	if err := os.WriteFile(verify, []byte("PQCOTA_VERIFY_KEY="+strings.Join(line, ",")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, verify
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
