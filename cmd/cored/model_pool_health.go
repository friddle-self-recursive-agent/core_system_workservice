// model_pool_health.go —— 模型账号池成员状态巡检。
//
// 真实调用只把失败的账号标成异常。池停止向异常成员派发后，这个成员的观察不再更新，
// 额度窗口重置也不会回池。根 Scheme 的 runtime.modelPool.healthCheckInterval 声明周期后，
// 每轮复查全局 Pool 的 Provider 成员：向成员自己的 HTTPS 根地址发一次最小推理请求，成功即
// 记 model-confirmed。未声明周期=关断，观察只随真实调用更新（docs/model-providers.md）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	// modelPoolDefaultUnhealthyAfter 是 Pool.healthPolicy.unhealthyAfter 缺席时的复检冷却。
	modelPoolDefaultUnhealthyAfter = 3 * time.Minute
	// modelPoolRefreshAfter 健康成员的观察超过此时长才复查：取观察有效期的一半，空闲池不因过期整体失效。
	modelPoolRefreshAfter = providerhealth.TTL / 2
	// modelPoolIdlePoll 巡检关闭时的探测间隔：声明被热刷新打开后最多等这么久开始计时。
	modelPoolIdlePoll = time.Minute
	// modelPoolProbeTimeout 单次最小推理请求超时。
	modelPoolProbeTimeout = 20 * time.Second
)

// modelPoolUnhealthyAfter 读取 Pool.healthPolicy.unhealthyAfter；缺席或不可解析用缺省冷却。
func modelPoolUnhealthyAfter(policy *schemelib.PoolSpecHealthPolicy) time.Duration {
	if policy == nil {
		return modelPoolDefaultUnhealthyAfter
	}
	switch v := policy.UnhealthyAfter.(type) {
	case string:
		if d, err := time.ParseDuration(strings.TrimSpace(v)); err == nil && d > 0 {
			return d
		}
	case int:
		if v > 0 {
			return time.Duration(v) * time.Second
		}
	case float64:
		if v > 0 {
			return time.Duration(v * float64(time.Second))
		}
	}
	return modelPoolDefaultUnhealthyAfter
}

// modelPoolCheckDue 判定成员本轮是否复查。管理员手动标记的异常保持有效；健康成员只在
// 观察陈旧后刷新；其余成员距上次观察满冷却时长才复查。
func modelPoolCheckDue(obs providerhealth.Observation, now time.Time, unhealthyAfter time.Duration) bool {
	if obs.CheckedAt.IsZero() {
		return true
	}
	if obs.Reason == "manual-broken" {
		return false
	}
	age := now.Sub(obs.CheckedAt)
	if obs.Status == "ok" {
		return age > modelPoolRefreshAfter
	}
	return age >= unhealthyAfter
}

// modelPoolAccount 与模型池装配同一准入：独立 bearer 账号、HTTPS 根地址、已声明默认模型。
func modelPoolAccount(p agentCLIProvider) bool {
	return p.Spec.Auth.Scheme == "bearer" && strings.HasPrefix(p.Spec.Auth.Secret.Source, "secret:") &&
		p.Spec.Auth.Secret.Source != "secret:" && len(p.Spec.Config.CredentialFiles) == 0 &&
		p.Spec.Config.DefaultModel != "" && strings.HasPrefix(p.Spec.Config.BaseURL, "https://")
}

// modelPoolProbe 向 Provider 自己的根地址发一次最小推理请求。调用方不能传入路径、模型或提示词，
// 不跟随重定向。成功返回 model-confirmed，失败按真实调用的同一规则给出原因。
func modelPoolProbe(ctx context.Context, client *http.Client, base, model, key string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "invalid-endpoint"
	}
	if strings.TrimSpace(key) == "" {
		return "missing-credential"
	}
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": "Reply with OK."}},
		"max_tokens": 1,
		"stream":     false,
	})
	if err != nil {
		return "invalid-endpoint"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "invalid-endpoint"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	c := http.Client{Timeout: modelPoolProbeTimeout}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil || os.IsTimeout(err) {
			return "model-timeout"
		}
		return "model-gateway"
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode == http.StatusOK {
		return "model-confirmed"
	}
	var data struct {
		Error *struct{ Code, Type string } `json:"error"`
	}
	_ = json.Unmarshal(raw, &data)
	code := ""
	if data.Error != nil {
		code = data.Error.Code
		if code == "" {
			code = data.Error.Type
		}
	}
	return modelprovider.Failure(resp.StatusCode, code)
}

