package lifecycle

import (
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Only index headings and relative source paths, never database rows, free
// form descriptions, URLs, credentials, or the contents of source files.
var sourcePath = regexp.MustCompile(`^[a-zA-Z0-9_./-]{1,145}\.(go|md|tsx?|jsx?|java|py|kt|vue|rs|cs|php|proto|sql|ya?ml)$`)
var heading = regexp.MustCompile(`^[a-zA-Z0-9一-鿿 、与·（）()_-]{2,72}$`)

func sourceFacts(raw []byte) []string {
	_, s, ok := strings.Cut(string(raw), "\n---\n")
	if !ok {
		return nil
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if len(out) >= 22 {
			break
		}
		if strings.HasPrefix(line, "# ") {
			h := strings.TrimSpace(line[2:])
			if heading.MatchString(h) && !sysref.Protected(h) {
				out = append(out, "主题 = "+h)
			}
		}
		if !strings.HasPrefix(line, "|") && !strings.HasPrefix(line, "- ") {
			continue
		}
		for _, t := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == 96 || r == '|' || r == '、' || r == ',' }) {
			if sourcePath.MatchString(t) && !strings.HasPrefix(t, "/") && !strings.Contains(t, "..") && !sysref.Protected(t) {
				out = append(out, "来源文件 = "+t)
			}
			if len(out) >= 22 {
				break
			}
		}
	}
	return unique(out)
}

var missingHint = map[string]string{
	schemelib.KindProvider:        "待核对服务连接与实际提供方。仅登记 Provider 引用，凭据由秘密库管理。",
	schemelib.KindWorkflow:        "待核对开发、部署和验证工作流，记录 Workflow 引用与运行编号。",
	schemelib.KindCapability:      "待从接口和调用方核对协议、版本及操作，按调用方需求绑定能力。",
	schemelib.KindSystemScheme:    "待核对系统在各环境的运行方案、必需依赖、可选依赖及变更工作流。",
	schemelib.KindServiceInstance: "待核对实例所属环境、实际部署版本与验收依据。",
}

func ProviderEvent(old, next *Object) string {
	if old == nil {
		return "ProviderCreated"
	}
	a, _ := sysref.Fields(old.Content)
	b, _ := sysref.Fields(next.Content)
	if b["deprecated"] == true && a["deprecated"] != true {
		return "ProviderDeprecated"
	}
	if b["enabled"] == false && a["enabled"] != false {
		return "ProviderUnavailable"
	}
	if b["enabled"] == true && a["enabled"] == false {
		return "ProviderRecovered"
	}
	if Hash(sysref.Links(schemelib.KindProvider, old.Scope, a)) != Hash(sysref.Links(schemelib.KindProvider, next.Scope, b)) {
		return "ProviderDependencyChanged"
	}
	return "ProviderUpdated"
}
