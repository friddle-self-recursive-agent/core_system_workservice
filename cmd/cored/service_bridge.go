// service_bridge.go —— service 节点 session 启动桥（2026-11-27 用户裁决「builtin 的 service
// 的 agent 可以用 session 来解决。突破下限制」——workflow.md §1.3 / console-ui.md §19.8.9）。
//
// 链路（wake 桥同族——固定载荷零 shell 拼接、loopback、超时 5s）：
//
//	① run 推进落 unit=service 节点 → RunLog.landAfterAdvanceLocked 挂起（suspendWhy=service）
//	   + 启动请求 → 本桥 SpawnFromRun：解析 service 的 agent（ServiceDesc.instances.agentRefs
//	   文档库现读；未命中=诚实缺席注记不编造）→ 启动投影入库（ServiceSpawnLog.Dispatch 写穿透）
//	   → 异步 POST 宿主 /service/spawn 桥（CORE_SYSTEM_SERVICE_SPAWN_ADDR）；
//	② 宿主回执 {status, pid, sessionId} → 会话锚回填（AttachSession——sessionId 优先，缺席=
//	   pid:<n> 降级锚，G-08 同形态）；
//	③ 完成面：部署侧 session 退出后经事件注入面发布 ServiceSessionCompleted（scheme 注册类型）
//	   → hub 转发本桥 ServiceSignal：定位该 run 的在途启动投影翻终态形态（completed；error/fatal
//	   级=failed——失败不续行，run 保持挂起缺口可见）→ 转交 RunLog.ServiceSignal 续行（携带
//	   会话锚——续行 history 行回填真实会话锚）。
//
// 边界：只在 CORE_SYSTEM_SERVICE_SPAWN_ADDR 显式配置时挂接（runOpts.ServiceSpawns 非零才
// 有挂起面——缺席=零翻转口径，service 节点照旧纯查表推进）；HTTP 失败只 stderr 注记不翻转
// 投影行为（投影在账、run 照挂——缺口可见不静默，wake 桥同口径）；出站不执行任何命令，
// 命令由宿主侧配置（task-spawn 桥同红线）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/brand"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghcred"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lessongap"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// serviceSpawnBridge service 节点 session 启动桥（workflow.ServiceSpawner +
// workflow.ServiceSignalSink 双能力实现——cored 装配层注入两处：RunOptions.ServiceSpawns /
// TriggerHub.BindServiceSignals）。
type serviceSpawnBridge struct {
	spawns *workflow.ServiceSpawnLog
	runs   *workflow.RunLog      // 完成信号续行面（构造后注入——runs 与 runOpts 循环依赖的解法）
	repo   repository.Repository // ServiceDesc job 文本现读（develop/deploy 作业定义——2026-11-28 用户裁决「developer-system 拉代码 build 接啊」）
	memo   *workflow.RunMemo     // run 上下文账（briefing 实体：planItem/judge 结论——子流程会话的输入内容）
	// #217 结构化改动账回写源（构造后 SetWritebackStore 注入 SQLiteRepo 的 SessionConfigStore
	// 面；nil=缺席零翻转——完成回执不带改动账入库，诚实缺席）。
	wbStore repository.SessionConfigStore
	// #335 缺口 1：rule-gap lesson → 文档补全提案写面（装配层注入；nil=零翻转——
	// lessons 全进记忆面，不产提案）。
	gapSink lessongap.ProposalSink
	url     string
	hc      *http.Client
	agent   func(service string) (string, bool) // ServiceDesc.instances.agentRefs 解析（装配层注入）
	// maxInflight 在途会话并发上限（2026-12-10 用户裁定并发收敛；<=0=不设限）。
	maxInflight int
	// #247 端口漂移活性校验：addr 每轮可刷新（文件即真相），投递前 1s TCP 探测。
	// envAddr=CORE_SYSTEM_SERVICE_SPAWN_ADDR 原值；addrFile=桥 addr 文件路径
	// （CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE / 缺省 $HOME/.dsh/service-spawn.addr）。
	mu         sync.Mutex
	envAddr    string
	addrFile   string
	fileAddr   string
	activeAddr string
	lastProbe  bridgeProbe
	// #337 回执链监控位（死进程 vs 丢回执）：ServiceSessionCompleted 到达/命中/各类丢弃与
	// pid 探活判死上报计数，随 BridgeHealth() receiptStats 暴露在 /v1/workflows/service-spawns。
	receipts serviceReceiptStats
	escalate func(rec workflow.ServiceSpawnRecord, failureEdge, errText string)
	// #148 spawn 即登记：回执到手立刻向活性账登记会话锚（执行期 corectl sessions 可见
	// 心跳、前端按 run+node 查锚可读转录）；装配层晚于桥构建故构造后经 SetSessionRegistrar
	// 注入（同 runs 解法）。nil=缺席零翻转（旧行为：仅 AttachSession 回填投影）。
	registerSession sessionRegistrar
	// #198 上下文装配器（构造后 SetContextAssembler 注入；nil=缺席零翻转——payload 不带
	// contextPack 键）。派发前装配 ContextPack（面判别 tagSig→TopK+docType 概念+规则+记忆）。
	ctxPack workflow.AgentContextAssembler
	// #458 service 资格围栏面（构造后 SetFenceCheck 注入；nil=缺席零翻转——围栏只收窄
	// 「本 workflow 调该 service op」的 operator 类资格，service 内部 agent 权限仍随
	// ServiceDesc.permissionRole 不外溢）。判定=connectops 网关同款收敛过滤（P7 条目形
	// 逐条 ∩ workflow.scope）；拒绝=0（投影显式 failed——缺口可查注记随 reason）。
	fenceCheck func(run workflow.RunRecord, node workflow.NodeView) (bool, string)
	// #392 ServiceInstance 现实面登记（构造后 SetInstanceRegistrar 注入；nil=缺席零翻转
	// ——受理回执/完成信号不登记实例，旧行为）。
	instanceReg instanceRegistrar
	logf        func(string, ...any)
}

// serviceReceiptStats #337 回执链监控计数（区分「回执未到/进程死亡」vs「回执已到但锚/run/投影失配丢弃」）。
type serviceReceiptStats struct {
	Received           int64 `json:"received"`
	Matched            int64 `json:"matched"`
	DroppedNoAnchor    int64 `json:"droppedNoAnchor"`
	DroppedNoRun       int64 `json:"droppedNoRun"`
	DroppedNoSpawn     int64 `json:"droppedNoSpawn"`
	FailedExit         int64 `json:"failedExit"`
	ZeroCommitGap      int64 `json:"zeroCommitGap"`
	DeadProbesReported int64 `json:"deadProbesReported"`
}

func (b *serviceSpawnBridge) receiptStatsSnapshot() serviceReceiptStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.receipts
}

func (b *serviceSpawnBridge) recordDeadProbeReported() {
	b.mu.Lock()
	b.receipts.DeadProbesReported++
	b.mu.Unlock()
}

// sessionAnchor 会话锚登记载荷（#148：spawn 回执到手即登记——involved 由 run+node+workflow
// 字段承载，watchdog/resume 与抽屉读同一锚，#82/#90 不再各猜各的）。
type sessionAnchor struct {
	SessionID  string
	Phase      string
	LastAction string
	TaskName   string
}

// sessionRegistrar 会话锚登记面（装配层注入 sessionliveness.Watchdog.Beat；nil=缺席零翻转）。
type sessionRegistrar func(anchor sessionAnchor) error

// 编译期断言：serviceSpawnBridge 满足引擎三面（启动/单飞收口/完成信号）。
var _ workflow.ServiceSpawner = (*serviceSpawnBridge)(nil)
var _ workflow.ServiceSpawnRetirer = (*serviceSpawnBridge)(nil)
var _ workflow.ServiceSignalSink = (*serviceSpawnBridge)(nil)

// newServiceSpawnBridge 构建启动桥（addr 可为 host:port 或 http://host:port；repo/memo 可 nil
// ——nil=业务实体缺席诚实降级，payload 的 briefing 只带品牌 identity，不编造 planItem/judge）。
func newServiceSpawnBridge(spawns *workflow.ServiceSpawnLog, addr string,
	agentLookup func(string) (string, bool), repo repository.Repository, memo *workflow.RunMemo, logf func(string, ...any)) *serviceSpawnBridge {
	addr = strings.TrimSpace(addr)
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	if agentLookup == nil {
		agentLookup = func(string) (string, bool) { return "", false }
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	hostAddr := normalizeSpawnAddr(addr)
	return &serviceSpawnBridge{
		spawns:     spawns,
		repo:       repo,
		memo:       memo,
		url:        "http://" + hostAddr + "/service/spawn",
		hc:         &http.Client{Timeout: 5 * time.Second},
		agent:      agentLookup,
		logf:       logf,
		envAddr:    hostAddr,
		addrFile:   defaultSpawnAddrFile(),
		activeAddr: hostAddr,
	}
}

// bridgeProbe 一次桥活性探测快照（#247——巡检/控制台读面与投递前校验共用同一份事实）。
type bridgeProbe struct {
	EnvAddr     string // 进程环境 addr（CORE_SYSTEM_SERVICE_SPAWN_ADDR——启动时注入）
	FileAddr    string // 桥 addr 文件现值（空=文件缺席）
	AddrFile    string // 文件路径（空=未配置/不可发现）
	ActiveAddr  string // 本次探测成功/最后尝试的 addr（host:port）
	Reachable   bool   // TCP 连通性（1s 超时）
	Error       string // 探测失败原因（含各候选 addr/端口）
	FailureEdge string // 失败机读边词（spawn-unreachable）
	// #247 addr 文件自愈留痕：探测成功后若文件缺席/停在旧端口，已按活性 addr 原子回写。
	// Repaired=true 的这一次读数仍展示**回写前**的文件值（漂移证据不被自愈抹掉）。
	Repaired    bool
	RepairError string    // 回写失败原因（空=未尝试或成功）
	CheckedAt   time.Time // 探测时刻
}

// defaultSpawnAddrFile 桥 addr 文件路径发现（#247：CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE 显式
// 覆盖；缺省 $HOME/.dsh/service-spawn.addr——dsh 宿主写文件，start-cored.sh 同源读取）。
func defaultSpawnAddrFile() string {
	if p := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".dsh", "service-spawn.addr")
}

// normalizeSpawnAddr 地址归一（http://host:port/、host:port、空白 → host:port）。
func normalizeSpawnAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	addr = strings.TrimPrefix(addr, "http://")
	addr = strings.TrimPrefix(addr, "https://")
	return strings.TrimRight(addr, "/")
}

// readSpawnAddrFile 读桥 addr 文件（首行；空/不可读=空串诚实缺席——不伪造端口）。
func readSpawnAddrFile(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v := normalizeSpawnAddr(line); v != "" {
			return v
		}
	}
	return ""
}

// SetEscalator 注入桥不可达升级面（#247：投递前探测失败立即 Escalate，不静默等 20min
// 超时）。nil=缺席零翻转（只落 spawn-error 投影与 stderr 注记）。
func (b *serviceSpawnBridge) SetEscalator(f func(rec workflow.ServiceSpawnRecord, failureEdge, errText string)) {
	if f == nil {
		return
	}
	b.escalate = f
}

