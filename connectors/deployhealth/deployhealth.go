// Package deployhealth —— builtin-deploy-system 的健康探针 / 版本可见 ops 实现。
//
// 设计依据：D `systems/builtin/deploy-system/goal.md` A1–A4、`desc.md`、
// `deploy-design.md`（渠道声明）；I `impl/deploy-system.md` §5/§7。
//
// 为什么单独一个 OpsConnector：I `examples/deploy-system/system.yaml` 的 deploy/restart
// job 里健康核验只是散文步骤（"systemctl is-active + cored.addr mtime + 端口监听"），
// 不是可调用 op——workflow 节点只能声明 service+op，无法机读健康判据，也无法在
// 部署后独立复核。本包把判据收敛成**静态声明 + 两个只读 op**：
//
//	healthprobe —— 逐条执行声明的 argv 判据，逐条回传观测值；任一失败=ok:false（缺口可见）
//	version    —— 回读声明的版本命令输出，供"版本可见"与换装幂等去抖复用
//
// 安全口径（对齐 connectors/dsh）：argv 精确命令直 exec、不经 shell；目标只能来自
// ConnectorOps.spec.config 静态声明，调用方 params 不允许临时改目标（防把探针面变成
// 任意命令代理）；全部 op 只读、无副作用，故不写 undo 声明。渠道绑定值属于部署侧
// 私域，本包只提供 op 实现与契约，零部署锚点。
package deployhealth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

const (
	// TypeName 注册名（=ConnectorOps 类型词；与 deploy-design.md 的 probeConnector 对齐）。
	TypeName = "deploy-healthprobe"
	Version  = "v0.1.0"

	OpHealth  = "healthprobe"
	OpVersion = "version"

	defaultTimeout = 10 * time.Second
	maxOutput      = 1 << 16
)

// ProbeDecl 一条静态健康判据：argv 精确命令 + 期望（Expect 全等 / Contains 子串，
// 两者同时声明时取 AND）。Name 只用于观测面标识，不参与命令构造。
type ProbeDecl struct {
	Name     string   `json:"name"`
	Argv     []string `json:"argv"`
	Expect   string   `json:"expect,omitempty"`
	Contains string   `json:"contains,omitempty"`
}

// Config ConnectorOps.spec.config 声明面绑定。channel 只作观测标签（渠道=部署侧变体，
// 本包不解释渠道语义）；probes / versionArgv 缺席时 Invoke 报显式缺口，不猜默认命令。
type Config struct {
	Channel     string      `json:"channel,omitempty"`
	Probes      []ProbeDecl `json:"probes"`
	VersionArgv []string    `json:"versionArgv,omitempty"`
	TimeoutSec  int         `json:"timeoutSec,omitempty"`
}

// Runner 命令执行口（测试可注入内存实现；生产=os/exec argv 直调，零 shell）。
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
		return out.Bytes(), fmt.Errorf("命令执行失败: %w: %s", err, bounded(out.Bytes()))
	}
	return out.Bytes(), nil
}

