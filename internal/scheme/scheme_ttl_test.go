// scheme_ttl_test.go —— #457 grantTtl 三态解析与 scheme 缺省优先级机读锚。
package scheme

import "testing"

func TestParseGrantTtl(t *testing.T) {
	cases := []struct {
		in     any
		want   int64
		wantOk bool
	}{
		{"0", 0, true},
		{0, 0, true},
		{"always", 0, true},
		{"-1", -1, true},
		{"permanent", -1, true},
		{"forever", -1, true},
		{"24h", 86400, true},
		{"30m", 1800, true},
		{"90s", 90, true},
		{int64(7200), 7200, true},
		{float64(3600), 3600, true},
		{"", 0, false},
		{nil, 0, false},
		{"garbage", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseGrantTtl(c.in)
		if got != c.want || ok != c.wantOk {
			t.Errorf("ParseGrantTtl(%#v) = (%d,%v), want (%d,%v)", c.in, got, ok, c.want, c.wantOk)
		}
	}
}

func TestGrantTtlDefaultPrecedence(t *testing.T) {
	mk := func(runtime map[string]any) *Scheme {
		return &Scheme{Spec: SpecBody{Runtime: runtime}}
	}
	// 全缺席=0（一批一效缺省，fail-closed）。
	if got := mk(nil).GrantTtlDefault(); got != 0 {
		t.Fatalf("缺席应 0，得 %d", got)
	}
	// dshAgent.approval.grantTtl 缺省位。
	got := mk(map[string]any{
		"dshAgent": map[string]any{"approval": map[string]any{"grantTtl": "24h"}},
	}).GrantTtlDefault()
	if got != 86400 {
		t.Fatalf("dshAgent 缺省位应 86400，得 %d", got)
	}
	// permission.approval.grantTtl 覆写位优先。
	got = mk(map[string]any{
		"dshAgent":   map[string]any{"approval": map[string]any{"grantTtl": "24h"}},
		"permission": map[string]any{"approval": map[string]any{"grantTtl": -1}},
	}).GrantTtlDefault()
	if got != -1 {
		t.Fatalf("permission 覆写位应优先（-1），得 %d", got)
	}
	// 覆写位非法=回落 dshAgent 缺省位。
	got = mk(map[string]any{
		"dshAgent":   map[string]any{"approval": map[string]any{"grantTtl": "30m"}},
		"permission": map[string]any{"approval": map[string]any{"grantTtl": "garbage"}},
	}).GrantTtlDefault()
	if got != 1800 {
		t.Fatalf("非法覆写应回落 dshAgent 缺省位 1800，得 %d", got)
	}
}
