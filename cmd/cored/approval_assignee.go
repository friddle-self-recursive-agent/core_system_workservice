// approval_assignee.go —— 审批绑定主体解析（req-approval-bind-user-feishu）。
//
// 需求：审批必须有主体——AwaitingApproval / ApprovalNeeded 绑定到具体用户（提案提出人 /
// 任务 owner / role holder），不匿名挂起；通知按该用户的 User 飞书绑定发到本人。
//
// 本文件只做「对象面 → 用户锚」的只读解析（零写路径）：
//   - Proposal/<scope>/<name> → spec.proposer 的主体词（console:friddle / agent:x / friddle）
//   - Task/<scope>/<name>     → 任务 owner（当前 schedule 面未落独立 owner 字段；回落到
//     role holder，不发明字段）
//   - 其余（Workflow 等）      → role holder（role/global/admin 的 User 持有者）
//
// 解析不出用户=空（诚实未绑定——通知侧据此显式失败，绝不猜默认人）。绑定是否可送达由
// User 对象的 feishuAccountId/contact.email 决定（发送面 lark-cli 读同一绑定，无绑定即失败）。
package main

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// approvalChannel 审批通知通道（Notification/global/workflow-im 同源词形）。
const approvalChannel = "im/feishu"

// roleHolderRef 缺省人审角色（Role/global/admin——builtin 不可删，用户面首个持有者）。
const roleHolderRef = "role/global/admin"

// approvalAssigneeResolver involved 键 → 绑定用户（flowbind.SyncApprovals.Resolve 注入面）。
// involved=kind/scope/name（scope 可含 /，按首段 kind、末段 name、中间并回 scope 解析）。
func approvalAssigneeResolver(repo repository.Repository) func(involved string) (string, string) {
	return func(involved string) (string, string) {
		if repo == nil {
			return "", flowbind.AssigneeBasisNone
		}
		kind, scope, name, ok := splitObjectKey(involved)
		if !ok {
			return "", flowbind.AssigneeBasisNone
		}
		ctx := context.Background()
		switch kind {
		case "Proposal":
			if user := proposalProposerOf(ctx, repo, scope, name); user != "" && existingUser(ctx, repo, user) {
				return user, flowbind.AssigneeBasisProposalProposer
			}
		case "Task":
			if user := taskOwnerOf(ctx, repo, scope, name); user != "" {
				return user, flowbind.AssigneeBasisTaskOwner
			}
		}
		return roleHolderOf(ctx, repo)
	}
}

// dispatchAssignee 派单行 → 绑定用户（提案派单载荷已带 Proposer，优先零读解析）。
func dispatchAssignee(repo repository.Repository) func(flowbind.DispatchRecord) (string, string) {
	resolve := approvalAssigneeResolver(repo)
	return func(rec flowbind.DispatchRecord) (string, string) {
		if user := userFromProposer(rec.Proposer); user != "" && existingUser(context.Background(), repo, user) {
			return user, flowbind.AssigneeBasisProposalProposer
		}
		return resolve(flowbind.ApprovalKeyOf(rec))
	}
}

// deliveryAssignee 送达投影 → 绑定用户（通知寻址与审批绑定同源解析面）。
func deliveryAssignee(repo repository.Repository) func(workflow.TriggerRecord) (string, string) {
	resolve := approvalAssigneeResolver(repo)
	return func(rec workflow.TriggerRecord) (string, string) {
		return resolve(rec.Involved)
	}
}

// splitObjectKey kind/scope/name 三段解析（scope 可含 /：首段 kind、末段 name）。
func splitObjectKey(key string) (kind, scope, name string, ok bool) {
	parts := strings.Split(strings.TrimSpace(key), "/")
	if len(parts) < 3 {
		return "", "", "", false
	}
	kind = strings.TrimSpace(parts[0])
	name = strings.TrimSpace(parts[len(parts)-1])
	scope = strings.TrimSpace(strings.Join(parts[1:len(parts)-1], "/"))
	if kind == "" || name == "" {
		return "", "", "", false
	}
	return kind, scope, name, true
}

