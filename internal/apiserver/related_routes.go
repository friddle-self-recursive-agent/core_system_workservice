// related_routes.go —— 对象「反向关联」只读读面（GET /v1/objects/{kind}/{name}/related）。
//
// 为什么需要它：对象页/任务详情此前只有「正向声明」——读 spec.sourceRef / touches；
// 声明没写就一片空白，而运行、事件、审批、正文引用其实都在库里。这里把「谁引用了它」
// 投影成四组可点数据：
//
//	docs      正文提到该对象键的在册对象（含规模账 scanned/matched——不把没扫到说成没有）
//	runs      以该对象为 involved 的运行（合并内存环 + 持久投影，全量账过滤）
//	events    以该对象为 involved 的事件归档行（最近 30 条）
//	decisions 以该对象为主体的审批判定（approval_log，obj 精确匹配）
//
// 只读、零写路径；对象不存在=404；各 leg 的 face 缺席=该 leg 诚实空
// （带 note 说明缺席原因，而非静默 []）。
package apiserver

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

const (
	relatedDocLimit    = 200 // 文档明细行上限（命中总数另计）
	relatedRunLimit    = 50
	relatedEventLimit  = 30
	relatedDecideLimit = 20
)

// ContentMatcher SQLite 后端的正文检索能力（可选接口；缺席=逐 kind 全扫兜底并如实截断）。
type ContentMatcher interface {
	SearchContent(ctx context.Context, needle string, limit int) ([]*repository.Object, int, int, map[string]int, error)
}

type relatedDocRow struct {
	Kind     string `json:"kind"`
	Scope    string `json:"scope"`
	Name     string `json:"name"`
	RV       int64  `json:"resourceVersion"`
	Mentions int    `json:"mentions"`
}

type relatedDocs struct {
	Scanned   int             `json:"scanned"`   // 分母：参与检索的在册对象数
	Matched   int             `json:"matched"`   // 分子：正文命中总数
	Truncated bool            `json:"truncated"` // 明细行被 limit 截断
	ByKind    map[string]int  `json:"byKind"`
	Items     []relatedDocRow `json:"items"`
	Note      string          `json:"note,omitempty"`
}

type relatedRunRow struct {
	Run       int64  `json:"run"`
	Workflow  string `json:"workflow"`
	Phase     string `json:"phase"`
	Status    string `json:"status"`
	StartedAt string `json:"startedAt,omitempty"`
	EventID   string `json:"eventId,omitempty"`
	DedupKey  string `json:"dedupKey,omitempty"`
}

type relatedRuns struct {
	Total        int             `json:"total"`
	WithWorkflow int             `json:"withWorkflow"` // 真工作流运行（有 workflow 锚）
	EventOnly    int             `json:"eventOnly"`    // 事件受理记录（无 workflow 锚——TaskStateChanged 等）
	Truncated    bool            `json:"truncated"`
	Items        []relatedRunRow `json:"items"`
}

type relatedEventRow struct {
	EventID  string `json:"eventId"`
	Type     string `json:"type"`
	Level    string `json:"level,omitempty"`
	Ts       string `json:"ts,omitempty"`
	DedupKey string `json:"dedupKey,omitempty"`
}

type relatedEvents struct {
	Total     int               `json:"total"`
	Truncated bool              `json:"truncated"`
	Items     []relatedEventRow `json:"items"`
	Note      string            `json:"note,omitempty"`
}

type relatedDecisionRow struct {
	ApprovalID string `json:"approvalId"`
	Obj        string `json:"obj"`
	Decision   string `json:"decision"`
	JudgedBy   string `json:"judgedBy,omitempty"`
	RV         int64  `json:"rv"`
	Ts         string `json:"ts,omitempty"`
	ReasonRef  string `json:"reasonRef,omitempty"`
}

type relatedDecisions struct {
	Total     int                  `json:"total"`
	Truncated bool                 `json:"truncated"`
	Items     []relatedDecisionRow `json:"items"`
	Note      string               `json:"note,omitempty"`
}

type relatedPayload struct {
	Key       string           `json:"key"`
	Declared  []W7Ref          `json:"declared"`
	Docs      relatedDocs      `json:"docs"`
	Runs      relatedRuns      `json:"runs"`
	Events    relatedEvents    `json:"events"`
	Decisions relatedDecisions `json:"decisions"`
}

