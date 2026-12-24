package apiserver

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type roleBindings struct {
	Roles  []string `json:"roles" yaml:"roles"`
	Groups []string `json:"groups,omitempty" yaml:"groups"`
	RV     int64    `json:"rv" yaml:"-"`
}

func registerUserRoleBindings(d *deps, mux *http.ServeMux) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		if d.objects == nil {
			userWorkbenchError(w, http.StatusServiceUnavailable, "用户对象存储未配置")
			return
		}
		kind, name := r.PathValue("kind"), r.PathValue("name")
		if (kind != schemelib.KindUser && kind != schemelib.KindGroup) || !usersys.AccountName.MatchString(name) {
			userWorkbenchError(w, http.StatusBadRequest, "需要有效的用户或组")
			return
		}
		object, err := d.objects.Get(r.Context(), kind, "global", name)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		var document struct{ Spec roleBindings }
		if err := yaml.Unmarshal(object.Content, &document); err != nil {
			userWorkbenchError(w, http.StatusConflict, "角色绑定声明不可解析")
			return
		}
		if r.Method == http.MethodGet {
			document.Spec.RV = object.ResourceVersion
			writeJSON(w, http.StatusOK, document.Spec)
			return
		}
		if d.applier == nil || !canManageUsers(d.o, r) {
			userWorkbenchError(w, http.StatusForbidden, "需要用户管理权限")
			return
		}
		var requested roleBindings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&requested); err != nil ||
			requested.Roles == nil || (kind == schemelib.KindGroup && len(requested.Groups) != 0) {
			userWorkbenchError(w, http.StatusBadRequest, "角色绑定或成员关系格式无效")
			return
		}
		if requested.RV <= 0 || requested.RV != object.ResourceVersion {
			userWorkbenchError(w, http.StatusConflict, "对象已更新，请重新读取绑定")
			return
		}
		content, err := replaceRoleBindings(object.Content, requested, kind == schemelib.KindUser)
		if err != nil {
			userWorkbenchError(w, http.StatusConflict, "对象结构不支持编辑角色绑定")
			return
		}
		update := *object
		update.Content = content
		result, err := d.applier.Apply(r.Context(), &update, apply.Options{
			FieldManager: "console:user-system-binding", Subject: subjectFrom(r, nil),
		})
		if err != nil {
			writeApplyErr(w, err)
			return
		}
		requested.RV = result.RV
		writeJSON(w, http.StatusOK, requested)
	}
	mux.HandleFunc("GET /v1/user-system/bindings/{kind}/{name}", handle)
	mux.HandleFunc("PUT /v1/user-system/bindings/{kind}/{name}", handle)
}

func replaceRoleBindings(content []byte, requested roleBindings, user bool) ([]byte, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(content, &node); err != nil {
		return nil, err
	}
	if len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("对象根应为映射")
	}
	root := node.Content[0]
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value != "spec" {
			continue
		}
		spec := root.Content[i+1]
		if spec.Kind != yaml.MappingNode {
			return nil, errors.New("spec 应为映射")
		}
		field := schemelib.GroupFieldRoles
		if user {
			field = schemelib.UserFieldRoles
		}
		if err := setRoleReferenceList(spec, field, requested.Roles); err != nil {
			return nil, err
		}
		if user && requested.Groups != nil {
			if err := setRoleReferenceList(spec, schemelib.UserFieldGroups, requested.Groups); err != nil {
				return nil, err
			}
		}
		return yaml.Marshal(&node)
	}
	return nil, errors.New("对象缺少 spec")
}

func setRoleReferenceList(spec *yaml.Node, field string, refs []string) error {
	var list yaml.Node
	if err := list.Encode(refs); err != nil {
		return err
	}
	for i := 0; i < len(spec.Content); i += 2 {
		if spec.Content[i].Value == field {
			old := spec.Content[i+1]
			list.HeadComment, list.LineComment, list.FootComment = old.HeadComment, old.LineComment, old.FootComment
			spec.Content[i+1] = &list
			return nil
		}
	}
	spec.Content = append(spec.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: field}, &list)
	return nil
}
