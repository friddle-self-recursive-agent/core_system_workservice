// Package poolstatus —— 池成员状态复查的通用面。
//
// Pool 是通用概念：模型账号、Agent、ServiceInstance 都可以成池。某个成员类型怎样复查，
// 由该类型的属主实现 Probe 并按成员 kind 注册（模型账号的注册实现见 cored 的
// model_provider_status.go）。巡检轮按接口逐个成员调用，不认识具体成员类型；观察统一
// 写入 providerhealth（任何 Kind/scope/name 引用都能存），复查冷却、手动标记保持与
// 禁用跳过的语义在这里统一（concepts/pool.md §异常成员怎样回到池里）。
package poolstatus

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// DefaultUnhealthyAfter 是 Pool.healthPolicy.unhealthyAfter 缺席时的复检冷却。
const DefaultUnhealthyAfter = 3 * time.Minute

// Member 是巡检轮交给 Probe 的一个池成员。
type Member struct {
	Ref    string             // Kind/scope/name，与 Pool.members[].ref 一致
	Object *repository.Object // 成员对象现读（观察按它的 ResourceVersion 判定新旧）
}

// Probe 由成员类型的属主实现，对单个成员做一次状态复查。返回的原因词与真实调用失败
// 共用同一词表（成功 model-confirmed 等，异常 quota-exhausted 等）：
//   - claimed=false：成员不属于本实现，巡检轮改试下一个注册，全部不认领则跳过本轮；
//   - claimed=true 且 reason 为空：属于本实现但本轮明确跳过（如声明无效），观察不动。
type Probe interface {
	CheckStatus(ctx context.Context, member Member) (reason string, claimed bool)
}

// Registry 按成员 kind 收口各类型的复查实现。
type Registry struct {
	mu     sync.Mutex
	byKind map[string][]Probe
}

// Register 登记 kind 的复查实现；同一 kind 多次登记按顺序依次尝试，首个认领者生效。
func (r *Registry) Register(kind string, probes ...Probe) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byKind == nil {
		r.byKind = map[string][]Probe{}
	}
	r.byKind[kind] = append(r.byKind[kind], probes...)
}

// For 返回 kind 已登记的复查实现（可能为空）。
func (r *Registry) For(kind string) []Probe {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byKind[kind]
}

// ParseMember 解析成员引用。kind 须与池类型一致（一池一类型），scope 须为 global，
// 名称不含路径片段。
func ParseMember(ref, poolType string) (kind, scope, name string, ok bool) {
	parts := strings.Split(ref, "/")
	if len(parts) != 3 {
		return "", "", "", false
	}
	kind, scope, name = parts[0], parts[1], parts[2]
	if kind == "" || scope != "global" || name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", "", "", false
	}
	if !strings.EqualFold(kind, poolType) {
		return "", "", "", false
	}
	return kind, scope, name, true
}

// UnhealthyAfter 读取 Pool.healthPolicy.unhealthyAfter；缺席或不可解析用缺省冷却。
func UnhealthyAfter(policy *schemelib.PoolSpecHealthPolicy) time.Duration {
	if policy == nil {
		return DefaultUnhealthyAfter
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
	return DefaultUnhealthyAfter
}

// Due 判定成员本轮是否复查。管理员手动标记的异常保持有效；健康成员只在观察陈旧后
// 刷新（取观察有效期的一半，空闲池不因过期整体失效）；其余成员距上次观察满冷却时长
// 才复查。
func Due(obs providerhealth.Observation, now time.Time, unhealthyAfter time.Duration) bool {
	if obs.CheckedAt.IsZero() {
		return true
	}
	if obs.Reason == "manual-broken" {
		return false
	}
	age := now.Sub(obs.CheckedAt)
	if obs.Status == "ok" {
		return age > providerhealth.TTL/2
	}
	return age >= unhealthyAfter
}
