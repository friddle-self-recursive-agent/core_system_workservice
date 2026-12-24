package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func (d *deps) registerGroupSync(mux *http.ServeMux) {
	var syncLock sync.Mutex
	mux.HandleFunc("POST /v1/user-system/directory/groups/sync", func(w http.ResponseWriter, r *http.Request) {
		if !authenticatedSubject(r) || !canManageUsers(d.o, r) {
			userWorkbenchError(w, http.StatusForbidden, "需要已登录的用户管理员")
			return
		}
		if d.sch == nil || d.objects == nil || d.applier == nil {
			userWorkbenchError(w, http.StatusServiceUnavailable, "用户组同步未装配")
			return
		}
		if !syncLock.TryLock() {
			userWorkbenchError(w, http.StatusConflict, "用户组正在同步")
			return
		}
		defer syncLock.Unlock()
		dryRun := r.URL.Query().Get("dryRun") == "true"
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()

		settings, generation := d.sch.UserSystem()
		portal, err := portalOf(r, d.o)
		if err != nil || portal.Type != settings.Portal.Type || portal.Connector != settings.Portal.Connector {
			userWorkbenchError(w, http.StatusConflict, "身份来源已更新，请重新同步")
			return
		}
		var source string
		var groups []usersys.DirectoryGroupSnapshot
		sourceCurrent := func() bool { return generation == d.sch.Generation() }
		switch portal.Type {
		case "ldap":
			if d.o.userDirectory == nil {
				userWorkbenchError(w, http.StatusServiceUnavailable, "LDAP 目录未接入")
				return
			}
			source = usersys.LDAPDirectorySource(settings)
			groups, err = readLDAPGroups(ctx, d.o.userDirectory, portal.Connector, source)
		case "sso":
			if settings.SSOGroupTokenRef == "" || d.o.authn == nil || d.o.authnCfg == nil {
				userWorkbenchError(w, http.StatusConflict, "请在 Scheme 声明 Authentik 目录 API Token Secret")
				return
			}
			cfg, cfgErr := d.o.authnCfg()
			if cfgErr != nil || cfg == nil || cfg.Validate() != nil {
				userWorkbenchError(w, http.StatusConflict, "Authentik 身份来源未配置")
				return
			}
			source = cfg.DirectorySource()
			groups, err = d.o.authn.ReadGroups(ctx, *cfg, settings.SSOGroupTokenRef)
			sourceCurrent = func() bool {
				current, err := d.o.authnCfg()
				return err == nil && reflect.DeepEqual(cfg, current) && generation == d.sch.Generation()
			}
		default:
			userWorkbenchError(w, http.StatusConflict, "请先接入 LDAP 或 SSO")
			return
		}
		if err != nil {
			userWorkbenchError(w, http.StatusBadGateway, err.Error())
			return
		}
		if !sourceCurrent() {
			userWorkbenchError(w, http.StatusConflict, "身份来源已更新，请重新同步")
			return
		}
		local, err := d.objects.List(ctx, schemelib.KindGroup, "global")
		if err != nil {
			writeObjErr(w, err)
			return
		}
		result, err := syncDirectoryGroups(groups, local, portal.Type, source, func(obj *repository.Object) (string, error) {
			if !sourceCurrent() {
				return "", fmt.Errorf("身份来源已更新")
			}
			applied, err := d.applier.Apply(ctx, obj, apply.Options{
				FieldManager: "user-system:group-sync", Subject: subjectFrom(r, nil), DryRun: dryRun,
			})
			if err != nil {
				return "", err
			}
			if dryRun {
				if applied.RV == 0 {
					return "create", nil
				}
				return "update", nil
			}
			return applied.Action, nil
		})
		if err != nil {
			userWorkbenchError(w, http.StatusBadGateway, err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, result)
	})
}

func readLDAPGroups(ctx context.Context, read func(context.Context, string, string, string) ([]byte, error),
	connector, source string) ([]usersys.DirectoryGroupSnapshot, error) {
	load := func(op string) ([]map[string][]string, error) {
		data, err := read(ctx, connector, op, "")
		var reply struct{ Entries []map[string][]string }
		if err != nil || json.Unmarshal(data, &reply) != nil || reply.Entries == nil {
			return nil, fmt.Errorf("LDAP 目录读取失败，请检查目录网关及其组同步支持")
		}
		return reply.Entries, nil
	}
	rows, err := load("group-search")
	if err != nil {
		return nil, err
	}
	people, err := load("user-search")
	if err != nil {
		return nil, err
	}
	byDN, byName := map[string]usersys.DirectoryGroupMember{}, map[string]usersys.DirectoryGroupMember{}
	byGroup := make(map[string][]usersys.DirectoryGroupMember)
	put := func(index map[string]usersys.DirectoryGroupMember, key string, member usersys.DirectoryGroupMember) {
		if _, exists := index[key]; exists {
			index[key] = usersys.DirectoryGroupMember{}
		} else {
			index[key] = member
		}
	}
	for _, person := range people {
		name, dn := singleDirectoryValue(person["uid"]), singleDirectoryValue(person["dn"])
		id := usersys.NormalizeDirectoryID(singleDirectoryValue(person["entryuuid"]))
		if name == "" || dn == "" {
			continue
		}
		member := usersys.DirectoryGroupMember{Name: name, ID: id}
		put(byDN, strings.ToLower(dn), member)
		put(byName, strings.ToLower(name), member)
		for _, groupDN := range person["memberof"] {
			key := strings.ToLower(groupDN)
			byGroup[key] = append(byGroup[key], member)
		}
	}
	groups := make([]usersys.DirectoryGroupSnapshot, 0, len(rows))
	for i, row := range rows {
		rawDN := singleDirectoryValue(row["dn"])
		dn := strings.ToLower(rawDN)
		group := usersys.DirectoryGroupSnapshot{Source: source, Name: ldapGroupDisplayName(rawDN, row["cn"]),
			ID:      usersys.NormalizeDirectoryID(singleDirectoryValue(row["entryuuid"])),
			Members: make([]usersys.DirectoryGroupMember, 0)}
		switch {
		case dn == "":
			return nil, fmt.Errorf("第 %d 条 LDAP 组记录缺少唯一 DN，组同步未写入", i+1)
		case group.Name == "":
			return nil, fmt.Errorf("第 %d 条 LDAP 组记录缺少 cn，组同步未写入", i+1)
		case group.ID == "":
			return nil, fmt.Errorf("第 %d 条 LDAP 组记录缺少有效 entryUUID，组同步未写入", i+1)
		}
		members := map[string]usersys.DirectoryGroupMember{}
		add := func(member usersys.DirectoryGroupMember) {
			if member.Name != "" && byName[strings.ToLower(member.Name)] == member {
				members[member.Name] = member
			}
		}
		for _, attr := range []string{"member", "uniquemember"} {
			for _, memberDN := range row[attr] {
				add(byDN[strings.ToLower(memberDN)])
			}
		}
		for _, uid := range row["memberuid"] {
			add(byName[strings.ToLower(uid)])
		}
		for _, member := range byGroup[dn] {
			add(member)
		}
		for _, member := range members {
			group.Members = append(group.Members, member)
		}
		slices.SortFunc(group.Members, func(a, b usersys.DirectoryGroupMember) int { return strings.Compare(a.Name, b.Name) })
		groups = append(groups, group)
	}
	return groups, nil
}

// LDAP permits aliases in cn. Prefer the name in the entry's RDN and use a
// deterministic alias when the DN uses a different naming attribute.
func ldapGroupDisplayName(dn string, values []string) string {
	escapedRDN := strings.NewReplacer(`\`, `\\`, ",", `\,`, "+", `\+`, "=", `\=`, `"`, `\"`)
	var first string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		prefix := "cn=" + escapedRDN.Replace(value)
		if len(dn) >= len(prefix) && strings.EqualFold(dn[:len(prefix)], prefix) &&
			(len(dn) == len(prefix) || strings.ContainsRune(",+", rune(dn[len(prefix)]))) {
			return value
		}
		if first == "" || value < first {
			first = value
		}
	}
	return first
}

func singleDirectoryValue(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	return ""
}

func syncDirectoryGroups(groups []usersys.DirectoryGroupSnapshot, local []*repository.Object, provider, source string,
	save func(*repository.Object) (string, error)) (directorySyncResult, error) {
	result := directorySyncResult{Fetched: len(groups), Skipped: []directorySyncIssue{}}
	seen := make(map[string]bool, len(groups))
	for _, group := range groups {
		if group.Source != source || usersys.NormalizeDirectoryID(group.ID) != group.ID || group.ID == "" ||
			strings.TrimSpace(group.Name) == "" || seen[group.ID] {
			return result, fmt.Errorf("身份源返回缺失或重复的组标识，组同步未写入")
		}
		seen[group.ID] = true
	}

	byName := make(map[string]bool, len(local))
	owned := make(map[string]*repository.Object)
	missing := make(map[string]usersys.DirectoryGroupSnapshot)
	for _, obj := range local {
		if obj == nil {
			continue
		}
		byName[strings.ToLower(obj.Name)] = true
		var doc struct {
			Spec struct {
				Directory *usersys.DirectoryGroupSnapshot
			}
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil || doc.Spec.Directory == nil || doc.Spec.Directory.Source != source {
			continue
		}
		group := *doc.Spec.Directory
		if owned[group.ID] != nil {
			return result, fmt.Errorf("本地存在重复的目录组绑定，组同步未写入")
		}
		owned[group.ID] = obj
		if !seen[group.ID] && !group.Missing {
			group.Missing = true
			group.Members = []usersys.DirectoryGroupMember{}
			missing[group.ID] = group
		}
	}

	record := func(name, id string, group usersys.DirectoryGroupSnapshot) {
		obj, err := directoryGroupObject(owned[id], name, group)
		if err == nil && obj != nil {
			var action string
			action, err = save(obj)
			if err == nil {
				switch action {
				case "create":
					result.Created++
				case "update":
					result.Updated++
				default:
					result.Unchanged++
				}
				return
			}
		}
		if err != nil {
			result.Skipped = append(result.Skipped, directorySyncIssue{Group: name, Reason: "apply_failed"})
		} else {
			result.Unchanged++
		}
	}
	for id, group := range missing {
		record(owned[id].Name, id, group)
	}
	slices.SortFunc(groups, func(a, b usersys.DirectoryGroupSnapshot) int { return strings.Compare(a.ID, b.ID) })
	for _, group := range groups {
		name := group.Name
		if existing := owned[group.ID]; existing != nil {
			name = existing.Name
		} else {
			if !usersys.AccountName.MatchString(name) || byName[strings.ToLower(name)] {
				name = provider + "-" + group.ID
			}
			key := strings.ToLower(name)
			if byName[key] {
				result.Skipped = append(result.Skipped, directorySyncIssue{Group: group.Name, Reason: "group_name_conflict"})
				continue
			}
			byName[key] = true
		}
		record(name, group.ID, group)
	}
	return result, nil
}

func directoryGroupObject(old *repository.Object, name string, group usersys.DirectoryGroupSnapshot) (*repository.Object, error) {
	if old == nil {
		doc, err := yaml.Marshal(map[string]any{
			schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: schemelib.KindGroup, schemelib.EnvelopeFieldMetadata: map[string]string{"scope": "global", "name": name},
			schemelib.EnvelopeFieldSpec: map[string]any{schemelib.GroupFieldRoles: []string{}, schemelib.GroupFieldDirectory: group},
		})
		return &repository.Object{Kind: schemelib.KindGroup, Scope: "global", Name: name, Content: doc}, err
	}
	var node yaml.Node
	if err := yaml.Unmarshal(old.Content, &node); err != nil || len(node.Content) != 1 {
		return nil, fmt.Errorf("目录组对象无法解析")
	}
	spec, err := tunableEnsureMapping(node.Content[0], "spec")
	if err != nil {
		return nil, err
	}
	field := tunableMappingChild(spec, schemelib.GroupFieldDirectory)
	var current usersys.DirectoryGroupSnapshot
	if field == nil || field.Decode(&current) != nil {
		return nil, fmt.Errorf("目录组对象无法解析")
	}
	if reflect.DeepEqual(current, group) {
		return nil, nil
	}
	if err := field.Encode(group); err != nil {
		return nil, err
	}
	update := *old
	update.Content, err = yaml.Marshal(&node)
	return &update, err
}
