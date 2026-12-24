package setup

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/install"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

//go:embed project_guide.yaml
var projectGuideScheme []byte

//go:embed project_guide.md
var projectGuideDoc string

//go:embed project_guide_rules.md
var projectGuideRules string

type ProjectGuideDesign struct {
	Scheme   string `json:"scheme"`
	Document string `json:"document,omitempty"`
	Rules    string `json:"rules,omitempty"`
}

// Design exposes the guide's declaration and context even before the first run saves them.
func (*ProjectGuide) Design() *ProjectGuideDesign {
	return &ProjectGuideDesign{Scheme: string(projectGuideScheme), Document: projectGuideDoc, Rules: projectGuideRules}
}

const guideDocumentKind = schemelib.KindGuideDocument

// RegisterGuideDocument uses the same declaration published by the project guide.
func RegisterGuideDocument(s *scheme.Scheme) {
	if _, err := s.Lookup(guideDocumentKind); err == nil {
		return
	}
	for _, k := range scheme.MustBuiltinKinds(projectGuideScheme) {
		if k.Name == guideDocumentKind {
			s.RegisterRuntimeKind(k)
			return
		}
	}
	panic("missing builtin GuideDocument")
}

type ProjectGuide struct {
	Path               string
	Init               bool
	Setup              *Service
	Install            func(context.Context, install.MarketItem) error
	StartRun           func(string) (int64, error)
	Record             func(int64, string, string)
	FinishRun          func(int64)
	GitHosts           []string
	ConfigureSystemOne func(context.Context, string, string) error

	CheckDecision  func(context.Context, string, string, string, bool) error
	onboardingMu   sync.Mutex
	onboardingBusy bool
	mu             sync.Mutex
	busy           bool
}

type guideState struct {
	Mode                string        `json:"mode"`
	Stage               string        `json:"stage"`
	Name                string        `json:"name,omitempty"`
	Goal                string        `json:"goal,omitempty"`
	Resources           string        `json:"resources,omitempty"`
	Repository          string        `json:"repository,omitempty"`
	Plan                string        `json:"plan,omitempty"`
	Plugins             []guidePlugin `json:"plugins,omitempty"`
	Asks                []guideAsk    `json:"asks,omitempty"`
	Refs                []string      `json:"refs,omitempty"`
	Run                 int64         `json:"run,omitempty"`
	Error               string        `json:"error,omitempty"`
	Busy                bool          `json:"busy"`
	SystemOneConfigured bool          `json:"systemOneConfigured,omitempty"`
}

type guidePlugin struct {
	install.MarketItem
	Recommended bool   `json:"recommended"`
	Selected    bool   `json:"selected"`
	Status      string `json:"status,omitempty"`
	Error       string `json:"error,omitempty"`
}

type guideAsk struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Secret bool   `json:"secret"`
	Value  string `json:"value,omitempty"`
}

var guideInputs = []guideAsk{
	{ID: "git-token", Title: "私有 Git 仓库令牌", Secret: true},
	{ID: "machine", Title: "部署目标或机器地址"},
	{ID: "account", Title: "运维账号或负责人"},
	{ID: "cloudflare-token", Title: "Cloudflare API Token", Secret: true},
	{ID: "aliyun-access-key", Title: "阿里云 AccessKey ID", Secret: true},
	{ID: "aliyun-secret", Title: "阿里云 AccessKey Secret", Secret: true},
	{ID: "kubeconfig", Title: "Kubernetes kubeconfig", Secret: true},
	{ID: "analytics", Title: "Google Analytics 衡量 ID"},
	{ID: "analytics-secret", Title: "Google Analytics API Secret", Secret: true},
}

func (g *ProjectGuide) read(ctx context.Context) (guideState, error) {
	s := guideState{Mode: "guide"}
	data, err := os.ReadFile(g.Path)
	switch {
	case err == nil:
		err = json.Unmarshal(data, &s)
	case errors.Is(err, os.ErrNotExist):
		err = nil
		switch {
		case g.defaultProvider(ctx):
			s.Stage = "goal"
		case g.Init || !g.Setup.DeploymentVerdict(ctx).Initialized:
			s.Stage = "channel"
		default:
			s.Stage = "goal"
		}
	default:
		return s, err
	}
	if !g.busy && s.Stage == "importing" {
		s.Stage, s.Error = "import-error", "进程重启中断了导入，请重新提交资料。"
	}
	s.Busy = g.busy
	return s, err
}

