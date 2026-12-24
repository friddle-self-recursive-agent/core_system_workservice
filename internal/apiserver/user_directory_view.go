package apiserver

import (
	"net/http"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type directoryAccountView struct {
	Name       string   `json:"name"`
	Display    string   `json:"display,omitempty"`
	Source     string   `json:"source,omitempty"`
	Connector  string   `json:"connector,omitempty"`
	Directory  bool     `json:"directory,omitempty"`
	LastSeen   string   `json:"lastSeen,omitempty"`
	Roles      []string `json:"roles,omitempty"`
	Groups     []string `json:"groups,omitempty"`
	Unreadable bool     `json:"unreadable,omitempty"`
	Members    []string `json:"members,omitempty"`
	Missing    bool     `json:"missing,omitempty"`
}

type directoryRoleView struct {
	Name        string               `json:"name"`
	Object      string               `json:"object,omitempty"`
	Permissions []rolePermissionView `json:"permissions"`
}

func (d *deps) userDirectoryView(w http.ResponseWriter, r *http.Request) {
	if d.objects == nil {
		userWorkbenchError(w, http.StatusServiceUnavailable, "用户对象存储未配置")
		return
	}
	users := make([]directoryAccountView, 0)
	groups := make([]directoryAccountView, 0)
	roles := make([]directoryRoleView, 0)
	roleObjects := make(map[string]string)
	portal, _ := portalOf(r, d.o)
	for _, kind := range []string{schemelib.KindUser, schemelib.KindGroup, schemelib.KindRole} {
		objects, err := d.objects.List(r.Context(), kind, "global")
		if err != nil {
			writeObjErr(w, err)
			return
		}
		for _, obj := range objects {
			if obj == nil {
				continue
			}
			if kind == schemelib.KindRole {
				name := obj.Name
				if name == "admin" {
					name = permission.DefaultAdmin
				}
				roleObjects[name] = obj.Name
				continue
			}
			var doc struct {
				Spec struct {
					Display    string
					Roles      []string
					Groups     []string
					SyncedFrom *usersys.DirectoryIdentity `yaml:"syncedFrom"`
					Directory  *usersys.DirectoryGroupSnapshot
					Auth       struct {
						Mode      string
						TokenRefs []string `yaml:"tokenRefs"`
					}
				}
				Status struct {
					LastSeen string `yaml:"lastSeen"`
				}
			}
			row := directoryAccountView{Name: obj.Name}
			if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
				row.Unreadable = true
			} else {
				row.Display, row.Roles, row.Groups = doc.Spec.Display, doc.Spec.Roles, doc.Spec.Groups
				row.LastSeen = doc.Status.LastSeen
				if bound := doc.Spec.SyncedFrom; bound != nil && bound.Connector != "" && bound.EntryUUID != "" {
					row.Source, row.Connector, row.Directory = "ldap", bound.Connector, true
				} else {
					switch doc.Spec.Auth.Mode {
					case "token":
						row.Source = "token"
					case "idp":
						row.Source = "idp"
						for _, ref := range doc.Spec.Auth.TokenRefs {
							if connector, ok := strings.CutPrefix(ref, "connector:"); ok {
								if name, operation, ok := strings.Cut(connector, ":"); ok && operation == "user-auth" {
									row.Connector = name
									if portal.Type == schemelib.PortalTypeLdap && name == portal.Connector {
										row.Source = "ldap"
									}
								}
							}
						}
					}
				}
			}
			if kind == schemelib.KindGroup {
				if binding := doc.Spec.Directory; !row.Unreadable && binding != nil {
					row.Source, row.Directory = "ldap", true
					if strings.HasPrefix(binding.Source, usersys.SSODirectoryPrefix) {
						row.Source = "sso"
					}
					row.Display, row.Missing = binding.Name, binding.Missing
					if !binding.Missing {
						for _, member := range binding.Members {
							row.Members = append(row.Members, member.Name)
						}
					}
				} else {
					row.Source = "local"
				}
				groups = append(groups, row)
			} else {
				users = append(users, row)
			}
		}
	}
	if d.o.perm != nil {
		if snapshot := d.o.perm.Snapshot(); snapshot != nil {
			for name, role := range snapshot.Roles {
				row := directoryRoleView{Name: name, Object: roleObjects[name], Permissions: []rolePermissionView{}}
				for _, p := range role.Permissions {
					row.Permissions = append(row.Permissions, rolePermissionView{name, authorizationSystem(p.Scope, false), p.Scope, p.Actions})
				}
				roles = append(roles, row)
			}
		}
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Name < users[j].Name })
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"users": users, "groups": groups, "roles": roles})
}
