// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	htmlpkg "html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

// nodeDecl: 노드를 고치는 화면의 시험 선언. 모든 노드에 IP가 있고, web은 통신 엣지의 출발지이자 도착지다.
const nodeDecl = `{"org":"acme","scope":["web-gw","web","db"],
 "nodes":[{"name":"web-gw","ips":["10.0.0.1"]},{"name":"web","ips":["10.0.0.2"]},{"name":"db","ips":["10.0.0.9"]}],
 "assets":[{"node":"web-gw","runtime":"openssl","component":"libssl"},{"node":"db","runtime":"openssl","component":"libcrypto"}],
 "edges":[{"src":"web-gw","dst":"web","port":443,"proto":"TLS"},{"src":"web","dst":"db","port":5432,"proto":"TLS"},{"src":"db","dst":"web-gw","port":22,"proto":"SSH"}]}`

func nodeServer(t *testing.T) *server {
	t.Helper()
	s, _ := fullServer(t)
	if err := os.WriteFile(s.decl, []byte(nodeDecl), 0o644); err != nil {
		t.Fatal(err)
	}
	return s
}

// nodeForm: 노드 하나를 고치는(또는 더하는) 화면의 양식.
func nodeForm(t *testing.T, s *server, node string) url.Values {
	t.Helper()
	w := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"="+url.QueryEscape(node))
	if w.Code != http.StatusOK {
		t.Fatalf("GET the node screen of %s = %d", node, w.Code)
	}
	f := formOf(w.Body.String())
	f.Del(ui.RevField)
	return f
}

func fieldOf(t *testing.T, f url.Values, prefix, value string) string {
	t.Helper()
	for k, v := range f {
		if strings.HasPrefix(k, prefix) && len(v) == 1 && v[0] == value {
			return strings.TrimPrefix(k, prefix)
		}
	}
	t.Fatalf("the form has no %s=%s", prefix, value)
	return ""
}

func declOf(t *testing.T, s *server) (nodes, scope []string, edges [][2]string, assets []string) {
	t.Helper()
	var d struct {
		Scope []string `json:"scope"`
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
		Assets []struct {
			Node string `json:"node"`
		} `json:"assets"`
		Edges []struct {
			Src string `json:"src"`
			Dst string `json:"dst"`
		} `json:"edges"`
	}
	if err := json.Unmarshal([]byte(readFile(t, s.decl)), &d); err != nil {
		t.Fatal(err)
	}
	for _, n := range d.Nodes {
		nodes = append(nodes, n.Name)
	}
	for _, e := range d.Edges {
		edges = append(edges, [2]string{e.Src, e.Dst})
	}
	for _, a := range d.Assets {
		assets = append(assets, a.Node)
	}
	return nodes, d.Scope, edges, assets
}

// IC-U274 — **노드를 고치는 화면의 저장 한 번이 선언과 접근 정보를 함께 다룬다.** 접속 정보만 고치면 선언 파일은 바이트까지
// 그대로다. 노드 ID를 바꾸면 그 노드의 접속 행과, 그 노드를 출발지나 도착지로 적은 통신 엣지가 같은 저장에서 새 ID를 따른다
// (화면이 저장 전에 바뀔 엣지 수를 보인다). 새 ID가 다른 노드와 겹치면 전체를 거절하고(422) 그 칸의 오류를 보이며 두 파일은
// 그대로다.
func TestNodeEditSavesBothFilesTogether(t *testing.T) {
	s := nodeServer(t)
	declBefore, hostsBefore := readFile(t, s.decl), readFile(t, s.hosts)

	f := nodeForm(t, s, "web")
	f.Set("host.port."+fieldOf(t, f, "host.id.", "web"), "2201")
	if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), ui.ScreenObserve) {
		t.Fatalf("saving only access details = %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if readFile(t, s.decl) != declBefore {
		t.Error("saving only access details rewrote the declaration file")
	}
	if got := readFile(t, s.hosts); got == hostsBefore || !strings.Contains(got, "web,Web,10.0.0.2,2201,") {
		t.Errorf("the access row was not saved:\n%s", got)
	}

	page := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"=web").Body.String()
	if !strings.Contains(page, `data-rename-edges="2"`) {
		t.Error("the screen does not say how many edges follow a new node ID")
	}
	f = nodeForm(t, s, "web")
	f.Set("node.name."+fieldOf(t, f, "node.was.", "web"), "db")
	declBefore, hostsBefore = readFile(t, s.decl), readFile(t, s.hosts)
	w := postFormLang(t, s, "/decl/save", "ko", withRev(f, s.revFor(ui.ScreenDecl)))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "이 노드 ID는 다른 노드가 쓰고 있습니다") ||
		readFile(t, s.decl) != declBefore || readFile(t, s.hosts) != hostsBefore {
		t.Fatalf("a node ID that another node uses = %d, want 422 with the field error and both files as they were", w.Code)
	}

	f.Set("node.name."+fieldOf(t, f, "node.was.", "web"), "web-01")
	if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("rename = %d\n%s", w.Code, w.Body.String())
	}
	nodes, scope, edges, _ := declOf(t, s)
	want := [][2]string{{"web-gw", "web-01"}, {"web-01", "db"}, {"db", "web-gw"}}
	if strings.Join(nodes, ",") != "web-gw,web-01,db" || !strings.Contains(strings.Join(scope, ","), "web-01") || len(edges) != 3 || edges[0] != want[0] || edges[1] != want[1] || edges[2] != want[2] {
		t.Errorf("after the rename: nodes %v scope %v edges %v", nodes, scope, edges)
	}
	if got := readFile(t, s.hosts); !strings.Contains(got, "web-01,Web,10.0.0.2,2201,") || strings.Contains(got, "\nweb,") {
		t.Errorf("the access row did not follow the new node ID:\n%s", got)
	}
}

