// dsh builtin 命令执行连接器（systems/builtin/connector/goal.md A3）：
// 白名单内=精确 argv 匹配后直 exec（argv 不经 shell）；白名单外=ApprovalNeeded 人审闸，
// **不执行任何命令**。每次调用（含被拒/参数错误）先写 ops DB 审计行，审计面缺席=fail-closed，
// 绝不「先执行后补记」。审计与 whitelist 判定是安全面第一优先级（doc-code-gaps H6）。
package dsh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

// 类型/版本/op 声明集与判定词（判定词不进命令执行结果冒充放行）。
const (
	TypeName = "dsh"
	Version  = "v0.1.0"
	OpExec   = "exec"

	DecisionAllowed        = "allowed"
	DecisionApprovalNeeded = "ApprovalNeeded"
	DecisionInvalid        = "InvalidParams"

	// AuditEventType ops DB event_log 中的工具调用审计类型（归档面=审计素材）。
	AuditEventType = "ConnectorOpsInvoke"

	defaultBinary  = "dsh"
	defaultTimeout = 10 * time.Second
	maxOutput      = 1 << 20
)

// ErrApprovalNeeded 白名单外人审闸：调用侧据此投影 ApprovalNeeded，不得自动放行/重试绕过。
var ErrApprovalNeeded = errors.New("dsh: 命令不在白名单——须人审批准后方可执行")

// Decision 把 Invoke 错误投影成判定词（非本闸错误=空串，调用侧自行处理）。
func Decision(err error) string {
	if errors.Is(err, ErrApprovalNeeded) {
		return DecisionApprovalNeeded
	}
	return ""
}

// 默认白名单：只读版本/帮助查询（精确 argv）；部署侧 config.allow 可覆写（空数组=全部需人审）。
var defaultAllow = [][]string{
	{"dsh", "--version"},
	{"dsh", "--help"},
}

// Config ConnectorOps.spec.config（allow=精确 argv 清单；opsDb=ops DB 路径，写入审计）。
type Config struct {
	Allow      [][]string `json:"allow,omitempty"`
	OpsDB      string     `json:"opsDb,omitempty"`
	Subject    string     `json:"subject,omitempty"`
	TimeoutSec int        `json:"timeoutSec,omitempty"`
}

// ExecParams exec op 入参（argv 完整命令；permissionMode 是 default-dsh-agent/v1 显式参数，
// 只入审计不影响白名单权威；taskId/sessionId 供审计回查）。
type ExecParams struct {
	Argv           []string `json:"argv"`
	PermissionMode string   `json:"permissionMode,omitempty"`
	Subject        string   `json:"subject,omitempty"`
	TaskID         string   `json:"taskId,omitempty"`
	SessionID      string   `json:"sessionId,omitempty"`
}

// AuditRecord 一次工具调用的审计事实（damned 行也要落——被拒证据即人审依据）。
type AuditRecord struct {
	Ts             time.Time
	Op             string
	Argv           []string
	Decision       string
	Subject        string
	Reason         string
	PermissionMode string
	TaskID         string
	SessionID      string
}

// AuditSink 审计写入口（测试可注入内存实现；生产用 OpsAuditSink 落 ops DB）。
type AuditSink interface {
	Record(ctx context.Context, r AuditRecord) error
}

// EventAppender opslog.Store.AppendEvent 的最小口面。
type EventAppender interface {
	AppendEvent(l opslog.EventLog) error
}

var auditSeq atomic.Uint64

// OpsAuditSink 把审计行写进 ops DB event_log（决策/命令/主体/任务锚结构化在 dedupKey，
// 与 event_log 既有字段同用；不新增表、不改 opslog 契约）。
type OpsAuditSink struct {
	Store   EventAppender
	Subject string
	owned   bool
}

// NewOpsAuditSink 用现有 ops DB 句柄构建审计口（装配侧 store 复用，零新连接）。
func NewOpsAuditSink(store EventAppender, subject string) *OpsAuditSink {
	return &OpsAuditSink{Store: store, Subject: subject}
}

// OpenOpsAuditSink 按路径打开 ops DB 并构建审计口（Close 负责释放自有句柄）。
func OpenOpsAuditSink(path string) (*OpsAuditSink, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("dsh: opsDb 路径未声明（A3 每次调用审计入 ops DB）")
	}
	st, err := opslog.OpenSQLite(path)
	if err != nil {
		return nil, fmt.Errorf("dsh: 打开 ops DB 失败: %w", err)
	}
	return &OpsAuditSink{Store: st, owned: true}, nil
}

