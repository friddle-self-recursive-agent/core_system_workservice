// circuit.go —— Workflow 熔断闸（T-ENG-01，workflow.md §9f——熔断闸引擎消费面）。
//
// 声明面：Workflow spec.circuitBreaker 词形 {maxConsecutiveFailures (=3), action:
// pause|escalate (=escalate), cooldown (?duration, 缺省 30m)}——scheme.yaml Workflow spec
// 既有声明，本面把它接进引擎执行面（声明不再是「只写不读」的纸面词）。
//
// 判定口径（§9f）：
//   - run store 内按 workflow 锚（Route 解析的 workflows/<name> 名段）记连续失败计数；
//     run 收束（converged）即复位；run 失败终态（RunFailed）累加；
//   - 计数达 maxConsecutiveFailures → 该 workflow 进入熔断态：timer 来源触发受理被抑制
//     （StartReason=circuit-broken，触发留痕仍在、run 不落；事件来源照常——只闸 timer 直投
//     入口）+ Escalate 上报（involved=Workflow/<scope>/<name>、level=warn、
//     dedupKey=circuit-broken:<workflow>:<generation>——同代次只发一次，风暴抑制走事件账
//     dedup 窗口外再不重发）；run history 落 circuit-broken 轨迹行（被抑制拍回指最近终态
//     run，跳过不静默——timerskip263 同款可见性口径）；
//   - cooldown 冷却窗（缺省 30m）过后半开：放行**一拍** timer 试探；试探 run 收束=复位
//     计数退出熔断；试探 run 失败=重新熔断（generation+1——事件 dedupKey 换代，冷却窗重计）。
//
// 解析面（Brakes 同款范式）：CircuitBreakerResolver 按 workflow 锚现读对象 spec.circuitBreaker
// 声明（DocsSpecs 同源实现——零缓存每次现读现投）；未命中/未声明=强制默认（max=3、
// action=escalate、cooldown=30m）。挂接态（CircuitBreakerOptions.Enabled，RunOptions 成员）
// 缺省关断=零熔断既有行为面零翻转（基线保护）。
package workflow

import (
	"strings"
	"time"
)

// DefaultCircuitBreaker 熔断闸强制默认（workflow.md §9f 示例值升格为 builtin 强制默认）。
var DefaultCircuitBreaker = CircuitBreakerSpec{
	MaxConsecutiveFailures: 3,
	Action:                 CircuitActionEscalate,
	Cooldown:               30 * time.Minute,
}

// CircuitBreakerSpec Workflow spec.circuitBreaker 声明投影（解析面透传原样；钳定在生效值侧）。
type CircuitBreakerSpec struct {
	MaxConsecutiveFailures int           // 连续失败阈值（达阈值即熔断）
	Action                 string        // pause（只抑制 timer）| escalate（抑制+上报）
	Cooldown               time.Duration // 冷却窗（窗后半开试探一拍）
}

// 熔断处置动作词汇（CircuitBreakerSpec.Action；scheme.yaml 词形 pause|escalate）。
const (
	CircuitActionPause    = "pause"    // 只抑制 timer 触发（不上报）
	CircuitActionEscalate = "escalate" // 抑制 + Escalate 上报（缺省）
)

// CircuitBreakerResolver 熔断声明解析面（可选能力装配契约——BrakesResolver 同款）：按
// workflow 锚解析平台 Workflow 对象的 spec.circuitBreaker 声明值；ok=false=未命中/未声明
// （强制默认兜底）。DocsSpecs 同源实现（零缓存口径——每次现读现投）。未注入（nil）=全锚强制默认。
type CircuitBreakerResolver interface {
	ResolveCircuitBreaker(name string) (CircuitBreakerSpec, bool)
}

// CircuitBreakerFunc 函数适配器（装配层零样板——Lookup 闭包直接成解析面）。
type CircuitBreakerFunc func(name string) (CircuitBreakerSpec, bool)

// ResolveCircuitBreaker 实现 CircuitBreakerResolver。
func (f CircuitBreakerFunc) ResolveCircuitBreaker(name string) (CircuitBreakerSpec, bool) {
	return f(name)
}

// CircuitBreakerOptions 熔断闸挂接项（RunOptions 成员——装配层可选能力注入点）。缺省
// Enabled=false=零熔断（timer 触发照常受理，既有行为面零翻转——基线保护）。
type CircuitBreakerOptions struct {
	// Enabled 熔断闸挂接态：false=零熔断；true=连续失败计数+timer 抑制+上报生效。
	Enabled bool
	// Resolver 熔断声明解析面（nil=全锚强制默认；注入 DocsSpecs 同款解析面=spec.circuitBreaker 生效）。
	Resolver CircuitBreakerResolver
}