// IC-U275 — **오래된 양식은 다른 탭의 변경을 덮지 않는다.** 노드를 고치는 화면을 연 뒤 접근 정보 파일이 바뀌었으면(다른 노드의
// 줄이라도) 그 양식의 저장은 409이고 두 파일은 바뀐 그대로다. 선언이 바뀐 경우도 같다. 양식에 숨어 실린 다른 노드의 옛 값이
// 쓰이지 않는다.
func TestStaleNodeFormIsRefused(t *testing.T) {
	s := nodeServer(t)
	// 접근 정보가 바뀐 경우.
	old, rev := nodeForm(t, s, "web"), s.revFor(ui.ScreenDecl)
	other := nodeForm(t, s, "db")
	other.Set("host.port."+fieldOf(t, other, "host.id.", "db"), "2203")
	if w := postForm(t, s, "/decl/save", withRev(other, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("the other tab's save = %d", w.Code)
	}
	declMid, hostsMid := readFile(t, s.decl), readFile(t, s.hosts)
	old.Set("host.name."+fieldOf(t, old, "host.id.", "web"), "Stale")
	if w := postForm(t, s, "/decl/save", withRev(old, rev)); w.Code != http.StatusConflict || readFile(t, s.decl) != declMid || readFile(t, s.hosts) != hostsMid {
		t.Fatalf("a form opened before the access details changed = %d, want 409 and both files as the other tab left them", w.Code)
	}
	// 선언이 바뀐 경우.
	old, rev = nodeForm(t, s, "web"), s.revFor(ui.ScreenDecl)
	other = nodeForm(t, s, "db")
	other.Set("node.ips."+fieldOf(t, other, "node.was.", "db"), "10.0.0.9, 10.0.0.19")
	if w := postForm(t, s, "/decl/save", withRev(other, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("the other tab's save = %d", w.Code)
	}
	declMid, hostsMid = readFile(t, s.decl), readFile(t, s.hosts)
	old.Set("host.name."+fieldOf(t, old, "host.id.", "web"), "Stale")
	if w := postForm(t, s, "/decl/save", withRev(old, rev)); w.Code != http.StatusConflict || readFile(t, s.decl) != declMid || readFile(t, s.hosts) != hostsMid ||
		!strings.Contains(declMid, "10.0.0.19") {
		t.Fatalf("a form opened before the declaration changed = %d, want 409 and the other node's change kept", w.Code)
	}
}

// IC-U276 — **「노드 추가」는 새 노드 하나만 적는 화면이고, 거절돼도 적은 값이 남는다.** 잘못된 IP로 저장하면 422이고 두 파일은
// 그대로이며, 다시 그린 화면은 추가 화면 그대로이고 노드 ID · IP · 별칭 · 접속 IP를 적은 대로 싣는다. 고쳐서 저장하면 선언과 접근
// 정보에 그 노드가 함께 들어가고 01로 돌아간다. 추가 화면에는 삭제로 가는 길이 없다.
func TestAddingANodeKeepsWhatWasTyped(t *testing.T) {
	s := nodeServer(t)
	page := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"="+url.QueryEscape(ui.NodeNew)).Body.String()
	if !strings.Contains(page, "data-node-adding") || strings.Contains(page, "data-node-delete") {
		t.Fatal("the add screen is not the one-node screen, or it offers to delete")
	}
	f := nodeForm(t, s, ui.NodeNew)
	hn := ""
	for k := range f {
		if strings.HasPrefix(k, "host.new.") {
			hn = strings.TrimPrefix(k, "host.new.")
		}
	}
	nn := f.Get("host.new." + hn)
	if hn == "" || nn == "" {
		t.Fatalf("the add screen has no access row for the new node: %v", f)
	}
	f.Set("node.name."+nn, "audit")
	f.Set("node.ips."+nn, "999.1.1")
	f.Set("host.name."+hn, "Audit App")
	f.Set("host.ip."+hn, "10.0.0.33")
	f.Set("host.user."+hn, "ops")
	declBefore, hostsBefore := readFile(t, s.decl), readFile(t, s.hosts)
	w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl)))
	body := w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || readFile(t, s.decl) != declBefore || readFile(t, s.hosts) != hostsBefore {
		t.Fatalf("a malformed IP = %d, want 422 and both files as they were", w.Code)
	}
	for _, want := range []string{"data-node-adding", `value="audit"`, `value="999.1.1"`, `value="Audit App"`, `value="10.0.0.33"`, `value="ops"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the refused add screen lacks %s", want)
		}
	}
	again := formOf(body)
	again.Del(ui.RevField)
	again.Set("node.ips."+fieldOf(t, again, "node.name.", "audit"), "10.0.0.33")
	if w := postForm(t, s, "/decl/save", withRev(again, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), ui.ScreenObserve) {
		t.Fatalf("the corrected add = %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if nodes, _, _, _ := declOf(t, s); strings.Join(nodes, ",") != "web-gw,web,db,audit" || !strings.Contains(readFile(t, s.hosts), "audit,Audit App,10.0.0.33,") {
		t.Errorf("the node was not added to both files: %v\n%s", nodes, readFile(t, s.hosts))
	}
	if row := get(t, s, ui.ScreenObserve+"?lang=ko").Body.String(); !strings.Contains(row, `data-node-edit="audit"`) || !strings.Contains(row, "관측되지 않음") {
		t.Error("01 does not list the new node as not observed")
	}
}

// IC-U277 — **노드 삭제는 서버가 그린 확인 화면을 거치고, 확인한 뒤 달라졌으면 다시 확인받는다.** 「이 노드 삭제」는 확인
// 화면으로 가는 링크다(스크립트가 없어도 확인을 거친다). 확인 화면은 노드 ID · 접속 행 · 기대 자산 · 통신 엣지를 보이고, 여는
// 것만으로는 두 파일이 바뀌지 않는다. 비밀번호와 키 경로는 화면에도 양식에도 없다. 확인한 뒤 다른 탭이 그 노드의 **키 경로만**
// 고쳐도(화면에 보이지 않는 값이다) 이전 확인은 409이고 두 파일에 더 바뀌는 것이 없다. 다시 확인하면 선언의 노드 · `scope`
// 목록의 그 노드 ID · 기대 자산 · 그 노드가 한쪽 끝인 통신 엣지와 접근 정보의 그 행이 함께 빠진다.
func TestNodeDeleteIsConfirmedAgainstTheFiles(t *testing.T) {
	s := nodeServer(t)
	if page := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"=db").Body.String(); !strings.Contains(page, `href="`+ui.NodeDeletePath+`?lang=ko&amp;node=db" data-node-delete`) || strings.Contains(page, "data-confirm") {
		t.Fatal("the delete control is not a link to the confirmation page")
	}
	declBefore, hostsBefore := readFile(t, s.decl), readFile(t, s.hosts)
	w := get(t, s, ui.NodeDeletePath+"?lang=ko&"+ui.NodeParam+"=db")
	page := w.Body.String()
	for _, want := range []string{`data-node-delete-confirm="db"`, "10.0.0.9", "libcrypto", "<code>web</code> → <code>db</code>", "<code>db</code> → <code>web-gw</code>", "data-node-delete-cancel"} {
		if !strings.Contains(page, want) {
			t.Errorf("the confirmation page lacks %s", want)
		}
	}
	if w.Code != http.StatusOK || readFile(t, s.decl) != declBefore || readFile(t, s.hosts) != hostsBefore {
		t.Fatal("opening the confirmation page changed a file")
	}
	if strings.Contains(page, "s3cret-pw") || strings.Contains(page, "id_ed25519") || strings.Contains(page, "/keys/") {
		t.Fatal("the confirmation page carries a password or a key path")
	}
	confirm := hiddenFields(page)
	confirm.Del(ui.CSRFField)

	// 다른 탭이 그 노드의 키 경로만 고친다.
	other := nodeForm(t, s, "db")
	other.Set("host.key."+fieldOf(t, other, "host.id.", "db"), "/keys/other")
	if w := postForm(t, s, "/decl/save", withRev(other, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("the other tab's save = %d\n%s", w.Code, w.Body.String())
	}
	declMid, hostsMid := readFile(t, s.decl), readFile(t, s.hosts)
	if !strings.Contains(hostsMid, "/keys/other") {
		t.Fatal("the other tab's change was not saved")
	}
	w = postForm(t, s, ui.NodeDeletePath, confirm)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "data-node-delete-changed") || readFile(t, s.decl) != declMid || readFile(t, s.hosts) != hostsMid {
		t.Fatalf("the earlier confirmation after only the key path changed = %d, want 409, asking again, and no further change", w.Code)
	}
	if strings.Contains(w.Body.String(), "/keys/other") {
		t.Error("the page that asks again carries the key path")
	}
	again := hiddenFields(w.Body.String())
	again.Del(ui.CSRFField)
	if w := postForm(t, s, ui.NodeDeletePath, again); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), ui.ScreenObserve) {
		t.Fatalf("the delete after confirming again = %d\n%s", w.Code, w.Body.String())
	}
	nodes, scope, edges, assets := declOf(t, s)
	if strings.Join(nodes, ",") != "web-gw,web" || strings.Join(scope, ",") != "web-gw,web" || len(edges) != 1 || edges[0] != [2]string{"web-gw", "web"} || strings.Join(assets, ",") != "web-gw" {
		t.Errorf("after the delete: nodes %v scope %v edges %v assets %v", nodes, scope, edges, assets)
	}
	if got := readFile(t, s.hosts); strings.Contains(got, "\ndb,") || !strings.Contains(got, "web,Web,10.0.0.2,") {
		t.Errorf("the access row of the deleted node is still there, or another row is gone:\n%s", got)
	}
}

// IC-U278 — **02는 대조에 쓴 결과의 출처를 셋으로 가른다.** 결과 폴더가 비어 있으면 「대조할 결과가 없습니다」이고, 결과가 있는데
// 화면의 실행 표식이 없으면 「화면 밖에서 받은 결과 · 관측 시각 확인 불가」다(폴더의 시각이나 앞선 실행의 시각으로 대신하지
// 않는다). 화면에서 돌린 관측의 결과면 그 실행이 끝난 때(UTC)와 노드 · 파일 수를 적는다.
func TestSurveySaysWhereTheResultsCameFrom(t *testing.T) {
	s := runReady(t, "ok")
	used := func() string {
		t.Helper()
		page := get(t, s, ui.ScreenSurvey+"?lang=ko").Body.String()
		i := strings.Index(page, `data-used="`)
		if i < 0 {
			return ""
		}
		return page[i : i+strings.Index(page[i:], "</p>")]
	}
	// 시험 서버의 결과 폴더에는 화면이 돌리지 않은 결과가 들어 있다.
	if got := used(); !strings.HasPrefix(got, `data-used="outside"`) {
		t.Errorf("with results the screen did not produce: %q", got)
	}
	if w := postForm(t, s, ui.RunPath, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("start = %d\n%s", w.Code, w.Body.String())
	}
	if st := waitRun(t, s); st.State != ui.RunDone {
		t.Fatalf("state %s\n%s", st.State, st.Log)
	}
	if got := used(); !strings.HasPrefix(got, `data-used="run"`) || !strings.Contains(got, " UTC") || !strings.Contains(got, "노드 2곳") {
		t.Errorf("after an observation run from the screen: %q", got)
	}
	// 실행 표식만 없앤다: 결과는 그대로이고, 어느 실행의 것인지는 알 수 없게 된다.
	if err := os.Remove(s.results + "/" + currentMark); err != nil {
		t.Fatal(err)
	}
	got := used()
	if !strings.HasPrefix(got, `data-used="outside"`) || !strings.Contains(got, "화면 밖에서 받은 결과 · 관측 시각 확인 불가") || strings.Contains(got, "UTC") {
		t.Errorf("with results and no run mark: %q", got)
	}
	if page := get(t, s, ui.ScreenSurvey+"?lang=ko").Body.String(); !strings.Contains(page, "data-last-run-other") {
		t.Error("02 does not say the last run is not the one whose results are used")
	}
	// 결과 폴더를 비운다.
	left, err := os.ReadDir(s.results)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range left {
		if err := os.RemoveAll(s.results + "/" + e.Name()); err != nil {
			t.Fatal(err)
		}
	}
	if got := used(); !strings.HasPrefix(got, `data-used="none"`) || !strings.Contains(got, "대조할 결과가 없습니다") || strings.Contains(got, "화면 밖에서 받은 결과") {
		t.Errorf("with an empty results folder: %q", got)
	}
}