// registerRelatedRoutes 反向关联读面接线（server.go 一行）。
func registerRelatedRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/objects/{kind}/{name}/related", func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.objects == nil || d.sch == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象库未装配（反向关联缺权威来源）"})
			return
		}
		kind, name := r.PathValue("kind"), r.PathValue("name")
		if !visibility(r.Context()).visible(kind, r.URL.Query().Get("scope"), name) {
			http.NotFound(w, r)
			return
		}
		scope := r.URL.Query().Get("scope")
		if scope == "" {
			scope = "global"
		}
		if _, err := d.sch.Lookup(kind); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		o, err := d.objects.Get(ctx, kind, scope, name)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		key := kind + "/" + scope + "/" + name
		out := relatedPayload{
			Key:      key,
			Declared: w7refParseRefs(o.Content),
		}
		// The three stores are independent. Keep the event and approval reads
		// together since they can share a single ops log connection.
		var wg sync.WaitGroup
		wg.Go(func() { out.Runs = relatedRunsFor(d, key) })
		wg.Go(func() {
			out.Events = relatedEventsFor(d, key)
			out.Decisions = relatedDecisionsFor(d, key)
		})
		out.Docs = relatedDocsFor(ctx, d, key, kind, scope, name)
		wg.Wait()
		writeJSON(w, http.StatusOK, out)
	})
}

// relatedDocsFor 文档 leg：正文提到对象键的在册对象（排除自身）。
func relatedDocsFor(ctx context.Context, d *deps, key, selfKind, selfScope, selfName string) relatedDocs {
	out := relatedDocs{ByKind: map[string]int{}, Items: []relatedDocRow{}}
	var rows []*repository.Object
	scanned, matched := 0, 0
	if m, ok := d.objects.(ContentMatcher); ok {
		rs, sc, mt, kinds, err := m.SearchContent(ctx, key, relatedDocLimit+1) // +1 判截断
		if err != nil {
			out.Note = "正文检索失败：" + err.Error()
			return out
		}
		rows, scanned, matched = rs, sc, mt
		for k, n := range kinds {
			out.ByKind[k] = n
		}
	} else {
		// 兜底：逐 kind 全扫（有界 3000 份；超出=truncated 如实标注）。
		const cap = 3000
		for _, k := range d.sch.ListKinds() {
			objs, err := d.objects.List(ctx, k.Name, "")
			if err != nil {
				continue
			}
			for _, o := range objs {
				if scanned >= cap {
					break
				}
				scanned++
				if strings.Contains(string(o.Content), key) {
					matched++
					if len(rows) < relatedDocLimit+1 {
						rows = append(rows, o)
					}
				}
			}
		}
		if scanned >= cap {
			out.Note = "对象数超过兜底扫描上限（3000）——命中数只统计已扫部分"
		}
	}
	for _, o := range visibility(ctx).filter(rows) {
		if o.Kind == selfKind && o.Scope == selfScope && o.Name == selfName {
			continue // 自己不算「引用自己」
		}
		mentions := strings.Count(string(o.Content), key)
		out.Items = append(out.Items, relatedDocRow{Kind: o.Kind, Scope: o.Scope, Name: o.Name, RV: o.ResourceVersion, Mentions: mentions})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		return a.Name < b.Name
	})
	if len(out.Items) > relatedDocLimit {
		out.Items = out.Items[:relatedDocLimit]
	}
	out.Truncated = len(rows) > relatedDocLimit
	out.Scanned, out.Matched = scanned, matched
	if len(out.ByKind) == 0 { // 兜底后端：用全部命中（非截断明细）分类
		for _, o := range rows {
			if o == nil {
				continue
			}
			out.ByKind[o.Kind]++
		}
	}
	return out
}

// Limit storage reads to candidate references. Exact matching still happens
// after merging the hot rows, which take precedence over their persisted copies.
type relatedRunStore struct {
	query RunQueryStore
	key   string
}

func (s relatedRunStore) ListRuns(limit int, since int64) ([]runtimestore.RunRow, error) {
	return s.query.ListRunsQuery(runtimestore.RunQuery{Involved: s.key, Since: since, Limit: limit, Slim: true})
}