// addrCandidates 候选 addr 序（#247 文件即真相）：文件现值优先、进程 env 兜底；去重后
// 逐个探测，任一存活即采用——既修「env 陈旧端口」也容忍「文件陈旧而 env 正确」。
func (b *serviceSpawnBridge) addrCandidates() (fileAddr, envAddr string) {
	b.mu.Lock()
	envAddr, path := b.envAddr, b.addrFile
	b.mu.Unlock()
	fileAddr = readSpawnAddrFile(path)
	b.mu.Lock()
	b.fileAddr = fileAddr
	b.mu.Unlock()
	return fileAddr, envAddr
}

// probeBridge 投递前活性探测（#247：1s TCP 连通性；文件/环境两候选逐一试）。
// 成功=刷新 activeAddr/url（rebind 后不再死守旧端口）；全败=落 lastProbe 失败证据并返回
// 含各候选端口的人话错误。
func (b *serviceSpawnBridge) probeBridge() (string, error) {
	fileAddr, envAddr := b.addrCandidates()
	cands := make([]string, 0, 2)
	for _, a := range []string{fileAddr, envAddr} {
		if a == "" {
			continue
		}
		dup := false
		for _, c := range cands {
			if c == a {
				dup = true
				break
			}
		}
		if !dup {
			cands = append(cands, a)
		}
	}
	now := time.Now().UTC()
	var errs []string
	for _, a := range cands {
		conn, err := net.DialTimeout("tcp", a, time.Second)
		if err == nil {
			_ = conn.Close()
			b.mu.Lock()
			b.activeAddr = a
			b.url = "http://" + a + "/service/spawn"
			b.lastProbe = bridgeProbe{
				EnvAddr: envAddr, FileAddr: fileAddr, AddrFile: b.addrFile,
				ActiveAddr: a, Reachable: true, CheckedAt: now,
			}
			b.mu.Unlock()
			// #247 文件即真相：探测通过的 addr 若与文件现值不同（文件缺席/停在旧端口），
			// 原子回写——cored 重启后仍能读到活端口，端口漂移在发现当轮自愈。
			b.selfHealAddrFile(a, fileAddr)
			return a, nil
		}
		errs = append(errs, a+"（"+err.Error()+"）")
	}
	msg := "service spawn 桥不可达"
	if len(errs) > 0 {
		msg += "：" + strings.Join(errs, "；")
	} else {
		msg += "：无候选 addr（env/file 皆缺席）"
	}
	b.mu.Lock()
	b.lastProbe = bridgeProbe{
		EnvAddr: envAddr, FileAddr: fileAddr, AddrFile: b.addrFile,
		ActiveAddr: firstSpawnAddr(cands), Reachable: false, Error: msg,
		FailureEdge: "spawn-unreachable", CheckedAt: now,
	}
	if b.lastProbe.ActiveAddr != "" {
		b.activeAddr = b.lastProbe.ActiveAddr
	}
	b.mu.Unlock()
	return "", fmt.Errorf("%s", msg)
}

// selfHealAddrFile 探测成功后按活性 addr 原子回写桥 addr 文件（#247：文件即真相）。
// 只写 addr（host:port）——宿主 pid 不属 cored 可编造的事实，不回写。文件现值已等于
// active=noop（不制造无谓写放大）；回写失败只留痕（RepairError+stderr），不翻转投递
// ——本次探测已证明端口可达，文件缺口是读面/巡检可见的残余而非投递阻塞。
func (b *serviceSpawnBridge) selfHealAddrFile(active, observed string) {
	b.mu.Lock()
	path := b.addrFile
	b.mu.Unlock()
	if path == "" || active == "" || active == observed {
		return
	}
	repaired := false
	var repairErr string
	if err := writeSpawnAddrFileAtomic(path, active); err != nil {
		repairErr = err.Error()
		b.logf("service 桥 addr 文件回写失败（%s → %s，%s）: %v", addrOrAbsent(observed), active, path, err)
	} else {
		repaired = true
		b.logf("service 桥 addr 文件已按活性探测回写（%s → %s，%s）——端口漂移自愈", addrOrAbsent(observed), active, path)
	}
	b.mu.Lock()
	b.lastProbe.Repaired = repaired
	b.lastProbe.RepairError = repairErr
	b.mu.Unlock()
}

// writeSpawnAddrFileAtomic 原子写 addr 文件（同目录临时文件 + chmod 0600 + rename；
// 目录缺席=错误返回，不静默建树——文件位置是宿主契约，不擅自扩张目录面）。
func writeSpawnAddrFileAtomic(path, addr string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".service-spawn.addr-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.WriteString(addr + "\n"); err != nil {
		return fail(err)
	}
	if err := f.Chmod(0o600); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// addrOrAbsent addr 展示形态（空=诚实缺席，不打印空串谎称端口）。
func addrOrAbsent(addr string) string {
	if strings.TrimSpace(addr) == "" {
		return "(文件缺席)"
	}
	return addr
}

// firstSpawnAddr 候选首项（失败快照的 addr 展示——空候选=空串）。
func firstSpawnAddr(cands []string) string {
	if len(cands) == 0 {
		return ""
	}
	return cands[0]
}

// healthSnapshot 最近一次探测快照（不重新探测——失败上报用，避免 1s 阻塞）。
func (b *serviceSpawnBridge) healthSnapshot() (bridgeProbe, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastProbe, b.lastProbe.CheckedAt.IsZero()
}

// BridgeHealth 桥活性/端口一致性读面（#247：GET /v1/workflows/service-spawns 的 bridge 键；
// 巡检/控制台一眼可见「桥端口 vs addr 文件」）。每次调用现场探测（1s 超时），不缓存谎称。
func (b *serviceSpawnBridge) BridgeHealth() map[string]any {
	_, _ = b.probeBridge()
	p, _ := b.healthSnapshot()
	// 一致性=两源都在且相等；文件缺席不能报「一致」——那正是 addr 漂移/未回写
	// 需要一眼看见的缺口（env 仍可投递时 reachable=true，但巡检应看到文件缺失）。
	filePresent := p.FileAddr != ""
	consistent := filePresent && p.EnvAddr != "" && p.FileAddr == p.EnvAddr
	out := map[string]any{
		"addr":            p.ActiveAddr,
		"envAddr":         p.EnvAddr,
		"fileAddr":        p.FileAddr,
		"addrFile":        p.AddrFile,
		"addrFilePresent": filePresent,
		"consistent":      consistent,
		"reachable":       p.Reachable,
		// #247 自愈留痕：本轮回写了 addr 文件时 repaired=true，fileAddr 仍是回写前观测值
		// （漂移证据不被自愈抹掉）；下一轮重新探测才回到 consistent=true。
		"repaired":     p.Repaired,
		"checkedAt":    p.CheckedAt.Format(time.RFC3339Nano),
		"receiptStats": b.receiptStatsSnapshot(), // #337 回执链显式监控位（死进程 vs 丢回执分账）
	}
	if p.CheckedAt.IsZero() {
		out["checkedAt"] = nil
	}
	if p.Error != "" {
		out["error"] = p.Error
	}
	if p.FailureEdge != "" {
		out["failureEdge"] = p.FailureEdge
	}
	if p.RepairError != "" {
		out["repairError"] = p.RepairError
	}
	return out
}

// reportSpawnError #247 失败入库链：投影翻 spawn-error（带 failureEdge/原因）→ 立即
// Escalate → 同 run+node 连续第 2 次即失败终态（理由带端口，父 join 不空等超时）。
func (b *serviceSpawnBridge) reportSpawnError(rec workflow.ServiceSpawnRecord, failureEdge, errText string) {
	errText = strings.TrimSpace(errText)
	if b.spawns.MarkSpawnError(rec.Seq, failureEdge, errText) {
		b.logf("service 桥不可达（workflow=%s run=%d node=%s edge=%s）: %s", rec.Workflow, rec.Run, rec.Node, failureEdge, errText)
	}
	b.afterSpawnFailure(rec, failureEdge, errText)
}

// afterSpawnFailure spawn-error 入库后的升级/连续失败收口（#247）：立即 Escalate；
// 同 run+node 连续第 2 次即 FailureSpawn 终态。探测先行的 RecordSpawnError 与投递后
// 失败的 MarkSpawnError 共用本面——两条路径口径一致，不各自造判据。
func (b *serviceSpawnBridge) afterSpawnFailure(rec workflow.ServiceSpawnRecord, failureEdge, errText string) {
	if b.escalate != nil {
		b.escalate(rec, failureEdge, errText)
	}
	streak := b.spawns.SpawnErrorStreak(rec.Run, rec.Node)
	if streak < 2 || b.runs == nil {
		return
	}
	p, _ := b.healthSnapshot()
	reason := fmt.Sprintf("service 桥不可达（%s）——连续 %d 次 spawn-error，失败终态（addr=%s；env=%s；file=%s，端口活性校验不通过）",
		failureEdge, streak, p.ActiveAddr, p.EnvAddr, p.FileAddr)
	evidence := workflow.ServiceSpawnEvidenceText(p.EnvAddr, p.FileAddr, p.ActiveAddr, failureEdge, errText)
	if b.runs.FailServiceSpawn(rec.Run, rec.Phase, rec.Node, reason, evidence) {
		b.logf("service 桥连续不可达→run 失败终态（run=%d node=%s addr=%s）——父 join 按失败计，不空等 20min 超时", rec.Run, rec.Node, p.ActiveAddr)
	}
}

// SetSessionRegistrar 注入会话锚登记面（#148；装配序 watchdog 晚于桥构建——构造后注入
// 同 runs）。nil 输入=不动作（零翻转）。
func (b *serviceSpawnBridge) SetSessionRegistrar(r sessionRegistrar) {
	if r == nil {
		return
	}
	b.registerSession = r
}

// SetContextAssembler 注入 #198 上下文装配器（装配层在 ctxIndex 就绪后调用；nil=不动作零翻转）。
func (b *serviceSpawnBridge) SetContextAssembler(a func(involved, contextText string) map[string]any) {
	if a == nil {
		return
	}
	b.ctxPack = workflow.AgentContextFunc(a)
}

// SetFenceCheck 注入 #458 service 资格围栏面（nil=缺席零翻转）。返回 (admitted, note)：
// admitted=false 时启动投影显式 failed（note 随 reason——围栏可查注记不静默），不派发会话。
func (b *serviceSpawnBridge) SetFenceCheck(f func(run workflow.RunRecord, node workflow.NodeView) (bool, string)) {
	if f == nil {
		return
	}
	b.fenceCheck = f
}

// SetInstanceRegistrar 注入 #392 ServiceInstance 现实面登记（装配层在 docs DB 就绪后调用；
// nil=不动作零翻转——受理/完成不登记实例）。登记失败只 stderr 注记，不翻转 spawn/续行
// （附带动作非闸门——wbRecordSessionWriteback 同口径）。
func (b *serviceSpawnBridge) SetInstanceRegistrar(r instanceRegistrar) {
	if r == nil {
		return
	}
	b.instanceReg = r
}

// noteInstance 服务实例登记/续命单点（#392：受理回执与完成信号两路共用；失败只注记）。
func (b *serviceSpawnBridge) noteInstance(rec workflow.ServiceSpawnRecord, session string) {
	if b.instanceReg == nil {
		return
	}
	if err := b.instanceReg(rec, session); err != nil {
		b.logf("service 实例登记失败（service=%s run=%d——登记是附带动作不翻转派发）: %v", rec.Service, rec.Run, err)
	}
}

