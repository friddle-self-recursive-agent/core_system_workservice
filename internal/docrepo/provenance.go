// provenance.go —— 文档 provenance ref（#335 缺口 2）：触发源三元组
// core/trigger-run / core/trigger-event / core/trigger-issue 随 apply 请求携带，引擎
// 写入时校验词形，落档到侧车 metadata.labels 与 apply_log 留痕行——「这条设计因什么
// 问题才有的」可反查（run/event/issue 闭环）。
//
// 词形权威在本包的三个 Label* 常量（单源；chat/console/judge 注入面共用同一校验）。
// 空值=诚实缺席（不编造触发源）；非空必须过 Validate，越词 apply 400 拒。
package docrepo

import (
	"fmt"
	"regexp"
	"strings"
)

// provenance label 词形（metadata.labels 结构化键；与 concepts/apply.md provenance 段同源）。
const (
	LabelTriggerRun   = "core/trigger-run"
	LabelTriggerEvent = "core/trigger-event"
	LabelTriggerIssue = "core/trigger-issue"
)

var (
	triggerRunRe   = regexp.MustCompile(`^[0-9]{1,18}$`)
	triggerEventRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	triggerIssueRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:#-]{0,191}$`)
)

// Provenance 触发源三元组（apply 请求携带；空字段=缺席，不参与落档/校验）。
type Provenance struct {
	TriggerRun   string // run 序号（纯数字）
	TriggerEvent string // event id（字母数字起，容 _ . : -）
	TriggerIssue string // issueRef（Repository/<repo>#<n> 等，容 / . # - :）
}

// Empty 三元组全空（无触发源可记——诚实缺席，零落档零校验）。
func (p Provenance) Empty() bool {
	return strings.TrimSpace(p.TriggerRun) == "" &&
		strings.TrimSpace(p.TriggerEvent) == "" &&
		strings.TrimSpace(p.TriggerIssue) == ""
}

// Validate 非空词形校验（越词=apply 400 拒，不静默归一）。返回首条违规词形说明。
func (p Provenance) Validate() error {
	if v := strings.TrimSpace(p.TriggerRun); v != "" && !triggerRunRe.MatchString(v) {
		return fmt.Errorf("%s 词形非法（须纯数字 run 序号）: %q", LabelTriggerRun, v)
	}
	if v := strings.TrimSpace(p.TriggerEvent); v != "" && !triggerEventRe.MatchString(v) {
		return fmt.Errorf("%s 词形非法（字母数字起，容 _ . : -）: %q", LabelTriggerEvent, v)
	}
	if v := strings.TrimSpace(p.TriggerIssue); v != "" && !triggerIssueRe.MatchString(v) {
		return fmt.Errorf("%s 词形非法（字母数字起，容 / . # - :）: %q", LabelTriggerIssue, v)
	}
	return nil
}

// Labels 非空字段 → metadata.labels 键集（sidecar labels: 块落档用）。
func (p Provenance) Labels() map[string]string {
	out := map[string]string{}
	if v := strings.TrimSpace(p.TriggerRun); v != "" {
		out[LabelTriggerRun] = v
	}
	if v := strings.TrimSpace(p.TriggerEvent); v != "" {
		out[LabelTriggerEvent] = v
	}
	if v := strings.TrimSpace(p.TriggerIssue); v != "" {
		out[LabelTriggerIssue] = v
	}
	return out
}

// String apply_log 留痕行的紧凑词形（顺序稳定：run→event→issue；只含非空）。
// 例：core/trigger-run=28477;core/trigger-issue=global/core_system_workservice#335
func (p Provenance) String() string {
	parts := make([]string, 0, 3)
	if v := strings.TrimSpace(p.TriggerRun); v != "" {
		parts = append(parts, LabelTriggerRun+"="+v)
	}
	if v := strings.TrimSpace(p.TriggerEvent); v != "" {
		parts = append(parts, LabelTriggerEvent+"="+v)
	}
	if v := strings.TrimSpace(p.TriggerIssue); v != "" {
		parts = append(parts, LabelTriggerIssue+"="+v)
	}
	return strings.Join(parts, ";")
}

// ParseProvenance apply_log 留痕行紧凑词形 → 三元组（读面反查用；未知键忽略）。
func ParseProvenance(s string) Provenance {
	var p Provenance
	for _, part := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case LabelTriggerRun:
			p.TriggerRun = strings.TrimSpace(v)
		case LabelTriggerEvent:
			p.TriggerEvent = strings.TrimSpace(v)
		case LabelTriggerIssue:
			p.TriggerIssue = strings.TrimSpace(v)
		}
	}
	return p
}

var commentProvRe = regexp.MustCompile(`<!--\s*doc-supplement:[^\n>]*·\s*([^>\n]+?)\s*-->`)

// ExtractCommentProvenance 从补全提案正文（RenderSupplement 产出的 `<!-- doc-supplement: ... · <prov> -->`
// 注释头）提取触发源三元组（#335 缺口 2 #3：fromDraft=true apply 自动携带触发源）。多段存在时取末段
// （最新一次提案）；缺席返回零值。
func ExtractCommentProvenance(content string) Provenance {
	matches := commentProvRe.FindAllStringSubmatch(content, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		if p := ParseProvenance(strings.TrimSpace(matches[i][1])); !p.Empty() {
			return p
		}
	}
	return Provenance{}
}

// FillMissing 用兜底三元组补齐空字段（显式请求字段优先，空位才由草稿/上游回填）。
func (p Provenance) FillMissing(fallback Provenance) Provenance {
	if strings.TrimSpace(p.TriggerRun) == "" {
		p.TriggerRun = strings.TrimSpace(fallback.TriggerRun)
	}
	if strings.TrimSpace(p.TriggerEvent) == "" {
		p.TriggerEvent = strings.TrimSpace(fallback.TriggerEvent)
	}
	if strings.TrimSpace(p.TriggerIssue) == "" {
		p.TriggerIssue = strings.TrimSpace(fallback.TriggerIssue)
	}
	return p
}
