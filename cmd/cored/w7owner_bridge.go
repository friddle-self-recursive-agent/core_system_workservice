// w7owner_bridge.go —— issue #102 装配层桥（不动 main.go/objspec.go/advance.go）。
//
// 职责边界：把 cored 可读面（文档库 Workflow/Role/Notification 对象 + 执行面接线态）装配为
// workflow.OwnerDeps，并把 TriggerRecord/DispatchDecision 投影为 owner 解析请求；
// 解析本体在 internal/workflow/w7owner_resolve.go（纯函数、零 IO）。本文件只做装配与投影，
// 不替换 hub、不改 run/notify/wake 既有行为面——主 agent 在 main.go 取本文件导出的构造器
// 注入即可，缺省（无文档库/无通道配置）诚实零外发，go test 零副作用。
//
// 部署 env 契约（可选，缺省零外发诚实降级）：
//
//	CORE_SYSTEM_W7OWNER_ENABLE           "1"=装配层启用（缺省关断，go test/version 探针零副作用）
//	CORE_SYSTEM_W7OWNER_EVENT_URL        DispatchRequested 投影出站 URL（缺省复用 CORE_SYSTEM_W5DRAIN_EVENT_URL → /v1/events）
//	CORE_SYSTEM_W7OWNER_ADMIN_ROLE       绑定角色（缺省 role/global/admin——builtinRoot 不可更改）
//	CORE_SYSTEM_W7OWNER_HOLDERS          逗号分隔的绑定用户（文档库 Role 读面缺席时的部署侧显式降级输入）
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// 部署装配 env 契约（公开仓不含真实角色/通道；缺省值=诚实降级不猜）。
const (
	W7OwnerEnvEnable    = "CORE_SYSTEM_W7OWNER_ENABLE"     // "1"=启用装配层 owner 兜底投影
	W7OwnerEnvEventURL  = "CORE_SYSTEM_W7OWNER_EVENT_URL"  // DispatchRequested 出站 URL
	W7OwnerEnvAdminRole = "CORE_SYSTEM_W7OWNER_ADMIN_ROLE" // 绑定角色（缺省 role/global/admin）
	W7OwnerEnvHolders   = "CORE_SYSTEM_W7OWNER_HOLDERS"    // 逗号分隔绑定用户（Role 读面缺席降级输入）

	W7OwnerDefaultAdminRole = workflow.OwnerAdminRole
	W7OwnerHTTPTimeout      = 5 * time.Second
)

