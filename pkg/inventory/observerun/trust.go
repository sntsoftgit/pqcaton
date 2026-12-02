// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 수집기 서명 키와 신뢰할 공개 키(pqcota v0.15.0의 수집기 ID 결합). **어느 키를 신뢰할지, 결과의 서명이 유효한지는 실행의
// 판정이다.** 받은 결과로 results/를 바꿀 수 있는지가 여기에 달려 있으므로 실행부에 둔다. 화면은 이 판정(KeyState)을 받아 키의
// 상태와 운영자가 할 일을 그린다.
//
// **키는 수집기 ID마다 하나다.** 결과에 적히는 ID는 명령마다 정해져 있다(pqcota-nodescan → openssl-collector,
// pqcota-netcap → network-collector, pqcota-jvmscan → jvm-collector). 서명 키는 `pqcota-keygen -collector <ID>`의 출력이고, 신뢰할
// 공개 키는 적재에 주는 것과 같은 `PQCOTA_VERIFY_KEY=<ID>:<키>,…` 한 줄이다. 둘 다 작업 폴더 밖이다. 검증할 공개 키는 운영자가 둔
// 파일에서만 가져오고, 개인 키에서 뽑아 쓰지 않는다.

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/sign"
)

const collectorKeyExt = ".key"

// 01이 돌리는 수집기의 ID. 결과 파일의 종류(collectorOf)와 같은 이름이다.
const (
	idOpenSSL = "openssl-collector"
	idNetwork = "network-collector"
	idJVM     = "jvm-collector"
)

// neededCollectorIDs: 이번 관측이 서명 키를 넘길 수집기. Linux 노드는 OpenSSL과 네트워크, collector.jar가 있으면 JVM도.
func neededCollectorIDs(jar bool) []string {
	ids := []string{idOpenSSL, idNetwork}
	if jar {
		ids = append(ids, idJVM)
	}
	return ids
}

// collectorKey: 서명 키 하나의 점검 결과. State가 KeyOK가 아니면 Private · Public은 비어 있다.
type collectorKey struct {
	ID      string
	Path    string
	State   KeyState
	Private string
	Public  string
}

// dirProblem: 서명 키 폴더의 점검. 링크가 아니고, 이 사용자의 것이고, 소유자만 들어가며, 작업 폴더 밖이어야 한다.
func dirProblem(home, dir string) KeyState {
	if dir == "" {
		return KeyNotGiven
	}
	fi, err := os.Lstat(dir)
	switch {
	case err != nil && os.IsNotExist(err):
		return KeyMissing
	case err != nil:
		return KeyUnreadable
	case fi.Mode()&os.ModeSymlink != 0:
		return KeyLink
	case !fi.IsDir():
		return KeyUnreadable
	case home != "" && inside(home, dir):
		return KeyInside
	case !ownedByMe(fi):
		return KeyOwner
	case fi.Mode().Perm()&0o077 != 0:
		return KeyOpen
	}
	return KeyOK
}

// readCollectorKey: <dir>/<id>.key를 읽어 점검한다. 파일 규칙은 승인 키와 같다(링크 · 작업 폴더 안 · 소유자 · 하드 링크 · 0600).
// 내용은 `pqcota-keygen -collector <id>`의 출력이어야 한다: 개인 키 줄과, 같은 ID에 묶인 검증 줄이 있고 둘이 같은 키쌍이다.
// 플래그 없이 만든 키(승인 키 꼴)는 받지 않는다.
func readCollectorKey(home, dir, id string) collectorKey {
	k := collectorKey{ID: id, Path: filepath.Join(dir, id+collectorKeyExt)}
	if st := dirProblem(home, dir); st != KeyOK {
		k.State = st
		return k
	}
	fi, st := fileProblemIn(home, k.Path)
	if st != KeyOK {
		k.State = st
		return k
	}
	if fi.Mode().Perm()&0o077 != 0 {
		k.State = KeyOpen
		return k
	}
	b, err := os.ReadFile(k.Path)
	if err != nil {
		k.State = KeyUnreadable
		return k
	}
	line := publicKeyIn(b)
	gotID, pub, bound := strings.Cut(line, ":")
	switch {
	case !bound:
		k.State = KeyNotCollector
		return k
	case strings.TrimSpace(gotID) != id:
		k.State = KeyOtherCollector
		return k
	}
	raw, err := base64.StdEncoding.DecodeString(privateKeyIn(b))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		k.State = KeyBad
		return k
	}
	derived := base64.StdEncoding.EncodeToString(ed25519.PrivateKey(raw).Public().(ed25519.PublicKey))
	if strings.TrimSpace(pub) != derived {
		k.State = KeyMismatch
		return k
	}
	k.State, k.Private, k.Public = KeyOK, base64.StdEncoding.EncodeToString(raw), derived
	return k
}

// collectorVerify: 신뢰할 공개 키(verify.pub)의 점검 결과.
type collectorVerify struct {
	Path  string
	State KeyState
	Keys  map[string][]string // 수집기 ID → 허용하는 공개 키들(상류 sign.ParseCollectorKeys)
}

