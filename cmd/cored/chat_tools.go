// chat_tools.go —— chat 只读工具执行面的 cored 侧实现（sessionchat.ChatToolRunner）。
// 2026-12-25 工具接线：ChatMode.tools 声明的只读 op 打进程内读面（不走 HTTP 自环——
// 免鉴权/自代理纠缠），输出 JSON 文本回注模型；错误以 {"error":…} 回执不炸回合。
// 铁律不变：chat 档零执行（sessiontools.KindRead 全集；写/执行只在 headless）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	index   *contextidx.Index
	runs    runtimestore.Store
	events  *opslog.SQLiteStore
	objects chatToolObjects
	secrets *secretstore.Store
}

func (t *coredChatTools) Supports(name string) bool {
	switch name {
	case "context.find":
		return t.index != nil
	case "run.read":
		return t.runs != nil
	case "event.read":
		return t.events != nil
	case "provider.read", "ops.read":
		return t.objects != nil
	case "secret.status":
		return t.secrets != nil
	}
	return false
}

func (t *coredChatTools) Run(ctx context.Context, name, arguments string) (string, error) {
	var args map[string]any
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &args); err != nil {
			return "", fmt.Errorf("参数不是合法 JSON 对象: %v", err)
		}
	}
	switch name {
	case "context.find":
		return t.contextFindAllowed(args, sessionchat.SearchGrants(ctx)), nil
	case "run.read":
		return t.runRead(args)
	case "event.read":
		return t.eventRead(args)
	case "provider.read":
		return t.providerRead(ctx)
	case "ops.read":
		return t.opsRead(ctx, args)
	case "secret.status":
		return t.secretStatus()
	}
	return "", fmt.Errorf("工具 %s 未接线", name)
}

func chatArgInt(args map[string]any, key string, def int) int {
	if v, ok := args[key].(float64); ok && v > 0 {
		return int(v)
	}
	return def
}

func (t *coredChatTools) contextFind(args map[string]any) string {
	return t.contextFindAllowed(args, nil)
}

func (t *coredChatTools) contextFindAllowed(args map[string]any, allowed map[string]bool) string {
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
	})
	rows := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		row := map[string]any{"kind": h.Doc.Kind, "scope": h.Doc.Scope, "name": h.Doc.Name,
			"score": h.Score, "why": h.Why}
		if h.Doc.Title != "" {
			row["title"] = h.Doc.Title
		}
		rows = append(rows, row)
	}
	out, _ := json.Marshal(map[string]any{"count": len(rows), "hits": rows})
	return string(out)
}

func (t *coredChatTools) runRead(args map[string]any) (string, error) {
	run := int64(0)
	if v, ok := args["run"].(float64); ok && v > 0 {
		run = int64(v)
	}
	workflow, _ := args["workflow"].(string)
	limit := chatArgInt(args, "limit", 5)
	if limit > 20 {
		limit = 20
	}
	q := runtimestore.RunQuery{Run: run, Workflow: workflow}
	if run <= 0 && workflow == "" {
		q.StartedFrom = time.Now().Add(-48 * time.Hour).UTC() // 无过滤词=近 48h 窗口（防全量拖库）
		limit = 20
	}
	rowsSrc, err := t.runs.ListRunsQuery(q)
	if err != nil {
		return "", fmt.Errorf("run 投影读取失败: %v", err)
	}
	if run > 0 {
		limit = 1
	}
	if len(rowsSrc) > limit {
		rowsSrc = rowsSrc[len(rowsSrc)-limit:] // 升序取尾=最近
	}
	rows := make([]map[string]any, 0, len(rowsSrc))
	for _, r := range rowsSrc {
		rows = append(rows, map[string]any{"run": r.Run, "workflow": r.Workflow, "phase": r.Phase,
			"status": r.Status, "startedAt": r.StartedAt, "involved": r.Involved, "owner": r.Owner})
	}
	out, _ := json.Marshal(map[string]any{"count": len(rows), "runs": rows})
	return string(out), nil
}

func (t *coredChatTools) eventRead(args map[string]any) (string, error) {
	q := opslog.EventQuery{
		Type:     stringOf(args[schemelib.TriggerFieldType]),
		Involved: stringOf(args["involved"]),
		Limit:    chatArgInt(args, "limit", 10),
	}
	if q.Limit > 50 {
		q.Limit = 50
	}
	rows, err := t.events.QueryEvents(q)
	if err != nil {
		return "", fmt.Errorf("事件归档读取失败: %v", err)
	}
	outRows := make([]map[string]any, 0, len(rows))
	for _, e := range rows {
		outRows = append(outRows, map[string]any{"eventId": e.EventID, "type": e.Type, "level": e.Severity,
			"involved": e.Involved, "at": e.Ts.Format(time.RFC3339), "dedupKey": e.DedupKey})
	}
	out, _ := json.Marshal(map[string]any{"count": len(outRows), "events": outRows})
	return string(out), nil
}

func (t *coredChatTools) providerRead(ctx context.Context) (string, error) {
	src, err := t.objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return "", fmt.Errorf("Provider 清单读取失败: %v", err)
	}
	rows := make([]string, 0, len(src))
	for _, o := range src {
		rows = append(rows, o.Scope+"/"+o.Name)
	}
	out, _ := json.Marshal(map[string]any{"count": len(rows), "providers": rows})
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

// assembleChatTools 会话只读工具执行面装配（configureChat 调用——face 缺席=对应 op 不下发）。
func assembleChatTools(stores *coredStores) *coredChatTools {
	return &coredChatTools{index: stores.ctxIndex, runs: stores.rtStore,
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
