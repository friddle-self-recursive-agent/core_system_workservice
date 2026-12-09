package workflow

import "testing"

// TestApprovalNeededDedupKeyRoundTrip #400 L3-2：键构造/解析同源契约（5 点私约收敛）。
func TestApprovalNeededDedupKeyRoundTrip(t *testing.T) {
	for _, run := range []int64{1, 42, 99999} {
		k := ApprovalNeededDedupKey(run)
		got, ok := RunOfApprovalNeededDedup(k)
		if !ok || got != run {
			t.Fatalf("round trip run=%d key=%s got=%d ok=%v", run, k, got, ok)
		}
	}
	if _, ok := RunOfApprovalNeededDedup("other:<1>"); ok {
		t.Fatal("非该词形应解析失败")
	}
	if _, ok := RunOfApprovalNeededDedup(ApprovalNeededDedupKey(0)); ok {
		t.Fatal("run=0 应解析失败（无号词形）")
	}
	if got, ok := RunOfApprovalNeededDedup(" approval-needed:7 "); !ok || got != 7 {
		t.Fatalf("宽容空白词形失败: %d %v", got, ok)
	}
}
