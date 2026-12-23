// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// WriteExclusion — 유효한 반영 제외 하나를 사람이 읽게 적는다. 보고서와 명령이 같은 것을 쓴다. 판단은 지금의 것이고, 기록할 때와
// 다르면 그때의 것도 적는다.
func WriteExclusion(w io.Writer, indent string, x merge.ExclusionStatus, note string) {
	fmt.Fprintf(w, "%sexclusion %d · node %s · observation %d%s: %s - %q by %s at %s\n", indent, x.Seq, x.NodeID, x.ObservationSeq, note,
		x.NotReproduced, x.Reason, x.Operator, x.At.UTC().Format(time.RFC3339))
	if x.Absorbable {
		fmt.Fprintf(w, "%s  this observation can be absorbed now: absorbing no longer needs the policy it was loaded under. "+
			"The exclusion still applies until it is cancelled (pqcaton-decide cancel-exclusion %d)\n", indent, x.Seq)
	}
	for i, t := range x.Targets {
		now := t.Judgment
		if i < len(x.Now) {
			now = x.Now[i]
		}
		line := StandInText(t, now)
		if now.State != t.Judgment.State || now.Why != t.Judgment.Why {
			line += fmt.Sprintf(" [when excluded: %s]", standInShort(t.Judgment))
		}
		fmt.Fprintf(w, "%s  %s\n", indent, line)
	}
}

// StandInText — 원천 결과 하나의 판단을 한 줄로.
func StandInText(t merge.ExclusionTarget, j merge.StandInJudgment) string {
	h := t.Source.Hash
	if len(h) > 12 {
		h = h[:12]
	}
	var found []string
	if t.Assets > 0 {
		found = append(found, fmt.Sprintf("%d asset(s)", t.Assets))
	}
	if t.Edges > 0 {
		found = append(found, fmt.Sprintf("%d edge(s)", t.Edges))
	}
	if len(found) == 0 && t.RawCapture {
		found = append(found, "raw capture only")
	}
	if len(found) == 0 {
		found = append(found, "no evidence")
	}
	s := fmt.Sprintf("%s · result %s · collected %s · %s: ", strings.ReplaceAll(t.UnitKey, "\x1f", "/"), h, timeText(t.CollectedAtNs), strings.Join(found, ", "))
	switch j.State {
	case merge.StandInSame:
		return s + "nothing is lost; the same result was absorbed through another observation"
	case merge.StandInLimited:
		return s + "a later result was absorbed (collected " + timeText(byTime(j)) + "), but whether it could access everything is not on record (" + j.Why + ")"
	case merge.StandInNotNeeded:
		return s + "a failed collection; nothing is lost"
	}
	return s + "nothing stands in for it (" + j.Why + "); its items are not confirmed"
}

func standInShort(j merge.StandInJudgment) string {
	if j.Why == "" {
		return string(j.State)
	}
	return string(j.State) + ", " + j.Why
}

func byTime(j merge.StandInJudgment) int64 {
	if j.By == nil {
		return 0
	}
	return j.By.CollectedAtNs
}

func timeText(ns int64) string {
	if ns == 0 {
		return "at an unrecorded time"
	}
	return time.Unix(0, ns).UTC().Format(time.RFC3339)
}
