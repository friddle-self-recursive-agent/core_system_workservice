// pool_status.go —— 全局池成员状态巡检的通用轮次。
//
// Pool 是通用概念（模型账号、Agent、ServiceInstance 都可以成池）。成员类型各自的复查
// 方式由 internal/poolstatus 的 Probe 按成员 kind 注册接入（模型账号见
// model_provider_status.go）；本文件只负责遍历全局 Pool、判定到期、按接口调用与记录
// 观察，不认识具体成员类型。缺省关断零翻转：未声明周期时观察只随真实调用更新
// （concepts/pool.md §异常成员怎样回到池里，docs/model-providers.md §池成员状态巡检）。
package main

import (
	"context"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/poolstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// poolStatusIdlePoll 巡检关闭时的轮询间隔：声明被热刷新打开后最多等这么久开始计时。
const poolStatusIdlePoll = time.Minute

type poolStatusChecker struct {
	repo   repository.Repository
	health *providerhealth.Registry
	probes *poolstatus.Registry
	logf   func(string, ...any)
}

type poolStatusRound struct{ members, checked, recovered, skipped int }

// round 复查到期的池成员。多个池共享同一成员时一轮只查一次。
func (c *poolStatusChecker) round(ctx context.Context, now time.Time) poolStatusRound {
	var out poolStatusRound
	pools, err := c.repo.List(ctx, schemelib.KindPool, "global")
	if err != nil {
		c.logf("池成员巡检读取 Pool 失败: %v", err)
		return out
	}
	seen := map[string]bool{}
	for _, pool := range pools {
		if pool == nil {
			continue
		}
		var def schemelib.SpecDocument[schemelib.PoolSpec]
		if yaml.Unmarshal(pool.Content, &def) != nil || def.Spec.Type == "" {
			continue
		}
		after := poolstatus.UnhealthyAfter(def.Spec.HealthPolicy)
		for _, m := range def.Spec.Members {
			if seen[m.Ref] {
				continue
			}
			seen[m.Ref] = true
			out.members++
			if checked, recovered := c.check(ctx, m.Ref, def.Spec.Type, after, now); checked {
				out.checked++
				if recovered {
					out.recovered++
				}
			} else {
				out.skipped++
			}
		}
	}
	return out
}

// check 复查一个成员并记录结果。复查期间已有更新的回执时保留较新的观察。
func (c *poolStatusChecker) check(ctx context.Context, ref, poolType string, after time.Duration, now time.Time) (checked, recovered bool) {
	kind, scope, name, ok := poolstatus.ParseMember(ref, poolType)
	if !ok {
		return false, false
	}
	obj, err := c.repo.Get(ctx, kind, scope, name)
	if err != nil || obj == nil || obj.ResourceVersion <= 0 {
		return false, false
	}
	// 已禁用的成员不复查：声明了 enabled 的类型统一在此跳过，各 Probe 无需重复判断。
	var gate struct {
		Spec struct {
			Enabled *bool `yaml:"enabled"`
		} `yaml:"spec"`
	}
	if yaml.Unmarshal(obj.Content, &gate) == nil && gate.Spec.Enabled != nil && !*gate.Spec.Enabled {
		return false, false
	}
	obs := c.health.Read(ref, obj.ResourceVersion)
	if !poolstatus.Due(obs, now, after) {
		return false, false
	}
	reason := ""
	for _, p := range c.probes.For(kind) {
		r, claimed := p.CheckStatus(ctx, poolstatus.Member{Ref: ref, Object: obj})
		if !claimed {
			continue
		}
		reason = r
		break
	}
	if reason == "" {
		return false, false
	}
	_ = c.health.RecordIfCurrent(ref, obj.ResourceVersion, reason, "", "", "", &obs.CheckedAt)
	latest := c.health.Read(ref, obj.ResourceVersion)
	c.logf("池成员巡检 %s: %s(%s) -> %s(%s)", ref, obs.Status, obs.Reason, latest.Status, latest.Reason)
	return true, obs.Status != "ok" && latest.Status == "ok"
}

// startPoolStatusCheck 启动巡检循环并返回启动时的状态词。周期每轮现读：热刷新打开、
// 关闭或调整周期都在下一轮生效，无需重启。
func startPoolStatusCheck(ctx context.Context, repo repository.Repository, sch *scheme.Scheme, probes *poolstatus.Registry, logf func(string, ...any)) string {
	if repo == nil || sch == nil {
		return "off（对象库未挂接）"
	}
	state := "off（scheme runtime.pool.statusCheckInterval 未声明或为 0——观察只随真实调用更新）"
	if interval := sch.PoolStatusCheckInterval(); interval > 0 {
		state = "on(interval=" + interval.String() + ")"
	}
	c := &poolStatusChecker{repo: repo, health: &providerhealth.Current, probes: probes, logf: logf}
	wait := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	go func() {
		for {
			interval := sch.PoolStatusCheckInterval()
			if interval <= 0 {
				if !wait(poolStatusIdlePoll) {
					return
				}
				continue
			}
			if !wait(interval) {
				return
			}
			res := c.round(ctx, time.Now())
			if res.checked > 0 {
				logf("池成员巡检完成 members=%d checked=%d recovered=%d skipped=%d", res.members, res.checked, res.recovered, res.skipped)
			}
		}
	}()
	return state
}
