// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// 확정 고정(이슈 #15 결정 8). 판정을 확정할 때 적용한 정책과 항목별 관리 · 제외 · 근거를 기록 저장소에 남긴다. 그 뒤 정책을 바꾸거나 관측을 더
// 흡수해도 확정한 때의 것을 그대로 읽을 수 있다.
//
// **고정 기록만으로 확정된 것이 아니다.** 확정은 파일 쪽의 영수증(store.Receipt)이 정한다. DB를 먼저 쓰므로, 그 뒤 파일을 쓰지 못하면 영수증
// 없는 고정 기록이 남는다. 영수증의 활성화 번호와 짝이 맞는 것만 확정한 판정의 기록이다.

// 근거마다 정책이 무엇으로 보았나.
const (
	PinManaged  = "managed"
	PinExcluded = "excluded"
	PinUnknown  = "unknown" // 그때 정책으로 관리 여부를 확인할 수 없었다
)

// PinnedEvidence — 고정한 근거 하나. 머지 세션이면 Result · ProcessingKey · Observations가 보존 기록을 가리킨다.
type PinnedEvidence struct {
	Management     string  `json:"management"` // PinManaged · PinExcluded · PinUnknown
	SourceNodeID   string  `json:"source_node_id"`
	FindingID      string  `json:"finding_id"`
	Fingerprint    string  `json:"fingerprint"`
	SnapshotDigest string  `json:"snapshot_digest,omitempty"`
	SnapshotV2     string  `json:"snapshot_digest_v2,omitempty"`
	Result         string  `json:"source_result,omitempty"`
	ProcessingKey  string  `json:"processing_key,omitempty"`
	Observations   []int64 `json:"observations,omitempty"`
}

// PinnedItem — 고정한 항목 하나. Managed는 세션이 적은 관리 축 그대로이고, Basis는 판정의 근거 해시(원장 행과 같은 값)다.
type PinnedItem struct {
	ID       string           `json:"id"`
	State    string           `json:"state"`
	Managed  string           `json:"managed"`
	Basis    string           `json:"basis"`
	Evidence []PinnedEvidence `json:"evidence,omitempty"`
}

// FinalizationInput — 고정할 확정. 활성화 번호와 원문은 저장소가 잠금 안에서 정한다.
type FinalizationInput struct {
	SessionID     string
	PayloadSHA256 string // 확정 내용의 지문. 영수증의 것과 같다
	PolicyDigest  string // 세션을 판정한 정책의 적용 지문. 활성 정책과 다르면 고정하지 않는다
	MergeVersion  string // 머지 세션이면 확정한 머지의 버전. 결과 폴더 세션은 빈다
	Items         []PinnedItem
}

// Finalization — 고정 기록 하나. 키는 조직 · 세션 · 확정 내용 지문 · 활성화 번호다.
type Finalization struct {
	FinalizationInput
	Activation int64  // 확정한 때의 활성화 번호
	FileSHA256 string // 그 활성화의 원문. 빈 값은 「정책 없음」이다
	PinnedAt   time.Time
}

var (
	// ErrActivePolicyChanged — 확정하는 정책이 지금의 활성 정책이 아니다. 고정하지 않았다.
	ErrActivePolicyChanged = errors.New("the active asset-scope policy is not the one the session was judged under")
	// ErrPinConflict — 같은 세션 · 내용 · 활성화의 고정 기록이 이미 있는데 담긴 것이 다르다.
	ErrPinConflict = errors.New("this finalization is already recorded with other content")
)

// encode — 검사하고 항목을 정해진 꼴의 바이트로 만든다.
func (in FinalizationInput) encode() ([]byte, error) {
	if in.SessionID == "" || in.PayloadSHA256 == "" || in.PolicyDigest == "" {
		return nil, invalid("a finalization needs the session, the digest of what was finalized and the policy")
	}
	for _, it := range in.Items {
		if it.ID == "" || it.Basis == "" {
			return nil, invalid("a finalized item needs its id and basis")
		}
		for _, e := range it.Evidence {
			if e.Management != PinManaged && e.Management != PinExcluded && e.Management != PinUnknown {
				return nil, invalid("item %s: evidence management %q", it.ID, e.Management)
			}
		}
	}
	items := in.Items
	if items == nil {
		items = []PinnedItem{}
	}
	return json.Marshal(items)
}

