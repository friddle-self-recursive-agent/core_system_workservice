// w7ref_projection.go —— issue #101 结构化 ref 的只读投影内核（零新写路径）。
//
// 设计口径：不从 scheme.yaml / apply_log / doc_history 增列（文件互斥+零写路径），而是把
// **既有对象 frontmatter + yaml** 中 `metadata.refs`（及 spec.metadata.refs/refs 兜底）
// 投影成规范化 ref，并把 apply_log.reason_ref 与 event_log.involved/dedupKey、
// workflow run.involved 作为同一份索引的三个只读视图：
//
//	doc ──metadata.refs──▶ ref(id 唯一)
//	ref ──byID──▶ docs / applies / events / runs   （issue↔doc↔workflow 双向追溯）
//	apply ──(kind,scope,name,rv,ts)──▶ apply_log 行 + doc_history 对应 rev（SystemChannel 下钻）
//
// 诚实空态：无法解析出规范类型的散装文本不编造 gh issue URL，落 builtin:ref 或干脆缺席；
// id 由既有字段确定性派生（gh URL→gh:owner/repo#num，对象→core:kind/scope/name，
// 其余→类型前缀+摘要哈希），同 id 多来源合并去重，不新增任何数据库/文件写入。
package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// W7Ref 规范化 ref 行（六字段 type/url/id/openType/at/summary/coreRef 齐；source=投影来源）。
type W7Ref struct {
	Type     string `json:"type"`
	URL      string `json:"url,omitempty"`
	ID       string `json:"id"`
	OpenType string `json:"openType"`
	At       string `json:"at,omitempty"`
	Summary  string `json:"summary,omitempty"`
	CoreRef  string `json:"coreRef,omitempty"`
	Source   string `json:"source,omitempty"`
}

// W7RefDocKey 文档三段键（scope 允许多段）。
type W7RefDocKey struct {
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Name  string `json:"name"`
	Key   string `json:"key"`
}

// W7RefApply 一次 apply 的可追溯投影（apply_log 行 + 对象键）。
type W7RefApply struct {
	Obj             string `json:"obj"`
	RV              int64  `json:"rv"`
	Ts              string `json:"ts"`
	Result          string `json:"result"`
	FieldManager    string `json:"fieldManager"`
	Subject         string `json:"subject"`
	ReasonRef       string `json:"reasonRef,omitempty"`
	PolicyDecisions string `json:"policyDecisions,omitempty"`
}

// W7RefEvent / W7RefRun 事件与 run 的关联行（双向追溯的 third leg）。
type W7RefEvent struct {
	EventID  string `json:"eventId"`
	Type     string `json:"type,omitempty"`
	Involved string `json:"involved,omitempty"`
	DedupKey string `json:"dedupKey,omitempty"`
	Ts       string `json:"ts,omitempty"`
}

type W7RefRun struct {
	Workflow string `json:"workflow"`
	Run      int64  `json:"run"`
	Phase    string `json:"phase,omitempty"`
	Status   string `json:"status,omitempty"`
	EventID  string `json:"eventId,omitempty"`
	Involved string `json:"involved,omitempty"`
}

// W7RefEntry 一个 ref id 下的三种投影（同一索引，非三套实现）。
type W7RefEntry struct {
	Ref     W7Ref         `json:"ref"`
	Docs    []W7RefDocKey `json:"docs"`
	Applies []W7RefApply  `json:"applies"`
	Events  []W7RefEvent  `json:"events"`
	Runs    []W7RefRun    `json:"runs"`
}

// W7RefIndex 只读反向索引：ByID=ref 主索引，ByDoc=文档→ref id 清单。
type W7RefIndex struct {
	Count int                    `json:"count"`
	ByID  map[string]*W7RefEntry `json:"byId"`
	ByDoc map[string][]string    `json:"byDoc"`
}

const (
	w7refMaxDocs          = 200 // 有界枚举（与快照/上下文索引同口径，防拖库）
	w7refMaxAppliesPerDoc = 100
	w7refMaxEvents        = 200
	w7refMaxRuns          = 200
)

