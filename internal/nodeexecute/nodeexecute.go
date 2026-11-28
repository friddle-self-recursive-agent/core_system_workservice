// Package nodeexecute —— NodeExecuteOps 节点执行面（core_design/concepts/node-execute.md v2 §2）。
//
// 与 ConnectorOps 概念/执行层面**零复用**：ConnectorOps 强调「连接」（三通道接入 + 必填
// ConnectorScheme 契约）；NodeExecuteOps 强调「执行」（节点现场跑动作，引擎内派发，无对外
// 接入通道/授权协议）。本包只承载执行 + 产物归档/复用，workflow 侧经 NodeExecuteRunner
// 可选挂接（nil=零翻转），词形 unit: nodeExecute。
//
// 三型：builtin=引擎内置动作；generated=缺动作→developer-system 自实现→自编译→产物拉回
// 归档 storages/node-executes/<name>/<sha>（幂等复用，sha 入 run 留痕）；script=bash/python/
// node 脚本直跑（sandbox: worktree|tmpdir|host）。schemeMode=required|optional|skip 由系统
// 决定（缺省 optional），本包只投影/校验该声明，不替执行面自作主张。
package nodeexecute

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// 三型实现词形。
const (
	ImplBuiltin   = "builtin"
	ImplGenerated = "generated"
	ImplScript    = "script"
)

// schemeMode 词形（缺省 optional，由系统决定是否跳过 scheme）。
const (
	ModeRequired = "required"
	ModeOptional = "optional"
	ModeSkip     = "skip"
)

// sandbox 词形（script 型执行位置）。
const (
	SandboxWorktree = "worktree"
	SandboxTmpdir   = "tmpdir"
	SandboxHost     = "host"
)

// OutputCap 单动作输出上限（256KB——run 留痕只取摘要，异常大输出截断不占爆内存）。
const OutputCap = 256 << 10

// ScriptSpec script 型声明（runtime/entry/sandbox；Body 为内联脚本——测试/小型动作免落盘）。
type ScriptSpec struct {
	Runtime string `json:"runtime,omitempty" yaml:"runtime,omitempty"`
	Entry   string `json:"entry,omitempty" yaml:"entry,omitempty"`
	Sandbox string `json:"sandbox,omitempty" yaml:"sandbox,omitempty"`
	Body    string `json:"body,omitempty" yaml:"body,omitempty"`
}

// GeneratedSpec generated 型声明（SpecRef 指 developer-system 的自实现任务锚）。
type GeneratedSpec struct {
	SpecRef string   `json:"specRef,omitempty" yaml:"specRef,omitempty"`
	Runtime string   `json:"runtime,omitempty" yaml:"runtime,omitempty"`
	Command string   `json:"command,omitempty" yaml:"command,omitempty"`
	Args    []string `json:"args,omitempty" yaml:"args,omitempty"`
	Body    string   `json:"body,omitempty" yaml:"body,omitempty"`
}

// Implementation 三型实现声明（type 必填；其余按型出现）。
type Implementation struct {
	Type      string        `json:"type" yaml:"type"`
	Script    ScriptSpec    `json:"script,omitempty" yaml:"script,omitempty"`
	Generated GeneratedSpec `json:"generated,omitempty" yaml:"generated,omitempty"`
}

// NodeExecuteOps 节点执行对象 spec（kind=NodeExecuteOps，新增 scheme kind 的执行面投影）。
type NodeExecuteOps struct {
	Name           string         `json:"name" yaml:"name"`
	Scope          string         `json:"scope,omitempty" yaml:"scope,omitempty"`
	SchemeMode     string         `json:"schemeMode,omitempty" yaml:"schemeMode,omitempty"`
	SchemeRef      string         `json:"schemeRef,omitempty" yaml:"schemeRef,omitempty"`
	Implementation Implementation `json:"implementation" yaml:"implementation"`
	Ops            []string       `json:"ops,omitempty" yaml:"ops,omitempty"`
}

// EffectiveSchemeMode schemeMode 缺省投影（empty=optional——系统决定，缺省 optional）。
func (s *NodeExecuteOps) EffectiveSchemeMode() string {
	if s == nil || s.SchemeMode == "" {
		return ModeOptional
	}
	return s.SchemeMode
}

