package main

import (
	"context"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Chat keeps its own approved account bindings. A shared Pool contributes
// eligibility and observations, never credentials, headers or an executable.
type chatModelPicker struct {
	src      sessionpolicy.Reader
	health   *providerhealth.Registry
	rotation modelRotation
}

func (p *chatModelPicker) selectModel(ctx context.Context, primary *repository.Object) (*repository.Object, error) {
	var doc struct {
		Spec struct {
			Config struct {
				Routing *modelSelections `yaml:"modelRouting"`
			} `yaml:"config"`
		} `yaml:"spec"`
	}
	if primary == nil || yaml.Unmarshal(primary.Content, &doc) != nil {
		return nil, fmt.Errorf("对话模型声明不可读")
	}
	opts := doc.Spec.Config.Routing
	if opts == nil {
		return primary, nil
	}
	ref := schemelib.KindProvider + "/global/" + primary.Name
	pool, err := opts.modelPool(ctx, p.src, ref)
	if err != nil {
		return nil, err
	}
	if pool == nil || primary.ResourceVersion <= 0 || pool.versions[ref] != primary.ResourceVersion {
		return nil, fmt.Errorf("对话模型缺少有效的池或账号版本已变化")
	}
	account, err := pool.pick(modelRoute{}, p.health, &p.rotation)
	if err != nil {
		return nil, err
	}
	if !providerAllowed(ctx, account.Spec.System) {
		return nil, fmt.Errorf("对话模型账号不属于当前系统")
	}
	binding := account.ref
	if local := pool.aliases[binding]; local != "" {
		binding = local
	}
	if binding == ref {
		return primary, nil
	}
	selected, err := p.src.Get(ctx, schemelib.KindProvider, "global", globalProviderName(binding))
	if err != nil || selected == nil || selected.ResourceVersion != pool.versions[binding] {
		return nil, fmt.Errorf("对话模型账号版本已变化")
	}
	return selected, nil
}
