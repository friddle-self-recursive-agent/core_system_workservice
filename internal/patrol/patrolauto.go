// patrolauto.go —— 预备器巡检闭环（issue #34）：核心自循环把「runs 失败/挂起样本 +
// inbox 积压 + watchdog 日志」汇总为结构化优化项，按 [auto-audit] 前缀生成 issue 草稿，
// 经既有 gh ops 通道（connectops-gh 的 issue-create op）提交，并把预备批次事件按
// GhIssueEvent 同通路发进总线供 gh-issue-trigger 下一批消化。
//
// 防刷/防误触发四闸（issue #34 建议 3，缺省全关——本文件零主动副作用）：
//
//	① 显式开关：Engine 只能由装配层显式构造并挂定时器；interval<=0 零巡检零草稿零事件；
//	② 48h 去重：SeenStore 以「去重签名→最近提交时刻」落部署侧状态文件（默认 $HOME/.dsh，
//	   绝不落公开仓），窗口内同签名不重复提；
//	③ 单轮上限：MaxPerRound 可配，候选按签名排序逐条过闸，超限留到下轮；
//	④ 草稿优先：缺省 IssueSink=DraftOnlySink（只留草稿不写 GitHub）；实际发送须装配层显式
//	   注入 OpsIssueSink + PublishEvents，且事件只在拿到真实 issue 号后发（无号不编造）。
//
// 与既有 patrol.go（ReconcileTick 定时轮）同族不同物：patrol.go 是「到点事件源」，
// 本文件是「到点巡检作业」——消费轮面产出的观测样本，产出 issue 草稿/批次事件。
package patrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 契约常量（与 scheme.yaml eventTypes 行同源；事件只走既有通路，零新类型声明）。
const (
	// AutoAuditPrefix issue 标题前缀（防重复+人工可识别；judge 侧据此走保守 defer 策略）。
	AutoAuditPrefix = "[auto-audit]"
	// AutoAuditLabel 优化 issue 标签（与 gh-watch 监听标签同形态）。
	AutoAuditLabel = "needs-triage"
	// AutoAuditEventType 预备批次事件类型（=gh-issue-trigger 入口事件同通路）。
	AutoAuditEventType = schemelib.EventTypeGhIssueEvent
	// AutoAuditEventSource 事件来源标注（core=引擎自身巡检产；与 gh-watch 桥的 connector 同类型同 dedup 形态）。
	AutoAuditEventSource = "core"

	// AutoAuditDefaultDedup 缺省去重窗口=48h（issue #34 建议 3）。
	AutoAuditDefaultDedup = 48 * time.Hour
	// AutoAuditDefaultMax 缺省单轮上限（保守起步；装配层可配）。
	AutoAuditDefaultMax = 3
	// AutoAuditDefaultMinCount 缺省同类样本成项门槛（单次抖动不成项——防误触发）。
	AutoAuditDefaultMinCount = 2
	// AutoAuditMaxEvidence 单条优化项携带的证据行数上限（body 可读性/防膨胀）。
	AutoAuditMaxEvidence = 8
	// AutoAuditEvidenceMaxLen 单行证据截断长度（防 involved/note 异常大输入撑爆 body）。
	AutoAuditEvidenceMaxLen = 240
)

// AuditKind 优化项类别（闭合集；与三类巡检输入一一对应）。
type AuditKind string

const (
	AuditKindRunsFailed    AuditKind = "runs-failed"
	AuditKindRunsSuspended AuditKind = "runs-suspended"
	AuditKindInboxBacklog  AuditKind = "inbox-backlog"
	AuditKindWatchdog      AuditKind = "watchdog-repeat"
)

// RunSample 一条 run 失败/挂起样本（装配层从 RunLog.State() 投影；零 note 不编造）。
type RunSample struct {
	Run        int64
	Workflow   string
	Status     string // failed|suspended
	Phase      string
	Involved   string
	SuspendWhy string // service|inner-agent|approval 等（可空）
	Note       string // 可选摘要（可空）
}

// InboxSample 一类收件箱积压样本（装配层从 ops DB 计数/人注意事件投影）。
type InboxSample struct {
	Class  string // ApprovalNeeded|NeedsHuman|Escalate|DocReview 等
	Digest string // 可选代表行摘要（可空）
	Count  int    // 该类积压计数（<=0 的行忽略）
}