func (g *ProjectGuide) defaultProvider(ctx context.Context) bool {
	if g.Setup.Objects == nil {
		return false
	}
	providers, err := g.Setup.Objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return false
	}
	for _, o := range providers {
		if o.Name == ProviderName {
			_, err = g.providerConfig(o)
			return err == nil
		}
	}
	return false
}

func (g *ProjectGuide) save(s guideState) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	dir := filepath.Dir(g.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".project-guide-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(f.Name(), g.Path)
}

func (g *ProjectGuide) Pending(ctx context.Context) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, err := g.read(ctx)
	if err != nil || s.Stage == "done" {
		return false
	}
	_, exists := os.Stat(g.Path)
	return exists == nil || g.Init || !g.Setup.DeploymentVerdict(ctx).Initialized
}

type guideAction struct {
	Action string `json:"action"`
	ProviderCfg
	Channel    string            `json:"channel"`
	Text       string            `json:"text"`
	Name       string            `json:"name"`
	Repository string            `json:"repository"`
	Plugins    []string          `json:"plugins"`
	Answers    map[string]string `json:"answers"`
	Documents  []guideImport     `json:"documents"`
}

func (g *ProjectGuide) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var a guideAction
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 850<<10)).Decode(&a); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求内容无效或过大"})
			return
		}
	}
	g.mu.Lock()
	s, err := g.read(r.Context())
	if r.Method == http.MethodGet || err != nil {
		g.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "无法读取引导进度"})
		} else {
			writeJSON(w, http.StatusOK, s)
		}
		return
	}
	if g.busy {
		g.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "上一项操作仍在运行"})
		return
	}
	g.busy = true
	g.mu.Unlock()

	launch, err := g.action(r.Context(), &s, a)
	g.mu.Lock()
	if err == nil {
		err = g.save(s)
	}
	if err != nil || launch == nil {
		g.busy = false
	} else {
		go launch(s)
	}
	s.Busy = g.busy
	g.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (g *ProjectGuide) action(ctx context.Context, s *guideState, a guideAction) (func(guideState), error) {
	if g.Setup.Applier == nil || g.Setup.Secrets == nil {
		return nil, errors.New("引导需要对象写入和秘密库")
	}
	if a.Action == "restart" && s.Stage == "done" {
		*s = guideState{Mode: "guide", Stage: "goal", SystemOneConfigured: s.SystemOneConfigured}
		return nil, nil
	}
	switch s.Stage + "/" + a.Action {
	case "channel/configure-systemone", "goal/configure-systemone", "done/configure-systemone":
		if g.ConfigureSystemOne == nil {
			return nil, errors.New("System One 配置暂不可用")
		}
		if err := g.ConfigureSystemOne(ctx, a.BaseURL, a.APIKey); err != nil {
			return nil, err
		}
		s.SystemOneConfigured = true
	case "channel/configure":
		if err := g.configure(ctx, a.Channel, a.ProviderCfg); err != nil {
			return nil, err
		}
		s.Stage = "goal"
	case "goal/goal":
		goal := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a.Text), "/goal "))
		if len(goal) < 4 || len(goal) > 3000 || guideSensitive(goal) {
			return nil, errors.New("请填写维护目标，凭据请在 Ask 表单中填写")
		}
		if !guideName.MatchString(a.Name) {
			return nil, errors.New("项目标识需要使用 2–48 个小写英文字母、数字和短横线")
		}
		s.Goal, s.Name, s.Stage = goal, a.Name, "resources"
	case "resources/resources", "review/resources":
		if len(a.Text) > 12000 || guideSensitive(a.Text) {
			return nil, errors.New("资源说明过长或包含凭据")
		}
		repo, err := g.gitURL(a.Repository)
		if err != nil {
			return nil, err
		}
		s.Resources, s.Repository = strings.TrimSpace(a.Text), repo
		if err := g.recommend(ctx, s); err != nil {
			return nil, err
		}
		s.Stage = "review"
	case "review/submit", "install-error/retry":
		if a.Action == "submit" {
			selected := make(map[string]bool)
			for _, id := range a.Plugins {
				selected[id] = true
			}
			for i := range s.Plugins {
				p := &s.Plugins[i]
				p.Selected = selected[p.Name]
				delete(selected, p.Name)
			}
			if len(selected) > 0 {
				return nil, errors.New("提交中含有目录外的插件")
			}
			if err := g.writeGuide(ctx); err != nil {
				return nil, err
			}
			run, err := g.StartRun(s.Name)
			if err != nil {
				return nil, err
			}
			s.Run = run
		}
		s.Stage, s.Error = "installing", ""
		return g.installPlugins, nil
	case "ask/answer", "import-error/answer":
		if len(a.Documents) > 12 {
			return nil, errors.New("一次最多导入 12 份文档")
		}
		if err := checkGuideImports(a.Documents); err != nil {
			return nil, err
		}
		for i := range s.Asks {
			q := &s.Asks[i]
			value := strings.TrimSpace(a.Answers[q.ID])
			if value == "" {
				continue
			}
			if q.Secret {
				key := "project-guide-" + s.Name + "-" + q.ID
				if err := g.Setup.Secrets.Set(key, value); err != nil {
					return nil, errors.New("凭据写入失败：" + q.ID)
				}
				q.Value = "secret:" + key
			} else {
				if len(value) > 300 || guideSensitive(value) {
					return nil, errors.New("资源值过长或包含凭据：" + q.ID)
				}
				q.Value = value
			}
		}
		s.Stage, s.Error = "importing", ""
		g.record(s.Run, "guide-answer", "已填写工作流资源字段")
		return func(s guideState) { g.importProject(s, a.Documents) }, nil
	case "installing/retry":
		return g.installPlugins, nil
	case "importing/answer":
		return nil, errors.New("导入被中断，请刷新后重试")
	default:
		return nil, errors.New("当前引导阶段不接受此操作")
	}
	return nil, nil
}

