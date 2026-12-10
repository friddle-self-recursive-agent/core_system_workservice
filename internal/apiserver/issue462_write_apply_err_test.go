// issue462_write_apply_err_test.go —— #462：docrepo 路径白名单拒绝对外必须是可诊断的 403，
// 不落 default 500 被脱敏成裸 {"error":"docrepo"}（审批中心只见无名失败）。
package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

func TestWriteApplyErrDocrepoForbidden462(t *testing.T) {
	w := httptest.NewRecorder()
	writeApplyErr(w, fmt.Errorf("%w: 只收 .md 设计文档（实得 %q）", docrepo.ErrForbidden, "全新 shell go 不在 PATH"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("路径白名单拒绝应 403，实得 %d body=%s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body 非 JSON: %v", err)
	}
	if body["reason"] != "path-not-whitelisted" {
		t.Fatalf("缺 reason=path-not-whitelisted: %v", body)
	}
	if msg := fmt.Sprint(body["error"]); !strings.Contains(msg, "只收 .md") || msg == "docrepo" {
		t.Fatalf("错误文案应保留可诊断原因（非裸 docrepo）: %q", msg)
	}
}

func TestWriteApplyErrUnknownStill500(t *testing.T) {
	w := httptest.NewRecorder()
	writeApplyErr(w, fmt.Errorf("unexpected boom"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("未知错误仍应 500，实得 %d", w.Code)
	}
}