// Check 一条判据的执行结果（观测值回传，失败不静默）。
type Check struct {
	Name     string   `json:"name"`
	Argv     []string `json:"argv"`
	OK       bool     `json:"ok"`
	Observed string   `json:"observed,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// Connector 实现 connectors.OpsConnector（五方法；无 config 可安全构建，Invoke 时
// 按缺口显式报错）。
type Connector struct {
	mu     sync.Mutex
	cfg    Config
	runner Runner
}

// Option 装配选项。
type Option func(*Connector)

// WithRunner 注入执行口（单测/受限环境用）。
func WithRunner(r Runner) Option { return func(c *Connector) { c.runner = r } }

func init() { connectors.RegisterOpsConnector(New()) }

func New(opts ...Option) *Connector {
	c := &Connector{cfg: Config{TimeoutSec: int(defaultTimeout.Seconds())}, runner: execRunner{}}
	for _, f := range opts {
		f(c)
	}
	return c
}

func (c *Connector) Type() string    { return TypeName }
func (c *Connector) Version() string { return Version }
func (c *Connector) Ops() []string   { return []string{OpHealth, OpVersion} }

// ApplyConfig 静态声明注入：逐条校验 argv（非空项、无控制字符）与判据名；任何非法
// 声明在装配期拒绝，不留到运行时"临时补命令"。
func (c *Connector) ApplyConfig(raw []byte) error {
	var in Config
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return fmt.Errorf("deploy-healthprobe: config 不可解析: %w", err)
		}
	}
	for i, p := range in.Probes {
		if strings.TrimSpace(p.Name) == "" {
			return fmt.Errorf("deploy-healthprobe: probes[%d].name 缺席", i)
		}
		if err := checkArgv(p.Argv); err != nil {
			return fmt.Errorf("deploy-healthprobe: probes[%d].argv 非法: %w", i, err)
		}
	}
	if len(in.VersionArgv) > 0 {
		if err := checkArgv(in.VersionArgv); err != nil {
			return fmt.Errorf("deploy-healthprobe: versionArgv 非法: %w", err)
		}
	}
	if in.TimeoutSec <= 0 {
		in.TimeoutSec = int(defaultTimeout.Seconds())
	}
	c.mu.Lock()
	c.cfg = in
	c.mu.Unlock()
	return nil
}

// Probe 通道可达性：声明面至少有一条判据即视为通道可装配；不执行任何命令、不发送内容。
func (c *Connector) Probe(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	n := len(c.cfg.Probes)
	c.mu.Unlock()
	if n == 0 {
		return fmt.Errorf("deploy-healthprobe: probes 未声明（ConnectorOps.spec.config.probes 缺席——诚实缺口不猜测）")
	}
	return nil
}

// Invoke 执行只读 op；params 必须是空或 {}（目标只能来自静态声明）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if op != OpHealth && op != OpVersion {
		return nil, fmt.Errorf("deploy-healthprobe: op %q 不在声明集 [healthprobe, version]", op)
	}
	if b := bytes.TrimSpace(params); len(b) > 0 {
		var p map[string]json.RawMessage
		if err := json.Unmarshal(b, &p); err != nil || len(p) != 0 {
			return nil, fmt.Errorf("deploy-healthprobe: 不接受临时目标参数（判据由 spec.config 静态声明）")
		}
	}
	switch op {
	case OpHealth:
		return c.health(ctx)
	default:
		return c.version(ctx)
	}
}

// health 逐条跑判据：判据执行失败（命令退出非 0 / ctx 超时）与期望不符都记 ok:false，
// 并把观测值回传；"没跑出结果"绝不冒充健康。
func (c *Connector) health(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	cfg := c.cfg
	runner := c.runner
	c.mu.Unlock()
	if len(cfg.Probes) == 0 {
		return nil, fmt.Errorf("deploy-healthprobe: probes 未声明，无判据可执行")
	}
	if runner == nil {
		runner = execRunner{}
	}
	checks := make([]Check, 0, len(cfg.Probes))
	allOK := true
	for _, p := range cfg.Probes {
		ch := Check{Name: p.Name, Argv: append([]string(nil), p.Argv...)}
		out, err := c.run(ctx, runner, cfg, p.Argv)
		ch.Observed = bounded(out)
		if err != nil {
			ch.Error = err.Error()
			ch.OK = false
		} else {
			got := strings.TrimSpace(string(out))
			ch.OK = (p.Expect == "" || got == p.Expect) && (p.Contains == "" || strings.Contains(got, p.Contains))
			if !ch.OK {
				ch.Error = "观测值与声明判据不符"
			}
		}
		if !ch.OK {
			allOK = false
		}
		checks = append(checks, ch)
	}
	return json.Marshal(map[string]any{
		"ok":      allOK,
		"channel": cfg.Channel,
		"checks":  checks,
	})
}

// version 回读版本命令输出（版本可见的机读落点；缺席=显式缺口）。
func (c *Connector) version(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	cfg := c.cfg
	runner := c.runner
	c.mu.Unlock()
	if len(cfg.VersionArgv) == 0 {
		return nil, fmt.Errorf("deploy-healthprobe: versionArgv 未声明（版本可见缺声明面——诚实缺口）")
	}
	if runner == nil {
		runner = execRunner{}
	}
	out, err := c.run(ctx, runner, cfg, cfg.VersionArgv)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"ok":      true,
		"channel": cfg.Channel,
		"version": strings.TrimSpace(string(out)),
	})
}

// run 统一执行口：超时 + 输出上限（超限=显式失败，不把半截输出当判据结论）。
func (c *Connector) run(ctx context.Context, runner Runner, cfg Config, argv []string) ([]byte, error) {
	if cfg.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(cfg.TimeoutSec)*time.Second)
		defer cancel()
	}
	out, err := runner.Run(ctx, argv[0], argv[1:]...)
	if err != nil {
		return out, err
	}
	if len(out) > maxOutput {
		return out, fmt.Errorf("输出超上限（%d bytes）", len(out))
	}
	return out, nil
}

func checkArgv(argv []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("argv 为空")
	}
	for _, a := range argv {
		if strings.TrimSpace(a) == "" || strings.ContainsAny(a, "\x00\r\n") {
			return fmt.Errorf("argv 含空项或控制字符: %q", a)
		}
	}
	return nil
}

func bounded(raw []byte) string {
	s := strings.TrimSpace(strings.ReplaceAll(string(raw), "\n", " "))
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}

var _ connectors.OpsConnector = (*Connector)(nil)
