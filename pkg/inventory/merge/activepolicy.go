// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

// 활성 정책(이슈 #15 결정 6). 머지를 읽을 때 적용하는 정책은 파일이 아니라 기록 저장소의 활성화 기록이 정한다. 기록은 조직마다 차례로
// 쌓이고 고치지 않는다. 마지막 것이 활성 정책이다.
//
// 지문은 둘이다. 원문은 파일 바이트의 SHA-256으로 식별한다. 적용 지문(scope.PolicyDigest)은 메모와 주석을 빼므로 서로 다른 승인 파일이
// 같은 값을 가질 수 있다. 머지 버전 · 재현 · 세션은 적용 지문만 쓴다.

// 활성화의 출처.
const (
	// ActivatedCandidate — 자산 스코프 세션이 확정한 정책이다.
	ActivatedCandidate = "candidate"
	// ActivatedAdopt — 이 조직의 첫 활성화이고, 그때 쓰던 정책을 채택했다.
	ActivatedAdopt = "adopt"
)

// PolicyActivation — 활성화 기록 하나.
type PolicyActivation struct {
	Seq int64
	// FileSHA256 — 정책 원문(파일 바이트)의 SHA-256. 빈 값은 「정책 없음」이다. 규칙이 0개인 파일은 원문이 있으므로 이것과 갈린다.
	FileSHA256 string
	Digest     string // 적용 지문
	Approver   string
	Source     string // ActivatedCandidate · ActivatedAdopt
	// ScopeSession — Source가 ActivatedCandidate면 그 정책을 확정한 자산 스코프 세션의 id.
	ScopeSession string
	ActivatedAt  time.Time
}

// ActivationInput — 활성화할 정책. Seq와 시각은 저장소가 정한다.
type ActivationInput struct {
	// Raw — 정책 파일의 바이트. nil이면 「정책 없음」이다. 빈 파일은 길이가 0인 바이트다.
	Raw          []byte
	Approver     string
	Source       string
	ScopeSession string
}

// ActivePolicy — 활성화 기록과 그 원문으로 만든 정책. 정책 없음이면 Policy가 nil이다.
type ActivePolicy struct {
	PolicyActivation
	Policy *scope.AssetPolicy
}

// Keys — 이 정책으로 머지를 읽는 조건.
func (a *ActivePolicy) Keys() Keys { return CurrentKeys(a.Policy) }

var (
	// ErrNoActivePolicy — 이 조직에 활성화 기록이 없다. 「정책 없음」으로 읽지 않는다: 정책 파일을 쓰던 조직의 자산이 모두 관리 대상으로
	// 바뀐다.
	ErrNoActivePolicy = errors.New("no asset-scope policy is activated for this organization yet, so which assets are managed is not decided: " +
		"adopt the policy in use once with pqcaton-decide activate-scope -adopt <scope-assets.csv> -operator <name>, or -adopt-none if there is none")
	// ErrPolicyFileDiffers — 준 정책 파일이 활성 정책과 다르다. 파일은 정책을 고르지 않는다.
	ErrPolicyFileDiffers = errors.New("the asset-scope policy file given is not the active policy")
	// ErrPolicyNotActivated — 그 적용 지문의 정책을 활성화한 기록이 없다.
	ErrPolicyNotActivated = errors.New("no activation of an asset-scope policy with that digest is on record")
	// ErrPolicyAdopted — 이미 활성화 기록이 있는 조직에서 다른 정책을 채택하려 했다. 채택은 처음 한 번이다.
	ErrPolicyAdopted = errors.New("this organization already has an active asset-scope policy; adopting is for the first time only - " +
		"finalize the change in an asset scope session and activate it with -candidate and -scope-session")
)