var guideName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,47}$`)
var guideModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)

func (g *ProjectGuide) configure(ctx context.Context, channel string, cfg ProviderCfg) error {
	switch channel {
	case "openai":
		cfg.BaseURL = "https://api.openai.com/v1"
	case "deepseek":
		cfg.BaseURL = "https://api.deepseek.com/v1"
	case "dashscope":
		cfg.BaseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	case "dashscope-intl":
		cfg.BaseURL = "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"
	case "hunyuan":
		cfg.BaseURL = "https://api.hunyuan.cloud.tencent.com/v1"
	case "compatible":
	default:
		return errors.New("请选择模型渠道")
	}
	cfg = cfg.normalized()
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || !cfg.ready() || !guideModel.MatchString(cfg.Model) || u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || cfg.Insecure {
		return errors.New("请填写 HTTPS 模型端点、模型名称和 API Key")
	}
	if _, err := g.Setup.chat(ctx, cfg, "Reply only with OK.", "ping", 32); err != nil {
		return errors.New("模型连接验证失败，请核对渠道、模型和 API Key")
	}
	if err := g.Setup.writeScheme(); err != nil {
		return err
	}
	if err := g.Setup.Secrets.Set(SecretName, cfg.APIKey); err != nil {
		return errors.New("模型密钥写入失败")
	}
	if err := g.Setup.applyProvider(ctx, cfg); err != nil {
		return fmt.Errorf("Provider 写入失败：%w", err)
	}
	return nil
}

type guideSecretReader interface{ Secret(string) (string, error) }

func (g *ProjectGuide) providerConfig(o *repository.Object) (ProviderCfg, error) {
	var cfg ProviderCfg
	var d struct {
		Spec struct {
			Config struct {
				BaseURL string `yaml:"baseUrl"`
				Model   string `yaml:"defaultModel"`
			}
			Auth struct{ Secret struct{ Source string } }
		}
	}
	if err := yaml.Unmarshal(o.Content, &d); err != nil {
		return cfg, err
	}
	reader, ok := g.Setup.Secrets.(guideSecretReader)
	ref := d.Spec.Auth.Secret.Source
	if !ok || !strings.HasPrefix(ref, "secret:") {
		return cfg, errors.New("模型秘密引用不可用")
	}
	key, err := reader.Secret(strings.TrimPrefix(ref, "secret:"))
	cfg = ProviderCfg{BaseURL: d.Spec.Config.BaseURL, Model: d.Spec.Config.Model, APIKey: key}.normalized()
	if err != nil || !cfg.ready() {
		return cfg, errors.New("模型账号配置不完整")
	}
	return cfg, nil
}

func (g *ProjectGuide) recommend(ctx context.Context, s *guideState) error {
	idx, err := install.FetchMarketIndex(ctx, "", g.Setup.Client)
	if err != nil {
		return errors.New("GitHub 插件目录读取失败，请重试")
	}
	providers, err := g.Setup.Objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return errors.New("模型账号读取失败")
	}
	var cfg ProviderCfg
	for _, o := range providers {
		if o.Name == ProviderName {
			cfg, err = g.providerConfig(o)
			break
		}
	}
	if err != nil || !cfg.ready() {
		return errors.New("模型账号未配置，请先完成渠道配置")
	}
	s.Plugins = nil
	for _, p := range idx.Items {
		if p.Type == "connector" && (p.Origin == "builtin" || p.Origin == "official") &&
			strings.HasPrefix(p.Package, "github.com/friddle-self-recursive-agent/") && guideName.MatchString(p.Name) {
			s.Plugins = append(s.Plugins, guidePlugin{MarketItem: p})
		}
	}
	catalog, _ := json.Marshal(s.Plugins)
	inputs, _ := json.Marshal(guideInputs)
	prompt := fmt.Sprintf("目标：%s\n已有资源：%s\n仓库：%s\n插件目录：%s\nAsk 字段：%s", s.Goal, s.Resources, s.Repository, catalog, inputs)
	system := projectGuideDoc + "\n" + projectGuideRules + "\n返回 JSON 对象 {plan: 中文计划, plugins: [插件名], asks: [字段 ID]}。针对已有资源询问凭据和必要的机器、账号。自托管 Git 不需要 GitHub 连接器才能导入。"
	raw, err := g.Setup.chat(ctx, cfg, system, prompt, 1200)
	if err != nil {
		return errors.New("导入建议生成失败，请核对模型连接后重试")
	}
	var plan struct {
		Plan          string
		Plugins, Asks []string
	}
	if parseJSONBlock(raw, &plan) != nil || strings.TrimSpace(plan.Plan) == "" || len(plan.Plan) > 6000 || guideSensitive(plan.Plan) {
		return errors.New("模型没有返回有效的导入计划，请重试")
	}
	s.Plan = plan.Plan
	for i := range s.Plugins {
		s.Plugins[i].Recommended = containsGuide(plan.Plugins, s.Plugins[i].Name)
	}
	s.Asks = nil
	for _, q := range guideInputs {
		if containsGuide(plan.Asks, q.ID) || (q.ID == "git-token" && s.Repository != "") {
			s.Asks = append(s.Asks, q)
		}
	}
	return nil
}

func containsGuide(xs []string, word string) bool {
	for _, x := range xs {
		if x == word {
			return true
		}
	}
	return false
}

func (g *ProjectGuide) record(run int64, on, note string) {
	if g.Record != nil {
		g.Record(run, on, note)
	}
}

func (g *ProjectGuide) installPlugins(s guideState) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var workers sync.WaitGroup
	limit := make(chan struct{}, 3)
	type result struct {
		i   int
		err error
	}
	out := make(chan result, len(s.Plugins))
	for i, p := range s.Plugins {
		if !p.Selected || p.Status == "installed" {
			continue
		}
		workers.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			out <- result{i, g.Install(ctx, p.MarketItem)}
		})
	}
	go func() { workers.Wait(); close(out) }()
	for r := range out {
		p := &s.Plugins[r.i]
		p.Status, p.Error = "installed", ""
		if r.err != nil {
			p.Status, p.Error = "failed", r.err.Error()
		}
		g.record(s.Run, "guide-plugin", p.Name+": "+p.Status)
		g.mu.Lock()
		_ = g.save(s)
		g.mu.Unlock()
	}
	s.Stage = "ask"
	for _, p := range s.Plugins {
		if p.Selected && p.Status != "installed" {
			s.Stage = "install-error"
			break
		}
	}
	g.completeAction(s)
}

func (g *ProjectGuide) completeAction(s guideState) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.save(s); err != nil {
		g.record(s.Run, "guide-state-error", "引导状态写入失败")
	}
	g.busy = false
}

func (g *ProjectGuide) writeGuide(ctx context.Context) error {
	for _, d := range []guideImport{{"project-guide", projectGuideDoc}, {"project-guide-rules", projectGuideRules}} {
		if _, err := g.writeDoc(ctx, d.Path, d.Body, ""); err != nil {
			return err
		}
	}
	return g.applyObject(ctx, schemelib.KindScheme, "project-guide", projectGuideScheme)
}

func (g *ProjectGuide) applyObject(ctx context.Context, kind, name string, content []byte) error {
	scope := "global"
	if kind == schemelib.KindScheme {
		scope = "builtin"
	}
	if name == "project-guide" || name == "project-guide-rules" {
		if src, ok := g.Setup.Objects.(interface {
			Get(context.Context, string, string, string) (*repository.Object, error)
		}); ok {
			if row, err := src.Get(ctx, kind, scope, name); err == nil && row != nil {
				return nil
			}
		}
	}
	_, err := g.Setup.Applier.Apply(ctx, &repository.Object{Kind: kind, Scope: scope, Name: name, Content: content},
		apply.Options{FieldManager: "project-guide", ReasonRef: "Scheme/builtin/project-guide"})
	return err
}
