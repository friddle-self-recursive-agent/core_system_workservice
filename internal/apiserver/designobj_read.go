// designobj_read.go —— 设计仓 Doc 对象读取面（issue #388）：console/RAG 锚形态
// `Doc/design/<repo>/<path>`（contextidx.DesignDocScope 索引形态；兼容 `design:<repo>`
// 与 `rule:rule_doc.md` 冒号形态）不在 docs DB 主表——读到 /v1/objects 时按 repo/path
// 路由到 docrepo 读面（与 #350 写面同源，git HEAD 权威），不是 404/502 死链。
//
// 失败一律显式 404 + 环节归因（读面未装配 / 仓未注册 / HEAD 无文件 / 路径越权），
// 不裸 502；原始 git/DB 错误只落服务端日志（error_sanitize 同纪律），不回传内部路径。
package apiserver

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// designObjScopePrefix 设计仓 Doc 的 scope 形态（权威=contextidx.DesignDocScope）；
// designObjScopeColon 兼容 issue #388 报告里的 `design:<repo>` 冒号形态。
const (
	designObjScopePrefix = "design/"
	designObjScopeColon  = "design:"
)

// designObjKey 设计仓 Doc 对象键 → (repo, path)。非设计形态/越界形态一律 ok=false，
// 交回普通对象读面（workservice 仓与 docs DB 文档零翻转）。
// 双层解码已由 net/http 完成：%2F → "/"（URL 段整段编码），%3A → ":"（冒号形态）；
// 这里只做形态归一（":" / "\" → "/"）——不再二次 decodeURIComponent（防双解码穿越）。
func designObjKey(kind, scope, name string) (repo, path string, ok bool) {
	if kind != schemelib.KindDoc && kind != "DesignDoc" {
		return "", "", false
	}
	switch {
	case strings.HasPrefix(scope, designObjScopePrefix):
		repo = strings.TrimPrefix(scope, designObjScopePrefix)
	case strings.HasPrefix(scope, designObjScopeColon):
		repo = strings.TrimPrefix(scope, designObjScopeColon)
	default:
		return "", "", false
	}
	repo = strings.TrimSpace(repo)
	if repo == "" || strings.ContainsAny(repo, "/:\\") || strings.Contains(repo, "..") {
		return "", "", false
	}
	path = strings.TrimSpace(name)
	path = strings.ReplaceAll(path, ":", "/") // 冒号形态 rule:rule_doc.md → 仓内路径
	path = strings.ReplaceAll(path, "\\", "/")
	path = strings.TrimPrefix(path, "/")
	if path == "" || strings.HasSuffix(path, "/") || strings.Contains(path, "..") ||
		!strings.HasSuffix(strings.ToLower(path), ".md") {
		return "", "", false // 设计仓读面只收 .md（与 docrepo 白名单同口径）
	}
	return repo, path, true
}

// readDesignObject 设计仓 Doc 单取：docrepo 读面（git HEAD）→ 对象读面同构投影。
// resourceVersion=0 诚实标注「设计文档无对象版本账」（权威锚=sha/HEAD，非 rv）；
// source=design-repo 让前端/脚本区分它与 docs DB 行。
func readDesignObject(w http.ResponseWriter, dd DesignDocs, kind, scope, name, repo, path string) {
	if dd == nil {
		designObjNotFound(w, kind, scope, name, repo, path, "设计文档读面未装配（cored 缺 --design-repo）")
		return
	}
	d, err := dd.Read(repo, path)
	if err != nil {
		stage := "设计仓 git 读面故障（详见服务端日志）"
		switch {
		case errors.Is(err, docrepo.ErrNoRepo):
			stage = "设计仓未注册（--design-repo 白名单外）"
		case errors.Is(err, docrepo.ErrNotFound):
			stage = "设计仓 HEAD 无此文件"
		case errors.Is(err, docrepo.ErrForbidden):
			stage = "路径越权（只收注册仓的 .md 设计文档）"
		}
		log.Printf("[apiserver] design Doc 读取失败 %s/%s/%s（repo=%s path=%s，环节=%s）: %v",
			kind, scope, name, repo, path, stage, err)
		designObjNotFound(w, kind, scope, name, repo, path, stage)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind": kind, "name": name, "scope": scope, "resourceVersion": 0,
		"content": d.ContentStr,
		"repo":    d.Repo, "path": d.Path, "sha": d.Sha, "bytes": d.Bytes,
		"source": "design-repo", "presentation": "markdown",
	})
}

// designObjNotFound 显式 404 + 环节归因（哪个环节缺席）——不裸 502、。
func designObjNotFound(w http.ResponseWriter, kind, scope, name, repo, path, stage string) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": fmt.Sprintf("Doc/%s/%s：设计仓文档读取失败（环节：%s）——repo=%s path=%s；设计文档不在 docs DB 主表，只走 --design-repo 读面",
			scope, name, stage, repo, path),
		"kind": kind, "scope": scope, "name": name, "repo": repo, "path": path,
		"stage": stage, "source": "design-repo", "presentation": "markdown",
	})
}
