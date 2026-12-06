// schedulerwatch.go —— spec.runtime.scheduler / spec.runtime.sessionWatch 声明面
// （issue #270 B2 第二批迁移：调度与巡逻 15 flag → scheme）。
//
// 用户令（2026-12-05）：「重新梳理 env 和 cmd，该走 scheme 的走 scheme」——定时巡检/
// 推进/孵化巡检/会话活性 watchdog 的间隔与阈值此前只在 CLI flag 一张表里，调一个间隔要
// 上宿主改 start-cored.sh 重启。本文件把 B2 行为参数收进 scheme 声明面：
//
//	取值优先级：scheme 声明 > flag 值（含缺省/env 默认）——Over 族函数以调用方现值
//	（flag 解析结果）为基线，scheme 段声明在册的叶子逐字段覆盖；未声明叶子原值透传
//	（flag 词形兼容窗口内继续生效，#270 纪律 5）。
//	热刷新口径（如实标注）：B2 全部消费点为**装配期读一次**（ticker/引擎构造即定间隔）
//	——声明改后需重启；tunable 面逐字段 hotReload:false 不冒充热。
//	单点：SchedulerOver/SessionWatchOver 是 B2 十五词形的唯一覆盖点，cored 装配层
//	只在旗标解出后各调一次，无散点二次解析。
//
// 词形（scheme.yaml runtime.scheduler / runtime.sessionWatch 注释同源）：
//
//	scheduler:      {reconcileInterval: 0, advanceInterval: 30s,
//	                 autoAudit: {interval: 0, max: 8, minCount: 2, dedup: 48h, repo: "...", owner: "...",
//	                             publish: false, dryRun: true, state: "<[runtime-only] 部署侧路径>"}}
//	sessionWatch:   {interval: 0, heartbeat: 0, stallThreshold: 10m, healRetryLimit: 2, healWord: "继续"}
package scheme

import (
	"strconv"
	"strings"
	"time"
)

// AutoAuditConfig 孵化器巡检声明（runtime.scheduler.autoAudit 投影——issue #34 语义同源）。
type AutoAuditConfig struct {
	Interval time.Duration // 0=关断
	Max      int           // 单轮最多提交条数（<=0 回落 flag 值/缺省）
	MinCount int
	Dedup    time.Duration
	Repo     string
	Owner    string
	Publish  bool
	DryRun   bool
	State    string // seen 去重状态文件绝对路径（宿主部署事实——[runtime-only]）
}

// SchedulerConfig 调度巡逻生效配置（runtime.scheduler 投影）。
type SchedulerConfig struct {
	ReconcileInterval time.Duration // 定时巡检事件源间隔（0=关断）
	AdvanceInterval   time.Duration // run 相位异步推进间隔（0=关断）
	AutoAudit         AutoAuditConfig
}

// SessionWatchConfig 会话活性 watchdog 生效配置（runtime.sessionWatch 投影——KI-003 同源）。
type SessionWatchConfig struct {
	Interval       time.Duration // watchdog 扫描拍间隔（0=关断）
	Heartbeat      time.Duration // 底层心跳事件源拍间隔（0=关断）
	StallThreshold time.Duration
	HealRetryLimit int
	HealWord       string
}

// SchedulerOver 以 flag 解析基线为底，runtime.scheduler 声明在册的叶子逐字段覆盖
// （nil scheme=原值透传零翻转——#270 B2 取值优先级单点）。
func (s *Scheme) SchedulerOver(base SchedulerConfig) SchedulerConfig {
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	rt, _ := s.Spec.Runtime["scheduler"].(map[string]any)
	if rt == nil {
		return base
	}
	out := base
	if v, ok := durationLeaf(rt, "reconcileInterval"); ok && v >= 0 {
		out.ReconcileInterval = v
	}
	if v, ok := durationLeaf(rt, "advanceInterval"); ok && v >= 0 {
		out.AdvanceInterval = v
	}
	if m, ok := rt["autoAudit"].(map[string]any); ok {
		if v, ok := durationLeaf(m, "interval"); ok && v >= 0 {
			out.AutoAudit.Interval = v
		}
		if v, ok := intLeaf(m, "max"); ok {
			out.AutoAudit.Max = v
		}
		if v, ok := intLeaf(m, "minCount"); ok {
			out.AutoAudit.MinCount = v
		}
		if v, ok := durationLeaf(m, "dedup"); ok && v > 0 {
			out.AutoAudit.Dedup = v
		}
		if v, ok := stringLeaf(m, "repo"); ok {
			out.AutoAudit.Repo = v
		}
		if v, ok := stringLeaf(m, "owner"); ok {
			out.AutoAudit.Owner = v
		}
		if v, ok := boolLeaf(m, "publish"); ok {
			out.AutoAudit.Publish = v
		}
		if v, ok := boolLeaf(m, "dryRun"); ok {
			out.AutoAudit.DryRun = v
		}
		if v, ok := stringLeaf(m, "state"); ok {
			out.AutoAudit.State = v
		}
	}
	return out
}

// SessionWatchOver 以 flag 解析基线为底，runtime.sessionWatch 声明在册的叶子逐字段覆盖。
func (s *Scheme) SessionWatchOver(base SessionWatchConfig) SessionWatchConfig {
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	rt, _ := s.Spec.Runtime["sessionWatch"].(map[string]any)
	if rt == nil {
		return base
	}
	out := base
	if v, ok := durationLeaf(rt, "interval"); ok && v >= 0 {
		out.Interval = v
	}
	if v, ok := durationLeaf(rt, "heartbeat"); ok && v >= 0 {
		out.Heartbeat = v
	}
	if v, ok := durationLeaf(rt, "stallThreshold"); ok && v > 0 {
		out.StallThreshold = v
	}
	if v, ok := intLeaf(rt, "healRetryLimit"); ok && v > 0 {
		out.HealRetryLimit = v
	}
	if v, ok := stringLeaf(rt, "healWord"); ok {
		out.HealWord = v
	}
	return out
}

// ——叶子词形解析（runGovernance 同族：残缺=不覆盖回落基线，不发明数值）——

func durationLeaf(m map[string]any, key string) (time.Duration, bool) {
	if v, ok := m[key]; ok {
		if str, ok := v.(string); ok {
			if d, err := time.ParseDuration(strings.TrimSpace(str)); err == nil {
				return d, true
			}
		}
		if n, ok := governanceInt(v); ok { // 秒数字形容错
			return time.Duration(n) * time.Second, true
		}
	}
	return 0, false
}

func intLeaf(m map[string]any, key string) (int, bool) {
	if v, ok := m[key]; ok {
		return governanceInt(v)
	}
	return 0, false
}

func stringLeaf(m map[string]any, key string) (string, bool) {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v), true
	}
	return "", false
}

func boolLeaf(m map[string]any, key string) (bool, bool) {
	if v, ok := m[key]; ok {
		switch t := v.(type) {
		case bool:
			return t, true
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(t)); err == nil {
				return b, true
			}
		}
	}
	return false, false
}