// SetWritebackStore 注入 #217 结构化改动账回写源（装配层在 docs DB 就绪后调用；
// nil=不动作零翻转——完成回执改动账不落 session_writeback）。
func (b *serviceSpawnBridge) SetWritebackStore(s repository.SessionConfigStore) {
	if s == nil {
		return
	}
	b.wbStore = s
}

// SetLessonGapSink #335 缺口 1 注入 rule-gap 文档补全提案写面（装配层在草稿缓存/设计文档面
// 就绪后调用；nil=零翻转）。
func (b *serviceSpawnBridge) SetLessonGapSink(s lessongap.ProposalSink) {
	if b == nil {
		return
	}
	b.gapSink = s
}

// wbRecordSessionWriteback #217 结构化改动账入库（service session 完成回执三词：
// filesTouched[]/verdict/lessons[]——repo 键=完成信号 involved 的 Repository/<repo>[#n]
// 形态解析，缺席=run involved 兜底同解析；Resource=<repo>（无 path——改动账是仓级投影非
// 文档级）。verdict 缺省 done（exit 0 完成语义——level=error 已在 MarkCompleted 前翻
// SpawnFailed 不进本入口）；lessons 空行剔除。回写失败只注记不翻转续行（附带动作非闸门
// ——sessionMetaWriteback 同口径）。零词（filesTouched/lessons 全空且 verdict 缺席）=不落
// 空行谎称账目。
func (b *serviceSpawnBridge) wbRecordSessionWriteback(rec workflow.TriggerRecord, runN int64, session string) {
	if b.wbStore == nil {
		return
	}
	files := nonEmptyTrimmed(rec.FilesTouched)
	rawLessons := nonEmptyTrimmed(rec.Lessons)
	verdict := strings.TrimSpace(rec.Verdict)
	if len(files) == 0 && len(rawLessons) == 0 && verdict == "" {
		return // 无改动账词=无账可落
	}
	// #335 缺口 1：judge lessons 分类——rule-gap 触发文档补全提案（携带 run/event/issue），
	// task-lesson 进记忆面；未合入的 rule-gap 保留单前缀（合入后自动降权剔除）。
	taskLessons, gaps := lessongap.Split(rawLessons)
	if len(gaps) > 0 && b.gapSink != nil {
		prov := docrepo.Provenance{
			TriggerEvent: strings.TrimSpace(rec.EventID),
			TriggerIssue: strings.TrimSpace(rec.Involved),
		}
		if runN > 0 {
			prov.TriggerRun = fmt.Sprintf("%d", runN)
		}
		for _, gap := range gaps {
			sup := lessongap.ProposalFor(gap, prov)
			applied, err := b.gapSink.Propose(context.Background(), sup)
			if err != nil {
				b.logf("rule-gap 文档补全提案失败（lesson=%s——回写是附带动作不翻转续行）: %v", lessongap.LessonKey(gap), err)
			}
			if !applied {
				taskLessons = append(taskLessons, lessongap.TagRuleGap(gap)) // 待合入，留记忆面复用（幂等单前缀）
			}
		}
	} else {
		for _, gap := range gaps {
			taskLessons = append(taskLessons, lessongap.TagRuleGap(gap))
		}
	}
	// applied=true 的 gap 已从切片剔除（合入即降权）；其余保留记忆面。
	if verdict == "" {
		verdict = "done" // 完成信号 level=error 已翻 SpawnFailed 提前 return——到达本入口即完成语义
	}
	repoName := repoNameOfRef(rec.Involved)
	if repoName == "" {
		// involved 非 Repository 形态（子流程回传形态漂移）——按 run 启动投影 involved 兜底解析
		if st := b.spawns.State(); len(st.Records) > 0 {
			for i := len(st.Records) - 1; i >= 0; i-- {
				if st.Records[i].Run == runN {
					repoName = repoNameOfRef("Repository/global/" + st.Records[i].Workflow)
					break
				}
			}
		}
	}
	wb := repository.SessionWriteback{
		At: time.Now().UTC().Format(time.RFC3339), Resource: repoName,
		Subject: "service-session", SessionID: session, Mode: "rule-default",
		FilesTouched: files, Verdict: verdict, Lessons: taskLessons,
	}
	if err := b.wbStore.AppendSessionWriteback(context.Background(), wb); err != nil {
		b.logf("session_writeback 改动账入库失败（run=%d repo=%s——回写是附带动作不翻转续行）: %v", runN, repoName, err)
	}
}

// repoNameOfRef Repository/<scope>/<repo>[#n] 形态 → repo 名（#217 改动账 repo 键；
// scope=global/builtin 两词域都认——involved 同构 kind/scope/name 取末段；非 Repository
// 形态=空——诚实缺席不编造）。
func repoNameOfRef(involved string) string {
	if involved == "" || !strings.HasPrefix(involved, "Repository/") {
		return ""
	}
	segs := strings.Split(involved, "/")
	if len(segs) < 3 || segs[len(segs)-1] == "" {
		return ""
	}
	tail := segs[len(segs)-1]
	if j := strings.Index(tail, "#"); j >= 0 {
		tail = tail[:j]
	}
	return strings.TrimSpace(tail)
}

// nonEmptyTrimmed 逐项 trim 剔空（改动账三词清洗——空项不入账）。
func nonEmptyTrimmed(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// serviceLogPath 宿主日志路径兜底（#148：宿主回执 logPath 优先，缺席=按
// service-<wf>_<run>_<node>.log 确定性形态拼 home/logs——与部署侧宿主落盘同形态）。
// 锚登记失败时此路径随投影入库，前端抽屉显式示缺口。
func serviceLogPath(rec workflow.ServiceSpawnRecord, ackPath string) string {
	if p := strings.TrimSpace(ackPath); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		home = "."
	}
	return filepath.Join(home, "logs",
		fmt.Sprintf("service-%s_%d_%s.log", rec.Workflow, rec.Run, rec.Node))
}