// WatchdogSample 一条看门狗日志样本（装配层从 event_log 的活性/告警类型行投影）。
type WatchdogSample struct {
	Type     string // HeartbeatLost|SessionStalled|SessionHealed|LongTaskRunning|Escalate
	Involved string
	DedupKey string
	Severity string
	At       time.Time
}

// AuditSnapshot 一轮巡检的输入快照（纯数据；采集与判定分离——装配层喂样本，本包只判定不采集）。
type AuditSnapshot struct {
	At       time.Time
	Runs     []RunSample
	Inbox    []InboxSample
	Watchdog []WatchdogSample
}

// OptimizationItem 结构化优化项（提 issue 前的机读中间态；签名=48h 去重键）。
type OptimizationItem struct {
	Kind      AuditKind
	Key       string   // 归一化分组键（不进标题，进签名与 body 溯源）
	Signature string   // 去重签名（kind+key 的哈希——跨轮稳定，与时刻无关）
	Count     int      // 同类样本计数
	Title     string   // 短标题（不含前缀）
	Evidence  []string // 证据行（只写样本里有的词，零编造）
}

// IssueDraft issue 草稿（草稿面；实际发送与事件发布由 Engine 决定）。
type IssueDraft struct {
	Owner     string
	Repo      string
	Title     string
	Body      string
	Labels    []string
	Signature string
	Kind      AuditKind
}

// IssueRef 一次 issue-create 的回执（DraftOnlySink 返回 Draft=true 的伪回执，无号不触发事件）。
type IssueRef struct {
	Number    int64
	URL       string
	Signature string
	Draft     bool
}

// IssueSink issue 提交口（唯一写 GitHub 的接缝；缺省实现不写网，实际发送实现注入既有 gh ops 通道）。
type IssueSink interface {
	CreateIssue(ctx context.Context, d IssueDraft) (IssueRef, error)
}

// AuditOptions 巡检作业可调项（零值可用；normalized 填缺省）。
type AuditOptions struct {
	Owner         string        // GitHub org（缺省 friddle-self-recursive-agent）
	Repo          string        // 目标仓（缺省 core_system_workservice）
	MaxPerRound   int           // 单轮最多提交条数（<=0=缺省 AutoAuditDefaultMax）
	MinCount      int           // 同类样本成项门槛（<=0=缺省 AutoAuditDefaultMinCount）
	DedupWindow   time.Duration // 去重窗（<=0=缺省 AutoAuditDefaultDedup=48h）
	StatePath     string        // seen 状态文件路径（空=部署侧 $HOME/.dsh 缺省）
	Labels        []string      // 附加标签（needs-triage 恒含）
	PublishEvents bool          // 实际发送成功后是否发 GhIssueEvent 批次事件（缺省 false）
}

func (o AuditOptions) normalized() AuditOptions {
	if strings.TrimSpace(o.Owner) == "" {
		o.Owner = "friddle-self-recursive-agent"
	}
	if strings.TrimSpace(o.Repo) == "" {
		o.Repo = "core_system_workservice"
	}
	if o.MaxPerRound <= 0 {
		o.MaxPerRound = AutoAuditDefaultMax
	}
	if o.MinCount <= 0 {
		o.MinCount = AutoAuditDefaultMinCount
	}
	if o.DedupWindow <= 0 {
		o.DedupWindow = AutoAuditDefaultDedup
	}
	if len(o.Labels) == 0 {
		o.Labels = []string{AutoAuditLabel}
	} else {
		has := false
		for _, l := range o.Labels {
			if l == AutoAuditLabel {
				has = true
			}
		}
		if !has {
			o.Labels = append(append([]string{}, o.Labels...), AutoAuditLabel)
		}
	}
	return o
}

