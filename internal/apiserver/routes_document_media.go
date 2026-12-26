package apiserver

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docimport"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docmedia"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

type documentMediaReview interface {
	DocumentMediaApproved(context.Context, string, string) (bool, error)
	ApproveDocumentMedia(context.Context, string, string, string) error
}

func WithDocumentMedia(store *docmedia.Store) Option {
	return func(o *options) { o.documentMedia = store }
}

func withDocumentAccess(d *deps, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authenticatedSubject(r) || d.o.perm == nil {
			next.ServeHTTP(w, r)
			return
		}
		subject := *subjectFrom(r, nil)
		ctx := repository.WithDocumentAccess(r.Context(), subject.ID(), func(scope, action string) bool {
			if scope == "global" {
				// Global runtime evidence (Report/Judge) is not owned by a
				// registered system scope; authorize it through the explicit
				// global permission instead of failing ScopeSystem lookup.
				return d.o.perm.Check(subject, "global", action, permission.ByRole) == nil
			}
			system, ok := d.sch.ScopeSystem(scope)
			if !ok {
				return false
			}
			return d.o.perm.Check(subject, "systems/"+system, action, permission.ByRole) == nil &&
				d.o.perm.Check(subject, scope, action, permission.ByRole) == nil
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func registerDocumentMediaRoutes(d *deps, mux *http.ServeMux) {
	review, ok := d.objects.(documentMediaReview)
	if !ok || d.o.documentMedia == nil {
		return
	}
	lookup := func(r *http.Request) (docmedia.Media, bool) {
		scope, name := r.URL.Query().Get("scope"), r.PathValue("name")
		if !repository.DocumentAllowed(r.Context(), scope, "read") {
			return docmedia.Media{}, false
		}
		var content string
		if raw := r.URL.Query().Get("rv"); raw != "" {
			rv, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || rv <= 0 || d.o.revContent == nil {
				return docmedia.Media{}, false
			}
			content, err = d.o.revContent.RevContent(r.Context(), scheme.DocumentKind, scope, name, rv)
			if err != nil {
				return docmedia.Media{}, false
			}
		} else {
			obj, err := d.objects.Get(r.Context(), scheme.DocumentKind, scope, name)
			if err != nil || obj == nil {
				return docmedia.Media{}, false
			}
			content = string(obj.Content)
		}
		return docimport.MediaRef(content, r.PathValue("media"))
	}
	mux.HandleFunc("GET /v1/objects/Doc/{name}/media/{media}", func(w http.ResponseWriter, r *http.Request) {
		meta, ok := lookup(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		scope := r.URL.Query().Get("scope")
		approved, err := review.DocumentMediaApproved(r.Context(), scope, meta.ID)
		if err != nil || !approved && !(r.URL.Query().Get("review") == "1" &&
			repository.DocumentAllowed(r.Context(), scope, "approve")) {
			http.NotFound(w, r)
			return
		}
		file, err := d.o.documentMedia.Read(scope, meta)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", meta.MIME)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		http.ServeContent(w, r, "", time.Time{}, file)
	})
	if d.applier == nil {
		return
	}
	mux.HandleFunc("POST /v1/objects/Doc/{name}/media/{media}/review", func(w http.ResponseWriter, r *http.Request) {
		meta, ok := lookup(r)
		scope := r.URL.Query().Get("scope")
		if !ok || !repository.DocumentAllowed(r.Context(), scope, "approve") {
			http.NotFound(w, r)
			return
		}
		file, err := d.o.documentMedia.Read(scope, meta)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_ = file.Close()
		if err := review.ApproveDocumentMedia(r.Context(), scope, meta.ID, repository.DocumentActor(r.Context())); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法保存图片审查结果"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
