// skill_deposit.go —— 首次成功调用后沉淀 Skill 缓存（provider.md 规则 8 的产源半边）。
//
// 设计依据（core_system/concepts/provider.md §6 规则 8）：
//
//	可复用的工具能力（验收截图/浏览器渲染/检索等）以 Provider 登记（本地工具 kind: generic，
//	connector 可空）；**首次成功调用后沉淀为 Skill**（注入提示+成功调用示例），workflow 验收
//	节点由 agent 直接调用该 skill（不即兴写命令）；Provider 契约变更/版本升级 → 对应 Skill
//	默认作废（作废面见 cmd/cored/skill_cache.go）。
//
// 落点：connectops 节点的 op 实际调用用成功回执处（ops_bridge.go RunOp 的成功分支）——这是整个
// 系统里唯一「能力被真的用成了」的确定性事实点。失败不沉淀（失败经验进 run history 证据面，
// 不进 cache——缓存是「怎么用成」，不是「怎么踩坑」）。
//
// 归属解析（connector→Provider）：Provider.spec.connector 引用 ConnectorOps 名，二者是
// 「账号包」与「工具面」的引用关系；一个 connector 可被多个 Provider 挂（只读号/管理员号），
// 取**名字序第一个**并显式记入缓存出处（不在缓存里猜测"哪个号"）。没有 Provider 登记该
// connector=不是 Provider 承载的能力，不沉淀（避免把系统内部算子也做成缓存）。
//
// 命名：skill.CacheNameFor(provider, connector/op)——同能力重复成功=同名覆盖（幂等），
// 沉淀条数上界=distinct(connector,op)，不会随调用次数膨胀。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// providerSpecConnector 只取归属解析需要的最小字段（不解析整个 Provider 契约）。
type providerSpecConnector struct {
	Spec struct {
		Kind      string `yaml:"kind"`
		Connector string `yaml:"connector"`
	} `yaml:"spec"`
}

// providerResolver 构造 connector→Provider 归属解析函数（Provider 变更即现读，零缓存漂移）。
// 返回 provider 名 + 其 resourceVersion（沉淀时记入 providerRv，供后续按版本精化作废）。
func providerResolver(repo repository.Repository) func(connector string) (string, int64, bool) {
	if repo == nil {
		return nil
	}
	return func(connector string) (string, int64, bool) {
		connector = strings.TrimSpace(connector)
		if connector == "" {
			return "", 0, false
		}
		objs, err := repo.List(context.Background(), schemelib.KindProvider, "global")
		if err != nil {
			return "", 0, false
		}
		names := make([]string, 0, len(objs))
		byName := map[string]*repository.Object{}
		for _, o := range objs {
			if o == nil {
				continue
			}
			var p providerSpecConnector
			if err := yaml.Unmarshal(o.Content, &p); err != nil {
				continue
			}
			if strings.TrimSpace(p.Spec.Connector) != connector {
				continue
			}
			names = append(names, o.Name)
			byName[o.Name] = o
		}
		if len(names) == 0 {
			return "", 0, false
		}
		sort.Strings(names) // 确定性：多 Provider 挂同一 connector 时取名字序第一个
		o := byName[names[0]]
		return o.Name, o.ResourceVersion, true
	}
}

// skillCacheRedacted 参数脱敏投影（凭据类键一律打码，值截断——缓存进 SKILL.md 会被注入
// 到后续会话上下文，绝不能带出 token/密码）。
func skillCacheRedacted(params map[string]any) string {
	if len(params) == 0 {
		return "{}"
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(k + ": ")
		if isSecretishKey(k) {
			b.WriteString("<redacted>")
			continue
		}
		v, err := json.Marshal(params[k])
		if err != nil {
			b.WriteString("<unserializable>")
			continue
		}
		s := string(v)
		if len(s) > 120 {
			s = s[:120] + "…"
		}
		b.WriteString(s)
	}
	b.WriteString("}")
	return b.String()
}

