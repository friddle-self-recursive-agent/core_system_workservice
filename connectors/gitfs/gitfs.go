// gitfs builtin 文档轨最小实现（systems/builtin/connector/system.yaml provides
// {ops: gitfs, provider: gitfs}）。纪律：只读探活——只有 probe/status 两个 op，
// 命令固定 argv（git -C <root> rev-parse|status），不经 shell、不接受任意命令串，
// 绝不 commit/push/checkout/clean/restore（这些动作走人审+Apply，不在此实现）。
package gitfs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

// 类型/版本/op 声明集（ops ⊆ WorkService.tools）。
const (
	TypeName = "gitfs"
	Version  = "v0.1.0"
	OpProbe  = "probe"  // 只读探活：确认 root 是 git 工作树
	OpStatus = "status" // 只读状态：git status --porcelain=v1
)

const (
	defaultBinary  = "git"
	defaultTimeout = 15 * time.Second
	maxOutput      = 1 << 20
)

// Config ConnectorOps.spec.config 注入的绑定（root 必填，绝对路径）。
type Config struct {
	Root       string `json:"root"`                 // 允许的 git 工作树根（绝对路径）
	Binary     string `json:"binary,omitempty"`     // 缺省 git
	TimeoutSec int    `json:"timeoutSec,omitempty"` // 单次命令超时（缺省 15s）
}

// Runner 执行口（测试可注入；实现只接受固定 argv）。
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
		return nil, fmt.Errorf("gitfs: %s %v 执行失败: %w: %s", binary, args, err, bounded(out.Bytes()))
	}
	return out.Bytes(), nil
}

// Connector 实现 connectors.OpsConnector 五方法（无配置可安全构建，root 在 Probe/Invoke 时校验）。
type Connector struct {
	mu     sync.Mutex
	cfg    Config
	runner Runner
}

// Option 装配选项（注入 runner / 初始 config）。
type Option func(*Connector)

func WithRunner(r Runner) Option { return func(c *Connector) { c.runner = r } }

func WithConfig(cfg Config) Option {
	return func(c *Connector) { _ = c.ApplyConfigJSON(mustJSON(cfg)) }
}

func mustJSON(cfg Config) []byte {
	b, _ := json.Marshal(cfg)
	return b
}

func init() { connectors.RegisterOpsConnector(New()) }

func New(opts ...Option) *Connector {
	c := &Connector{cfg: Config{Binary: defaultBinary, TimeoutSec: int(defaultTimeout.Seconds())}, runner: execRunner{}}
	for _, f := range opts {
		f(c)
	}
	return c
}

func (c *Connector) Type() string    { return TypeName }
func (c *Connector) Version() string { return Version }
func (c *Connector) Ops() []string   { return []string{OpProbe, OpStatus} }

// ApplyConfig 声明面 config 注入（OpsConnector 装配习惯同 jev/codeaudit）。
func (c *Connector) ApplyConfig(raw []byte) error { return c.ApplyConfigJSON(raw) }

// ApplyConfigJSON 声明面 config 注入（raw JSON；root 必须绝对路径——相对路径不猜测 cwd）。
func (c *Connector) ApplyConfigJSON(raw []byte) error {
	cfg := Config{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("gitfs: config 不可解析: %w", err)
		}
	}
	if s := strings.TrimSpace(cfg.Root); s != "" && !filepath.IsAbs(s) {
		return fmt.Errorf("gitfs: root 须为绝对路径，得 %q", s)
	}
	if cfg.Binary == "" {
		cfg.Binary = defaultBinary
	}
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = int(defaultTimeout.Seconds())
	}
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
	return nil
}

// Probe 探活（不改工作树）：git -C <root> rev-parse --is-inside-work-tree。
func (c *Connector) Probe(ctx context.Context) error {
	_, err := c.git(ctx, "rev-parse", "--is-inside-work-tree")
	return err
}

// Invoke 执行 op：仅 probe/status；params 可选 {"subdir":"相对路径"}（越界/绝对路径拒绝）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	dir, err := c.subdir(params)
	if err != nil {
		return nil, err
	}
	switch op {
	case OpProbe:
		out, err := c.git(ctx, "rev-parse", "--is-inside-work-tree")
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"ok": true, "root": c.root(), "dir": dir, "probe": strings.TrimSpace(string(out))})
	case OpStatus:
		out, err := c.git(ctx, "status", "--porcelain=v1", "--untracked-files=no")
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"ok": true, "root": c.root(), "dir": dir, "output": string(out)})
	default:
		return nil, fmt.Errorf("gitfs: op %q 不在只读声明集 [probe status]（写操作须走人审+Apply）", op)
	}
}

// subdir 相对根目录的只读子目录解析（拒绝绝对路径/.. 逃逸——探活面不放宽到任意路径）。
func (c *Connector) subdir(params []byte) (string, error) {
	root := c.root()
	if len(bytes.TrimSpace(params)) == 0 {
		return root, nil
	}
	var p struct {
		Subdir string `json:"subdir"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("gitfs: params 不可解析: %w", err)
	}
	if p.Subdir == "" {
		return root, nil
	}
	clean := filepath.Clean(p.Subdir)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("gitfs: subdir 不得越出 root（拒绝 %q）", p.Subdir)
	}
	return filepath.Join(root, clean), nil
}

func (c *Connector) root() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.Root
}

// git 固定 argv 执行单点（无 shell、无用户命令串；root/subdir 由 subdir 闸约束）。
func (c *Connector) git(ctx context.Context, args ...string) ([]byte, error) {
	c.mu.Lock()
	cfg := c.cfg
	runner := c.runner
	c.mu.Unlock()
	if strings.TrimSpace(cfg.Root) == "" {
		return nil, fmt.Errorf("gitfs: root 未声明（ConnectorOps.spec.config.root 缺席——诚实缺口不猜测）")
	}
	if runner == nil {
		runner = execRunner{}
	}
	if cfg.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(cfg.TimeoutSec)*time.Second)
		defer cancel()
	}
	full := append([]string{"-C", c.root()}, args...)
	out, err := runner.Run(ctx, cfg.Binary, full...)
	if err != nil {
		return nil, err
	}
	if len(out) > maxOutput {
		return nil, fmt.Errorf("gitfs: 输出超上限（1MiB）")
	}
	return out, nil
}

func bounded(raw []byte) string {
	s := strings.TrimSpace(strings.ReplaceAll(string(raw), "\n", " "))
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}
