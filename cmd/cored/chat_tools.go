// chat_tools.go —— chat 只读工具执行面的 cored 侧实现（sessionchat.ChatToolRunner）。
// 2026-12-25 工具接线：ChatMode.tools 声明的只读 op 打进程内读面（不走 HTTP 自环——
// 免鉴权/自代理纠缠），输出 JSON 文本回注模型；错误以 {"error":…} 回执不炸回合。
// 铁律不变：chat 档零执行（sessiontools.KindRead 全集；写/执行只在 headless）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
	"gopkg.in/yaml.v3"
)

// chatToolObjects 对象清单读面（store2 读半边足够；避免拖入整个 apiserver deps）。
type chatToolObjects interface {
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// coredChatTools 会话只读工具执行器（面缺席的 op Supports=false——schema 不下发）。
type coredChatTools struct {
	gitHistory    *historyPolicy
	index         *contextidx.Index
	runs          runtimestore.Store
	events        *opslog.SQLiteStore
	objects       chatToolObjects
	secrets       *secretstore.Store
	workspaceRoot string
	gitMu         sync.Mutex
	gitProxy      string
	gitHosts      []string
}

func (t *coredChatTools) Supports(name string) bool {
	switch name {
	case "repository.history":
		return t.gitHistory != nil && t.objects != nil && t.secrets != nil
	case "context.find":
		return t.index != nil
	case "run.read", "log.read":
		return t.runs != nil
	case "event.read":
		return t.events != nil
	case "provider.read", "ops.read", "system.read":
		return t.objects != nil
	case "secret.status":
		return t.secrets != nil
	case sessionchat.ToolSandboxExec, sessionchat.ToolFileRead, sessionchat.ToolFileWrite, sessionchat.ToolWebFetch:
		return t.workspaceRoot != ""
	case sessionchat.ToolWebSearch:
		return true
	}
	return false
}

func (t *coredChatTools) Run(ctx context.Context, name, arguments string) (string, error) {
	if !t.Supports(name) {
		return "", fmt.Errorf("工具 %s 未接线", name)
	}
	var args map[string]any
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &args); err != nil {
			return "", fmt.Errorf("参数不是合法 JSON 对象: %v", err)
		}
	}
	switch name {
	case "repository.history":
		return t.repositoryHistory(ctx, arguments)
	case "context.find":
		return t.contextFindAllowed(ctx, args, sessionchat.SearchGrants(ctx)), nil
	case "run.read":
		return t.readRuns(ctx, args, false)
	case "log.read":
		return t.readRuns(ctx, args, true)
	case "event.read":
		return t.eventRead(ctx, args)
	case "system.read":
		return t.systemRead(ctx, stringOf(args["system"]))
	case "provider.read":
		return t.providerRead(ctx, strings.ToLower(strings.TrimSpace(stringOf(args["q"]))))
	case "ops.read":
		return t.opsRead(ctx, args)
	case "secret.status":
		return t.secretStatus()
	case sessionchat.ToolSandboxExec:
		return t.sandboxExec(ctx, sessionchat.ChatOrigin(ctx), args)
	case sessionchat.ToolFileRead:
		return t.sandboxFileRead(ctx, sessionchat.ChatOrigin(ctx), args)
	case sessionchat.ToolFileWrite:
		return t.sandboxFileWrite(ctx, sessionchat.ChatOrigin(ctx), args)
	case sessionchat.ToolWebFetch:
		return t.webFetch(ctx, sessionchat.ChatOrigin(ctx), args)
	case sessionchat.ToolWebSearch:
		return t.webSearch(ctx, args)
	}
	return "", fmt.Errorf("工具 %s 未接线", name)
}

func chatArgInt(args map[string]any, key string, def int) int {
	if v, ok := args[key].(float64); ok && v >= 1 && v <= 1<<53-1 {
		return int(v)
	}
	return def
}

func (t *coredChatTools) contextFind(args map[string]any) string {
	return t.contextFindAllowed(context.Background(), args, nil)
}

