// Package metricsystem —— llm-metric-system（ServiceDesc）+ magpie-metric-system-instance
// （ServiceInstance）的声明资产与机读校验（issue #255）。
//
// 声明面只放形态与引用：docker 部署（镜像/端口/卷/env）、指标采集口径、`secret:magpie-*`
// 凭据引用；不放任何 token 值。安装执行面复用 connectops-magpie 的 install op（同一套
// pull→up→health→metric 步骤），本包只提供“一键安装”的声明投影与只读读面。
package metricsystem

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
)

// 声明身份（读面/测试共用的单点）。
const (
	DescName     = "llm-metric-system"
	InstanceName = "magpie-metric-system-instance"
	Scope        = "llm-metric"
	PageID       = "magpie-metric"
	OpInstall    = "install"
	OpMetric     = "metric-query"
	// MetricEndpoint 一键查询入口（GET；window/groupBy 查询参数与 op 入参同词形）。
	MetricEndpoint = "/v1/connectops/magpie/metric-query"
	// HealthEndpoint 网关健康入口（GET）。
	HealthEndpoint = "/v1/connectops/magpie/health"
)

//go:embed objects/llm-metric-system.yaml objects/magpie-metric-system-instance.yaml objects/goal.md objects/desc.md
var assets embed.FS

// DescYAML ServiceDesc 声明原文（apply/页面模板的只读源）。
func DescYAML() []byte { return mustAsset("objects/llm-metric-system.yaml") }

// InstanceYAML ServiceInstance 声明原文。
func InstanceYAML() []byte { return mustAsset("objects/magpie-metric-system-instance.yaml") }

// Goal 声明目标文档（goalRef 指向的同源文本）。
func Goal() []byte { return mustAsset("objects/goal.md") }

// Desc 声明描述文档（descRef 指向的同源文本）。
func Desc() []byte { return mustAsset("objects/desc.md") }

func mustAsset(name string) []byte {
	b, err := assets.ReadFile(name)
	if err != nil {
		panic("metricsystem: 内嵌声明资产缺失: " + name)
	}
	return b
}

// Decl 声明结构投影（只用于准入校验与读面，不参与业务写）。
type Decl struct {
	Name    string            `yaml:"name"`
	DocType string            `yaml:"docType"`
	Scope   string            `yaml:"scope"`
	Labels  map[string]string `yaml:"labels"`
	Spec    struct {
		GoalRef string   `yaml:"goalRef"`
		DescRef string   `yaml:"descRef"`
		Domains []string `yaml:"domains"`
		// Concepts 概念宿主：metrics=指标名闭集。
		Concepts struct {
			Metrics []string `yaml:"metrics"`
		} `yaml:"concepts"`
		Pages []map[string]any `yaml:"pages"`
		Docs  []any            `yaml:"docs"`
		Ops   []struct {
			Op         string         `yaml:"op"`
			Idempotent bool           `yaml:"idempotent"`
			Params     map[string]any `yaml:"params"`
			Job        string         `yaml:"job"`
		} `yaml:"ops"`
		Instances []struct {
			Name      string   `yaml:"name"`
			AgentRefs []string `yaml:"agentRefs"`
		} `yaml:"instances"`
	} `yaml:"spec"`
	Status map[string]any `yaml:"status"`
}

// Instance 声明结构投影（ServiceInstance）。
type Instance struct {
	Name    string            `yaml:"name"`
	DocType string            `yaml:"docType"`
	Scope   string            `yaml:"scope"`
	Labels  map[string]string `yaml:"labels"`
	Spec    struct {
		AgentRefs   []string `yaml:"agentRefs"`
		MetricsInfo struct {
			Store   string            `yaml:"store"`
			Queries map[string]string `yaml:"queries"`
		} `yaml:"metricsInfo"`
	} `yaml:"spec"`
	Status map[string]any `yaml:"status"`
}

// ParseDesc 解析 ServiceDesc（frontmatter + body 两文档合并）。
func ParseDesc(raw []byte) (Decl, error) {
	var d Decl
	if err := decodeDocs(raw, &d); err != nil {
		return d, fmt.Errorf("llm-metric-system ServiceDesc 不可解析: %w", err)
	}
	return d, nil
}

