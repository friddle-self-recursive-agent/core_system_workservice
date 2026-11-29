// trust_trace.go —— BUG-014 / issue #43 信任闸留痕事件出口。
//
// 事件类型采用「代码内建注册 + scheme 注册表优先」双轨：scheme.yaml 全局禁改，
// 故本批新增的两类观测事件在事件发布面内建注册（source 恒 agent、route=dead-letter
// 只做可见性不触发新 run）；若后续 scheme.yaml 显式注册同名类型，以 scheme 为准
// （默认 level/tier 可随声明收紧）。注入面 Publish 仍走严格注册闸门，只有进程内
// 可信的 PublishAs 能发内建类型——来源语义零旁路。
package eventpub

import (
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// 信任闸留痕事件类型（会话/事件面板可见；dead-letter 路由不触发 workflow）。
const (
	TrustGateSanitizedEvent = "TrustGateSanitized"
	TrustGateBlockedEvent   = "TrustGateBlocked"
)

// builtinTrustEventTypes 代码内建注册项（scheme 未声明时的兜底，缺省词形保守可见）。
var builtinTrustEventTypes = map[string]*scheme.EventType{
	TrustGateSanitizedEvent: {
		Type: TrustGateSanitizedEvent, Source: SourceAgent, DefaultLevel: "warn",
		Route: "dead-letter", Tier: scheme.TierDomain, Visibility: scheme.VisibilityDefaultVisible,
	},
	TrustGateBlockedEvent: {
		Type: TrustGateBlockedEvent, Source: SourceAgent, DefaultLevel: "error",
		Route: "dead-letter", Tier: scheme.TierAttention, Visibility: scheme.VisibilityDefaultVisible,
	},
}

// lookupInternalEventType 进程内可信发布的事件类型解析：scheme 注册优先，
// 缺席时命中代码内建信任闸类型才放行；其余仍走 ErrNotRegistered（注册闸门不拆除）。
func lookupInternalEventType(s *scheme.Scheme, typ string) (*scheme.EventType, error) {
	if s != nil {
		if et, err := s.LookupEventType(typ); err == nil {
			return et, nil
		}
	}
	if et, ok := builtinTrustEventTypes[typ]; ok {
		copy := *et
		return &copy, nil
	}
	return nil, fmt.Errorf("%w: %v", ErrNotRegistered, fmt.Sprintf("事件类型 %q 未注册", typ))
}

// PublishTrustTrace 发布一次信任闸留痕（进程内可信源=agent）。
// 每个动作聚合成一条事件：Decision 携带 `动作:数量`（如 `escaped:2,dropped:1`），
// Involved 锚到 Workflow/<scope>/<name>，DedupKey=trustgate:<run>:<动作> 防风暴。
// 不留原文（只记动作计数）——避免事件流成为二次注入面。
func (p *Publisher) PublishTrustTrace(run int64, workflowName string, traces []scheme.TrustTrace) error {
	if len(traces) == 0 {
		return nil
	}
	counts := map[string]int{}
	for _, t := range traces {
		if t.Action == scheme.GateActionPass {
			continue
		}
		counts[t.Action]++
	}
	if len(counts) == 0 {
		return nil
	}
	involved := workflowName
	if !strings.Contains(involved, "/") {
		involved = "Workflow/global/" + involved
	} else if eventscope.Valid(involved) {
		involved = "Workflow/" + involved
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	typ := TrustGateSanitizedEvent
	if counts[scheme.GateActionBlocked] > 0 {
		typ = TrustGateBlockedEvent
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, counts[k]))
	}
	_, err := p.PublishAs(Request{
		Type: typ, Involved: involved, DedupKey: fmt.Sprintf("trustgate:%d:%s", run, typ),
		Decision: strings.Join(parts, ","), Scope: "global",
	}, SourceAgent)
	return err
}
