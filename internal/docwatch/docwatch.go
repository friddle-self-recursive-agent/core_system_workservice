// Package docwatch —— 经典文档更新链观察闸（#451，default-task-design.md §6）。
//
// 链路（用户 2026-12-10 原话归纳「经典 workflow 盯文档是否编辑过，编辑过自动判断是否要
// 更新代码，然后再走 builtin-devops-core——这是核心 workflow 功能」）：
//
//	chat M3 会话改文档（doc-edits → Draft → 审批 → DocApplied Apply）
//	  → DocWatch（盯 DocApplied，Relevance ≥ rebuildThreshold 的关联面标记 dirty）
//	  → CodeDiffReport 事件（判断面：needs-code-update / no-code-impact——由
//	    doc-update-loop workflow 的 agent 节点真判，本包只做机械面）
//	  → route=workflows/doc-update-loop（workflow 声明：dirty 判断 + 内联引用
//	    builtin-devops-core 需要则跟进）
//
// 职责边界（R-ENG-3 解释器纪律）：
//   - 本包是**机械面**：DocApplied 订阅 + contextidx.Relevance 打分 + dirty 账（进程内
//     投影）+ CodeDiffReport 触发事件发布。判断「要不要改代码」是 workflow agent 节点
//     职责（modelTier=high 判决 + CodeDiffReport 报告对象落账）——本包不猜不判；
//   - 观察词形与既有消费面零冲突：contextidx.Start 的 chunk 增量/分片失效照旧（本包
//     独立订阅 DocApplied，不旁路不重复归档——总线 Publish 同主干去重/归档一致）；
//   - 关断纪律（规则 10 保险丝）：bus/index/publisher 任一缺席=不启动（装配锚 stderr
//     可见）；CodeDiffReport 未注册=不启动；docUpdateWatch scheme 段缺席=不启动。
package docwatch

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// EventType 判断面触发事件词形（scheme eventTypes CodeDiffReport 行注册名同源，零新类型）。
const EventType = "CodeDiffReport"

// EventSource 服务侧判定词形（engine 自产——scheme CodeDiffReport 行 source=engine 同源）。
const EventSource = "engine"

// SchemeConfigKey scheme spec.runtime 下的配置键（ghIssueWatch 同款装配范式）。
const SchemeConfigKey = "docUpdateWatch"

// DirtyEntry 一条 dirty 关联面（观察账行——GET /v1/docwatch 投影源）。
type DirtyEntry struct {
	Doc       string    `json:"doc"`              // 更新的文档锚（Kind/scope/name 或 DesignDoc/<repo>/<path>）
	Related   string    `json:"related"`          // 关联代码面锚（CodeIndex 虚对象词形 code:<path>）
	Relevance float64   `json:"relevance"`        // 全局相关性（0–100 一位小数）
	Reason    string    `json:"reason,omitempty"` // 阈值词形（≥rebuildThreshold）
	At        time.Time `json:"at"`
}

// Watcher DocApplied 观察闸（cored 装配层持有；零值不可用，经 New 构建）。
type Watcher struct {
	bus   *eventbus.Bus
	ix    *contextidx.Index
	pub   CodeDiffPublisher
	th    int
	limit int
	logf  func(string, ...any)

	mu    sync.Mutex
	dirty []DirtyEntry
}

// CodeDiffPublisher CodeDiffReport 触发事件发布面（生产=eventpub.Publisher.PublishAs；
// 测试=替身）。
type CodeDiffPublisher interface {
	PublishCodeDiffReport(docAnchor, note string) (string, bool)
}

// Config scheme runtime.docUpdateWatch 声明（缺席段走缺省——threshold/relatedLimit）。
type Config struct {
	Enabled      string `json:"enabled,omitempty" yaml:"enabled,omitempty"`           // "on" 才启动（缺省关断——显式开启）
	Threshold    int    `json:"threshold,omitempty" yaml:"threshold,omitempty"`       // Relevance 阈值（0=继承 contextidx 缺省 75）
	RelatedLimit int    `json:"relatedLimit,omitempty" yaml:"relatedLimit,omitempty"` // 单次触发最多关联面数（0=缺省 5，防风暴）
}