// W7OwnerSpecOwnerResolver 第二层：从文档库 Workflow 对象读 spec.owner（零缓存现读——
// apply 落库即生效；未命中/解析失败=空串缺席顺延 root-agent，不静默 panic）。
// 复用 assemble.go 的 workflowDocLookup（global 同名优先，判定面/聚合面无双源漂移）。
func W7OwnerSpecOwnerResolver(repo repository.Repository) workflow.SpecOwnerResolver {
	lookup := workflowDocLookup(repo)
	return workflow.SpecOwnerFunc(func(name string) string {
		raw, ok := lookup(name)
		if !ok || len(raw) == 0 {
			return ""
		}
		var doc struct {
			Spec struct {
				Owner string `yaml:"owner"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return "" // 损坏文档=缺席（诚实降级，不冒充空声明）
		}
		return strings.TrimSpace(doc.Spec.Owner)
	})
}

// W7OwnerRoleHoldersResolver 第四层前置：从文档库 Role 对象读 status.holders[]
// （只读 role/global/admin —— builtinRoot 挂内置 admin，绑定不可更改/换绑/降权）。
// 对象不存在/解析失败/holders 空=未绑定用户（诚实零外发，不擅自外发）。
func W7OwnerRoleHoldersResolver(repo repository.Repository) func(role string) []string {
	return func(role string) []string {
		if repo == nil || strings.TrimSpace(role) != W7OwnerDefaultAdminRole {
			return nil
		}
		obj, err := repo.Get(context.Background(), "Role", "global", "admin")
		if err != nil || obj == nil || len(obj.Content) == 0 {
			return nil
		}
		var doc struct {
			Status struct {
				Holders []string `yaml:"holders"`
			} `yaml:"status"`
		}
		if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
			return nil
		}
		out := make([]string, 0, len(doc.Status.Holders))
		for _, h := range doc.Status.Holders {
			if h = strings.TrimSpace(h); h != "" {
				out = append(out, h)
			}
		}
		return out
	}
}

// W7OwnerChannelsResolver 第四层：从文档库 Notification 对象读通知通道（spec.channel +
// spec.route.to=role-holders）。Notification 面向角色持有者路由，故 role-holders 族的通道
// 即绑定用户可达通道；未配置任何通道=诚实零外发仅页面可见（notification.md 规则 6）。
func W7OwnerChannelsResolver(repo repository.Repository) func(user string) []string {
	return func(user string) []string {
		if repo == nil || strings.TrimSpace(user) == "" {
			return nil
		}
		objs, err := repo.List(context.Background(), "Notification", "")
		if err != nil {
			return nil
		}
		var out []string
		for _, o := range objs {
			var doc struct {
				Spec struct {
					Channel struct {
						Kind string `yaml:"kind"`
					} `yaml:"channel"`
					Route struct {
						To string `yaml:"to"`
					} `yaml:"route"`
				} `yaml:"spec"`
			}
			if err := yaml.Unmarshal(o.Content, &doc); err != nil {
				continue // 单个损坏对象不阻断其余通道
			}
			if doc.Spec.Route.To != "role-holders" || doc.Spec.Channel.Kind == "" {
				continue
			}
			out = append(out, doc.Spec.Channel.Kind+"/"+o.Name)
		}
		return out
	}
}

// W7OwnerEnvHoldersResolver 部署侧显式降级输入（env 逗号分隔绑定用户）；Role 读面缺席时
// 由装配层覆盖 RoleHolders——空 env=返回 nil（诚实未绑定，不猜用户）。
func W7OwnerEnvHoldersResolver() func(role string) []string {
	raw := strings.TrimSpace(os.Getenv(W7OwnerEnvHolders))
	var holders []string
	for _, h := range strings.Split(raw, ",") {
		if h = strings.TrimSpace(h); h != "" {
			holders = append(holders, h)
		}
	}
	return func(role string) []string {
		if len(holders) == 0 || strings.TrimSpace(role) != w7OwnerAdminRole() {
			return nil
		}
		return append([]string{}, holders...)
	}
}

// w7OwnerAdminRole 绑定角色（env 可覆盖，缺省 role/global/admin）。
func w7OwnerAdminRole() string {
	if r := strings.TrimSpace(os.Getenv(W7OwnerEnvAdminRole)); r != "" {
		return r
	}
	return W7OwnerDefaultAdminRole
}

// W7OwnerDeps 装配完整解析依赖（repo 为 nil 时各读面缺席=诚实降级，不 panic）。
// wired 接线态查询由装配层注入（hub.WireExecutor 已登记的执行面——真实接线非 unbound 占位）。
func W7OwnerDeps(repo repository.Repository, wired func(executor string) bool) workflow.OwnerDeps {
	roleHolders := W7OwnerRoleHoldersResolver(repo)
	// env 显式 holders 优先（Role 读面缺席的部署降级输入）。
	if envHolders := W7OwnerEnvHoldersResolver(); len(envHolders(w7OwnerAdminRole())) > 0 {
		roleHolders = envHolders
	}
	return workflow.OwnerDeps{
		SpecOwner:     W7OwnerSpecOwnerResolver(repo),
		RoleHolders:   roleHolders,
		UserChannels:  W7OwnerChannelsResolver(repo),
		RootAvailable: nil, // nil=缺省 true（builtinRoot 不可删不可停用）
		Wired:         wired,
	}
}

// W7OwnerRequestFrom 把触发留痕 + 派发决策投影为 owner 解析请求（装配层单点转换）。
// workflowName=解析后的 workflow 锚（如 core-workflow；空=跳过 spec.owner 层）；
// explicitOwner=事件/请求显式 owner（空=缺席，走后续层）。
func W7OwnerRequestFrom(rec workflow.TriggerRecord, decision workflow.DispatchDecision,
	workflowName, explicitOwner string) workflow.OwnerRequest {
	exec := decision.Exec.Executor
	if exec == "" {
		exec = workflow.ExecWorkflow // owner-workflow 族缺省执行面
	}
	return workflow.OwnerRequest{
		Involved:      rec.Involved,
		ExplicitOwner: explicitOwner,
		Workflow:      workflowName,
		EventType:     rec.Type,
		Executor:      exec,
	}
}

// W7OwnerDispatchRequestedJSON DispatchRequested 投影序列化（出站/留痕共用，零副作用）。
func W7OwnerDispatchRequestedJSON(view workflow.DispatchRequestedView) ([]byte, error) {
	return json.Marshal(view)
}

// W7OwnerPostDispatchRequested 把 DispatchRequested 投影 POST 到注入面（best-effort；
// URL 空=零出站诚实降级，不冒充已发）。client nil=默认 client（带超时）。
// 出站语义与既有 w5drain/w6resume 回执桥同款：失败返回 error 由调用方注记，不静默吞。
func W7OwnerPostDispatchRequested(url string, view workflow.DispatchRequestedView, client *http.Client) error {
	url = strings.TrimSpace(url)
	if url == "" {
		return fmt.Errorf("w7owner: DispatchRequested 出站 URL 未配置（诚实零出站）")
	}
	body, err := W7OwnerDispatchRequestedJSON(view)
	if err != nil {
		return fmt.Errorf("w7owner: DispatchRequested 序列化失败: %w", err)
	}
	if client == nil {
		client = &http.Client{Timeout: W7OwnerHTTPTimeout}
	}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("w7owner: DispatchRequested 出站失败: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("w7owner: DispatchRequested 出站非 2xx: %d", resp.StatusCode)
	}
	return nil
}

// W7OwnerEventURL DispatchRequested 出站面（优先专属 env，降级复用 w5drain 注入面）。
func W7OwnerEventURL() string {
	if u := strings.TrimSpace(os.Getenv(W7OwnerEnvEventURL)); u != "" {
		return u
	}
	return strings.TrimSpace(os.Getenv(W5DrainEnvEvent))
}
