// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream

// 원천 결과 식별은 [resultid]에 있다(머지가 이 패키지를 들여오지 않게 하려고 옮겼다). 여기 이름은 그 별칭이다.

import (
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

// SourceHashRule — [resultid.HashRule].
const SourceHashRule = resultid.HashRule

// SourceID — [resultid.ID].
type SourceID = resultid.ID

// SourceOf — [resultid.Of].
func SourceOf(r *discoveryv1.CollectionResult) SourceID { return resultid.Of(r) }
