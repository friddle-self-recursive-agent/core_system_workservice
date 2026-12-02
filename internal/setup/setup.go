// Package setup —— 首次安装引导（issue #221）。
//
// 现象：裸机首启（无 --scheme / scheme 文件不存在 / 无 Provider 对象）时 cored 直接
// 「缺少 scheme 路径」退出，页面打不开，任何配置都无从下手。用户裁决（2026-12-02）：
// 什么都没有做时默认落「初始化引导页」——问 key、测 key、LLM 解析安装指南、问目标与
// 规模、联网推荐组件，提交后落 Task 由内置 default-task 流程把安装过程走完。
//
// 本包只做三件事，全部无旁路：
//  1. 首启基线：内置默认 scheme（go:embed default_scheme.yaml）让 cored 能起服务；
//     初始化提交时把它写到 --scheme 指向的路径（磁盘可见、可改、可审）。
//  2. 向导数据面：/v1/setup/{state,llm/test,guide,recommend,apply,install}。
//     key 只落秘密库（secretstore，值不回显）；对象只走 apply 引擎（Provider/Task）。
//  3. 安装执行：按 default-task 相位词（Analyzing/Planning/Executing/Verifying/Reporting）
//     逐步骤推进，每步是一次 MCP 模拟调用（mock=true 诚实标注，不冒充真实 docker 动作）。
package setup

import (
	"bytes"
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

//go:embed default_scheme.yaml
var defaultSchemeBytes []byte

// DefaultScheme 内置默认 scheme（--scheme 缺席/文件不存在时的首启基线，零编造：仓库内真文件）。
func DefaultScheme() []byte { return defaultSchemeBytes }

// SecretName 向导写入的秘密名（Provider.auth.secret.source = secret:<SecretName>）。
const SecretName = "provider-default-key"

// ProviderName 向导写入的 Provider 对象名（Scheme builtinSet 的默认账号包）。
const ProviderName = "openai-default"

// ProviderCfg OpenAI 兼容账号包（baseUrl/密钥/模型；Insecure=自签或隧道端点跳过证书校验）。
type ProviderCfg struct {
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey"`
	Model    string `json:"model"`
	Insecure bool   `json:"insecure"`
}

func (p ProviderCfg) normalized() ProviderCfg {
	out := p
	out.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	out.APIKey = strings.TrimSpace(p.APIKey)
	out.Model = strings.TrimSpace(p.Model)
	return out
}

func (p ProviderCfg) ready() bool { return p.BaseURL != "" && p.APIKey != "" && p.Model != "" }

// Component 推荐安装的组件（来源=联网搜索+LLM 归纳，或 LLM 自身知识）。
type Component struct {
	Name  string `json:"name"`
	Why   string `json:"why"`
	Image string `json:"image,omitempty"`
	Ports []int  `json:"ports,omitempty"` // 宿主侧端口（对外暴露）
	Size  string `json:"size,omitempty"`
	// ContainerPort 容器内监听端口（#238 实测：nginx 容器内是 80，宿主映射 18099→18099 必然
	// connection reset）。空=与 Ports 同号（自研组件自带端口约定时不用填）。
	ContainerPort int `json:"containerPort,omitempty"`
}

// MCPCall 一次 MCP 工具调用记录（mock=true 表示模拟调用——安装演示不真跑 docker）。
type MCPCall struct {
	Server string         `json:"server"`
	Tool   string         `json:"tool"`
	Args   map[string]any `json:"args,omitempty"`
	Mock   bool           `json:"mock"`
	Result string         `json:"result"`
	MS     int64          `json:"ms"`
}

// Step 安装步骤（phase=default-task 相位词：Analyzing/Planning/Executing/Verifying/Reporting）。
type Step struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Phase  string   `json:"phase"`
	Status string   `json:"status"` // pending|running|done|failed
	Detail string   `json:"detail,omitempty"`
	MCP    *MCPCall `json:"mcp,omitempty"`
	At     string   `json:"at,omitempty"`
}

// State 向导全量状态（落盘 setup.json——进程重启后仍可读回，不靠内存编造）。
type State struct {
	Initialized  bool        `json:"initialized"`
	Phase        string      `json:"phase"` // ""|Analyzing|Planning|Executing|Verifying|Reporting|Done|Failed
	Provider     ProviderCfg `json:"provider"`
	Target       string      `json:"target"`
	Scale        string      `json:"scale"`
	Components   []Component `json:"components,omitempty"`
	Steps        []Step      `json:"steps,omitempty"`
	Task         string      `json:"task,omitempty"`
	Run          int64       `json:"run,omitempty"` // default-task run 序号（#237：进度真值可下钻）
	SchemePath   string      `json:"schemePath,omitempty"`
	StartedAt    string      `json:"startedAt,omitempty"`
	FinishedAt   string      `json:"finishedAt,omitempty"`
	LastError    string      `json:"lastError,omitempty"`
	SecretMasked string      `json:"secretMasked,omitempty"` // 只回尾四位，值永不回显
}

