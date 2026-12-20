// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream

// pqcota 이력 대조. 화면(03)과 명령(pqcaton-decide baseline · activate-scope)이 **같은 이 함수**를 쓴다.
//
// 순서는 부르는 쪽이 지킨다: (1) 작업 폴더 입력의 스냅샷을 뜨고, (2) 그 입력과 정책으로 여기서 대조하고, (3) 실패하면 쓰지
// 않고, (4) 성공하면 곧바로 실행 잠금을 잡고, (5) 1의 스냅샷이 그대로인지 다시 재고, (6) 그대로일 때만 한 트랜잭션으로 쓴다.
// 대조는 잠금 밖에서 한다. pqcota가 선택 사항이라는 뜻이 아니라, 느린 조회 동안 작업 폴더 잠금을 쥐지 않으려는 순서다.
//
// **받아들이는 한계(TOCTOU).** 대조가 끝난 뒤부터 쓰기가 끝날 때까지 pqcota 이력이 바뀌면 잡지 못한다. 5의 재확인은 작업 폴더
// 입력만 본다. 그래서 대조 결과는 「확인 시점에 pqcota 이력과 일치했다」는 뜻이고, 지금도 일치한다거나 적재를 증명한다는
// 뜻이 아니다. pqcota가 안정된 current pointer나 적재 기록을 주기 전에는 이보다 강하게 말할 수 없다.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/pgschema"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// DSNEnv — pqcota 이력의 연결 정보. 이 이름으로만 받는다. 값은 어디에도 적지 않는다.
const DSNEnv = "PQCOTA_DSN"

// Timeout — 대조 하나 전체의 제한 시간. 노드마다 새로 주지 않는다. 시작할 때의 연결 확인도 이 시간 안에 끝나야 한다.
var Timeout = 10 * time.Second

// ErrUnreachable — pqcota 이력에 닿지 못했거나 조회가 실패했거나 제한 시간을 넘었다. 원래 오류 문구에는 연결 정보가 섞일 수
// 있어 싣지 않고 분류만 싣는다.
var ErrUnreachable = errors.New("pqcota history: unreachable")

// ErrRevert — 빠진 스냅샷 가운데 pqcota 이력에 **있지만 최신이 아닌** 것이 있다. 과거에 그 정책으로 적재한 적은 있지만 지금 노드의
// 최신은 다른 관측이라는 뜻이다. 대조가 통과하지 않으므로 활성화하지 않는다. 푸는 길은 경우마다 다르다(pqcota v0.27.0 기준).
//
//   - 다시 적재하면 풀린다(Reload): 대조한 결과 폴더의 결과가 노드의 가장 최근 관측의 원천 결과이거나(X → Y → X), 그 결과를
//     이 정책으로 적재한 관측이 아직 없다. 그 결과를 이 정책으로 **다시 적재하면** pqcota가 새 관측을 만들어 최신을 옮긴다.
//   - 다시 보내도 풀리지 않는다(Newer): 그 결과를 이 정책으로 적재한 관측이 이미 있고 가장 최근 관측은 다른 결과에서 왔다. pqcota는
//     그 관측을 재사용하고 최신을 옮기지 않는다. 가장 최근 관측의 결과를 이 정책으로 적재하거나, 새로 관측해 적재한다.
//   - 판별할 수 없다: 결과 폴더를 읽지 못했거나, 저장된 결과와 내용이 다르거나, 관측 목록을 주지 않는 저장소다. 새로 관측해 적재한다.
//
// 이력에 없는 노드와 섞일 수 있으므로 노드와 안내는 *MissingError에서 읽는다(IC-S31). ErrMissing을 함께 감싼다.
var ErrRevert = errors.New("the snapshots exist but are not the latest for their node")

// ErrOrg — pqcota 이력의 조직이 판정 조직이나 판정 세션의 조직과 다르다. 조회하기 전에 멈춘다. 다른 조직의 이력으로 정책
// 회차를 열 수 없다.
var ErrOrg = errors.New("pqcota history: the organization does not match")

// OrgFor — 조회할 pqcota 이력의 조직. 판정 조직(org)이다. given(-upstream-org)은 비었거나 같은 값이어야 한다.
func OrgFor(given, org string) (string, error) {
	if given != "" && given != org {
		return "", fmt.Errorf("%w: -upstream-org %q is not the organization of the judgments %q", ErrOrg, given, org)
	}
	return org, nil
}

