// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// RUN-30 — **받아들였고 아직 적재하지 않은 수(`pending`)가 두 로그에 나온다.**
//
// 확인을 거쳐 나중에 적재하는 서버는 정상으로 받고도 `accepted`를 0으로 준다. `pending`이
// 없으면 결과가 사라진 것과 구분되지 않는다. 주지 않는 서버에서는 0이고, 어느 쪽이든
// 200을 받았으면 파일을 옮기고 다시 보내지 않는다.
func TestPendingIsLoggedAndTheFileIsNotResent(t *testing.T) {
	for _, c := range []struct {
		name, reply       string
		accepted, pending float64
	}{
		{"pending만 있음", `{"accepted":0,"duplicate":0,"rejected":0,"off_scope":0,"pending":2}`, 0, 2},
		{"pending이 없음", `{"accepted":2}`, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			posts := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				posts++
				_, _ = io.WriteString(w, c.reply)
			}))
			defer srv.Close()

			dir := t.TempDir()
			results := filepath.Join(dir, "results")
			if err := os.Mkdir(results, 0o755); err != nil {
				t.Fatal(err)
			}
			conf := filepath.Join(dir, "runner.conf")
			for path, body := range map[string]string{
				conf:                                  "PQCATON_API=" + srv.URL + "\nPQCATON_TOKEN=test\nPQCATON_RESULTS_DIR=" + results + "\n",
				filepath.Join(results, "a-jca.jsonl"): "{\"jvm\":1}\n{\"jvm\":2}\n",
			} {
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			var buf bytes.Buffer
			if code := run(conf, &buf); code != 0 {
				t.Fatalf("종료 코드 %d: %s", code, buf.String())
			}
			seen := 0
			for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
				var m map[string]any
				if err := json.Unmarshal([]byte(l), &m); err != nil {
					t.Fatal(err)
				}
				if m["msg"] != "results sent" && m["msg"] != "done" {
					continue
				}
				seen++
				if m["files"] != 1.0 || m["results"] != 2.0 || m["accepted"] != c.accepted || m["pending"] != c.pending {
					t.Fatalf("집계가 로그에 그대로 나오지 않았다: %s", l)
				}
			}
			if seen != 2 {
				t.Fatalf("「results sent」와 「done」이 한 번씩 나오지 않았다: %s", buf.String())
			}
			if _, err := os.Stat(filepath.Join(results, "sent", "a-jca.jsonl")); err != nil {
				t.Fatalf("받아들인 파일을 옮기지 않았다: %v", err)
			}
			if code := run(conf, io.Discard); code != 0 || posts != 1 {
				t.Fatalf("받아들인 결과를 다시 보냈다: 종료 코드 %d, 요청 %d번", code, posts)
			}
		})
	}
}