// effectiveCircuitBreaker 每锚生效熔断值（表驱动：spec.circuitBreaker → 强制默认钳定 →
// 生效值；解析面未注入/未命中/未声明=强制默认。判定面零即兴——熔断参数是声明数据不是
// 运行时状态）：max 只收正值；action 越词回缺省；cooldown<=0 回缺省（cooldown 是「故障
// 静默窗」，不是可关断项——关断=整闸 Enabled=false）。
func effectiveCircuitBreaker(r CircuitBreakerResolver, name string) CircuitBreakerSpec {
	v := DefaultCircuitBreaker
	if r == nil {
		return v
	}
	decl, ok := r.ResolveCircuitBreaker(name)
	if !ok {
		return v
	}
	if decl.MaxConsecutiveFailures > 0 {
		v.MaxConsecutiveFailures = decl.MaxConsecutiveFailures
	}
	if decl.Action == CircuitActionPause || decl.Action == CircuitActionEscalate {
		v.Action = decl.Action
	}
	if decl.Cooldown > 0 {
		v.Cooldown = decl.Cooldown
	}
	return v
}

// circuitStatePerWorkflow 单锚熔断态（run store 进程内账——重启清零同冷却窗口径：
// 投影权威在 run history 留痕，账面丢失不翻转后续判定语义）。
type circuitStatePerWorkflow struct {
	failures   int       // 当前连续失败计数（收束复位）
	broken     bool      // 熔断态（timer 受理抑制中）
	halfOpen   bool      // 半开试探中（已放行一拍，等试探 run 终态）
	brokenAt   time.Time // 进入（最近一次）熔断态的时刻（冷却窗起算锚）
	generation int       // 熔断代次（每次进入熔断+1——事件 dedupKey 换代，同代只上报一次）
}

// CircuitBreakNote 一次进入熔断态的上报词形（OnCircuitBroken 钩子载荷——装配层转
// Escalate 事件发布：involved=Workflow/<scope>/<name>、level=warn、dedup=dedupKey）。
type CircuitBreakNote struct {
	Workflow   string // workflow 锚名（workflows/<name> 名段）
	Scope      string // 事件 involved scope 段（装配层越词兜底 global——approvalNeededHook 同口径）
	Generation int    // 熔断代次
	DedupKey   string // circuit-broken:<workflow>:<generation>
	Reason     string // 人读因由（连续失败计数/半开复断）
}

// Involved 事件 involvedRef 投影（Workflow/<scope>/<name> 三段锚——approvalNeededHook 同款，
// 绝不用 run.Involved 子链词形）。
func (n CircuitBreakNote) Involved() string {
	return "Workflow/" + n.Scope + "/" + n.Workflow
}

// circuitBreakNoteLocked 熔断进入/复断上报词形拼装（调用方持 r.mu；action=escalate 才回非零）。
func circuitBreakNoteLocked(wf string, st *circuitStatePerWorkflow, cb CircuitBreakerSpec, reason string) *CircuitBreakNote {
	if cb.Action != CircuitActionEscalate {
		return nil
	}
	return &CircuitBreakNote{
		Workflow:   wf,
		Generation: st.generation,
		DedupKey:   "circuit-broken:" + wf + ":" + itoa(st.generation),
		Reason:     reason,
	}
}

// itoa 极小 int→string（包内既有 fmt 依赖面外的小工具——避免为拼写数字引入格式化开销）。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// circuitObserveLocked 熔断计数观测（调用方持 r.mu；熔断闸未挂接=零账零作用——基线保护）。
// failed=true：连续失败累加；达阈值（或半开试探失败）→ 进入/复断熔断态（generation+1）。
// failed=false（run 收束）：计数复位+退出熔断/半开（§9f「连续成功即复位」）。
// 进入熔断态返回上报词形（action=escalate 时）——调用方锁外回调 OnCircuitBroken。
func (r *RunLog) circuitObserveLocked(wf string, failed bool, now time.Time, cb CircuitBreakerSpec) *CircuitBreakNote {
	if !r.opts.CircuitBreaker.Enabled || wf == "" {
		return nil
	}
	st := r.circuit[wf]
	if st == nil {
		st = &circuitStatePerWorkflow{}
		r.circuit[wf] = st
	}
	if !failed {
		if st.broken || st.halfOpen || st.failures > 0 {
			// 收束即复位：计数清零+退出熔断/半开（generation 保留——历史代次留痕不抹）。
			st.failures = 0
			st.broken = false
			st.halfOpen = false
		}
		return nil
	}
	if st.halfOpen {
		// 半开试探失败：重新熔断（generation+1——dedupKey 换代；冷却窗自 brokenAt 重计）。
		st.generation++
		st.broken = true
		st.halfOpen = false
		st.brokenAt = now
		return circuitBreakNoteLocked(wf, st, cb, "半开试探失败——重新熔断（generation "+itoa(st.generation)+"）")
	}
	st.failures++
	if st.broken {
		return nil // 已熔断（半开放行前的其它失败计数——不再重复上报）
	}
	if st.failures >= cb.MaxConsecutiveFailures {
		st.generation++
		st.broken = true
		st.brokenAt = now
		return circuitBreakNoteLocked(wf, st, cb, "连续失败 "+itoa(st.failures)+" 次（阈值 "+
			itoa(cb.MaxConsecutiveFailures)+"）——熔断：timer 触发抑制 cooldown="+cb.Cooldown.String())
	}
	return nil
}