// SameOrg — 연 이력의 조직(history) · 판정 조직(org) · 판정 세션의 조직이 모두 같은가. sessionScope는 세션 파일의 scope
// 값(`org://<조직>`)이다. 대조하기 전에 부른다.
func SameOrg(history, org, sessionScope string) error {
	if history != org || sessionScope != "org://"+org {
		return fmt.Errorf("%w: pqcota history %q, judgments %q, review session %q", ErrOrg, history, org, sessionScope)
	}
	return nil
}

// ErrNoDSN — PQCOTA_DSN이 비었다.
var ErrNoDSN = errors.New(DSNEnv + " is not set: pqcaton runs only against a working pqcota history")

// Result — 대조 하나의 기록. 비밀값이 없다(전환 보고서에 그대로 싣는다).
type Result struct {
	At   time.Time
	Org  string
	Refs []Ref
}

// Record — 전환 보고서에 싣는 꼴.
func (c Result) Record() *review.UpstreamCheck {
	out := &review.UpstreamCheck{CheckedAt: c.At.UTC().Format(time.RFC3339), Org: c.Org}
	for _, r := range c.Refs {
		out.Snapshots = append(out.Snapshots, review.UpstreamSnapshot{Node: r.Node, Ruleset: r.Ruleset, Digest: r.Digest})
	}
	return out
}

// Reconcile — 결과 폴더를 정책으로 대조해 얻은 노드별 지문이 pqcota 이력의 노드별 **최신** 스냅샷과 모두 같은가. 조회 전체가
// Timeout 하나 안에 끝나야 한다. 실패는 ErrNothingToVerify · ErrMissing(· ErrRevert) · ErrUnreachable 가운데 하나다.
func Reconcile(l Lookup, org string, d decl.Declaration, resultsDir string, policyPath string, now time.Time) (Result, error) {
	policy, err := review.LoadAssetPolicy(policyPath)
	if err != nil {
		return Result{}, err
	}
	r, err := report.BuildWith(resultsDir, d, policy)
	if err != nil {
		return Result{}, err
	}
	refs := Refs(r)
	if len(refs) == 0 {
		return Result{}, ErrNothingToVerify
	}
	// 되돌림을 가르는 기준은 이 결과 폴더의 원천 결과다. 상류가 다시 적재할 때 보는 것이 이 묶음이기 때문이다. 결과를 읽지
	// 못하면 판별하지 않는다(판별 불가로 안내한다).
	work := &revertBasis{policy: policy, byNode: map[string][]*discoveryv1.CollectionResult{}}
	if loaded, flaws := resultio.LoadDir(resultsDir); len(flaws) == 0 {
		for _, res := range loaded {
			n := res.GetEnvelope().GetTargetNodeId()
			work.byNode[n] = append(work.byNode[n], res)
		}
	} else {
		work = nil
	}
	var (
		missing []Ref
		vErr    error
	)
	if err := Within(Timeout, func() error {
		missing, vErr = verify(l, refs, work)
		return nil
	}); err != nil {
		return Result{}, err
	}
	if vErr != nil {
		if len(missing) > 0 {
			return Result{}, vErr
		}
		return Result{}, fmt.Errorf("%w: %s", ErrUnreachable, Classify(vErr))
	}
	return Result{At: now, Org: org, Refs: refs}, nil
}

// MissingError — 대조에서 빠진 스냅샷을 노드로 가른 것. 복구하는 길이 다르므로 노드를 나눠 싣는다.
//
//   - Stale: 이 정책의 같은 내용이 이력에 있지만 노드의 최신이 아니다(되돌림). [ErrRevert]의 세 경우를 모두 담는다. 그 가운데
//     Reload는 대조한 결과 폴더의 결과를 이 정책으로 다시 적재하면 최신이 되는 경우이고, Newer는 그 결과가 이 정책으로 이미
//     적재돼 있어 다시 보내도 최신이 옮겨지지 않는 경우다. 둘 다 아닌 Stale은 판별할 수 없는 경우다.
//   - Absent: 이 정책의 그 내용이 이력에 없다. 지금 결과를 이 정책으로 적재하면 풀린다.
//
// 한 노드가 둘에 다 걸리면 Stale에만 둔다. 섞여도 각각 싣는다. ErrMissing을 감싸고, Stale이 있으면 ErrRevert도 감싼다.
type MissingError struct {
	Missing, Total int // 빠진 지문 수 / 대조한 지문 수
	First          Ref // 빠진 것 가운데 처음
	Stale, Absent  []string
	Reload, Newer  []string // Stale의 부분: 다시 적재하면 풀림 · 다시 보내도 풀리지 않음
}

