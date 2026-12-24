package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Only an explicit model selection opts in. An Agent pool would change the
// executing identity and its permissions. This pool selects an account only.
type modelSelections struct {
	Providers  []string                            `yaml:"providers"`
	Selections []schemelib.AgentSpecSelectionsItem `yaml:"selections"`
}

type modelAccountPool struct {
	key        string
	selector   []byte
	candidates []workflow.PoolCandidate
	accounts   map[string]agentCLIProvider
	versions   map[string]int64
	aliases    map[string]string
}

func (a modelSelections) modelPool(ctx context.Context, src sessionpolicy.Reader, primary string) (*modelAccountPool, error) {
	var pool, selector string
	for _, s := range a.Selections {
		if s.Purpose != "model" {
			continue
		}
		if pool != "" || s.Pool == "" || s.Tier != "" {
			return nil, fmt.Errorf("模型账号需要唯一的同模型 Pool")
		}
		pool, selector = s.Pool, s.Selector
	}
	if pool == "" {
		return nil, nil
	}
	// 调用方可能传裸名：先归一为完整 Provider 引用，再做别名展开（concepts/alias.md）。
	primary = schemelib.KindProvider + "/global/" + globalProviderName(primary)
	p := &modelAccountPool{accounts: map[string]agentCLIProvider{}, versions: map[string]int64{}, aliases: map[string]string{}}
	// 引用可以是别名：装配期展开到实际对象，版本同时钉住别名与目标。
	var err error
	expand := func(ref string) (string, error) {
		target, _, err := aliasResolve(ctx, src, p.versions, ref)
		return target, err
	}
	if primary, err = expand(primary); err != nil {
		return nil, err
	}
	if pool, err = expand(pool); err != nil {
		return nil, err
	}
	if selector != "" {
		if selector, err = expand(selector); err != nil {
			return nil, err
		}
	}
	p.key = pool + "|" + selector
	get := func(ref, kind string) ([]byte, error) {
		k, scope, key, err := sessionpolicy.Split(ref)
		if err != nil || k != kind || scope != "global" {
			return nil, fmt.Errorf("模型池需要 %s/global 引用", kind)
		}
		obj, err := src.Get(ctx, k, scope, key)
		if err != nil || obj == nil || obj.ResourceVersion <= 0 {
			return nil, fmt.Errorf("模型池缺少有效的 %s", ref)
		}
		p.versions[ref] = obj.ResourceVersion
		return obj.Content, nil
	}
	data, err := get(pool, schemelib.KindPool)
	if err != nil {
		return nil, err
	}
	var def schemelib.SpecDocument[schemelib.PoolSpec]
	if yaml.Unmarshal(data, &def) != nil || !strings.EqualFold(def.Spec.Type, "provider") || (def.Spec.Fallback != "" && def.Spec.Fallback != "empty") {
		return nil, fmt.Errorf("模型池只接受 Provider 和空池停止策略")
	}
	p.candidates = workflow.DecodePoolCandidates(data)
	if len(p.candidates) == 0 {
		return nil, fmt.Errorf("模型池没有成员")
	}
	if selector != "" {
		p.selector, err = get(selector, schemelib.KindSelector)
		if err != nil {
			return nil, err
		}
		if err = validateModelSelector(p.selector); err != nil {
			return nil, err
		}
	}
	// Some workflows have their own restricted executable. Resolve only
	// Providers the Agent already lists, never substitute a pool's connector.
	read := func(ref string) (agentCLIProvider, error) {
		data, err := get(ref, schemelib.KindProvider)
		if err != nil {
			return agentCLIProvider{}, err
		}
		x := agentCLIProvider{ref: ref, revision: p.versions[ref]}
		if yaml.Unmarshal(data, &x) != nil || x.Spec.Auth.Scheme != "bearer" || !strings.HasPrefix(x.Spec.Auth.Secret.Source, "secret:") || x.Spec.Auth.Secret.Source == "secret:" || len(x.Spec.Config.CredentialFiles) > 0 || x.Spec.Config.DefaultModel == "" || !strings.HasPrefix(x.Spec.Config.BaseURL, "https://") {
			return x, fmt.Errorf("模型池成员必须是有模型配置的独立 bearer 账号")
		}
		return x, nil
	}
	local := map[string]agentCLIProvider{}
	localRefs := []string{primary}
	for _, ref := range a.Providers {
		t, err := expand(ref)
		if err != nil {
			return nil, err
		}
		localRefs = append(localRefs, t)
	}
	for _, ref := range localRefs {
		if _, ok := local[ref]; ok {
			continue
		}
		v, err := read(ref)
		if err != nil {
			return nil, err
		}
		local[ref] = v
	}
	base := local[primary]
	bySource := map[string]agentCLIProvider{}
	for _, v := range local {
		if v.Spec.Connector != base.Spec.Connector || !sameModel(base, v) {
			return nil, fmt.Errorf("Agent 模型账号配置不一致")
		}
		if _, exists := bySource[v.Spec.Auth.Secret.Source]; exists {
			return nil, fmt.Errorf("Agent 模型账号重复")
		}
		bySource[v.Spec.Auth.Secret.Source] = v
	}
	for i, c := range p.candidates {
		if _, duplicate := p.accounts[c.Ref]; duplicate || c.Weight < 0 || c.Weight > 1000000 {
			return nil, fmt.Errorf("模型池成员重复或权重无效")
		}
		account, ok := local[c.Ref]
		if !ok {
			account, err = read(c.Ref)
			if err != nil {
				return nil, err
			}
		}
		// A shared account may be represented by a connector-local Provider.
		// Both declarations must already point to exactly the same secret and
		// service. Never grant a new credential by merely editing Pool.members.
		v, ok := bySource[account.Spec.Auth.Secret.Source]
		if !ok || !sameModel(v, account) || (account.Spec.Connector == base.Spec.Connector && v.ref != c.Ref) {
			return nil, fmt.Errorf("模型池成员与 Agent 已授权的 Provider 不匹配")
		}
		delete(bySource, account.Spec.Auth.Secret.Source)
		if account.Spec.Enabled != nil && !*account.Spec.Enabled {
			p.candidates[i].Healthy = false
		}
		// Keep one health observation and audit identity across all executors.
		if v.ref != c.Ref {
			p.aliases[c.Ref] = v.ref
		}
		v.ref, v.revision = c.Ref, account.revision
		p.accounts[c.Ref] = v
	}
	if len(bySource) != 0 {
		return nil, fmt.Errorf("Agent 模型账号未登记到池中")
	}
	return p, nil
}