func (t *coredChatTools) contextFindAllowed(ctx context.Context, args map[string]any, allowed map[string]bool) string {
	q, _ := args["q"].(string)
	if strings.TrimSpace(q) == "" {
		return `{"error":"缺少 q 检索词"}`
	}
	var tags []string
	if raw, ok := args["tags"].([]any); ok {
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				tags = append(tags, s)
			}
		}
	}
	k := chatArgInt(args, "k", 8)
	if k > 50 {
		k = 50
	}
	// A scope prior alone is not a search result. Explicit tags may still
	// select material that uses different wording.
	hits := t.index.Find(contextidx.FindQuery{
		Q: q, Tags: tags, K: k, Allowed: allowed, RequireContentMatch: len(tags) == 0, PreferSystemMatch: true,
		Visible: func(d contextidx.Doc) bool { return chatDocVisible(ctx, d) },
	})
	rows := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		row := map[string]any{"kind": h.Doc.Kind, "scope": h.Doc.Scope, "name": h.Doc.Name,
			"score": h.Score, "why": h.Why, "relevance": h.Relevance}
		if h.Doc.Title != "" {
			row["title"] = chatText(h.Doc.Title)
		}
		if len(h.Doc.Tags) > 0 {
			tags := make([]string, 0, min(len(h.Doc.Tags), 12))
			for i, tag := range h.Doc.Tags {
				if i >= 12 {
					break
				}
				tags = append(tags, tag.Key())
			}
			row["tags"] = tags
		}
		if len(h.Doc.Related) > 0 {
			related := h.Doc.Related
			if len(related) > 8 {
				related = related[:8]
			}
			row["related"] = related
		}
		if repo, ok := strings.CutPrefix(h.Doc.Scope, "design/"); ok && h.Doc.Kind == schemelib.KindDoc {
			row["ref"] = "DesignDoc/" + repo + "/" + h.Doc.Name
			if h.Doc.System != "" {
				row["system"] = h.Doc.System
			}
		}
		summary := h.Doc.Summary
		if summary == "" {
			summary = h.Doc.Digest
		}
		if summary != "" {
			row["summary"] = chatText(summary)
		}
		rows = append(rows, row)
	}
	return chatRows("hits", rows, nil)
}

// chatDocVisible 会话工具检索的可见性：对话会话按创建者与文档作用域过滤；
// 作用域对象按当前主体文档读权限过滤（设计文档走既有 SearchGrants 白名单）。
func chatDocVisible(ctx context.Context, d contextidx.Doc) bool {
	actor := repository.DocumentActor(ctx)
	if d.Kind == sessionchat.ChatSessionKind {
		if d.Owner != "" && d.Owner != actor {
			return false
		}
		if d.AccessScope != "" && !repository.DocumentAllowed(ctx, d.AccessScope, "read") {
			return false
		}
		return true
	}
	if d.Kind == schemelib.KindDoc && strings.HasPrefix(d.Scope, "design/") {
		return true
	}
	if actor != "" && repository.ScopedRuntimeObject(d.Kind, d.Scope) && !repository.DocumentAllowed(ctx, d.Scope, "read") {
		return false
	}
	return true
}

// The catalog exposes the web host only. Never copy URL credentials, paths,
// query strings or a private API origin alongside the public web address.
func providerHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh") {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func providerQueryMatches(query, hay string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(hay, q) {
		return true
	}
	tokens := strings.FieldsFunc(q, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == ',' || r == '，' || r == ';' || r == '；' || r == '/' || r == '|'
	})
	for _, token := range tokens {
		if len([]rune(token)) >= 2 && strings.Contains(hay, token) {
			return true
		}
	}
	return false
}

func (t *coredChatTools) providerRead(ctx context.Context, query string) (string, error) {
	src, err := t.objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return "", fmt.Errorf("Provider 清单读取失败: %v", err)
	}
	rows := make([]string, 0, len(src))
	var matches []map[string]any
	for _, o := range src {
		if o == nil || o.Scope != "global" {
			continue
		}
		ref := o.Scope + "/" + o.Name
		if query != "" {
			var d schemelib.SpecDocument[schemelib.ProviderSpec]
			if yaml.Unmarshal(o.Content, &d) != nil {
				continue
			}
			p := d.Spec
			public := providerPublicConfig(p.Config)
			if p.Kind != "" {
				if _, ok := public[schemelib.ProviderFieldKind]; !ok {
					public[schemelib.ProviderFieldKind] = string(p.Kind)
				}
			}
			if p.Type != "" {
				if _, ok := public[schemelib.ProviderFieldType]; !ok {
					public[schemelib.ProviderFieldType] = p.Type
				}
			}
			host := providerHost(stringOf(p.Config[schemelib.CodeProviderConfigFieldWebBaseUrl]))
			if host == "" {
				host = providerHost(stringOf(p.Config[schemelib.CodeProviderConfigFieldBaseUrl]))
			}
			if host == "" {
				host = providerHost(p.Endpoint)
			}
			parsed := contextidx.ParseDoc(o)
			summary, tags := "", []string{}
			if parsed != nil {
				summary = parsed.Digest
				for _, tag := range parsed.Tags {
					tags = append(tags, tag.Key())
				}
			}
			parts := []string{"provider/" + ref, p.Connector, host, string(p.Kind), p.Type, summary, strings.Join(tags, " "), toJSONString(public)}
			if !providerQueryMatches(query, strings.ToLower(strings.Join(parts, " "))) {
				continue
			}
			// Never serialize credentials, secret references or URL userinfo.
			var binding string
			if p.Auth != nil {
				binding = p.Auth.SecretRef
				if p.Auth.Secret != nil && binding == "" {
					binding = stringOf(p.Auth.Secret.Source)
				}
			}
			match := map[string]any{
				"provider": "Provider/" + ref, "connector": p.Connector, "host": host,
				"credentialDeclared": strings.HasPrefix(binding, "secret:") && len(binding) > len("secret:"),
				"disabled":           p.Enabled != nil && !*p.Enabled,
			}
			for key, value := range public {
				match[key] = value
			}
			if summary != "" {
				match["summary"] = summary
			}
			if len(tags) > 0 {
				match["tags"] = tags
			}
			matches = append(matches, match)
		}
		rows = append(rows, ref)
	}
	reply := map[string]any{"count": len(rows), "providers": rows, "catalogOnly": true}
	if query != "" {
		reply["bindings"] = matches
	}
	out, _ := json.Marshal(reply)
	return string(out), nil
}

