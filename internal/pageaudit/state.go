// state.go —— 页面审计的服务端引擎状态注入（#327 盲区 3：让规则判定与 VLM 可交叉指认
// 「截图展示态 vs 服务端已放行」类矛盾，而非被「不猜测看不见的东西」挡住）。
//
// 本包不 import workflow/runtimestore/opslog（保持依赖方向单向）：此处定义最小投影结构
// ServerState 与查询契约 ServerStateProvider，cored 装配层实现并注入 Deps.State。
package pageaudit

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ReleaseEvent 引擎侧已发生的放行事件摘要（如 grant-memory 自动放行、ApprovalGranted、manual-resume）。
type ReleaseEvent struct {
	On    string `json:"on" yaml:"on"`
	Actor string `json:"actor,omitempty" yaml:"actor,omitempty"`
	From  string `json:"from,omitempty" yaml:"from,omitempty"`
	To    string `json:"to,omitempty" yaml:"to,omitempty"`
	At    string `json:"at,omitempty" yaml:"at,omitempty"`
	Note  string `json:"note,omitempty" yaml:"note,omitempty"`
}

// ServerState 引擎侧量化状态事实（注入 metricsJSON 供确定性规则与 VLM 交叉核对）。
type ServerState struct {
	RunID            int64          `json:"runId,omitempty" yaml:"runId,omitempty"`
	Workflow         string         `json:"workflow,omitempty" yaml:"workflow,omitempty"`
	Phase            string         `json:"phase,omitempty" yaml:"phase,omitempty"`
	Status           string         `json:"status,omitempty" yaml:"status,omitempty"`
	SuspendWhy       string         `json:"suspendWhy,omitempty" yaml:"suspendWhy,omitempty"`
	ReleaseEvents    []ReleaseEvent `json:"releaseEvents,omitempty" yaml:"releaseEvents,omitempty"`
	PendingApprovals int            `json:"pendingApprovals" yaml:"pendingApprovals"`
	ReachedNodes     int            `json:"reachedNodes" yaml:"reachedNodes"`
	IssueConsumed    string         `json:"issueConsumed,omitempty" yaml:"issueConsumed,omitempty"`
}

// ServerStateProvider 引擎侧量化状态查询面（cored 装配层实现并注入 Deps.State；nil=无注入）。
type ServerStateProvider interface {
	StateForRoute(ctx context.Context, route string) (*ServerState, error)
}

// HasReleaseEvent 服务端是否已记录放行事件（如 grant-memory / ApprovalGranted / manual-resume）。
func (s *ServerState) HasReleaseEvent() bool {
	return s != nil && len(s.ReleaseEvents) > 0
}

// HasGrantMemoryRelease 服务端是否已通过 grant-memory（授权记忆）自动放行。
func (s *ServerState) HasGrantMemoryRelease() bool {
	if s == nil {
		return false
	}
	for _, ev := range s.ReleaseEvents {
		if strings.EqualFold(strings.TrimSpace(ev.Actor), "grant-memory") ||
			strings.EqualFold(strings.TrimSpace(ev.On), "grant-remembered") {
			return true
		}
	}
	return false
}

