// publish_test.go —— T-PUB-02 发布面加固验收：scheme.yaml 默认排除 + scheme-template 放行 +
// deploy/ 排除 + 内容脱敏闸 + runtimeDocTypes 正规 YAML 解析 + owner 无硬编码默认。
package main

import (
	"os"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func TestPublishDocPathSchemeExclusion(t *testing.T) {
	cases := []struct {
		rel  string
		want bool
	}{
		{"core/scheme.yaml", false},                            // 运行态实例配置——默认排除
		{"core/scheme-template.yaml", true},                    // 脱敏模板放行
		{"core/scheme-template.README.md", true},               // 模板说明随行
		{"deploy/envs/prod.yaml", false},                       // deploy/ 运行态物化排除
		{"systems/x/deploy/patch.yml", false},                  // 路径中段 deploy 同款
		{"deploy/envs/notes.md", true},                         // md 不受 deploy 排除影响
		{"concepts/scheme.md", true},                           // 普通文档照旧
		{"core/scheme.yaml.md.metadatainfo", true},             // sidecar 行为不变
	}
	for _, c := range cases {
		if got := publishDocPath(c.rel); got != c.want {
			t.Fatalf("publishDocPath(%q) = %v, want %v", c.rel, got, c.want)
		}
	}
}

func TestPublishSanitizeGate(t *testing.T) {
	dirty := []byte("endpoint: http://203.0.113.131:3081/api\nlog: /home/friddle/logs/x.log\nmail: a@<yicoson-domain>\n")
	if findings := repository.SanitizeContent(dirty); len(findings) == 0 {
		t.Fatalf("内网 IP+绝对路径+域名内容必须被脱敏闸命中")
	}
	if repository.SanitizeContentClean(dirty) {
		t.Fatalf("SanitizeContentClean 对脏内容应为 false")
	}
	clean := []byte("# 正常文档\nendpoint: http://<CONSOLE_URL>/api\nlog: <HOST_LOGS>/x.log\n")
	if findings := repository.SanitizeContent(clean); len(findings) != 0 {
		t.Fatalf("占位符内容应通过脱敏闸，得 %v", findings)
	}
	// 回环/文档段 IP 是合规示例不拦。
	if findings := repository.SanitizeContent([]byte("127.0.0.1 203.0.113.5")); len(findings) != 0 {
		t.Fatalf("白名单 IP 不应命中，得 %v", findings)
	}
	if r := sanitizeReason([]repository.SanitizationFinding{{Rule: "IP地址"}}); !strings.Contains(r, "IP地址") {
		t.Fatalf("sanitizeReason 应含规则词，得 %q", r)
	}
}

func TestPublishRuntimeDocTypesYAML(t *testing.T) {
	scheme := `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  docTypes:
    - {name: Goal, category: design, exportDefault: true}
    - {name: BugDoc, category: runtime, exportDefault: false}
    - {name: PlanDoc, category: runtime, exportDefault: true}
    - {name: SessionLog, category: design, exportDefault: false}
`
	got := publishRuntimeDocTypes(scheme)
	for _, name := range []string{"BugDoc", "PlanDoc", "SessionLog"} {
		if !got[name] {
			t.Fatalf("%s 应判为运行时 docType（category=runtime 或 exportDefault=false）", name)
		}
	}
	if got["Goal"] {
		t.Fatalf("Goal（design/exportDefault=true）不应判为运行时 docType")
	}
}

func TestPublishOwnerHasNoHardcodedDefault(t *testing.T) {
	// T-PUB-02a：源代码不得含硬编码默认 owner（必须 origin 推导或显式 --owner）。
	src := readFile(t, "corectl_publish.go")
	if strings.Contains(src, `"owner", "friddle-self-recursive-agent"`) {
		t.Fatalf("corectl_publish.go 不得保留硬编码默认 owner 缺省值（R-PUB 部署侧归属不入仓）")
	}
}
