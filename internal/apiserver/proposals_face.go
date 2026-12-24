// proposals_face.go —— 需求提案读面（v0.51 能力 B——cored-bridge.md §2 `GET /v1/proposals`）：
// 数据源=文档库 Proposal 对象（跨 scope 枚举/单取，零缓存现读——git 后端权威）；列表=瘦身投影
// （rv 降序确定性）；详情=全 spec 投影+原文。派单投影不在本面（详情屏组合 /v1/agents/dispatches
// 的 proposal 过滤行——聚合零 duplication）。只读 GET 恒开（objects 缺席=503 与 objects 面同口径）；
// kind 未注册（旧 scheme）=404 与 scheme 闸门语义一致；非 GET 由方法路由 405/兜底 405=代际判别器。
package apiserver

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// proposalRow 列表瘦身行（详情另取——与 objects 面瘦身同口径）。
type proposalRow struct {
	workFields
	Name            string         `json:"name"`
	Scope           string         `json:"scope"`
	ResourceVersion int64          `json:"resourceVersion"`
	Title           string         `json:"title"`
	Summary         string         `json:"summary"`
	Status          string         `json:"status"`
	Priority        string         `json:"priority"`
	Proposer        string         `json:"proposer"`
	Impact          string         `json:"impact,omitempty"`
	AcceptanceCount int            `json:"acceptanceCount"`
	SubmittedAt     string         `json:"submittedAt,omitempty"`
	ApprovedAt      string         `json:"approvedAt,omitempty"`
	LandedAt        string         `json:"landedAt,omitempty"`
	Landing         map[string]any `json:"landing"`
}

// proposalKind 读面锚（scheme.yaml kind: Proposal——未注册=旧声明面，404）。
const proposalKind = schemelib.KindProposal

// An older proposal may have no source fields. Read a single scoped set
// of creation records, never the most recent editor or approval.
func proposalOrigins(ctx context.Context, log ApplyLogFace, ref string) map[string]opslog.ApplyLog {
	source, ok := log.(interface {
		ProposalOrigins(context.Context, string) (map[string]opslog.ApplyLog, error)
	})
	if !ok {
		return nil
	}
	origins, _ := source.ProposalOrigins(ctx, ref)
	return origins
}

func (w *workFields) createdBy(l opslog.ApplyLog) {
	if l.Obj == "" {
		return
	}
	if run, err := strconv.ParseInt(docrepo.ParseProvenance(l.Provenance).TriggerRun, 10, 64); err == nil && run > 0 {
		w.Source, w.SourceRun, w.SourceSession = "workflow", run, ""
	} else if l.FieldManager == "console:propose:chat:confirm" {
		id, _, ok := strings.Cut(strings.TrimPrefix(l.ReasonRef, "intake:"), ":v")
		if ok && strings.HasPrefix(l.ReasonRef, "intake:") {
			w.Source, w.SourceSession, w.SourceRun = "chat", strings.TrimSuffix(id, "-intake"), 0
		}
	} else if l.FieldManager == "console:proposal" && l.ReasonRef == "manual" {
		w.Source, w.SourceRun, w.SourceSession = "manual", 0, ""
	}
}

