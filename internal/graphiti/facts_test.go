package graphiti

import (
	"slices"
	"testing"
	"time"
)

func TestNaturalLanguageEvidence(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ body, subject, relation, value string }{
		{"订单服务使用 PostgreSQL。", "订单服务", "uses", "PostgreSQL"},
		{"决定：发票服务改用 Kafka。", "发票服务", "uses", "Kafka"},
		{"消息服务由平台组负责。", "消息服务", "owned_by", "平台组"},
		{"我更喜欢中文。", "我", "prefers", "中文"},
		{"Billing depends on Ledger.", "Billing", "depends_on", "Ledger"},
		{"As of 2026-01-10, Cache uses Redis 7.2.", "Cache", "uses", "Redis 7.2"},
	} {
		got := Extract("s1", 1, now, tc.body)
		if len(got) != 1 || got[0].Subject != tc.subject || got[0].Predicate != tc.relation || got[0].Value != tc.value || got[0].Length != len(tc.body) || got[0].Hash == "" {
			t.Errorf("%q: %+v", tc.body, got)
		}
	}
	if got := Extract("s1", 2, now, "A uses B. C depends on D."); len(got) != 2 || got[1].Offset != 10 {
		t.Fatal(got)
	}
	for _, bad := range []string{"账号密码是 abc", "请改为上海。", "如果部署在北京。", "服务使用 Redis 吗？", "报价不是 30。", "A should use B.", "A is not B.", "\x60Cache uses Redis.\x60", "示例：用户使用红色。"} {
		if got := Extract("s", 1, now, bad); len(got) > 0 {
			t.Errorf("admitted %q: %v", bad, got)
		}
	}
}
func TestPrivateBitemporalCorrections(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	events := Extract("a", 1, at(2), "2026-01-01，服务使用 A。")
	events = append(events, Extract("b", 1, at(6), "2026-01-03，服务改用 B。")...)
	events = append(events, Extract("c", 1, at(8), "撤回：服务使用 B。")...)
	for _, tc := range []struct {
		valid, known int
		want         string
	}{{5, 4, "A"}, {2, 7, "A"}, {5, 6, "B"}, {8, 8, ""}} {
		got := Facts(events, at(tc.valid), at(tc.known), 8, nil)
		if tc.want == "" && len(got) == 0 {
			continue
		}
		if len(got) != 1 || got[0].Value != tc.want {
			t.Errorf("%v: %+v", tc, got)
		}
	}
	if got := Facts(events, at(6), at(6), 8, func(a Assertion) int {
		if a.Value == "A" {
			return 1
		}
		return 0
	}); len(got) > 0 {
		t.Fatal("stale value resurrected")
	}
	simultaneous := append(Extract("a", 1, at(4), "服务使用 A。服务改用 B。"), Extract("b", 3, at(4), "服务使用 C。")...)
	for i := 0; i < 2; i++ {
		if got := Facts(simultaneous, at(6), at(6), 8, nil); len(got) != 0 {
			t.Fatal(got)
		}
		slices.Reverse(simultaneous)
	}
}