// Validate 声明自检（type 三型枚举 + required 必填 schemeRef + 各型必填项）。
func (s *NodeExecuteOps) Validate() error {
	if s == nil {
		return errors.New("NodeExecuteOps 缺席（nil）")
	}
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if strings.TrimSpace(s.Name) == "" {
		add("NodeExecuteOps 缺 name")
	}
	switch s.EffectiveSchemeMode() {
	case ModeRequired, ModeOptional, ModeSkip:
	default:
		add("schemeMode=%q 不在 required|optional|skip", s.SchemeMode)
	}
	if s.EffectiveSchemeMode() == ModeRequired && strings.TrimSpace(s.SchemeRef) == "" {
		add("schemeMode=required 但缺 schemeRef")
	}
	switch s.Implementation.Type {
	case ImplBuiltin:
		// 引擎内置动作——无需脚本/产物声明
	case ImplScript:
		if s.Implementation.Script.Runtime == "" && s.Implementation.Script.Body == "" && s.Implementation.Script.Entry == "" {
			add("script 型缺 runtime/entry/body（无可跑动作）")
		}
		if sb := s.Implementation.Script.Sandbox; sb != "" && sb != SandboxWorktree && sb != SandboxTmpdir && sb != SandboxHost {
			add("script sandbox=%q 不在 worktree|tmpdir|host", sb)
		}
	case ImplGenerated:
		if strings.TrimSpace(s.Implementation.Generated.SpecRef) == "" {
			add("generated 型缺 specRef（developer-system 自实现任务锚）")
		}
	default:
		add("implementation.type=%q 不在 builtin|generated|script", s.Implementation.Type)
	}
	if len(errs) > 0 {
		return fmt.Errorf("NodeExecuteOps %q 声明不合规: %s", s.Name, strings.Join(errs, "；"))
	}
	return nil
}

// HasOp op 是否在该对象声明集（空=不限——单动作对象常见）。
func (s *NodeExecuteOps) HasOp(op string) bool {
	if s == nil || len(s.Ops) == 0 {
		return true
	}
	for _, o := range s.Ops {
		if o == op {
			return true
		}
	}
	return false
}

// Result 单次执行结果（SHA 入 run 留痕；Reused=产物幂等复用命中）。
type Result struct {
	OK       bool            `json:"ok"`
	Output   json.RawMessage `json:"output,omitempty"`
	SHA      string          `json:"sha"`
	Reused   bool            `json:"reused,omitempty"`
	Error    string          `json:"error,omitempty"`
	Decision string          `json:"decision,omitempty"`
}

// BuiltinAction builtin 型动作（引擎内置，非外部接入通道）。
type BuiltinAction func(ctx context.Context, op string, input json.RawMessage) (json.RawMessage, error)

// Generator generated 型缺口补齐面（developer-system 自实现→自编译→产物回传）。
// 返回 *Artifact 即视为「产物」；Runner 按内容 sha 归档，后续同内容幂等复用不再调用本面。
type Generator func(ctx context.Context, name, op string, spec NodeExecuteOps) (*Artifact, error)