// ParseInstance 解析 ServiceInstance。
func ParseInstance(raw []byte) (Instance, error) {
	var in Instance
	if err := decodeDocs(raw, &in); err != nil {
		return in, fmt.Errorf("magpie-metric-system-instance ServiceInstance 不可解析: %w", err)
	}
	return in, nil
}

// decodeDocs 顺序解码多文档 YAML 到同一结构（frontmatter 出 name/scope，body 出 spec）。
// yaml.Unmarshal 只取首文档，会把 body 静默丢掉——这里显式逐文档解码。
func decodeDocs(raw []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	seen := 0
	for {
		var doc any
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		seen++
		b, err := yaml.Marshal(doc)
		if err != nil {
			return err
		}
		if err := yaml.Unmarshal(b, out); err != nil {
			return err
		}
	}
	if seen == 0 {
		return fmt.Errorf("空 YAML")
	}
	return nil
}

// DockerSpec 部署形态投影（install op params.docker）。
type DockerSpec struct {
	Image         string   `json:"image"`
	ContainerName string   `json:"containerName"`
	ContainerPort int      `json:"containerPort"`
	HostPort      int      `json:"hostPort"`
	Volumes       []string `json:"volumes"`
	Env           []string `json:"env"`
	HealthPath    string   `json:"healthPath"`
	MetricsPath   string   `json:"metricsPath"`
	SecretRefs    []string `json:"secretRefs"`
}

// ValidateDesc ServiceDesc 准入：身份/必填 refs/install 写面/部署形态/凭据引用。
func ValidateDesc(d Decl) error {
	if d.Name != DescName {
		return fmt.Errorf("ServiceDesc name 须 %s，得 %q", DescName, d.Name)
	}
	if d.DocType != "ServiceDesc" {
		return fmt.Errorf("docType 须 ServiceDesc，得 %q", d.DocType)
	}
	if strings.TrimSpace(d.Scope) == "" {
		return fmt.Errorf("ServiceDesc scope 缺席")
	}
	if strings.TrimSpace(d.Spec.GoalRef) == "" || strings.TrimSpace(d.Spec.DescRef) == "" {
		return fmt.Errorf("ServiceDesc 必填 goalRef/descRef 缺席")
	}
	if len(d.Spec.Instances) != 1 || d.Spec.Instances[0].Name != InstanceName {
		return fmt.Errorf("instances 须恰为 [%s]，得 %+v", InstanceName, d.Spec.Instances)
	}
	ds, err := DockerOf(d)
	if err != nil {
		return err
	}
	if ds.Image == "" || ds.ContainerPort <= 0 || ds.HostPort <= 0 {
		return fmt.Errorf("docker 部署形态不完整（image/containerPort/hostPort 必填）: %+v", ds)
	}
	if len(ds.Volumes) == 0 {
		return fmt.Errorf("docker 部署形态缺 volumes（数据不落盘）")
	}
	if len(ds.SecretRefs) == 0 {
		return fmt.Errorf("docker 部署形态缺 secretRefs（凭据引用式）")
	}
	for _, ref := range ds.SecretRefs {
		if !strings.HasPrefix(ref, "secret:magpie-") {
			return fmt.Errorf("secretRefs 须为 secret:magpie-* 引用，得 %q", ref)
		}
	}
	for _, env := range ds.Env {
		if strings.HasPrefix(env, "MAGPIE_GATEWAY_KEY=") && !strings.Contains(env, "=secret:") {
			return fmt.Errorf("env 里的凭据必须是 secret: 引用，不得明文: %q", env)
		}
	}
	return nil
}

// DockerOf 从 install op params 取部署形态（缺 op/params=显式错误）。
func DockerOf(d Decl) (DockerSpec, error) {
	var out DockerSpec
	for _, op := range d.Spec.Ops {
		if op.Op != OpInstall {
			continue
		}
		params := op.Params
		if mode, _ := params["mode"].(string); mode != "docker" {
			return out, fmt.Errorf("install params.mode 须 docker，得 %q", mode)
		}
		docker, ok := params["docker"].(map[string]any)
		if !ok {
			return out, fmt.Errorf("install params.docker 缺席")
		}
		out.Image = stringOf(docker["image"])
		out.ContainerName = stringOf(docker["containerName"])
		out.ContainerPort = intOf(docker["containerPort"])
		out.HostPort = intOf(docker["hostPort"])
		out.Volumes = stringsOf(docker["volumes"])
		out.Env = stringsOf(docker["env"])
		out.HealthPath = stringOf(docker["healthPath"])
		out.MetricsPath = stringOf(docker["metricsPath"])
		out.SecretRefs = stringsOf(params["secretRefs"])
		return out, nil
	}
	return out, fmt.Errorf("ServiceDesc 缺 ops[op=%s]（安装执行面）", OpInstall)
}