// Unknown — Stale 가운데 판별할 수 없는 노드.
func (e *MissingError) Unknown() []string {
	var out []string
	for _, n := range e.Stale {
		if !slices.Contains(e.Reload, n) && !slices.Contains(e.Newer, n) {
			out = append(out, n)
		}
	}
	return out
}

func (e *MissingError) Error() string {
	msg := fmt.Sprintf("%s: %d of %d (first: node %s, %s)", ErrMissing.Error(), e.Missing, e.Total, e.First.Node, e.First.Digest)
	if len(e.Stale) > 0 {
		msg += "; loaded before under this policy but not the latest (nodes: " + strings.Join(e.Stale, ", ") + ")"
	}
	if len(e.Absent) > 0 {
		msg += "; not loaded under this policy (nodes: " + strings.Join(e.Absent, ", ") + ")"
	}
	return msg
}

func (e *MissingError) Unwrap() []error {
	if len(e.Stale) > 0 {
		return []error{ErrMissing, ErrRevert}
	}
	return []error{ErrMissing}
}

// Remedy — 운영자가 할 일. 화면과 명령이 같은 문장을 쓴다. 섞이면 두 안내를 함께 낸다.
func (e *MissingError) Remedy() string {
	var todo []string
	if len(e.Reload) > 0 {
		todo = append(todo, "ingest these results of "+strings.Join(e.Reload, ", ")+" again with this policy (pqcota-ingest -scope-assets): "+
			"pqcota v0.27.0 or later then makes a new observation from them and it becomes the latest")
	}
	if len(e.Newer) > 0 {
		todo = append(todo, "ingest the results of the latest observation of "+strings.Join(e.Newer, ", ")+" with this policy, or collect them again and ingest the new results (pqcota-ingest -scope-assets): "+
			"these results were already loaded under this policy and the latest observation came from other results, so sending these again keeps the earlier observation and does not make it the latest")
	}
	if u := e.Unknown(); len(u) > 0 {
		todo = append(todo, "collect "+strings.Join(u, ", ")+" again and ingest the new results with this policy (pqcota-ingest -scope-assets): "+
			"whether loading these results again makes them the latest cannot be told (results that could not be read or match no stored copy, an observation ingested without its sources, or a history that does not list its observations)")
	}
	if len(e.Absent) > 0 {
		todo = append(todo, "ingest the results of "+strings.Join(e.Absent, ", ")+" with this policy (pqcota-ingest -scope-assets)")
	}
	return strings.Join(todo, "; and ")
}

