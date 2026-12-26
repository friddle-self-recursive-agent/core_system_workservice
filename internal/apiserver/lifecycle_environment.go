package apiserver

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// environmentDocs scans design-repository documents for environment metadata
// (including reference/devops-scope docs) and groups them by owning system.
func (l *systemLifecycle) environmentDocs(ctx context.Context) map[string][]lc.EnvironmentDoc {
	out := map[string][]lc.EnvironmentDoc{}
	if l.o == nil || l.o.designDocs == nil {
		return out
	}
	docs := bundledDesignDocs{DesignDocs: l.o.designDocs}
	files, err := docs.List()
	if err != nil || len(files) == 0 {
		return out
	}
	contents := readDesignCatalogContents(ctx, docs, files)
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		row := contents[f]
		desc := contextidx.DescribeRepoDesignDoc(f.Repo, f.Path, row.Body)
		side := ""
		if sideDoc, serr := docs.ReadSidecar(f.Repo, f.Path+".metadatainfo"); serr == nil && sideDoc != nil {
			side = sideDoc.ContentStr
		} else if len(row.Sidecar) > 0 {
			side = string(row.Sidecar)
		}
		meta, _ := repository.ReadSidecarMetadata(side)
		envs := append([]string(nil), desc.Environments...)
		for _, e := range meta.Environments {
			if !containsString(envs, e) {
				envs = append(envs, e)
			}
		}
		docScope := meta.DocScope
		if docScope == "" {
			docScope = desc.DocScope
		}
		if len(envs) == 0 && strings.EqualFold(docScope, "devops") {
			envs = []string{"devops"}
		}
		if len(envs) == 0 {
			continue
		}
		system := strings.TrimSpace(desc.System)
		if system == "" {
			parts := strings.Split(f.Path, "/")
			if len(parts) >= 4 && parts[0] == "systems" && parts[2] == "docs" {
				system = parts[1]
			}
		}
		if system == "" {
			continue
		}
		status := docstatus.Effective(desc.DocType, side)
		out[system] = append(out[system], lc.EnvironmentDoc{
			Ref: "DesignDoc/" + f.Repo + "/" + f.Path, System: system,
			Environments: envs, DocScope: docScope, Status: status,
		})
	}
	return out
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}
