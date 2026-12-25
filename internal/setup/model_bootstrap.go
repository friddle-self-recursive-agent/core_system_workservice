package setup

import (
	"context"
	"errors"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ModelProfiles is a projection of the installed declarations. No secrets or
// model requests are needed to render an installer or an empty settings page.
func ModelProfiles(ctx context.Context, objects ObjectReader) []modelprovider.Profile {
	profiles := modelprovider.Catalog()
	if objects == nil {
		return profiles
	}
	rows, err := objects.List(ctx, schemelib.KindConnectorOps, "global")
	if err != nil {
		return profiles
	}
	for i, p := range profiles {
		for _, row := range rows {
			if row != nil && row.Scope == "global" && row.Name == p.Connector {
				spec := scheme.SpecOfYAMLDoc(row.Content)
				profiles[i].Installed = spec[schemelib.ConnectorOpsFieldEnabled] != false
				cfg, _ := spec[schemelib.ConnectorOpsFieldConfig].(map[string]any)
				// An agent connector may be switched between an API key and its CLI's login file.
				if auth, _ := cfg["agentAuthScheme"].(string); auth == "bearer" || auth == p.ID+"-auth-file" {
					profiles[i].Auth = auth
				}
				break
			}
		}
	}
	return profiles
}

// Setup installs only the two pinned declarations. Re-entry leaves custom
// bindings alone. Nothing here downloads packages or runs installation scripts.
func (s *Service) bootstrapModels(ctx context.Context) error {
	if s.Objects == nil || s.Applier == nil {
		return errors.New("模型连接器初始化需要对象读写权限")
	}
	existing, err := s.Objects.List(ctx, schemelib.KindConnectorOps, "global")
	if err != nil {
		return errors.New("无法读取已安装的模型连接器")
	}
	for _, p := range modelprovider.Catalog() {
		if !p.Builtin {
			continue
		}
		found := false
		for _, o := range existing {
			if o != nil && o.Scope == "global" && o.Name == p.Connector {
				found = true
				break
			}
		}
		if found {
			continue
		}
		raw, ok := modelprovider.Builtin(p.ID)
		if !ok {
			return errors.New("缺少内置模型连接器")
		}
		_, err := s.Applier.Apply(ctx, &repository.Object{Kind: schemelib.KindConnectorOps, Name: p.Connector, Scope: "global", Content: raw},
			apply.Options{FieldManager: "setup", ReasonRef: "setup/model-bootstrap"})
		if err != nil {
			return errors.New("模型连接器初始化失败 " + p.Connector)
		}
	}
	return nil
}