// circuitGateLocked timer 受理闸判（调用方持 r.mu）：熔断态=抑制；冷却窗过后半开=放行
// **本拍**试探（halfOpen 置位——试探 run 终态前后续 timer 拍仍被抑制，一次只放一拍）。
// 返回 (抑制, 熔断态)——抑制=true 时调用方落 circuit-broken 受理词形（触发留痕仍在）。
func (r *RunLog) circuitGateLocked(wf string, now time.Time, cb CircuitBreakerSpec) bool {
	if !r.opts.CircuitBreaker.Enabled || wf == "" {
		return false
	}
	st := r.circuit[wf]
	if st == nil || !st.broken {
		return false
	}
	if now.Sub(st.brokenAt) < cb.Cooldown {
		return true // 冷却窗内：timer 拍抑制
	}
	if !st.halfOpen {
		st.halfOpen = true // 半开：本拍放行试探
		return false
	}
	return true // 已有试探在途：一次只放一拍
}

// circuitSweepLocked 每拍全环扫描（调用方持 r.mu——Advance 收口处调用）：与上一拍观测的
// 状态词对照，捕捉 RunFailed（失败累加）与 RunConverged（收束复位）迁移——run_signal/
// serviceexec/stale/terminate 等各失败落点同汇于此（不逐点插桩，单一判定面零漏点）。
// 启动恢复的历史终态行首见即登记（不计入——熔断只看本进程内的连续失败序列）。
func (r *RunLog) circuitSweepLocked(q *[]CircuitBreakNote) {
	if !r.opts.CircuitBreaker.Enabled {
		return
	}
	for i := range r.ring {
		run := &r.ring[i]
		cur := string(run.Status)
		prev, seen := r.circuitSeen[run.Run]
		r.circuitSeen[run.Run] = cur
		if !seen || prev == cur {
			continue
		}
		cb := effectiveCircuitBreaker(r.opts.CircuitBreaker.Resolver, run.Workflow)
		switch cur {
		case string(RunFailed):
			if n := r.circuitObserveLocked(run.Workflow, true, time.Now(), cb); n != nil {
				*q = append(*q, *n)
			}
		case string(RunConverged):
			r.circuitObserveLocked(run.Workflow, false, time.Now(), cb)
		}
	}
}

// EdgeCircuitBroken 熔断轨迹行词（run history on=——timer 拍被熔断闸抑制/进入熔断的可见性锚）。
const EdgeCircuitBroken = "circuit-broken"

// isTimerSourceRun 是否 timer 直投来源 run（Source=timer 或 Type=TimerTick——trigger.go/
// timersched 词表同字面；熔断闸只闸这一路，事件来源零作用）。
func isTimerSourceRun(rec TriggerRecord) bool {
	if rec.ParentRun != 0 {
		return false // 子 run 不作用（熔断语义粒度=workflow 锚的自产循环）
	}
	if strings.EqualFold(strings.TrimSpace(rec.Source), "timer") {
		return true
	}
	return strings.TrimSpace(rec.Type) == TypeTimerTick
}

// circuitSuppressHistoryLocked 被抑制拍的 run history 留痕（调用方持 r.mu）：回指该 workflow
// 最近一条 run（熔断正是它失败的后果），落 circuit-broken 轨迹行——跳过不静默（timerskip263
// 同款可见性口径；环内该锚零 run=无从留痕，circuitBroken 计数仍可查）。
func (r *RunLog) circuitSuppressHistoryLocked(wf string, rec TriggerRecord) {
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Workflow != wf {
			continue
		}
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeCircuitBroken,
			At:   stampNano(rec.ReceivedAt),
			Note: "timer 拍被熔断闸抑制（run 不落——冷却窗内）"})
		if r.opts.Store != nil {
			persistAppend("run 熔断抑制留痕", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return
	}
}
