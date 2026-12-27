package apiserver

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Provider manual work lets a provider expose a declared manual operation,
// such as opening an interactive terminal to complete Codex login. The
// operation comes from Provider spec.config.manualWork; cored only opens the
// declared surface and never invents commands or credentials.

type providerWorkItem struct {
	ID         string            `yaml:"id" json:"id"`
	Title      string            `yaml:"title" json:"title"`
	Hint       string            `yaml:"hint" json:"hint"`
	Kind       string            `yaml:"kind" json:"kind"`
	Command    []string          `yaml:"command" json:"-"`
	Cwd        string            `yaml:"cwd" json:"-"`
	Env        map[string]string `yaml:"env" json:"-"`
	Cols       int               `yaml:"cols" json:"-"`
	Rows       int               `yaml:"rows" json:"-"`
	AuthSecret string            `yaml:"authSecret" json:"authSecret,omitempty"`
	Provider   string            `yaml:"provider" json:"-"`
}

func providerWorkOf(obj *repository.Object) (string, []providerWorkItem) {
	if obj == nil {
		return "", nil
	}
	spec := scheme.SpecOfYAMLDoc(obj.Content)
	connector, _ := spec[schemelib.ProviderFieldConnector].(string)
	connector = strings.TrimSpace(connector)
	connector = strings.TrimPrefix(connector, "ConnectorOps/global/")
	if strings.ContainsAny(connector, "/\\") {
		connector = ""
	}
	cfg, _ := spec[schemelib.ProviderFieldConfig].(map[string]any)
	if cfg == nil {
		return connector, nil
	}
	raw, ok := cfg["manualWork"]
	if !ok || raw == nil {
		return connector, nil
	}
	b, err := yaml.Marshal(raw)
	if err != nil {
		return connector, nil
	}
	var list []providerWorkItem
	if yaml.Unmarshal(b, &list) != nil {
		return connector, nil
	}
	out := make([]providerWorkItem, 0, len(list))
	for _, it := range list {
		it.ID = strings.TrimSpace(it.ID)
		it.Kind = strings.TrimSpace(it.Kind)
		if it.ID == "" || it.Kind != "terminal" || len(it.Command) == 0 {
			continue
		}
		out = append(out, it)
	}
	return connector, out
}

func providerWorkSecretPresent(d *deps, name string) bool {
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "secret:"))
	if name == "" || d.o == nil || d.o.secrets == nil {
		return false
	}
	sec, ok := d.o.secrets.(interface{ Resolve(string) (string, error) })
	if !ok {
		return false
	}
	v, err := sec.Resolve("secret:" + name)
	return err == nil && strings.TrimSpace(v) != ""
}

func providerWorkKey(providerName, id string) string {
	return "work:" + providerName + ":" + id
}

func providerWorkActiveSurface(d *deps, connector, providerName, id string) *surfaces.Surface {
	if d.o == nil || d.o.surfaceMgr == nil {
		return nil
	}
	key := providerWorkKey(providerName, id)
	var newest *surfaces.Surface
	for _, s := range d.o.surfaceMgr.List(surfaces.ListFilter{Connector: connector}) {
		if s == nil || s.Key != key {
			continue
		}
		switch s.State {
		case surfaces.StateClosed, surfaces.StateExpired, surfaces.StateFailed:
			continue
		}
		if newest == nil || s.CreatedAt.After(newest.CreatedAt) {
			newest = s
		}
	}
	return newest
}