// ValidateInstance ServiceInstance 准入：身份/所属 scope/指标查询口径。
func ValidateInstance(in Instance, desc Decl) error {
	if in.Name != InstanceName {
		return fmt.Errorf("ServiceInstance name 须 %s，得 %q", InstanceName, in.Name)
	}
	if in.DocType != "ServiceInstance" {
		return fmt.Errorf("docType 须 ServiceInstance，得 %q", in.DocType)
	}
	if in.Scope != desc.Scope {
		return fmt.Errorf("ServiceInstance scope 须与 ServiceDesc 一致（%q），得 %q", desc.Scope, in.Scope)
	}
	if in.Spec.MetricsInfo.Store != "magpie" {
		return fmt.Errorf("metricsInfo.store 须 magpie，得 %q", in.Spec.MetricsInfo.Store)
	}
	q, ok := in.Spec.MetricsInfo.Queries[OpMetric]
	if !ok || !strings.Contains(q, "window=") || !strings.Contains(q, "groupBy=") {
		return fmt.Errorf("metricsInfo.queries.metric-query 须含 window/groupBy 口径，得 %q", q)
	}
	return nil
}

// Validate 两份声明一起过闸（读面/启动自检单点）。
func Validate() (Decl, Instance, error) {
	d, err := ParseDesc(DescYAML())
	if err != nil {
		return d, Instance{}, err
	}
	in, err := ParseInstance(InstanceYAML())
	if err != nil {
		return d, in, err
	}
	if err := ValidateDesc(d); err != nil {
		return d, in, err
	}
	if err := ValidateInstance(in, d); err != nil {
		return d, in, err
	}
	return d, in, nil
}

// PlanStep 一键安装步骤投影（与 connectops-magpie install 的步骤 id 同源）。
type PlanStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Phase string `json:"phase"`
}

// InstallPlan 标准安装流程：拉镜像 → 起容器 → 健康探查 → 指标自检。
func InstallPlan() []PlanStep {
	return []PlanStep{
		{ID: "pull", Title: "拉镜像", Phase: "Executing"},
		{ID: "up", Title: "起容器", Phase: "Executing"},
		{ID: "health", Title: "健康探查 /health", Phase: "Verifying"},
		{ID: "metric", Title: "指标自检 metric-query（samples>0）", Phase: "Verifying"},
	}
}

// MetricExample 指标读面示例（字段/单位与 connectops-magpie 回执同一单点）。
func MetricExample() map[string]any { return magpie.MetricExample() }

// View 读面投影（GET /v1/metric-system）：声明原文 + 部署形态 + 安装步骤 + 指标示例。
func View() (map[string]any, error) {
	d, in, err := Validate()
	if err != nil {
		return nil, err
	}
	ds, _ := DockerOf(d)
	return map[string]any{
		"system":          DescName,
		"desc":            string(DescYAML()),
		"instance":        string(InstanceYAML()),
		"instanceName":    InstanceName,
		"scope":           d.Scope,
		"goal":            string(Goal()),
		"descDoc":         string(Desc()),
		"deployment":      ds,
		"installPlan":     InstallPlan(),
		"metricEndpoint":  MetricEndpoint,
		"healthEndpoint":  HealthEndpoint,
		"metricExample":   MetricExample(),
		"instanceQueries": in.Spec.MetricsInfo.Queries,
	}, nil
}

func stringOf(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	}
	return 0
}

func stringsOf(v any) []string {
	rows, ok := v.([]any)
	if !ok {
		if rows2, ok := v.([]string); ok {
			return rows2
		}
		return nil
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if s, ok := row.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