// activation — 입력을 기록의 꼴로. 원문을 상류 적재와 같은 파서로 읽어 적용 지문을 낸다.
func (in *ActivationInput) activation() (PolicyActivation, error) {
	a := PolicyActivation{Digest: invscope.PolicyDigest(nil), Approver: strings.TrimSpace(in.Approver), Source: in.Source, ScopeSession: in.ScopeSession}
	if a.Approver == "" {
		return a, invalid("an activation needs who approved the policy")
	}
	switch {
	case in.Source == ActivatedCandidate && in.ScopeSession != "" && in.Raw != nil:
	case in.Source == ActivatedAdopt && in.ScopeSession == "":
	default:
		return a, invalid("activation source %q does not fit what is activated", in.Source)
	}
	if in.Raw != nil {
		p, err := ParsePolicy("policy", in.Raw)
		if err != nil {
			return a, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		a.FileSHA256, a.Digest = p.SHA256, invscope.PolicyDigest(p.Policy)
	}
	return a, nil
}

// nextActivation — 마지막 기록 last(없으면 nil) 뒤에 in을 더할 것인가. 첫 기록은 채택뿐이다: 그때 쓰던 정책을 남기지 않고 새 정책부터
// 적으면 앞서 무엇으로 관리 여부를 정했는지 알 수 없다. 원문까지 같으면 더하지 않고 last를 돌려준다. 두 저장소가 잠금 안에서 부른다.
func nextActivation(last *PolicyActivation, a PolicyActivation) (PolicyActivation, bool, error) {
	if last == nil {
		if a.Source != ActivatedAdopt {
			return PolicyActivation{}, false, ErrNoActivePolicy
		}
		a.Seq = 1
		return a, true, nil
	}
	if last.FileSHA256 == a.FileSHA256 {
		return *last, false, nil
	}
	if a.Source == ActivatedAdopt {
		return PolicyActivation{}, false, ErrPolicyAdopted
	}
	a.Seq = last.Seq + 1
	return a, true, nil
}

// PreviewActivation — 활성 정책이 was(없으면 nil)일 때 in을 활성화하면 어떤 기록이 되는가. 아무것도 쓰지 않는다. false면 이미 활성 정책이다.
func PreviewActivation(was *ActivePolicy, in ActivationInput) (PolicyActivation, bool, error) {
	a, err := in.activation()
	if err != nil {
		return PolicyActivation{}, false, err
	}
	var last *PolicyActivation
	if was != nil {
		last = &was.PolicyActivation
	}
	return nextActivation(last, a)
}

// Active — 활성 정책. 기록이 없으면 ErrNoActivePolicy다.
func Active(ctx context.Context, s Store) (*ActivePolicy, error) {
	list, err := s.PolicyActivations(ctx)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNoActivePolicy
	}
	return withOriginal(ctx, s, list[len(list)-1])
}

// ActiveFor — 활성 정책. file이 있으면 그 파일이 활성 정책과 같은 뜻인지 본다. 다르면 ErrPolicyFileDiffers이고, 파일의 정책을 쓰는 일은 없다.
func ActiveFor(ctx context.Context, s Store, file string) (*ActivePolicy, error) {
	a, err := Active(ctx, s)
	if err != nil || file == "" {
		return a, err
	}
	p, err := LoadPolicy(file)
	if err != nil {
		return nil, &PolicyFileError{Err: err}
	}
	if d := invscope.PolicyDigest(p.Policy); d != a.Digest {
		return nil, fmt.Errorf("%w (%s is %s; activation %d made %s active). The file does not choose the policy: leave it out, or activate it first "+
			"(pqcaton-decide activate-scope)", ErrPolicyFileDiffers, file, d, a.Seq, a.Digest)
	}
	return a, nil
}

// PolicyFileError — 견주려고 준 정책 파일을 읽지 못했다. 저장소의 오류가 아니다.
type PolicyFileError struct{ Err error }

func (e *PolicyFileError) Error() string { return e.Err.Error() }
func (e *PolicyFileError) Unwrap() error { return e.Err }

// ActivatedAs — 적용 지문이 digest인 정책을 활성화 기록에서 찾는다. 원문이 여럿이면 판정이 모두 같으므로 먼저 활성화한 것이다. 없으면
// ErrPolicyNotActivated다. 정책이 바뀐 뒤에도 그때의 정책으로 머지를 재현할 때 쓴다.
func ActivatedAs(ctx context.Context, s Store, digest string) (*ActivePolicy, error) {
	list, err := s.PolicyActivations(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(a PolicyActivation) bool { return a.Digest == digest })
	if i < 0 {
		return nil, fmt.Errorf("%w (%s)", ErrPolicyNotActivated, digest)
	}
	return withOriginal(ctx, s, list[i])
}

