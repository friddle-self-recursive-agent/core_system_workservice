package main

import (
	"context"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func notificationAssignees(repo repository.Repository, currentPermissions func() *permission.System, runOf func(int64) (workflow.RunRecord, bool)) func(workflow.TriggerRecord) []workflow.DeliveryAssignee {
	return func(rec workflow.TriggerRecord) []workflow.DeliveryAssignee {
		kind, scope, name, ok := splitObjectKey(rec.Involved)
		perms := currentPermissions()
		if !ok || perms == nil {
			return nil
		}
		snapshot := perms.Snapshot()
		if snapshot == nil {
			return nil
		}
		ctx := context.Background()
		agent := notificationAgent(ctx, repo, kind, scope, name, rec.TargetRun, runOf)
		roles := notificationRolesOn(snapshot, agent)
		if _, agentScope, agentName, ok := splitObjectKey(agent); ok {
			if obj, err := repo.Get(ctx, schemelib.KindAgent, agentScope, agentName); err == nil && obj != nil {
				var doc struct {
					Spec struct {
						Roles []string `yaml:"roles"`
					} `yaml:"spec"`
				}
				if yaml.Unmarshal(obj.Content, &doc) == nil {
					for _, role := range snapshot.ResolvedRoles(permission.Subject{Roles: doc.Spec.Roles}) {
						roles[role] = true
					}
				}
			}
		}
		if len(roles) == 0 {
			roles = notificationRolesOn(snapshot, notificationObjectRef(rec.Involved))
		}
		if len(roles) == 0 {
			if admin := snapshot.Roles[permission.DefaultAdmin]; admin != nil {
				roles[admin] = true
			}
		}
		users, err := repo.List(ctx, schemelib.KindUser, "global")
		if err != nil {
			return nil
		}
		var recipients []workflow.DeliveryAssignee
		for _, user := range users {
			var doc userDecl
			if yaml.Unmarshal(user.Content, &doc) != nil || doc.Spec.FeishuNotify != nil && !*doc.Spec.FeishuNotify {
				continue
			}
			subject := permission.Subject{Roles: doc.Spec.Roles, Groups: doc.Spec.Groups}
			if slices.ContainsFunc(snapshot.ResolvedRoles(subject), func(role *permission.Role) bool { return roles[role] }) {
				recipients = append(recipients, workflow.DeliveryAssignee{User: user.Name, Basis: flowbind.AssigneeBasisRoleHolder})
			}
		}
		return recipients
	}
}

func notificationAgent(ctx context.Context, repo repository.Repository, kind, scope, name string, targetRun int64, runOf func(int64) (workflow.RunRecord, bool)) string {
	var ref string
	switch strings.ToLower(kind) {
	case "agent":
		return "agent/" + scope + "/" + name
	case "task":
		if obj, err := repo.Get(ctx, schemelib.KindTask, scope, name); err == nil && obj != nil {
			var doc taskDecl
			if yaml.Unmarshal(obj.Content, &doc) == nil {
				ref = doc.Spec.Agent
			}
		}
	case "workflow":
		if targetRun > 0 && runOf != nil {
			run, found := runOf(targetRun)
			owner := run.Owner
			if !eventscope.Valid(owner) {
				owner = "global"
			}
			if found && run.Workflow == name && owner == scope {
				ref = run.Agent
			}
		}
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	first, _, _ := strings.Cut(ref, "/")
	if !strings.EqualFold(first, "agent") {
		ref = "Agent/" + ref
	}
	return notificationObjectRef(ref)
}

func notificationRolesOn(snapshot *permission.Snapshot, target string) map[*permission.Role]bool {
	roles := make(map[*permission.Role]bool)
	if target == "" {
		return roles
	}
	for _, role := range snapshot.Roles {
		if slices.ContainsFunc(role.On, func(ref string) bool { return notificationObjectRef(ref) == target }) {
			roles[role] = true
		}
	}
	return roles
}

func notificationObjectRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if kind, scope, name, ok := splitObjectKey(ref); ok {
		return strings.ToLower(kind) + "/" + scope + "/" + name
	}
	if kind, name, ok := strings.Cut(ref, "/"); ok && kind != "" && name != "" && !strings.Contains(name, "/") {
		return strings.ToLower(kind) + "/global/" + name
	}
	return ""
}
