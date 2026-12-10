// authorization_grant_ttl_test.go —— #457 审批有效期三态机读锚（permission.md 规则 6/7）：
// 0=一批一效（不落记忆行）/ -1=永久（仅 revoke、rv 失效）/ >0=时长窗（ExpiresAt 判定）；
// 过期=Check 未命中但回显行供展示；#293 连败与 rv 失效对三态同样生效；过期行惰性清理。
package apiserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGrantTtlThreeStates(t *testing.T) {
	// 一批一效（ttl=0）：不落记忆行，Check 立即未命中。
	s0 := NewGrantStoreWithTtl("", GrantTtlAlways)
	rec0 := s0.Grant("wf", "workflow.trigger:devplan", 7, "human")
	if rec0.GrantTtl != 0 || !rec0.ExpiresAt.IsZero() {
		t.Fatalf("一批一效回执行应 grantTtl=0/expiresAt 零值，得 %+v", rec0)
	}
	if ok, hit := s0.Check("wf", "workflow.trigger:devplan", 7); ok || hit != nil {
		t.Fatal("一批一效不应落记忆行（Check 未命中且无回显行）")
	}

	// 永久（ttl=-1）：ExpiresAt 零值，Check 命中。
	s1 := NewGrantStoreWithTtl("", GrantTtlPermanent)
	rec1 := s1.Grant("wf", "workflow.trigger:devplan", 7, "human")
	if rec1.GrantTtl != -1 || !rec1.ExpiresAt.IsZero() {
		t.Fatalf("永久行应 grantTtl=-1/expiresAt 零值，得 %+v", rec1)
	}
	if ok, _ := s1.Check("wf", "workflow.trigger:devplan", 7); !ok {
		t.Fatal("永久行应命中")
	}
	// rv 失效对永久行同样生效。
	if ok, hit := s1.Check("wf", "workflow.trigger:devplan", 8); ok || hit == nil {
		t.Fatal("rv 漂移应 stale（未命中但回显行）")
	}

	// 时长窗（ttl=3600）：ExpiresAt=now+3600s，Check 命中。
	s2 := NewGrantStoreWithTtl("", 3600)
	rec2 := s2.Grant("wf", "workflow.trigger:devplan", 7, "human")
	if rec2.GrantTtl != 3600 || rec2.ExpiresAt.IsZero() {
		t.Fatalf("时长窗行应带 expiresAt，得 %+v", rec2)
	}
	if ok, _ := s2.Check("wf", "workflow.trigger:devplan", 7); !ok {
		t.Fatal("窗口内应命中")
	}

	// 一批一效覆写：清掉既有记忆行（避免旧永久行继续免审）。
	s2.GrantWithTtl("wf", "workflow.trigger:devplan", 7, GrantTtlAlways, "human")
	if ok, _ := s2.Check("wf", "workflow.trigger:devplan", 7); ok {
		t.Fatal("一批一效覆写应清除旧记忆行")
	}
}

func TestGrantExpiryCheckAndDisplay(t *testing.T) {
	s := NewGrantStoreWithTtl("", 3600)
	s.Grant("wf", "a", 7, "human")
	// 把行改成已过期（同包直改，避免 sleep）。
	k := grantKey{"wf", "a"}
	r := s.grants[k]
	r.ExpiresAt = time.Now().UTC().Add(-time.Second)
	s.grants[k] = r

	remembered, hit := s.Check("wf", "a", 7)
	if remembered {
		t.Fatal("过期行 Check 应未命中")
	}
	if hit == nil {
		t.Fatal("过期行应回显（供前端展示还剩多久/已过期）")
	}
	if !hit.Expired() {
		t.Fatal("过期行 Expired()=true")
	}
	// rv 一致但过期，stale 口径仍由 hit != nil 表达（与 routes 层 !remembered 同款）。
	if hit.WorkflowRv != 7 {
		t.Fatalf("回显行 rv 应保持授予时值，得 %d", hit.WorkflowRv)
	}
}

func TestGrantTtlPersistLazyCleanup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "grants.json")
	s := NewGrantStoreWithTtl(file, GrantTtlPermanent)
	s.Grant("wf", "permanent", 7, "human")
	s.GrantWithTtl("wf", "window", 7, 3600, "human")
	// 把 window 行改成过期后触发一次 save（惰性清理随整表重写删除）。
	k := grantKey{"wf", "window"}
	r := s.grants[k]
	r.ExpiresAt = time.Now().UTC().Add(-time.Second)
	s.grants[k] = r
	s.Grant("wf", "another", 7, "human") // 触发 save

	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("读持久化文件失败: %v", err)
	}
	var rows []GrantRecord
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatalf("解析持久化文件失败: %v", err)
	}
	for _, row := range rows {
		if row.Action == "window" {
			t.Fatal("过期行应随整表重写惰性清理")
		}
	}
	if len(rows) != 2 {
		t.Fatalf("永久行+新行应保留，得 %d 行: %+v", len(rows), rows)
	}
	// load 也不装入过期行。
	b, _ = json.Marshal([]GrantRecord{{
		Workflow: "wf", Action: "expired", GrantedAt: time.Now(), GrantedBy: "human",
		WorkflowRv: 7, GrantTtl: 60, ExpiresAt: time.Now().UTC().Add(-time.Hour),
	}})
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := NewGrantStoreWithTtl(file, GrantTtlPermanent)
	if ok, hit := s2.Check("wf", "expired", 7); ok || hit != nil {
		t.Fatal("load 不应装入过期行")
	}
}

func TestGrantTtlWithOutcomeAndRevoke(t *testing.T) {
	// #293 连败失效对时长窗行同样生效。
	s := NewGrantStoreWithTtl("", 3600)
	s.Grant("wf", "a", 7, "human")
	s.RecordOutcome("wf", "a", 101, false)
	if ok, _ := s.Check("wf", "a", 7); !ok {
		t.Fatal("1 败不应失效")
	}
	if inv := s.RecordOutcome("wf", "a", 102, false); !inv {
		t.Fatal("连败 2 应回执 invalidated")
	}
	if ok, _ := s.Check("wf", "a", 7); ok {
		t.Fatal("连败达阈值应失效时长窗行")
	}
	// 人工吊销对永久行生效。
	s.GrantWithTtl("wf", "b", 7, GrantTtlPermanent, "human")
	if n := s.Revoke("wf", "b"); n != 1 {
		t.Fatalf("吊销应返回 1 行，得 %d", n)
	}
	if ok, _ := s.Check("wf", "b", 7); ok {
		t.Fatal("吊销后应未命中")
	}
}