func registerProviderWork(d *deps, mux *http.ServeMux) {
	if d.o == nil {
		return
	}
	mux.HandleFunc("GET /v1/provider-work/{scope}/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if d.objects == nil {
			fail(503, "Provider 服务不可用")
			return
		}
		scope, name := r.PathValue("scope"), r.PathValue("name")
		if scope == "" || name == "" || strings.ContainsAny(scope+name, "/\\\r\n") {
			fail(400, "对象引用无效")
			return
		}
		sub := subjectFrom(r, nil)
		if sub == nil || !authenticatedSubject(r) {
			fail(401, "需要登录")
			return
		}
		manage := d.applier != nil && (&systemLifecycle{deps: d}).admin(r)
		if !manage && (d.o.perm == nil || d.o.perm.Check(*sub, scope, "read", permission.ByRole) != nil) {
			fail(403, "无读取权限")
			return
		}
		ctx := r.Context()
		if manage {
			ctx = repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, action string) bool { return action == "read" })
		}
		obj, err := d.objects.Get(ctx, schemelib.KindProvider, scope, name)
		if err != nil || obj == nil {
			fail(404, "Provider 不可用")
			return
		}
		connector, items := providerWorkOf(obj)
		var auth map[string]any
		work := make([]map[string]any, 0, len(items))
		for _, it := range items {
			row := map[string]any{
				"id": it.ID, "title": it.Title, "hint": it.Hint, "kind": it.Kind,
			}
			if it.AuthSecret != "" {
				present := providerWorkSecretPresent(d, it.AuthSecret)
				row["authSecret"] = it.AuthSecret
				row["authenticated"] = present
				if auth == nil {
					auth = map[string]any{"secret": it.AuthSecret, "present": present}
				}
			}
			if s := providerWorkActiveSurface(d, connector, name, it.ID); s != nil {
				row["surface"] = surfaces.Public(s)
			}
			work = append(work, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": "Provider/" + scope + "/" + name, "connector": connector,
			"canManage": d.applier != nil && manage, "auth": auth, "work": work,
		})
	})

	mux.HandleFunc("POST /v1/provider-work/{scope}/{name}/open", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if d.objects == nil || d.o.surfaceMgr == nil || d.o.surfaceBridge == nil {
			fail(503, "远程界面服务不可用")
			return
		}
		scope, name := r.PathValue("scope"), r.PathValue("name")
		if scope == "" || name == "" || strings.ContainsAny(scope+name, "/\\\r\n") {
			fail(400, "对象引用无效")
			return
		}
		sub := subjectFrom(r, nil)
		if sub == nil || !authenticatedSubject(r) {
			fail(401, "需要登录")
			return
		}
		if d.applier == nil || !(&systemLifecycle{deps: d}).admin(r) {
			fail(403, "需要全局管理权限")
			return
		}
		if strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]) != "application/json" {
			fail(415, "请提交 JSON")
			return
		}
		var req struct {
			ID    string `json:"id"`
			Fresh bool   `json:"fresh"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || strings.TrimSpace(req.ID) == "" {
			fail(400, "请提交要执行的工作 id")
			return
		}
		ctx := repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, action string) bool { return action == "read" })
		obj, err := d.objects.Get(ctx, schemelib.KindProvider, scope, name)
		if err != nil || obj == nil {
			fail(404, "Provider 不可用")
			return
		}
		connector, items := providerWorkOf(obj)
		if connector == "" {
			fail(422, "Provider 未声明可用的 ConnectorOps")
			return
		}
		var item *providerWorkItem
		for i := range items {
			if items[i].ID == req.ID {
				item = &items[i]
				break
			}
		}
		if item == nil {
			fail(404, "该 Provider 未声明这项工作")
			return
		}
		if s := providerWorkActiveSurface(d, connector, name, item.ID); s != nil {
			if !req.Fresh {
				writeJSON(w, http.StatusOK, map[string]any{"surface": surfaces.Public(s), "href": "/?surface=" + s.ID})
				return
			}
			_ = d.o.surfaceMgr.Close(s.ID, "user")
		}
		openReq, err := json.Marshal(map[string]any{
			"command": item.Command, "cwd": item.Cwd, "env": item.Env,
			"cols": item.Cols, "rows": item.Rows,
		})
		if err != nil {
			fail(500, "终端请求编码失败")
			return
		}
		interactive := true
		s, err := d.o.surfaceMgr.Request(r.Context(), surfaces.Request{
			Kind: surfaces.KindTerminal, Adapter: "pty", Title: item.Title, Hint: item.Hint,
			Purpose: surfaces.PurposeAuth, Connector: connector, Provider: item.Provider,
			CreatedBy: "user", Key: providerWorkKey(name, item.ID), Interactive: &interactive,
			UserOnly: true, Persistent: true, Request: openReq,
			Meta: map[string]any{"providerRef": "Provider/" + scope + "/" + name, "workId": item.ID},
		})
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"surface": surfaces.Public(s), "href": "/?surface=" + s.ID})
	})

	// Host-side ingestion of a Codex auth file after the interactive login
	// completes. Only the surface host token is accepted; the stored secret
	// value is never echoed.
	mux.HandleFunc("POST /v1/provider-work/ingest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if !surfaceHostTokenOK(r, d.o.surfaceHostToken) {
			fail(403, "surface host 凭据缺失或不匹配")
			return
		}
		var req struct {
			Provider string `json:"provider"`
			Auth     string `json:"auth"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&req); err != nil {
			fail(400, "请求体不是合法 JSON")
			return
		}
		ref := strings.TrimSpace(req.Provider)
		ref = strings.TrimPrefix(ref, "Provider/")
		parts := strings.Split(ref, "/")
		scope, name := "global", ref
		if len(parts) == 2 {
			scope, name = parts[0], parts[1]
		}
		if scope == "" || name == "" || strings.ContainsAny(scope+name, "/\\\r\n") {
			fail(400, "Provider 引用无效")
			return
		}
		auth := strings.TrimSpace(req.Auth)
		if auth == "" || len(auth) > 64<<10 || !json.Valid([]byte(auth)) {
			fail(400, "登录凭据不是合法 JSON")
			return
		}
		if d.objects == nil || d.o.secrets == nil {
			fail(503, "Provider 或秘密存储不可用")
			return
		}
		obj, err := d.objects.Get(r.Context(), schemelib.KindProvider, scope, name)
		if err != nil || obj == nil {
			fail(404, "Provider 不可用")
			return
		}
		spec := scheme.SpecOfYAMLDoc(obj.Content)
		authSpec, _ := spec[schemelib.ProviderFieldAuth].(map[string]any)
		schemeName, _ := authSpec["scheme"].(string)
		if !strings.HasSuffix(strings.TrimSpace(schemeName), "-auth-file") {
			fail(422, "该 Provider 不接受登录文件")
			return
		}
		secretObj, _ := authSpec["secret"].(map[string]any)
		source, _ := secretObj["source"].(string)
		secretName := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(source), "secret:"))
		if secretName == "" {
			fail(422, "Provider 未声明授权文件 Secret")
			return
		}
		if err := d.o.secrets.Set(secretName, auth); err != nil {
			fail(503, "授权文件保存失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"set": true, "provider": "Provider/" + scope + "/" + name, "secret": secretName,
		})
	})
}
