package apply

import (
	"context"
	"errors"
	"fmt"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type changePlanKey struct{}

// WithChangePlan marks a write whose parent plan owns the event and receipt.
// The client-supplied field manager is never used as an authorization flag.
func WithChangePlan(ctx context.Context) context.Context {
	return context.WithValue(ctx, changePlanKey{}, true)
}

// Protect creation state on generic and draft writes.
func (e *Engine) protectSystem(ctx context.Context, o *repository.Object) error {
	if e.Sch == nil || !e.Sch.ReadAdmitted(schemelib.KindChangePlan) || !scheme.SystemInput(o.Kind) {
		return nil
	}
	name := lc.SystemOf(lc.ID(o))
	if name != "global" && name != "builtin" {
		states, err := lc.Statuses(ctx, e.Repo)
		if err != nil {
			return err
		}
		if s := states[name].State; s == "delete" || s == "predelete" {
			return fmt.Errorf("系统 %s 已冻结", name)
		}
	}
	if o.Kind != schemelib.KindServiceDesc {
		return nil
	}
	old, err := e.Repo.Get(ctx, o.Kind, o.Scope, o.Name)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return err
	}
	if old != nil {
		if specOfRaw(o.Content)[schemelib.ServiceDescFieldInitialState] != specOfRaw(old.Content)[schemelib.ServiceDescFieldInitialState] {
			return errors.New("初始状态不可修改，请使用系统变更计划")
		}
		return nil
	}
	if v := specOfRaw(o.Content)[schemelib.ServiceDescFieldInitialState]; v != nil {
		if v != "design" {
			return errors.New("新系统只能从 design 开始")
		}
		return nil
	}
	var doc lc.Map
	if yaml.Unmarshal(o.Content, &doc) != nil {
		return errors.New("请使用含 spec 的系统声明初始化系统")
	}
	spec, ok := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	if !ok {
		return errors.New("系统声明需要 spec")
	}
	spec[schemelib.ServiceDescFieldInitialState] = scheme.LifecycleRuleset().Initial
	o.Content, err = yaml.Marshal(doc)
	return err
}
