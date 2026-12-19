// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package scope_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

func onNode(r kscope.AssetRule, node string) kscope.AssetRule { r.Node = node; return r }

// IC-S32 — **정책의 node 칸을 지우지 않는다(pqcota v0.27.0).** node 규칙이 있으면 여섯 칸 머리글로 쓰고, 상류 파서로 다시 읽으면
// 규칙이 그대로다(빈 node · 실제 노드 ID `*` · 쉼표가 든 note까지). node 규칙이 없으면 그 전처럼 다섯 칸이다. 규칙 동일성(RuleID)은
// node가 없으면 그 전과 같고, node 규칙은 옛 형식과 겹치지 않는 별도 형식이다(옛 규칙의 앱 키에 node 표기가 들어 있어도 같지
// 않다). node가 다르면 다른 규칙이며, 빈 node와 `*`는 다르다. 변경 리뷰도 둘을 다른 규칙으로 본다. 세션을 거쳐도 node가 남는다.
func TestNodeColumnIsKept(t *testing.T) {
	p := &kscope.AssetPolicy{Rules: []kscope.AssetRule{
		ex("openssl", "libcrypto.so.*", "*", "every node"),
		onNode(inc("openssl", "libcrypto.so.*", "*", "db, kept"), "db-01"),
		onNode(ex("openssl", "*", "*", ""), "*"),
	}}
	var b bytes.Buffer
	if err := scope.WriteCSV(&b, p); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "action,runtime,lib,app_key,note,node\n") {
		t.Fatalf("a policy with node rules was written without the node column:\n%s", b.String())
	}
	back, err := kscope.LoadAssetPolicy(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Rules, p.Rules) {
		t.Fatalf("read back %+v, want %+v", back.Rules, p.Rules)
	}

	b.Reset()
	if err := scope.WriteCSV(&b, &kscope.AssetPolicy{Rules: p.Rules[:1]}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "action,runtime,lib,app_key,note\n") {
		t.Errorf("a policy without node rules changed its header:\n%s", b.String())
	}

	plain := ex("openssl", "libcrypto.so.*", "", "")
	if got := scope.RuleID(plain); got != "exclude:openssl/libcrypto.so.*/*" {
		t.Errorf("RuleID without a node changed: %q", got)
	}
	ids := map[string]bool{}
	for _, n := range []string{"", "*", "db-01", "db-02"} {
		ids[scope.RuleID(onNode(plain, n))] = true
	}
	if len(ids) != 4 {
		t.Errorf("rules differing only in node share an identity: %v", ids)
	}
	// 옛 규칙의 칸에 node 규칙의 표기가 들어 있어도 node 규칙과 같은 동일성이 되지 않는다. node 규칙끼리도 칸 경계가 섞이지 않는다.
	nodeRule := onNode(ex("openssl", "libcrypto.so.*", "*", ""), "db-01")
	for _, old := range []kscope.AssetRule{
		ex("openssl", "libcrypto.so.*", `*@node="db-01"`, ""),
		ex("openssl", "libcrypto.so.*", "*"+strings.TrimPrefix(scope.RuleID(nodeRule), "exclude:openssl/libcrypto.so.*/*"), ""),
		ex("openssl", "libcrypto.so.*", scope.RuleID(nodeRule), ""),
		ex(scope.RuleID(nodeRule), "", "", ""),
	} {
		if scope.RuleID(old) == scope.RuleID(nodeRule) {
			t.Errorf("a rule without a node %+v shares the identity %q of a node rule", old, scope.RuleID(nodeRule))
		}
	}
	if !strings.HasPrefix(scope.RuleID(nodeRule), scope.NodeRuleIDPrefix) {
		t.Errorf("node rule identity %q, want the prefix %q", scope.RuleID(nodeRule), scope.NodeRuleIDPrefix)
	}
	if a, b := scope.RuleID(onNode(ex("openssl", "a,b", "c", ""), "d")), scope.RuleID(onNode(ex("openssl", "a", "b,c", ""), "d")); a == b {
		t.Errorf("node rules with different fields share an identity: %q", a)
	}
	// Diff는 옛 규칙을 지우고 같은 자리에 node 규칙을 둔 변경을 두 건(사라짐 · 생김)으로 낸다.
	oldRule := ex("openssl", "libcrypto.so.*", `*@node="db-01"`, "")
	ch := scope.Diff(&kscope.AssetPolicy{Rules: []kscope.AssetRule{oldRule}}, []scope.Layer{{Name: "org", Rules: []kscope.AssetRule{nodeRule}}})
	if len(ch) != 2 || !ch[0].Added || ch[1].Added {
		t.Errorf("replacing an old rule by a node rule: %+v, want one added and one removed", ch)
	}

	sf := scope.NewSession([]scope.Layer{{Name: "org", Rules: p.Rules}}, nil, "default")
	if got := sf.Policy().Rules; !reflect.DeepEqual(got, p.Rules) {
		t.Errorf("through a session the rules became %+v, want %+v", got, p.Rules)
	}
}

// IC-S33 — **node 규칙이 있는 정책의 지문은 새 판이고, 없으면 그 전 값 그대로다.** node 규칙이 없으면 `scope-policy-v1:`(이미 적힌
// 영수증 · 세션의 지문이 맞는다). 있으면 `scope-policy-v2:`이고, node만 다른 두 정책 · 빈 node와 `*`의 두 정책은 지문이 다르다.
func TestPolicyDigestWithNodeRules(t *testing.T) {
	plain := &kscope.AssetPolicy{Rules: []kscope.AssetRule{ex("openssl", "*", "/usr/bin/pay*", "")}}
	if d := scope.PolicyDigest(plain); !strings.HasPrefix(d, scope.PolicyDigestPrefix) {
		t.Errorf("a policy without node rules: %q, want %q", d, scope.PolicyDigestPrefix)
	}
	digest := func(node string) string {
		return scope.PolicyDigest(&kscope.AssetPolicy{Rules: []kscope.AssetRule{onNode(plain.Rules[0], node)}})
	}
	db1, db2, star := digest("db-01"), digest("db-02"), digest("*")
	for _, d := range []string{db1, db2, star} {
		if !strings.HasPrefix(d, scope.PolicyDigestPrefixV2) {
			t.Errorf("a policy with a node rule: %q, want %q", d, scope.PolicyDigestPrefixV2)
		}
	}
	if db1 == db2 || db1 == star || star == scope.PolicyDigest(plain) {
		t.Errorf("node rules did not change the digest: %s %s %s", db1, db2, star)
	}
	if d := fileDigest(t, "action,runtime,lib,app_key,note,node\nexclude,openssl,*,/usr/bin/pay*,,db-01\n"); d != db1 {
		t.Errorf("the file digest %q differs from the policy digest %q", d, db1)
	}
}