// Artifact generated 产物（命令型 Command+Args 或脚本型 Runtime+Body/Entry）。
type Artifact struct {
	Name    string   `json:"name,omitempty"`
	Op      string   `json:"op,omitempty"`
	Runtime string   `json:"runtime,omitempty"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Body    string   `json:"body,omitempty"`
	Entry   string   `json:"entry,omitempty"`
}

// Runner NodeExecuteRunner 的进程内实现（三型派发 + 产物归档/复用）。
type Runner struct {
	mu        sync.RWMutex
	builtin   map[string]BuiltinAction // key=name+"/"+op
	specs     map[string]NodeExecuteOps
	generator Generator
	archive   string // 产物归档根（storages/node-executes）
	worktree  string // sandbox=worktree 的工作目录（缺省进程 cwd）
}

// NewRunner 构造执行器（archive 为空=禁用产物归档——generated 型将显式失败）。
func NewRunner(archive string) *Runner {
	return &Runner{
		builtin: map[string]BuiltinAction{},
		specs:   map[string]NodeExecuteOps{},
		archive: archive,
	}
}

// SetGenerator 挂接 developer-system 生成器（nil=generated 型显式失败，不静默）。
func (r *Runner) SetGenerator(g Generator) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generator = g
}

// SetWorktree sandbox=worktree 的工作目录（缺席=进程 cwd）。
func (r *Runner) SetWorktree(dir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.worktree = dir
}

// Register 注册 NodeExecuteOps 声明（校验失败=拒绝注册，缺口可见）。
func (r *Runner) Register(spec NodeExecuteOps) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.specs[spec.Name] = spec
	return nil
}

// RegisterBuiltin 注册 builtin 型动作（name+op 唯一；重注册=后到覆盖）。
func (r *Runner) RegisterBuiltin(name, op string, action BuiltinAction) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.builtin[name+"/"+op] = action
}

// Spec 取已注册声明（未注册=ok=false）。
func (r *Runner) Spec(name string) (NodeExecuteOps, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.specs[name]
	return s, ok
}

// Run 执行一次 nodeExecute 动作（同步；失败以 Result.Error 返回，不 panic 不外抛）。
func (r *Runner) Run(ctx context.Context, name, op string, input json.RawMessage) Result {
	if r == nil {
		return Result{Error: "NodeExecuteRunner 缺席（nil）"}
	}
	r.mu.RLock()
	spec, ok := r.specs[name]
	action, hasBuiltin := r.builtin[name+"/"+op]
	gen := r.generator
	worktree := r.worktree
	archive := r.archive
	r.mu.RUnlock()
	if !ok {
		return Result{Error: fmt.Sprintf("NodeExecuteOps %q 未注册", name)}
	}
	if !spec.HasOp(op) {
		return Result{Error: fmt.Sprintf("op %q 不在 NodeExecuteOps %q 声明集", op, name)}
	}
	switch spec.Implementation.Type {
	case ImplBuiltin:
		if !hasBuiltin || action == nil {
			return Result{Error: fmt.Sprintf("builtin 动作 %s/%s 未注册", name, op), SHA: descriptorSHA("builtin:" + name + "/" + op)}
		}
		out, err := action(ctx, op, input)
		if err != nil {
			return Result{Error: err.Error(), SHA: descriptorSHA("builtin:" + name + "/" + op)}
		}
		return Result{OK: true, Output: out, SHA: descriptorSHA("builtin:" + name + "/" + op), Decision: decisionOf(out)}
	case ImplScript:
		out, err := runScript(ctx, spec.Implementation.Script, input, worktree)
		return Result{
			OK: err == nil, Output: out,
			SHA:      descriptorSHA("script:" + spec.Implementation.Script.Runtime + ":" + spec.Implementation.Script.Entry + ":" + spec.Implementation.Script.Sandbox + ":" + spec.Implementation.Script.Body),
			Error:    errText(err),
			Decision: decisionOf(out),
		}
	case ImplGenerated:
		return r.runGenerated(ctx, name, op, spec, gen, archive, worktree, input)
	default:
		return Result{Error: fmt.Sprintf("implementation.type=%q 不支持", spec.Implementation.Type)}
	}
}

// runGenerated generated 型执行：按 specRef 索引查产物→命中即复用（sha 不变），
// 未命中调 Generator→内容 sha 归档 storages/node-executes/<name>/<sha>→执行→回执 sha。
func (r *Runner) runGenerated(ctx context.Context, name, op string, spec NodeExecuteOps, gen Generator, archive, worktree string, input json.RawMessage) Result {
	if strings.TrimSpace(archive) == "" {
		return Result{Error: "generated 型缺归档根 storages/node-executes（Runner 未配置 archive）"}
	}
	idxKey := descriptorSHA(name + "|" + op + "|" + spec.Implementation.Generated.SpecRef)
	idxPath := filepath.Join(archive, name, idxKey)
	if raw, err := os.ReadFile(idxPath); err == nil {
		var ptr struct {
			SHA string `json:"sha"`
		}
		if json.Unmarshal(raw, &ptr) == nil && ptr.SHA != "" {
			artRaw, err := os.ReadFile(filepath.Join(archive, name, ptr.SHA))
			if err == nil {
				var art Artifact
				if json.Unmarshal(artRaw, &art) == nil {
					out, runErr := executeArtifact(ctx, art, input, worktree)
					return Result{OK: runErr == nil, Output: out, SHA: ptr.SHA, Reused: true, Error: errText(runErr), Decision: decisionOf(out)}
				}
			}
		}
	}
	if gen == nil {
		return Result{Error: "generated 型缺 developer-system 生成器（SetGenerator 未挂接）"}
	}
	art, err := gen(ctx, name, op, spec)
	if err != nil || art == nil {
		msg := "生成器未返回产物"
		if err != nil {
			msg = err.Error()
		}
		return Result{Error: "generated 自实现失败: " + msg}
	}
	if art.Name == "" {
		art.Name = name
	}
	if art.Op == "" {
		art.Op = op
	}
	artRaw, err := json.Marshal(art)
	if err != nil {
		return Result{Error: "产物编码失败: " + err.Error()}
	}
	sha := descriptorSHA(string(artRaw))
	if err := archiveArtifact(archive, name, sha, idxKey, artRaw); err != nil {
		return Result{Error: "产物归档失败: " + err.Error(), SHA: sha}
	}
	out, runErr := executeArtifact(ctx, *art, input, worktree)
	return Result{OK: runErr == nil, Output: out, SHA: sha, Error: errText(runErr), Decision: decisionOf(out)}
}

// archiveArtifact 原子落两份：内容 <name>/<sha> + 索引 <name>/<idxKey>（指向 sha）。
func archiveArtifact(archive, name, sha, idxKey string, artRaw []byte) error {
	dir := filepath.Join(archive, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(dir, sha), artRaw); err != nil {
		return err
	}
	idx, err := json.Marshal(map[string]string{"sha": sha})
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(dir, idxKey), idx)
}

func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// executeArtifact 产物执行：命令型走 Command+Args，脚本型走 script 三 runtime。
func executeArtifact(ctx context.Context, art Artifact, input json.RawMessage, worktree string) (json.RawMessage, error) {
	if strings.TrimSpace(art.Command) != "" {
		return runCommand(ctx, art.Command, art.Args, input)
	}
	return runScript(ctx, ScriptSpec{Runtime: art.Runtime, Entry: art.Entry, Body: art.Body, Sandbox: SandboxHost}, input, worktree)
}

// runScript script 型直跑（bash/python/node；sandbox=worktree|tmpdir|host）。
func runScript(ctx context.Context, s ScriptSpec, input json.RawMessage, worktree string) (json.RawMessage, error) {
	runtime := strings.TrimSpace(s.Runtime)
	if runtime == "" {
		runtime = "bash"
	}
	entry, cleanup, err := scriptFile(s, worktree)
	if err != nil {
		return nil, err
	}
	if cleanup != nil {
		defer cleanup()
	}
	var args []string
	switch runtime {
	case "bash", "sh":
		args = []string{runtime, entry}
	case "python", "python3":
		args = []string{"python3", entry}
	case "node":
		args = []string{"node", entry}
	default:
		return nil, fmt.Errorf("script runtime %q 不支持（bash|python|node）", runtime)
	}
	return runCommand(ctx, args[0], args[1:], input)
}

// scriptFile 解析脚本文件路径（Body 内联→落临时文件；Entry 相对→按 sandbox 基址解析）。
func scriptFile(s ScriptSpec, worktree string) (string, func(), error) {
	if strings.TrimSpace(s.Body) != "" {
		ext := ".sh"
		switch s.Runtime {
		case "python", "python3":
			ext = ".py"
		case "node":
			ext = ".js"
		}
		dir := ""
		if s.Sandbox == SandboxWorktree && strings.TrimSpace(worktree) != "" {
			dir = worktree
		}
		f, err := os.CreateTemp(dir, "nodeexecute-*"+ext)
		if err != nil {
			return "", nil, err
		}
		if _, err := f.WriteString(s.Body); err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return "", nil, err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(f.Name())
			return "", nil, err
		}
		return f.Name(), func() { _ = os.Remove(f.Name()) }, nil
	}
	entry := strings.TrimSpace(s.Entry)
	if entry == "" {
		return "", nil, fmt.Errorf("script 缺 entry/body")
	}
	if filepath.IsAbs(entry) {
		return entry, nil, nil
	}
	switch s.Sandbox {
	case SandboxWorktree:
		base := worktree
		if base == "" {
			base, _ = os.Getwd()
		}
		return filepath.Join(base, entry), nil, nil
	case SandboxTmpdir:
		dir, err := os.MkdirTemp("", "nodeexecute-")
		if err != nil {
			return "", nil, err
		}
		return filepath.Join(dir, entry), func() { _ = os.RemoveAll(dir) }, nil
	default: // host：按调用方工作目录原样解析
		return entry, nil, nil
	}
}

// runCommand 通用子进程执行（stdin=JSON 输入；stdout=结果；非 0=显式失败带 stderr 摘要）。
func runCommand(ctx context.Context, bin string, args []string, input json.RawMessage) (json.RawMessage, error) {
	data := input
	if len(data) == 0 {
		data = json.RawMessage(`{}`)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = strings.NewReader(string(data))
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s 执行失败: %w: %s", bin, err, bounded(errBuf.String()))
	}
	trimmed := strings.TrimSpace(out.String())
	if trimmed == "" {
		return json.RawMessage(`{}`), nil
	}
	var probe any
	if json.Unmarshal([]byte(trimmed), &probe) != nil {
		return nil, fmt.Errorf("%s 输出非 JSON（节点执行面信封要求 JSON）: %s", bin, bounded(trimmed))
	}
	if len(trimmed) > OutputCap {
		trimmed = trimmed[:OutputCap]
	}
	return json.RawMessage(trimmed), nil
}

// decisionOf 从输出提取 decision 词（workflow 分叉同 ops 桥口径；缺席=空=机械 advance）。
func decisionOf(out json.RawMessage) string {
	var parsed struct {
		Decision string `json:"decision"`
	}
	if json.Unmarshal(out, &parsed) != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Decision)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func bounded(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}

// descriptorSHA 描述符/产物内容 sha256（hex），供 run 留痕与幂等键。
func descriptorSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NodeExecuteTypes 已注册对象名清单（观测面；字典序）。
func (r *Runner) NodeExecuteTypes() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.specs))
	for name := range r.specs {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
