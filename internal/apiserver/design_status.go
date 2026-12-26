package apiserver

import (
	"context"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
)

// draftInfoOf reads the unique pending draft for a design document. A stale
// (superseded) record is retained for audit but is not an editable candidate.
func draftInfoOf(drafts DraftStaging, repo, path string) (bool, string, string) {
	if drafts == nil {
		return false, "", ""
	}
	kind, scope, name := draftDocKey(repo, path)
	d, err := drafts.Get(kind, scope, name)
	if err != nil || d == nil || d.Stale() {
		return false, "", ""
	}
	return true, d.UpdatedAt.UTC().Format(time.RFC3339Nano), d.BaseSHA
}

// designSnapshotOf projects the unified document version/status model from
// backend state (sidecar + docType + unique draft store).
func designSnapshotOf(drafts DraftStaging, repo, path, docType, sidecar, sha string) docstatus.Snapshot {
	return designSnapshotOfWithEnv(drafts, repo, path, docType, sidecar, sha, nil)
}

func designSnapshotOfWithEnv(drafts DraftStaging, repo, path, docType, sidecar, sha string, environments []string) docstatus.Snapshot {
	has, updatedAt, baseSha := draftInfoOf(drafts, repo, path)
	return docstatus.SnapshotOf(docType, sidecar, sha, has, updatedAt, baseSha, environments...)
}

func designStateKey(repo, path string) string { return repo + "\x00" + path }

// designCatalogStates computes per-file status for catalogue/list responses.
func designCatalogStates(ctx context.Context, docs DesignDocs, drafts DraftStaging, files []docrepo.File) map[string]docstatus.Snapshot {
	out := make(map[string]docstatus.Snapshot, len(files))
	contents := readDesignCatalogContents(ctx, docs, files)
	for _, f := range files {
		desc := contextidx.DescribeRepoDesignDoc(f.Repo, f.Path, contents[f].Body)
		out[designStateKey(f.Repo, f.Path)] = designSnapshotOfWithEnv(drafts, f.Repo, f.Path, desc.DocType, string(contents[f].Sidecar), f.Sha, desc.Environments)
	}
	return out
}
