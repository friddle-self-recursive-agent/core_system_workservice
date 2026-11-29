// w7scan_options.go —— issue #103 issuescan 扫描范围 / fanout 扇出并发上限可配（纯配置面 + 消费辅助，零 IO）。
//
// 背景（issue #103 正文 2026-11-29 实核）：
//   - internal/approvaldiff/runner.go ghListIssues 把 per_page=50 写死，扫描范围只能改代码；
//   - internal/workflow/fanout.go dispatchFanout 在单 goroutine 内对全部 plan items 顺序
//     StartChildRun，无 semaphore / 上限——「更多并发」等价于「无界风暴」。
//
// 本文件落两个旋钮的解析 / 校验 / 生效配置面（缺省 50 / 0 = 现有行为零翻转）：
//
//	IssueScanOptions.PerPage             → --issuescan-per-page（1..100，GitHub REST per_page 上限）
//	IssueScanOptions.FanoutMaxConcurrent → --fanout-concurrency（0=既有无界语义，1..64=每波并发上限）
//
// 消费辅助（供既有文件零改造接入；本波按文件互斥表不改 runner.go / fanout.go）：
//   - IssueListURL(repo)：ghListIssues 直接取本函数替换硬编码 URL（per_page 走生效配置）；
//   - FanoutGate：dispatchFanout 在 StartChildRun 前 Acquire、子 run 建完 Release（缺省 0=直通无界）。
//
// 装配层 cmd/cored/flags.go parseCoredFlags 调 ParseIssueScanOptions + ConfigureIssueScan 落配置，
// stderr 可见生效值（issue 验收 1）。本包零外部依赖、零 IO、零副作用，go test 不翻转既有行为。
package workflow

import (
	"fmt"
	"strings"
	"sync"
)

const (
	// DefaultIssueScanPerPage 缺省 per_page=50（ghListIssues 既有硬编码值，零翻转基准）。
	DefaultIssueScanPerPage = 50
	// DefaultFanoutMaxConcurrent 缺省 0 = 既有无界派发语义（dispatchFanout 顺序全量，零翻转基准）。
	DefaultFanoutMaxConcurrent = 0

	// IssueScanPerPageMax GitHub REST issues 列表 per_page 硬上限（超过会被 API 钳回 100）。
	IssueScanPerPageMax = 100
	// FanoutMaxConcurrentMax 扇出并发防风暴硬上限（0=无界，正值 1..64）。
	FanoutMaxConcurrentMax = 64
)

// IssueScanOptions 扫描范围 + 扇出并发旋钮（装配层两个旗标的唯一投影结构）。
// 字段 named per the issue contract: PerPage / FanoutMaxConcurrent。
type IssueScanOptions struct {
	PerPage             int `json:"perPage"`             // GitHub issues 列表每页条数（1..100，缺省 50）
	FanoutMaxConcurrent int `json:"fanoutMaxConcurrent"` // 单父 run 在飞子 run 上限（0=无界，缺省 0）
}

// DefaultIssueScanOptions 缺省配置（50 / 0）——任何装配缺席时都回到既有行为面。
func DefaultIssueScanOptions() IssueScanOptions {
	return IssueScanOptions{PerPage: DefaultIssueScanPerPage, FanoutMaxConcurrent: DefaultFanoutMaxConcurrent}
}

// Validate 配置准入（Parse / Configure 共用；非法值机器可读地拒绝，不静默钳回）。
func (o IssueScanOptions) Validate() error {
	if o.PerPage < 1 || o.PerPage > IssueScanPerPageMax {
		return fmt.Errorf("issuescan per_page 必须 1..%d（实得 %d）", IssueScanPerPageMax, o.PerPage)
	}
	if o.FanoutMaxConcurrent < 0 || o.FanoutMaxConcurrent > FanoutMaxConcurrentMax {
		return fmt.Errorf("fanout-concurrency 必须 0..%d（0=无界，实得 %d）", FanoutMaxConcurrentMax, o.FanoutMaxConcurrent)
	}
	return nil
}