func sameModel(a, b agentCLIProvider) bool {
	return a.Spec.TrustLevel == b.Spec.TrustLevel && a.Spec.Config.BaseURL == b.Spec.Config.BaseURL && a.Spec.Config.DefaultModel == b.Spec.Config.DefaultModel && a.Spec.Config.SystemGroup == b.Spec.Config.SystemGroup
}

// The general selector also supports legacy fallbacks. Never ignore a filter
// we cannot enforce when it controls which secret is handed to a worker.
func validateModelSelector(raw []byte) error {
	var d schemelib.SpecDocument[map[string]any]
	invalid := fmt.Errorf("模型账号 Selector 仅支持 provider、健康过滤、标签和权重轮转")
	if yaml.Unmarshal(raw, &d) != nil || d.Spec == nil {
		return invalid
	}
	for k, v := range d.Spec {
		switch k {
		case schemelib.SelectorFieldTarget:
			if v != "provider" && v != "any" {
				return invalid
			}
		case schemelib.SelectorFieldStrategy:
			if v != "roundRobin" && v != "weighted" {
				return invalid
			}
		case schemelib.SelectorFieldWeights:
			if v != "from-pool" {
				return invalid
			}
		case schemelib.SelectorFieldFilter:
			filter, ok := v.(map[string]any)
			if !ok {
				return invalid
			}
			for name, value := range filter {
				if name == "healthyOnly" && value == true {
					continue
				}
				labels, ok := value.(map[string]any)
				if name != "matchLabels" || !ok {
					return invalid
				}
				for _, label := range labels {
					switch label.(type) {
					case string, int, bool:
					default:
						return invalid
					}
				}
			}
		default:
			return invalid
		}
	}
	return nil
}

type modelRoute struct {
	resume string
	probe  string
}

// Cursor scope is the pool and selector, independent of unrelated workflow
// run numbers. Previews, diagnostics and native session resumes consume no turn.
type modelRotation struct{ cursors sync.Map }

func (m *modelRotation) next(key string) int {
	v, _ := m.cursors.LoadOrStore(key, new(atomic.Uint64))
	return int(v.(*atomic.Uint64).Add(1) - 1)
}

func (p *modelAccountPool) pick(route modelRoute, health *providerhealth.Registry, rotation *modelRotation) (agentCLIProvider, error) {
	members := slices.Clone(p.candidates)
	observations := make(map[string]providerhealth.Observation, len(members))
	for i, c := range members {
		a := p.accounts[c.Ref]
		if alias := p.aliases[c.Ref]; alias != "" {
			obs := health.Read(c.Ref, p.accounts[c.Ref].revision)
			if localBindingExcludes(health.Read(alias, p.versions[alias]), obs, time.Now()) {
				members[i].Healthy = false
			}
		}
		obs := health.Read(c.Ref, a.revision)
		if a.Spec.Enabled != nil && !*a.Spec.Enabled || obs.Status != "ok" || route.resume != "" && route.resume != c.Ref {
			members[i].Healthy = false
		}
		observations[c.Ref] = obs
	}
	round := 0
	if route.resume == "" {
		round = rotation.next(p.key)
	}
	selected, _, ok := workflow.SelectPoolMember(members, p.selector, round)
	if !ok {
		return agentCLIProvider{}, fmt.Errorf("模型池没有符合条件的可用账号")
	}
	v := p.accounts[selected]
	obs := observations[selected]
	v.observed = &obs.CheckedAt
	return v, nil
}

// localBindingExcludes 专用执行器用同 Secret 的本地绑定表示共享账号时，该绑定是否把成员排除。
// 池内调用只刷新共享账号的观察，本地观察会停在入池前的最后一次记录：未检查、已过期或早于
// 观察有效期的失败都不代表当前状态。管理员手动标记和仍然新鲜的失败才排除。同一个账号以更新的
// 观察为准：共享账号在本地失败之后被巡检或其它执行者确认可用，本地失败不再排除。
func localBindingExcludes(local, shared providerhealth.Observation, now time.Time) bool {
	switch {
	case local.Status == "ok" || local.Reason == "unchecked" || local.Reason == "expired":
		return false
	case local.Reason == "manual-broken" || local.Reason == "disabled":
		return true
	}
	if !shared.CheckedAt.IsZero() && shared.CheckedAt.After(local.CheckedAt) {
		return false
	}
	return !local.CheckedAt.IsZero() && now.Sub(local.CheckedAt) <= providerhealth.TTL
}
