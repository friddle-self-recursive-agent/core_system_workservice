package apiserver

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type docAlignment struct {
	docalign.Plan
	System   string                       `json:"system"`
	Repo     string                       `json:"repo"`
	Policy   sessionpolicy.DocumentPolicy `json:"policy"`
	Rules    []string                     `json:"rules"`
	Writable bool                         `json:"writable"`
	Digest   string                       `json:"digest"`
}

// This is a read-only plan. Writes (including model suggestions) use the
// existing multi-document editor's dry-run and version-checked Apply routes.
func registerDocAlignment(mux *http.ServeMux, docs DesignDocs, objects ObjectSource, drafts DraftStaging) {
	mux.HandleFunc("GET /v1/design-docs/alignment", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		q := r.URL.Query()
		repo, system := q.Get("repo"), q.Get("system")
		var files []docrepo.File
		var err error
		if docs != nil {
			files, err = docs.List()
		}
		if err != nil {
			writeDesignDocErr(w, err)
			return
		}
		repos := []string{}
		if names, ok := docs.(interface{ Names() []string }); ok {
			repos = names.Names()
		}
		systems := map[string][]string{}
		for _, f := range files {
			if f.Repo == builtinDesignRepo {
				continue
			}
			if !slices.Contains(repos, f.Repo) {
				repos = append(repos, f.Repo)
			}
			parts := strings.SplitN(f.Path, "/", 4)
			if len(parts) == 4 && parts[0] == "systems" && parts[2] == "docs" && docalign.ValidSystem(parts[1]) && !slices.Contains(systems[parts[1]], f.Repo) {
				systems[parts[1]] = append(systems[parts[1]], f.Repo)
			}
		}
		if system == "" && repo == "" {
			parents := map[string]string{}
			if objects != nil {
				rows, err := objects.List(r.Context(), schemelib.KindServiceDesc, "")
				if err != nil && !errors.Is(err, repository.ErrNotRegistered) {
					writeObjErr(w, err)
					return
				}
				for _, o := range rows {
					if docalign.ValidSystem(o.Name) {
						if _, ok := systems[o.Name]; !ok {
							systems[o.Name] = []string{}
						}
						parents[o.Name] = lifecycle.ServiceParent(o.Content)
					}
				}
			}
			sort.Strings(repos)
			writeJSON(w, 200, map[string]any{"repos": repos, "systems": systems, "systemTree": parents})
			return
		}
		if !docalign.ValidSystem(system) {
			writeJSON(w, 400, map[string]string{"error": "请选择有效系统"})
			return
		}
		if repo == builtinDesignRepo || repo != "" && !slices.Contains(repos, repo) {
			writeDesignDocErr(w, docrepo.ErrNoRepo)
			return
		}
		policy, err := sessionpolicy.DocumentRules(r.Context(), objects, system)
		if err != nil {
			writeJSON(w, 422, map[string]string{"error": err.Error()})
			return
		}
		result := docAlignment{System: system, Repo: repo, Policy: policy, Rules: docalign.Rules, Writable: docs != nil && docs.WriteEnabled()}
		if repo == "" || policy.Rule.Enabled != nil && !*policy.Rule.Enabled {
			result.Writable = false
			writeJSON(w, 200, result)
			return
		}
		prefix := "systems/" + system + "/docs/"
		var sources []docalign.Source
		for _, f := range files {
			if f.Repo != repo || !strings.HasPrefix(f.Path, prefix) {
				continue
			}
			if r.Context().Err() != nil {
				return
			}
			// Catalogue bodies are truncated. Read each complete, versioned blob.
			doc, err := docs.Read(repo, f.Path)
			if err != nil {
				writeDesignDocErr(w, err)
				return
			}
			if doc.Sha == "" || doc.Sha != f.Sha || doc.Path != f.Path || doc.Repo != repo {
				writeJSON(w, 409, map[string]string{"error": "文档清单已更新，请重新检查"})
				return
			}
			sidecar := ""
			if side, err := docs.ReadSidecar(repo, f.Path+".metadatainfo"); err == nil && side != nil {
				sidecar = side.ContentStr
			}
			desc := contextidx.DescribeDesignDoc(f.Path, catalogDocBytes(doc))
			snap := designSnapshotOf(drafts, repo, f.Path, desc.DocType, sidecar, doc.Sha)
			sources = append(sources, docalign.Source{Path: f.Path, SHA: doc.Sha, Content: string(catalogDocBytes(doc)), Reference: snap.ReferenceOnly || snap.DocScope == "devops"})
		}
		result.Plan = policy.Rule.DocValidate.Plan(system, sources)
		for _, d := range result.Documents {
			if drafts != nil {
				if has, _, _ := draftInfoOf(drafts, repo, d.Path); has {
					d.Draft = true
				}
			}
			if d.Blocked {
				d.Content = ""
				d.Next = ""
			}
		}
		hash := sha256.New()
		if err := json.NewEncoder(hash).Encode(result); err != nil {
			writeDesignDocErr(w, err)
			return
		}
		result.Digest = fmt.Sprintf("%x", hash.Sum(nil))
		if q.Has("digest") {
			if q.Get("digest") != result.Digest {
				writeJSON(w, 409, map[string]string{"error": "方案、文档或草稿已变化，请重新检查"})
				return
			}
			writeJSON(w, 200, map[string]string{"digest": result.Digest})
			return
		}
		writeJSON(w, 200, result)
	})
}