// Close 释放自有 DB 句柄（外部注入的 Store 不归本口关闭）。
func (s *OpsAuditSink) Close() error {
	if s != nil && s.owned {
		if c, ok := s.Store.(interface{ Close() error }); ok {
			return c.Close()
		}
	}
	return nil
}

// Record 实现 AuditSink（事件 ID 单调可追；审计失败显式上抛，调用侧拒绝执行）。
func (s *OpsAuditSink) Record(_ context.Context, r AuditRecord) error {
	if s == nil || s.Store == nil {
		return fmt.Errorf("dsh: 审计口未装配（A3 fail-closed）")
	}
	subject := r.Subject
	if subject == "" {
		subject = s.Subject
	}
	if subject == "" {
		subject = "builtin-dsh"
	}
	payload := struct {
		Decision       string   `json:"decision"`
		Argv           []string `json:"argv"`
		Subject        string   `json:"subject"`
		Reason         string   `json:"reason,omitempty"`
		PermissionMode string   `json:"permissionMode,omitempty"`
		TaskID         string   `json:"taskId,omitempty"`
		SessionID      string   `json:"sessionId,omitempty"`
	}{r.Decision, r.Argv, subject, r.Reason, r.PermissionMode, r.TaskID, r.SessionID}
	blob, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("dsh: 审计载荷编码失败: %w", err)
	}
	when := r.Ts
	if when.IsZero() {
		when = time.Now()
	}
	severity := "info"
	if r.Decision != DecisionAllowed {
		severity = "warn"
	}
	return s.Store.AppendEvent(opslog.EventLog{
		Ts: when, EventID: fmt.Sprintf("dsh-audit-%d-%d", when.UnixNano(), auditSeq.Add(1)),
		Type: AuditEventType, Source: "connector", Involved: "ConnectorOps/dsh",
		DedupKey: string(blob), Severity: severity, Scope: "global",
	})
}

// Runner 执行口（测试可注入；生产=os/exec argv 直调）。
type Runner interface {
	Run(ctx context.Context, binary string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("dsh 命令执行失败: %w: %s", err, bounded(out.Bytes()))
	}
	return out.Bytes(), nil
}

// Connector 实现 connectors.OpsConnector 五方法（无审计口可安全构建，Invoke 时 fail-closed）。
type Connector struct {
	mu     sync.Mutex
	allow  [][]string
	audit  AuditSink
	runner Runner
	cfg    Config
}

// Option 装配选项。
type Option func(*Connector)

func WithAuditSink(s AuditSink) Option { return func(c *Connector) { c.audit = s } }
func WithRunner(r Runner) Option       { return func(c *Connector) { c.runner = r } }
func WithAllow(allow [][]string) Option {
	return func(c *Connector) { c.allow = cloneAllow(allow) }
}

func init() { connectors.RegisterOpsConnector(New()) }

func New(opts ...Option) *Connector {
	c := &Connector{allow: cloneAllow(defaultAllow), runner: execRunner{}, cfg: Config{TimeoutSec: int(defaultTimeout.Seconds())}}
	for _, f := range opts {
		f(c)
	}
	return c
}

func (c *Connector) Type() string    { return TypeName }
func (c *Connector) Version() string { return Version }
func (c *Connector) Ops() []string   { return []string{OpExec} }