// relatedRunsFor 运行 leg：involved 精确等于对象键（内存环 ∪ 持久投影，全量过滤后取最近 N）。
func relatedRunsFor(d *deps, key string) relatedRuns {
	out := relatedRuns{Items: []relatedRunRow{}}
	if d.runs == nil {
		return out
	}
	var store RunRecordStore
	if d.o != nil {
		store = d.o.runStore
	}
	if q, ok := store.(RunQueryStore); ok {
		store = relatedRunStore{q, key}
	}
	st := mergedRunState(d.runs, store)
	type hit struct {
		row relatedRunRow
		seq int64
	}
	var hits []hit
	for _, rr := range st.Runs {
		if strings.TrimSpace(rr.Involved) != key {
			continue
		}
		row := relatedRunRow{
			Run: rr.Run, Workflow: rr.Workflow, Phase: rr.Phase, Status: rr.Status,
			EventID: rr.EventID, DedupKey: rr.DedupKey,
		}
		if !rr.StartedAt.IsZero() {
			row.StartedAt = rr.StartedAt.UTC().Format(time.RFC3339Nano)
		}
		hits = append(hits, hit{row: row, seq: rr.Run})
	}
	out.Total = len(hits)
	// 工作流运行优先于「事件受理记录」：两者都是 run，但只有前者有 workflow/相位可看；
	// 混排会让页面第一屏全是「未知相位」的噪声（2026-12-04 实测 821 条里 43 条有 workflow）。
	sort.Slice(hits, func(i, j int) bool {
		ai, aj := hits[i].row.Workflow == "", hits[j].row.Workflow == ""
		if ai != aj {
			return !ai // 有 workflow 的排前面
		}
		return hits[i].seq > hits[j].seq
	})
	for _, h := range hits {
		if h.row.Workflow != "" {
			out.WithWorkflow++
		} else {
			out.EventOnly++
		}
	}
	for i, h := range hits {
		if i >= relatedRunLimit {
			out.Truncated = true
			break
		}
		out.Items = append(out.Items, h.row)
	}
	return out
}

// relatedEventsFor 事件 leg：involved 精确匹配的归档行（最近 N 条）。
func relatedEventsFor(d *deps, key string) relatedEvents {
	out := relatedEvents{Items: []relatedEventRow{}}
	var el EventLogFace
	if d.o != nil {
		el = d.o.eventLog
	}
	if el == nil {
		out.Note = "事件归档面未接线（event_log 缺席）"
		return out
	}
	rows, err := el.QueryEvents(opslog.EventQuery{Involved: key, Limit: relatedEventLimit})
	if err != nil {
		out.Note = "事件归档读取失败：" + err.Error()
		return out
	}
	out.Total = len(rows)
	out.Truncated = len(rows) >= relatedEventLimit
	for _, e := range rows {
		out.Items = append(out.Items, relatedEventRow{
			EventID: e.EventID, Type: e.Type, Level: e.Severity,
			Ts: e.Ts.UTC().Format(time.RFC3339Nano), DedupKey: e.DedupKey,
		})
	}
	return out
}

// relatedDecisionsFor 决策 leg：以该对象为主体的审批判定（approval_log obj 精确匹配）。
func relatedDecisionsFor(d *deps, key string) relatedDecisions {
	out := relatedDecisions{Items: []relatedDecisionRow{}}
	var al ApprovalLogFace
	if d.o != nil {
		al = d.o.approval
	}
	if al == nil {
		out.Note = "审批账面未接线（approval_log 缺席）"
		return out
	}
	rows, err := al.QueryApprovals(opslog.ApprovalQuery{Obj: key, Limit: relatedDecideLimit})
	if err != nil {
		out.Note = "审批账面读取失败：" + err.Error()
		return out
	}
	out.Total = len(rows)
	out.Truncated = len(rows) >= relatedDecideLimit
	for _, a := range rows {
		out.Items = append(out.Items, relatedDecisionRow{
			ApprovalID: a.ApprovalID, Obj: a.Obj, Decision: a.Decision, JudgedBy: a.JudgedBy,
			RV: a.ResourceVersion, Ts: a.Ts.UTC().Format(time.RFC3339Nano), ReasonRef: a.ReasonRef,
		})
	}
	return out
}