// SpawnFromRun 实现 workflow.ServiceSpawner（非阻塞：投递在异步 goroutine，投影在探测
// 通过后才落 spawned——#247 不再先写「spawned 空壳」再翻词）。
func (b *serviceSpawnBridge) SpawnFromRun(run workflow.RunRecord, node workflow.NodeView) {
	// 在途并发上限（2026-12-10 用户裁定「并发降低」——50 个验收会话同飞打爆内存/load
	// 实证）：在途 spawned 会话数达上限即不派发本轮——run 保持挂起，下一推进轮重试
	// （既有 suspend/resume 语义即天然排队队列）；上限 scheme 直配
	// runtime.spawnBridges.serviceSpawn.maxInflight（缺省 2），<=0=不设限（零翻转）。
	if max := b.maxInflight; max > 0 && b.inflightSpawned() >= max {
		b.logf("service 派发限流（在途=%d >= 上限=%d）——run=%d 保持挂起，下轮重试（排队不丢弃）", b.inflightSpawned(), max, run.Run)
		return
	}
	agent, ok := b.agent(node.Service)
	profile := ""
	var agentErr error
	if node.AgentRef != "" {
		agent, profile, agentErr = resolveServiceNodeAgent(b.repo, node)
		ok = agentErr == nil
	}
	if !ok {
		b.logf("service 桥 agent 解析缺席（service=%s——ServiceDesc.instances.agentRefs 未命中，投影照落诚实缺席）", node.Service)
	}
	req := workflow.ServiceSpawnRecord{
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
		Service: node.Service, Op: node.Op, Agent: agent, Role: node.Role,
		Context: node.ContextFields, Status: workflow.SpawnSpawned, At: time.Now(),
	}
	if agentErr != nil {
		if rec := b.spawns.Dispatch(req); rec.Seq != 0 {
			b.spawns.MarkCompleted(rec.Run, rec.Node, workflow.SpawnFailed)
			if b.runs != nil {
				b.runs.FailServiceSpawn(rec.Run, rec.Phase, rec.Node, agentErr.Error(), "failureEdge=agent-ref")
			}
		}
		return
	}
	payload := map[string]any{
		"workflow": req.Workflow, "run": req.Run,
		"node": req.Node, "phase": req.Phase, "service": req.Service, "op": req.Op,
		"agent": req.Agent, "role": req.Role, "context": req.Context,
		"involved": run.Involved, // 溯源锚随载荷（2026-11-28 sybran-release-update——派发会话须知道「什么到了货」：GhReleaseEvent involved=Repository/<repo>）
	}
	if profile != "" {
		payload["agentProfile"] = profile
	}
	// 作业定义随载荷（2026-11-28 用户裁决「都做到 developer/deploy-system 的 agent」：
	// develop/deploy 作业文本=ServiceDesc spec.ops[].job 声明面——宿主会话 prompt 组装源）。
	// #70/#72「写入即验」挂接点：对象库写入面不在 cored，故在派发前现读出口即时 lint
	// （decodeDeveloperServiceDesc + LintDeveloperJob 与文档级 lint 同源）——缺口随日志和
	// 载荷显式留痕，绝不把缺闸文本谎称「已验作业」派发；不可机读=不注入 job 并记缺口。
	jobMissing := false
	if job, gaps, ok := serviceJobLookupWithGates(b.repo, req.Service, req.Op); ok {
		if node.Prompt != "" {
			job += "\n\n" + node.Prompt
		}
		payload["job"] = job
		if len(gaps) > 0 {
			payload["devGateGaps"] = gaps
			b.logf("developer 闸声明漂移（service=%s op=%s）：%s——作业随载荷派发，缺口已显式留痕", req.Service, req.Op, strings.Join(gaps, "；"))
		} else if isDeveloperService(req.Service) {
			payload["devGateVerified"] = "build/push/delivery" // 机读通过正证据（零缺口≠执行成功，仅证声明载体可读）
		}
	} else {
		jobMissing = true
		if isDeveloperService(req.Service) {
			b.logf("developer 作业声明不可机读（service=%s op=%s）——三闸文本未随载荷派发，", req.Service, req.Op)
			if len(gaps) > 0 {
				payload["devGateGaps"] = gaps
			}
		}
	}
	// briefing 实体随载荷（2026-11-28 E3 context 实体传递——contextPassing 字段名的真内容）：
	// 子 run=计划项+父 judge 结论；issue 形态 involved 附原文（title+body——会话知道要修什么）。
	brief := b.briefing(run)
	if brief != nil {
		payload["briefing"] = brief
		// #363 预算档/checkpoint 顶层镜像（宿主 spawn 面只读顶层即可路由续跑；与
		// briefing 同源同值，reader 不必钻嵌套字段；缺席=旧载荷零键）。
		if v, ok := brief["serviceBudget"]; ok {
			payload["serviceBudget"] = v
		}
		if v, ok := brief["checkpoint"]; ok {
			payload["checkpoint"] = v
		}
		if v, ok := brief["checkpointNote"]; ok {
			payload["checkpointNote"] = v
		}
		// 2026-12-05：嵌套链 run.Involved 是 Workflow/ConnectorOps 形态（触发锚 Repository
		// 真值只活在 planItem）——involved 行以 planItem 实体锚覆写，会话不再被两处锚打架
		// 误导（「ConnectorOps 不是仓锚」→blocked 的最后一环）。
		if _, ok := payload["involved"].(string); ok {
			if pi, ok2 := brief["planItem"].(map[string]any); ok2 {
				if iv, _ := pi["involved"].(string); strings.Contains(iv, "#") {
					payload["involved"] = iv
					b.logf("involved 锚覆写 run=%d %q -> %q", run.Run, run.Involved, iv)
				}
			}
		}
	} else {
		brief = map[string]any{}
	}
	declared := workflowAgentInputs(run, node, b.memo)
	for _, key := range node.ContextFields {
		if value, ok := declared[key]; ok {
			if _, exists := brief[key]; !exists || key == "diff" || key == "result" {
				brief[key] = value
			}
		}
	}
	if round, ok := declared["previousRound"]; ok {
		brief["previousRound"] = round
	}
	if len(brief) > 0 {
		payload["briefing"] = brief
	}
	// #458 service 资格围栏（先于 issue/作业闸——资格缺口是更前置的确定性缺席）：
	// workflow scope 只收窄「本 workflow 调该 service op」的 operator 类资格；service 内部
	// agent 权限仍随 ServiceDesc.permissionRole（围栏不外溢进 service）。拒绝=启动投影显式
	// failed（围栏可查注记随 reason），不派发会话（#299 同款——拦截后无回执可达不留给超时
	// 闸兜底，立即失败终态父 join 按失败如实计）。nil=缺席零翻转。
	if b.fenceCheck != nil {
		if admitted, note := b.fenceCheck(run, node); !admitted {
			rec := b.spawns.Dispatch(req)
			if rec.Seq == 0 {
				return // 单飞命中（在途启动已在账——不重复出站）
			}
			b.spawns.MarkCompleted(rec.Run, rec.Node, workflow.SpawnFailed)
			reason := "service 资格被 workflow 围栏拒绝（agent.role ∩ workflow.scope 收敛后无命中条目）——" + note
			if b.runs != nil && b.runs.FailServiceSpawn(rec.Run, rec.Phase, rec.Node, reason, "failureEdge=fence-denied workflow="+run.Workflow) {
				b.logf("围栏资格闸→run 失败终态（run=%d node=%s workflow=%s）——父 join 按失败计（#458 规则 24）", rec.Run, rec.Node, run.Workflow)
			}
			b.logf("service 资格围栏拒绝（service=%s op=%s workflow=%s）：%s——不派发会话，启动投影显式 failed", req.Service, req.Op, run.Workflow, note)
			return
		}
	}
	// #281 根因①：issue 形态 involved 的原文三路（gh 直读/planItem 回补/对象 spec 内联）
	// 全空=developer 会话拿不到「修什么」只会落占位稿——不再派发（#174 同语义，缺口可见）：
	// 启动投影显式 failed、run 保持挂起，等 issue 可读（gh 连通/token/对象库回填）后重开。
	// repo 缺席=零翻转口径。
	issueUnreadable, issueUnreadableRepo, issueUnreadableNum := false, "", int64(0)
	issueUnreadableWhys := []string{} // #321 三路逐路原因（日志+失败终态理由随行）
	if isDeveloperService(req.Service) && b.repo != nil {
		if irRepo, irNum, hit := issueWordUnreadable(run, brief, b.memo); hit {
			issueUnreadable, issueUnreadableRepo, issueUnreadableNum = true, irRepo, irNum
			// #321：三路全空不再只说全空——逐路原因随日志与失败终态理由留痕（排障成本收敛）。
			issueUnreadableWhys = issueUnreadableReasons(b.repo, run, b.memo)
			b.logf("issue 原文不可读（run=%d involved=%q repo=%s#%d——三路全空，逐路原因：%s）——不派发占位稿会话，run 失败终态不空挂（issue #281 根因①；#321 原因上报；#299 拦截后无回执可达，不留给超时闸兜底）",
				run.Run, run.Involved, irRepo, irNum, strings.Join(issueUnreadableWhys, "；"))
		}
	}
	// #332 提速第一/二招随载荷形态：
	//   a) lint 先行——verify gate 已留 findings 时，acceptance 会话复核范围收敛为 lint
	//      盲区+人工视角（findings 行随载荷），不再全文重审；
	//   b) retry 轮间会话续接——第 ≥2 轮重修派发「resume-previous-session」形态+前会话
	//      锚，宿主 spawn 面续接前轮会话而非新 spawn。
	if scope, lintFs := workflow.LintFirstAcceptance(run); scope != "" {
		payload["acceptanceScope"] = scope
		payload["lintFindings"] = lintFs
		b.logf("lint 先行验收范围随载荷（run=%d scope=%s findings=%d）", run.Run, scope, len(lintFs))
	}
	if word, sid, ok := workflow.SessionContinuation(run); ok {
		payload["sessionContinue"] = map[string]any{"word": word, "previousSession": sid, "loop": run.Retry.LoopCount}
		b.logf("会话续接形态随载荷（run=%d loop=%d word=%s prevSession=%q）", run.Run, run.Retry.LoopCount, word, sid)
	}
	// #197 verify 相位面判别：VLM 分支（ui 类）= verify-vlm-frontend 实例指令 + rule_ux.md
	// 检查单 + AcceptanceDoc trace 形态随载荷（宿主据此执行截图→VLM→落报告）；code 分支=
	// 零键。
	if vb := b.verifyBranch(run); vb != nil {
		payload["verifyBranch"] = vb
		b.logf("verify 面判别随载荷（run=%d surface=%s kind=%s workflowRef=%s checklist=%s）",
			run.Run, vb["surface"], vb["kind"], vb["workflowRef"], vb["checklistRef"])
	}
	// #198 上下文装配随载荷（2026-11-30 用户令「每一次 agent 执行都用 RAG 做上下文缓存装配」）：
	// 面判别 tagSig→TopK 检索+docType 概念+规则文档+session 记忆召回——nil=缺席零翻转。
	var briefCp map[string]any
	if b.ctxPack != nil {
		if cp := b.ctxPack.Pack(run.Involved, b.contextText(run, req.Context)); cp != nil {
			payload["contextPack"] = cp
			briefCp = cp
			b.logf("contextPack 装配随载荷（run=%d node=%s cacheKey=%s cacheWhy=%s degraded=%v）", run.Run, req.Node, cp["cacheKey"], cp["cacheWhy"], cp["degraded"])
			// issue #201 透明面板：service 派发也留快照（contextPack/refs 可审计——
			// 派发缺席/未命中=不落，读侧显式注记旧代 run）。
			b.landContextSnapshot(run, node, cp)
		}
	}
	// #353 派发输入面全文侧车（briefing/contextPack/job——「决策基于什么输入」可审计）：
	// 派发前写入；三闸拦截路径亦带同一份输入面写入（被拦截会话本会看到什么也留痕）。
	jobText, _ := payload["job"].(string)
	briefGate := ""
	if issueUnreadable {
		briefGate = "issue-unreadable"
	} else if jobMissing {
		briefGate = "job-missing"
	}
	if docName := archiveBriefing(b.repo, b.runs, run, req.Node, req.Phase, brief, briefCp, jobText, briefingNote353(briefGate)); docName != "" {
		if briefGate != "" {
			b.logf("briefing 输入面侧车写入（run=%d node=%s doc=%s gate=%s——被拦截会话输入留痕 #353）", run.Run, req.Node, docName, briefGate)
		} else {
			b.logf("briefing 输入面侧车写入（run=%d node=%s doc=%s #353）", run.Run, req.Node, docName)
		}
	}
	// #174 no-op 显式化：作业定义整体缺席（ServiceDesc 不可读 / spec.ops 无该 op 的 job
	// 声明）时不再派发空作业会话静默跑完谎称 converged——启动投影显式翻 failed（缺口
	// 可见），run 保持挂起等待作业声明补齐或人工终止，零无作业会话出站。
	// #281 根因①：issue 原文不可读=不派发占位稿会话（先于作业缺席闸——缺口原因更前置）。
	// #299：闸后不派会话=完成回执永不到达——run 挂在 service 相位只剩 sweep 超时兜底
	// （27310/27322/27333 三连实证：拦截→无回执→20min stale 重试也拦截→30min 挂起超时）。
	// 守卫拦截是确定性缺席非瞬时故障，立即落失败终态（FailServiceSpawn：status=failed +
	// 通知父 join）——缺口形态显式在案，下一批链 issue 可读后自然重开，父流程不再空等超时。
	if issueUnreadable {
		rec := b.spawns.Dispatch(req)
		if rec.Seq == 0 {
			return // 单飞命中（在途启动已在账——不重复出站）
		}
		b.spawns.MarkCompleted(rec.Run, rec.Node, workflow.SpawnFailed)
		reason := fmt.Sprintf("service 无可读 issue 原文（%s#%d 三路全空：%s）——不派发占位稿会话，失败终态",
			issueUnreadableRepo, issueUnreadableNum, strings.Join(issueUnreadableWhys, "；"))
		if b.runs != nil && b.runs.FailServiceSpawn(rec.Run, rec.Phase, rec.Node, reason, "failureEdge=issue-unreadable involved="+run.Involved) {
			b.logf("issue 不可读闸→run 失败终态（run=%d node=%s）——父 join 按失败计，不空等 30min 超时（#299）", rec.Run, rec.Node)
		}
		b.logf("service 无可读 issue 原文（service=%s op=%s involved=%s）——不派发占位稿会话，启动投影显式 failed", rec.Service, rec.Op, run.Involved)
		return
	}
	if jobMissing && b.repo != nil {
		rec := b.spawns.Dispatch(req)
		if rec.Seq == 0 {
			return // 单飞命中（在途启动已在账——不重复出站）
		}
		b.spawns.MarkCompleted(rec.Run, rec.Node, workflow.SpawnFailed)
		reason := fmt.Sprintf("service 无作业定义（service=%s op=%s）——不派发空作业会话，失败终态", rec.Service, rec.Op)
		if b.runs != nil && b.runs.FailServiceSpawn(rec.Run, rec.Phase, rec.Node, reason, "failureEdge=job-missing service="+rec.Service+" op="+rec.Op) {
			b.logf("作业缺席闸→run 失败终态（run=%d node=%s）——父 join 按失败计，不空等 30min 超时（#299）", rec.Run, rec.Node)
		}
		b.logf("service 无作业定义（service=%s op=%s）——不派发空作业会话，启动投影显式 failed", rec.Service, rec.Op)
		return
	}
	go func() {
		// #247 端口漂移活性校验：探测先行——addr 指向已关闭端口时**不落 spawned 空壳**，
		// 直接落一条 spawn-error（failureEdge=spawn-unreachable）+ Escalate；连续 2 次
		// spawn-error 由 reportSpawnError 直接翻 run 失败终态（理由带端口，父 join 不空等
		// 20min 超时）。探测通过才落 spawned 并出站；HTTP 仍失败（宿主 5xx/超时）继续既有
		// 15s/45s 退避自愈，终败同样落 spawn-error（failureEdge=spawn-http-error）。
		if _, perr := b.probeBridge(); perr != nil {
			rec := b.spawns.RecordSpawnError(workflow.ServiceSpawnRecord{
				Run: req.Run, Workflow: req.Workflow, Node: req.Node, Phase: req.Phase,
				Service: req.Service, Op: req.Op, Agent: req.Agent, Role: req.Role,
				Context: req.Context, Status: workflow.SpawnError,
				FailureEdge: "spawn-unreachable", Error: perr.Error(), At: req.At,
			})
			if rec.Seq == 0 {
				return // 真实在途优先（单飞命中——不叠加假失败行）
			}
			b.afterSpawnFailure(rec, "spawn-unreachable", perr.Error())
			return
		}
		rec := b.spawns.Dispatch(req)
		if rec.Seq == 0 {
			return // 单飞命中（在途启动已在账——不重复出站）
		}
		payload["spawnSeq"] = rec.Seq
		body, err := json.Marshal(payload)
		if err != nil {
			return
		}
		var ack struct {
			Status    string `json:"status"`
			PID       int64  `json:"pid"`
			SessionID string `json:"sessionId"`
			LogPath   string `json:"logPath"`
		}
		accepted := false
		lastErr := ""
		for attempt, backoff := range []time.Duration{0, 15 * time.Second, 45 * time.Second} {
			if backoff > 0 {
				time.Sleep(backoff)
			}
			if _, perr := b.probeBridge(); perr != nil {
				b.reportSpawnError(rec, "spawn-unreachable", fmt.Sprintf("attempt=%d/3 %v", attempt+1, perr))
				return
			}
			b.mu.Lock()
			url := b.url
			b.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
			if err != nil {
				cancel()
				b.logf("service 桥请求构建失败: %v", err)
				return
			}
			httpReq.Header.Set("Content-Type", "application/json")
			resp, err := b.hc.Do(httpReq)
			if err != nil {
				cancel()
				lastErr = err.Error()
				b.logf("service 桥调用失败（workflow=%s run=%d node=%s attempt=%d/3）: %v", rec.Workflow, rec.Run, rec.Node, attempt+1, err)
				continue
			}
			if resp.StatusCode >= 300 {
				resp.Body.Close()
				cancel()
				lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
				b.logf("service 桥拒绝（workflow=%s run=%d node=%s status=%d attempt=%d/3）", rec.Workflow, rec.Run, rec.Node, resp.StatusCode, attempt+1)
				continue
			}
			_ = json.NewDecoder(resp.Body).Decode(&ack)
			resp.Body.Close()
			cancel()
			accepted = true
			break
		}
		if !accepted {
			if lastErr == "" {
				lastErr = "3 次退避尽（无 HTTP 响应）"
			}
			b.reportSpawnError(rec, "spawn-http-error", lastErr)
			return
		}
		sess := strings.TrimSpace(ack.SessionID)
		if sess == "" && ack.PID > 0 {
			sess = fmt.Sprintf("pid:%d", ack.PID)
		}
		// #148 回执到手即回填投影（锚 + 宿主日志路径）——锚缺席但日志路径在场也入库，
		// 抽屉据此示「会话锚缺席（宿主日志 <path>）」诚实缺口。
		logPath := serviceLogPath(rec, ack.LogPath)
		b.spawns.AttachSessionMeta(rec.Seq, sess, logPath)
		// #148 spawn 即登记：回执锚向活性账登记一次心跳——执行期 corectl sessions 可见、
		// watchdog/resume 与前端抽屉读同一锚。真实会话锚（session-*）按原词登记；pid 降级
		// 锚（pid:<n>）亦登记（降级形态显式带「pid 锚降级」——执行中 service 会话全程可见
		// 口径优先，锚形态即诚实降级自证）；登记失败只 stderr 注记
		// 锚缺口由日志路径兜底。
		if b.registerSession != nil && sess != "" {
			low := strings.ToLower(sess)
			degraded := !(strings.HasPrefix(low, "session-") || strings.HasPrefix(low, "session_"))
			{
				phase := "service-spawn"
				action := fmt.Sprintf("service session 启动 run=%d node=%s workflow=%s service=%s op=%s", rec.Run, rec.Node, rec.Workflow, rec.Service, rec.Op)
				if degraded {
					phase = "service-spawn(pid 锚降级)"
					action = "service session 启动（pid 锚降级——宿主未回 sessionId）" + action
				}
				anchor := sessionAnchor{
					SessionID:  sess,
					Phase:      phase,
					LastAction: action,
					TaskName:   rec.Node,
				}
				if err := b.registerSession(anchor); err != nil {
					b.logf("service 桥会话锚登记失败（workflow=%s run=%d node=%s session=%s 宿主日志=%s）: %v",
						rec.Workflow, rec.Run, rec.Node, sess, logPath, err)
				}
			}
		}
		// #392 spawn 即登记：受理回执即向文档库 upsert ServiceInstance（scope=ServiceDesc
		// 声明 scope，fieldManager=spawn-bridge，lastHeartbeat 续命）——声明系统有真实运行面
		// 时实例自动出现，attention「还没有实例」不再靠手工 backfill。
		b.noteInstance(rec, sess)
		b.logf("service 桥已受理（workflow=%s run=%d node=%s service=%s op=%s agent=%s status=%s session=%s log=%s）",
			rec.Workflow, rec.Run, rec.Node, rec.Service, rec.Op, rec.Agent, ack.Status, sess, logPath)
	}()
}