var (
	w7refGHURLRE = regexp.MustCompile(`(?i)^https?://github\.com/([^/]+)/([^/]+)/issues/(\d+)(?:[/?#].*)?$`)
	w7refGHIDRE  = regexp.MustCompile(`(?i)^gh[:./]([a-z0-9_.-]+)/([a-z0-9_.-]+)#(\d+)$`)
	w7refIssueRE = regexp.MustCompile(`(?i)^(?:gh\.issue|issue)[:/#]?(\d+)$`)
)

func w7refTrim(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func w7refHash(prefix, raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return prefix + hex.EncodeToString(sum[:])[:12]
}

// w7refCanonicalType 规范化形态：自然语言归一到词表，未知形态一律落 builtin:ref（不把
// 「github session」这类散装文本混进 type 字段）。
func w7refCanonicalType(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	k = strings.ReplaceAll(k, "_", "-")
	switch k {
	case "gh.issue", "gh-issue", "github-issue", "github issue", "gh issue", "ghissue", "issue", "issues":
		return "gh.issue"
	case "gh.session", "gh-session", "github-session", "github session", "ghsession", "session":
		return "gh.session"
	case "workflow", "wf", "run":
		return "workflow"
	case "task":
		return "task"
	case "doc", "document":
		return "doc"
	case "lark.doc", "lark-doc", "lark_doc", "larkdoc", "lark":
		return "lark_doc"
	case "url", "link":
		return "url"
	case "builtin", "ref", "builtin:ref":
		return "builtin:ref"
	}
	if strings.HasPrefix(k, "builtin:") && len(k) > len("builtin:") {
		return k
	}
	if strings.HasPrefix(k, "builtin/") && len(k) > len("builtin/") {
		return "builtin:" + strings.TrimPrefix(k, "builtin/")
	}
	if k == "" {
		return ""
	}
	return "builtin:ref"
}

// w7refFromScalar 散装 ref 字符串 → 规范化 ref（URL 只取既有原文，不拼造地址）。
func w7refFromScalar(raw string) W7Ref {
	s := strings.TrimSpace(raw)
	if s == "" {
		return W7Ref{}
	}
	if m := w7refGHURLRE.FindStringSubmatch(s); m != nil {
		return W7Ref{Type: "gh.issue", URL: s, ID: "gh:" + m[1] + "/" + m[2] + "#" + m[3], OpenType: "browser", Source: "scalar"}
	}
	if m := w7refGHIDRE.FindStringSubmatch(s); m != nil {
		return W7Ref{Type: "gh.issue", ID: "gh:" + m[1] + "/" + m[2] + "#" + m[3], OpenType: "console", Source: "scalar"}
	}
	if m := w7refIssueRE.FindStringSubmatch(s); m != nil {
		return W7Ref{Type: "gh.issue", ID: "gh.issue:" + m[1], OpenType: "console", Source: "scalar"}
	}
	low := strings.ToLower(s)
	if strings.Contains(low, "github session") || strings.HasPrefix(low, "gh.session:") {
		return W7Ref{Type: "gh.session", ID: w7refHash("gh.session:", s), OpenType: "console", Source: "scalar"}
	}
	for _, p := range []string{"workflow:", "wf:", "run:", "task:", "doc:"} {
		if strings.HasPrefix(low, p) {
			typ := w7refCanonicalType(strings.TrimSuffix(p, ":"))
			return W7Ref{Type: typ, ID: typ + ":" + strings.TrimSpace(s[len(p):]), OpenType: "console", Source: "scalar"}
		}
	}
	if strings.HasPrefix(low, "core/") || strings.HasPrefix(low, "builtin:") {
		return W7Ref{Type: "builtin:ref", ID: "ref:" + strings.TrimPrefix(s, "builtin:"), OpenType: "builtin:ref", Source: "scalar"}
	}
	return W7Ref{Type: "builtin:ref", ID: w7refHash("ref:", s), Summary: s, OpenType: "builtin:ref", Source: "scalar"}
}

// w7refNormalize 补齐六字段：结构化字段优先，缺席时从 url/id/coreRef 确定性派生。
func w7refNormalize(r W7Ref) W7Ref {
	out := W7Ref{
		Type:     strings.TrimSpace(r.Type),
		URL:      strings.TrimSpace(r.URL),
		ID:       strings.TrimSpace(r.ID),
		OpenType: strings.TrimSpace(r.OpenType),
		At:       w7refTrim(r.At),
		Summary:  strings.TrimSpace(r.Summary),
		CoreRef:  strings.TrimSpace(r.CoreRef),
		Source:   strings.TrimSpace(r.Source),
	}
	if out.Type == "" {
		for _, probe := range []string{out.URL, out.ID, out.CoreRef} {
			if probe != "" && w7refCanonicalType(w7refFromScalar(probe).Type) != "" {
				out.Type = w7refFromScalar(probe).Type
				break
			}
		}
	}
	out.Type = w7refCanonicalType(out.Type)
	if out.Type == "" {
		return W7Ref{}
	}
	if out.ID == "" {
		switch {
		case out.URL != "":
			out.ID = w7refFromScalar(out.URL).ID
		case out.CoreRef != "":
			out.ID = "core:" + out.CoreRef
		case out.Summary != "":
			out.ID = w7refHash(out.Type+":", out.Summary)
		}
	}
	if out.ID == "" {
		out.ID = w7refHash(out.Type+":", out.URL+out.CoreRef+out.Summary)
	}
	if out.OpenType == "" {
		switch {
		case strings.HasPrefix(out.URL, "http://") || strings.HasPrefix(out.URL, "https://"):
			out.OpenType = "browser"
		case strings.HasPrefix(out.Type, "builtin:"):
			out.OpenType = out.Type
		default:
			out.OpenType = "console"
		}
	}
	return out
}

// w7refYAMLMap 从纯 yaml 或 md frontmatter 取根映射（解析失败=诚实空，不猜测）。
func w7refYAMLMap(content []byte) map[string]any {
	s := strings.ReplaceAll(string(content), "\r\n", "\n")
	if strings.HasPrefix(s, "---") {
		if i := strings.Index(s[3:], "\n---"); i >= 0 {
			s = s[3 : 3+i]
		}
	}
	var root map[string]any
	if err := yaml.Unmarshal([]byte(s), &root); err != nil || root == nil {
		return nil
	}
	return root
}

func w7refNested(root map[string]any, path ...string) any {
	cur := any(root)
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

// w7refParseRefs 对象正文 → 规范化 ref 行集（metadata.refs 主路径 + 两处兼容兜底）。
func w7refParseRefs(content []byte) []W7Ref {
	root := w7refYAMLMap(content)
	if root == nil {
		return []W7Ref{}
	}
	var raw any
	for _, path := range [][]string{{"metadata", "refs"}, {"spec", "metadata", "refs"}, {"refs"}} {
		if v := w7refNested(root, path...); v != nil {
			raw = v
			break
		}
	}
	var items []any
	switch x := raw.(type) {
	case []any:
		items = x
	case string, map[string]any:
		items = []any{x}
	default:
		return []W7Ref{}
	}
	out := []W7Ref{}
	seen := map[string]bool{}
	for _, it := range items {
		var r W7Ref
		switch x := it.(type) {
		case string:
			r = w7refFromScalar(x)
		case map[string]any:
			r = W7Ref{
				Type: w7refTrim(x[schemelib.FrontmatterRefFieldType]), URL: w7refTrim(x[schemelib.FrontmatterRefFieldUrl]), ID: w7refTrim(x[schemelib.FrontmatterRefFieldId]),
				OpenType: w7refTrim(x[schemelib.FrontmatterRefFieldOpenType]), At: w7refTrim(x[schemelib.FrontmatterRefFieldAt]),
				Summary: w7refTrim(x[schemelib.FrontmatterRefFieldSummary]), CoreRef: w7refTrim(x[schemelib.FrontmatterRefFieldCoreRef]), Source: "frontmatter",
			}
			if r.Type == "" && r.URL == "" && r.ID == "" && r.Summary == "" {
				continue
			}
		default:
			continue
		}
		n := w7refNormalize(r)
		if n.ID == "" || seen[n.ID] {
			continue
		}
		seen[n.ID] = true
		out = append(out, n)
	}
	return out
}

// w7refRefsOfReason reason_ref 文本 → ref（支持 `;`/`|` 分隔多值；不识别=不编造）。
func w7refRefsOfReason(reason string) []W7Ref {
	if strings.TrimSpace(reason) == "" {
		return []W7Ref{}
	}
	parts := strings.FieldsFunc(reason, func(r rune) bool { return r == ';' || r == '|' || r == '\n' })
	out := []W7Ref{}
	seen := map[string]bool{}
	for _, p := range parts {
		r := w7refNormalize(w7refFromScalar(strings.TrimSpace(p)))
		if r.ID == "" || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		r.Source = "apply_log"
		out = append(out, r)
	}
	return out
}

func w7refDocKey(kind, scope, name string) W7RefDocKey {
	if scope == "" {
		scope = "global"
	}
	return W7RefDocKey{Kind: kind, Scope: scope, Name: name, Key: docMapKey(kind, scope, name)}
}

// w7refParseObjKey "kind/scope/name"（scope 可多段）→ 文档键；短串不猜。
func w7refParseObjKey(obj string) (W7RefDocKey, bool) {
	parts := strings.Split(strings.TrimSpace(obj), "/")
	if len(parts) < 3 {
		return W7RefDocKey{}, false
	}
	if strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[len(parts)-1]) == "" {
		return W7RefDocKey{}, false
	}
	return w7refDocKey(parts[0], strings.Join(parts[1:len(parts)-1], "/"), parts[len(parts)-1]), true
}

func w7refNewIndex() *W7RefIndex {
	return &W7RefIndex{ByID: map[string]*W7RefEntry{}, ByDoc: map[string][]string{}}
}

func (ix *W7RefIndex) entry(ref W7Ref) *W7RefEntry {
	e := ix.ByID[ref.ID]
	if e == nil {
		e = &W7RefEntry{Ref: ref, Docs: []W7RefDocKey{}, Applies: []W7RefApply{}, Events: []W7RefEvent{}, Runs: []W7RefRun{}}
		ix.ByID[ref.ID] = e
	}
	return e
}

func (ix *W7RefIndex) addDoc(ref W7Ref, d W7RefDocKey) {
	e := ix.entry(ref)
	for _, have := range e.Docs {
		if have.Key == d.Key {
			return
		}
	}
	e.Docs = append(e.Docs, d)
	key := d.Key
	for _, id := range ix.ByDoc[key] {
		if id == ref.ID {
			return
		}
	}
	ix.ByDoc[key] = append(ix.ByDoc[key], ref.ID)
}

func (ix *W7RefIndex) addApply(ref W7Ref, a W7RefApply) {
	e := ix.entry(ref)
	for _, have := range e.Applies {
		if have.Obj == a.Obj && have.RV == a.RV && have.Ts == a.Ts && have.Result == a.Result {
			return
		}
	}
	e.Applies = append(e.Applies, a)
}

func (ix *W7RefIndex) addEvent(ref W7Ref, ev W7RefEvent) {
	e := ix.entry(ref)
	for _, have := range e.Events {
		if have.EventID == ev.EventID && have.Ts == ev.Ts {
			return
		}
	}
	e.Events = append(e.Events, ev)
}

func (ix *W7RefIndex) addRun(ref W7Ref, run W7RefRun) {
	e := ix.entry(ref)
	for _, have := range e.Runs {
		if have.Workflow == run.Workflow && have.Run == run.Run {
			return
		}
	}
	e.Runs = append(e.Runs, run)
}

// w7refBuildIndex 从既有读面组装一份索引（无写库/无改对象）。face 缺席=对应 leg 诚实空。
func w7refBuildIndex(ctx context.Context, sch *scheme.Scheme, objects ObjectSource, applyLog ApplyLogFace, eventLog EventLogFace, runs RunFace) (*W7RefIndex, error) {
	ix := w7refNewIndex()
	if objects == nil {
		return nil, errors.New("对象库未装配（ref 索引缺权威来源）")
	}
	if sch == nil {
		return ix, nil
	}
	docs := []W7RefDocKey{}
	declared := map[string][]W7Ref{}
	for _, kind := range sch.ListKinds() {
		if len(docs) >= w7refMaxDocs {
			break
		}
		objs, err := objects.List(ctx, kind.Name, "")
		if err != nil {
			continue // 单 kind 读失败=跳过
		}
		for _, o := range objs {
			if o == nil || len(docs) >= w7refMaxDocs {
				continue
			}
			d := w7refDocKey(o.Kind, o.Scope, o.Name)
			docs = append(docs, d)
			refs := w7refParseRefs(o.Content)
			declared[d.Key] = refs
			for _, r := range refs {
				ix.addDoc(r, d)
			}
		}
	}
	// apply leg：同一 doc 的声明 ref 与 reason_ref 解析 ref 共用一份索引。
	for _, d := range docs {
		if applyLog == nil {
			break
		}
		obj := fmt.Sprintf("%s/%s/%s", d.Kind, d.Scope, d.Name)
		rows, err := applyLog.QueryApplies(obj, w7refMaxAppliesPerDoc)
		if err != nil {
			continue
		}
		for _, row := range rows {
			a := W7RefApply{
				Obj: obj, RV: row.ResourceVersion, Ts: row.Ts.UTC().Format(time.RFC3339Nano),
				Result: row.Result, FieldManager: row.FieldManager, Subject: row.Subject,
				ReasonRef: row.ReasonRef, PolicyDecisions: row.PolicyDecisions,
			}
			targets := append([]W7Ref{}, declared[d.Key]...)
			targets = append(targets, w7refRefsOfReason(row.ReasonRef)...)
			for _, r := range targets {
				ix.addDoc(r, d)
				ix.addApply(r, a)
			}
		}
	}
	// event leg：involved 解析成对象键后挂到该对象的声明 ref；dedupKey 里的显式 issue ref 同索引。
	if eventLog != nil {
		rows, err := eventLog.QueryEvents(opslog.EventQuery{Limit: w7refMaxEvents})
		if err == nil {
			for _, e := range rows {
				ev := W7RefEvent{EventID: e.EventID, Type: e.Type, Involved: e.Involved, DedupKey: e.DedupKey, Ts: e.Ts.UTC().Format(time.RFC3339Nano)}
				targets := []W7Ref{}
				if d, ok := w7refParseObjKey(e.Involved); ok {
					targets = append(targets, declared[d.Key]...)
				}
				for _, raw := range []string{e.DedupKey, e.Involved} {
					if raw == "" {
						continue
					}
					for _, r := range w7refRefsOfReason(raw) {
						if r.Type == "gh.issue" || r.Type == "gh.session" {
							targets = append(targets, r)
						}
					}
				}
				for _, r := range targets {
					ix.addEvent(r, ev)
				}
			}
		}
	}
	// workflow leg：run.involved 指向同一文档键（run→doc→issue 的第二跳）。
	if runs != nil {
		st := runs.State()
		for i := len(st.Runs) - 1; i >= 0 && i >= len(st.Runs)-w7refMaxRuns; i-- {
			rr := st.Runs[i]
			d, ok := w7refParseObjKey(rr.Involved)
			if !ok {
				continue
			}
			run := W7RefRun{Workflow: rr.Workflow, Run: rr.Run, Phase: rr.Phase, Status: rr.Status, EventID: rr.EventID, Involved: rr.Involved}
			for _, r := range declared[d.Key] {
				ix.addRun(r, run)
			}
		}
	}
	ix.sortAll()
	ix.Count = len(ix.ByID)
	return ix, nil
}

func (ix *W7RefIndex) sortAll() {
	for _, e := range ix.ByID {
		sort.Slice(e.Docs, func(i, j int) bool { return e.Docs[i].Key < e.Docs[j].Key })
		sort.Slice(e.Applies, func(i, j int) bool {
			if e.Applies[i].Ts != e.Applies[j].Ts {
				return e.Applies[i].Ts > e.Applies[j].Ts
			}
			return e.Applies[i].RV > e.Applies[j].RV
		})
		sort.Slice(e.Events, func(i, j int) bool { return e.Events[i].Ts > e.Events[j].Ts })
		sort.Slice(e.Runs, func(i, j int) bool { return e.Runs[i].Run > e.Runs[j].Run })
	}
	for k := range ix.ByDoc {
		ids := ix.ByDoc[k]
		sort.Strings(ids)
		ix.ByDoc[k] = ids
	}
}

// Payload 索引 → HTTP 载荷（按 id/键排序，确定性投影）。
func (ix *W7RefIndex) Payload() map[string]any {
	ids := make([]string, 0, len(ix.ByID))
	for id := range ix.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	refs := make([]W7Ref, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, ix.ByID[id].Ref)
	}
	keys := make([]string, 0, len(ix.ByDoc))
	for k := range ix.ByDoc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	docRows := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		docRows = append(docRows, map[string]any{"key": k, "refs": ix.ByDoc[k]})
	}
	return map[string]any{"count": len(refs), "refs": refs, "docs": docRows}
}