// under — 마지막 활성화 last(없으면 nil) 아래의 고정 기록. 두 저장소가 정책 잠금 안에서 부른다.
func (in FinalizationInput) under(last *PolicyActivation) (Finalization, error) {
	if last == nil {
		return Finalization{}, ErrNoActivePolicy
	}
	if last.Digest != in.PolicyDigest {
		return Finalization{}, fmt.Errorf("%w: it was judged under %s, and activation %d made %s active", ErrActivePolicyChanged, in.PolicyDigest, last.Seq, last.Digest)
	}
	return Finalization{FinalizationInput: in, Activation: last.Seq, FileSHA256: last.FileSHA256}, nil
}

func (f Finalization) samePin(o Finalization) bool {
	return f.SessionID == o.SessionID && f.PayloadSHA256 == o.PayloadSHA256 && f.Activation == o.Activation
}

func pinConflict(f Finalization) error {
	return fmt.Errorf("%w: session %s, activation %d", ErrPinConflict, f.SessionID, f.Activation)
}

// FinalizationOf — 영수증이 적은 확정의 고정 기록. 없으면 nil이다(v0.43.0까지의 확정, 기록 저장소 없이 한 확정). 소급해 만들지 않는다.
func FinalizationOf(ctx context.Context, s Store, sessionID, payloadSHA256 string, activation int64) (*Finalization, error) {
	list, err := s.Finalizations(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(f Finalization) bool { return f.PayloadSHA256 == payloadSHA256 && f.Activation == activation })
	if i < 0 {
		return nil, nil
	}
	return &list[i], nil
}

// ── 메모리 ──

// memFinalization — 메모리 저장소의 행. 항목은 바이트로 둔다: 부른 쪽이 넘긴 값을 나중에 고쳐도 기록은 그대로다.
type memFinalization struct {
	f     Finalization
	items []byte
}

// PinFinalization — Store.
func (m *MemStore) PinFinalization(_ context.Context, in FinalizationInput) (Finalization, error) {
	raw, err := in.encode()
	if err != nil {
		return Finalization{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var last *PolicyActivation
	if n := len(m.activations); n > 0 {
		last = &m.activations[n-1]
	}
	f, err := in.under(last)
	if err != nil {
		return Finalization{}, err
	}
	for _, was := range m.finalizations {
		if was.f.samePin(f) {
			if was.f.PolicyDigest != f.PolicyDigest || was.f.MergeVersion != f.MergeVersion || !bytes.Equal(was.items, raw) {
				return Finalization{}, pinConflict(f)
			}
			f.PinnedAt = was.f.PinnedAt
			return f, nil
		}
	}
	if err := m.fail("finalization"); err != nil {
		return Finalization{}, err
	}
	f.PinnedAt = time.Now().UTC()
	row := memFinalization{f: f, items: raw}
	row.f.Items = nil
	m.finalizations = append(m.finalizations, row)
	return f, nil
}

// Finalizations — Store.
func (m *MemStore) Finalizations(_ context.Context, sessionID string) ([]Finalization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Finalization
	for _, row := range m.finalizations {
		if row.f.SessionID != sessionID {
			continue
		}
		f := row.f
		if err := json.Unmarshal(row.items, &f.Items); err != nil {
			return nil, fmt.Errorf("%w: finalization of session %s: %w", ErrPreservedCorrupt, sessionID, err)
		}
		out = append(out, f)
	}
	return out, nil
}

// ── Postgres ──

// FinalizationTable — 확정 고정의 표. 권한 안내가 이름을 밝힌다.
const FinalizationTable = "pqcaton_merge_finalizations"

// finalizationSchemaSQL — 확정 고정의 표. 활성 정책의 표와 같이 머지의 입력이 아니라 장부에 들지 않는다. items는 쓴 바이트 그대로 남는다(JSON).
const finalizationSchemaSQL = `
CREATE TABLE IF NOT EXISTS pqcaton_merge_finalizations (
    org            TEXT NOT NULL,
    session_id     TEXT NOT NULL CHECK (session_id <> ''),
    payload_sha256 TEXT NOT NULL CHECK (payload_sha256 <> ''),
    activation     BIGINT NOT NULL,
    policy_digest  TEXT NOT NULL,
    file_sha256    TEXT,
    merge_version  TEXT NOT NULL,
    items          JSON NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (org, session_id, payload_sha256, activation),
    FOREIGN KEY (org, activation) REFERENCES pqcaton_merge_policy_activations (org, seq),
    FOREIGN KEY (org, file_sha256) REFERENCES pqcaton_merge_policy_originals (org, file_sha256)
);
`

const finalizationColumns = `session_id, payload_sha256, activation, policy_digest, coalesce(file_sha256, ''), merge_version, items::text, created_at`

func finalizationsIn(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, sql string, args ...any) ([]Finalization, []string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the finalizations: %w", err)
	}
	var texts []string
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Finalization, error) {
		var f Finalization
		var items string
		if err := r.Scan(&f.SessionID, &f.PayloadSHA256, &f.Activation, &f.PolicyDigest, &f.FileSHA256, &f.MergeVersion, &items, &f.PinnedAt); err != nil {
			return f, err
		}
		f.PinnedAt = f.PinnedAt.UTC()
		texts = append(texts, items)
		if err := json.Unmarshal([]byte(items), &f.Items); err != nil {
			return f, fmt.Errorf("%w: finalization of session %s: %w", ErrPreservedCorrupt, f.SessionID, err)
		}
		return f, nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reading the finalizations: %w", err)
	}
	return out, texts, nil
}