// RetireStaleServiceSpawn 实现 workflow.ServiceSpawnRetirer（#126）：service 挂起超时重试
// 派发前引擎调本面把旧死会话投影翻 stale 收口，解除单飞锁——随后的 SpawnFromRun 才真正
// 落新投影（新 seq/新 pid 锚），杜绝「retry 只留痕不重启动」的中间态。委托 ServiceSpawnLog。
// SetMaxInflight 装配层注入在途上限（scheme runtime.spawnBridges.serviceSpawn.maxInflight）。
func (b *serviceSpawnBridge) SetMaxInflight(n int) { b.maxInflight = n }

// inflightSpawnCurrentWindow 在途计数的时间窗（超窗的 spawned 记录=幽灵账——会话已死
// 但收口通路没跑到（人工 kill/外路失败）；30min=service 挂起超时同窗，超窗必已被
// 阈值闸收口/重试，不该再占并发额度）。
const inflightSpawnWindow = 30 * time.Minute

// inflightSpawned 当前在途 spawned 会话数（启动投影活账——完成/失败即出账；
// 只数窗口内的活账——幽灵记录不计入，否则限流被死账顶死、队列永不放行
// 2026-12-10 产线实证：28 条幽灵 spawned 把上限 4 顶满，仅 1 会话实际运行）。
func (b *serviceSpawnBridge) inflightSpawned() int {
	n := 0
	cutoff := time.Now().Add(-inflightSpawnWindow)
	for i := range b.spawns.State().Records {
		r := b.spawns.State().Records[i]
		if r.Status == workflow.SpawnSpawned && r.At.After(cutoff) {
			n++
		}
	}
	return n
}

func (b *serviceSpawnBridge) RetireStaleServiceSpawn(run int64, node string) bool {
	return b.spawns.RetireStaleServiceSpawn(run, node)
}

// landContextSnapshot issue #201 透明面板：service 派发的上下文快照落 run（零翻转——
// runs 缺席/快照 sink 未注入/环未命中=不入库，读侧显式注记旧代 run ）。
func (b *serviceSpawnBridge) landContextSnapshot(run workflow.RunRecord, node workflow.NodeView, cp map[string]any) {
	if b.runs == nil || cp == nil {
		return
	}
	sink, ok := any(b.runs).(workflow.LLMSnapshotSink)
	if !ok {
		return
	}
	// refs=本次派发装配命中的检索锚（chunks/concepts/rules/designDocs——kind/name 形态）。
	var refs []string
	for _, key := range []string{"chunks", "concepts", "rules", "designDocs"} {
		rows, _ := cp[key].([]contextidx.ChunkRef)
		for _, c := range rows {
			if c.Kind != "" || c.Name != "" {
				refs = append(refs, c.Kind+"/"+c.Name)
			}
		}
	}
	for _, r := range append(append([]string{}, node.GlobalRuleRefs...), node.RuleRefs...) {
		if s := strings.TrimSpace(r); s != "" {
			refs = append(refs, s)
		}
	}
	sink.AttachLLMSnapshot(run.Run, workflow.NewLLMSnapshot(
		node.Name, node.Phase, node.Op, "service-context", "", "", "", "", cp, refs))
}