// IC-U279 — **다른 노드에 전부터 있던 흠이 지금 고치는 노드의 저장을 막지 않는다.** 선언의 스코프 목록에만 있고 IP가 없는
// 노드를 그대로 둔 채 다른 노드의 접속 정보만 고치면 저장되고, 선언 파일은 바이트까지 그대로이며 접근 정보 파일은 그 노드의
// 행만 달라진다. 노드 ID를 바꾸는 저장도 그 노드의 것만 바꾼다(IP 없는 노드는 스코프 목록에 그대로 남는다). 지금 고치는
// 노드의 마지막 IP를 지우면 전처럼 422이고, 그 노드의 화면에서 그 칸을 짚으며 두 파일은 그대로다.
func TestAnotherNodesFlawDoesNotBlockThisNode(t *testing.T) {
	s := nodeServer(t)
	withGhost := strings.Replace(nodeDecl, `"scope":["web-gw","web","db"]`, `"scope":["web-gw","web","db","ghost"]`, 1)
	if withGhost == nodeDecl {
		t.Fatal("the test declaration has no scope list to extend")
	}
	if err := os.WriteFile(s.decl, []byte(withGhost), 0o644); err != nil {
		t.Fatal(err)
	}
	hostsBefore := readFile(t, s.hosts)

	f := nodeForm(t, s, "web")
	f.Set("host.port."+fieldOf(t, f, "host.id.", "web"), "2203")
	if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), ui.ScreenObserve) {
		t.Fatalf("saving access details beside a node with no IP = %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if readFile(t, s.decl) != withGhost {
		t.Error("saving only access details rewrote the declaration file")
	}
	was, now := strings.Split(hostsBefore, "\n"), strings.Split(readFile(t, s.hosts), "\n")
	if len(was) != len(now) {
		t.Fatalf("the access file changed its number of lines: %d -> %d", len(was), len(now))
	}
	changed := 0
	for i := range was {
		if was[i] == now[i] {
			continue
		}
		changed++
		if !strings.HasPrefix(now[i], "web,") || !strings.Contains(now[i], ",2203,") {
			t.Errorf("a line other than the row of web changed: %q -> %q", was[i], now[i])
		}
	}
	if changed != 1 {
		t.Errorf("%d access lines changed, want only the row of web", changed)
	}

	// 지금 고치는 노드의 마지막 IP를 지우면 거절한다. 그 노드의 화면에 머물고 그 칸을 짚는다.
	declMid, hostsMid := readFile(t, s.decl), readFile(t, s.hosts)
	f = nodeForm(t, s, "web")
	ips := "node.ips." + fieldOf(t, f, "node.was.", "web")
	f.Set(ips, "")
	w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl)))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("clearing the last IP of the node being edited = %d, want 422", w.Code)
	}
	page := w.Body.String()
	if !strings.Contains(page, "data-node-editing") || !strings.Contains(page, `id="`+ui.FieldErrID(ips)+`"`) {
		t.Error("the refusal does not stay on the node screen and mark its IP field")
	}
	if n := strings.Count(page, `aria-invalid="true"`); n != 1 {
		t.Errorf("the refusal marks %d fields, want only the IP of the node being edited", n)
	}
	if readFile(t, s.decl) != declMid || readFile(t, s.hosts) != hostsMid {
		t.Error("a refused save changed a file")
	}

	// 노드 ID를 바꾸는 저장도 그 노드의 것만 바꾼다.
	f = nodeForm(t, s, "web")
	f.Set("node.name."+fieldOf(t, f, "node.was.", "web"), "edge")
	if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("renaming a node beside a node with no IP = %d\n%s", w.Code, w.Body.String())
	}
	nodes, scope, edges, _ := declOf(t, s)
	if strings.Join(nodes, ",") != "web-gw,edge,db" || strings.Join(scope, ",") != "web-gw,edge,db,ghost" {
		t.Errorf("after the rename: nodes %v scope %v", nodes, scope)
	}
	for _, e := range edges {
		if e[0] == "web" || e[1] == "web" {
			t.Errorf("an edge still names the old node ID: %v", e)
		}
	}
	if !strings.Contains(readFile(t, s.hosts), "\nedge,") {
		t.Error("the access row did not follow the new node ID")
	}
}

