// 协议清单派生一致性测试：4 处派生值与 proto 注册表一致，无字面量漂移。
package app

import (
	"strings"
	"testing"

	"aiapigo/internal/proto"
)

func TestProtoListsMatchRegistry(t *testing.T) {
	got := RelayProtocols()
	want := proto.RelayProtocols()
	if len(got) != len(want) {
		t.Fatalf("RelayProtocols 数量不一致：%v vs %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("RelayProtocols[%q]=%v，期望 %v", k, got[k], v)
		}
	}

	acct := proto.RelayAccountProtocols()
	if strings.Join(relayAccountProtocols, ",") != strings.Join(acct, ",") {
		t.Fatalf("relayAccountProtocols=%v，期望 %v", relayAccountProtocols, acct)
	}
	quoted := make([]string, len(acct))
	for i, p := range acct {
		quoted[i] = "'" + p + "'"
	}
	if relayAccountProtocolSQL != strings.Join(quoted, ", ") {
		t.Fatalf("relayAccountProtocolSQL=%q，期望 %q", relayAccountProtocolSQL, strings.Join(quoted, ", "))
	}

	for _, d := range proto.All() {
		if ResponseSideUnsupported(d.Name) != proto.ResponseSideUnsupported(d.Name) {
			t.Fatalf("ResponseSideUnsupported(%q) 与注册表不一致", d.Name)
		}
	}
	if ResponseSideUnsupported("not-a-protocol") || ResponseSideUnsupported("") {
		t.Fatal("未注册协议不应判为响应侧不支持")
	}
}
