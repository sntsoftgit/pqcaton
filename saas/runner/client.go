// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client — 컨트롤 플레인에 거는 쪽.
//
// **아웃바운드만이다.** 러너가 묻고 컨트롤 플레인이 답한다 — 반대 방향의 연결은 없고,
// 그래서 고객 방화벽에 인바운드 예외가 필요 없다.
type Client struct {
	api   string
	token string
	http  *http.Client
}

// DefaultTimeout — 한 번의 왕복 상한.
//
// 결과 업로드는 본문이 클 수 있어 넉넉히 잡는다. 러너는 스케줄에 깨어나므로 오래 붙들어도
// 남는 프로세스가 없다.
const DefaultTimeout = 2 * time.Minute

// NewClient — 클라이언트를 만든다.
func NewClient(c Config) *Client {
	return &Client{
		api:   strings.TrimRight(c.API, "/"),
		token: c.Token,
		http:  &http.Client{Timeout: DefaultTimeout},
	}
}

// Enrollment — 연결확인 하나의 결과. 대상 하나에 하나다.
//
// **접속에 쓸 수 있는 것이 하나도 없다.** 주소는 러너가 토큰으로 바꾸고 버린다(§6.3.1) —
// 이 구조체에 주소 필드가 아예 없는 것이 그 보장이다.
type Enrollment struct {
	NodeID      string `json:"node_id"`
	Fingerprint string `json:"fingerprint"`
	DisplayName string `json:"display_name"`
	AddrToken   string `json:"addr_token,omitempty"`
	Err         string `json:"error,omitempty"`
}

type resultsRequest struct {
	RunnerID      string            `json:"runner_id"`
	RunnerVersion string            `json:"runner_version"`
	Results       []json.RawMessage `json:"results"`
}

// enrollRequest — 연결확인. **결과와 다른 자리로 간다** — 둘은 같은 때에 올라오지
// 않는다(연결확인은 대상 목록이 바뀔 때, 관측은 매 스케줄).
type enrollRequest struct {
	RunnerID      string       `json:"runner_id"`
	RunnerVersion string       `json:"runner_version"`
	Enrollments   []Enrollment `json:"enrollments"`
}

// Results — 컨트롤 플레인이 무엇을 했는지.
type Results struct {
	Accepted  int `json:"accepted"`
	Duplicate int `json:"duplicate"`
	Rejected  int `json:"rejected"`
	// Pending — 받아들였고 아직 적재하지 않은 수. 선택 필드라 주지 않는 서버에서는 0이다.
	Pending int `json:"pending"`
	// Unverified — pqcota가 「확인 못 했다」로 센 수. 서명을 요구하지 않으므로 늘 전부다.
	Unverified int      `json:"unverified"`
	OffScope   int      `json:"off_scope"`
	Nodes      []string `json:"nodes"`
}

// Enrolled — 연결확인의 판정. 셋으로 갈린다(§6.3).
type Enrolled struct {
	Enrolled    int `json:"enrolled"`
	Held        int `json:"held"`
	FailedNodes int `json:"failed_nodes"`
	// Refused — 한도에 걸려 받지 않은 수. 사유가 함께 온다.
	Refused       int    `json:"refused"`
	RefusedReason string `json:"refused_reason"`
}

// SendResults — 관측 결과를 올린다.
//
// 본문은 이미 읽힌 것을 받는다 — 무엇을 보내고 무엇을 치울지는 [RunOnce]가 정한다.
func (c *Client) SendResults(runnerID string, payloads []json.RawMessage) (Results, error) {
	body := resultsRequest{
		RunnerID: runnerID, RunnerVersion: Version, Results: payloads,
	}
	var out Results
	err := c.post("/v1/runner/results", body, &out)
	return out, err
}

// SendEnrollments — 연결확인을 올린다.
func (c *Client) SendEnrollments(runnerID string, items []Enrollment) (Enrolled, error) {
	body := enrollRequest{
		RunnerID: runnerID, RunnerVersion: Version, Enrollments: items,
	}
	var out Enrolled
	err := c.post("/v1/runner/enrollments", body, &out)
	return out, err
}

// post — 본문을 보내고 응답을 읽는다. 두 경로가 같은 규칙을 쓰게 한 자리다 —
// 갈라 두면 한쪽에만 상태 코드 처리가 빠지는 날이 온다.
func (c *Client) post(path string, body, out any) error {
	buf, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := c.request(http.MethodPost, path, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("cannot read the response: %w", err)
	}
	return nil
}

func (c *Client) request(method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, c.api+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	return req, nil
}

// statusError — 오류를 만들되 **토큰을 담지 않는다.**
//
// 오류는 로그로 가고 로그는 남는다. 요청 URL에도 토큰이 없다(헤더로만 보낸다) —
// 그 성질이 유지되는지는 케이스가 지킨다.
func statusError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return &answerError{code: resp.StatusCode, msg: serverMessage(raw)}
}

// answerError — 200이 아닌 답. 상태 코드로 다시 보낼 만한지를 가른다.
type answerError struct {
	code int
	msg  string
}

func (e *answerError) Error() string {
	return fmt.Sprintf("the control plane answered %d: %s", e.code, e.msg)
}

// refusedContent — **보낸 내용 때문에** 거절됐나. 같은 것을 다시 보내도 같은 답이다.
//
// 토큰이나 계약(401·402·403), 과부하(429), 서버 고장(5xx), 끊긴 연결은 어느 회차를 보내도
// 같으므로 여기 들지 않는다.
func refusedContent(err error) bool {
	var a *answerError
	if !errors.As(err, &a) {
		return false
	}
	switch a.code {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

// serverMessage — 컨트롤 플레인이 보낸 사유를 **사람이 읽는 문장으로** 꺼낸다.
//
// 본문은 `{"error":"…"}`다. 그대로 찍으면 러너 로그에 JSON이 한 겹 더 끼어,
// **제품이 보내는 가장 중요한 말**이 잡음처럼 보인다:
//
//	컨트롤 플레인이 402로 답했다: {"error":"무료 기간이 끝났습니다 — 계약하시거나 …"}
//
// 우리 모양이 아니면 받은 그대로 낸다 — 앞단 프록시나 게이트웨이가 낸 것일 수 있고,
// 그 원문 자체가 단서다. **삼키지 않는다.**
func serverMessage(raw []byte) string {
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err == nil && strings.TrimSpace(body.Error) != "" {
		return strings.TrimSpace(body.Error)
	}
	return strings.TrimSpace(string(raw))
}
