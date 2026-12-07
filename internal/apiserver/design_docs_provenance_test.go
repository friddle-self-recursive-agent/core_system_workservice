package apiserver

import (
	"net/http"
	"testing"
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
