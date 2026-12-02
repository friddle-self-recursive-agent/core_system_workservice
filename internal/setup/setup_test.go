package setup

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// BuildSteps 三拍形状：每组件 pull/up/health，相位词取 default-task 词汇（Executing/Verifying）。
func TestBuildStepsPhases(t *testing.T) {
	steps := BuildSteps([]Component{{Name: "cored", Image: "img:1", Ports: []int{36711}}})
	if len(steps) != 3 {
		t.Fatalf("每组件三拍，实得 %d", len(steps))
	}
	if steps[0].ID != "cored/pull" || steps[1].ID != "cored/up" || steps[2].ID != "cored/health" {
		t.Fatalf("步骤 id 形状不符：%v %v %v", steps[0].ID, steps[1].ID, steps[2].ID)
	}
	if steps[0].Phase != "Executing" || steps[2].Phase != "Verifying" {
		t.Fatalf("相位词应取 default-task 词汇：%q %q", steps[0].Phase, steps[2].Phase)
	}
	for _, s := range steps {
		if s.MCP == nil || !s.MCP.Mock {
			t.Fatalf("步骤必须带 MCP 模拟调用记录（mock=true 诚实标注）：%+v", s)
		}
		if s.Status != "pending" {
			t.Fatalf("初始状态应为 pending：%q", s.Status)
		}
	}
}

// 首启状态：零值 State 必须报 needsSetup（页面据此自动落向导）。
func TestStateNeedsSetupWhenEmpty(t *testing.T) {
	s := New("", "", nil, nil)
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/setup/state", nil))
	var out struct {
		NeedsSetup bool `json:"needsSetup"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("回包不是 JSON：%v（%s）", err, rec.Body.String())
	}
	if !out.NeedsSetup {
		t.Fatalf("未初始化时必须 needsSetup=true：%s", rec.Body.String())
	}
}

// 秘密回显红线：即便 State 里存过 key，Snapshot 也必须清空。
func TestSnapshotNeverEchoesKey(t *testing.T) {
	s := New("", "", nil, nil)
	s.State.Initialized = true
	s.State.Provider = ProviderCfg{BaseURL: "https://x/v1", APIKey: "sk-secret-value", Model: "m"}
	st := s.Snapshot()
	if st.Provider.APIKey != "" {
		t.Fatalf("Snapshot 回显了 key：%q", st.Provider.APIKey)
	}
}

// parseJSONBlock 容忍代码围栏与前缀解释文字（模型常见回文形状）。
func TestParseJSONBlockTolerant(t *testing.T) {
	var out struct {
		Components []Component `json:"components"`
	}
	raw := "好的，结果如下：\n```json\n{\"components\":[{\"name\":\"cored\",\"why\":\"核心\"}]}\n```\n以上。"
	if err := parseJSONBlock(raw, &out); err != nil {
		t.Fatalf("应能抠出 JSON：%v", err)
	}
	if len(out.Components) != 1 || out.Components[0].Name != "cored" {
		t.Fatalf("解析结果不符：%+v", out.Components)
	}
}

// stripTags 把 Bing 结果块压成一行人话（标题/摘要提取用的基础件）。
func TestStripTags(t *testing.T) {
	got := stripTags("<li class=\"b_algo\"><h2><a href=\"#\">标题</a></h2>  摘要 文本 </li>")
	if strings.Contains(got, "<") || strings.Contains(got, "  ") {
		t.Fatalf("压平结果不符：%q", got)
	}
	if !strings.Contains(got, "标题") || !strings.Contains(got, "摘要") {
		t.Fatalf("丢了正文：%q", got)
	}
}