// ServiceSignal 实现 workflow.ServiceSignalSink（完成信号面——hub 锁内转发，非阻塞契约）：
// 定位该锚最新 service 挂起 run → 在途启动投影翻终态形态 → completed 才转交 RunLog 续行
// （failed=run 保持挂起缺口可见）；重复信号/无匹配 run=noop 幂等。
func (b *serviceSpawnBridge) ServiceSignal(rec workflow.TriggerRecord) {
	if b.runs == nil {
		return // 装配序防御（runs 注入前事件不到达——订阅主干晚于装配）
	}
	b.mu.Lock()
	b.receipts.Received++
	b.mu.Unlock()
	// #337 回执链根因修补：与 RunLog.ServiceSignal 对齐——involved 非 Workflow 锚
	// （如子流程回传 Repository/<repo>#<N>）但带 TargetRun>0 时允许按定向 run 匹配，
	// 不再在桥侧静默 return 吞掉回执；既无 Workflow 锚又无 TargetRun 才拒收并显式留痕+计数。
	name, hasAnchor := workflow.InvolvedWorkflowRef(rec.Involved)
	if !hasAnchor && rec.TargetRun <= 0 {
		b.mu.Lock()
		b.receipts.DroppedNoAnchor++
		b.mu.Unlock()
		b.logf("service 桥完成信号缺寻径锚（involved=%q targetRun=%d——非 Workflow 锚且无定向 run，noop）", rec.Involved, rec.TargetRun)
		return
	}
	st := b.runs.State()
	runN, node := int64(0), ""
	var target workflow.RunRecord
	for i := len(st.Runs) - 1; i >= 0; i-- {
		r := st.Runs[i]
		if rec.TargetRun > 0 && r.Run != rec.TargetRun {
			continue
		}
		if hasAnchor && r.Workflow != name {
			continue
		}
		if r.Status != workflow.RunSuspended || r.SuspendWhy != workflow.SuspendService {
			continue
		}
		if r.Consumed(rec) {
			return
		}
		runN, target = r.Run, r
		if name == "" {
			name = r.Workflow
		}
		// 节点名按落点相位反查节点投影（spawn 记录键=node.Name 非相位词——
		// Executing≠developer-system；实际教训 2026-11-27：相位词直查 MarkCompleted 落空 noop）。
		node = r.Phase
		for _, nv := range r.Nodes {
			if nv.Phase == r.Phase && nv.Unit == schemelib.NodeUnitService {
				node = nv.Name
				break
			}
		}
		break
	}
	if runN == 0 {
		b.mu.Lock()
		b.receipts.DroppedNoRun++
		b.mu.Unlock()
		b.logf("service 桥完成信号无匹配 run（workflow=%s targetRun=%d involved=%s——非 service 挂起态或已续行，noop）", name, rec.TargetRun, rec.Involved)
		return
	}
	status := workflow.SpawnCompleted
	if rec.Level == "error" || rec.Level == "fatal" {
		status = workflow.SpawnFailed // 失败退出：run 保持挂起
	}
	spawnRec, sess, ok := b.spawns.MarkCompleted(runN, node, status)
	if !ok {
		b.mu.Lock()
		b.receipts.DroppedNoSpawn++
		b.mu.Unlock()
		b.logf("service 桥完成信号无在途启动（workflow=%s run=%d node=%s——重复信号或投影已挤出，noop）", name, runN, node)
		return
	}
	b.mu.Lock()
	b.receipts.Matched++
	b.mu.Unlock()
	// #392 完成信号命中亦续一拍实例心跳（会话完成=服务现实面仍有活动——lastHeartbeat/
	// lastRun 随行；失败/重复信号两路不喂，诚实反映活性）。
	b.noteInstance(spawnRec, sess)
	_ = spawnRec // 启动投影终态形态已在账（写穿透随 MarkCompleted）——续行锚=sess
	// #331：完成回执若带真实 dsh session-* 锚，升级降级 pid 锚（或补齐空锚），
	// 使 SessionLog、run.rawSessions 与 run.history 均锚定真实会话 id。
	if rsid := strings.TrimSpace(rec.SessionID); rsid != "" && (sess == "" || strings.HasPrefix(sess, "pid:")) {
		sess = rsid
	}
	// 解析服务名与 op，并先采集分支真实 commit（#333：写入 SessionLog 前入 run.relations.commits，
	// 确保 SessionLog spec.refs.commits 写入即带真实 commit 锚）。
	serviceName, nodeOp := "", ""
	for _, nv := range target.Nodes {
		if nv.Name == node {
			serviceName = nv.Service
			nodeOp = nv.Op
			break
		}
	}
	if repoNameOfRef(target.Involved) != "" && isDeveloperService(serviceName) && strings.TrimSpace(target.Involved) != "" {
		wbRec := rec
		wbRec.Involved = target.Involved
		b.wbRecordSessionWriteback(b.enrichSessionWriteback(wbRec, spawnRec, status), runN, sess)
		// #276 提取分支真实 commit（sha+message+files+URL）挂入 run.relations.commits。
		if repoName, issueNo := involvedRepoAndIssue(target.Involved); repoName != "" && issueNo != "" {
			if commits := collectBranchCommits(sessionDevRoot(), repoName, issueNo, ghOwnerOf(b.repo)); len(commits) > 0 {
				b.runs.RecordCommitsRollup(runN, commits) // #341 上卷 + #333 写入前入账
			}
		}
	}
	// #217 结构化改动账入库（会话回执三词→session_writeback；wbStore 缺席/零词=零翻转）。
	// 完成信号 involved=Workflow/global/<wf>（非源码仓锚）——回写 repo 键取 run 的触发锚
	// （Repository/<repo>#<n>），并把宿主未回传的三词从会话日志/git 真实面补齐；非
	// Repository 触发锚（部署/文档会话）或非 developer service（verify/deploy 会话）不落
	// 代码改动账（避免噪声账行挤占近 5 次改动位）。
	// #276/#331/#333 原始会话对话 raw 写入（不摘要不加工，无论完成或失败均保存，
	// 同步落 prompt/回复透明快照，并写入结构化 spec.refs/spec.status）。
	reply := b.archiveServiceSessionRawWithReceipt(target, spawnRec, sess, rec)
	if verificationBlocked(nodeOp, reply) {
		rec.Decision = "blocked"
	}
	if status == workflow.SpawnFailed {
		b.mu.Lock()
		b.receipts.FailedExit++
		b.mu.Unlock()
		b.logf("service 桥 session 失败退出（workflow=%s run=%d node=%s session=%s——run 保持挂起，缺口可见）", name, runN, node, sess)
		return
	}
	// issue #330 判据①：Executing 推进条件=真写码证据。bug 类（involved 锚到 issue）的
	// developer develop 会话回执完成但 run 关联 commit 仍为零（RecordCommits 未提取到分支
	// diff/commit）→ 不转交续行（30s 空翻 Verifying 的病灶口）：run 保持 service 挂起，
	// history 落 exec-evidence-gap 行（[zero-commit-gap] 形态随轨迹可见），由 #79/#299
	// service 挂起超时闸兜底（自动重试新会话→再挂则失败终态，父 join 如实计）。
	if status == workflow.SpawnCompleted && isDeveloperService(serviceName) && nodeOp == "develop" {
		if repoName, issueNo := involvedRepoAndIssue(target.Involved); repoName != "" && issueNo != "" && !b.runs.HasCommits(runN) {
			// 2026-12-17 类型化交接物（用户裁定——workflow/handoff.go）：零 diff 不再一刀切拒收。
			// verify-only（零改动重验，附核对证据）/defer-confirm（附依据）=合法零改动放行续行
			// （后续 merge-results/zerocommit330 按无 commit 链判 defer）；code-change（含缺省
			// 无标记）零 commit = 拒收 + 返工规则入账（重派 briefing 注入——重新给出 commit 地址）。
			h, found := workflow.ParseHandoff(reply)
			if found {
				ok, why := workflow.ValidateHandoff(h, false)
				if ok {
					b.mu.Lock()
					b.receipts.ZeroCommitGap++
					b.mu.Unlock()
					b.runs.AppendHistory(runN, "exec-evidence-gap",
						fmt.Sprintf("[handoff:%s] 零改动交接物验收通过（证据 %d 条）——放行续行（类型化交接物契约）", h.Type, len(h.Evidence)))
					b.logf("developer 会话零改动交接物验收通过（run=%d type=%s evidence=%d）——放行续行", runN, h.Type, len(h.Evidence))
					b.runs.ServiceSignal(rec, sess)
					return
				}
				b.logf("developer 会话交接物验收不通过（run=%d type=%s why=%s）——按 zero-commit-gap 拒收", runN, h.Type, why)
			}
			b.mu.Lock()
			b.receipts.ZeroCommitGap++
			b.mu.Unlock()
			note := fmt.Sprintf("[zero-commit-gap] developer 会话回执无 diff/commit 产出证据（%s#%s 分支零提取）——Executing 不翻相位，保持挂起等真写码回执（issue #330 判据①；service 挂起超时闸兜底）", repoName, issueNo)
			if found {
				_, why := workflow.ValidateHandoff(h, false)
				note += "；交接物验收不通过：" + why
			}
			b.runs.AppendHistory(runN, "exec-evidence-gap", note)
			if b.memo != nil {
				b.memo.Set(runN, "reworkRule", workflow.ReworkRuleText(repoName, issueNo))
			}
			b.logf("developer 会话零 commit 证据（run=%d node=%s %s#%s session=%s）——不续行不翻相位，挂起等回执+返工规则已入账（issue #330 判据①）", runN, node, repoName, issueNo, sess)
			return
		}
	}
	b.runs.ServiceSignal(rec, sess) // 续行（携带会话锚——续行 history 行回填真实会话锚）
}

// serviceJobLookup ServiceDesc spec.ops[].job 作业文本解析（2026-11-28 用户裁决「都做到
// developer/deploy-system 的 agent」——作业定义在 ServiceDesc 层不在 workflow 节点层；节点只
// 声明 service+op）。未挂库/未命中/未声明 job=ok=false（诚实缺席——会话退化为通用形态）。
func serviceJobLookup(repo repository.Repository, service, op string) (string, bool) {
	job, _, ok := serviceJobLookupWithGates(repo, service, op)
	return job, ok
}

// serviceJobLookupWithGates 在 serviceJobLookup 的解析出口挂 #70/#72 闸声明机读校验：
// 返回 (job, 三闸缺口, ok)。解析改用与 dev_gate_lint.go 同源的逐文档投影——frontmatter
// 多文档 + 块标量 job 现在可读（历史 flow-map 嵌块标量的在册载体已修为块序列规范形态）；
// 解析失败=ok=false 并回传显式缺口（不静默吞掉），lint 缺口不翻转派发行为只做可见留痕。
func serviceJobLookupWithGates(repo repository.Repository, service, op string) (string, []string, bool) {
	if repo == nil || service == "" || op == "" {
		return "", nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objs, err := repo.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		return "", nil, false
	}
	var raw []byte
	for _, o := range objs {
		if o.Name == service {
			raw = o.Content
			if o.Scope == "global" {
				break // global 同名优先（serviceAgentLookup 同款确定性投影）
			}
		}
	}
	if raw == nil {
		return "", nil, false
	}
	doc, err := decodeDeveloperServiceDesc(raw)
	if err != nil {
		return "", []string{"service-desc-parse: ServiceDesc 不可机读（三闸无法验）: " + err.Error()}, false
	}
	for _, o := range doc.Spec.Ops {
		if o.Op == op && strings.TrimSpace(o.Job) != "" {
			return o.Job, LintDeveloperJob(service, op, o.Job), true
		}
	}
	return "", nil, false
}

// contextText 装配器检索文本（#216：contextPassing 字段名之外补 planItem 面形态/标题/
// 聚类标签——同面簇只检索一次同面规则文档；标签缺失=如实空词）。
func (b *serviceSpawnBridge) contextText(run workflow.RunRecord, fields []string) string {
	var parts []string
	parts = append(parts, fields...)
	if b.memo != nil {
		if m := b.memo.GetMap(run.Run, "planItem"); m != nil {
			for _, k := range []string{"surface", "clusterTag", "title", "reason"} {
				if s, _ := m[k].(string); strings.TrimSpace(s) != "" {
					parts = append(parts, s)
				}
			}
		}
	}
	return strings.Join(parts, " ")
}