// BuildOptimizationItems 快照→结构化优化项（纯函数）：同类样本归并计数，达门槛才成项，
// 签名排序保证跨轮确定性（集合相同则顺序相同——测试可重放，去重状态可复现）。
func BuildOptimizationItems(snap AuditSnapshot, minCount int) []OptimizationItem {
	if minCount <= 0 {
		minCount = AutoAuditDefaultMinCount
	}
	type group struct {
		kind  AuditKind
		key   string
		count int
		ev    []string
		title func(int) string
	}
	groups := map[string]*group{}
	get := func(kind AuditKind, key string, title func(int) string) *group {
		id := string(kind) + "|" + key
		g := groups[id]
		if g == nil {
			g = &group{kind: kind, key: key, title: title}
			groups[id] = g
		}
		return g
	}
	add := func(g *group, ev string) {
		g.count++
		if len(g.ev) < AutoAuditMaxEvidence {
			g.ev = append(g.ev, truncateEvidence(ev))
		}
	}
	for _, r := range snap.Runs {
		switch r.Status {
		case "failed":
			wf := strings.TrimSpace(r.Workflow)
			if wf == "" {
				wf = "(未解析工作流)"
			}
			g := get(AuditKindRunsFailed, wf, func(n int) string {
				return fmt.Sprintf("工作流 %s 近窗失败 %d 次", wf, n)
			})
			ev := fmt.Sprintf("run=%d status=failed workflow=%s", r.Run, wf)
			if r.Phase != "" {
				ev += " phase=" + r.Phase
			}
			if r.Involved != "" {
				ev += " involved=" + r.Involved
			}
			if r.Note != "" {
				ev += " note=" + r.Note
			}
			add(g, ev)
		case "suspended":
			wf := strings.TrimSpace(r.Workflow)
			if wf == "" {
				wf = "(未解析工作流)"
			}
			why := strings.TrimSpace(r.SuspendWhy)
			if why == "" {
				why = "(未细分)"
			}
			g := get(AuditKindRunsSuspended, wf+"/"+why, func(n int) string {
				return fmt.Sprintf("工作流 %s 挂起(%s) %d 次", wf, why, n)
			})
			ev := fmt.Sprintf("run=%d status=suspended workflow=%s why=%s", r.Run, wf, why)
			if r.Phase != "" {
				ev += " phase=" + r.Phase
			}
			if r.Involved != "" {
				ev += " involved=" + r.Involved
			}
			add(g, ev)
		}
	}
	for _, in := range snap.Inbox {
		if in.Count <= 0 {
			continue
		}
		class := strings.TrimSpace(in.Class)
		if class == "" {
			continue
		}
		g := get(AuditKindInboxBacklog, class, func(n int) string {
			return fmt.Sprintf("收件箱 %s 积压 %d 项", class, n)
		})
		ev := fmt.Sprintf("class=%s count=%d", class, in.Count)
		if in.Digest != "" {
			ev += " digest=" + in.Digest
		}
		// 一条 InboxSample 可带 Count>1（计数行）；成项门槛按「积压量」而非样本行数。
		g.count += in.Count
		if len(g.ev) < AutoAuditMaxEvidence {
			g.ev = append(g.ev, truncateEvidence(ev))
		}
	}
	for _, w := range snap.Watchdog {
		typ := strings.TrimSpace(w.Type)
		if typ == "" {
			continue
		}
		involved := strings.TrimSpace(w.Involved)
		key := typ
		if involved != "" {
			key += "/" + involved
		}
		g := get(AuditKindWatchdog, key, func(n int) string {
			if involved != "" {
				return fmt.Sprintf("watchdog %s 命中 %d 次（%s）", typ, n, truncateEvidence(involved))
			}
			return fmt.Sprintf("watchdog %s 命中 %d 次", typ, n)
		})
		ev := "type=" + typ
		if involved != "" {
			ev += " involved=" + involved
		}
		if w.Severity != "" {
			ev += " severity=" + w.Severity
		}
		if w.DedupKey != "" {
			ev += " dedup=" + w.DedupKey
		}
		if !w.At.IsZero() {
			ev += " at=" + w.At.UTC().Format(time.RFC3339)
		}
		add(g, ev)
	}

	out := make([]OptimizationItem, 0, len(groups))
	for _, g := range groups {
		if g.count < minCount {
			continue
		}
		out = append(out, OptimizationItem{
			Kind:      g.kind,
			Key:       g.key,
			Signature: auditSignature(g.kind, g.key),
			Count:     g.count,
			Title:     g.title(g.count),
			Evidence:  g.ev,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Signature != out[j].Signature {
			return out[i].Signature < out[j].Signature
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// auditSignature 去重签名：kind+归一化 key 的 sha256 前 16 位十六进制（跨轮稳定，与时刻无关）。
func auditSignature(kind AuditKind, key string) string {
	sum := sha256.Sum256([]byte(string(kind) + "|" + strings.TrimSpace(strings.ToLower(key))))
	return hex.EncodeToString(sum[:8])
}

// truncateEvidence 证据单行有界化（异常大输入截断，零换行防 body 结构漂移）。
func truncateEvidence(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	if len(s) > AutoAuditEvidenceMaxLen {
		return s[:AutoAuditEvidenceMaxLen] + "…"
	}
	return s
}

// RenderIssueDraft 优化项→issue 草稿（[auto-audit] 前缀 + 去重签名入 body + needs-triage 标签）。
// 只写账上有的证据，显式声明「自动汇总/需人工 triage/禁止自动合入」——零编造、零自改承诺。
func RenderIssueDraft(item OptimizationItem, o AuditOptions, at time.Time) IssueDraft {
	o = o.normalized()
	var b strings.Builder
	fmt.Fprintf(&b, "> 由 core 巡检自动汇总（%s），需人工 triage；**不自动合入代码**。\n\n", at.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- 类别：%s\n", item.Kind)
	fmt.Fprintf(&b, "- 去重签名：`%s`（%s 内同签名不重复提）\n", item.Signature, o.DedupWindow.String())
	fmt.Fprintf(&b, "- 样本数：%d\n", item.Count)
	if item.Key != "" {
		fmt.Fprintf(&b, "- 分组键：`%s`\n", truncateEvidence(item.Key))
	}
	b.WriteString("\n### 证据样本\n\n")
	if len(item.Evidence) == 0 {
		b.WriteString("- (无明细样本)\n")
	}
	for _, ev := range item.Evidence {
		b.WriteString("- " + truncateEvidence(ev) + "\n")
	}
	b.WriteString("\n### 期望\n\n请人工确认是否为真实优化点；若采纳，按常规 issue 流程下发修复批。\n")
	return IssueDraft{
		Owner: o.Owner, Repo: o.Repo,
		Title: AutoAuditPrefix + " " + item.Title,
		Body:  b.String(), Labels: append([]string{}, o.Labels...),
		Signature: item.Signature, Kind: item.Kind,
	}
}

// seenFile seen 状态文件格式（部署侧状态文件，非文档对象/非公开仓内容）。
type seenFile struct {
	Version int               `json:"version"`
	Entries map[string]string `json:"entries"` // 签名→最近提交时刻 RFC3339Nano
}

// SeenStore 48h 去重状态（文件落部署侧路径；同进程互斥，跨进程读改写用 rename 原子的最后写者胜）。
type SeenStore struct {
	Path string
	mu   sync.Mutex
}

// NewSeenStore 构建 seen 状态存储。path 为空=部署侧缺省 $HOME/.dsh/patrol-auto-seen.json；
// 显式 path 必须是绝对路径（相对路径会把状态误落公开工作树——显式拒绝，缺口可见）。
func NewSeenStore(path string) (*SeenStore, error) {
	if strings.TrimSpace(path) == "" {
		home := strings.TrimSpace(os.Getenv("HOME"))
		if home == "" {
			return nil, errors.New("seen 状态路径未指定且 HOME 缺席（部署侧须显式 --auto-audit-state 绝对路径）")
		}
		path = filepath.Join(home, ".dsh", "patrol-auto-seen.json")
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("seen 状态路径须为绝对路径（部署侧路径，不得落公开工作树）：%q", path)
	}
	return &SeenStore{Path: path}, nil
}

// IsSeen 签名在 now 之前 window 内是否已提交过（读失败=按未见过处理但有 error 上报——
// 调用方据此记日志；不静默吞 IO 缺口）。过期条目不在这里回写（Mark 时统一 prune）。
func (s *SeenStore) IsSeen(sig string, now time.Time, window time.Duration) (bool, error) {
	if s == nil || strings.TrimSpace(sig) == "" {
		return false, nil
	}
	if window <= 0 {
		window = AutoAuditDefaultDedup
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.readLocked()
	if err != nil {
		return false, err
	}
	raw, ok := f.Entries[sig]
	if !ok {
		return false, nil
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return false, fmt.Errorf("seen 条目 %s 时刻不可解析 %q: %w", sig, raw, err)
	}
	return now.Before(at.Add(window)), nil
}

// Mark 提交成功后落签名→时刻（同批一次写，写完即 prune 过期条目）。
func (s *SeenStore) Mark(sigs []string, now time.Time, window time.Duration) error {
	if s == nil || len(sigs) == 0 {
		return nil
	}
	if window <= 0 {
		window = AutoAuditDefaultDedup
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.readLocked()
	if err != nil {
		return err
	}
	for _, sig := range sigs {
		if strings.TrimSpace(sig) == "" {
			continue
		}
		f.Entries[sig] = now.UTC().Format(time.RFC3339Nano)
	}
	for sig, raw := range f.Entries {
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || !now.Before(at.Add(window)) {
			delete(f.Entries, sig) // 损坏行/过期行一并清出
		}
	}
	f.Version = 1
	return s.writeLocked(f)
}

// readLocked 读状态文件（缺文件=空表合法；格式损坏=显式 error，不静默重建以免绕过去重）。
func (s *SeenStore) readLocked() (seenFile, error) {
	f := seenFile{Version: 1, Entries: map[string]string{}}
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return f, nil
		}
		return f, fmt.Errorf("读 seen 状态 %s: %w", s.Path, err)
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, fmt.Errorf("seen 状态 %s 不可解析（不静默重建以免绕过去重）: %w", s.Path, err)
	}
	if f.Entries == nil {
		f.Entries = map[string]string{}
	}
	return f, nil
}

// writeLocked 原子写（同目录临时文件 0600 + rename；目录 0700——部署侧状态含提交时刻，非公开）。
func (s *SeenStore) writeLocked(f seenFile) error {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("建 seen 状态目录 %s: %w", dir, err)
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".patrol-auto-seen-*.tmp")
	if err != nil {
		return fmt.Errorf("建 seen 临时文件: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, s.Path); err != nil {
		return fmt.Errorf("seen 状态落盘 %s: %w", s.Path, err)
	}
	return nil
}

// DraftOnlySink 缺省提交口：只留草稿，不写 GitHub、不产真实 issue 号（零误触发的机械锚）。
type DraftOnlySink struct {
	mu     sync.Mutex
	Drafts []IssueDraft
}

// CreateIssue 记录草稿并返回 Draft=true 伪回执（Number=0，事件发布面据此挡住批次事件）。
func (s *DraftOnlySink) CreateIssue(_ context.Context, d IssueDraft) (IssueRef, error) {
	if s == nil {
		return IssueRef{}, errors.New("DraftOnlySink 接收器缺席")
	}
	s.mu.Lock()
	s.Drafts = append(s.Drafts, d)
	s.mu.Unlock()
	return IssueRef{Signature: d.Signature, Draft: true}, nil
}

// Snapshot 已记录草稿的只读拷贝（观测/测试用）。
func (s *DraftOnlySink) Snapshot() []IssueDraft {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]IssueDraft{}, s.Drafts...)
}

// OpsIssueSink 实际发送提交口（装配层显式注入才生效）：经既有 gh ops 通道的 connectops-gh
// issue-create op 提交；本包不新建 HTTP 客户端、不直连 GitHub（调用/协议全走连接器）。
type OpsIssueSink struct {
	Connector connectors.OpsConnector // connectops-gh 实例（注册表取用；nil=显式失败不静默）
}

// CreateIssue 以草稿为 payload 调 issue-create；回执只认账上有的 number/html_url（无号=报错，
// 不伪造事件锚）。本方法只有被装配层显式注入且 dry-run 关闭时才会调用——单测用假连接器，
// 零本地真实 HTTP/写 GitHub。
func (s *OpsIssueSink) CreateIssue(ctx context.Context, d IssueDraft) (IssueRef, error) {
	if s == nil || s.Connector == nil {
		return IssueRef{}, errors.New("OpsIssueSink 缺 connectops-gh 连接器（实际发送未装配）")
	}
	if !connectors.HasOp(s.Connector, "issue-create") {
		return IssueRef{}, errors.New("connectops-gh 未声明 issue-create op")
	}
	payload, err := json.Marshal(map[string]any{
		"owner": d.Owner, "repo": d.Repo, "title": d.Title,
		"body": d.Body, "labels": d.Labels,
	})
	if err != nil {
		return IssueRef{}, err
	}
	raw, err := s.Connector.Invoke(ctx, "issue-create", payload)
	if err != nil {
		return IssueRef{}, fmt.Errorf("gh issue-create 失败: %w", err)
	}
	var res struct {
		Number  int64  `json:"number"`
		HTMLURL string `json:"html_url"`
		Issue   struct {
			Number  int64  `json:"number"`
			HTMLURL string `json:"html_url"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return IssueRef{}, fmt.Errorf("gh issue-create 回执不可解析: %w", err)
	}
	if res.Number == 0 {
		res.Number = res.Issue.Number
	}
	if res.HTMLURL == "" {
		res.HTMLURL = res.Issue.HTMLURL
	}
	if res.Number == 0 {
		return IssueRef{}, errors.New("gh issue-create 回执无 issue number（无号不编造批次事件）")
	}
	return IssueRef{Number: res.Number, URL: res.HTMLURL, Signature: d.Signature}, nil
}

// Engine 一轮巡检作业（显式装配 + 显式 Run 才产草稿/事件；零值不可用）。
type Engine struct {
	Opts AuditOptions
	Seen *SeenStore
	Sink IssueSink
	Bus  *eventbus.Bus
	Logf func(string, ...any)
}

// RoundResult 一轮作业结果（计数可观测；失败项记在 Errors，不静默吞）。
type RoundResult struct {
	Candidates int
	Submitted  int
	Skipped    int
	Events     int
	Errors     []string
	Drafts     []IssueDraft
}

// Round 执行一轮：构建优化项 → 48h 去重 → 单轮上限 → 提 issue → 记账 → 可选发批次事件。
// 单项失败（提 issue/记账/事件）只记不中断——巡检是保险机制，下一轮照常到点。
func (e *Engine) Round(ctx context.Context, snap AuditSnapshot) RoundResult {
	res := RoundResult{}
	if e == nil || e.Seen == nil || e.Sink == nil {
		res.Errors = append(res.Errors, "巡检引擎未装配（seen/sink 缺席）")
		return res
	}
	o := e.Opts.normalized()
	now := snap.At
	if now.IsZero() {
		now = time.Now()
	}
	items := BuildOptimizationItems(snap, o.MinCount)
	res.Candidates = len(items)
	marked := make([]string, 0, len(items))
	for _, item := range items {
		if ctx.Err() != nil {
			res.Errors = append(res.Errors, "巡检被取消: "+ctx.Err().Error())
			break
		}
		if len(marked) >= o.MaxPerRound {
			res.Skipped++
			continue
		}
		seen, err := e.Seen.IsSeen(item.Signature, now, o.DedupWindow)
		if err != nil {
			res.Errors = append(res.Errors, "seen 读失败（签名 "+item.Signature+"）: "+err.Error())
			res.Skipped++
			continue
		}
		if seen {
			res.Skipped++
			continue
		}
		draft := RenderIssueDraft(item, o, now)
		ref, err := e.Sink.CreateIssue(ctx, draft)
		if err != nil {
			res.Errors = append(res.Errors, "提 issue 失败（签名 "+item.Signature+"）: "+err.Error())
			continue // 不记账：下一轮重试（失败不是去重成功）
		}
		res.Submitted++
		res.Drafts = append(res.Drafts, draft)
		marked = append(marked, item.Signature)
		if o.PublishEvents && !ref.Draft && ref.Number > 0 && e.Bus != nil {
			if err := e.publishBatchEvent(draft, ref, now); err != nil {
				res.Errors = append(res.Errors, "预备批次事件发布失败（issue #"+fmt.Sprint(ref.Number)+"）: "+err.Error())
			} else {
				res.Events++
			}
		}
	}
	if len(marked) > 0 {
		if err := e.Seen.Mark(marked, now, o.DedupWindow); err != nil {
			res.Errors = append(res.Errors, "seen 记账失败: "+err.Error())
		}
	}
	if e.Logf != nil {
		e.Logf("预备巡检一轮：候选=%d 提交=%d 跳过=%d 事件=%d 错误=%d",
			res.Candidates, res.Submitted, res.Skipped, res.Events, len(res.Errors))
	}
	return res
}

// publishBatchEvent 发预备批次事件（GhIssueEvent 同通路）：involved=Repository/global/<repo>#<num>，
// dedup=gh-issue:<repo>:<num>（与 scheme.yaml eventTypes 行同形态——与 gh-watch 桥同轮聚合防双触发）。
func (e *Engine) publishBatchEvent(d IssueDraft, ref IssueRef, at time.Time) error {
	evt := eventbus.Event{
		Type:     AutoAuditEventType,
		Source:   AutoAuditEventSource,
		Involved: fmt.Sprintf("Repository/global/%s#%d", d.Repo, ref.Number),
		At:       at,
		DedupKey: fmt.Sprintf("gh-issue:%s:%d", d.Repo, ref.Number),
		Level:    "info",
	}
	return e.Bus.Publish(&evt)
}