// w7refApplyDetail SystemChannel 下钻：apply_log 单行（obj/rv/result/fieldManager/policy_decisions/
// reason_ref/ts/subject）+ doc_history 对应 rev 行（sqlite 后端装配时）。
func w7refApplyDetail(applyLog ApplyLogFace, docHistory DocHistoryFace, kind, scope, name, ts string, rv int64) (map[string]any, bool, error) {
	if applyLog == nil {
		return nil, false, errors.New("应用史查询面未接线（装配缺 ops DB 口面）")
	}
	obj := fmt.Sprintf("%s/%s/%s", kind, scope, name)
	rows, err := applyLog.QueryApplies(obj, 0)
	if err != nil {
		return nil, false, err
	}
	var pick *opslog.ApplyLog
	for i := range rows {
		if rv > 0 && rows[i].ResourceVersion != rv {
			continue
		}
		if ts != "" && rows[i].Ts.UTC().Format(time.RFC3339Nano) != ts {
			continue
		}
		pick = &rows[i]
		break
	}
	if pick == nil {
		return nil, false, nil
	}
	out := map[string]any{
		"obj": obj, "kind": kind, "scope": scope, "name": name,
		"resourceVersion": pick.ResourceVersion, "rv": pick.ResourceVersion,
		"ts":     pick.Ts.UTC().Format(time.RFC3339Nano),
		"result": pick.Result, "fieldManager": pick.FieldManager, "subject": pick.Subject,
		"reasonRef": pick.ReasonRef, "policyDecisions": pick.PolicyDecisions,
		"policy_decisions": pick.PolicyDecisions,
	}
	if docHistory != nil {
		hist, err := docHistory.History(kind, scope, name)
		if err == nil {
			items := make([]map[string]any, 0, len(hist))
			for _, h := range hist {
				items = append(items, map[string]any{
					"rev": h.Rev, "at": h.AppliedAt.UTC().Format(time.RFC3339Nano),
					"fieldManager": h.FieldManager, "bytes": h.Bytes,
				})
				if pick.ResourceVersion > 0 && h.Rev == pick.ResourceVersion {
					out["docRev"] = h.Rev
					out["docAppliedAt"] = h.AppliedAt.UTC().Format(time.RFC3339Nano)
					out["docFieldManager"] = h.FieldManager
					out["docBytes"] = h.Bytes
				}
			}
			out["history"] = items
		}
	}
	return out, true, nil
}

// w7refApplyDetailFromObj "kind/scope/name" 入参形态（scope 允许多段）。
func w7refApplyDetailFromObj(applyLog ApplyLogFace, docHistory DocHistoryFace, obj, ts string, rv int64) (map[string]any, bool, error) {
	d, ok := w7refParseObjKey(obj)
	if !ok {
		return nil, false, fmt.Errorf("对象键须为 kind/scope/name，得 %q", obj)
	}
	return w7refApplyDetail(applyLog, docHistory, d.Kind, d.Scope, d.Name, ts, rv)
}
