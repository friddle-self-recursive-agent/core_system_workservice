package setup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"gopkg.in/yaml.v3"
)

// Requests can contain credentials. Never serialize them to the plan, chat or logs.
type onboardingRequest struct {
	Agent                 string
	Action                string
	Provider              ProviderCfg
	Existing              bool
	Decision              struct{ Kind, Address, Key string }
	Goal, Scale, Revision string
	Selected              []string
	Answers               map[string]string
}

type onboardingPlan struct {
	Revision string           `json:"revision"`
	Goal     string           `json:"goal"`
	Scale    string           `json:"scale"`
	Summary  string           `json:"summary"`
	Items    []onboardingItem `json:"items"`
	Stage    string           `json:"stage"`
}

func (g *ProjectGuide) ServeSetup(w http.ResponseWriter, r *http.Request, user string) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
	defer cancel()
	file := filepath.Join(filepath.Dir(g.Path), fmt.Sprintf("setup-%x.json", sha256.Sum256([]byte(user))))
	var a onboardingRequest
	if r.Method == http.MethodPost {
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&a) != nil || a.Action == "" {
			writeJSON(w, 400, map[string]string{"error": "请求格式错误或内容过长"})
			return
		}
	}
	result, err := g.onboard(ctx, file, a)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, result)
}

func loadOnboarding(file string) (onboardingPlan, error) {
	var p onboardingPlan
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil || json.Unmarshal(data, &p) != nil {
		return p, errors.New("无法读取安装进度")
	}
	return p, nil
}
func (p *onboardingPlan) save(file string) error {
	b, err := json.Marshal(p)
	if err != nil || os.MkdirAll(filepath.Dir(file), 0700) != nil || os.WriteFile(file+".tmp", b, 0600) != nil || os.Rename(file+".tmp", file) != nil {
		return errors.New("无法保存安装进度，请检查存储权限")
	}
	return nil
}