func (t *coredChatTools) secretStatus() (string, error) {
	infos, err := t.secrets.List()
	if err != nil {
		return "", fmt.Errorf("秘密库枚举失败: %v", err)
	}
	rows := make([]map[string]any, 0, len(infos))
	for _, s := range infos {
		rows = append(rows, map[string]any{"name": s.Name, "updatedAt": s.UpdatedAt.Format(time.RFC3339)})
	}
	out, _ := json.Marshal(map[string]any{"count": len(rows), "secrets": rows,
		"note": "仅名称与更新时刻，值永不出库"})
	return string(out), nil
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

func toJSONString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// assembleChatTools 会话只读工具执行面装配（configureChat 调用——face 缺席=对应 op 不下发）。
func assembleChatTools(stores *coredStores) *coredChatTools {
	return &coredChatTools{gitHistory: loadHistoryPolicy(), index: stores.ctxIndex, runs: stores.rtStore,
		events: stores.store, objects: stores.store2, secrets: stores.secrets}
}

// Only advertise global operation names. A listing is not an invocation,
// a health check or a grant to access the remote browser.
func (t *coredChatTools) opsRead(ctx context.Context, args map[string]any) (string, error) {
	src, err := t.objects.List(ctx, schemelib.KindConnectorOps, "global")
	if err != nil {
		return "", fmt.Errorf("无法读取连接器目录")
	}
	q := strings.ToLower(strings.TrimSpace(stringOf(args["connector"])))
	limit := min(50, chatArgInt(args, "limit", 20))
	rows := make([]map[string]any, 0, limit)
	for _, obj := range src {
		if obj == nil || obj.Scope != "global" || !strings.Contains(strings.ToLower(obj.Name), q) {
			continue
		}
		var doc struct {
			Spec struct {
				Ops []string `yaml:"ops"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil || len(doc.Spec.Ops) == 0 {
			continue
		}
		rows = append(rows, map[string]any{"name": obj.Name, "ops": doc.Spec.Ops})
		if len(rows) >= limit {
			break
		}
	}
	out, err := json.Marshal(map[string]any{"connectors": rows, "scope": "global", "count": len(rows), "catalogOnly": true})
	return string(out), err
}

// providerPublicConfig exposes non-secret declaration fields needed to reach
// code services and proxies. Authentication blocks and arbitrary config are
// never returned; URLs are stripped of userinfo, queries and fragments.
func providerPublicConfig(config map[string]any) map[string]any {
	out := map[string]any{}
	cleanURL := func(value any) string {
		raw, _ := value.(string)
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
			return ""
		}
		u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
		return u.String()
	}
	for _, key := range []string{"kind", "type", "owner", "account", "system", "defaultModel"} {
		if s, ok := config[key].(string); ok && strings.TrimSpace(s) != "" {
			out[key] = strings.TrimSpace(s)
		}
	}
	if repos, ok := config["repositories"].([]any); ok {
		var list []string
		for _, item := range repos {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				list = append(list, strings.TrimSpace(s))
			}
		}
		if len(list) > 0 {
			out["repositories"] = list
		}
	}
	if proxy, ok := config["proxy"].(map[string]any); ok {
		p := map[string]any{}
		for _, key := range []string{"http", "https"} {
			if s := cleanURL(proxy[key]); s != "" {
				p[key] = s
			}
		}
		if noProxy, ok := proxy["noProxy"]; ok {
			p["noProxy"] = noProxy
		}
		if len(p) > 0 {
			out["proxy"] = p
		}
	}
	return out
}
