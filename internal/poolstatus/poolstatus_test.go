package poolstatus

import (
	"context"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestDue(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		obs  providerhealth.Observation
		due  bool
	}{
		{"未检查", providerhealth.Observation{Status: "broken", Reason: "unchecked"}, true},
		{"手动标记的异常保持", providerhealth.Observation{Status: "broken", Reason: "manual-broken", CheckedAt: now.Add(-48 * time.Hour)}, false},
		{"健康且新鲜", providerhealth.Observation{Status: "ok", Reason: "call-succeeded", CheckedAt: now.Add(-time.Hour)}, false},
		{"健康但陈旧", providerhealth.Observation{Status: "ok", Reason: "call-succeeded", CheckedAt: now.Add(-providerhealth.TTL/2 - time.Minute)}, true},
		{"异常未到冷却", providerhealth.Observation{Status: "broken", Reason: "rate-limited", CheckedAt: now.Add(-29 * time.Minute)}, false},
		{"异常已到冷却", providerhealth.Observation{Status: "broken", Reason: "quota-exhausted", CheckedAt: now.Add(-30 * time.Minute)}, true},
		{"观察已过期", providerhealth.Observation{Status: "broken", Reason: "expired", CheckedAt: now.Add(-25 * time.Hour)}, true},
	} {
		if got := Due(tc.obs, now, 30*time.Minute); got != tc.due {
			t.Errorf("%s: due=%v", tc.name, got)
		}
	}
}

func TestUnhealthyAfter(t *testing.T) {
	for _, tc := range []struct {
		raw  any
		want time.Duration
	}{
		{nil, DefaultUnhealthyAfter},
		{"30m", 30 * time.Minute},
		{int(90), 90 * time.Second},
		{"bad", DefaultUnhealthyAfter},
		{"-5m", DefaultUnhealthyAfter},
	} {
		var policy *schemelib.PoolSpecHealthPolicy
		if tc.raw != nil {
			policy = &schemelib.PoolSpecHealthPolicy{UnhealthyAfter: tc.raw}
		}
		if got := UnhealthyAfter(policy); got != tc.want {
			t.Errorf("unhealthyAfter=%#v: %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestParseMember(t *testing.T) {
	for _, tc := range []struct {
		ref, poolType string
		ok            bool
		name          string
	}{
		{"Provider/global/one", "provider", true, "one"},
		{"provider/global/one", "Provider", true, "one"}, // 一池一类型按大小写不敏感核对
		{"Agent/global/one", "provider", false, ""},
		{"Agent/global/one", "agent", true, "one"},
		{"Provider/systems/short-drama/one", "provider", false, ""},
		{"Provider/global/a/b", "provider", false, ""},
		{"Provider/global/", "provider", false, ""},
		{"/global/one", "provider", false, ""},
		{"Provider/global/../escape", "provider", false, ""},
		{"Provider/global/a\\b", "provider", false, ""},
		{"just-a-name", "provider", false, ""},
	} {
		kind, scope, name, ok := ParseMember(tc.ref, tc.poolType)
		if ok != tc.ok || (ok && (kind == "" || scope != "global" || name != tc.name)) {
			t.Errorf("%q (%s): ok=%v kind=%q scope=%q name=%q", tc.ref, tc.poolType, ok, kind, scope, name)
		}
	}
}

type countingProbe struct {
	calls int
}

func (p *countingProbe) CheckStatus(_ context.Context, _ Member) (string, bool) {
	p.calls++
	return "model-confirmed", true
}

type decliningProbe struct{}

func (decliningProbe) CheckStatus(context.Context, Member) (string, bool) { return "", false }

func TestRegistry(t *testing.T) {
	var reg Registry
	if len(reg.For(schemelib.KindProvider)) != 0 {
		t.Fatal("未注册的 kind 应无实现")
	}
	var first, second countingProbe
	decliner := decliningProbe{}
	reg.Register(schemelib.KindProvider, &first, decliner)
	reg.Register(schemelib.KindProvider, &second)
	got := reg.For(schemelib.KindProvider)
	if len(got) != 3 {
		t.Fatalf("登记数=%d，期望 3", len(got))
	}
	if got[0] != Probe(&first) || got[2] != Probe(&second) {
		t.Fatalf("登记顺序被打乱: %v", got)
	}
}