func (g *ProjectGuide) onboard(ctx context.Context, file string, a onboardingRequest) (any, error) {
	s := g.Setup
	if a.Action == "" {
		g.onboardingMu.Lock()
		p, err := loadOnboarding(file)
		if !g.onboardingBusy && p.Stage == "installing" {
			p.Stage = "failed"
		}
		g.onboardingMu.Unlock()
		cfg := s.savedModel(ctx)
		choices, agent := s.agentChoices(ctx)
		return map[string]any{"agents": choices, "agent": agent, "model": cfg.Model, "ready": s.schemeReady() && cfg.ready(), "plan": p}, err
	}
	if a.Action == "teach" {
		cfg := s.savedModel(ctx)
		if !cfg.ready() || len(a.Goal) > 2400 || len(a.Scale) > 64 || guideSensitive(a.Goal+" "+a.Scale) {
			return nil, errors.New("请使用内置指南")
		}
		client := &Service{Client: s.modelClient()}
		text, err := client.chat(ctx, cfg, "你是 Fio 的只读使用指南。用中文纯文本简答，不要执行操作、索要凭据、提供命令或虚构执行结果。先说具体操作，再用例子解释。文档描述目标和验收标准，Scheme 注册类型、字段和事件，代码实现校验与调度。文档页查看设计文档，Workflow 管理查看声明、配置和启用状态，Workflow 运行查看流程步骤、运行记录和节点。Run 是一次执行。人机协同查看待审和已决记录。设置向导连接模型、可跳过 JEV，按目标和规模从 fio_market 推荐安装项。没有实例数据，请勿推断实际状态。", "上个教学主题 "+a.Scale+"。问题 "+a.Goal, 2048)
		if err != nil || guideSensitive(text) {
			return nil, errors.New("暂时无法回答")
		}
		return map[string]string{"text": text}, nil
	}
	if a.Action == "models" {
		return s.models(ctx, a.Provider.normalized())
	}
	if a.Action == "check" {
		_, err := s.checkModel(ctx, a)
		return map[string]bool{"ok": err == nil}, err
	}
	if a.Action == "decision" {
		return map[string]bool{"ok": true}, g.decision(ctx, a, false)
	}
	g.onboardingMu.Lock()
	defer g.onboardingMu.Unlock()
	if g.onboardingBusy {
		return nil, errors.New("已有安装计划正在执行，请稍后刷新")
	}
	switch a.Action {
	case "initialize":
		choices, current := s.agentChoices(ctx)
		if a.Agent == "" {
			a.Agent = current
		}
		idx := slices.IndexFunc(choices, func(c setupAgent) bool { return c.ID == a.Agent })
		if idx < 0 {
			return nil, errors.New("请选择支持的执行 Agent")
		}
		chatName := ProviderName
		if a.Existing {
			_, chatName = s.existingModel(ctx)
		}

		cfg, err := s.checkModel(ctx, a)
		if err != nil {
			return nil, err
		}
		if !a.Existing && (s.Secrets == nil || s.Applier == nil) {
			return nil, errors.New("请先启用密钥库及对象写入")
		}
		if s.SchemeDst == "" {
			return nil, errors.New("尚未配置 Scheme 保存路径")
		}
		if a.Decision.Kind != "" {
			if err := g.decision(ctx, a, true); err != nil {
				return nil, err
			}
		}
		if s.writeScheme() != nil || !s.schemeReady() {
			return nil, errors.New("Scheme 初始化失败，请检查文件和目录权限")
		}
		if !a.Existing {
			// Never replace a key still referenced by another endpoint. A failed
			// apply leaves the active account and key untouched.
			ref := "setup-model-" + rand.Text()
			var rv int64
			if s.Objects == nil {
				return nil, errors.New("对象库不可用")
			}
			rows, err := s.Objects.List(ctx, "Provider", "global")
			if err != nil {
				return nil, errors.New("无法检查已有配置")
			}
			for _, row := range rows {
				if row != nil && row.Name == ProviderName {
					rv = row.ResourceVersion
				}
			}
			if s.Secrets.Set(ref, cfg.APIKey) != nil || s.writeProvider(ctx, cfg, ref, rv) != nil {
				return nil, errors.New("模型保存失败，请检查密钥库和写权限")
			}
		}
		if err := s.saveDefaultAgent(ctx, choices[idx], chatName); err != nil {
			return nil, err
		}
		return map[string]string{"model": cfg.Model, "agent": a.Agent}, nil
	case "recommend":
		if !s.schemeReady() {
			return nil, errors.New("请先完成 Scheme 初始化")
		}
		p, err := g.marketPlan(ctx, a)
		if err != nil {
			return nil, err
		}
		p.Revision = rand.Text()
		return p, p.save(file)
	case "install":
		p, err := loadOnboarding(file)
		if err != nil {
			return nil, err
		}
		if p.Revision == "" || p.Revision != a.Revision || !(p.Stage == "review" || p.Stage == "failed") {
			return nil, errors.New("安装计划已更新，请刷新页面")
		}
		if err := g.prepareInstall(ctx, &p, a); err != nil {
			return nil, err
		}
		p.Stage = "installing"
		if err := p.save(file); err != nil {
			return nil, err
		}
		g.onboardingBusy = true
		// The response and the worker must not share a mutable slice.
		worker := p
		worker.Items = slices.Clone(p.Items)
		go g.runPlan(file, worker)
		return p, nil
	}
	return nil, errors.New("未知引导操作")
}

func (g *ProjectGuide) decision(ctx context.Context, a onboardingRequest, save bool) error {
	if g.CheckDecision == nil {
		return errors.New("决策服务不可用，可跳过此步")
	}
	d := a.Decision
	return g.CheckDecision(ctx, d.Kind, d.Address, d.Key, save)
}

func safeEndpoint(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !u.ForceQuery && u.RawQuery == "" && u.Fragment == ""
}

