// Package outbound —— cored 进程内自动投递的 exec 出站桥（cored-bridge.md §2.3 v0.17）。
//
// 职责：把一次送达投影渲染为出站信封（connectors.OutboundEnvelope，JSON），经子进程
// stdin 交给**实现侧出站命令**（部署侧装配注入，如连接器仓的邮件直达入口）——exit 0=
// 出站成功，非 0=失败。依赖方向不反转：本包（workservice）不 import 任何连接器仓，
// 实现侧命令由部署侧装配以 argv 注入（cmd/cored --outbound-exec）；secret 引用式取值
// （env:*）在实现侧进程内解析，cored 旗标/信封/日志均不经手凭据（子进程 env 全量透传）。
//
// 与 OpsConnector 契约的分野：OpsConnector（connectors 包）是进程内五方法契约（连接器仓
// 以 Go 包挂靠）；本包是**跨进程**装配面——同一实现侧出站能力，两种挂接方式任选，声明面
// （WorkService.tools/connector）不变。
package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// MaxErrTail 出站失败时留存到错误文本里的子进程输出尾部上限（字节）——
// 有界诊断：错误进送达投影可查，但不无限吞输出。
const MaxErrTail = 512

// DefaultWaitDelay 超时击杀后等待孙进程释放管道的上限（击杀只及直接子进程；
// 无此上界，持管道的孙进程可拖住 Run 至其自然退出）。
const DefaultWaitDelay = 3 * time.Second

// Command exec 出站桥（并发安全：无共享可变状态，一次 Send 一个子进程会话）。
type Command struct {
	argv []string
	// ExtraEnv 附加进子进程 env 的键值对（K=V 形态；后置=同名覆盖 os.Environ 既有值）。
	// 用途：部署侧装配锚注入（如 --secrets-db 文件路径——凭据值本身永不走此通道，
	// 子进程经引用式取值自行解析，provider.md 规则 6 依赖方向声明不变）。
	ExtraEnv  []string
	WaitDelay time.Duration // 超时击杀后管道释放等待上界（0 → DefaultWaitDelay）
}

// NewCommand 构建出站桥（argv 至少一个令牌；argv[0]=可执行）。
func NewCommand(argv []string) (*Command, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, fmt.Errorf("outbound: argv 为空（--outbound-exec 需至少给出可执行）")
	}
	cp := make([]string, len(argv))
	copy(cp, argv)
	return &Command{argv: cp}, nil
}

// ParseCommand 解析出站命令行：空白分隔令牌，支持单/双引号段（段内空白保留、无转义——
// 模板面保持最小；复杂引号需求走包装脚本）。空串/仅引号外空白=错误。
func ParseCommand(s string) ([]string, error) {
	var toks []string
	var cur strings.Builder
	inTok, quote := false, rune(0)
	flush := func() {
		if inTok {
			toks = append(toks, cur.String())
			cur.Reset()
			inTok = false
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
			inTok = true
		case unicode.IsSpace(r):
			flush()
		default:
			cur.WriteRune(r)
			inTok = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("outbound: 命令行引号未闭合（%q）", s)
	}
	flush()
	if len(toks) == 0 {
		return nil, fmt.Errorf("outbound: 命令行为空")
	}
	return toks, nil
}

// Send 执行一次真实出站：信封 JSON → 子进程 stdin；exit 0=成功。
// 子进程 stdout/stderr 合并捕获（仅失败时取尾部进错误文本——成功输出不落投影）。
// env 全量透传（secret 由实现侧自行引用式解析，provider.md 规则 6）。
func (c *Command) Send(ctx context.Context, env connectors.OutboundEnvelope) error {
	payload, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("outbound: 信封编码失败: %w", err)
	}
	cmd := exec.CommandContext(ctx, c.argv[0], c.argv[1:]...)
	cmd.Env = append(Environ(), c.ExtraEnv...) // 全量透传+部署装配锚附加（凭据值不经此通道）
	waitDelay := c.WaitDelay
	if waitDelay <= 0 {
		waitDelay = DefaultWaitDelay
	}
	cmd.WaitDelay = waitDelay
	cmd.Stdin = bytes.NewReader(payload)
	var tail bytes.Buffer
	cmd.Stdout = &tail
	cmd.Stderr = &tail
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("outbound exec %s: %v: 输出尾=%q", c.argv[0], err, Tail(tail.String(), MaxErrTail))
	}
	return nil
}