var ingestConfirmForm = regexp.MustCompile(`(?s)<form[^>]*action="` + ui.IngestConfirmPath + `"[^>]*>(.*?)</form>`)

// IC-U280 — **02가 그린 적재 양식은 화면이 준 값 그대로 보내면 확인 화면으로 간다.** 이력 적재가 01에서 02로 옮겨 왔어도 그
// 확인이 재는 rev는 접근 정보의 것이다. 02가 자기 화면의 rev를 실으면 단추를 누를 때마다 「화면이 오래됐다」(409)로 거절된다.
// 양식의 rev를 시험이 바꿔 끼우지 않고 그대로 보낸다.
func TestSurveyIngestFormCarriesTheRevItsConfirmChecks(t *testing.T) {
	s, _ := ingestServer(t)
	page := get(t, s, ui.ScreenSurvey+"?lang=ko").Body.String()
	found := ingestConfirmForm.FindAllStringSubmatch(page, -1)
	if len(found) == 0 {
		t.Fatal("02 offers no ingest although the results are signed and the ingest is configured")
	}
	for _, m := range found {
		f := hiddenFields(m[1])
		if got, want := f.Get(ui.RevField), s.revFor(ui.ScreenObserve); got == "" || got != want {
			t.Errorf("the ingest form on 02 carries rev %q, want the rev of the access details %q", got, want)
		}
		f.Del(ui.CSRFField)
		if w := postFormLang(t, s, ui.IngestConfirmPath, "ko", f); w.Code != http.StatusOK {
			t.Errorf("posting the ingest form as 02 drew it = %d, want the confirmation page\n%s", w.Code, w.Body.String())
		}
	}
}