// briefing 会话输入实体组装（E3 context 实体传递——contextPassing 声明字段的真内容）：
// identity=品牌自我认知首行（#60：你是 Fio——friddle-self-recursive-agent 的系统 agent，
// 被问及身份时按品牌名+全称回答；唯一源 internal/brand.Self）；planItem=子 run 计划项
// （fanout 桥 ChildStarted 绑定）；judge=父 run 研判结论；issue=involved issue 形态的原文
// （title+body——会话知道要修什么，不编造）。identity 恒在场；业务字段全空=只带 identity。
func (b *serviceSpawnBridge) briefing(run workflow.RunRecord) map[string]any {
	brief := map[string]any{"identity": brand.Self}
	if item := nodeExecutePlanItem(run, b.memo); len(item) > 0 {
		brief["planItem"] = item
	}
	// 类型化交接物契约（2026-12-17 用户裁定——workflow/handoff.go）：developer develop 会话
	// 注入契约文本；有打回史（exec-evidence-gap）追加返工规则（重新给出 commit 地址）。
	if b.runs != nil {
		for _, cur := range b.runs.State().Runs {
			if cur.Run != run.Run {
				continue
			}
			for i := len(cur.History) - 1; i >= 0; i-- {
				if cur.History[i].On == "exec-evidence-gap" {
					brief["reworkRule"] = workflow.ReworkRuleText("", "")
					break
				}
			}
			break
		}
	}
	defer func() {
		keys := make([]string, 0, len(brief))
		for k := range brief {
			keys = append(keys, k)
		}
		pi, _ := brief["planItem"].(map[string]any)
		piv, _ := pi["involved"].(string)
		if b.logf != nil {
			b.logf("briefing 装配 run=%d involved=%q planItem.involved=%q keys=%v", run.Run, run.Involved, piv, keys)
		}
	}()
	if b.memo != nil {
		if run.ParentRun > 0 {
			if s := b.memo.GetString(run.ParentRun, "planSummary"); s != "" {
				brief["judge"] = s
			}
		}
		// #291 根因③读侧：NestedChildStarted 已把父流程 judge 结论透传回填到本 run 账
		// （嵌套 ref:* 隔层链 ParentRun 直读不命中）——本 run 账直读兜底，judge 键不再缺席。
		if _, ok := brief["judge"]; !ok {
			if s := b.memo.GetString(run.Run, "planSummary"); s != "" {
				brief["judge"] = s
			}
		}
		if s := b.memo.GetString(run.Run, "mergeSummary"); s != "" {
			brief["merge"] = s
		}
		// #363 收割点 checkpoint 稿随 briefing 进重派会话：从已完成处续跑，不从头重写。
		// 草稿由引擎在 service 超时/探活判死时按真实轨迹写账，缺席=首次派发零翻转。
		if cp := b.memo.GetMap(run.Run, "serviceCheckpoint"); cp != nil {
			brief["checkpoint"] = cp
			if text := workflow.CheckpointBriefText(cp); text != "" {
				brief["checkpointNote"] = text
			}
		}
	}
	// #363 会话预算档随 briefing（与引擎超时闸同一分档读面）——会话知道自己是大件档 120m
	// 还是缺省档 60m，可在预算内安排 checkpoint 灰度；读面缺席=不编造。
	if b.runs != nil {
		if budget, ok := b.runs.ServiceBudgetOfRun(run); ok && budget.Timeout > 0 {
			brief["serviceBudget"] = map[string]any{"tier": budget.Tier, "timeout": budget.Timeout.String()}
		}
	}
	if repo, num, hit := involvedRepoIssue(run.Involved); hit && num > 0 {
		if subj := ghIssueText(b.repo, repo, num); subj != "" {
			brief["issue"] = subj
		}
	}
	// 2026-12-05：嵌套引用子 run 的 involved=Workflow 形态（无 Repository 锚）——issue 原文
	// 从 planItem.involved 回补（NestedChildStarted 绑定的计划项带真实 Repository/<repo>#<n>）。
	if _, ok := brief["issue"]; !ok && b.memo != nil {
		if m := b.memo.GetMap(run.Run, "planItem"); m != nil {
			if inv, _ := m["involved"].(string); inv != "" {
				if r2, n2, h2 := involvedRepoIssue(inv); h2 && n2 > 0 {
					if subj := ghIssueText(b.repo, r2, n2); subj != "" {
						brief["issue"] = subj
					}
				}
			}
		}
	}
	// #291 根因②：planItem 锚是 Proposal/Workflow 形态时（involvedRepoIssue 解析
	// `<repo>#<int>` 必然失败——brief["issue"] 恒缺席，会话不知道要修什么→诚实 blocked
	// 空运行），经 repository 读该对象 spec（title/summary/goal/background/acceptance）
	// 内联进 brief["issue"]——会话拿到「锚对象原文」等价输入。取不到（对象缺席/不可
	// 机读）=诚实缺席留空不编造（#174 同语义）。
	if _, ok := brief["issue"]; !ok {
		for _, cand := range []string{run.Involved, func() string {
			if b.memo == nil {
				return ""
			}
			if m := b.memo.GetMap(run.Run, "planItem"); m != nil {
				iv, _ := m["involved"].(string)
				return iv
			}
			return ""
		}()} {
			if subj := objectSpecBrief(b.repo, cand); subj != "" {
				brief["issue"] = subj
				break
			}
		}
	}
	// verify-retry 治理：卡 Verify 判定随 findings 明细进 briefing——重修会话知道「修什么」
	// （rule/file:line/message 逐条；只有计数没有明细=修复会话盲修→同一集合死循环）。
	if v := run.Verify; v != nil && len(v.Findings) > 0 {
		if lines := v.FindingLines(8); len(lines) > 0 {
			brief["verifyFindings"] = lines
		}
	}
	// #216 面聚类：同簇全部 issue 原文随 briefing——单会话顺序修全部簇员（逐 issue 独立
	// worktree/branch/commit/回帖，一项失败不拖其余；头 issue 已在 brief.issue）。
	// cluster 形态=含簇头在内的全部成员（兼容早期只列其余成员的载荷——簇头去重补齐）。
	if b.memo != nil {
		if m := b.memo.GetMap(run.Run, "planItem"); m != nil {
			if members, tag := clusterBriefMembers(m, b.repo); len(members) > 0 {
				if len(members) > 1 {
					directive := clusterDirective(len(members))
					brief["clusterIssues"] = members
					brief["clusterDirective"] = directive
					// planItem 载荷自身也带簇员原文与指令（contextPassing=planItem 的宿主
					// 会话只读该字段——不依赖顶层 briefing 附加键也能逐 issue 顺序修）。
					m["clusterIssues"] = members
					m["clusterDirective"] = directive
				}
				if tag != "" {
					brief["clusterTag"] = tag
					m["clusterTag"] = tag
				}
			}
		}
	}
	return brief
}