// readCollectorVerify: verify.pub을 읽는다. 다른 사용자가 고칠 수 있으면 거부하고(읽기는 허용), 개인 키가 들어 있으면 받지 않는다.
// 값은 상류 적재(`pqcota-ingest`)와 같은 파서로 읽고 **결합 형식만** 받는다. 옛 키 목록 꼴은 어느 키가 어느 수집기의 것인지 말하지 않는다.
func readCollectorVerify(home, p string) collectorVerify {
	v := collectorVerify{Path: p}
	if p == "" {
		v.State = KeyNotGiven
		return v
	}
	fi, st := fileProblemIn(home, p)
	if st != KeyOK {
		v.State = st
		return v
	}
	if fi.Mode().Perm()&0o022 != 0 {
		v.State = KeyUnwritable
		return v
	}
	b, err := os.ReadFile(p)
	if err != nil {
		v.State = KeyUnreadable
		return v
	}
	if strings.Contains(string(b), "PQCOTA_SIGN_KEY=") {
		v.State = KeyHasPrivate
		return v
	}
	bound, legacy, err := sign.ParseCollectorKeys(publicKeyIn(b))
	switch {
	case err != nil || (len(bound) == 0 && len(legacy) == 0):
		v.State = KeyBad
	case len(legacy) > 0:
		v.State = KeyLegacyList
	default:
		v.State, v.Keys = KeyOK, bound
	}
	return v
}

// runKeySources: 관측을 띄울 때 쓸 서명 키 파일(ID → 경로)과 그 개인 키(로그 가림용). 점검을 다시 하고, 하나라도 쓸 수 없으면 오류다.
func (r *Runner) runKeySources(ids []string) (map[string]string, []string, error) {
	paths := map[string]string{}
	var privs []string
	for _, id := range ids {
		k := readCollectorKey(r.cfg.KeyHome, r.cfg.CollectorKeys, id)
		if k.State != KeyOK {
			return nil, nil, fmt.Errorf("the signing key for %s cannot be used (%s)", id, k.State)
		}
		paths[id], privs = k.Path, append(privs, k.Private)
	}
	return paths, privs, nil
}

// fileProblemIn: fileProblem과 같되 작업 폴더(home)를 받는다. 감독은 화면 서버 없이 수집기 서명 키를 다시 점검한다.
func fileProblemIn(home, p string) (fs.FileInfo, KeyState) {
	fi, err := os.Lstat(p)
	switch {
	case err != nil && os.IsNotExist(err):
		return nil, KeyMissing
	case err != nil:
		return nil, KeyUnreadable
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, KeyLink
	case !fi.Mode().IsRegular():
		return nil, KeyUnreadable
	}
	if home != "" && inside(home, p) {
		return nil, KeyInside
	}
	if !ownedByMe(fi) {
		return nil, KeyOwner
	}
	if links(fi) > 1 {
		return nil, KeyLinks
	}
	return fi, KeyOK
}

// publicKeyIn: PQCOTA_VERIFY_KEY 줄이면 그 값, 아니면 주석과 빈 줄을 뺀 첫 줄.
func publicKeyIn(b []byte) string {
	var first string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "PQCOTA_VERIFY_KEY="); ok {
			return strings.TrimSpace(v)
		}
		if first == "" && line != "" && !strings.HasPrefix(line, "#") {
			first = line
		}
	}
	return first
}

// inside: p가 dir 안에 있는가. 둘 다 실제 경로(링크를 푼 것)로 견준다.
func inside(dir, p string) bool {
	rd, err := filepath.EvalSymlinks(dir)
	if err != nil {
		rd = dir
	}
	rp, err := filepath.EvalSymlinks(p)
	if err != nil {
		rp = p
	}
	rel, err := filepath.Rel(rd, rp)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// privateKeyIn: pqcota-keygen의 출력(`PQCOTA_SIGN_KEY=…` 줄)이면 그 값을, 아니면 주석과 빈 줄을 뺀 첫 줄을 키로 본다.
func privateKeyIn(b []byte) string {
	var first string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if v, ok := strings.CutPrefix(line, "PQCOTA_SIGN_KEY="); ok {
			return strings.TrimSpace(v)
		}
		if first == "" && line != "" && !strings.HasPrefix(line, "#") {
			first = line
		}
	}
	return first
}

// trustProblems — TrustProblems의 본문.
func trustProblems(t Trust, keys []SigningKey) []string {
	if t.State != KeyOK {
		return []string{string(t.State)}
	}
	var problems []string
	owners := map[string][]string{} // 공개 키 → 그 키를 둔 ID들
	for id, ks := range t.Keys {
		for _, k := range ks {
			owners[k] = append(owners[k], id)
		}
	}
	var shared []string
	for _, ids := range owners {
		if len(ids) > 1 {
			sort.Strings(ids)
			shared = append(shared, strings.Join(ids, "+"))
		}
	}
	sort.Strings(shared)
	for _, sh := range shared {
		problems = append(problems, "one key under "+sh)
	}
	for _, k := range keys {
		if k.State != KeyOK {
			continue
		}
		if !contains(t.Keys[k.ID], k.Public) {
			problems = append(problems, k.ID+": not listed")
		}
	}
	return problems
}
