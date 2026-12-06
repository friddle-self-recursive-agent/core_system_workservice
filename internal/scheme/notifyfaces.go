// notifyfaces.go —— spec.runtime.notify / spec.runtime.faces 能力与通知面声明
// （issue #270 B3+B5 第三批迁移）。
//
// B3 通知面：notify.{dedupWindow,minLevel,pushEvents} + notify.wake.{cooldown,types}
// B5 面/能力开关与采样：metrics.{source,window}、ghIssueWatch.{watchSource,perPage}、
// pageAudit.evidenceDir、outbound.timeout、connectops.run、nodeExecute.run
//
// 取值优先级：scheme 声明 > flag 值/env 兜底——Over 族以调用方现值为基线，声明在册叶子
// 逐字段覆盖；env 词形（CORE_SYSTEM_NOTIFY_PUSH_EVENTS / CORE_SYSTEM_WAKE_COOLDOWN /
// CORE_SYSTEM_WAKE_TYPES / CORE_SYSTEM_PAGE_AUDIT_DIR）是本文件唯一读点（兼容窗口内
// 未声明时兜底，下下批删除）。消费点全部装配期/每次调用读——数据面无热刷新诉求的字段
// 如实随 tunable hotReload:false 标注。
//
// 词形（scheme.yaml runtime.notify / 注释同源）：
//
//	notify:       {dedupWindow: 10m, minLevel: "", pushEvents: "", wake: {cooldown: 1m, types: ""}}
//	              （minLevel 空=不过滤；pushEvents 逗号清单，空=默认不推送任何事件；
//	                wake.types 逗号清单，空=回退 scheme.eventTypes[].wake 声明——#170 C4）
//	metrics:      {source: false, window: 30s}
//	ghIssueWatch: {watchSource: false, perPage: <DefaultIssueScanPerPage>}
//	outbound:     {timeout: 60s}
//	pageAudit:    {evidenceDir: ""}            # 空=pageaudit 包内缺省临时目录
//	connectops:   {run: "off"}                 # "on" 才挂接交付类执行面（fail-closed 词形保留）
//	nodeExecute:  {run: "off"}                 # "on" 才挂接 nodeExecute 执行单元
package scheme

import (
	"os"
	"strings"
	"time"
)

// NotifyConfig 通知面生效配置（runtime.notify 投影）。
type NotifyConfig struct {
	DedupWindow time.Duration // ≤0=不去重
	MinLevel    string        // 空=不过滤（debug|info|warn|error|fatal）
	PushEvents  string        // 逗号清单；空=默认不推送任何事件（2026-12-04 用户令）
	WakeCooldown time.Duration // 唤醒点火节流（0=关闭节流）
	WakeTypes   string        // 唤醒拉起白名单逗号清单；空=回退 eventTypes[].wake 声明
}

// FacesConfig 面/能力开关与采样生效配置（runtime.metrics/ghIssueWatch/outbound/pageAudit/
// connectops/nodeExecute 投影合组——各段叶子在 FacesOver 内逐字段覆盖）。
type FacesConfig struct {
	MetricsSource  bool
	MetricsWindow  time.Duration
	WatchSource    bool
	IssueScanPerPage int
	OutboundTimeout time.Duration
	PageAuditDir   string
	ConnectOpsRun  string // "on"|"off"
	NodeExecuteRun string // "on"|"off"
}

// NotifyOver 以 flag/env 基线为底，runtime.notify 声明在册叶子逐字段覆盖
// （nil scheme=env 兜底口径零翻转——#270 B3 取值优先级单点）。
func (s *Scheme) NotifyOver(base NotifyConfig) NotifyConfig {
	// env 兜底（兼容窗口；scheme 声明在册=env 不覆盖）。
	base.PushEvents = envOrDefault("CORE_SYSTEM_NOTIFY_PUSH_EVENTS", base.PushEvents)
	base.WakeCooldown = envDurationOr("CORE_SYSTEM_WAKE_COOLDOWN", base.WakeCooldown)
	base.WakeTypes = envOrDefault("CORE_SYSTEM_WAKE_TYPES", base.WakeTypes)
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	rt, _ := s.Spec.Runtime["notify"].(map[string]any)
	if rt == nil {
		return base
	}
	out := base
	if v, ok := durationLeaf(rt, "dedupWindow"); ok {
		out.DedupWindow = v // ≤0 词形=不去重是合法声明；duration 词形非负即可
	}
	if v, ok := stringLeaf(rt, "minLevel"); ok {
		out.MinLevel = v // 空串=不过滤是合法声明
	}
	if v, ok := stringLeaf(rt, "pushEvents"); ok {
		out.PushEvents = v // 空串=默认不推送是合法声明
	}
	if m, ok := rt["wake"].(map[string]any); ok {
		if v, ok := durationLeaf(m, "cooldown"); ok {
			out.WakeCooldown = v // 0=关闭节流是合法声明
		}
		if v, ok := stringLeaf(m, "types"); ok {
			out.WakeTypes = v
		}
	}
	return out
}

// FacesOver 以 flag/env 基线为底，B5 各段声明在册叶子逐字段覆盖。
func (s *Scheme) FacesOver(base FacesConfig) FacesConfig {
	base.PageAuditDir = envOrDefault("CORE_SYSTEM_PAGE_AUDIT_DIR", base.PageAuditDir)
	if envOrDefault("CORE_SYSTEM_CONNECTOPS_RUN", "") == "on" {
		base.ConnectOpsRun = "on"
	}
	if envOrDefault("CORE_SYSTEM_NODEEXECUTE_RUN", "") == "on" {
		base.NodeExecuteRun = "on"
	}
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	if m, ok := s.Spec.Runtime["metrics"].(map[string]any); ok {
		if v, ok := boolLeaf(m, "source"); ok {
			base.MetricsSource = v
		}
		if v, ok := durationLeaf(m, "window"); ok && v > 0 {
			base.MetricsWindow = v
		}
	}
	if m, ok := s.Spec.Runtime["ghIssueWatch"].(map[string]any); ok {
		if v, ok := boolLeaf(m, "watchSource"); ok {
			base.WatchSource = v
		}
		if v, ok := intLeaf(m, "perPage"); ok && v > 0 {
			base.IssueScanPerPage = v
		}
	}
	if m, ok := s.Spec.Runtime["outbound"].(map[string]any); ok {
		if v, ok := durationLeaf(m, "timeout"); ok && v > 0 {
			base.OutboundTimeout = v
		}
	}
	if m, ok := s.Spec.Runtime["pageAudit"].(map[string]any); ok {
		if v, ok := stringLeaf(m, "evidenceDir"); ok {
			base.PageAuditDir = v // 空串=包内缺省临时目录是合法声明
		}
	}
	if m, ok := s.Spec.Runtime["connectops"].(map[string]any); ok {
		if v, ok := stringLeaf(m, "run"); ok && (v == "on" || v == "off") {
			base.ConnectOpsRun = v
		}
	}
	if m, ok := s.Spec.Runtime["nodeExecute"].(map[string]any); ok {
		if v, ok := stringLeaf(m, "run"); ok && (v == "on" || v == "off") {
			base.NodeExecuteRun = v
		}
	}
	return base
}

// envOrDefault env 词形兜底（trim 后非空才取——空=回落基线）。
func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// envDurationOr env duration 词形兜底（词形非法回落基线）。
func envDurationOr(key string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
