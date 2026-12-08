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
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/install"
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
	// connection reset）。空=与 Ports 同号（自研组件自带端口约定时不用填）；#240 推荐面会按
	// 已知镜像补成真实容器端口（nginx=80 等），不让用户自己猜。
	ContainerPort int `json:"containerPort,omitempty"`
	// Volumes 宿主机/命名卷 → 容器路径的 bind 串（"name:/data:ro" 或 "/host:/data"）。
	// #240：卷随组件走，不能等真装时才发现数据没落盘。
	Volumes []string `json:"volumes,omitempty"`
	// Env 容器环境变量（"K=V"）。#240：与 volumes 一样是「可执行规格」的一部分。
	// #249：代理（HTTPS_PROXY/NO_PROXY）等宿主侧网络配置也走这里，安装前页面可改。
	Env []string `json:"env,omitempty"`
	// ExtraHosts 容器 /etc/hosts 额外条目（"host:ip"，Docker HostConfig.ExtraHosts；#249）。
	// 内网/隧道端点必须靠它指到宿主可达地址，否则新实例解析到不可直连的内网 IP。
	ExtraHosts []string `json:"extraHosts,omitempty"`
	// ExtraNetworks 非 host 网络模式下额外接入的 Docker 网络（#249；host 模式忽略并标黄）。
	ExtraNetworks []string `json:"extraNetworks,omitempty"`
	// HealthPath 健康检查 HTTP 路径（缺省 "/"；"-"=只验容器在跑，如 redis/postgres）。
	HealthPath string `json:"healthPath,omitempty"`
	// ImageState 推荐/校验时的镜像可拉取性（ok|missing|unknown；#240 提交前预检）。
	ImageState string `json:"imageState,omitempty"`
	// Warnings 规范化时自动修正/无法确认的项（端口被占已移除、镜像未校验等）——页面标黄可改。
	Warnings []string `json:"warnings,omitempty"`
	// Command 覆盖镜像 CMD（自装模板的 --docs/--scheme 等必需旗标；#243）。
	Command []string `json:"command,omitempty"`
	// NetworkMode 容器网络模式（自装模板=host：cored 直接听宿主 36711；#243）。
	NetworkMode string `json:"networkMode,omitempty"`
	// ImageDigest CI 产物 digest（sha256:...；随 self-install 模板走，避免 latest 漂移；#243）。
	ImageDigest string `json:"imageDigest,omitempty"`
	// SelfInstall 内置自装模板（向导第 4 步置顶、默认勾选；不是模型现编）。
	SelfInstall bool `json:"selfInstall,omitempty"`
	// Builtin 内置模板（页面/接口据此标注「内置」；SelfInstall 的通用词）。
	Builtin bool `json:"builtin,omitempty"`
	// Upgrade 升级语义（先停旧保留 -prev、起新、健康通过后清理；#243）。
	Upgrade bool `json:"upgrade,omitempty"`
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
	Status string   `json:"status"` // pending|running|done|failed|rolled-back
	Detail string   `json:"detail,omitempty"`
	MCP    *MCPCall `json:"mcp,omitempty"`
	At     string   `json:"at,omitempty"`
}

// 回滚策略词（TaskScheme 既有四类：#42 规则 19——never|auto|ask|by-step；本向导缺省 auto）。
// by-step 在本向导语义=逐组件/逐步骤回滚（auto 的同义收窄），仍走同一执行面不另造状态。
const (
	RollbackPolicyNever  = "never"
	RollbackPolicyAuto   = "auto"
	RollbackPolicyAsk    = "ask"
	RollbackPolicyByStep = "by-step"
)

// NormalizeRollbackPolicy 缺省 auto；未知词形显式拒绝（不静默降级成自动删容器）。
func NormalizeRollbackPolicy(p string) (string, error) {
	switch strings.TrimSpace(p) {
	case "":
		return RollbackPolicyAuto, nil
	case RollbackPolicyNever:
		return RollbackPolicyNever, nil
	case RollbackPolicyAuto:
		return RollbackPolicyAuto, nil
	case RollbackPolicyAsk:
		return RollbackPolicyAsk, nil
	case RollbackPolicyByStep:
		return RollbackPolicyByStep, nil
	default:
		return "", fmt.Errorf("rollbackPolicy=%q 不合法（never|auto|ask|by-step）", p)
	}
}

