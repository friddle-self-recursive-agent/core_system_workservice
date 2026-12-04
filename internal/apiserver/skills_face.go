// skills_face.go —— 控制台 global Skill 面（issue #261）。
//
// 用户裁决（2026-12-02）：`#/network` 位置要的是 Skill 面——对话式沉淀 skill、
// global skill 清单/启停；镜像源退到 Provider 面。本面只读写全局技能目录
// （SKILL.md），**不执行技能**：dry-run 只投影步骤；启停立即反映到 agent ContextPack
// 的注入段（skill.FileStore.PromptSection）。
//
// 词形：
//
//	GET  /v1/skills                       清单（不含正文）
//	GET  /v1/skills/{name}                单条（含 SKILL.md 原文）
//	POST /v1/skills/draft                 自然语言需求 → SKILL.md 草稿（不落盘）
//	POST /v1/skills                       落盘（写面：--allow-apply + global/write 权限）
//	POST /v1/skills/{name}/toggle         启停（同上写门）
//	POST /v1/skills/{name}/dry-run        试跑投影（只读，不执行）
package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
)

// SkillFace 全局技能目录口面（skill.FileStore 满足；nil=目录未接线 503）。
type SkillFace interface {
	List() ([]skill.Entry, error)
	Get(name string) (*skill.Entry, error)
	Save(e skill.Entry) (*skill.Entry, error)
	SetEnabled(name string, enabled bool) (*skill.Entry, error)
	DryRun(name string) (*skill.DryRun, error)
	Draft(name, requirement string) skill.Entry
}

// WithSkills 注入全局技能目录（--skills-dir 装配；nil=面缺席——控制台显示「技能目录未接线」）。
func WithSkills(f SkillFace) Option {
	return func(o *options) { o.skills = f }
}

type skillSaveBody struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	When        string          `json:"when"`
	Body        string          `json:"body"`
	Source      string          `json:"source"`
	Enabled     bool            `json:"enabled"`
	Subject     *subjectRequest `json:"subject"`
}

type skillToggleBody struct {
	Enabled bool            `json:"enabled"`
	Subject *subjectRequest `json:"subject"`
}

type skillDraftBody struct {
	Name        string `json:"name"`
	Requirement string `json:"requirement"`
}