// configOf 从 scheme spec.runtime 读声明（缺席=关断）。
func configOf(runtime map[string]any) (Config, bool) {
	raw, ok := runtime[SchemeConfigKey]
	if !ok {
		return Config{}, false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return Config{}, false
	}
	var cfg Config
	if v, ok := m["enabled"].(string); ok {
		cfg.Enabled = v
	}
	if v, ok := m["threshold"].(int); ok {
		cfg.Threshold = v
	}
	if v, ok := m["relatedLimit"].(int); ok {
		cfg.RelatedLimit = v
	}
	return cfg, true
}

// Enabled 装配判据：enabled=on ∧ CodeDiffReport 已注册 ∧ 索引/总线在挂（任一缺席=不启动，
// 缺口由装配锚 stderr 可见）。
func Enabled(runtime map[string]any, sch *scheme.Scheme, ix *contextidx.Index, bus *eventbus.Bus) (Config, bool) {
	if ix == nil || bus == nil {
		return Config{}, false
	}
	cfg, ok := configOf(runtime)
	if !ok || cfg.Enabled != "on" {
		return Config{}, false
	}
	if sch != nil {
		if _, err := sch.LookupEventType(EventType); err != nil {
			return Config{}, false
		}
	}
	return cfg, true
}

// New 构建 Watcher（threshold≤0=继承 contextidx 生效阈值；relatedLimit≤0=缺省 5）。
func New(bus *eventbus.Bus, ix *contextidx.Index, pub CodeDiffPublisher, cfg Config, logf func(string, ...any)) *Watcher {
	th := cfg.Threshold
	if th <= 0 {
		th = contextidx.DefaultRebuildThreshold
	}
	limit := cfg.RelatedLimit
	if limit <= 0 {
		limit = 5
	}
	return &Watcher{bus: bus, ix: ix, pub: pub, th: th, limit: limit, logf: logf,
		dirty: []DirtyEntry{}}
}

// Threshold 生效阈值（观测面）。
func (w *Watcher) Threshold() int { return w.th }

// Dirty dirty 账快照（按相关性降序——观察投影读面；返回副本防外改）。
func (w *Watcher) Dirty() []DirtyEntry {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]DirtyEntry, len(w.dirty))
	copy(out, w.dirty)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Relevance > out[j].Relevance })
	return out
}

// dirtyCount 本拍标记数（观测锚）。
func (w *Watcher) dirtyCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.dirty)
}

// Start DocApplied 订阅热路径（contextidx.Start 同款范式——事件→Relevance 打分→dirty 账
// →关联面命中超限=发布 CodeDiffReport 触发事件）。阻塞调用，装配层 go 例程承载。
func (w *Watcher) Start(ctx context.Context) {
	if w == nil || w.bus == nil || w.ix == nil {
		return
	}
	ch, cancel := w.bus.Subscribe("DocApplied")
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			w.observe(ev.Involved)
		}
	}
}

// observe 单事件观察（独立于订阅循环——测试直测锚）。
func (w *Watcher) observe(involved string) {
	if involved == "" {
		return
	}
	updated, ok := w.ix.GetByKey(involved)
	if !ok {
		return // 索引未收录（如运行态对象）——观察面零动作不编造
	}
	limit := w.relatedLimit()
	hits := 0
	for _, codeDoc := range w.ix.CodeDocs() {
		score, _ := contextidx.Relevance(updated, codeDoc)
		if score < float64(w.th) {
			continue
		}
		w.mu.Lock()
		w.dirty = append(w.dirty, DirtyEntry{
			Doc:       involved,
			Related:   codeDoc.Key(),
			Relevance: contextidx.Round1(score),
			Reason:    fmt.Sprintf("relevance>=%d（%s 阈值词形）", w.th, SchemeConfigKey),
			At:        time.Now().UTC(),
		})
		w.mu.Unlock()
		hits++
		if hits >= limit {
			break // 单拍上限（写放大抑制——workflow 判断面消化后再看下一拍）
		}
	}
	if hits > 0 && w.pub != nil {
		if _, ok := w.pub.PublishCodeDiffReport(involved,
			fmt.Sprintf("docwatch: %d 个关联代码面 relevance>=%d 标 dirty——needs-code-update 判断面派单（doc-update-loop）", hits, w.th)); ok {
			if w.logf != nil {
				w.logf("cored: docwatch DocApplied %s → %d 关联面 dirty → CodeDiffReport 触发", involved, hits)
			}
		}
	}
}

// relatedLimit 单拍上限（New 已钳定下限 5——防御性再断）。
func (w *Watcher) relatedLimit() int {
	if w.limit <= 0 {
		return 5
	}
	return w.limit
}