// SecretWriter 秘密落库面（secretstore.Store 满足；nil=面缺席，向导回 503）。
type SecretWriter interface {
	Set(name, value string) error
}

// RunDriver 安装 run 驱动面（cored 装配；nil=不落 run 记录，setup.json 为唯一进度源）。
// 契约：Start 受理一条 default-task run；Advance 走引擎逐段推进并返回当前相位/状态
// （闸锚自动按「提交安装」这次人工批准续行）。实现不得在引擎锁内回调。
type RunDriver interface {
	Start(task, target, scale string) (int64, error)
	Advance(runID int64) (phase, status string)
	Snapshot(runID int64) (phase, status string)
}

// Applier 写路径（apply.Engine 的口面；Subject 留 nil=引擎本地信任，bootstrap 自写）。
type Applier interface {
	Apply(ctx context.Context, o *repository.Object, opt apply.Options) (*apply.Result, error)
}

// Service 向导服务（HTTP 面 + 安装执行体）。
type Service struct {
	mu        sync.Mutex
	Path      string // 状态落盘路径（<ops>/setup.json）
	SchemeDst string // 初始化落盘目标（--scheme 路径）
	Secrets   SecretWriter
	Applier   Applier
	Runs      RunDriver
	Exec      Executor // 真执行面（nil=模拟执行，mock=true 诚实标注）
	ExecMode  string   // 执行面模式（mock|docker；空=按 Exec 推断——#241 读面用）
	Client    *http.Client
	State     State
	now       func() time.Time
}

// New 构建向导服务（path/schemeDst 均可为空——空=只读演示面，落盘步骤诚实跳过）。
func New(path, schemeDst string, secrets SecretWriter, applier Applier) *Service {
	return &Service{Path: path, SchemeDst: schemeDst, Secrets: secrets, Applier: applier,
		Client: &http.Client{Timeout: 90 * time.Second}, now: time.Now}
}

// Load 读回落盘状态（文件缺席/损坏=零值 State，不报错——首启即零值）。
func (s *Service) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Path == "" {
		return nil
	}
	buf, err := os.ReadFile(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var st State
	if err := json.Unmarshal(buf, &st); err != nil {
		return nil // 损坏=按零值重来（不把坏文件当真相，也不阻塞首启）
	}
	s.State = st
	return nil
}

func (s *Service) save() {
	if s.Path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.Path), 0o755)
	buf, err := json.MarshalIndent(s.State, "", "  ")
	if err != nil {
		return
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, s.Path)
}

func (s *Service) stamp() string { return s.now().Format(time.RFC3339) }

// Snapshot 状态快照（HTTP 面 / 测试共用；秘密值只回尾四位）。
func (s *Service) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.State
	st.Provider.APIKey = ""
	return st
}

// ExecInfo 执行面读面投影（issue #241：页面/接口据此告诉用户「这次会不会真装」）。
// execReady=「真执行是否就绪」：mock 恒 false（只走流程），docker 以 socket 可连为准。
// 只回模式枚举 + 就绪布尔 + 人话原因，不回显部署侧 socket 路径（判据：展示投影，不泄资产）。
func (s *Service) ExecInfo() (mode string, ready bool, why string) {
	mode = s.ExecMode
	if mode == "" {
		if s.Exec == nil {
			mode = "mock"
		} else {
			mode = "docker"
		}
	}
	if mode != "docker" {
		return "mock", false, "部署未开 --install-exec=docker——模拟执行只走流程，不会实际安装"
	}
	if s.Exec == nil {
		return "docker", false, "真执行面未装配——检查 --install-exec=docker 启动参数"
	}
	if p, ok := s.Exec.(interface{ Ready() (bool, string) }); ok {
		r, w := p.Ready()
		return "docker", r, w
	}
	return "docker", true, ""
}

// ---------------------------------------------------------------- HTTP 面