// withOriginal — 활성화 기록의 원문을 읽어 정책을 만든다. 원문의 SHA-256과 적용 지문을 다시 계산해 기록과 견준다.
func withOriginal(ctx context.Context, s Store, a PolicyActivation) (*ActivePolicy, error) {
	if a.FileSHA256 == "" {
		if a.Digest != invscope.PolicyDigest(nil) {
			return nil, fmt.Errorf("%w: activation %d of no policy has digest %s", ErrPreservedCorrupt, a.Seq, a.Digest)
		}
		return &ActivePolicy{PolicyActivation: a}, nil
	}
	raw, err := s.PolicyOriginal(ctx, a.FileSHA256)
	if err != nil {
		return nil, err
	}
	p, err := ParsePolicy(fmt.Sprintf("policy of activation %d", a.Seq), raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPreservedCorrupt, err)
	}
	if p.SHA256 != a.FileSHA256 || invscope.PolicyDigest(p.Policy) != a.Digest {
		return nil, fmt.Errorf("%w: the policy of activation %d", ErrPreservedCorrupt, a.Seq)
	}
	return &ActivePolicy{PolicyActivation: a, Policy: p.Policy}, nil
}

func noOriginal(sha string) error {
	return fmt.Errorf("%w: the original of policy %s is not on record", ErrPreservedCorrupt, sha)
}

// ── 메모리 ──

// ActivatePolicy — Store.
func (m *MemStore) ActivatePolicy(_ context.Context, in ActivationInput) (PolicyActivation, bool, error) {
	a, err := in.activation()
	if err != nil {
		return PolicyActivation{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var last *PolicyActivation
	if n := len(m.activations); n > 0 {
		last = &m.activations[n-1]
	}
	a, add, err := nextActivation(last, a)
	if err != nil || !add {
		return a, false, err
	}
	if err := m.fail("policy"); err != nil {
		return PolicyActivation{}, false, err
	}
	a.ActivatedAt = time.Now().UTC()
	if a.FileSHA256 != "" {
		if m.policies == nil {
			m.policies = map[string][]byte{}
		}
		m.policies[a.FileSHA256] = bytes.Clone(in.Raw)
	}
	m.activations = append(m.activations, a)
	return a, true, nil
}

// PolicyActivations — Store.
func (m *MemStore) PolicyActivations(context.Context) ([]PolicyActivation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.activations), nil
}

// PolicyOriginal — Store.
func (m *MemStore) PolicyOriginal(_ context.Context, sha string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.policies[sha]
	if !ok {
		return nil, noOriginal(sha)
	}
	return bytes.Clone(raw), nil
}

// ── Postgres ──

const (
	policyTable     = "pqcaton_merge_policy_originals"
	activationTable = "pqcaton_merge_policy_activations"
)

// policySchemaSQL — 활성 정책의 표 둘. 머지의 입력이 아니므로 커밋 장부에 들지 않고 merge_seq도 없다.
const policySchemaSQL = `
CREATE TABLE IF NOT EXISTS pqcaton_merge_policy_originals (
    org         TEXT NOT NULL,
    file_sha256 TEXT NOT NULL CHECK (file_sha256 <> ''),
    digest      TEXT NOT NULL,
    content     BYTEA NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, file_sha256)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_policy_activations (
    org           TEXT NOT NULL,
    seq           BIGINT NOT NULL CHECK (seq > 0),
    file_sha256   TEXT,
    digest        TEXT NOT NULL,
    approver      TEXT NOT NULL CHECK (approver <> ''),
    source        TEXT NOT NULL CHECK (source IN ('candidate', 'adopt')),
    scope_session TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (org, seq),
    CHECK ((seq = 1) = (source = 'adopt')),
    FOREIGN KEY (org, file_sha256) REFERENCES pqcaton_merge_policy_originals (org, file_sha256)
);
`

// lockPolicy — 조직의 활성 정책 잠금. 활성화는 이 잠금 안에서 마지막 기록을 읽고 다음 것을 넣는다. 확정 고정([PgStore.PinFinalization])도 쓴다. 커밋까지
// 놓지 않는다.
func (p *PgStore) lockPolicy(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "pqcaton-merge-policy\x1f"+string(p.org)); err != nil {
		return fmt.Errorf("locking the active policy: %w", err)
	}
	return nil
}