// Resolve the secret and destination together. The client cannot redirect a stored key.
func (s *Service) savedModel(ctx context.Context) ProviderCfg {
	cfg, _ := s.existingModel(ctx)
	return cfg
}
func (s *Service) existingModel(ctx context.Context) (ProviderCfg, string) {
	var out ProviderCfg
	var name string
	if s.Objects == nil {
		return out, name
	}
	rows, err := s.Objects.List(ctx, "Provider", "global")
	if err != nil {
		return out, name
	}
	store, _ := s.Secrets.(connectors.SecretStore)
	for _, obj := range rows {
		var d struct {
			Spec struct {
				Kind   string
				Config struct {
					BaseURL string `yaml:"baseUrl"`
					Model   string `yaml:"defaultModel"`
				}
				Auth struct{ Secret struct{ Source string } }
			}
		}
		if obj == nil || yaml.Unmarshal(obj.Content, &d) != nil || !(d.Spec.Kind == "llm" || d.Spec.Kind == "openai") {
			continue
		}
		key, err := connectors.ResolveSecret(d.Spec.Auth.Secret.Source, store, nil)
		c := ProviderCfg{BaseURL: d.Spec.Config.BaseURL, Model: d.Spec.Config.Model, APIKey: key}.normalized()
		if err != nil || !c.ready() || !safeEndpoint(c.BaseURL) || !guideModel.MatchString(c.Model) {
			continue
		}
		if obj.Name == ProviderName {
			return c, obj.Name
		}
		if !out.ready() {
			out = c
			name = obj.Name
		}
	}
	return out, name
}
func (s *Service) modelClient() *http.Client {
	c := &http.Client{Timeout: 90 * time.Second}
	if s.Client != nil {
		*c = *s.Client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}
func (s *Service) checkModel(ctx context.Context, a onboardingRequest) (ProviderCfg, error) {
	c := a.Provider.normalized()
	if a.Existing {
		c = s.savedModel(ctx)
	}
	if !c.ready() || c.Insecure || !safeEndpoint(c.BaseURL) || !guideModel.MatchString(c.Model) {
		return ProviderCfg{}, errors.New("请填写 HTTPS 地址、API Key 和模型名称")
	}
	client := &Service{Client: s.modelClient()}
	// Reasoning models count hidden reasoning against the completion budget.
	// A 48-token probe can return HTTP 200 with an empty final message.
	reply, err := client.chat(ctx, c, "Reply only with OK.", "ping", 1024)
	if err == nil && strings.TrimSpace(reply) == "" {
		return ProviderCfg{}, errors.New("模型已响应但没有返回文本，请重试或选择其他对话模型")
	}
	if err != nil {
		return ProviderCfg{}, errors.New("模型连接失败，请核对地址、模型名称和 API Key")
	}
	return c, nil
}
func (s *Service) models(ctx context.Context, c ProviderCfg) (any, error) {
	if !safeEndpoint(c.BaseURL) || c.Insecure || c.APIKey == "" {
		return nil, errors.New("请填写 HTTPS 地址和 API Key")
	}
	address := c.BaseURL + "/models"
	google := c.BaseURL == "https://generativelanguage.googleapis.com/v1beta/openai"
	if google {
		address = "https://generativelanguage.googleapis.com/v1beta/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("模型地址无效")
	}
	if google {
		req.Header.Set("x-goog-api-key", c.APIKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := s.modelClient().Do(req)
	if err != nil {
		return nil, errors.New("无法获取模型列表，可手填名称")
	}
	defer resp.Body.Close()
	type model struct {
		ID                         string
		Name                       string
		SupportedGenerationMethods []string
	}
	var data struct{ Data, Models []model }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) != nil {
		return nil, errors.New("模型列表不可用，请核对地址和 Key，或手填名称")
	}
	if google {
		for _, m := range data.Models {
			if slices.Contains(m.SupportedGenerationMethods, "generateContent") {
				data.Data = append(data.Data, model{ID: strings.TrimPrefix(m.Name, "models/")})
			}
		}
	}
	var names []string
	for _, m := range data.Data {
		if guideModel.MatchString(m.ID) && !strings.Contains(m.ID, c.APIKey) && !guideSensitive(m.ID) && !slices.Contains(names, m.ID) {
			names = append(names, m.ID)
		}
		if len(names) >= 500 {
			break
		}
	}
	if len(names) == 0 {
		return nil, errors.New("没有可用模型，可手填名称")
	}
	return map[string]any{"models": names}, nil
}