var edgeEnds = regexp.MustCompile(`(?s)name="edge\.src\.\d+" value="([^"]*)".*name="edge\.dst\.\d+" value="([^"]*)"|name="edge\.dst\.\d+" value="([^"]*)".*name="edge\.src\.\d+" value="([^"]*)"`)

// edgeTables: 노드 화면의 두 표와 숨겨 실린 줄에 든 통신(「여는 쪽>받는 쪽」). 표마다 쪽을 적지 않은 줄의 수도 센다.
func edgeTables(t *testing.T, page string) (out, in, hidden []string, either int) {
	t.Helper()
	part := func(from, to string) string {
		i := strings.Index(page, from)
		if i < 0 {
			t.Fatalf("the node screen has no %s", from)
		}
		j := strings.Index(page[i:], to)
		if j < 0 {
			return page[i:]
		}
		return page[i : i+j]
	}
	rows := func(seg string) []string {
		var got []string
		for _, row := range strings.Split(seg, "</tr>") {
			m := edgeEnds.FindStringSubmatch(row)
			if m == nil {
				continue
			}
			if m[1] != "" || m[2] != "" {
				got = append(got, m[1]+">"+m[2])
			} else {
				got = append(got, m[4]+">"+m[3])
			}
		}
		return got
	}
	outSeg, inSeg := part(`data-node-edges="out"`, `data-node-edges="in"`), part(`data-node-edges="in"`, `<table hidden>`)
	either = strings.Count(outSeg, `data-edge-expect="either"`) + strings.Count(inSeg, `data-edge-expect="either"`)
	return rows(outSeg), rows(inSeg), rows(part(`<table hidden>`, `</table>`)), either
}

// IC-U281 — **노드의 기대 통신은 그 노드를 고치는 화면에서 「여는 통신」과 「받는 통신」으로 나눠 적는다.** 「여는 통신」 표에는
// 여는 쪽 칸이, 「받는 통신」 표에는 받는 쪽 칸이 없다: 그쪽은 그 노드이고 서버가 그 노드의 ID로 채운다. 다른 노드의 기대는
// 숨겨 싣는다. 쪽을 적지 않은 예전 줄은 양쪽 노드의 화면에 「어느 쪽에서든 관측」으로 보인다. 01에는 통신을 고치러 가는 단추가
// 따로 없다. 포트를 고치고 한 줄을 더해 저장하면 그 노드의 줄만 달라진다. 더한 줄의 받는 쪽을 비우면 422이고 그 노드의 화면에
// 머물러 그 칸을 짚으며 선언 파일은 그대로다. 도움말은 포트가 받는 쪽의 포트라고 적는다.
func TestNodeScreenEditsTheEdgesOfThatNode(t *testing.T) {
	s := nodeServer(t)
	if body := get(t, s, ui.ScreenObserve+"?lang=ko").Body.String(); strings.Contains(body, "data-edges-edit") {
		t.Error("01 still has a separate way to edit the edges")
	}
	page := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"=db").Body.String()
	if !strings.Contains(page, "받는 쪽(도착지)이 연결을 받는 포트") || !strings.Contains(page, "이 노드가 연결을 받는 포트") {
		t.Error("the help of the two tables does not say whose port it is")
	}
	// db가 여는 통신은 db → web-gw, 받는 통신은 web → db다. web-gw → web은 다른 노드 사이의 통신이라 숨겨 실린다.
	out, in, hidden, either := edgeTables(t, page)
	if strings.Join(out, ",") != "db>web-gw" || strings.Join(in, ",") != "web>db" || strings.Join(hidden, ",") != "web-gw>web" || either != 2 {
		t.Fatalf("the node screen of db: opens %v, accepts %v, hides %v, %d lines with no side", out, in, hidden, either)
	}
	i := strings.Index(page, `data-node-edges="out"`)
	if seg := page[i : i+strings.Index(page[i:], `data-node-edges="in"`)]; strings.Contains(seg, `type="text" name="edge.src.`) {
		t.Error("the table of outgoing communications asks for the opening side")
	}
	if seg := page[strings.Index(page, `data-node-edges="in"`):strings.Index(page, `<table hidden>`)]; strings.Contains(seg, `type="text" name="edge.dst.`) {
		t.Error("the table of incoming communications asks for the accepting side")
	}

	f := nodeForm(t, s, "db")
	f.Set("edge.port."+fieldOf(t, f, "edge.src.", "db"), "2222")
	f.Set(ui.EdgeOwnField+"90", "1")
	f.Set("edge.expect.90", "src")
	f.Set("edge.dst.90", "")
	f.Set("edge.port.90", "9000")
	before := readFile(t, s.decl)
	w := postFormLang(t, s, "/decl/save", "ko", withRev(f, s.revFor(ui.ScreenDecl)))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "data-node-editing") || strings.Count(w.Body.String(), `aria-invalid="true"`) != 1 || readFile(t, s.decl) != before {
		t.Fatalf("a new edge with no destination = %d, want 422 on the node screen with that one field marked and the file as it was", w.Code)
	}
	// 거절한 화면에서도 그 줄은 「여는 통신」 표에 남는다.
	if out, _, _, _ := edgeTables(t, w.Body.String()); len(out) != 2 {
		t.Errorf("the refused screen shows %v under outgoing communications, want the edited line and the new one", out)
	}
	f.Set("edge.dst.90", "web")
	if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("saving the edges of db = %d\n%s", w.Code, w.Body.String())
	}
	if got, want := sidedEdges(t, s), "web-gw>web:443@either web>db:5432@either db>web-gw:2222@either db>web:9000@src"; got != want {
		t.Errorf("edges after the save:\n got %s\nwant %s", got, want)
	}
}