func registerProposalRoutes(d *deps, mux *http.ServeMux) {
	objects := d.objects
	proposalReady := func(w http.ResponseWriter) bool {
		if objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象存储未配置（cored 缺 --docs）"})
			return false
		}
		if _, err := d.sch.Lookup(proposalKind); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return false
		}
		return true
	}

	mux.HandleFunc("GET /v1/proposals", func(w http.ResponseWriter, r *http.Request) {
		if !proposalReady(w) {
			return
		}
		ctx := r.Context()
		query := r.URL.Query()
		opts, err := pagination.Parse(query, "proposals")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		status, q := query.Get("status"), query.Get("q")
		objs, err := objects.List(ctx, proposalKind, "")
		if err != nil {
			writeObjErr(w, err)
			return
		}
		origins := proposalOrigins(ctx, d.o.applyLog, "")
		facets := workFacets{}
		rows := make([]proposalRow, 0, len(objs))
		for _, o := range objs {
			if ctx.Err() != nil {
				return
			}
			row := proposalRowOf(o.Name, o.Scope, o.ResourceVersion, o.Content)
			row.createdBy(origins[proposalKind+"/"+row.Scope+"/"+row.Name])
			facets.add(row.Scope, row.workFields)
			if !row.matches(query, row.Scope) || status != "" && row.Status != status {
				continue
			}
			if !pagination.Matches(q, row.Title, row.Name, row.Summary, row.Proposer, row.Scope, row.System, row.Category, strings.Join(row.Tags, " ")) {
				continue
			}
			rows = append(rows, row)
		}
		if !opts.Active {
			sortProposals(rows)
		}
		total := len(rows)
		page, next, more := pagination.Slice(rows, opts, func(row proposalRow) string {
			return pagination.Desc(uint64(row.ResourceVersion)) + "\x00" + row.Name + "\x00" + row.Scope
		})
		if query.Get("history") == "true" {
			enrichProposalHistory(ctx, objects, d.o.approval, page)
		}
		payload := map[string]any{"count": len(page), "proposals": page, "facets": facets}
		opts.Add(payload, page, next, more)
		if opts.Active {
			payload["total"] = total
		}
		writeJSON(w, http.StatusOK, payload)
	})

	mux.HandleFunc("GET /v1/proposals/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !proposalReady(w) {
			return
		}
		ctx := r.Context()
		name, scope := r.PathValue("name"), r.URL.Query().Get("scope")
		o, err := getProposalObject(ctx, objects, name, scope)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		ref := proposalKind + "/" + o.Scope + "/" + o.Name
		detail := proposalDetail(o, proposalOrigins(ctx, d.o.applyLog, ref)[ref])
		if r.URL.Query().Get("history") == "true" {
			rows := []proposalRow{proposalRowOf(o.Name, o.Scope, o.ResourceVersion, o.Content)}
			enrichProposalHistory(ctx, objects, d.o.approval, rows)
			detail["submittedAt"], detail["approvedAt"], detail["landedAt"] = rows[0].SubmittedAt, rows[0].ApprovedAt, rows[0].LandedAt
		}
		writeJSON(w, http.StatusOK, detail)
	})
}

// getProposalObject defaults to a single global lookup. Legacy links with no
// scope can also locate the matching object in another scope.
func getProposalObject(ctx context.Context, objects ObjectSource, name, scope string) (*repository.Object, error) {
	if scope != "" {
		return objects.Get(ctx, proposalKind, scope, name)
	}
	o, err := objects.Get(ctx, proposalKind, "global", name)
	if !errors.Is(err, repository.ErrNotFound) {
		return o, err
	}
	refs, listErr := listMetaOrList(objects, ctx, proposalKind, "")
	if listErr != nil {
		return nil, listErr
	}
	for _, ref := range refs {
		if ref.Name == name && ref.Scope != "global" {
			return objects.Get(ctx, proposalKind, ref.Scope, name)
		}
	}
	return nil, err
}

func landingRow(t, ref string) map[string]any {
	m := map[string]any{"target": t}
	if ref != "" {
		m["ref"] = ref
	}
	return m
}

// sortProposals rv 降序（同 rv 名升序——确定性投影；跨 scope 枚举顺序不稳定面收敛）。
func sortProposals(rows []proposalRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ResourceVersion != rows[j].ResourceVersion {
			return rows[i].ResourceVersion > rows[j].ResourceVersion
		}
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Scope < rows[j].Scope
	})
}

// proposalRowOf 对象 → 瘦身行（解析失败=零值行照出——读面不放大声明形变；详情原文兜底可查）。
func proposalRowOf(name, scope string, rv int64, content []byte) proposalRow {
	meta, _ := workMetadata(proposalKind, scope, content)
	r := proposalRow{workFields: meta, Name: name, Scope: scope, ResourceVersion: rv, Landing: map[string]any{}}
	if spec, ok := proposal.Parse(content); ok {
		r.Title, r.Summary, r.Status = spec.Title, spec.Summary, spec.Status
		r.Priority, r.Proposer = spec.Priority, spec.Proposer
		r.Impact = spec.Impact
		r.SubmittedAt, r.ApprovedAt, r.LandedAt = spec.SubmittedAt, spec.ApprovedAt, spec.LandedAt
		r.AcceptanceCount = len(spec.Acceptance)
		if spec.LandingTarget != "" || spec.LandingRef != "" {
			r.Landing = landingRow(spec.LandingTarget, spec.LandingRef)
		}
	}
	return r
}

type proposalHistorySource interface {
	DocHistoryFace
	RevContentFace
}