// lastActivation — 마지막 활성화. 없으면 nil이다. [PgStore.lockPolicy] 뒤에 부른다.
func (p *PgStore) lastActivation(ctx context.Context, tx pgx.Tx) (*PolicyActivation, error) {
	list, err := activationsIn(ctx, tx, `SELECT `+activationColumns+` FROM pqcaton_merge_policy_activations WHERE org=$1 ORDER BY seq DESC LIMIT 1`, p.org)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ActivatePolicy — Store.
func (p *PgStore) ActivatePolicy(ctx context.Context, in ActivationInput) (PolicyActivation, bool, error) {
	a, err := in.activation()
	if err != nil {
		return PolicyActivation{}, false, err
	}
	// 잠근 뒤의 읽기가 앞 활성화의 커밋을 보아야 하므로 READ COMMITTED다.
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return PolicyActivation{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := p.lockPolicy(ctx, tx); err != nil {
		return PolicyActivation{}, false, err
	}
	last, err := p.lastActivation(ctx, tx)
	if err != nil {
		return PolicyActivation{}, false, err
	}
	a, add, err := nextActivation(last, a)
	if err != nil || !add {
		return a, false, err
	}
	var sha any
	if a.FileSHA256 != "" {
		sha = a.FileSHA256
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_policy_originals (org, file_sha256, digest, content) VALUES ($1,$2,$3,$4)
			ON CONFLICT DO NOTHING`, p.org, a.FileSHA256, a.Digest, in.Raw); err != nil {
			return PolicyActivation{}, false, fmt.Errorf("recording the policy: %w", err)
		}
	}
	if err := p.fail("policy"); err != nil {
		return PolicyActivation{}, false, err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO pqcaton_merge_policy_activations (org, seq, file_sha256, digest, approver, source, scope_session)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING created_at`,
		p.org, a.Seq, sha, a.Digest, a.Approver, a.Source, a.ScopeSession).Scan(&a.ActivatedAt); err != nil {
		return PolicyActivation{}, false, fmt.Errorf("recording activation %d: %w", a.Seq, err)
	}
	a.ActivatedAt = a.ActivatedAt.UTC()
	if err := tx.Commit(ctx); err != nil {
		return PolicyActivation{}, false, err
	}
	return a, true, nil
}

const activationColumns = `seq, coalesce(file_sha256, ''), digest, approver, source, scope_session, created_at`

func activationsIn(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, sql string, args ...any) ([]PolicyActivation, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the policy activations: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PolicyActivation, error) {
		var a PolicyActivation
		err := r.Scan(&a.Seq, &a.FileSHA256, &a.Digest, &a.Approver, &a.Source, &a.ScopeSession, &a.ActivatedAt)
		a.ActivatedAt = a.ActivatedAt.UTC()
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("reading the policy activations: %w", err)
	}
	return out, nil
}

// PolicyActivations — Store.
func (p *PgStore) PolicyActivations(ctx context.Context) ([]PolicyActivation, error) {
	return activationsIn(ctx, p.pool, `SELECT `+activationColumns+` FROM pqcaton_merge_policy_activations WHERE org=$1 ORDER BY seq`, p.org)
}

// PolicyOriginal — Store.
func (p *PgStore) PolicyOriginal(ctx context.Context, sha string) ([]byte, error) {
	var raw []byte
	err := p.pool.QueryRow(ctx, `SELECT content FROM pqcaton_merge_policy_originals WHERE org=$1 AND file_sha256=$2`, p.org, sha).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, noOriginal(sha)
	}
	if err != nil {
		return nil, fmt.Errorf("reading policy %s: %w", sha, err)
	}
	return raw, nil
}