// verify — Verify와 같다. 빠진 것이 있으면 *MissingError다.
func verify(l Lookup, refs []Ref, work *revertBasis) ([]Ref, error) {
	var missing, stale, absent, reload, newer []Ref
	for _, ref := range refs {
		snap, err := merge.FindByContent(l, ref.Node, ref.Ruleset, ref.Digest, ref.DigestV2)
		if err != nil {
			return nil, err
		}
		latest, err := l.Latest(ref.Node)
		if err != nil {
			return nil, err
		}
		if snap == nil || !merge.SameContent(latest, ref.Digest, ref.DigestV2) {
			missing = append(missing, ref)
			if snap != nil {
				stale = append(stale, ref)
				kind, err := revertOf(l, ref, work)
				if err != nil {
					return nil, err
				}
				switch kind {
				case revertReload:
					reload = append(reload, ref)
				case revertNewer:
					newer = append(newer, ref)
				}
			} else {
				absent = append(absent, ref)
			}
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	e := &MissingError{Missing: len(missing), Total: len(refs), First: missing[0], Stale: refNodes(stale)}
	// 한 노드의 지문이 여럿이면 경우가 갈릴 수 있다. 더 최신 결과가 하나라도 있으면 그 노드는 Newer다(다시 적재만으로 다 풀리지
	// 않는다). 판별할 수 없는 지문이 있으면 그 노드는 어느 쪽에도 넣지 않는다.
	unknown := map[string]bool{}
	for _, r := range stale {
		if !slices.ContainsFunc(reload, func(x Ref) bool { return x == r }) && !slices.ContainsFunc(newer, func(x Ref) bool { return x == r }) {
			unknown[r.Node] = true
		}
	}
	for _, n := range refNodes(newer) {
		if !unknown[n] {
			e.Newer = append(e.Newer, n)
		}
	}
	for _, n := range refNodes(reload) {
		if !unknown[n] && !slices.Contains(e.Newer, n) {
			e.Reload = append(e.Reload, n)
		}
	}
	isStale := map[string]bool{}
	for _, n := range e.Stale {
		isStale[n] = true
	}
	for _, n := range refNodes(absent) {
		if !isStale[n] {
			e.Absent = append(e.Absent, n)
		}
	}
	return missing, e
}

// revertKind — 되돌림의 경우([ErrRevert]).
type revertKind int

const (
	revertUnknown revertKind = iota
	revertReload             // 결과 폴더의 결과를 다시 적재하면 최신이 된다
	revertNewer              // 이미 적재된 같은 결과라 다시 보내도 최신이 옮겨지지 않는다
)

// revertBasis — 되돌림을 가르는 기준. 대조한 결과 폴더의 결과(노드별)와 대조한 정책.
type revertBasis struct {
	policy *kscope.AssetPolicy
	byNode map[string][]*discoveryv1.CollectionResult
}

// obsLedger — 되돌림을 가르는 데 쓰는 원장 조회. 상류의 두 저장소가 구현한다. Lookup에 넣지 않는다: 이것을 못 하는 조회도 대조는
// 할 수 있고, 그때는 「판별할 수 없음」이다.
type obsLedger interface {
	Observations(nodeID string) ([]history.Observation, error)
	ObservationSources(seq int64) ([]history.SourceResult, error)
	SourceResult(hashRule, hash string) (*history.SourceResult, error)
}

// revertOf — 노드 ref.Node의 빠진 스냅샷이 어느 경우인가. 상류가 다시 적재할 때 쓰는 규칙(pqcota v0.27.0의 관측 키 선택)을
// 결과 폴더의 원천 결과 묶음 D에 그대로 건다.
//
//   - 노드의 가장 최근 관측(seq 최대)이 D에서 왔다: 다시 적재하면 처리 전환으로 새 관측이 생기고 최신이 된다(Reload).
//   - 아니고, D를 이 정책의 처리 조건으로 적재한 관측이 이미 있다: 다시 보내면 그 관측을 재사용하고 최신은 그대로다(Newer).
//   - 아니고, 그런 관측이 없다: 다시 적재하면 새 관측이 생기고 최신이 된다(Reload).
//
// 결과 폴더에 그 노드의 결과가 없거나, 원장에 저장된 같은 해시의 결과와 내용이 다르거나(상류가 그 적재를 거절한다), 원장 조회를
// 못 하는 저장소면 판별하지 않는다. 원장을 읽다 실패하면 오류다.
func revertOf(l Lookup, ref Ref, work *revertBasis) (revertKind, error) {
	ol, ok := l.(obsLedger)
	if !ok || work == nil || len(work.byNode[ref.Node]) == 0 {
		return revertUnknown, nil
	}
	var d []string
	for _, r := range work.byNode[ref.Node] {
		id, _, err := resultid.Resolve(r, ol.SourceResult)
		if errors.Is(err, resultid.ErrConflict) {
			return revertUnknown, nil
		}
		if err != nil {
			return revertUnknown, err
		}
		d = append(d, id.HashRule+"\x00"+id.Hash)
	}
	slices.Sort(d)
	d = slices.Compact(d)
	obs, err := ol.Observations(ref.Node)
	if err != nil {
		return revertUnknown, err
	}
	set := func(o history.Observation) ([]string, error) {
		if o.ObservationKey == "" {
			return nil, nil // 출처 없이 쓴 옛 관측: 어느 묶음과도 같지 않다(상류도 그렇게 본다)
		}
		srcs, err := ol.ObservationSources(o.Seq)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, s := range srcs {
			out = append(out, s.HashRule+"\x00"+s.Hash)
		}
		slices.Sort(out)
		return slices.Compact(out), nil
	}
	if len(obs) > 0 {
		head, err := set(obs[len(obs)-1])
		if err != nil {
			return revertUnknown, err
		}
		if slices.Equal(head, d) {
			return revertReload, nil
		}
	}
	pk := normalize.ProcessingKey(ref.Ruleset, ref.Node, work.policy)
	for _, o := range obs {
		if o.ProcessingKey != pk {
			continue
		}
		got, err := set(o)
		if err != nil {
			return revertUnknown, err
		}
		if slices.Equal(got, d) {
			return revertNewer, nil
		}
	}
	return revertReload, nil
}

// refNodes — refs의 노드 이름을 중복 없이 정렬해서. 안내 문구에 다 싣는다.
func refNodes(refs []Ref) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range refs {
		if !seen[r.Node] {
			seen[r.Node] = true
			out = append(out, r.Node)
		}
	}
	sort.Strings(out)
	return out
}

// Within — f를 d 안에 끝낸다. 넘으면 ErrUnreachable(timed out)이다. pqcota 이력의 조회 함수는 context를 받지 않아 도중에 끊을
// 수 없으므로, 넘은 조회는 뒤에서 끝나게 두고 그 결과는 버린다.
func Within(d time.Duration, f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
		return fmt.Errorf("%w: timed out after %s", ErrUnreachable, d)
	}
}

