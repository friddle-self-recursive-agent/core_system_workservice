package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type directorySyncIssue struct {
	User   string `json:"user,omitempty"`
	Group  string `json:"group,omitempty"`
	Reason string `json:"reason"`
}

type directorySyncResult struct {
	Fetched   int                  `json:"fetched"`
	Created   int                  `json:"created"`
	Updated   int                  `json:"updated"`
	Unchanged int                  `json:"unchanged"`
	Skipped   []directorySyncIssue `json:"skipped"`
}

type directoryProfile struct {
	name, id, display, email string
}

func registerDirectorySync(d *deps, mux *http.ServeMux) {
	var activeSync sync.Mutex
	sync := func(w http.ResponseWriter, r *http.Request) {
		if !authenticatedSubject(r) || !canManageUsers(d.o, r) {
			userWorkbenchError(w, http.StatusForbidden, "需要已登录的用户管理员")
			return
		}
		if d.objects == nil || d.applier == nil || d.o.userDirectory == nil || d.sch == nil {
			userWorkbenchError(w, http.StatusServiceUnavailable, "LDAP 用户同步未装配")
			return
		}
		portal, err := portalOf(r, d.o)
		if err != nil || portal.Type != schemelib.PortalTypeLdap {
			userWorkbenchError(w, http.StatusConflict, "请先接入 LDAP 门户")
			return
		}
		if !activeSync.TryLock() {
			userWorkbenchError(w, http.StatusConflict, "LDAP 用户正在同步")
			return
		}
		defer activeSync.Unlock()
		generation := d.sch.Generation()
		name := r.PathValue("name")
		op := "user-search"
		if name != "" {
			if !usersys.AccountName.MatchString(name) {
				userWorkbenchError(w, http.StatusBadRequest, "目录名称无效")
				return
			}
			op = "user-get"
		}
		data, err := d.o.userDirectory(r.Context(), portal.Connector, op, name)
		var rows struct {
			Entries []map[string][]string `json:"entries"`
		}
		if err != nil || json.Unmarshal(data, &rows) != nil || rows.Entries == nil {
			userWorkbenchError(w, http.StatusBadGateway, "LDAP 用户目录读取失败，同步未写入")
			return
		}
		if name != "" && (len(rows.Entries) != 1 || firstLDAPValue(rows.Entries[0]["uid"]) != name) {
			userWorkbenchError(w, http.StatusConflict, "目录未返回唯一匹配的账号")
			return
		}
		if generation != d.sch.Generation() {
			userWorkbenchError(w, http.StatusConflict, "Scheme 已更新，请重新同步")
			return
		}
		local, err := d.objects.List(r.Context(), schemelib.KindUser, "global")
		if err != nil {
			writeObjErr(w, err)
			return
		}
		opts := apply.Options{FieldManager: "user-system:ldap-sync", Subject: subjectFrom(r, nil)}
		result := syncDirectoryUsers(rows.Entries, local, portal.Connector, func(obj *repository.Object) (string, error) {
			if generation != d.sch.Generation() {
				return "", fmt.Errorf("Scheme 已更新")
			}
			applied, err := d.applier.Apply(r.Context(), obj, opts)
			if err != nil {
				return "", err
			}
			return applied.Action, nil
		})
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, result)
	}
	mux.HandleFunc("POST /v1/user-system/directory/sync", sync)
	mux.HandleFunc("POST /v1/user-system/directory/sync/{name}", sync)
}