// Register 挂载 /v1/setup/* 路由（console 同源直连；全部 JSON）。
func (s *Service) Register(mux *http.ServeMux) {
	// GET /v1/setup/state —— 向导读面：是否已初始化 + 已选组件 + 步骤进度。
	mux.HandleFunc("GET /v1/setup/state", func(w http.ResponseWriter, r *http.Request) {
		st := s.Snapshot()
		execMode, execReady, execWhy := s.ExecInfo()
		writeJSON(w, http.StatusOK, map[string]any{
			"initialized": st.Initialized,
			"execMode":    execMode,
			"execReady":   execReady,
			"execWhy":     execWhy,
			"phase":       st.Phase,
			"target":      st.Target,
			"scale":       st.Scale,
			"components":  st.Components,
			"steps":       st.Steps,
			"task":        st.Task,
			"run":         st.Run,
			"schemePath":  st.SchemePath,
			"secretMask":  st.SecretMasked,
			"lastError":   st.LastError,
			"needsSetup":  !st.Initialized,
		})
	})

	// POST /v1/setup/llm/test —— 用给定 key 打一次最小补全，返回延迟与回文（缺 key 即失败，不编造 ok）。
	mux.HandleFunc("POST /v1/setup/llm/test", func(w http.ResponseWriter, r *http.Request) {
		var req ProviderCfg
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体不是合法 JSON"})
			return
		}
		cfg := req.normalized()
		if !cfg.ready() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "baseUrl / apiKey / model 三项都要填"})
			return
		}
		start := time.Now()
		reply, err := s.chat(r.Context(), cfg, "你是连通性探针。只回复两个字：可以。", "ping", 24)
		cost := time.Since(start).Milliseconds()
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latencyMs": cost, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "latencyMs": cost, "model": cfg.Model,
			"reply": strings.TrimSpace(reply)})
	})

	// POST /v1/setup/guide —— LLM 解析安装指南 → 目标/规模追问 + 落地步骤骨架。
	mux.HandleFunc("POST /v1/setup/guide", func(w http.ResponseWriter, r *http.Request) {
		var req ProviderCfg
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
			return
		}
		cfg := req.normalized()
		if !cfg.ready() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "先配置并测通 key"})
			return
		}
		out, err := s.guide(r.Context(), cfg)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	})

	// POST /v1/setup/recommend —— 目标+规模 → 联网搜索 + LLM 归纳组件清单。
	mux.HandleFunc("POST /v1/setup/recommend", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProviderCfg
			Target string            `json:"target"`
			Scale  string            `json:"scale"`
			Extra  map[string]string `json:"extra"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
			return
		}
		cfg := req.ProviderCfg.normalized()
		if !cfg.ready() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "先配置并测通 key"})
			return
		}
		out, err := s.recommend(r.Context(), cfg, req.Target, req.Scale, req.Extra)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	})

	// POST /v1/setup/apply —— 提交：写 scheme + 落秘密 + 落 Provider/Task 对象 + 启动安装。
	mux.HandleFunc("POST /v1/setup/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProviderCfg
			Target     string      `json:"target"`
			Scale      string      `json:"scale"`
			Components []Component `json:"components"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
			return
		}
		cfg := req.ProviderCfg.normalized()
		if !cfg.ready() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "baseUrl / apiKey / model 三项都要填"})
			return
		}
		st, err := s.Apply(r.Context(), cfg, req.Target, req.Scale, req.Components)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": st})
	})

	// GET /v1/setup/install —— 安装进度（步骤 + MCP 调用记录）。
	mux.HandleFunc("GET /v1/setup/install", func(w http.ResponseWriter, r *http.Request) {
		st := s.Snapshot()
		execMode, execReady, execWhy := s.ExecInfo()
		writeJSON(w, http.StatusOK, map[string]any{
			"execMode": execMode, "execReady": execReady, "execWhy": execWhy,
			"phase": st.Phase, "steps": st.Steps, "task": st.Task, "run": st.Run,
			"startedAt": st.StartedAt, "finishedAt": st.FinishedAt, "lastError": st.LastError,
		})
	})
}

// ---------------------------------------------------------------- 核心动作

