package sessionpolicy

import (
	"context"
	"errors"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// DocumentPolicy keeps the project revision separate from the effective
// revision. A first project save must always use resourceVersion zero.
type DocumentPolicy struct {
	Ref             string `json:"ref"`
	Revision        int64  `json:"revision"`
	ProjectRevision int64  `json:"projectRevision"`
	Rule            Rule   `json:"spec"`
}

func DocumentRules(ctx context.Context, src Reader, system string) (DocumentPolicy, error) {
	var p DocumentPolicy
	if !docalign.ValidSystem(system) {
		return p, errors.New("系统名称无效")
	}
	if src != nil {
		o, err := src.Get(ctx, schemelib.KindRuleScheme, system, docalign.Name)
		if err == nil && o != nil {
			p.ProjectRevision = o.ResourceVersion
			if err := Validator(src, schemelib.KindRuleScheme)(o.Content); err != nil {
				return p, err
			}
			var rule Rule
			if err := repository.DecodeObjectSpec(o.Content, &rule); err != nil {
				return p, err
			}
			if rule.DocValidate == nil {
				return p, errors.New("项目规则缺少 docValidate")
			}
			if !rule.DocValidate.Inherit {
				p.Ref = schemelib.KindRuleScheme + "/" + system + "/" + docalign.Name
				p.Revision, p.Rule = o.ResourceVersion, rule
				return p, nil
			}
		} else if !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrNotRegistered) {
			return p, fmt.Errorf("无法读取项目文档规则 %s", system)
		}
	}
	p.Ref = schemelib.KindRuleScheme + "/global/" + docalign.Name
	rv, err := Read(ctx, src, p.Ref, &p.Rule)
	if err != nil {
		return p, err
	}
	p.Revision = rv
	if p.Rule.DocValidate == nil {
		return p, errors.New("内置规则缺少 docValidate")
	}
	return p, p.Rule.DocValidate.Validate("global")
}
