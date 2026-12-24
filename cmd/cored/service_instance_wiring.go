// service_instance_wiring.go —— ServiceInstance 现实面接线（issue #392）。
//
// 病灶：5 个 ServiceDesc 声明系统全亮「还没有实例」（attention.go 判据「声明≠现实即 high」
// 上线后旧账全量曝光）——运行中的服务（spawn 桥整夜受理）不注册 ServiceInstance 也不喂
// 心跳，声明面与现实面对不上账。
//
// 接线面（issue body 修法 1）：spawn 桥受理时自动 upsert ServiceInstance（scope=ServiceDesc
// 所在 scope，field_manager=spawn-bridge）+ 完成信号回喂实例 lastHeartbeat——声明系统有真实
// 运行面时实例自动出现/续命。读写都走文档库真账（repository.Get/Write，乐观锁随 RV）——
// 不另立影子账，attention/资料页/对象库读同一份对象。
//
// 边界：repo 缺席=零翻转（诚实缺席不编造实例）；ServiceDesc 解析缺席=不写（不知道 scope
// 不发明）；写失败只 stderr 注记不翻转 spawn/续行（登记是附带动作非闸门——wbRecordSessionWriteback
// 同口径）。同轮并发 upsert 以乐观锁冲突重读一次兜底，仍冲突=放弃本轮（下一轮心跳再续）。
package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// instanceRegistrar ServiceInstance 现实面登记口面（装配层注入；nil=零翻转——旧行为）。
type instanceRegistrar func(rec workflow.ServiceSpawnRecord, session string) error

// serviceInstanceDoc ServiceInstance 现实面文档形状（status.lastHeartbeat/lastSession/
// lastRun/lastWorkflow 为本接线面的真账键——attention/健康探针读同一形态）。
type serviceInstanceDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name   string            `yaml:"name"`
		Scope  string            `yaml:"scope"`
		Labels map[string]string `yaml:"labels,omitempty"`
	} `yaml:"metadata"`
	Spec struct {
		DescRef    string   `yaml:"descRef,omitempty"`
		AgentRefs  []string `yaml:"agentRefs,omitempty"`
		MetricsRef string   `yaml:"metricsRef,omitempty"`
	} `yaml:"spec"`
	Status struct {
		Phase         string `yaml:"phase"`
		FieldManager  string `yaml:"fieldManager"`
		LastHeartbeat string `yaml:"lastHeartbeat"`
		LastSession   string `yaml:"lastSession,omitempty"`
		LastRun       string `yaml:"lastRun,omitempty"`
		LastWorkflow  string `yaml:"lastWorkflow,omitempty"`
	} `yaml:"status"`
}

