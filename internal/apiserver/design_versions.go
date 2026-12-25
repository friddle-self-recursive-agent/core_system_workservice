package apiserver

import (
	"context"
	"net/http"
	"strconv"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

type versionedDesignDocs interface {
	Versions(context.Context, string, string, int, int) ([]docrepo.DocumentVersion, error)
	ReadVersion(string, string, string) (*docrepo.Doc, error)
}

// Keep the apply audit log separate from committed file history. The latter
// includes changes made outside the console and can return actual file text.
func serveDesignVersions(w http.ResponseWriter, r *http.Request, docs DesignDocs) {
	if bundled, ok := docs.(bundledDesignDocs); ok {
		docs = bundled.DesignDocs
	}
	v, ok := docs.(versionedDesignDocs)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "当前文档仓库不支持历史版本"})
		return
	}
	repo, path := r.PathValue("repo"), r.PathValue("path")
	q := r.URL.Query()
	if q.Has("version") {
		d, err := v.ReadVersion(repo, path, q.Get("version"))
		if err != nil {
			writeDesignDocErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sha": d.Sha, "content": d.ContentStr})
		return
	}
	var offset int
	if q.Has("offset") {
		var err error
		offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil || offset < 0 {
			writeDesignDocErr(w, docrepo.ErrInvalid)
			return
		}
	}
	const size = 50
	rows, err := v.Versions(r.Context(), repo, path, offset, size+1)
	if err != nil {
		writeDesignDocErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": rows[:min(size, len(rows))], "hasMore": len(rows) > size})
}

// PreviousDesignDocument uses the same path and pinned revision as Read.
// A changed checkout must never silently supply a different baseline.
func PreviousDesignDocument(ctx context.Context, store DesignDocs, doc *docrepo.Doc) (*docrepo.Doc, error) {
	if doc == nil {
		return nil, docrepo.ErrNotFound
	}
	if b, ok := store.(bundledDesignDocs); ok {
		if doc.Repo == builtinDesignRepo && !b.HasBuiltin(doc.Path) {
			return nil, docrepo.ErrNotFound
		}
		store = b.DesignDocs
	}
	if h, ok := store.(interface {
		Previous(context.Context, *docrepo.Doc) (*docrepo.Doc, error)
	}); ok {
		return h.Previous(ctx, doc)
	}
	if doc.Repo == builtinDesignRepo {
		// Only mounted, versioned builtins have a predecessor. Static files
		// cannot be resolved through the Git history fallback.
		return nil, docrepo.ErrNotFound
	}
	h, ok := store.(versionedDesignDocs)
	if !ok {
		return nil, docrepo.ErrNotFound
	}
	rows, err := h.Versions(ctx, doc.Repo, doc.Path, 0, 2)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 || rows[0].Sha != doc.Sha {
		return nil, docrepo.ErrNotFound
	}
	if len(rows) == 1 {
		return nil, nil
	}
	return h.ReadVersion(doc.Repo, doc.Path, rows[1].Sha)
}