// RollbackItem 一次补偿动作（容器/镜像/标记）——页面与 run history 的证据行。
type RollbackItem struct {
	StepID string `json:"stepId"`
	Action string `json:"action"` // container.remove|image.remove|mark
	Target string `json:"target"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Mock   bool   `json:"mock,omitempty"`
}

// RollbackReport 失败补偿投影（不新造状态机：策略/动作/计数都是 setup.json 的可读投影）。
type RollbackReport struct {
	Policy             string         `json:"policy"`
	Pending            bool           `json:"pending,omitempty"` // ask：等人确认再回滚
	Skipped            bool           `json:"skipped,omitempty"` // never：按策略保留
	Mock               bool           `json:"mock,omitempty"`    // 模拟执行面：动作是标记不是真删
	Containers         int            `json:"containers"`        // 已回滚（或 ask/never 保留待处理）容器数
	Images             int            `json:"images"`            // 已回滚（或 ask/never 保留待处理）镜像数
	RetainedContainers int            `json:"retainedContainers,omitempty"`
	RetainedImages     int            `json:"retainedImages,omitempty"`
	Items              []RollbackItem `json:"items,omitempty"`
	Errors             []string       `json:"errors,omitempty"`
	At                 string         `json:"at,omitempty"`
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
	// RollbackPolicy 失败补偿策略（never|auto|ask|by-step；缺省 auto——#242）。
	RollbackPolicy string `json:"rollbackPolicy,omitempty"`
	// Rollback 最近一次失败补偿投影（已回滚/待确认/按策略保留；nil=没失败过或被重试清空）。
	Rollback *RollbackReport `json:"rollback,omitempty"`
	// OwnedImages 本向导拉取的镜像（pull 前不存在=true）——回滚只删自己拉下来的层，
	// 不碰宿主既有镜像（安全红线）。旧状态无此键=不删（诚实保守）。
	OwnedImages map[string]bool `json:"ownedImages,omitempty"`
	// Upgrade 本次是升级（已装机器再装本系统自身；#243）——页面据此说「升级」而非「首次安装」。
	Upgrade bool `json:"upgrade,omitempty"`
	// Network 本次安装消费的全局网络出口/镜像源投影（#250；零凭据，页面可解释）。
	Network NetworkConfig `json:"network,omitempty"`
	// DefaultConnectors 首次安装默认注册在册的第三方连接器清单（#346：如 connectops-ldap）。
	DefaultConnectors []string `json:"defaultConnectors,omitempty"`
	// Running 安装执行中（不落盘——进程内并发闸的可读投影；HTTP 面显式回写）。
	Running bool `json:"-"`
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
	// Record 往该 run 的 history 追加一行（on=rollback/retry，note=回了什么/从哪步重试）——
	// 沿用既有 run 历史，不自造第二套状态。
	Record(runID int64, on, note string) error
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
	Objects   ObjectReader // 全局 Provider(kind=network)/MirrorSource 读面（#250；nil=不消费）
	Runs      RunDriver
	Exec      Executor // 真执行面（nil=模拟执行，mock=true 诚实标注）
	ExecMode  string   // 执行面模式（mock|docker；空=按 Exec 推断——#241 读面用）
	Client    *http.Client
	State     State
	now       func() time.Time

	installing bool // 执行中并发闸（Apply 起跑/Retry 起跑；失败补偿与重试互斥）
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

// Snapshot 状态快照（HTTP 面 / 测试共用；秘密值只回尾四位）。深拷贝切片/指针，
// 避免返回后安装 goroutine 继续改 State 与 JSON 编码并发读写同一底层数组。
func (s *Service) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := cloneState(s.State)
	st.Provider.APIKey = ""
	return st
}

func cloneState(in State) State {
	st := in
	st.Components = append([]Component(nil), in.Components...)
	for i := range st.Components {
		st.Components[i].Ports = append([]int(nil), st.Components[i].Ports...)
	}
	st.Steps = append([]Step(nil), in.Steps...)
	for i := range st.Steps {
		if in.Steps[i].MCP != nil {
			call := *in.Steps[i].MCP
			if call.Args != nil {
				args := make(map[string]any, len(call.Args))
				for k, v := range call.Args {
					args[k] = v
				}
				call.Args = args
			}
			st.Steps[i].MCP = &call
		}
	}
	if in.OwnedImages != nil {
		st.OwnedImages = make(map[string]bool, len(in.OwnedImages))
		for k, v := range in.OwnedImages {
			st.OwnedImages[k] = v
		}
	}
	if in.Rollback != nil {
		rb := *in.Rollback
		rb.Items = append([]RollbackItem(nil), in.Rollback.Items...)
		rb.Errors = append([]string(nil), in.Rollback.Errors...)
		st.Rollback = &rb
	}
	st.DefaultConnectors = append([]string(nil), in.DefaultConnectors...)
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
		// #253：needsSetup 判「部署确实不可用」，不是「向导没跑过」——存量部署
		// （scheme 已就位 + Provider/secret 可用）升级后不再被向导劫持。
		verdict := s.DeploymentVerdict(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"initialized":    verdict.Initialized,
			"execMode":       execMode,
			"execReady":      execReady,
			"execWhy":        execWhy,
			"phase":          st.Phase,
			"target":         st.Target,
			"scale":          st.Scale,
			"components":     st.Components,
			"steps":          st.Steps,
			"task":           st.Task,
			"run":            st.Run,
			"schemePath":     st.SchemePath,
			"secretMask":     st.SecretMasked,
			"lastError":      st.LastError,
			"needsSetup":     !verdict.Initialized,
			"why":            verdict.Why,
			"rollbackPolicy": st.RollbackPolicy,
			"rollback":       st.Rollback,
			"upgrade":        st.Upgrade,
			"running":        st.Running,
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

	// POST /v1/setup/components/validate —— 第 4 步就地改参数后的复验（#240）：镜像可拉取性 +
	// 容器端口/健康路径补全 + 宿主端口冲突。不写盘、不启动安装，页面据此标红/标黄。
	mux.HandleFunc("POST /v1/setup/components/validate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Components []Component `json:"components"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体不是合法 JSON"})
			return
		}
		comps, problems := s.normalizeComponents(r.Context(), req.Components)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": len(problems) == 0, "components": comps, "errors": problems,
		})
	})

	// POST /v1/setup/netcheck —— 网络自检（#249）：GET <baseUrl>/models，只验路径不读 key。
	// 新实例装完后由安装器调用这个面，检查才真的走新容器的 extraHosts/代理 env。
	mux.HandleFunc("POST /v1/setup/netcheck", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			BaseURL  string `json:"baseUrl"`
			Insecure bool   `json:"insecure"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体不是合法 JSON"})
			return
		}
		res := s.probeNetwork(r.Context(), req.BaseURL, req.Insecure)
		writeJSON(w, http.StatusOK, res)
	})

	// POST /v1/setup/apply —— 提交：写 scheme + 落秘密 + 落 Provider/Task 对象 + 启动安装。
	mux.HandleFunc("POST /v1/setup/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProviderCfg
			Target         string      `json:"target"`
			Scale          string      `json:"scale"`
			Components     []Component `json:"components"`
			RollbackPolicy string      `json:"rollbackPolicy"`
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
		policy, err := NormalizeRollbackPolicy(req.RollbackPolicy)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		st, err := s.Apply(r.Context(), cfg, req.Target, req.Scale, req.Components, policy)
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
			"rollbackPolicy": st.RollbackPolicy, "rollback": st.Rollback, "upgrade": st.Upgrade, "running": st.Running,
		})
	})

	// POST /v1/setup/retry —— 从失败步起重跑（已成功的步骤不重跑；已回滚的前置步骤会补齐）。
	mux.HandleFunc("POST /v1/setup/retry", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			StepID string `json:"stepId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		st, err := s.Retry(req.StepID)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": st})
	})

	// POST /v1/setup/upgrade —— 已装机器上再装本系统自身（#243）：拉新镜像 → 停旧保留
	// -prev → 起新 → 健康通过 → 清理旧容器；页面按钮本身就是停机窗口确认。
	mux.HandleFunc("POST /v1/setup/upgrade", func(w http.ResponseWriter, r *http.Request) {
		st, err := s.Upgrade(r.Context())
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": st})
	})

	// POST /v1/setup/rollback —— ask 策略下人工确认回滚（auto 失败时已自动执行）。
	mux.HandleFunc("POST /v1/setup/rollback", func(w http.ResponseWriter, r *http.Request) {
		st, err := s.RollbackNow()
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": st})
	})
}