// Apply 一次提交：scheme 落盘 → 秘密 → Provider 对象 → Task 对象 → 后台安装。
// 顺序即审计顺序：任何一步失败都留 lastError 并回 502（不静默半成功）。
func (s *Service) Apply(ctx context.Context, cfg ProviderCfg, target, scale string, comps []Component) (State, error) {
	s.mu.Lock()
	if s.State.Initialized {
		st := s.State
		st.Provider.APIKey = ""
		s.mu.Unlock()
		return st, fmt.Errorf("已经初始化过（--scheme 已就位）；要重跑请删除 %s", s.Path)
	}
	s.mu.Unlock()

	// issue #241：真执行但 socket 不可用=提交前就报出来（不等第一步失败）；模拟模式不受影响。
	if mode, ready, why := s.ExecInfo(); mode == "docker" && !ready {
		return s.failState(fmt.Errorf("真执行不可用：%s", why))
	}

	if err := s.writeScheme(); err != nil {
		return s.failState(err)
	}
	if s.Secrets == nil {
		return s.failState(fmt.Errorf("秘密库未装配（cored 缺 --secrets-db）"))
	}
	if err := s.Secrets.Set(SecretName, cfg.APIKey); err != nil {
		return s.failState(fmt.Errorf("密钥落库失败——%w", err))
	}
	if s.Applier == nil {
		return s.failState(fmt.Errorf("apply 引擎未装配（cored 只读模式）"))
	}
	if err := s.applyProvider(ctx, cfg); err != nil {
		return s.failState(fmt.Errorf("Provider 对象落库失败——%w", err))
	}
	if len(comps) == 0 {
		comps = DefaultComponents()
	}
	taskName := "install-" + s.now().Format("20060102-150405")
	if err := s.applyTask(ctx, taskName, target, scale, comps); err != nil {
		return s.failState(fmt.Errorf("Task 对象落库失败——%w", err))
	}

	runID := int64(0)
	if s.Runs != nil {
		if id, err := s.Runs.Start(taskName, target, scale); err == nil {
			runID = id
		} else {
			fmt.Fprintf(os.Stderr, "cored: 安装 run 未起（%v）——安装照跑，run 记录缺席\n", err)
		}
	}

	s.mu.Lock()
	s.State.Initialized = true
	s.State.Run = runID
	s.State.Provider = cfg
	s.State.Provider.APIKey = ""
	s.State.SecretMasked = maskSecret(cfg.APIKey)
	s.State.Target = target
	s.State.Scale = scale
	s.State.Components = comps
	s.State.Task = taskName
	s.State.SchemePath = s.SchemeDst
	s.State.Phase = "Analyzing"
	s.State.StartedAt = s.stamp()
	s.State.Steps = BuildSteps(comps)
	s.State.LastError = ""
	s.save()
	st := s.State
	s.mu.Unlock()

	go s.runInstall()
	return st, nil
}

func (s *Service) failState(err error) (State, error) {
	s.mu.Lock()
	s.State.LastError = err.Error()
	s.State.Phase = "Failed"
	s.save()
	st := s.State
	s.mu.Unlock()
	st.Provider.APIKey = ""
	return st, err
}

// writeScheme 把内置 scheme 写到 --scheme 路径（已存在=不覆盖，尊重存量配置）。
func (s *Service) writeScheme() error {
	if s.SchemeDst == "" {
		return fmt.Errorf("未声明 scheme 落盘路径（cored 未给 --scheme）")
	}
	if _, err := os.Stat(s.SchemeDst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.SchemeDst), 0o755); err != nil {
		return fmt.Errorf("建 scheme 目录失败——%w", err)
	}
	if err := os.WriteFile(s.SchemeDst, defaultSchemeBytes, 0o644); err != nil {
		return fmt.Errorf("写 scheme 失败——%w", err)
	}
	return nil
}

func (s *Service) applyProvider(ctx context.Context, cfg ProviderCfg) error {
	yaml := fmt.Sprintf(`apiVersion: core/v1
kind: Provider
metadata:
  name: %s
  scope: global
spec:
  kind: llm
  trustLevel: trusted
  auth:
    scheme: bearer
    secret:
      source: secret:%s
      rotation: manual
  config:
    baseUrl: %q
    defaultModel: %s
    models: [%s]
    modelTiers:
      low: %s
      standard: %s
      high: %s
`, ProviderName, SecretName, cfg.BaseURL, cfg.Model, cfg.Model, cfg.Model, cfg.Model, cfg.Model)
	_, err := s.Applier.Apply(ctx, &repository.Object{Kind: "Provider", Scope: "global", Name: ProviderName,
		Content: []byte(yaml)}, apply.Options{FieldManager: "setup", ReasonRef: "setup/apply"})
	return err
}

