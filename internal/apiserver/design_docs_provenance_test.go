package apiserver

import (
	"context"
	"net/http"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lessongap"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestDesignDocsApplyProvenance(t *testing.T) {
	ts, _, _ := designDocsServer(t)
	code, body := postDesignDoc(t, ts, "/v1/design-docs/apply", map[string]any{
		"repo": "core_design", "path": "concepts/prov.md", "baseSha": "",
		"content": "# provenance 探针\n", "fieldManager": "console:editor",
		"triggerRun": "28477", "triggerEvent": "evt-28477",
		"triggerIssue": "Repository/global/core_system_workservice#335",
	})
	if code != http.StatusOK || body["action"] != "create" {
		t.Fatalf("apply: %d %v", code, body)
	}
	// 侧车 metadata.labels 反查
	code, body = get(t, ts, "/v1/design-docs/core_design/concepts/prov.md")
	if code != http.StatusOK {
		t.Fatalf("read: %d %v", code, body)
	}
	prov, ok := body["provenance"].(map[string]any)
	if !ok || prov["core/trigger-run"] != "28477" ||
		prov["core/trigger-event"] != "evt-28477" ||
		prov["core/trigger-issue"] != "Repository/global/core_system_workservice#335" {
		t.Fatalf("侧车 provenance 投影: %v", body["provenance"])
	}
	// apply_log 留痕行反查
	code, body = get(t, ts, "/v1/design-docs/history/core_design/concepts/prov.md")
	if code != http.StatusOK {
		t.Fatalf("history: %d %v", code, body)
	}
	row := body["entries"].([]any)[0].(map[string]any)
	histProv, ok := row["provenance"].(map[string]any)
	if !ok || histProv["core/trigger-run"] != "28477" || histProv["core/trigger-issue"] == "" {
		t.Fatalf("apply_log provenance 投影: %v", row)
	}
	// 越词 apply 400 拒（词形校验不静默归一）
	code, body = postDesignDoc(t, ts, "/v1/design-docs/apply", map[string]any{
		"repo": "core_design", "path": "concepts/bad.md", "baseSha": "",
		"content": "# bad\n", "fieldManager": "console:editor", "triggerRun": "run-abc",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("越词 provenance 应 400（实得 %d）: %v", code, body)
	}
}

// #335 缺口 1 + 缺口 2 #3 端到端闭环：rule-gap 提案落草稿 → fromDraft=true apply（不手工重复
// 填 trigger*）→ 侧车 metadata.labels + apply_log 均自动落触发源三元组，且侧车 metadatainfo
// 原有 tags/importance 词形不回归。
func TestLessonGapDraftApplyAutoProvenance(t *testing.T) {
	ts, docs, drafts := designDocsServer(t)
	sink := &lessongap.DraftProposalSink{Repo: "core_design", Docs: docs, Drafts: drafts}
	prov := docrepo.Provenance{
		TriggerRun:   "28477",
		TriggerEvent: "evt-gap-28477",
		TriggerIssue: "Repository/global/core_system_workservice#335",
	}
	sup := lessongap.ProposalFor("rule-gap: 装配注入必须满足锚实体非空", prov)
	applied, err := sink.Propose(context.Background(), sup)
	if err != nil || applied {
		t.Fatalf("propose: applied=%v err=%v", applied, err)
	}
	code, body := postDesignDoc(t, ts, "/v1/design-docs/apply", map[string]any{
		"repo": "core_design", "path": lessongap.DefaultTargetDoc, "baseSha": "",
		"fromDraft": true, "fieldManager": "designAck:auto",
	})
	if code != http.StatusOK || body["action"] != "create" {
		t.Fatalf("apply fromDraft: %d %v", code, body)
	}
	// 1. 读面反查侧车 provenance + 原有 metadatainfo tags/importance 不回归
	code, body = get(t, ts, "/v1/design-docs/core_design/"+lessongap.DefaultTargetDoc)
	if code != http.StatusOK {
		t.Fatalf("read: %d %v", code, body)
	}
	gotProv, ok := body["provenance"].(map[string]any)
	if !ok || gotProv["core/trigger-run"] != "28477" ||
		gotProv["core/trigger-event"] != "evt-gap-28477" ||
		gotProv["core/trigger-issue"] != "Repository/global/core_system_workservice#335" {
		t.Fatalf("fromDraft 侧车 provenance 未自动携带: %v", body["provenance"])
	}
	side, err := docs.ReadSidecar("core_design", lessongap.DefaultTargetDoc+".metadatainfo")
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}
	tags, imp, metaOK := repository.ParseSidecarMeta(side.ContentStr)
	if !metaOK || len(tags) == 0 || imp <= 0 || imp > 100 {
		t.Fatalf("侧车 R-CTX metadatainfo 词形回归: ok=%v tags=%v imp=%d\n%s", metaOK, tags, imp, side.ContentStr)
	}
	// 2. apply_log 留痕反查触发源三元组
	code, body = get(t, ts, "/v1/design-docs/history/core_design/"+lessongap.DefaultTargetDoc)
	if code != http.StatusOK {
		t.Fatalf("history: %d %v", code, body)
	}
	row := body["entries"].([]any)[0].(map[string]any)
	histProv, ok := row["provenance"].(map[string]any)
	if !ok || histProv["core/trigger-run"] != "28477" || histProv["core/trigger-event"] != "evt-gap-28477" {
		t.Fatalf("fromDraft apply_log provenance 未自动携带: %v", row)
	}
	// 3. 合入后同 lesson 再次提案应返回 applied=true（触发记忆降权，零重复产稿）
	applied2, err2 := sink.Propose(context.Background(), sup)
	if err2 != nil || !applied2 {
		t.Fatalf("合入后同 lesson 应降权: applied=%v err=%v", applied2, err2)
	}
}