// PinFinalization — Store. 활성 정책의 확인과 고정 기록의 커밋이 정책 잠금 하나 안에 있다. 활성화도 같은 잠금을 쓰므로 그 사이에 끼어들지 못한다.
func (p *PgStore) PinFinalization(ctx context.Context, in FinalizationInput) (Finalization, error) {
	raw, err := in.encode()
	if err != nil {
		return Finalization{}, err
	}
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Finalization{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err := p.lockPolicy(ctx, tx); err != nil {
		return Finalization{}, err
	}
	last, err := p.lastActivation(ctx, tx)
	if err != nil {
		return Finalization{}, err
	}
	f, err := in.under(last)
	if err != nil {
		return Finalization{}, err
	}
	was, texts, err := finalizationsIn(ctx, tx, `SELECT `+finalizationColumns+` FROM pqcaton_merge_finalizations
		WHERE org=$1 AND session_id=$2 AND payload_sha256=$3 AND activation=$4`, p.org, f.SessionID, f.PayloadSHA256, f.Activation)
	if err != nil {
		return Finalization{}, err
	}
	if len(was) > 0 {
		if was[0].PolicyDigest != f.PolicyDigest || was[0].MergeVersion != f.MergeVersion || texts[0] != string(raw) {
			return Finalization{}, pinConflict(f)
		}
		return was[0], nil
	}
	var sha any
	if f.FileSHA256 != "" {
		sha = f.FileSHA256
	}
	if err := p.fail("finalization"); err != nil {
		return Finalization{}, err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO pqcaton_merge_finalizations (org, session_id, payload_sha256, activation, policy_digest, file_sha256, merge_version, items)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at`,
		p.org, f.SessionID, f.PayloadSHA256, f.Activation, f.PolicyDigest, sha, f.MergeVersion, string(raw)).Scan(&f.PinnedAt); err != nil {
		return Finalization{}, fmt.Errorf("recording the finalization: %w", err)
	}
	f.PinnedAt = f.PinnedAt.UTC()
	if err := tx.Commit(ctx); err != nil {
		return Finalization{}, err
	}
	return f, nil
}

// Finalizations — Store.
func (p *PgStore) Finalizations(ctx context.Context, sessionID string) ([]Finalization, error) {
	out, _, err := finalizationsIn(ctx, p.pool, `SELECT `+finalizationColumns+` FROM pqcaton_merge_finalizations
		WHERE org=$1 AND session_id=$2 ORDER BY created_at, activation`, p.org, sessionID)
	return out, err
}