func (s *Service) applyTask(ctx context.Context, name, target, scale string, comps []Component) error {
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: Task\nmetadata:\n  name: " + name + "\n  scope: global\n")
	b.WriteString("spec:\n  title: \"" + escapeYAML("首次安装（"+target+" / "+scale+"）") + "\"\n")
	b.WriteString("  summary: \"" + escapeYAML("安装向导提交：按 default-task 相位落 "+fmt.Sprint(len(comps))+" 个组件") + "\"\n")
	b.WriteString("  source: manual\n  priority: high\n  agent: " + ProviderName + "\n")
	b.WriteString("status:\n  phase: queued\n  attempts: 0\n  lastAction: 已受理，等安装步骤推进\n")
	_, err := s.Applier.Apply(ctx, &repository.Object{Kind: "Task", Scope: "global", Name: name,
		Content: []byte(b.String())}, apply.Options{FieldManager: "setup", ReasonRef: "setup/apply"})
	return err
}

// runInstall 按 default-task 相位推进安装（MCP 模拟调用；每步落盘可读）。
func (s *Service) runInstall() {
	// 相位与 default-task run 同步推进（#237）：每一步先记向导相位，再把 run 推到同一相位。
	s.enterPhase("Analyzing", "解析安装目标与规模", 400*time.Millisecond)
	s.enterPhase("Planning", "把组件拆成可执行步骤", 300*time.Millisecond)
	s.enterPhase("Executing", "逐步执行安装步骤（MCP 模拟调用）", 0)
	for i := range s.Snapshot().Steps {
		if !s.runStep(i) {
			s.mu.Lock()
			s.State.Phase = "Failed"
			s.State.FinishedAt = s.stamp()
			s.save()
			s.mu.Unlock()
			return // 失败停在该步：不往下走、不假装装好（#238）
		}
	}
	s.enterPhase("Verifying", "健康探查与版本核对", 300*time.Millisecond)
	s.enterPhase("Reporting", "写安装报告", 200*time.Millisecond)

	s.mu.Lock()
	s.State.Phase = "Done"
	s.State.FinishedAt = s.stamp()
	s.save()
	s.mu.Unlock()
}

// enterPhase 记向导相位并把 run 推到同一相位（run 缺席=只记向导相位，诚实降级）。
func (s *Service) enterPhase(phase, detail string, pause time.Duration) {
	s.setPhase(phase, detail)
	if s.Runs != nil {
		runID := s.Snapshot().Run
		// 引擎每次 Advance 只走一步（途中可能落 AwaitingApproval 闸锚再续行），最多试 4 次对齐。
		for i := 0; i < 4; i++ {
			got, _ := s.Runs.Advance(runID)
			if got == strings.ToLower(phase) || got == phase {
				break
			}
			if i == 3 {
				fmt.Fprintf(os.Stderr, "cored: 安装 run 相位未对齐（want=%s got=%s）\n", phase, got)
			}
		}
	}
	if pause > 0 {
		time.Sleep(pause)
	}
}

func (s *Service) setPhase(phase, detail string) {
	s.mu.Lock()
	s.State.Phase = phase
	s.State.Steps = append(s.State.Steps, Step{ID: "phase-" + strings.ToLower(phase), Title: detail,
		Phase: phase, Status: "done", At: s.stamp(),
		MCP: &MCPCall{Server: "core", Tool: "phase.advance", Args: map[string]any{"phase": phase},
			Mock: true, Result: "ok", MS: 0}})
	s.save()
	s.mu.Unlock()
}

// runStep 执行单步：标 running → 调执行面（有 Exec=真动作，无=模拟）→ 标 done/failed。
// 返回 false=失败（整体 Failed，停在该步）。
func (s *Service) runStep(i int) bool {
	s.mu.Lock()
	if i < 0 || i >= len(s.State.Steps) {
		s.mu.Unlock()
		return true
	}
	s.State.Steps[i].Status = "running"
	step := s.State.Steps[i]
	comp := componentOfLocked(s.State.Components, step.ID) // 持锁内解析（不可再取锁——非重入）
	exec := s.Exec
	s.save()
	s.mu.Unlock()

	call := step.MCP
	if call == nil {
		call = &MCPCall{Server: "docker", Tool: "compose.up", Args: map[string]any{"step": step.ID}, Mock: true}
	}

	start := time.Now()
	result, err := "", error(nil)
	if exec == nil {
		time.Sleep(250 * time.Millisecond)
		result = "ok(mock)"
	} else {
		call.Mock = false
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		switch {
		case strings.HasSuffix(step.ID, "/pull"):
			result, err = exec.Pull(ctx, comp.Image)
		case strings.HasSuffix(step.ID, "/up"):
			result, err = exec.Up(ctx, comp)
		case strings.HasSuffix(step.ID, "/health"):
			result, err = exec.Health(ctx, comp)
		default:
			result = "无对应执行动作（跳过）"
		}
	}
	call.MS = time.Since(start).Milliseconds()
	call.Result = clip(result, 300)

	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	if i < len(s.State.Steps) {
		s.State.Steps[i].MCP = call
		s.State.Steps[i].At = s.stamp()
		if err != nil {
			s.State.Steps[i].Status = "failed"
			s.State.Steps[i].Detail = err.Error()
			s.State.LastError = step.Title + " 失败：" + err.Error()
			return false
		}
		s.State.Steps[i].Status = "done"
	}
	return true
}

