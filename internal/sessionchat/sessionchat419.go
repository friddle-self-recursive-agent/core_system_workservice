// sessionchat419.go —— #419「新建工作流」跳转对话 + 预装配后端支撑（API/对话口径）。
//
// 用户裁决：「新建工作流当然直接跳转对话啊。把相应目标和上下文准备好。」
// 交付（本文件）：
//  1. chat 会话创建接口（POST /v1/chat/sessions）扩 prefilledFirstMessage（引导句式草稿
//     ——目标预填）与 preassemble（上下文候选预装配开关）；
//  2. ChatContextPack 候选预装配：当前 workflows 清单摘要 + workflow contract / R-UX-16
//     refs + #415 supply-chain-change 词表——三段式背景装配段直接就绪，用户开口第一句
//     就带着全部上下文，不用重新描述。
package sessionchat

import (
	"context"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 预装配 refs 词表（workflow contract / R-UX-16 / #415 词表——候选锚，单点声明）。
var contextPackRefs = []string{
	"core_design/rule.md#R-UX-16 裸对话（对话入口零前置假设——模式判定是 agent 职责）",
	"workflow contract（Workflow 对象 spec 契约面——phases/transitions/requires）",
	"core_design/concepts/proposal.md §4.5（对象化通路与对话→对象留痕）",
	"#415 supply-chain-change 词表（agent/executor/供给端/改成——供给端变更子型句式）",
}

// DefaultNewWorkflowPrefill 新建工作流的引导句式草稿（目标预填缺省词——用户可改）。
const DefaultNewWorkflowPrefill = "我想创建一个工作流——请帮我描述目标、相位序列与依赖（requires），先出 plan 草稿再确认"

// ObjectLister 文档清单读面（可选能力——repository 面支持 List 时预装配才有清单摘要；
// 缺席=清单段显式注记「清单读面缺席」，不编造条目）。
type ObjectLister interface {
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// SessionPrefill 会话预装配形态（随会话持久化——刷新/重开不丢）。
type SessionPrefill struct {
	FirstMessage string           `json:"firstMessage"`          // 目标预填：草稿首条用户消息（引导句式草稿）
	ContextPack  *ChatContextPack `json:"contextPack,omitempty"` // 上下文候选预装配
}

// ChatContextPack chat-target ContextPack 候选预装配形态（#419）。
type ChatContextPack struct {
	Summary   string   `json:"summary"`             // 当前 workflows 清单摘要（一句话现状）
	Workflows []string `json:"workflows,omitempty"` // 清单条目（Workflow scope/name）
	Refs      []string `json:"refs,omitempty"`      // workflow contract / R-UX-16 / #415 词表
	Note      string   `json:"note,omitempty"`      // 装配口径注记（缺席显式注记不编造）
}

// prefillFor 会话预装配装配面：prefilledFirstMessage 空且 preassemble=true 时用缺省
// 引导句式草稿（DefaultNewWorkflowPrefill）。两者皆空=零预装配（既有行为面零翻转）。
func (s *Service) prefillFor(ctx context.Context, firstMessage string, preassemble bool) *SessionPrefill {
	first := strings.TrimSpace(firstMessage)
	if first == "" {
		if !preassemble {
			return nil // 无预填无预装配——普通创建（形态缺席即缺席）
		}
		first = DefaultNewWorkflowPrefill
	}
	p := &SessionPrefill{FirstMessage: first}
	if preassemble {
		p.ContextPack = s.assembleContextPack(ctx)
	}
	return p
}

// assembleContextPack chat-target ContextPack 候选预装配：当前 workflows 清单摘要
// （Lister 读面——缺席显式注记）+ refs 词表。三段式背景装配段直接就绪。
func (s *Service) assembleContextPack(ctx context.Context) *ChatContextPack {
	pack := &ChatContextPack{Refs: append([]string(nil), contextPackRefs...)}
	lister := s.lister()
	if lister == nil {
		pack.Note = "workflows 清单读面缺席（Lister 未装配）——清单段显式缺席，不编造条目"
		pack.Summary = "当前 workflows 清单不可读（读面缺席）"
		return pack
	}
	objs, err := lister.List(ctx, schemelib.KindWorkflow, "global")
	if err != nil {
		pack.Note = "workflows 清单读取失败（" + err.Error() + "）——显式缺席不编造"
		pack.Summary = "当前 workflows 清单不可读"
		return pack
	}
	names := make([]string, 0, len(objs))
	for _, o := range objs {
		if o == nil || o.Name == "" {
			continue
		}
		names = append(names, "Workflow "+defaultScope(o.Scope)+"/"+o.Name)
	}
	sort.Strings(names)
	pack.Workflows = names
	if len(names) == 0 {
		pack.Summary = "当前无 workflow（全新空清单——首条即首创）"
	} else {
		pack.Summary = "当前 workflows 清单（" + itoa(len(names)) + " 条）：" + strings.Join(names, "、")
	}
	pack.Note = "三段式背景装配段就绪——用户开口第一句带着全部上下文（清单现状 + contract/R-UX-16 refs + #415 词表）"
	return pack
}

// lister 清单读面解析（显式 Lister 优先；Objects 面能力断言兜底）。
func (s *Service) lister() ObjectLister {
	if s.Lister != nil {
		return s.Lister
	}
	if l, ok := s.Objects.(ObjectLister); ok {
		return l
	}
	return nil
}

func defaultScope(scope string) string {
	if strings.TrimSpace(scope) == "" {
		return "global"
	}
	return scope
}

// itoa 零依赖整数转词（fmt 已有但本段保持纯字符串拼装口径）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
