package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// All members share the authenticated request, repository and origin. In
// particular, a member cannot supply its own subject, decision or dry-run flag.
type designBatchFile struct {
	Path    string  `json:"path"`
	Base    *string `json:"baseSha"`
	Content string  `json:"content"`
	DraftAt string  `json:"expectedDraftAt,omitempty"`
}
type designBatch struct {
	Repo         string            `json:"repo"`
	SessionID    string            `json:"sessionId"`
	FieldManager string            `json:"fieldManager"`
	ReasonRef    string            `json:"reasonRef"`
	Files        []designBatchFile `json:"files"`
}

func designBatchHandler(apply func(*http.Request, designApplyRequest) (int, map[string]any), logApproval func(opslog.ApprovalLog), batchPlanners ...func(context.Context, []eventbus.Event) []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			designBatch
			DryRun   bool   `json:"dryRun"`
			Decision string `json:"decision"`
			Review   string `json:"review"`
		}
		rules := scheme.LifecycleRuleset().DocumentApproval
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF || req.Repo == "" ||
			len(req.Files) == 0 || len(req.Files) > rules.MaxFiles || (req.FieldManager != "console:doc-chat" && req.FieldManager != "console:approve") {
			writeJSON(w, 400, map[string]any{"error": fmt.Sprintf("请提交同一仓库的 1 至 %d 份文档", rules.MaxFiles)})
			return
		}
		seen := map[string]bool{}
		for _, f := range req.Files {
			if seen[f.Path] || f.Path == "" || f.Base == nil || strings.TrimSpace(f.Content) == "" || (req.FieldManager == "console:approve" && f.DraftAt == "") {
				writeJSON(w, 400, map[string]any{"error": "文件重复或缺少正文、基线或草稿版本", "path": f.Path})
				return
			}
			seen[f.Path] = true
		}
		// The review identifies exactly what was previewed. It is never a grant:
		// the authenticated write checks still run on the final request.
		manifest, _ := json.Marshal([]any{subjectFrom(r, nil).ID(), req.designBatch})
		review := fmt.Sprintf("%x", sha256.Sum256(manifest))
		if !req.DryRun && (rules.Unit != "batch" || rules.Decision != "allow" || req.Decision != rules.Decision || req.Review != review) {
			writeJSON(w, 409, map[string]any{"error": "请重新核对并允许当前这一批文件"})
			return
		}
		results := make([]map[string]any, 0, len(req.Files))
		reason := "changeset/" + review + " allow " + req.ReasonRef
		// All members share one deferred-planning context: individual events
		// still update indexes/audit, and one coalesced plan input is emitted
		// after the full batch succeeds (or after a partial failure).
		r = r.WithContext(withDesignBatch(r.Context()))
		batchState := designBatchOf(r.Context())
		var changePlans []string
		finalize := func() []string {
			if batchState == nil || len(batchState.Events) == 0 || len(batchPlanners) == 0 || batchPlanners[0] == nil {
				return nil
			}
			changePlans = batchPlanners[0](r.Context(), batchState.Events)
			return changePlans
		}
		for _, dry := range []bool{true, false} {
			if !dry && req.DryRun {
				break
			}
			if !dry && logApproval != nil {
				// A single decision for this exact set. Individual Apply receipts
				// below remain the authority for which files actually committed.
				paths := make([]string, len(req.Files))
				for i, file := range req.Files {
					paths[i] = file.Path
				}
				note, _ := json.Marshal(map[string]any{"files": paths, "reason": req.ReasonRef})
				logApproval(opslog.ApprovalLog{Ts: time.Now(), ApprovalID: "changeset/" + review,
					Obj: "DesignDocBatch/" + req.Repo + "/" + review, Decision: "granted",
					JudgedBy: subjectFrom(r, nil).ID(), FieldManager: req.FieldManager, ReasonRef: string(note)})
			}
			for _, f := range req.Files {
				if r.Context().Err() != nil {
					return
				}
				single := designApplyRequest{Repo: req.Repo, Path: f.Path, BaseSha: *f.Base, FieldManager: req.FieldManager,
					ReasonRef: reason, SessionID: req.SessionID, DesignConfirmed: !dry, DryRun: dry}
				if f.DraftAt != "" {
					single.FromDraft = true
					single.ExpectedDraftAt = f.DraftAt
					single.ExpectedDraft = f.Content
				} else {
					single.Content = f.Content
				}
				status, out := apply(r, single)
				if status != http.StatusOK {
					if !dry {
						finalize()
						if len(changePlans) > 0 {
							out["changePlans"] = changePlans
						}
					}
					out["path"], out["results"], out["preflight"] = f.Path, results, dry
					writeJSON(w, status, out)
					return
				}
				if !dry {
					out["path"] = f.Path
					results = append(results, out)
				}
			}
		}
		if !req.DryRun {
			finalize()
		}
		resp := map[string]any{"review": review, "dryRun": req.DryRun, "decision": req.Decision, "results": results}
		if len(changePlans) > 0 {
			resp["changePlans"] = changePlans
			resp["changePlan"] = changePlans[0]
		}
		writeJSON(w, 200, resp)
	}
}