// ApplyConfig 声明面 config 注入：allow 显式数组（含空数组）才覆写缺省白名单；
// opsDb 非空则自动挂 ops DB 审计口（替换本连接器自建的旧句柄）。
func (c *Connector) ApplyConfig(raw []byte) error {
	var in struct {
		Allow      *[][]string `json:"allow"`
		OpsDB      string      `json:"opsDb"`
		Subject    string      `json:"subject"`
		TimeoutSec int         `json:"timeoutSec"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return fmt.Errorf("dsh: config 不可解析: %w", err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if in.Allow != nil {
		c.allow = cloneAllow(*in.Allow)
	}
	c.cfg.OpsDB = in.OpsDB
	if in.Subject != "" {
		c.cfg.Subject = in.Subject
	}
	if in.TimeoutSec > 0 {
		c.cfg.TimeoutSec = in.TimeoutSec
	}
	if in.OpsDB != "" {
		sink, err := OpenOpsAuditSink(in.OpsDB)
		if err != nil {
			return err
		}
		if old, ok := c.audit.(*OpsAuditSink); ok && old.owned {
			_ = old.Close()
		}
		c.audit = sink
	}
	return nil
}

// Probe 探活：可执行体在 PATH 上（注入 runner 的测试环境按注入面判活）；不执行命令。
func (c *Connector) Probe(ctx context.Context) error {
	c.mu.Lock()
	r := c.runner
	c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := r.(execRunner); ok || r == nil {
		if _, err := exec.LookPath(defaultBinary); err != nil {
			return fmt.Errorf("dsh: %s 不可达（探活失败——缺口可见）: %w", defaultBinary, err)
		}
	}
	return nil
}

// Invoke 白名单闸 + 审计先行：任何调用先落审计，再判白名单；白名单外一律 ErrApprovalNeeded。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if op != OpExec {
		return nil, fmt.Errorf("dsh: op %q 不在声明集 [exec]", op)
	}
	var p ExecParams
	if len(bytes.TrimSpace(params)) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			rec := AuditRecord{Op: op, Decision: DecisionInvalid, Reason: "params 不可解析: " + err.Error()}
			if aerr := c.auditRecord(ctx, rec); aerr != nil {
				return nil, aerr
			}
			return nil, fmt.Errorf("dsh: params 不可解析: %w", err)
		}
	}
	rec := AuditRecord{
		Op: op, Argv: append([]string(nil), p.Argv...), Subject: p.Subject,
		PermissionMode: p.PermissionMode, TaskID: p.TaskID, SessionID: p.SessionID,
	}
	allowed, why := c.allowed(p.Argv)
	if allowed {
		rec.Decision = DecisionAllowed
	} else {
		rec.Decision = DecisionApprovalNeeded
		rec.Reason = why
	}
	if err := c.auditRecord(ctx, rec); err != nil {
		return nil, err // 审计缺席/失败 = 不执行（fail-closed）
	}
	if !allowed {
		return nil, ErrApprovalNeeded
	}
	out, err := c.exec(ctx, p.Argv)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"ok": true, "decision": DecisionAllowed, "argv": p.Argv, "output": string(out),
	})
}

// allowed 精确 argv 白名单（无 shell、无前缀通配；空/控制字符/空白命令一律拒）。
func (c *Connector) allowed(argv []string) (bool, string) {
	if len(argv) == 0 {
		return false, "argv 为空"
	}
	for _, a := range argv {
		if strings.TrimSpace(a) == "" || strings.ContainsAny(a, "\x00\r\n") {
			return false, "argv 含空项或控制字符"
		}
	}
	c.mu.Lock()
	allow := cloneAllow(c.allow)
	c.mu.Unlock()
	for _, row := range allow {
		if equalArgv(row, argv) {
			return true, ""
		}
	}
	return false, fmt.Sprintf("命令 %q 不在白名单（%d 条在册）", argv, len(allow))
}

// auditRecord 审计单点（nil 口=显式拒绝；审计错误原样上抛，绝不降级为「先跑再记」）。
func (c *Connector) auditRecord(ctx context.Context, r AuditRecord) error {
	c.mu.Lock()
	sink := c.audit
	c.mu.Unlock()
	if sink == nil {
		return fmt.Errorf("dsh: 审计口未装配（A3 fail-closed——命令不执行）")
	}
	return sink.Record(ctx, r)
}

// exec 白名单内命令直调（argv 不经 shell；超时+有界输出）。
func (c *Connector) exec(ctx context.Context, argv []string) ([]byte, error) {
	c.mu.Lock()
	r := c.runner
	timeout := c.cfg.TimeoutSec
	c.mu.Unlock()
	if r == nil {
		r = execRunner{}
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
	}
	out, err := r.Run(ctx, argv[0], argv[1:]...)
	if err != nil {
		return nil, err
	}
	if len(out) > maxOutput {
		return nil, fmt.Errorf("dsh: 输出超上限（1MiB）")
	}
	return out, nil
}

func equalArgv(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneAllow(in [][]string) [][]string {
	out := make([][]string, 0, len(in))
	for _, row := range in {
		out = append(out, append([]string(nil), row...))
	}
	return out
}

func bounded(raw []byte) string {
	s := strings.TrimSpace(strings.ReplaceAll(string(raw), "\n", " "))
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}
