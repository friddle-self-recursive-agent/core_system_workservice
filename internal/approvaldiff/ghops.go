// ghops.go —— 内置 agent 的 GitHub 数据面统一走 connectops-gh 契约（2026-11-30
// 用户裁决「cored 自动拉起 event。在调用 gh-connect 的命令获得完整数据」）。
//
// 两个 op（连接器仓声明集同源）：issue-list=批量 open issue 全文（title/body/labels），
// issue-get=单 issue 原文。cored 不直连 GitHub REST——channel=cli|http 由
// ConnectorOps/global/connectops-gh spec.config.mode 声明（零明文 token），连接器缺席/
// op 未声明=显式空数据（缺口可见，不伪造，不静默降级到 REST）。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

// ghOpsConnector connectops-gh 取用（注册表契约；零 cored→驱动仓 import）。
func ghOpsConnector() (connectors.OpsConnector, bool) {
	return connectors.LookupOpsConnector("connectops-gh")
}

// ghOpsHave 指定 op 在连接器声明集内（零即兴调用）。
func ghOpsHave(c connectors.OpsConnector, op string) bool {
	if c == nil {
		return false
	}
	for _, name := range c.Ops() {
		if name == op {
			return true
		}
	}
	return false
}

// ghOpsParams owner/repo 分离（repo 可带 org 前缀；owner 缺省由连接器 config.owner 注入）。
func ghOpsParams(repo string, extra map[string]any) []byte {
	p := map[string]any{}
	if strings.Contains(repo, "/") {
		parts := strings.SplitN(repo, "/", 2)
		p["owner"] = parts[0]
		p["repo"] = parts[1]
	} else {
		p["repo"] = repo
	}
	for k, v := range extra {
		p[k] = v
	}
	raw, _ := json.Marshal(p)
	return raw
}

// ghIssueListViaOps 批量读 open issue 全文（connectops-gh issue-list；结果原样返回供
// runner 解析 issueRow；连接器缺席/op 缺席/调用失败=空，调用方显式缺口词形）。
func ghIssueListViaOps(ctx context.Context, repo string) []byte {
	c, ok := ghOpsConnector()
	if !ok || !ghOpsHave(c, "issue-list") {
		return nil
	}
	out, err := c.Invoke(ctx, "issue-list", ghOpsParams(repo, map[string]any{"state": "open"}))
	if err != nil {
		return nil
	}
	return out
}

// ghIssueGetViaOps 单 issue 原文（connectops-gh issue-get；num 为 issue 号字符串）。
func ghIssueGetViaOps(ctx context.Context, repo, num string) []byte {
	c, ok := ghOpsConnector()
	if !ok || !ghOpsHave(c, "issue-get") {
		return nil
	}
	out, err := c.Invoke(ctx, "issue-get", ghOpsParams(repo, map[string]any{"number": num}))
	if err != nil {
		return nil
	}
	return out
}

// ghOpsErr 缺口注释锚（日志人话，不含 token）。
func ghOpsErr(op string) error {
	return fmt.Errorf("connectops-gh/%s 未声明或调用失败（数据面缺席，不降级 REST）", op)
}