// isSecretishKey 凭据类键判定（与 ops 证据面同族形态——宁可多打码，不可漏凭据）。
func isSecretishKey(k string) bool {
	l := strings.ToLower(k)
	for _, w := range []string{"secret", "token", "password", "passwd", "key", "auth", "credential", "cookie"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// skillCacheBody 渲染缓存正文（注入提示 + 成功调用示例——skill.md §3 形态）。
func skillCacheBody(node workflow.NodeView, params map[string]any, res []byte) string {
	var b strings.Builder
	b.WriteString("## 这个能力在这里怎么用成\n")
	fmt.Fprintf(&b, "- 能力来源：`%s` / op=`%s`（Provider 承载的 ConnectorOps 工具面）\n", node.Connector, node.Op)
	if node.Phase != "" {
		fmt.Fprintf(&b, "- 常用落点：相位 `%s`\n", node.Phase)
	}
	fmt.Fprintf(&b, "- 调用参数形如：`%s`（凭据类键已打码）\n", skillCacheRedacted(params))
	summary := strings.TrimSpace(string(res))
	if len(summary) > 400 {
		summary = summary[:400] + "…"
	}
	if summary != "" {
		fmt.Fprintf(&b, "- 成功回执摘要：`%s`\n", strings.ReplaceAll(summary, "\n", " "))
	}
	b.WriteString("\n## 直接调用（不要即兴拼命令）\n")
	fmt.Fprintf(&b, "1. 用 `%s` 的 `%s` op，参数同上形（只改本次目标）；\n", node.Connector, node.Op)
	b.WriteString("2. 回执非空即成功；空回执/报错按 workflow 证据面留痕，不重试同一参数；\n")
	b.WriteString("3. 本技能是缓存：Provider 契约变更后自动失效，失效后重新调用一次即刷新。\n")
	return b.String()
}

// depositSkillCache 已停用（#449 / 2026-12-09 裁决）：调用点已在 ops_bridge.go 断开，
// 本函数永不触发——保留作证据/重审参考（provider.md 规则 8 重做需新设计文档）。即使被误调，
// skill.FileStore.Deposit 对 origin=provider-cache 一律 ErrCacheDisabled，不再产生新沉淀。
func (b *opsRunBridge) depositSkillCache(run workflow.RunRecord, node workflow.NodeView, params map[string]any, res []byte) {
	if b == nil || b.skills == nil || b.providerOfConnector == nil {
		return
	}
	if strings.TrimSpace(node.Connector) == "" || strings.TrimSpace(node.Op) == "" {
		return
	}
	provider, rv, ok := b.providerOfConnector(node.Connector)
	if !ok {
		return
	}
	opsKey := node.Connector + "/" + node.Op
	body := skillCacheBody(node, params, res)
	desc := "能力缓存：" + opsKey
	if ln := strings.TrimSpace(strings.SplitN(strings.TrimSpace(body), "\n", 2)[0]); ln != "" && strings.HasPrefix(ln, "- 能力来源") {
		desc = strings.TrimSpace(strings.TrimPrefix(ln, "- 能力来源"))
	}
	if _, err := b.skills.Deposit(skill.Entry{
		Name:        skill.CacheNameFor(provider, opsKey),
		Provider:    provider,
		SourceOps:   opsKey,
		Origin:      skill.OriginProviderCache,
		ProviderRv:  rv,
		When:        "用到 " + opsKey + " 时",
		Description: desc,
		Body:        body,
	}); err != nil {
		if b.logf != nil {
			b.logf("skill 缓存沉淀失败（provider=%s op=%s run=%d）: %v", provider, opsKey, run.Run, err)
		}
		return
	}
	if b.logf != nil {
		b.logf("skill 缓存沉淀 provider=%s op=%s（run=%d，幂等名 %s）", provider, opsKey, run.Run,
			skill.CacheNameFor(provider, opsKey))
	}
}
