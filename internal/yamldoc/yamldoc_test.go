package yamldoc

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// 正文里的非 YAML 行不得污染首个文档（同日两次事故的回归锚）。
func TestFirstDocumentIgnoresMarkdownBody(t *testing.T) {
	content := []byte("---\nspec:\n  status: approved\n---\n# 证据\n```\ncored: a: b\n```\n")
	doc := FirstDocument(content)
	var out struct {
		Spec struct {
			Status string `yaml:"status"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(doc, &out); err != nil {
		t.Fatalf("首文档应可解析: %v", err)
	}
	if out.Spec.Status != "approved" {
		t.Fatalf("status=%q", out.Spec.Status)
	}
	if strings.Contains(string(doc), "cored:") {
		t.Fatal("正文不该进首文档")
	}
}

func TestFirstDocumentKeepsLegacyShapes(t *testing.T) {
	plain := []byte("apiVersion: core/v1\nkind: X\n")
	if got := FirstDocument(plain); string(got) != string(plain) {
		t.Fatalf("无围栏=原文: %q", got)
	}
	unclosed := []byte("---\nspec: {}\n正文\n")
	if got := FirstDocument(unclosed); string(got) != string(unclosed) {
		t.Fatalf("未闭合=原文: %q", got)
	}
	leadComment := []byte("# 注释\n---\nspec: {a: 1}\n---\n正文\n")
	if got := FirstDocument(leadComment); !strings.Contains(string(got), "spec: {a: 1}") ||
		strings.Contains(string(got), "正文") {
		t.Fatalf("前导注释应跳过: %q", got)
	}
}