type modelPoolChecker struct {
	repo    repository.Repository
	secrets secretResolver
	health  *providerhealth.Registry
	client  *http.Client
	logf    func(string, ...any)
}

type modelPoolRound struct{ members, checked, recovered int }

// round 复查到期的池成员。多个池共享同一账号时一轮只查一次。
func (c *modelPoolChecker) round(ctx context.Context, now time.Time) modelPoolRound {
	var out modelPoolRound
	pools, err := c.repo.List(ctx, schemelib.KindPool, "global")
	if err != nil {
		c.logf("模型池巡检读取 Pool 失败: %v", err)
		return out
	}
	seen := map[string]bool{}
	for _, pool := range pools {
		if pool == nil {
			continue
		}
		var def schemelib.SpecDocument[schemelib.PoolSpec]
		if yaml.Unmarshal(pool.Content, &def) != nil || !strings.EqualFold(def.Spec.Type, "provider") {
			continue
		}
		after := modelPoolUnhealthyAfter(def.Spec.HealthPolicy)
		for _, m := range def.Spec.Members {
			if seen[m.Ref] {
				continue
			}
			seen[m.Ref] = true
			out.members++
			checked, recovered := c.check(ctx, m.Ref, after, now)
			if checked {
				out.checked++
			}
			if recovered {
				out.recovered++
			}
		}
	}
	return out
}

// check 复查一个成员并记录结果。复查期间已有更新的回执时保留较新的观察。
func (c *modelPoolChecker) check(ctx context.Context, ref string, after time.Duration, now time.Time) (checked, recovered bool) {
	name, ok := strings.CutPrefix(ref, schemelib.KindProvider+"/global/")
	if !ok || name == "" || strings.ContainsAny(name, `/\`) {
		return false, false
	}
	obj, err := c.repo.Get(ctx, schemelib.KindProvider, "global", name)
	if err != nil || obj == nil || obj.ResourceVersion <= 0 {
		return false, false
	}
	var p agentCLIProvider
	if yaml.Unmarshal(obj.Content, &p) != nil || !modelPoolAccount(p) || p.Spec.Enabled != nil && !*p.Spec.Enabled || !providerAllowed(ctx, p.Spec.System) {
		return false, false
	}
	obs := c.health.Read(ref, obj.ResourceVersion)
	if !modelPoolCheckDue(obs, now, after) {
		return false, false
	}
	reason := "missing-credential"
	if key, err := runtimeSecret(ctx, c.secrets, p.Spec.Auth.Secret.Source); err == nil && strings.TrimSpace(key) != "" {
		reason = modelPoolProbe(ctx, c.client, p.Spec.Config.BaseURL, p.Spec.Config.DefaultModel, strings.TrimSpace(key))
	}
	_ = c.health.RecordIfCurrent(ref, obj.ResourceVersion, reason, "", "", "", &obs.CheckedAt)
	latest := c.health.Read(ref, obj.ResourceVersion)
	c.logf("模型池巡检 %s: %s(%s) -> %s(%s)", ref, obs.Status, obs.Reason, latest.Status, latest.Reason)
	return true, obs.Status != "ok" && latest.Status == "ok"
}

// startModelPoolHealthCheck 启动巡检循环并返回启动时的状态词。周期每轮现读：热刷新打开、
// 关闭或调整周期都在下一轮生效，无需重启。
func startModelPoolHealthCheck(ctx context.Context, repo repository.Repository, secrets secretResolver, sch *scheme.Scheme, logf func(string, ...any)) string {
	if repo == nil || secrets == nil || sch == nil {
		return "off（repo 或秘密库未挂接）"
	}
	state := "off（scheme runtime.modelPool.healthCheckInterval 未声明或为 0——观察只随真实调用更新）"
	if interval := sch.ModelPoolHealthCheckInterval(); interval > 0 {
		state = "on(interval=" + interval.String() + ")"
	}
	c := &modelPoolChecker{repo: repo, secrets: secrets, health: &providerhealth.Current, logf: logf}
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
			interval := sch.ModelPoolHealthCheckInterval()
			if interval <= 0 {
				if !wait(modelPoolIdlePoll) {
					return
				}
				continue
			}
			if !wait(interval) {
				return
			}
			res := c.round(ctx, time.Now())
			if res.checked > 0 {
				logf("模型池巡检完成 members=%d checked=%d recovered=%d", res.members, res.checked, res.recovered)
			}
		}
	}()
	return state
}