// clusterBriefIssue 簇员 issue 原文（briefing.clusterIssues 形态——会话逐 issue 修的输入）。
type clusterBriefIssue struct {
	Key      string `json:"key"`
	Repo     string `json:"repo"`
	Number   int64  `json:"number"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Involved string `json:"involved,omitempty"`
}

// clusterBriefMembers planItem.cluster → 簇员原文（含簇头；形态归一由 planClusterMembers
// 单点）。tag=clusterTag/surface 面形态（装配器检索同面规则文档一次）。
func clusterBriefMembers(plan map[string]any, src repository.Repository) ([]clusterBriefIssue, string) {
	members := planClusterMembers(plan)
	if len(members) == 0 {
		return nil, planClusterTag(plan)
	}
	tag := planClusterTag(plan)
	baseInvolved, _ := plan["involved"].(string)
	baseRepo, _, _ := involvedRepoIssue(baseInvolved)
	if baseRepo == "" && len(members) > 0 {
		baseRepo, _, _ = involvedRepoIssue(members[0].Involved)
	}
	out := make([]clusterBriefIssue, 0, len(members))
	for _, m := range members {
		repo, num, hit := involvedRepoIssue(m.Involved)
		if !hit || num <= 0 {
			// 簇员 involved 缺席：按簇头 repo + 簇员 issue 号定位（原文仍随 briefing）。
			num = issueNumberOf(m.Key)
			repo = baseRepo
		}
		c := clusterBriefIssue{Key: m.Key, Title: m.Title, Involved: m.Involved, Repo: repo, Number: num}
		if repo != "" && num > 0 {
			if txt := ghIssueText(src, repo, num); txt != "" {
				c.Title, c.Body = splitIssueText(txt)
			}
		}
		out = append(out, c)
	}
	return out, tag
}

// splitIssueText ghIssueText "#<n> <title>\n<body>" → title/body（body 截断不破载荷）。
func splitIssueText(txt string) (string, string) {
	txt = strings.TrimSpace(txt)
	title, body := txt, ""
	if i := strings.IndexByte(txt, '\n'); i >= 0 {
		title, body = strings.TrimSpace(txt[:i]), strings.TrimSpace(txt[i+1:])
	}
	if i := strings.IndexByte(title, ' '); i >= 0 && strings.HasPrefix(title, "#") {
		title = strings.TrimSpace(title[i+1:])
	}
	return title, clipRunes(body, 4000)
}

// clipRunes 按 rune 截断（簇员正文上限——不切坏 UTF-8）。
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// verifyBranch #197 verify 相位面判别投影（载荷形态——verify/acceptance 节点启动时随载荷）：
// surface=ui → VLM 分支（executor=dsh / workflow ref=verify-vlm-frontend / 检查单=rule_ux.md
// R-UX-3/4/11/12 + 本次 issue 验收条款 / acceptanceDoc trace 声明 verifies=<原 issue>）；
// 其余面→nil。
func (b *serviceSpawnBridge) verifyBranch(run workflow.RunRecord) map[string]any {
	node, ok := workflow.ServiceNodeOf(run.Nodes, run.Phase)
	if !ok {
		return nil
	}
	op := strings.ToLower(strings.TrimSpace(node.Op))
	if op != "acceptance" && op != "verify" && op != "audit" && op != "develop" {
		return nil // 非 verify 族节点零作用（面判别只路由验收相位）
	}
	surface := ""
	issueRef := ""
	if b.memo != nil {
		if m := b.memo.GetMap(run.Run, "planItem"); m != nil {
			if s, _ := m["surface"].(string); strings.TrimSpace(s) != "" {
				surface = s
			}
			if s, _ := m["involved"].(string); strings.TrimSpace(s) != "" {
				issueRef = s
			}
		}
	}
	if strings.TrimSpace(surface) == "" {
		if s, n, hit := involvedRepoIssue(run.Involved); hit && n > 0 {
			issueRef = run.Involved
			surface = workflow.SurfaceOf(ghIssueText(b.repo, s, n))
		} else {
			surface = workflow.SurfaceOf(run.Involved)
		}
	}
	br := workflow.SelectVerifyBranch(surface, issueRef)
	if br.Kind != "vlm" {
		return nil // engine/docs=code 分支——零键零翻转
	}
	return map[string]any{
		"surface":      br.Surface,
		"kind":         br.Kind,
		"executor":     br.Executor,
		"workflowRef":  br.WorkflowRef,
		"checklistRef": br.ChecklistRef,
		"checklist":    br.Checklist,
		"onFail":       br.OnFail,
		"acceptanceDoc": map[string]any{
			schemelib.EnvelopeFieldKind: schemelib.KindAcceptanceDoc,
			"scope":                     "global",
			"name":                      fmt.Sprintf("acceptance-run%d", run.Run),
			"trace":                     workflow.AcceptanceTraceFor(br, issueRef, ""),
		},
	}
}

// ghAPIBase GitHub REST 基址（测试可覆写指向 httptest——生产恒官方端点）。
var ghAPIBase = "https://api.github.com"

// ghTokenResolver #329 GH 凭据面（装配层经 SetGHTokenResolver 注入 secretRef → secrets-db
// 解析；零注入=env 降级兼容期——旧测试/裸跑零改造）。token 值内存持有，不落日志/信封。
var ghTokenResolver = ghcred.Resolver{}

// SetGHTokenResolver 装配层注入 GH 凭据解析器（main.go 构建 secStore 后调用一次）。
func SetGHTokenResolver(r ghcred.Resolver) { ghTokenResolver = r }

// ghIssueText GitHub REST 拉 issue 原文（title+body——approvaldiff.judge.go readSubject 的
// cored 侧同源形；org 前缀由 ConnectorOps/global/connectops-gh config.owner 补全，零硬编码；
// 10s 超时；GH_TOKEN 在场带认证头）。失败=空串诚实缺席。
// #321：锚 repo 词是 workflow 名（timer 驱动父 run involved 末段）时直读必 404——
// 回退按 Workflow 声明 issue-list 节点 params.repo 重读（declIssueRepoOf）；仍失败=空串。
func ghIssueText(src repository.Repository, repo string, number int64) string {
	text, _ := issueBodyRead(src, repo, number)
	return text
}

// issueBodyRead #321 主读路（gh 直读）：REST 拉 issue 原文，失败带**原因词**（不再是哑空串
// ——三路全空排障要先知道每路各死于什么）。锚 repo 词缺 owner 前缀时由 connectops-gh
// config.owner 补全；直读失败且锚词恰是 workflow 名时按该 workflow 声明 issue-list
// params.repo 回退重读（#321 根因兜底）。返回 text 非空=成功（reason 为空）。
func issueBodyRead(src repository.Repository, repo string, number int64) (text, reason string) {
	if repo == "" || number <= 0 {
		return "", "锚词不可解析（repo 空或 issue 号非法）"
	}
	first, firstReason := ghIssueTextOnce(src, repo, number)
	if first != "" {
		return first, ""
	}
	if !strings.Contains(firstReason, "HTTP 404") {
		return "", "repo=" + repo + ": " + firstReason
	}
	// 锚词 404——大概率是 workflow 名谎称 repo 词（#321）：按声明 params.repo 回退重读。
	if decl, ok := declIssueRepoOf(src, repo); ok && decl != "" && decl != repo {
		text2, r2 := ghIssueTextOnce(src, decl, number)
		if text2 != "" {
			return text2, ""
		}
		return "", fmt.Sprintf("repo=%s: %s；声明仓 %s 回退: %s", repo, firstReason, decl, r2)
	}
	return "", "repo=" + repo + ": " + firstReason
}

// ghIssueTextOnce 单次 REST 直读（零回退）。reason 逐原因：owner 缺席/网络错/HTTP 状态码
// /token 缺席（403/401 时显式注记）/响应不可解析。
func ghIssueTextOnce(src repository.Repository, repo string, number int64) (text, reason string) {
	if !strings.Contains(repo, "/") {
		if owner := ghOwnerOf(src); owner != "" {
			repo = owner + "/" + repo
		} else {
			return "", "owner 缺席（ConnectorOps/global/connectops-gh config.owner 不可读，repo 词=" + repo + " 无法补全 org 前缀）"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/issues/%d", ghAPIBase, repo, number), nil)
	if err != nil {
		return "", "请求构建失败: " + err.Error()
	}
	// #329：凭据面统一走 secretRef → secrets-db 解析（env 仅降级后备）；token 内存持有不落日志。
	tok, credNote, credErr := ghTokenResolver.Token()
	if credErr != nil {
		return "", "GH 凭据解析失败（" + credErr.Error() + "——显式失败不静默）"
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", "网络错误（" + err.Error() + "——直连/DNS/代理面）"
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		note := ""
		switch {
		case resp.StatusCode == http.StatusNotFound:
			note = "（repo/issue 号在 GitHub 不存在——锚 repo 词疑似 workflow 名，#321 形态）"
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			note = "（" + credNote + "——token 失效/越权/限频）"
		}
		return "", fmt.Sprintf("HTTP %d%s", resp.StatusCode, note)
	}
	var d struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return "", "响应不可解析: " + err.Error()
	}
	return fmt.Sprintf("#%d %s\n%s", number, d.Title, d.Body), ""
}

// declIssueRepoOf #321 回退仓解析：读 Workflow/global/<name> 声明首个 issue-list 节点的
// params.repo（与 approvaldiff.issueRepoCandidates 同源口径）。声明缺席/不可机读=ok=false。
func declIssueRepoOf(src repository.Repository, name string) (string, bool) {
	if src == nil || name == "" {
		return "", false
	}
	o, err := src.Get(context.Background(), schemelib.KindWorkflow, "global", name)
	if err != nil || o == nil {
		return "", false
	}
	ds := workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return o.Content, true }}
	for _, n := range ds.ResolveSpec(name).Nodes {
		if n.Op != "issue-list" {
			continue
		}
		if raw, ok := n.Params["repo"]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s), true
			}
		}
	}
	return "", false
}

// issueUnreadableReasons #321 三路失败原因上报（gate 只说全空的排障成本收敛）：
// 逐路给原因词——gh 直读（run.Involved 锚）、planItem 回补、对象 spec 内联。
// 每路形态 "路名=原因"；路可读（不该被调到这里）/形态不适用也如实注记。
func issueUnreadableReasons(src repository.Repository, run workflow.RunRecord, memo *workflow.RunMemo) []string {
	out := []string{}
	if r, n, hit := involvedRepoIssue(run.Involved); hit && n > 0 {
		if _, reason := issueBodyRead(src, r, n); reason != "" {
			out = append(out, "gh直读="+reason)
		} else {
			out = append(out, "gh直读=可读（与闸判定矛盾——复查 briefing 组装）")
		}
	} else {
		out = append(out, "gh直读=involved 非 issue 形态不适用")
	}
	planInvolved := ""
	if memo != nil {
		if m := memo.GetMap(run.Run, "planItem"); m != nil {
			planInvolved, _ = m["involved"].(string)
		}
	}
	if r, n, hit := involvedRepoIssue(planInvolved); hit && n > 0 {
		if _, reason := issueBodyRead(src, r, n); reason != "" {
			out = append(out, "planItem回补="+reason)
		} else {
			out = append(out, "planItem回补=可读（与闸判定矛盾——复查 briefing 组装）")
		}
	} else {
		out = append(out, "planItem回补=锚非 issue 形态不适用（involved="+planInvolved+"）")
	}
	if objectSpecBrief(src, run.Involved) != "" || objectSpecBrief(src, planInvolved) != "" {
		out = append(out, "对象spec内联=可读（与闸判定矛盾——复查 briefing 组装）")
	} else if kind, _, _, ok := splitObjectKey(run.Involved); ok && (kind == schemelib.KindProposal || kind == schemelib.KindWorkflow) {
		out = append(out, "对象spec内联=对象缺席/不可机读（"+run.Involved+"）")
	} else {
		out = append(out, "对象spec内联=锚形态非 Proposal/Workflow 不适用")
	}
	return out
}

// objectSpecBrief #291 根因②：Proposal/Workflow 形态锚的对象 spec 内联读面——involvedRepoIssue
// 只认 `<repo>#<int>` 形态，Proposal/<scope>/<name> 与 Workflow/<scope>/<name> 锚的 run 在
// briefing.issue 上恒缺席（会话诚实 blocked 空运行，111/114 会话根因之一）。本函数从 repository
// 读对象 spec 的 title/summary/goal/background/acceptance 字段拼人话原文；只认这两类形态
// 对象缺席/不可机读/字段全空=空串（诚实缺席
// 不编造——#174 同语义）。
func objectSpecBrief(repo repository.Repository, involved string) string {
	if repo == nil {
		return ""
	}
	kind, scope, name, ok := splitObjectKey(involved)
	if !ok || (kind != schemelib.KindProposal && kind != schemelib.KindWorkflow) {
		return "" // 非 Proposal/Workflow 形态=不读
	}
	o, err := repo.Get(context.Background(), kind, scope, name)
	if err != nil || o == nil {
		return ""
	}
	var d struct {
		Spec struct {
			Title      string `yaml:"title"`
			Summary    string `yaml:"summary"`
			Goal       string `yaml:"goal"`
			Background string `yaml:"background"`
			Acceptance string `yaml:"acceptance"`
		} `yaml:"spec"`
	}
	if yaml.Unmarshal(o.Content, &d) != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(kind + "/" + name)
	if t := strings.TrimSpace(d.Spec.Title); t != "" {
		b.WriteString(" " + t)
	}
	for _, seg := range []struct{ k, v string }{
		{"summary", d.Spec.Summary}, {"goal", d.Spec.Goal},
		{"background", d.Spec.Background}, {"acceptance", d.Spec.Acceptance},
	} {
		if v := strings.TrimSpace(seg.v); v != "" {
			b.WriteString("\n" + seg.k + ": " + v)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == kind+"/"+name {
		return "" // spec 字段全空=诚实缺席（裸键不算原文，不编造）
	}
	return out
}

// issueWordUnreadable #281 根因①判别：involved 是否为 issue 形态（`<repo>#<int>`，
// run.Involved 或 planItem.involved 至少一路命中）且 briefing.issue 缺席（gh 直读/
// planItem 回补/对象 spec 内联三路全空=会话拿不到原文只会落占位稿）。issue 原文在场
// 或非 issue 形态=hit=false（照常派发，零翻转）。
func issueWordUnreadable(run workflow.RunRecord, brief map[string]any, memo *workflow.RunMemo) (repo string, number int64, hit bool) {
	if _, ok := brief["issue"]; ok {
		return "", 0, false // 原文在场=可读
	}
	if r, n, h := involvedRepoIssue(run.Involved); h && n > 0 {
		return r, n, true
	}
	if memo != nil {
		if m := memo.GetMap(run.Run, "planItem"); m != nil {
			if inv, _ := m["involved"].(string); inv != "" {
				if r, n, h := involvedRepoIssue(inv); h && n > 0 {
					return r, n, true
				}
			}
		}
	}
	return "", 0, false
}

// ghOwnerOf org 前缀解析（ConnectorOps/global/connectops-gh 的 config.owner——judge.go
// ghOwner 同款行级读，零 yaml 依赖零硬编码；未挂库=空串）。
func ghOwnerOf(src repository.Repository) string {
	if src == nil {
		return ""
	}
	o, err := src.Get(context.Background(), schemelib.KindConnectorOps, "global", "connectops-gh")
	if err != nil || o == nil {
		return ""
	}
	for _, line := range strings.Split(string(o.Content), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "owner:") {
			return strings.TrimSpace(strings.TrimPrefix(s, "owner:"))
		}
	}
	return ""
}

// serviceAgentLookup ServiceDesc.instances.agentRefs 解析（装配侧注入——文档库现读零缓存，
// workflowDocLookup 同款口径；首个 instance 的首个 agentRef=service 的执行 agent 投影）。
// 未挂库/未命中=ok=false（诚实缺席——投影照落 agent 空，不编造）。
func serviceAgentLookup(repo repository.Repository) func(string) (string, bool) {
	return func(service string) (string, bool) {
		refs := serviceAgentRefs(context.Background(), repo, service)
		if len(refs) == 0 {
			return "", false
		}
		return refs[0], true
	}
}

func serviceAgentRefs(ctx context.Context, repo repository.Repository, service string) []string {
	if repo == nil || service == "" {
		return nil
	}
	objs, err := repo.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		return nil
	}
	var raw []byte
	for _, obj := range objs {
		if obj.Name == service {
			raw = obj.Content
			if obj.Scope == "global" {
				break
			}
		}
	}
	type instance struct {
		AgentRefs []string `yaml:"agentRefs"`
	}
	var doc struct {
		Instances []instance `yaml:"instances"`
		Spec      struct {
			Instances []instance `yaml:"instances"`
		} `yaml:"spec"`
	}
	if len(raw) == 0 || yaml.Unmarshal(raw, &doc) != nil {
		return nil
	}
	var refs []string
	for _, inst := range append(doc.Spec.Instances, doc.Instances...) {
		for _, ref := range inst.AgentRefs {
			if ref = strings.TrimSpace(ref); ref != "" {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

func serviceAgentKey(ref string) (scope, name string) {
	prefix, rest, ok := strings.Cut(ref, "/")
	if !ok || !strings.EqualFold(prefix, "agent") {
		return "", ""
	}
	if i := strings.LastIndexByte(rest, '/'); i >= 0 {
		return rest[:i], rest[i+1:]
	}
	return "global", rest
}

func resolveServiceNodeAgent(repo repository.Repository, node workflow.NodeView) (ref, profile string, err error) {
	scope, name := serviceAgentKey(node.AgentRef)
	if scope == "" || name == "" {
		return "", "", fmt.Errorf("service 节点的 agentRef 应为 Agent/<scope>/<name>")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, allowed := range serviceAgentRefs(ctx, repo, node.Service) {
		allowedScope, allowedName := serviceAgentKey(allowed)
		if allowedScope != scope || allowedName != name {
			continue
		}
		obj, err := repo.Get(ctx, schemelib.KindAgent, scope, name)
		if err != nil {
			return "", "", fmt.Errorf("service 节点引用的 Agent 不可读")
		}
		var doc struct {
			Spec struct {
				SessionProfile string `yaml:"sessionProfile"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
			return "", "", fmt.Errorf("service 节点引用的 Agent 声明不可读")
		}
		return allowed, strings.TrimSpace(doc.Spec.SessionProfile), nil
	}
	return "", "", fmt.Errorf("service 节点引用的 Agent 未列在 ServiceDesc 实例中")
}