// componentOfLocked 步骤 id（<name>/<action>）→ 组件（调用方已持 s.mu——本函数不再取锁，
// 重入会死锁：2026-12-02 实测安装一跑 /v1/setup/state 全挂，就是这里递归取锁）。
func componentOfLocked(comps []Component, id string) Component {
	name := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(id, "/pull"), "/up"), "/health")
	for _, c := range comps {
		if c.Name == name {
			return c
		}
	}
	return Component{Name: name}
}

// BuildSteps 组件 → 安装步骤（三拍：取镜像 / 起服务 / 健康探查；相位词与 default-task 同名）。
func BuildSteps(comps []Component) []Step {
	out := make([]Step, 0, len(comps)*3)
	for _, c := range comps {
		image := c.Image
		if image == "" {
			image = c.Name
		}
		out = append(out,
			Step{ID: c.Name + "/pull", Title: "取镜像 " + image, Phase: "Executing", Status: "pending",
				Detail: c.Why,
				MCP:    &MCPCall{Server: "docker", Tool: "image.pull", Args: map[string]any{"image": image}, Mock: true}},
			Step{ID: c.Name + "/up", Title: "起服务 " + c.Name, Phase: "Executing", Status: "pending",
				MCP: &MCPCall{Server: "docker", Tool: "compose.up", Args: map[string]any{"service": c.Name, "ports": c.Ports}, Mock: true}},
			Step{ID: c.Name + "/health", Title: "健康探查 " + c.Name, Phase: "Verifying", Status: "pending",
				MCP: &MCPCall{Server: "http", Tool: "health.probe", Args: map[string]any{"service": c.Name, "ports": c.Ports}, Mock: true}},
		)
	}
	return out
}

// DefaultComponents 无推荐时的保守缺省（只装跑起来必需的两件，不臆造豪华清单）。
func DefaultComponents() []Component {
	return []Component{
		{Name: "cored", Why: "核心进程（本机已在跑）", Image: "ghcr.io/friddle-self-recursive-agent/cored:latest", Ports: []int{36711}},
		{Name: "docs", Why: "文档库（sqlite 后端，随 cored 落盘）", Image: "local/sqlite", Size: "<1G"},
	}
}

// ---------------------------------------------------------------- LLM

// chat 一次 OpenAI 兼容补全（baseUrl 已含 /v1 前缀；返回首个 choice 的 content）。
func (s *Service) chat(ctx context.Context, cfg ProviderCfg, sys, user string, maxTokens int) (string, error) {
	payload := map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": user},
		},
		"temperature": 0.2,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	cli := s.Client
	if cfg.Insecure {
		cli = &http.Client{Timeout: 90 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("连不上模型端点——%w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("模型端点回 %d：%s", resp.StatusCode, clip(string(body), 300))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("模型端点回包不是 JSON——%s", clip(string(body), 200))
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("模型端点没给 choices——%s", clip(string(body), 200))
	}
	return out.Choices[0].Message.Content, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func maskSecret(k string) string {
	if len(k) <= 4 {
		return "****"
	}
	return "****" + k[len(k)-4:]
}

func escapeYAML(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "\"", "\\\"")
}

var jsonBlockRe = regexp.MustCompile(`(?s)\{.*\}`)

// parseJSONBlock 从 LLM 回文里抠出首个 JSON 对象（模型常带解释文字/代码围栏）。
func parseJSONBlock(s string, v any) error {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(strings.TrimSpace(t), "```")
	if err := json.Unmarshal([]byte(strings.TrimSpace(t)), v); err != nil {
		m := jsonBlockRe.FindString(t)
		if m == "" {
			return fmt.Errorf("回文里没有 JSON：%s", clip(t, 200))
		}
		if err2 := json.Unmarshal([]byte(m), v); err2 != nil {
			return fmt.Errorf("回文 JSON 解析失败：%s", clip(m, 200))
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