// sidedDecl: 같은 통신 web → db를 web(여는 쪽)과 db(받는 쪽)가 각자 선언하고, db가 등록하지 않은 주소에서 받는 통신과 쪽을
// 적지 않은 옛 줄(db → web-gw)이 함께 있는 선언.
const sidedDecl = `{"org":"acme","scope":["web-gw","web","db"],
 "nodes":[{"name":"web-gw","ips":["10.0.0.1"]},{"name":"web","ips":["10.0.0.2"]},{"name":"db","ips":["10.0.0.9"]}],
 "assets":[],
 "edges":[{"src":"web","dst":"db","port":5432,"proto":"TLS","expect_at":"src"},{"src":"web","dst":"db","port":5432,"proto":"TLS","expect_at":"dst"},
  {"src":"203.0.113.9","dst":"db","port":443,"proto":"TLS","expect_at":"dst"},{"src":"db","dst":"web-gw","port":22,"proto":"SSH"}]}`

func sidedEdges(t *testing.T, s *server) string {
	t.Helper()
	var d struct {
		Edges []struct {
			Src, Dst string
			Port     int
			ExpectAt string `json:"expect_at"`
		}
	}
	if err := json.Unmarshal([]byte(readFile(t, s.decl)), &d); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range d.Edges {
		side := e.ExpectAt
		if side == "" {
			side = "either"
		}
		out = append(out, e.Src+">"+e.Dst+":"+strconv.Itoa(e.Port)+"@"+side)
	}
	return strings.Join(out, " ")
}

// IC-U282 — **한쪽 노드의 기대를 고치거나 지워도 같은 통신의 반대쪽 기대는 남는다.** 선언의 통신 줄은 어느 노드의 기대인지를
// 들고(`expect_at`), 화면의 저장은 그 값을 잃지 않는다.
//
//   - 여는 노드(web)의 화면에서 포트를 고치면 web의 「여는 통신」 줄만 바뀌고, 받는 노드(db)가 선언한 같은 통신의 줄과
//     등록하지 않은 주소에서 받는 통신의 줄은 그대로다.
//   - web의 화면에서 그 줄을 지우고 저장해도 db의 줄은 남는다.
//   - 쪽을 적지 않은 옛 줄은 포트를 고쳐도 쪽을 적지 않은 줄이다(고친 것만으로 그 노드의 기대로 바뀌지 않는다).
//   - 노드 화면에서 새로 적은 줄은 그 노드의 「여는 통신」이다.
//   - 전체 편집 화면에서 저장해도 줄마다의 값이 그대로다.
func TestOneSidesExpectationIsEditedAlone(t *testing.T) {
	s := nodeServer(t)
	if err := os.WriteFile(s.decl, []byte(sidedDecl), 0o644); err != nil {
		t.Fatal(err)
	}
	save := func(f url.Values, what string) {
		t.Helper()
		if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
			t.Fatalf("%s = %d\n%s", what, w.Code, w.Body.String())
		}
	}
	// web의 화면에는 web이 여는 통신 한 줄만 보인다(db의 기대로 적힌 같은 통신은 숨겨 실린다).
	f := nodeForm(t, s, "web")
	var own []string
	for k := range f {
		if strings.HasPrefix(k, ui.EdgeOwnField) {
			own = append(own, strings.TrimPrefix(k, ui.EdgeOwnField))
		}
	}
	if len(own) != 1 || f.Get("edge.expect."+own[0]) != "src" {
		t.Fatalf("the screen of web owns the edge rows %v (expect %q), want its one outgoing expectation", own, f.Get("edge.expect."+own[0]))
	}
	f.Set("edge.port."+own[0], "5433")
	save(f, "changing the port of the outgoing expectation of web")
	if got, want := sidedEdges(t, s), "web>db:5433@src web>db:5432@dst 203.0.113.9>db:443@dst db>web-gw:22@either"; got != want {
		t.Errorf("after web changed its port:\n got %s\nwant %s", got, want)
	}

	// 쪽을 적지 않은 줄을 db의 화면에서 고친다. 새 줄도 하나 더한다.
	f = nodeForm(t, s, "db")
	f.Set("edge.port."+fieldOf(t, f, "edge.dst.", "web-gw"), "2222")
	f.Set(ui.EdgeOwnField+"90", "1")
	f.Set("edge.expect.90", "src")
	f.Set("edge.dst.90", "web")
	f.Set("edge.port.90", "9000")
	save(f, "editing the line with no side and adding an outgoing expectation on db")
	if got, want := sidedEdges(t, s), "web>db:5433@src web>db:5432@dst 203.0.113.9>db:443@dst db>web-gw:2222@either db>web:9000@src"; got != want {
		t.Errorf("after db edited its lines:\n got %s\nwant %s", got, want)
	}

	// 전체 편집 화면에서 그대로 저장한다: 줄마다의 값이 남는다.
	w := get(t, s, ui.ScreenDecl+"?lang=ko")
	full := formOf(w.Body.String())
	full.Del(ui.RevField)
	before := sidedEdges(t, s)
	full.Set("org", "acme-2")
	save(full, "saving the full edit screen")
	if got := sidedEdges(t, s); got != before {
		t.Errorf("the full edit screen changed which node expects an edge:\n got %s\nwant %s", got, before)
	}

	// web이 자기 기대를 지운다. db의 기대는 남는다.
	f = nodeForm(t, s, "web")
	for k := range f {
		if strings.HasPrefix(k, ui.EdgeOwnField) {
			n := strings.TrimPrefix(k, ui.EdgeOwnField)
			for _, field := range []string{"own", "src", "dst", "port", "proto", "expect"} {
				f.Del("edge." + field + "." + n)
			}
		}
	}
	save(f, "removing the outgoing expectation of web")
	if got, want := sidedEdges(t, s), "web>db:5432@dst 203.0.113.9>db:443@dst db>web-gw:2222@either db>web:9000@src"; got != want {
		t.Errorf("after web removed its expectation:\n got %s\nwant %s", got, want)
	}
}