// ---------------------------------------------------------------- 核心动作

// Apply 一次提交：scheme 落盘 → 秘密 → Provider 对象 → Task 对象 → 后台安装。
// 顺序即审计顺序：任何一步失败都留 lastError 并回 502（不静默半成功）。
func (s *Service) Apply(ctx context.Context, cfg ProviderCfg, target, scale string, comps []Component, rollbackPolicy string) (State, error) {
	policy, err := NormalizeRollbackPolicy(rollbackPolicy)
	if err != nil {
		return s.failState(err)
	}
	s.mu.Lock()
	if s.State.Initialized {
		st := cloneState(s.State)
		st.Provider.APIKey = ""
		s.mu.Unlock()
		return st, fmt.Errorf("已经初始化过（--scheme 已就位）；要重跑请删除 %s", s.Path)
	}
	s.mu.Unlock()

	// issue #241：真执行但 socket 不可用=提交前就报出来（不等第一步失败）；模拟模式不受影响。
	if mode, ready, why := s.ExecInfo(); mode == "docker" && !ready {
		return s.failState(fmt.Errorf("真执行不可用：%s", why))
	}

	// issue #240：组件必须是可执行规格——镜像不存在/名字空的硬阻塞项在写任何状态前就拒绝；
	// 端口冲突/容器端口/健康路径的自动修正写进 Warnings 随 State 回页面。
	if len(comps) == 0 {
		comps = DefaultComponents()
	}
	var problems []string
	comps, problems = s.normalizeComponents(ctx, comps)
	if len(problems) > 0 {
		return s.failState(fmt.Errorf("组件不可安装：%s；请在推荐页改镜像/端口后重试", strings.Join(problems, "；")))
	}
	// #250：全局网络出口/镜像源在写任务前解析并落到组件 Env/执行面（对象缺席=零注入）。
	network := s.resolveNetwork(ctx)
	comps = applyNetworkToComponents(comps, network)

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
	taskName := "install-" + s.now().Format("20060102-150405")
	if err := s.applyTask(ctx, taskName, target, scale, comps); err != nil {
		return s.failState(fmt.Errorf("Task 对象落库失败——%w", err))
	}
	// #346：新装环境按 connectors 清单默认注册已启用的第三方连接器（如 connectops-ldap），
	// 不再依赖官方镜像自带清单，装完即默认在册可用。
	defaultConns, err := s.applyDefaultConnectors(ctx)
	if err != nil {
		return s.failState(fmt.Errorf("默认连接器（ConnectorOps）落库失败——%w", err))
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
	s.State.RollbackPolicy = policy
	s.State.Rollback = nil
	s.State.OwnedImages = map[string]bool{}
	s.State.Network = network
	s.State.DefaultConnectors = defaultConns
	s.State.Upgrade = false
	s.State.Running = true
	s.installing = true
	s.save()
	st := cloneState(s.State)
	s.mu.Unlock()

	go s.runInstall()
	return st, nil
}

func (s *Service) failState(err error) (State, error) {
	s.mu.Lock()
	s.State.LastError = err.Error()
	s.State.Phase = "Failed"
	s.save()
	st := cloneState(s.State)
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

// applyDefaultConnectors 把 connectors 清单中默认启用的第三方连接器（如 connectops-ldap）
// 落库为 ConnectorOps 声明对象（issue #346：新装环境默认在册可用）。
func (s *Service) applyDefaultConnectors(ctx context.Context) ([]string, error) {
	manifest, err := install.DefaultConnectorsManifest()
	if err != nil {
		return nil, err
	}
	entries := manifest.EnabledThirdParty()
	seeded := make([]string, 0, len(entries))
	for _, entry := range entries {
		scope := strings.TrimSpace(entry.Scope)
		if scope == "" {
			scope = "global"
		}
		yamlDoc := install.ConnectorOpsObjectYAML(entry, "")
		if _, err := s.Applier.Apply(ctx, &repository.Object{
			Kind:    "ConnectorOps",
			Scope:   scope,
			Name:    entry.Name,
			Content: []byte(yamlDoc),
		}, apply.Options{FieldManager: "setup", ReasonRef: "setup/default-connectors"}); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", scope, entry.Name, err)
		}
		seeded = append(seeded, entry.Name)
	}
	return seeded, nil
}

// runInstall 按 default-task 相位推进安装（MCP 模拟调用；每步落盘可读）。
func (s *Service) runInstall() {
	// 相位与 default-task run 同步推进（#237）：每一步先记向导相位，再把 run 推到同一相位。
	s.enterPhase("Analyzing", "解析安装目标与规模", 400*time.Millisecond)
	s.enterPhase("Planning", "把组件拆成可执行步骤", 300*time.Millisecond)
	s.enterPhase("Executing", "逐步执行安装步骤（MCP 模拟调用）", 0)
	s.runStepsFrom(0)
}

// runStepsFrom 从 start 起顺序执行剩余步骤；失败即停、按策略补偿（#238 失败停在该步 + #242
// 回滚/留痕/可重试）。成功走完 Verifying/Reporting 后落 Done。
func (s *Service) runStepsFrom(start int) {
	s.mu.Lock()
	total := len(s.State.Steps)
	s.mu.Unlock()
	for i := start; i < total; i++ {
		if !s.runStep(i) {
			s.finishFailed(i)
			return
		}
	}
	s.enterPhase("Verifying", "健康探查与版本核对", 300*time.Millisecond)
	s.enterPhase("Reporting", "写安装报告", 200*time.Millisecond)

	s.mu.Lock()
	s.State.Phase = "Done"
	s.State.FinishedAt = s.stamp()
	s.State.Running = false
	s.installing = false
	s.save()
	s.mu.Unlock()
}

// finishFailed 失败收口：相位 Failed → 按 rollbackPolicy 补偿（auto 立即回滚；ask 等人确认；
// never 保留并显示）→ 记录 run history。补偿执行期间 installing 保持 true（重试不能抢跑）。
func (s *Service) finishFailed(failedIdx int) {
	s.mu.Lock()
	// #243 自升级：助手容器可能已经/正在切换容器（父进程即将被停）。此时不能按普通失败
	// 回滚——否则会把助手刚起的新容器删掉、甚至误删仍在原名的旧容器。以助手结果标记为准。
	if s.State.Upgrade {
		if text, path := s.upgradeResultText(); text != "" {
			if text == "ok" {
				for i := range s.State.Steps {
					if s.State.Steps[i].Status == "failed" {
						continue
					}
					s.State.Steps[i].Status = "done"
					s.State.Steps[i].At = s.stamp()
				}
				s.State.Phase = "Done"
				s.State.FinishedAt = s.stamp()
				s.State.Running = false
				s.installing = false
				s.State.LastError = ""
				_ = os.Remove(path)
				s.save()
				s.mu.Unlock()
				go s.cleanupUpgradeArtifacts()
				return
			}
			if strings.HasPrefix(text, "failed:") {
				s.State.Phase = "Failed"
				s.State.LastError = strings.TrimPrefix(text, "failed: ")
				s.State.FinishedAt = s.stamp()
				s.State.Running = false
				s.installing = false
				_ = os.Remove(path)
				s.save()
				s.mu.Unlock()
				return
			}
			// pending：切换进行中，交给新 cored 的 RecoverUpgrade 收口；父进程不再回滚。
			s.State.Running = false
			s.installing = false
			s.save()
			s.mu.Unlock()
			return
		}
	}
	s.State.Phase = "Failed"
	s.State.FinishedAt = s.stamp()
	s.State.Running = true // 补偿动作仍在本拍执行面内
	policy := s.State.RollbackPolicy
	if policy == "" {
		policy = RollbackPolicyAuto
	}
	s.save()
	s.mu.Unlock()

	switch policy {
	case RollbackPolicyNever:
		s.recordRollbackSkip(failedIdx, policy)
	case RollbackPolicyAsk:
		s.recordRollbackPending(failedIdx, policy)
	default:
		s.performRollback(failedIdx, policy)
	}

	s.mu.Lock()
	s.State.Running = false
	s.installing = false
	s.save()
	s.mu.Unlock()
}

// rollbackTarget 一条补偿动作（按步骤逆序执行：容器先删、镜像只删自己拉的）。
type rollbackTarget struct {
	idx        int // 动作步骤下标
	markIdx    int // 同组件健康探查步骤（容器删除成功后一并标 rolled-back；-1=无）
	stepID     string
	action     string // container.remove|image.remove
	target     string
	comp       Component
	keepStatus bool // 失败步骤本身只清理资源、保留 failed（红色失败证据不抹掉）
}

// rollbackPlanLocked 失败补偿计划（调用方持 s.mu）：
//   - 已成功（done）的 /up → 删容器（cored-inst-* 前缀，绝不碰宿主其它容器）；
//   - 已成功（done）的 /pull → **保留镜像**（重试不重跑已成功的拉取；镜像只是缓存不占运行面）；
//   - 已成功（done）的 /health → 随同组件容器回滚标 rolled-back（无独立资源）；
//   - 失败（failed）的 /pull → 清理半截镜像层（仅本向导拉取过、且拉取前不存在时才删）。
//
// 返回计划 + 容器/镜像资源总数（never/ask 用它显示「保留 N 项」）。
func (s *Service) rollbackPlanLocked(failedIdx int) ([]rollbackTarget, int, int) {
	var out []rollbackTarget
	containers, images := 0, 0
	for i := failedIdx - 1; i >= 0; i-- {
		if i >= len(s.State.Steps) || s.State.Steps[i].Status != "done" {
			continue
		}
		id := s.State.Steps[i].ID
		comp := componentOfLocked(s.State.Components, id)
		if strings.HasSuffix(id, "/up") {
			containers++
			mark := -1
			if i+1 < len(s.State.Steps) && strings.HasSuffix(s.State.Steps[i+1].ID, "/health") &&
				s.State.Steps[i+1].Status == "done" {
				mark = i + 1
			}
			out = append(out, rollbackTarget{idx: i, markIdx: mark, stepID: id,
				action: "container.remove", target: containerName(comp), comp: comp})
			if comp.Upgrade {
				// #243：升级失败恢复上一版本——先删新容器，再把 -prev 改回原名并启动。
				out = append(out, rollbackTarget{idx: i, markIdx: -1, stepID: id,
					action: "container.restore", target: containerName(comp) + "-prev", comp: comp})
			}
		}
	}
	// 失败步骤本身也可能留下资源：起服务失败=容器已 create 但 start 失败（必须 rm）；
	// 拉取失败=半截镜像层（只在「本向导拉取前不存在」时清理，不碰宿主既有镜像）。
	if failedIdx >= 0 && failedIdx < len(s.State.Steps) {
		st := s.State.Steps[failedIdx]
		if st.Status == "failed" {
			comp := componentOfLocked(s.State.Components, st.ID)
			switch {
			case strings.HasSuffix(st.ID, "/up"):
				if comp.Upgrade {
					// 升级起服务失败时 Up 自己负责删新容器/保留旧容器（-prev）；这里只做
					// restore（prev 不存在=旧容器仍在原名，RestorePrevious 会 no-op，绝不误删）。
					out = append(out, rollbackTarget{idx: failedIdx, markIdx: -1, stepID: st.ID,
						action: "container.restore", target: containerName(comp) + "-prev", comp: comp, keepStatus: true})
				} else {
					containers++
					out = append(out, rollbackTarget{idx: failedIdx, markIdx: -1, stepID: st.ID,
						action: "container.remove", target: containerName(comp), comp: comp, keepStatus: true})
				}
			case strings.HasSuffix(st.ID, "/pull"):
				img := imageOf(comp)
				if s.State.OwnedImages[img] {
					images++
					out = append(out, rollbackTarget{idx: failedIdx, markIdx: -1, stepID: st.ID,
						action: "image.remove", target: img, comp: comp, keepStatus: true})
				}
			}
		}
	}
	return out, containers, images
}

// performRollback 执行补偿计划并落 setup 步骤状态 + run history（不持锁做网络动作）。
// policy=auto/by-step 走同一执行面；ask 人工确认后也走这里（只是触发时机不同）。
func (s *Service) performRollback(failedIdx int, policy string) {
	s.mu.Lock()
	plan, containers, images := s.rollbackPlanLocked(failedIdx)
	exec := s.Exec
	rb, hasRB := exec.(RollbackExecutor)
	report := &RollbackReport{Policy: policy, At: s.stamp()}
	if exec == nil || !hasRB {
		report.Mock = true
	}
	report.RetainedContainers = 0 // 自动/人工确认回滚：全部处理，不再保留
	report.RetainedImages = 0
	s.mu.Unlock()

	// 动作逆序：先容器后镜像（plan 已按步骤逆序生成——同一组件 up 在 pull 之前）。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	items := make([]RollbackItem, 0, len(plan))
	for _, t := range plan {
		item := RollbackItem{StepID: t.stepID, Action: t.action, Target: t.target, Mock: report.Mock}
		var err error
		switch t.action {
		case "container.remove":
			if exec == nil || !hasRB {
				item.Result = "模拟回滚：停止并删除容器 " + t.target
			} else {
				item.Result, err = rb.RemoveContainer(ctx, t.comp)
			}
		case "image.remove":
			if exec == nil || !hasRB {
				item.Result = "模拟回滚：删除镜像 " + t.target
			} else {
				item.Result, err = rb.RemoveImage(ctx, t.target)
			}
		case "container.restore":
			if ue, ok := exec.(UpgradeExecutor); !ok || exec == nil {
				item.Result = "模拟回滚：恢复上一版本容器 " + t.target
			} else {
				item.Result, err = ue.RestorePrevious(ctx, t.comp)
			}
		}
		if err != nil {
			item.Error = err.Error()
			report.Errors = append(report.Errors, t.stepID+"："+err.Error())
		} else {
			switch t.action {
			case "container.remove":
				report.Containers++
			case "image.remove":
				report.Images++
			}
			// 成功回滚的步骤标 rolled-back（失败保留原状态，资源还在不冒充已回滚）。
			s.mu.Lock()
			if t.idx < len(s.State.Steps) {
				if !t.keepStatus {
					s.State.Steps[t.idx].Status = "rolled-back"
				}
				s.State.Steps[t.idx].At = s.stamp()
				s.State.Steps[t.idx].MCP = stepMCPOf(s.State.Steps[t.idx], item)
			}
			if t.markIdx >= 0 && t.markIdx < len(s.State.Steps) {
				s.State.Steps[t.markIdx].Status = "rolled-back"
				s.State.Steps[t.markIdx].At = s.stamp()
			}
			s.save()
			s.mu.Unlock()
			s.recordRun("rollback", fmt.Sprintf("回滚 %s：%s（%s）", t.stepID, item.Result, t.target))
		}
		items = append(items, item)
	}

	// 汇总行（即使零动作也留一条：失败有过、策略是什么、为什么没动作，可审）。
	summary := fmt.Sprintf("已回滚 %d 项（容器 %d / 镜像 %d）", report.Containers+report.Images,
		report.Containers, report.Images)
	if report.Mock && (report.Containers+report.Images) > 0 {
		summary = fmt.Sprintf("模拟回滚 %d 项（容器 %d / 镜像 %d，无真实执行面）",
			report.Containers+report.Images, report.Containers, report.Images)
	}
	if len(report.Errors) > 0 {
		summary += "；失败 " + fmt.Sprint(len(report.Errors)) + " 项：" + strings.Join(report.Errors, "；")
	}
	report.Items = items
	report.RetainedContainers = containers - report.Containers
	report.RetainedImages = images - report.Images
	s.mu.Lock()
	s.State.Rollback = report
	s.save()
	s.mu.Unlock()
	s.recordRun("rollback", summary)
}

// recordRollbackSkip never 策略：保留失败现场并显示（不删容器/镜像，仍留 rollback 行可审）。
func (s *Service) recordRollbackSkip(failedIdx int, policy string) {
	s.mu.Lock()
	_, containers, images := s.rollbackPlanLocked(failedIdx)
	report := &RollbackReport{Policy: policy, Skipped: true,
		RetainedContainers: containers, RetainedImages: images, At: s.stamp()}
	s.State.Rollback = report
	s.save()
	s.mu.Unlock()
	s.recordRun("rollback", fmt.Sprintf("rollbackPolicy=never 保留现场：容器 %d / 镜像 %d（不回滚）", containers, images))
}

// recordRollbackPending ask 策略：不擅自删资源，页面给「确认回滚」。
func (s *Service) recordRollbackPending(failedIdx int, policy string) {
	s.mu.Lock()
	_, containers, images := s.rollbackPlanLocked(failedIdx)
	report := &RollbackReport{Policy: policy, Pending: true,
		RetainedContainers: containers, RetainedImages: images, At: s.stamp()}
	s.State.Rollback = report
	s.save()
	s.mu.Unlock()
	s.recordRun("rollback", fmt.Sprintf("rollbackPolicy=ask 等待确认：容器 %d / 镜像 %d（尚未回滚）", containers, images))
}

// recordRun 往安装 run history 追加一行（run 缺席=诚实跳过，不编造 run 记录）。
func (s *Service) recordRun(on, note string) {
	if s.Runs == nil {
		return
	}
	runID := s.Snapshot().Run
	if runID <= 0 {
		return
	}
	_ = s.Runs.Record(runID, on, note)
}

// Retry 从失败步起重跑：已成功（done）的步骤原样跳过；已回滚（rolled-back）/失败/待执行的
// 步骤从最早一处起重跑（前置被回滚的 up/pull 必须先补，不能凭空探查已删容器）。
func (s *Service) Retry(stepID string) (State, error) {
	s.mu.Lock()
	if !s.State.Initialized {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("还没有提交过安装")
	}
	if s.installing {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("安装仍在执行，等当前步骤收口后再重试")
	}
	first := -1
	selected := -1
	for i, st := range s.State.Steps {
		if stepID != "" && st.ID == stepID {
			selected = i
		}
		if first < 0 && st.Status != "done" {
			first = i
		}
	}
	if selected >= 0 && first >= 0 && selected < first {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("步骤 %s 已成功，没有可重试的失败步骤", stepID)
	}
	if stepID != "" && selected < 0 {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("步骤 %s 不存在", stepID)
	}
	if first < 0 {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("没有失败或待执行的步骤可重试")
	}
	// 从最早未被 done 的步骤起重置：失败步、已回滚的前置步、尚未执行的步都回到 pending。
	for i := first; i < len(s.State.Steps); i++ {
		s.State.Steps[i].Status = "pending"
		s.State.Steps[i].Detail = ""
		s.State.Steps[i].At = ""
	}
	s.State.Phase = "Executing"
	s.State.LastError = ""
	s.State.FinishedAt = ""
	s.State.Rollback = nil
	s.State.Running = true
	s.installing = true
	from := s.State.Steps[first].ID
	s.save()
	st := cloneState(s.State)
	s.mu.Unlock()

	s.recordRun("retry", "从 "+from+" 起重试（已成功步骤不重跑）")
	go func() {
		s.enterPhase("Executing", "从失败步起重试", 0)
		s.runStepsFrom(first)
	}()
	return st, nil
}

// RollbackNow ask 策略下人工确认回滚：只对已完成步骤做逆序补偿，不重跑任何安装步骤。
func (s *Service) RollbackNow() (State, error) {
	s.mu.Lock()
	if !s.State.Initialized {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("还没有提交过安装")
	}
	if s.installing {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("安装仍在执行，等当前步骤收口后再回滚")
	}
	if s.State.Rollback == nil || !s.State.Rollback.Pending {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("当前没有待确认的回滚")
	}
	policy := s.State.Rollback.Policy
	failedIdx := -1
	for i, st := range s.State.Steps {
		if st.Status == "failed" {
			failedIdx = i
			break
		}
	}
	if failedIdx < 0 {
		failedIdx = len(s.State.Steps)
	}
	s.State.Rollback.Pending = false
	s.State.Running = true
	s.installing = true
	s.save()
	st := cloneState(s.State)
	s.mu.Unlock()

	go func() {
		s.performRollback(failedIdx, policy)
		s.mu.Lock()
		s.State.Running = false
		s.installing = false
		s.save()
		s.mu.Unlock()
	}()
	return st, nil
}

// imageOf 组件镜像名（空=组件名，与 BuildSteps/Up 同口径）。
func imageOf(c Component) string {
	if s := strings.TrimSpace(c.Image); s != "" {
		return s
	}
	return c.Name
}

// stepMCPOf 回滚后保留步骤原有 MCP 记录并把回滚结果并进去（证据不丢）。
func stepMCPOf(st Step, item RollbackItem) *MCPCall {
	call := &MCPCall{Server: "docker", Tool: item.Action, Args: map[string]any{"step": st.ID, "target": item.Target},
		Mock: item.Mock, Result: item.Result, MS: 0}
	if st.MCP != nil {
		call.Server, call.Tool, call.Args, call.Mock = st.MCP.Server, st.MCP.Tool, st.MCP.Args, st.MCP.Mock
		call.MS = st.MCP.MS
	}
	return call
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
	mirror := s.State.Network.DockerRegistry // #250：pull 前注入 registry mirror（空=不改写）
	s.save()
	s.mu.Unlock()
	if mirror != "" {
		if m, ok := exec.(interface{ SetRegistryMirror(string) }); ok {
			m.SetRegistryMirror(mirror)
		}
	}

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
			img := imageOf(comp)
			// 回滚安全：先记「拉取前是否已存在」，回滚只删本向导拉下来的镜像。
			if rb, ok := exec.(RollbackExecutor); ok {
				if present, perr := rb.ImagePresent(ctx, img); perr == nil {
					s.mu.Lock()
					if s.State.OwnedImages == nil {
						s.State.OwnedImages = map[string]bool{}
					}
					s.State.OwnedImages[img] = !present
					s.save()
					s.mu.Unlock()
				}
			}
			result, err = exec.Pull(ctx, img)
		case strings.HasSuffix(step.ID, "/up"):
			result, err = exec.Up(ctx, comp)
		case strings.HasSuffix(step.ID, "/health"):
			result, err = exec.Health(ctx, comp)
		case strings.HasSuffix(step.ID, "/netcheck"):
			// #249：有自检执行面就由新实例探测；没有（测试/旧执行面）诚实跳过，不冒充通过。
			baseURL := s.Snapshot().Provider.BaseURL
			insecure := s.Snapshot().Provider.Insecure
			if strings.TrimSpace(baseURL) == "" {
				result = "未配置 baseUrl（跳过网络自检）"
			} else if nc, ok := exec.(SelfNetworkChecker); ok {
				result, err = nc.SelfNetworkCheck(ctx, comp, baseURL, insecure)
			} else {
				result = "执行面无网络自检能力（跳过）"
			}
		case strings.HasSuffix(step.ID, "/selfcheck"):
			// 只有真执行面才需要/才能验证新实例自管；模拟执行诚实跳过（不冒充已验证）。
			if s.ExecMode == "docker" {
				result, err = s.selfManageCheck(ctx, comp)
			} else {
				result = "非真执行模式（跳过新实例自管自检）"
			}
		case strings.HasSuffix(step.ID, "/cleanup"):
			if ue, ok := exec.(UpgradeExecutor); ok {
				result, err = ue.CleanupPrevious(ctx, comp)
			} else {
				result = "无升级执行面（跳过清理）"
			}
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
	// 步骤 id 统一是 <组件名>/<动作>；按最后一个 "/" 截断，不能只枚举 pull/up/health——
	// netcheck/selfcheck/cleanup 也是组件步骤，漏掉会让它们解析成空组件（没有 Ports，
	// #249 网络自检于是「跳过」而不是真的探测新实例）。
	name := id
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[:i]
	}
	for _, c := range comps {
		if c.Name == name {
			return c
		}
	}
	return Component{Name: name}
}

