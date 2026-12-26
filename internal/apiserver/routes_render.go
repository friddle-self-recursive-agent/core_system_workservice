// routes_render.go —— issue #394 产物消费面 adapter 层读面：
//
//	GET /v1/render/adapters                        能力矩阵（kind → adapters → outputs/diff）
//	GET /v1/render/{kind}/{scope}/{name}           统一渲染出口（?format=markdown|html|structured-tree&diff=prev；
//	                                               未注册 kind=400 形态闸；对象缺席/无适配器/格式缺席=404 诚实缺席；
//	                                               非 GET 方法由 ServeMux 405）
//	GET /v1/assets/{path...}                       受控文件服务（--asset-root 白名单 + 路径穿越闸；缺省根
//	                                               /home/friddle/core-ops/page-audit）
//
// auth 口径：纯 GET 读面——与既有 middleware 同口径（读开写锁/全站登录闸自动覆盖，零端点白名单）。
// 渲染注册表缺席装配（objects=nil 或显式注入 nil）时 /v1/render/* 诚实 503。
package apiserver

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/render"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// renderGetter ObjectSource → render.Getter 适配（repo.Object 不携带 labels——labels 由对象原文现读）。
type renderGetter struct{ src ObjectSource }

func (g renderGetter) GetRenderObject(ctx context.Context, kind, scope, name string) (*render.Object, error) {
	o, err := g.src.Get(ctx, kind, scope, name)
	if err != nil {
		return nil, err
	}
	return &render.Object{
		Kind: o.Kind, Scope: o.Scope, Name: o.Name,
		Labels: render.LabelsOf(o.Content), Content: o.Content,
	}, nil
}

func (g renderGetter) ListRenderObjects(ctx context.Context, kind, scope string) ([]*render.Object, error) {
	rows, err := g.src.List(ctx, kind, scope)
	if err != nil {
		return nil, err
	}
	out := make([]*render.Object, 0, len(rows))
	for _, o := range rows {
		if o == nil {
			continue
		}
		out = append(out, &render.Object{
			Kind: o.Kind, Scope: o.Scope, Name: o.Name,
			Labels: render.LabelsOf(o.Content), Content: o.Content,
		})
	}
	return out, nil
}

// defaultRenderRegistry 缺省装配：builtin 三 renderer + ObjectSource 读源（objects=nil=nil 注册表）。
func defaultRenderRegistry(objects ObjectSource) *render.Registry {
	if objects == nil {
		return nil
	}
	reg := render.NewRegistry()
	if err := render.RegisterBuiltin(reg, renderGetter{src: objects}); err != nil {
		return nil
	}
	return reg
}

// registerRenderRoutes 三路由注册（见文件头注；registry 缺席=503 诚实缺席）。
func registerRenderRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/render/adapters", func(w http.ResponseWriter, r *http.Request) {
		reg := d.renderReg
		if reg == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "渲染注册表未装配（对象存储未配置）"})
			return
		}
		mm := reg.Matrix()
		// kind → adapters 投影（["*"]=兜底形态原样透出，前端按最特异分发）。
		byKind := map[string][]string{}
		for _, c := range mm {
			for _, k := range c.Kinds {
				byKind[k] = append(byKind[k], c.Entry)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"adapters": mm,
			"matrix":   byKind,
		})
	})

	mux.HandleFunc("GET /v1/render/{kind}/{scope}/{name}", func(w http.ResponseWriter, r *http.Request) {
		reg := d.renderReg
		if reg == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "渲染注册表未装配（对象存储未配置）"})
			return
		}
		kind, scope, name := r.PathValue("kind"), r.PathValue("scope"), r.PathValue("name")
		// Scheme 形态闸：未注册 kind（含 docType 词表）=400——不发明兜底（issue #394 裁决形态）。
		if d.sch != nil && !d.sch.ReadAdmitted(kind) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "kind 未注册（scheme 形态闸）", "kind": kind})
			return
		}
		q := r.URL.Query()
		format := strings.TrimSpace(q.Get("format"))
		if format == "" {
			format = "markdown"
		}
		diff := strings.TrimSpace(q.Get("diff"))
		if d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象存储未配置（cored 缺 --docs）"})
			return
		}
		// 先取对象（缺席=404 诚实形态，先于适配器判定——对象不存在与适配器缺席分开说）。
		obj, err := d.objects.Get(r.Context(), kind, scope, name)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		labels := render.LabelsOf(obj.Content)
		id, ren, ok := reg.Resolve(kind, labels, format)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "无适配器或格式缺席", "kind": kind, "format": format,
			})
			return
		}
		res, rerr := ren.Render(r.Context(), render.Ref{
			Kind: kind, Scope: obj.Scope, Name: obj.Name, Labels: labels,
		}, format, render.DiffOpts{Diff: diff})
		if rerr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": rerr.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"adapter": id, "kind": kind, "scope": obj.Scope, "name": obj.Name,
			"format": format, "mime": res.Mime,
			"body": string(res.Body), "assets": res.Assets, "diffFrom": res.DiffFrom,
		})
	})

	mux.HandleFunc("GET /v1/assets/", func(w http.ResponseWriter, r *http.Request) {
		// Whitelist roots: explicit deployment roots first, then the configured
		// page-audit evidence directory (or its default temp location) so browser
		// screenshots recorded in VerifyReport/AcceptanceDoc can be opened by the
		// reporting UI.
		roots := append([]string{}, d.o.assetRoots...)
		if len(roots) == 0 {
			roots = []string{render.DefaultAssetRoot}
		}
		evidenceDir := ""
		if d.sch != nil {
			evidenceDir = strings.TrimSpace(d.sch.FacesOver(scheme.FacesConfig{}).PageAuditDir)
		}
		if strings.HasPrefix(evidenceDir, "~") {
			if home, err := os.UserHomeDir(); err == nil {
				evidenceDir = filepath.Join(home, strings.TrimPrefix(evidenceDir, "~"))
			}
		}
		if evidenceDir == "" {
			evidenceDir = filepath.Join(os.TempDir(), "page-audit")
		}
		if filepath.IsAbs(evidenceDir) {
			roots = append(roots, evidenceDir)
		}
		raw := strings.TrimPrefix(r.URL.Path, "/v1/assets/")
		abs, err := render.ResolveAssetPath(roots, raw)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		if d.o.documentMedia != nil && d.o.documentMedia.Contains(abs) {
			http.NotFound(w, r)
			return
		}
		if st, serr := os.Stat(abs); serr != nil || st.IsDir() {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "asset 缺席", "path": raw})
			return
		}
		http.ServeFile(w, r, abs)
	})
}