// IC-U283 — **받는 노드의 화면에서 등록하지 않은 상대가 여는 통신을 선언하고, 쪽을 적지 않은 줄은 고를 때만 그 노드의 기대가
// 된다.**
//
//   - 「받는 통신」 표에 여는 쪽을 IP로 적어 더하면 그 줄은 받는 노드의 기대(`expect_at: dst`)이고 받는 쪽은 그 노드다.
//     전체 편집 화면의 「보내는 쪽 노드가 관리 대상이 아닙니다」로 짚이지 않는다.
//   - 쪽을 적지 않은 줄의 포트를 받는 노드의 화면에서 고쳐도 쪽을 적지 않은 줄이다. 「이 노드의 기대로 전환」을 골라 저장한
//     줄만 받는 노드의 기대가 된다. 여는 노드의 화면에서 고르면 여는 노드의 기대가 된다.
//   - 01의 노드 표는 그 노드가 기대한다고 선언한 통신(여는 통신과 받는 통신)을 센다.
func TestInboundFromAnUnlistedPeerAndConvertingAnOldLine(t *testing.T) {
	s := nodeServer(t)
	save := func(f url.Values, what string) {
		t.Helper()
		if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
			t.Fatalf("%s = %d\n%s", what, w.Code, w.Body.String())
		}
	}
	f := nodeForm(t, s, "db")
	f.Set(ui.EdgeInField+"5090", "1")
	f.Set("edge.expect.5090", "dst")
	f.Set("edge.src.5090", "203.0.113.9")
	f.Set("edge.port.5090", "5432")
	f.Set("edge.proto.5090", "TLS")
	// 쪽을 적지 않은 줄(web → db)의 포트만 고친다. 전환은 고르지 않는다.
	f.Set("edge.port."+fieldOf(t, f, "edge.src.", "web"), "5433")
	save(f, "declaring an inbound connection from an unlisted address on db")
	if got, want := sidedEdges(t, s), "web-gw>web:443@either web>db:5433@either db>web-gw:22@either 203.0.113.9>db:5432@dst"; got != want {
		t.Errorf("after db declared an inbound connection:\n got %s\nwant %s", got, want)
	}
	page := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"=db").Body.String()
	if _, in, _, _ := edgeTables(t, page); strings.Join(in, ",") != "web>db,203.0.113.9>db" {
		t.Errorf("the node screen of db accepts %v, want the line with no side and the one from the unlisted address", in)
	}
	if full := get(t, s, ui.ScreenDecl+"?lang=ko").Body.String(); strings.Contains(full, "보내는 쪽 노드가 관리 대상이 아닙니다") {
		t.Error("the inbound expectation from an unlisted address is flagged as an edge whose sending node is not in scope")
	}

	// db가 web → db를 자기 기대로 바꾼다. web-gw는 db → web-gw를 고르지 않고 포트만 고친다.
	f = nodeForm(t, s, "db")
	f.Set(ui.EdgeConvertField+fieldOf(t, f, "edge.src.", "web"), "1")
	save(f, "making the line with no side the expectation of db")
	f = nodeForm(t, s, "web-gw")
	f.Set("edge.port."+fieldOf(t, f, "edge.src.", "db"), "2222")
	f.Set(ui.EdgeConvertField+fieldOf(t, f, "edge.dst.", "web"), "1")
	save(f, "editing one old line and converting another on web-gw")
	if got, want := sidedEdges(t, s), "web-gw>web:443@src web>db:5433@dst db>web-gw:2222@either 203.0.113.9>db:5432@dst"; got != want {
		t.Errorf("after the conversions:\n got %s\nwant %s", got, want)
	}
	// web의 화면: web → db는 이제 db의 기대라 web의 「여는 통신」에 없다. web-gw → web은 web-gw의 기대라 「받는 통신」에 없다.
	out, in, hidden, _ := edgeTables(t, get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"=web").Body.String())
	if len(out) != 0 || len(in) != 0 || len(hidden) != 4 {
		t.Errorf("the node screen of web: opens %v, accepts %v, hides %v, want nothing of its own", out, in, hidden)
	}
	// 01의 노드 표: web-gw 2(여는 통신 하나, 쪽을 적지 않은 받는 통신 하나) · web 0 · db 3.
	obs := get(t, s, ui.ScreenObserve+"?lang=ko").Body.String()
	for node, want := range map[string]string{"web-gw": "2", "web": "0", "db": "3"} {
		if !regexp.MustCompile(`(?s)data-target-node="` + node + `".*?data-want-edges>` + want + `<`).MatchString(obs) {
			t.Errorf("01 does not count %s expected communications for %s", want, node)
		}
	}
}