// userFromProposer 提案提出人主体词 → User 名（console:friddle / agent:apply-workflow /
// human:friddle / 裸 friddle 同口径；无法落到人名=空）。
func userFromProposer(proposer string) string {
	p := strings.TrimSpace(proposer)
	if p == "" {
		return ""
	}
	if i := strings.LastIndex(p, ":"); i >= 0 {
		// console:friddle / agent:apply-workflow——本体词仍在冒号后；冒号前的控制面词不是人。
		p = strings.TrimSpace(p[i+1:])
	}
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = strings.TrimSpace(p[i+1:])
	}
	if p == "" || strings.ContainsAny(p, " :@") {
		return "" // 空/带空白/@=不是裸 User 名（不猜）
	}
	return p
}

type proposalDecl struct {
	Spec struct {
		Proposer string `yaml:"proposer"`
	} `yaml:"spec"`
}

// proposalProposerOf 读 Proposal.spec.proposer 并落人名。
func proposalProposerOf(ctx context.Context, repo repository.Repository, scope, name string) string {
	if repo == nil || name == "" {
		return ""
	}
	o, err := repo.Get(ctx, "Proposal", scope, name)
	if err != nil || o == nil {
		return ""
	}
	var d proposalDecl
	if yaml.Unmarshal(o.Content, &d) != nil {
		return ""
	}
	return userFromProposer(d.Spec.Proposer)
}

type taskDecl struct {
	Spec struct {
		Agent string `yaml:"agent"`
	} `yaml:"spec"`
	Status struct {
		AgentSession string `yaml:"agentSession"`
	} `yaml:"status"`
}

// taskOwnerOf 任务 owner 解析：当前 Task 声明面无独立 owner 字段——不发明字段，返回空
// 让上层回落到 role holder。保留读取面以便 owner 字段落地时单点接入（占位不是猜值）。
func taskOwnerOf(ctx context.Context, repo repository.Repository, scope, name string) string {
	_ = ctx
	_ = repo
	_ = scope
	_ = name
	return ""
}

type userDecl struct {
	Spec struct {
		Display           string `yaml:"display"`
		FeishuAccountID   string `yaml:"feishuAccountId"`
		FeishuAccountType string `yaml:"feishuAccountType"`
		Contact           struct {
			Email string `yaml:"email"`
		} `yaml:"contact"`
		FeishuNotify *bool    `yaml:"feishuNotify"`
		Roles        []string `yaml:"roles"`
	} `yaml:"spec"`
}

// existingUser 提出人是否真在 User 面册（不存在=不绑定——提案 proposer 也可能是 agent/系统主体）。
func existingUser(ctx context.Context, repo repository.Repository, name string) bool {
	if repo == nil || strings.TrimSpace(name) == "" {
		return false
	}
	o, err := repo.Get(ctx, "User", "global", name)
	return err == nil && o != nil
}

// roleHolderOf role/global/admin 的首个 User 持有者（按对象名稳定序；feishuNotify=false
// 的明确拒发用户跳过——那是用户显式关断，不是「无绑定」失败）。
func roleHolderOf(ctx context.Context, repo repository.Repository) (string, string) {
	if repo == nil {
		return "", flowbind.AssigneeBasisNone
	}
	objs, err := repo.List(ctx, "User", "")
	if err != nil {
		return "", flowbind.AssigneeBasisNone
	}
	var best string
	for _, o := range objs {
		var d userDecl
		if yaml.Unmarshal(o.Content, &d) != nil {
			continue
		}
		if d.Spec.FeishuNotify != nil && !*d.Spec.FeishuNotify {
			continue
		}
		if !hasRoleRef(d.Spec.Roles, roleHolderRef) {
			continue
		}
		if best == "" || o.Name < best {
			best = o.Name
		}
	}
	if best == "" {
		return "", flowbind.AssigneeBasisNone
	}
	return best, flowbind.AssigneeBasisRoleHolder
}

// hasRoleRef roles 声明是否含指定 Role（接受 role/global/admin 与裸 global/admin 词形）。
func hasRoleRef(roles []string, want string) bool {
	bare := strings.TrimPrefix(want, "role/")
	for _, r := range roles {
		r = strings.TrimSpace(r)
		if r == want || r == bare || strings.TrimPrefix(r, "role/") == bare {
			return true
		}
	}
	return false
}