// 시작 점검이 보이는 두 분류. 상류 v0.16.0부터 조회용으로 열 때 그 저장소의 표 · 열 · SELECT 권한을 모두 확인하고, 없는 것
// (pgschema.ErrMissing)과 권한이 없는 것(pgschema.ErrPermission)을 가른다. 권한 문제는 초기화로 고쳐지지 않으므로 초기화를
// 권하지 않는다.
const (
	ClassSchemaMissing = "the pqcota history schema is missing or incomplete; run `pqcota-inventory -init-schema` as the role that owns the schema"
	ClassNoPrivilege   = "this account lacks privileges to read the pqcota history (SELECT on its tables, USAGE on their schema); initializing the schema does not change them"
)

// Classify — 조회 오류를 연결 정보가 없는 한 줄로. 원래 문구(pgconn은 호스트 · 사용자를 싣는다)는 쓰지 않는다. 상류
// pgschema.Problem의 문구에는 표 · 스키마 이름만 실리지만, 여기서는 그것도 싣지 않고 분류만 싣는다.
func Classify(err error) string {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, pgschema.ErrPermission):
		return ClassNoPrivilege
	case errors.Is(err, history.ErrSchemaMissing):
		return ClassSchemaMissing
	case errors.As(err, &pg) && pg.Code == "42501": // insufficient_privilege: 열고 난 뒤의 조회에서 권한이 빠진 경우
		return ClassNoPrivilege + " (SQLSTATE 42501)"
	case errors.As(err, &pg):
		return "server error SQLSTATE " + pg.Code
	}
	return "connection or query failed"
}

// Probe — 시작할 때의 필수 조회. 연결된 이력에서 없는 노드의 최신 스냅샷을 한 번 읽어 스키마와 읽기 권한을 확인한다.
func Probe(l Lookup) error {
	return Within(Timeout, func() error {
		if _, err := l.Latest("pqcaton-probe"); err != nil {
			return fmt.Errorf("%w: %s", ErrUnreachable, Classify(err))
		}
		return nil
	})
}

// Store — 열린 pqcota 이력. Close로 닫는다.
type Store interface {
	Lookup
	Close()
}

// OpenPg — PQCOTA_DSN으로 pqcota 이력을 **조회용으로** 연다(DDL을 돌리지 않는다). 연결과 스키마 확인이 Timeout 안에 끝나야
// 한다. 오류에는 연결 정보를 싣지 않는다.
func OpenPg(dsn, org string) (Store, string, error) {
	st, err := OpenPgHistory(dsn, org)
	if err != nil {
		return nil, "", err
	}
	return st, string(st.Org()), nil
}

// OpenPgHistory — OpenPg와 같되 관측 원장 · 노드 목록 · 정리 기록까지 읽는 핸들로 연다(흡수 · 머지 보고서). 조회용이고
// DDL을 돌리지 않는다. 오류에는 연결 정보를 싣지 않는다.
func OpenPgHistory(dsn, org string) (*history.PgStore, error) {
	if dsn == "" {
		return nil, ErrNoDSN
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	st, err := history.OpenPgStoreIn(ctx, dsn, org)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnreachable, Classify(err))
	}
	return st, nil
}