func enrichProposalHistory(ctx context.Context, objects ObjectSource, approval ApprovalLogFace, rows []proposalRow) {
	needsApprovalFallback := false
	for i := range rows {
		if ctx.Err() != nil {
			return
		}
		proposalHistory(ctx, objects, &rows[i])
		needsApprovalFallback = needsApprovalFallback || proposalNeedsApprovalTime(rows[i])
	}
	if approval == nil || !needsApprovalFallback || ctx.Err() != nil {
		return
	}
	grants, err := approval.QueryApprovals(opslog.ApprovalQuery{Decision: opslog.DecisionGranted, Limit: 200})
	if err != nil {
		return
	}
	approvedAt := make(map[string]time.Time, len(grants))
	for _, grant := range grants {
		key, ok := strings.CutPrefix(grant.ApprovalID, "proposal:")
		if !ok {
			key, ok = strings.CutPrefix(grant.Obj, proposalKind+"/")
		}
		if ok && grant.Ts.After(approvedAt[key]) {
			approvedAt[key] = grant.Ts
		}
	}
	for i := range rows {
		at := approvedAt[rows[i].Scope+"/"+rows[i].Name]
		if proposalNeedsApprovalTime(rows[i]) && !at.IsZero() {
			rows[i].ApprovedAt = at.UTC().Format(time.RFC3339Nano)
		}
	}
}

func proposalNeedsApprovalTime(row proposalRow) bool {
	return row.ApprovedAt == "" && (row.Status == proposal.StatusApproved || row.Status == proposal.StatusLanded)
}

// proposalHistory enriches only the explicit proposals read face, keeping history
// I/O out of the shared snapshot. Declared timestamps take precedence.
func proposalHistory(ctx context.Context, objects ObjectSource, row *proposalRow) {
	source, ok := objects.(proposalHistorySource)
	if !ok || row.SubmittedAt != "" && row.ApprovedAt != "" && row.LandedAt != "" {
		return
	}
	history, err := source.History(proposalKind, row.Scope, row.Name)
	if err != nil {
		return
	}
	var previous string
	var submitted, approved, landed string
	for i := len(history) - 1; i >= 0; i-- {
		h := history[i]
		if ctx.Err() != nil {
			break
		}
		if h.Rev > row.ResourceVersion || h.AppliedAt.IsZero() {
			continue
		}
		raw, err := source.RevContent(ctx, proposalKind, row.Scope, row.Name, h.Rev)
		if err != nil {
			continue
		}
		spec, ok := proposal.Parse([]byte(raw))
		if !ok || spec.Status == previous {
			continue
		}
		previous = spec.Status
		at := h.AppliedAt.UTC().Format(time.RFC3339Nano)
		switch spec.Status {
		case proposal.StatusSubmitted:
			submitted, approved, landed = at, "", ""
		case proposal.StatusApproved:
			approved, landed = at, ""
		case proposal.StatusLanded:
			landed = at
		}
	}
	if row.SubmittedAt == "" {
		row.SubmittedAt = submitted
	}
	if row.ApprovedAt == "" {
		row.ApprovedAt = approved
	}
	if row.LandedAt == "" {
		row.LandedAt = landed
	}
}

// pickProposal 详情单取（scope 缺省=global 优先→其余首个——与 execution 投影同确定性口径）。
func pickProposal(rows []proposalRow) *proposalRow {
	for i := range rows {
		if rows[i].Scope == "global" {
			return &rows[i]
		}
	}
	if len(rows) > 0 {
		return &rows[0]
	}
	return nil
}

// proposalDetail 单条详情投影（spec 全量+原文——声明演进不破坏查询面；解析失败=空值诚实，
// content 原文兜底可查）。
func proposalDetail(o *repository.Object, origin opslog.ApplyLog) map[string]any {
	spec, ok := proposal.Parse(o.Content)
	acceptance := spec.Acceptance
	if acceptance == nil {
		acceptance = []string{}
	}
	landing := map[string]any{}
	if ok && (spec.LandingTarget != "" || spec.LandingRef != "") {
		landing = landingRow(spec.LandingTarget, spec.LandingRef)
	}
	meta, _ := workMetadata(proposalKind, o.Scope, o.Content)
	meta.createdBy(origin)
	return map[string]any{
		"system": meta.System, "category": meta.Category, "tags": meta.Tags, "source": meta.Source, "sourceRun": meta.SourceRun, "sourceSession": meta.SourceSession,
		"name": o.Name, "scope": o.Scope, "resourceVersion": o.ResourceVersion,
		"title": spec.Title, "summary": spec.Summary, "status": spec.Status,
		"priority": spec.Priority, "proposer": spec.Proposer, "landing": landing,
		schemelib.EnvelopeFieldSpec: map[string]any{
			"title": spec.Title, "summary": spec.Summary, "acceptance": acceptance,
			"impact": spec.Impact, "priority": spec.Priority, "proposer": spec.Proposer,
			"status": spec.Status, "landing": landing,
		},
		"content": string(o.Content),
	}
}