// ReleaseSummary 已发生放行事件的人读摘要（进 finding evidence）。
func (s *ServerState) ReleaseSummary() string {
	if s == nil || len(s.ReleaseEvents) == 0 {
		return "无"
	}
	parts := make([]string, 0, len(s.ReleaseEvents))
	for _, ev := range s.ReleaseEvents {
		label := strings.TrimSpace(ev.On)
		if label == "" {
			label = "release"
		}
		if a := strings.TrimSpace(ev.Actor); a != "" {
			label += "(actor=" + a + ")"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
}

// NeedsHumanAction 服务端事实是否处于需要人工处理（审批闸/升级暂停/待审批项>0）的状态。
func (s *ServerState) NeedsHumanAction() bool {
	if s == nil {
		return false
	}
	if s.PendingApprovals > 0 {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(s.Status), "suspended") {
		why := strings.TrimSpace(s.SuspendWhy)
		return why == "" || why == "escalate"
	}
	return false
}

// IsAutoWorkerSuspend 服务端是否纯处于自动化执行单元挂起（非人工审批闸、无待审批项、未发生放行矛盾）。
func (s *ServerState) IsAutoWorkerSuspend() bool {
	if s == nil || !strings.EqualFold(strings.TrimSpace(s.Status), "suspended") {
		return false
	}
	if s.PendingApprovals > 0 || s.HasReleaseEvent() {
		return false
	}
	switch strings.TrimSpace(s.SuspendWhy) {
	case "service", "inner-agent", "connectops", "fanout", "nodeExecute", "plan-session":
		return true
	}
	return false
}

// ToPromptMap 序列化为 metricsJSON 注入段（含挂起因由/已发生放行事件/待审批项数/节点到达数）。
func (s *ServerState) ToPromptMap() map[string]any {
	if s == nil {
		return nil
	}
	why := strings.TrimSpace(s.SuspendWhy)
	if why == "" {
		if strings.EqualFold(strings.TrimSpace(s.Status), "suspended") {
			why = "无（人工审批闸）"
		} else {
			why = "无"
		}
	}
	releases := make([]map[string]any, 0, len(s.ReleaseEvents))
	for _, ev := range s.ReleaseEvents {
		row := map[string]any{"on": ev.On}
		if ev.Actor != "" {
			row["actor"] = ev.Actor
		}
		if ev.From != "" || ev.To != "" {
			row["transition"] = ev.From + "→" + ev.To
		}
		if ev.At != "" {
			row["at"] = ev.At
		}
		if ev.Note != "" {
			row["note"] = ev.Note
		}
		releases = append(releases, row)
	}
	m := map[string]any{
		"挂起因由":    why,
		"已发生放行事件": releases,
		"待审批项数":   s.PendingApprovals,
		"节点到达数":   s.ReachedNodes,
	}
	if s.RunID > 0 {
		m["run"] = s.RunID
	}
	if s.Workflow != "" {
		m["workflow"] = s.Workflow
	}
	if s.Phase != "" {
		m["phase"] = s.Phase
	}
	if s.Status != "" {
		m["status"] = s.Status
	}
	if s.IssueConsumed != "" {
		m["议题消费状态"] = s.IssueConsumed
	}
	return m
}

// RouteTarget 从控制台路由提取的业务实体锚（供服务端状态查询器定位 run/workflow/issue）。
type RouteTarget struct {
	Kind     string // run | workflow | approvals | issue | ""
	Workflow string
	RunID    int64
	Repo     string
	IssueNo  int
}

// ParseRouteTarget 解析控制台路由（兼容 hash 路由 "#/wf/<wf>/r/<run>"、绝对 URL 与查询串）。
func ParseRouteTarget(route string) RouteTarget {
	raw := strings.TrimSpace(route)
	if raw == "" {
		return RouteTarget{}
	}
	// 抽取 hash 后段（完整 URL 如 https://host/console/#/wf/x/r/28368）。
	if i := strings.Index(raw, "#"); i >= 0 {
		raw = raw[i+1:]
	} else if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		if u, err := url.Parse(raw); err == nil {
			raw = u.Path
			if u.RawQuery != "" {
				raw += "?" + u.RawQuery
			}
		}
	}
	var query string
	if q := strings.Index(raw, "?"); q >= 0 {
		query = raw[q+1:]
		raw = raw[:q]
	}
	path := strings.Trim(raw, "/")
	segs := strings.Split(path, "/")
	for i := range segs {
		if dec, err := url.PathUnescape(segs[i]); err == nil {
			segs[i] = dec
		}
	}

	var out RouteTarget
	if query != "" {
		if vals, err := url.ParseQuery(query); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(vals.Get("run")), 10, 64); err == nil && n > 0 {
				out.RunID = n
			}
		}
	}
	if len(segs) == 0 || segs[0] == "" {
		if out.RunID > 0 {
			out.Kind = "run"
		}
		return out
	}

	switch segs[0] {
	case "wf", "workflow", "workflows":
		if len(segs) >= 2 && segs[1] != "" {
			out.Workflow = segs[1]
			out.Kind = "workflow"
		}
		if len(segs) >= 4 && (segs[2] == "r" || segs[2] == "run" || segs[2] == "runs") {
			if n, err := strconv.ParseInt(segs[3], 10, 64); err == nil && n > 0 {
				out.RunID = n
				out.Kind = "run"
			}
		} else if out.RunID > 0 {
			out.Kind = "run"
		}
	case "runs", "run":
		if len(segs) >= 2 {
			if n, err := strconv.ParseInt(segs[1], 10, 64); err == nil && n > 0 {
				out.RunID = n
				out.Kind = "run"
			}
		}
	case "approvals", "approval", "inbox":
		out.Kind = "approvals"
		if len(segs) >= 2 {
			if n, err := strconv.ParseInt(segs[1], 10, 64); err == nil && n > 0 {
				out.RunID = n
				out.Kind = "run"
			}
		}
	case "issues", "issue":
		out.Kind = "issue"
		if len(segs) >= 2 {
			out.Repo = segs[1]
		}
		if len(segs) >= 3 {
			if n, err := strconv.Atoi(segs[2]); err == nil && n > 0 {
				out.IssueNo = n
			}
		}
	}
	return out
}

// resolveServerState 获取单页服务端状态：params.serverStates 显式覆盖 > Deps.State 实时查询 > nil。
func resolveServerState(ctx context.Context, route string, in Input, deps Deps, logf func(string, ...any)) *ServerState {
	if len(in.ServerStates) > 0 {
		if st := lookupServerState(in.ServerStates, route); st != nil {
			return st
		}
	}
	if deps.State == nil {
		return nil
	}
	st, err := deps.State.StateForRoute(ctx, route)
	if err != nil {
		if logf != nil {
			logf("page-audit 服务端状态查询失败（%s）: %v", route, err)
		}
		return nil
	}
	return st
}

func lookupServerState(m map[string]*ServerState, route string) *ServerState {
	if st, ok := m[route]; ok && st != nil {
		return st
	}
	trimmed := strings.TrimSpace(route)
	if st, ok := m[trimmed]; ok && st != nil {
		return st
	}
	alt := strings.TrimPrefix(trimmed, "#")
	if st, ok := m[alt]; ok && st != nil {
		return st
	}
	if st, ok := m["#"+alt]; ok && st != nil {
		return st
	}
	return nil
}

// formatServerStateEvidence 将 ServerState 格式化为 finding 证据片段。
func formatServerStateEvidence(st *ServerState) string {
	if st == nil {
		return ""
	}
	var parts []string
	if st.RunID > 0 {
		parts = append(parts, fmt.Sprintf("run #%d", st.RunID))
	}
	if st.Status != "" {
		parts = append(parts, "status="+st.Status)
	}
	if st.SuspendWhy != "" {
		parts = append(parts, "suspendWhy="+st.SuspendWhy)
	}
	if len(st.ReleaseEvents) > 0 {
		parts = append(parts, "已发生放行事件="+st.ReleaseSummary())
	}
	parts = append(parts, fmt.Sprintf("待审批项数=%d", st.PendingApprovals))
	parts = append(parts, fmt.Sprintf("节点到达数=%d", st.ReachedNodes))
	return strings.Join(parts, "，")
}