// Tail 取 s 尾部至多 n 字节（rune 安全截断——诊断文本不撕裂多字节字符）。
func Tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

// Render a generic notification. A deduplication key alone is never proof
// that the recipient can authorize a workflow.
func Render(env *connectors.OutboundEnvelope) {
	RenderWithApproval(env, nil)
}

func RenderWithApproval(env *connectors.OutboundEnvelope, review *workflow.ApprovalReview) {
	typ := strings.TrimSpace(env.Type)
	env.Subject = "[cored] " + typ
	var b strings.Builder
	if typ == workflow.SignalSuspend {
		id, ok := workflow.RunOfApprovalNeededDedup(env.DedupKey)
		if review == nil || !ok || review.Run != id {
			env.Subject = "[cored] 申请信息待核实"
			b.WriteString("缺少可核对的审批对象或范围，请暂缓批准并查看审批中心。\n")
		} else {
			env.Subject = fmt.Sprintf("[cored] %s · %s #%d", review.Action, review.Target, id)
			if !review.Complete {
				env.Subject = fmt.Sprintf("[cored] 审批依据不足 #%d", id)
			}
			line := func(label, value string) {
				if value != "" {
					fmt.Fprintf(&b, "%s  %s\n", label, value)
				}
			}
			if review.Text != "" {
				b.WriteString(review.Text + "\n")
			} else {
				line("本次申请", review.Action)
				line("目标", review.Target)
				line("判断依据", strings.Trim(strings.Join([]string{review.Trigger, review.Evidence}, " · "), " ·"))
				line("权限范围", review.Scope)
				line("申请流程", fmt.Sprintf("%s  #%d", review.Workflow, id))
				line("工单", review.Ticket)
			}
			line("处置建议", review.Advice)
			line("风险", review.Risk)
			line("审批事项", review.Gate)
			line("批准后", review.After)
			line("执行方", review.Executor)
			line("驳回后", review.Rejected)
			if review.Complete && strings.TrimSpace(env.Assignee) != "" {
				line("建议批准", review.ApproveWhen)
				line("建议驳回", review.RejectWhen)
				fmt.Fprintf(&b, "回复 /approve %d 批准，/reject %d 驳回（仅绑定人有效）\n", id, id)
			} else {
				line("暂缓批准", "请先补齐目标、操作、风险、判断依据或责任人，再在审批中心核实。")
			}
		}
	} else {
		fmt.Fprintf(&b, "事由: cored 发生 %s（%s 级），需要你知悉", typ, levelWord(env.Level))
		if env.Channel != "" {
			fmt.Fprintf(&b, "，通道 %s", env.Channel)
		}
		b.WriteString("\n")
	}
	// 来源：路由与 owner 留痕（人话短语，不再键值 dump）。
	if typ != workflow.SignalSuspend || review == nil {
		fmt.Fprintf(&b, "来源: 路由 %s，owner=%s，事件 %s\n", env.Route, firstNonEmptyStr(env.Owner, "未声明"), env.EventID)
	}
	// 责任人：绑定到人=点名；未绑定=诚实缺席（不猜默认人）。
	if strings.TrimSpace(env.Assignee) != "" {
		basis := env.AssigneeBasis
		if strings.TrimSpace(basis) == "" {
			basis = "explicit"
		}
		fmt.Fprintf(&b, "责任人: %s（绑定依据 %s）\n", env.Assignee, basis)
	} else {
		b.WriteString("责任人: 未绑定（不猜默认人）\n")
	}
	// 溯源要点：机械可回指的锚收进尾部（查询面对账用，不抢正文）。
	fmt.Fprintf(&b, "溯源: 送达 #%d（触发 seq=%d）· 受理 %s · dedup=%s\n",
		env.Delivery, env.TriggerSeq, env.At, env.DedupKey)
	env.Body = b.String()
}

// levelWord 等级 → 人话词（未知等级原样透出，不编造）。
func levelWord(level string) string {
	switch strings.TrimSpace(level) {
	case "fatal":
		return "致命"
	case "error":
		return "错误"
	case "warn":
		return "警告"
	case "info":
		return "提示"
	case "debug":
		return "调试"
	default:
		return strings.TrimSpace(level)
	}
}

// firstNonEmptyStr 首个非空词（空=缺省词）。
func firstNonEmptyStr(v, def string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return def
}

// Environ 缺省子进程环境（全量透传；独立函数=测试注入点语义锚）。
func Environ() []string { return os.Environ() }