func syncDirectoryUsers(entries []map[string][]string, local []*repository.Object, connector string,
	save func(*repository.Object) (string, error)) directorySyncResult {
	result := directorySyncResult{Fetched: len(entries), Skipped: []directorySyncIssue{}}
	byName := make(map[string]*repository.Object, len(local))
	owners := make(map[string][]string)
	for _, obj := range local {
		if obj == nil {
			continue
		}
		key := strings.ToLower(obj.Name)
		if _, duplicate := byName[key]; duplicate {
			byName[key] = nil
		} else {
			byName[key] = obj
		}
		if source, err := usersys.ReadDirectoryIdentity(obj.Content); err == nil && source != nil && source.Connector == connector {
			owners[source.EntryUUID] = append(owners[source.EntryUUID], obj.Name)
		}
	}
	profiles := make([]directoryProfile, 0, len(entries))
	names, ids := map[string]int{}, map[string]int{}
	for _, entry := range entries {
		p := directoryProfile{display: firstLDAPValue(entry["displayname"]), email: firstLDAPValue(entry["mail"])}
		if len(entry["uid"]) == 1 {
			p.name = entry["uid"][0]
		}
		if len(entry["entryuuid"]) == 1 {
			p.id = usersys.NormalizeDirectoryID(entry["entryuuid"][0])
		}
		if p.display == "" {
			p.display = firstLDAPValue(entry["cn"])
		}
		if p.display == "" {
			p.display = p.name
		}
		profiles = append(profiles, p)
		names[strings.ToLower(p.name)]++
		ids[p.id]++
	}
	for _, p := range profiles {
		key := strings.ToLower(p.name)
		name := p.name
		reason := ""
		switch {
		case !usersys.AccountName.MatchString(p.name):
			name, reason = "", "invalid_name"
		case p.id == "":
			reason = "missing_identity"
		case key == usersys.LoginSubject || key == accountName(EnvTokenSubject):
			reason = "reserved_name"
		case names[key] > 1 || ids[p.id] > 1:
			reason = "ambiguous_identity"
		case len(owners[p.id]) > 1 || len(owners[p.id]) == 1 && owners[p.id][0] != p.name:
			reason = "identity_has_other_name"
		default:
			old, exists := byName[key]
			update, why := projectDirectoryUser(connector, p, old, exists)
			reason = why
			if update != nil {
				action, err := save(update)
				switch {
				case err != nil:
					reason = "apply_failed"
				case action == "create":
					result.Created++
				case action == "update":
					result.Updated++
				default:
					result.Unchanged++
				}
			} else if reason == "" {
				result.Unchanged++
			}
		}
		if reason != "" {
			result.Skipped = append(result.Skipped, directorySyncIssue{User: name, Reason: reason})
		}
	}
	return result
}

func firstLDAPValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func projectDirectoryUser(connector string, p directoryProfile, old *repository.Object, exists bool) (*repository.Object, string) {
	source := usersys.DirectoryIdentity{Connector: connector, EntryUUID: p.id}
	if !exists {
		doc, err := yaml.Marshal(map[string]any{
			schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: schemelib.KindUser, schemelib.EnvelopeFieldMetadata: map[string]string{"scope": "global", "name": p.name},
			schemelib.EnvelopeFieldSpec: map[string]any{
				"display": p.display, "contact": map[string]string{"email": p.email}, "syncedFrom": source,
				"auth":  map[string]any{"mode": "idp", "tokenRefs": []string{"connector:" + connector + ":user-auth"}},
				"roles": []string{}, "groups": []string{},
			},
		})
		if err != nil {
			return nil, "invalid_user"
		}
		return &repository.Object{Kind: schemelib.KindUser, Scope: "global", Name: p.name, Content: doc}, ""
	}
	if old == nil || old.Name != p.name {
		return nil, "name_conflict"
	}
	binding, err := usersys.ReadDirectoryIdentity(old.Content)
	if err != nil {
		return nil, "invalid_user"
	}
	if binding == nil || *binding != source {
		return nil, "name_conflict"
	}
	content, changed, err := updateDirectoryProfile(old.Content, p)
	if err != nil {
		return nil, "invalid_user"
	}
	if !changed {
		return nil, ""
	}
	update := *old
	update.Content = content
	return &update, ""
}

func updateDirectoryProfile(content []byte, p directoryProfile) ([]byte, bool, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil || len(doc.Content) != 1 {
		return nil, false, fmt.Errorf("用户对象无法解析")
	}
	spec, err := tunableEnsureMapping(doc.Content[0], "spec")
	if err != nil {
		return nil, false, err
	}
	contact, err := tunableEnsureMapping(spec, schemelib.UserFieldContact)
	if err != nil {
		return nil, false, err
	}
	changed := updateDirectoryString(spec, schemelib.UserFieldDisplay, p.display)
	changed = updateDirectoryString(contact, "email", p.email) || changed
	if !changed {
		return nil, false, nil
	}
	raw, err := yaml.Marshal(&doc)
	return raw, true, err
}

func updateDirectoryString(parent *yaml.Node, key, value string) bool {
	if field := tunableMappingChild(parent, key); field != nil {
		if field.Value == value && field.Tag == "!!str" {
			return false
		}
		field.Kind, field.Tag, field.Value, field.Content = yaml.ScalarNode, "!!str", value, nil
		return true
	}
	if value == "" {
		return false
	}
	parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	return true
}