// BuildSteps 组件 → 安装步骤（三拍：取镜像 / 起服务 / 健康探查；相位词与 default-task 同名）。
// #243 升级组件在健康后多一拍 cleanup（健康通过才清理上一版本容器）。
func BuildSteps(comps []Component) []Step {
	out := make([]Step, 0, len(comps)*4)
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
				MCP: &MCPCall{Server: "docker", Tool: "compose.up", Args: map[string]any{
					"service": c.Name, "ports": c.Ports, "containerPort": c.ContainerPort,
					"networkMode": c.NetworkMode, "volumes": c.Volumes, "upgrade": c.Upgrade,
				}, Mock: true}},
			Step{ID: c.Name + "/health", Title: "健康探查 " + c.Name, Phase: "Verifying", Status: "pending",
				MCP: &MCPCall{Server: "http", Tool: "health.probe", Args: map[string]any{
					"service": c.Name, "ports": c.Ports, "healthPath": c.HealthPath,
				}, Mock: true}},
		)
		if c.SelfInstall && !c.Upgrade {
			// #249：装完在本系统自身的新容器里打一次 baseUrl，网络不通就红在该步
			// （失败会走既有回滚路径，不把「装好了但连不上模型」留成绿）。
			out = append(out, Step{ID: c.Name + "/netcheck", Title: "网络自检 " + c.Name,
				Phase: "Verifying", Status: "pending",
				MCP: &MCPCall{Server: "http", Tool: "network.probe", Args: map[string]any{
					"service": c.Name, "ports": c.Ports, "check": "baseUrl/models",
				}, Mock: true}})
			// #248：装完读新实例 /v1/setup/state 的 execReady——false 就是「装好了但不能自管」，
			// 该步 failed 并走既有回滚，不把假绿留给用户。
			out = append(out, Step{ID: c.Name + "/selfcheck", Title: "新实例自管自检 " + c.Name,
				Phase: "Verifying", Status: "pending",
				MCP: &MCPCall{Server: "http", Tool: "setup.state", Args: map[string]any{
					"service": c.Name, "ports": c.Ports, "check": "execReady",
				}, Mock: true}})
		}
		if c.Upgrade {
			out = append(out, Step{ID: c.Name + "/cleanup", Title: "清理上一版本容器 " + c.Name,
				Phase: "Verifying", Status: "pending",
				MCP: &MCPCall{Server: "docker", Tool: "container.cleanup-previous",
					Args: map[string]any{"service": c.Name}, Mock: true}})
		}
	}
	return out
}

// DefaultComponents 无推荐时的保守缺省：只装跑起来必需的本系统自身（#243 内置模板）。
func DefaultComponents() []Component {
	return []Component{SelfInstallTemplate("")}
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
