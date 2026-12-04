// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report_test

import (
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
)

// IC-E3(글 보고서): 스코프 밖 상대는 「off-scope peer」로 적고, 할 일(판정 요청)을 붙이지 않는다.
// 통신 엣지는 판정 큐에 들어가지 않으므로 받아 줄 판정이 없다.
func TestWriteEdges_offScopePeer(t *testing.T) {
	recs := []reconcile.ReconciledEdge{
		{Key: reconcile.EdgeKey{Src: "web", Dst: "203.0.113.5", Port: 443, Proto: "TLS"}, State: reconcile.Undeclared, OffScopeDst: true},
		{Key: reconcile.EdgeKey{Src: "198.51.100.7", Dst: "db", Port: 5432, Proto: "TLS"}, State: reconcile.Undeclared, OffScopeSrc: true},
	}
	var b strings.Builder
	report.WriteEdges(&b, recs, nil)
	out := b.String()
	for _, sub := range []string{"[off-scope peer]", "[off-scope source peer]"} {
		if !strings.Contains(out, sub) {
			t.Errorf("the edge text lacks %q:\n%s", sub, out)
		}
	}
	if strings.Contains(out, "decision") {
		t.Errorf("the edge text asks for a decision no queue takes:\n%s", out)
	}
}