var (
	addBtn    = regexp.MustCompile(`id="add-(edge|inedge)"[^>]*>\s*<button[^>]*hx-get="([^"]*)"`)
	ariaLabel = regexp.MustCompile(`name="(edge\.[a-z]+\.\d+)"[^>]*aria-label="([^"]*)"|aria-label="([^"]*)"[^>]*name="(edge\.[a-z]+\.\d+)"`)
)

// IC-U284 — **노드 화면의 두 통신 표는 줄의 식별자를 함께 발급하고, 낭독기에는 표 이름 · 표 안의 행 번호 · 칸 이름을 전한다.**
// 「여는 통신」과 「받는 통신」에서 번갈아 「엣지 추가」를 누르면, 새 줄마다 식별자가 다르고(한 단추가 줄을 내주면 두 단추가
// 함께 다음 식별자로 바뀐다) 접근성 이름은 「받는 통신 2행, 여는 쪽 (노드 ID 또는 IP)」처럼 읽힌다. 식별자 숫자는 이름에
// 들어가지 않는다. 그 줄들을 채워 한 번에 저장하면 네 줄이 모두 그 표의 쪽으로 저장된다. 쪽을 적지 않은 예전 줄의 삭제
// 단추 가까이에는 양쪽 노드 화면에서 함께 사라진다는 안내가 있다.
func TestNodeEdgeTablesShareRowIDs(t *testing.T) {
	s := nodeServer(t)
	page := get(t, s, ui.ScreenDecl+"?lang=ko&"+ui.NodeParam+"=db").Body.String()
	if n := strings.Count(page, "data-edge-either-drop"); n != 2 {
		t.Errorf("%d lines with no side carry the note that removing them takes them off both screens, want 2", n)
	}
	btn := map[string]string{}
	for _, m := range addBtn.FindAllStringSubmatch(page, -1) {
		btn[m[1]] = htmlpkg.UnescapeString(m[2])
	}
	if btn["edge"] == "" || btn["inedge"] == "" {
		t.Fatalf("the node screen lacks the add buttons of both tables: %v", btn)
	}
	f := nodeForm(t, s, "db")
	seen := map[string]bool{}
	var labels []string
	for step, table := range []string{"edge", "inedge", "inedge", "edge"} {
		w := get(t, s, btn[table])
		if w.Code != http.StatusOK {
			t.Fatalf("add %d (%s) = %d", step, table, w.Code)
		}
		frag := w.Body.String()
		for _, m := range addBtn.FindAllStringSubmatch(frag, -1) {
			btn[m[1]] = htmlpkg.UnescapeString(m[2])
		}
		row := formOf(frag[:strings.Index(frag, `class="addrow"`)])
		id := ""
		for k := range row {
			if strings.HasPrefix(k, "edge.port.") {
				id = strings.TrimPrefix(k, "edge.port.")
			}
		}
		if id == "" || seen[id] {
			t.Fatalf("add %d (%s) issued the row id %q again or none (issued so far: %v)", step, table, id, seen)
		}
		seen[id] = true
		for _, m := range ariaLabel.FindAllStringSubmatch(frag, -1) {
			label := m[2] + m[3]
			labels = append(labels, label)
			if strings.Contains(label, id) {
				t.Errorf("the accessible name %q carries the row id %s", label, id)
			}
		}
		for k, v := range row {
			f[k] = v
		}
		if table == "edge" {
			f.Set("edge.dst."+id, "web")
		} else {
			f.Set("edge.src."+id, "198.51.100."+id)
		}
		f.Set("edge.port."+id, "70"+id)
		f.Set("edge.proto."+id, "TLS")
	}
	for _, want := range []string{"여는 통신 2행, 받는 쪽 노드 ID", "받는 통신 2행, 여는 쪽 (노드 ID 또는 IP)", "받는 통신 3행, 이 노드의 포트", "여는 통신 3행, 프로토콜"} {
		found := false
		for _, l := range labels {
			found = found || l == want
		}
		if !found {
			t.Errorf("no new field is named %q (names: %v)", want, labels)
		}
	}
	if w := postForm(t, s, "/decl/save", withRev(f, s.revFor(ui.ScreenDecl))); w.Code != http.StatusSeeOther {
		t.Fatalf("saving the four new rows at once = %d\n%s", w.Code, w.Body.String())
	}
	got := sidedEdges(t, s)
	for id := range seen {
		if !strings.Contains(got, ">db:70"+id+"@dst") && !strings.Contains(got, "db>web:70"+id+"@src") {
			t.Errorf("the row %s was not saved on the side of its table: %s", id, got)
		}
	}
	if n := strings.Count(got, "@src") + strings.Count(got, "@dst"); n != 4 {
		t.Errorf("%d lines with a side after the save, want the 4 new ones: %s", n, got)
	}
}

// IC-U285 — **설정의 「조직과 파일」에서 조직과 선언 전체를 고치는 화면으로 간다.** 01에는 그 화면으로 가는 단추가 없다(노드
// 하나는 그 노드의 「수정」에서 고친다). 설정의 「선언」 줄이 그 화면의 링크다.
func TestSettingsLinksToTheFullDeclarationEditor(t *testing.T) {
	s := nodeServer(t)
	page := get(t, s, ui.ScreenSettings+"?lang=ko").Body.String()
	i := strings.Index(page, `id="settings-workspace"`)
	if i < 0 {
		t.Fatal("the settings screen has no organization and files group")
	}
	group := page[i : i+strings.Index(page[i:], "</fieldset>")]
	if !strings.Contains(group, `data-setting="decl-edit"`) || !strings.Contains(group, `<a href="/decl?lang=ko" data-setting-link>조직과 선언 전체 편집</a>`) {
		t.Error("the organization and files group does not link to the full declaration editor")
	}
	if w := get(t, s, "/decl?lang=ko"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `name="org"`) {
		t.Errorf("the link does not open the full declaration editor: %d", w.Code)
	}
}