// serviceDescAnchor ServiceDesc 声明定位（scope+agentRefs 现读——实例文档须落 ServiceDesc
// 同 scope，attention.go 的声明×实例对账才命中）。
func serviceDescAnchor(repo repository.Repository, service string) (scope string, agentRefs []string, ok bool) {
	if repo == nil || strings.TrimSpace(service) == "" {
		return "", nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	descs, err := repo.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		return "", nil, false
	}
	var raw []byte
	for _, o := range descs {
		if o.Name == service {
			raw, scope = o.Content, o.Scope
			if o.Scope == "global" {
				break // global 同名优先（serviceJobLookup 同款确定性投影）
			}
		}
	}
	if raw == nil {
		return "", nil, false
	}
	// agentRefs 现读（声明面 spec.instances[].agentRefs——实例接线不发明 agent；多文档
	// 逐文档解码，frontmatter/body 合并语义与 decodeDeveloperServiceDesc 同源）。
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	for {
		var doc struct {
			Kind string `yaml:"kind"`
			Spec struct {
				Instances []struct {
					Name      string   `yaml:"name"`
					AgentRefs []string `yaml:"agentRefs"`
				} `yaml:"instances"`
			} `yaml:"spec"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc.Kind != "" && doc.Kind != schemelib.KindServiceDesc {
			continue
		}
		for _, in := range doc.Spec.Instances {
			if in.Name == "" || in.Name == service {
				agentRefs = in.AgentRefs
			}
		}
	}
	return scope, agentRefs, scope != ""
}

// upsertServiceInstance spawn 受理/回执的现实面入库（issue #392）：实例缺席=新建（phase=
// Running，fieldManager=spawn-bridge，lastHeartbeat=此刻）；在册=只续 status（lastHeartbeat/
// lastSession/lastRun/lastWorkflow）不动 spec/labels 声明面。写失败=错误返回（调用方注记
// 不翻转派发）。
func upsertServiceInstance(repo repository.Repository, service, session string, rec workflow.ServiceSpawnRecord) error {
	if repo == nil {
		return nil // 零翻转：库缺席=诚实缺席（不发明实例谎称现实）
	}
	scope, agentRefs, ok := serviceDescAnchor(repo, service)
	if !ok {
		return fmt.Errorf("service 实例接线：ServiceDesc 缺席（service=%s——无声明 scope 不发明实例）", service)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now().UTC().Format(time.RFC3339)
	build := func(phase string) []byte {
		var doc serviceInstanceDoc
		doc.APIVersion, doc.Kind = "core/v1", schemelib.KindServiceInstance
		doc.Metadata.Name, doc.Metadata.Scope = service, scope
		doc.Metadata.Labels = map[string]string{"core/origin": "spawn-bridge"}
		doc.Spec.DescRef = "ServiceDesc/" + scope + "/" + service
		doc.Spec.AgentRefs = agentRefs
		doc.Status.Phase = phase
		doc.Status.FieldManager = "spawn-bridge"
		doc.Status.LastHeartbeat = now
		doc.Status.LastSession = strings.TrimSpace(session)
		if rec.Run > 0 {
			doc.Status.LastRun = fmt.Sprintf("%d", rec.Run)
		}
		doc.Status.LastWorkflow = strings.TrimSpace(rec.Workflow)
		b, err := yaml.Marshal(&doc)
		if err != nil {
			return nil
		}
		return b
	}
	// 读-改-写（乐观锁随 RV——冲突=重读一次，仍冲突=放弃本轮，下一轮心跳再续）。
	for attempt := 0; attempt < 2; attempt++ {
		existing, err := repo.Get(ctx, schemelib.KindServiceInstance, scope, service)
		if err != nil || existing == nil {
			b := build("Running")
			if b == nil {
				return fmt.Errorf("service 实例接线：YAML 编组失败（service=%s）", service)
			}
			if _, _, werr := repo.Write(ctx, &repository.Object{
				Kind: schemelib.KindServiceInstance, Scope: scope, Name: service, Content: b,
			}, "spawn-bridge", "service-instance-wiring:"+service); werr != nil {
				return werr
			}
			return nil
		}
		var doc serviceInstanceDoc
		if err := yaml.Unmarshal(existing.Content, &doc); err != nil {
			doc.Status.Phase = "Running"
		}
		if doc.Status.Phase == "" {
			doc.Status.Phase = "Running"
		}
		doc.Status.FieldManager = "spawn-bridge"
		doc.Status.LastHeartbeat = now
		if s := strings.TrimSpace(session); s != "" {
			doc.Status.LastSession = s
		}
		if rec.Run > 0 {
			doc.Status.LastRun = fmt.Sprintf("%d", rec.Run)
		}
		if w := strings.TrimSpace(rec.Workflow); w != "" {
			doc.Status.LastWorkflow = w
		}
		existing.Content, _ = yaml.Marshal(&doc)
		if _, _, werr := repo.Write(ctx, existing, "spawn-bridge", "service-instance-heartbeat:"+service); werr != nil {
			if attempt == 0 {
				continue // 乐观锁冲突：重读再试一次
			}
			return werr
		}
		return nil
	}
	return nil
}

// bindServiceInstanceWiring ServiceInstance 现实面装配（issue #392）：桥受理回执即登记实例
// 并喂心跳；完成信号命中（matched）亦续一拍心跳（会话完成=服务现实面仍有活动）。bridge/repo
// 任一缺席=noop 零翻转。
func bindServiceInstanceWiring(bridge *serviceSpawnBridge, repo repository.Repository, logf func(string, ...any)) {
	if bridge == nil || repo == nil {
		return
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	bridge.SetInstanceRegistrar(func(rec workflow.ServiceSpawnRecord, session string) error {
		if err := upsertServiceInstance(repo, rec.Service, session, rec); err != nil {
			return err
		}
		logf("service 实例已登记/续命（issue #392：service=%s run=%d session=%s scope 按 ServiceDesc 声明）",
			rec.Service, rec.Run, session)
		return nil
	})
}
