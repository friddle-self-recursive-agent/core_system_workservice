package apiserver

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type rolePermissionView struct {
	Role    string   `json:"role"`
	System  string   `json:"system"`
	Scope   string   `json:"scope"`
	Actions []string `json:"actions"`
}

type workflowGrantView struct {
	ReviewText string     `json:"reviewText,omitempty"`
	Workflow   string     `json:"workflow"`
	System     string     `json:"system"`
	Scope      string     `json:"scope"`
	Action     string     `json:"action"`
	GrantedBy  string     `json:"grantedBy"`
	GrantedAt  time.Time  `json:"grantedAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	Status     string     `json:"status"`
	Session    string     `json:"session,omitempty"` // #515 授权溯源（因为哪个 session）
}

func (d *deps) listAuthorizations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	subject := subjectFrom(r, nil)
	all := canManageUsers(d.o, r)
	permissions := []rolePermissionView{}
	if d.o.perm != nil {
		for _, role := range d.o.perm.ResolvedRoles(*subject) {
			for _, p := range role.Permissions {
				permissions = append(permissions, rolePermissionView{role.Name, authorizationSystem(p.Scope, false), p.Scope, p.Actions})
			}
		}
	}
	sort.SliceStable(permissions, func(i, j int) bool {
		if permissions[i].Scope != permissions[j].Scope {
			return permissions[i].Scope < permissions[j].Scope
		}
		return permissions[i].Role < permissions[j].Role
	})

	available := d.o.grants != nil
	grants := []workflowGrantView{}
	if available {
		rows := d.o.grants.records()
		visible := rows[:0]
		for _, row := range rows {
			if all || (authenticatedSubject(r) && subject.User != "" && row.GrantedBy == subject.User) {
				visible = append(visible, row)
			}
		}
		byAnchor := map[string]*repository.Object{}
		byName := map[string]*repository.Object{}
		if len(visible) > 0 && d.objects != nil {
			objects, err := d.objects.List(r.Context(), schemelib.KindWorkflow, "")
			if err == nil {
				for _, obj := range objects {
					byAnchor[obj.Scope+"/"+obj.Name] = obj
					if byName[obj.Name] == nil || obj.Scope == "global" {
						byName[obj.Name] = obj
					}
				}
			}
		}
		for _, row := range visible {
			grant := projectWorkflowGrant(row, byAnchor, byName)
			grant.ReviewText = d.sch.RenderPermissionReview(scheme.PermissionReview{
				Initiator: row.Workflow, Task: row.Session, SourceSystem: grant.System,
				TargetSystem: row.Workflow, Permission: grant.Action,
			})
			grants = append(grants, grant)
		}
		sort.Slice(grants, func(i, j int) bool {
			if grants[i].GrantedAt.Equal(grants[j].GrantedAt) {
				if grants[i].Workflow == grants[j].Workflow {
					return grants[i].Action < grants[j].Action
				}
				return grants[i].Workflow < grants[j].Workflow
			}
			return grants[i].GrantedAt.After(grants[j].GrantedAt)
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subject": subject.User, "allGrants": all, "grantsAvailable": available,
		"permissions": permissions, "grants": grants,
	})
}

func projectWorkflowGrant(row GrantRecord, byAnchor, byName map[string]*repository.Object) workflowGrantView {
	out := workflowGrantView{
		Workflow: row.Workflow, Scope: row.Scope, Action: row.Action,
		GrantedBy: row.GrantedBy, GrantedAt: row.GrantedAt, Status: "unverified",
		Session: row.Session, // #515 溯源随行
	}
	obj := byName[row.Workflow]
	legacy := false
	if anchor, ok := strings.CutPrefix(row.Workflow, "Workflow/"); ok {
		obj = byAnchor[anchor]
		if i := strings.LastIndexByte(anchor, '/'); i >= 0 {
			out.Scope, out.Workflow = anchor[:i], anchor[i+1:]
		}
		if action, ok := strings.CutPrefix(row.Action, row.Workflow+"/"); ok {
			out.Action = action
			legacy = action == "approve" || action == "approve-resume"
		}
	}
	if obj != nil && out.Scope == "" {
		out.Scope = obj.Scope
	}
	out.System = authorizationSystem(out.Scope, true)
	if !row.ExpiresAt.IsZero() {
		out.ExpiresAt = &row.ExpiresAt
	}
	switch {
	case legacy:
		out.Status = "legacy"
	case row.Expired():
		out.Status = "expired"
	case obj != nil && row.WorkflowRv != obj.ResourceVersion:
		out.Status = "stale"
	case obj != nil:
		out.Status = "recorded"
	}
	return out
}

func authorizationSystem(scope string, workflowScope bool) string {
	switch scope {
	case "*", "*/*", "systems/*":
		return "*"
	case "", "global", "builtin":
		return ""
	}
	if name, ok := strings.CutPrefix(scope, "systems/"); ok {
		system, _, _ := strings.Cut(name, "/")
		return system
	}
	if scope == "core" || strings.HasPrefix(scope, "core/") {
		return "core"
	}
	if workflowScope {
		system, _, _ := strings.Cut(scope, "/")
		return system
	}
	return ""
}