// ParseIssueScanOptions 从两个旗标原值解析并校验；非法值返回零值 + error（装配层据此退出非 0）。
func ParseIssueScanOptions(perPage, fanoutMaxConcurrent int) (IssueScanOptions, error) {
	o := IssueScanOptions{PerPage: perPage, FanoutMaxConcurrent: fanoutMaxConcurrent}
	if err := o.Validate(); err != nil {
		return IssueScanOptions{}, err
	}
	return o, nil
}

// 生效配置（RWMutex 快照；缺省值由零值初始化显式写入，不依赖调用方先 Configure）。
var issueScanConfig struct {
	mu   sync.RWMutex
	opts IssueScanOptions
}

func init() {
	issueScanConfig.opts = DefaultIssueScanOptions()
}

// ConfigureIssueScan 装配层写入生效配置（准入后原子替换；非法值拒绝且不污染旧配置）。
func ConfigureIssueScan(opts IssueScanOptions) error {
	if err := opts.Validate(); err != nil {
		return err
	}
	issueScanConfig.mu.Lock()
	issueScanConfig.opts = opts
	issueScanConfig.mu.Unlock()
	return nil
}

// CurrentIssueScan 读取当前生效配置快照（缺省 50 / 0；并发安全）。
func CurrentIssueScan() IssueScanOptions {
	issueScanConfig.mu.RLock()
	o := issueScanConfig.opts
	issueScanConfig.mu.RUnlock()
	return o
}

// IssueListURL 用生效 PerPage 构造 GitHub issues 列表 URL（repo 须已补全 org 前缀——
// 补全逻辑留在 approvaldiff/ghListIssues 既有代码，本函数只替换 URL 构造一处）。
// repo 空 = 返回空串（与 ghListIssues 既有的空 repo 早退口径一致）。
func IssueListURL(repo string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return ""
	}
	return fmt.Sprintf("https://api.github.com/repos/%s/issues?state=open&per_page=%d", repo, CurrentIssueScan().PerPage)
}

// FanoutGate 扇出并发闸（消费辅助：dispatchFanout 在 StartChildRun 前 Acquire、建完 Release）。
// limit<=0 = 无界直通（缺省，既有行为零翻转）；limit>0 = 同父 run 最多 limit 条在飞，超出排队。
// 幂等 Release（多余 Release 不使计数变负 / 不破坏后续 Acquire）。
type FanoutGate struct {
	limit int
	sem   chan struct{}
}

// NewFanoutGate 按并发上限建闸（nil-safe；非法负值按无界处理，不 panic——准入在 Parse 层）。
func NewFanoutGate(limit int) *FanoutGate {
	g := &FanoutGate{limit: limit}
	if limit > 0 {
		g.sem = make(chan struct{}, limit)
	}
	return g
}

// Limit 返回配置上限（0=无界）。
func (g *FanoutGate) Limit() int {
	if g == nil {
		return 0
	}
	return g.limit
}

// Acquire 占一个并发位；无界闸立即返回（零阻塞 = 零翻转）。
func (g *FanoutGate) Acquire() {
	if g == nil || g.sem == nil {
		return
	}
	g.sem <- struct{}{}
}

// TryAcquire 非阻塞占位；无界闸恒 true。
func (g *FanoutGate) TryAcquire() bool {
	if g == nil || g.sem == nil {
		return true
	}
	select {
	case g.sem <- struct{}{}:
		return true
	default:
		return false
	}
}

// Release 归还一个并发位（多余归还静默忽略；nil / 无界闸 no-op）。
func (g *FanoutGate) Release() {
	if g == nil || g.sem == nil {
		return
	}
	select {
	case <-g.sem:
	default:
	}
}

// InFlight 当前在飞数（无界闸恒 0——不投影无意义计数）。
func (g *FanoutGate) InFlight() int {
	if g == nil || g.sem == nil {
		return 0
	}
	return len(g.sem)
}