func registerSkillRoutes(d *deps, mux *http.ServeMux) {
	store := d.o.skills
	needStore := func(w http.ResponseWriter) bool {
		if store == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "技能目录未接线（cored 缺 --skills-dir / CORE_SYSTEM_SKILLS）",
			})
			return false
		}
		return true
	}
	// 写面闸：与控制台其它写面同门（--allow-apply）+ global/write 权限判定（fail-closed）。
	allowWrite := func(w http.ResponseWriter, r *http.Request, sub *subjectRequest) bool {
		if d.applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
				"error": "技能写面未开启（cored 缺 --allow-apply；缺省只读）",
			})
			return false
		}
		sys := d.o.perm
		if sys == nil {
			sys = &permission.System{}
		}
		subject := subjectFrom(r, sub)
		if err := sys.Check(*subject, "global", "write", permission.ByRole); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "技能写面被权限判定拒绝: " + err.Error()})
			return false
		}
		return true
	}

	mux.HandleFunc("GET /v1/skills", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		rows, err := store.List()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		// ?provider=<name>：Provider 面「这个能力沉淀了哪些技能」的读面（provider.md 规则 8）。
		// 空=全量清单（控制台 Skill 页）。过滤只按 Provider 名，不按 op——Provider 面要看见
		// 它名下全部缓存（含已失效的，附 stale 因由）。
		provider := strings.TrimSpace(r.URL.Query().Get("provider"))
		items := make([]map[string]any, 0, len(rows))
		for _, e := range rows {
			if provider != "" && !strings.EqualFold(e.Provider, provider) {
				continue
			}
			items = append(items, skillMeta(e))
		}
		out := map[string]any{"count": len(items), "items": items}
		if provider != "" {
			out["provider"] = provider
		}
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("GET /v1/skills/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		e, err := store.Get(r.PathValue("name"))
		if err != nil {
			writeSkillErr(w, err)
			return
		}
		out := skillMeta(*e)
		out["body"] = e.Body
		out["content"] = skill.RenderEntry(*e)
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("POST /v1/skills/draft", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		var body skillDraftBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		e := store.Draft(strings.TrimSpace(body.Name), body.Requirement)
		writeJSON(w, http.StatusOK, map[string]any{
			"name": e.Name, "description": e.Description, "when": e.When,
			"source": e.Source, "enabled": e.Enabled, "body": e.Body,
			"content": skill.RenderEntry(e),
			"note":    "草稿骨架——补全步骤后再保存；保存后按启停参与 agent ContextPack 注入。",
		})
	})

	mux.HandleFunc("POST /v1/skills", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		var body skillSaveBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		if !allowWrite(w, r, body.Subject) {
			return
		}
		e, err := store.Save(skill.Entry{
			Name: body.Name, Description: body.Description, When: body.When,
			Body: body.Body, Source: body.Source, Enabled: body.Enabled,
		})
		if err != nil {
			writeSkillErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "skill": skillMeta(*e)})
	})

	mux.HandleFunc("POST /v1/skills/{name}/toggle", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		var body skillToggleBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		if !allowWrite(w, r, body.Subject) {
			return
		}
		e, err := store.SetEnabled(r.PathValue("name"), body.Enabled)
		if err != nil {
			writeSkillErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "skill": skillMeta(*e)})
	})

	mux.HandleFunc("POST /v1/skills/{name}/dry-run", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		out, err := store.DryRun(r.PathValue("name"))
		if err != nil {
			writeSkillErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})

	// T-ENG-01 Provider-scoped 技能缓存只读面（provider.md 规则 8 的读半边，console
	// Provider 页后续消费）：GET /v1/providers/{name}/skills——从沉淀库（skill_deposit）
	// 列该 Provider 名下缓存条目（含已失效的，附 stale 因由）。ReadOnly：零写路径。
	mux.HandleFunc("GET /v1/providers/{name}/skills", func(w http.ResponseWriter, r *http.Request) {
		if !needStore(w) {
			return
		}
		dep, ok := store.(interface {
			ProviderSkills(string) ([]skill.Entry, error)
		})
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "技能沉淀库未接线（无 Provider 缓存读面——skill_deposit 缺席）"})
			return
		}
		rows, err := dep.ProviderSkills(r.PathValue("name"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, e := range rows {
			items = append(items, skillMeta(e))
		}
		writeJSON(w, http.StatusOK, map[string]any{"count": len(items), "provider": r.PathValue("name"), "items": items})
	})
}

func skillMeta(e skill.Entry) map[string]any {
	m := map[string]any{
		"name": e.Name, "description": e.Description, "when": e.When,
		"source": e.Source, "enabled": e.Enabled, "updatedAt": e.UpdatedAt,
		"parseError": e.ParseError,
	}
	if len(e.Tags) > 0 {
		m["tags"] = e.Tags
	}
	// 缓存出处（provider.md 规则 8）：非缓存条目省缺省键——不给人写经验硬贴 Provider 出处。
	if e.Provider != "" {
		m["provider"] = e.Provider
	}
	if e.SourceOps != "" {
		m["sourceOps"] = e.SourceOps
	}
	if e.Origin != "" {
		m["origin"] = e.Origin
	}
	if e.ProviderRv != 0 {
		m["providerRv"] = e.ProviderRv
	}
	if e.CachedAt != "" {
		m["cachedAt"] = e.CachedAt
	}
	if e.Stale {
		m["stale"] = true
		m["staleReason"] = e.StaleReason
		m["staleAt"] = e.StaleAt
	}
	return m
}

func writeSkillErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, skill.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, skill.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}
