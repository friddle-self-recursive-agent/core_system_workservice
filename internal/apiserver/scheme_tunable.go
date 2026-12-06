// scheme_tunable.go —— scheme 可调字段读/写面（issue #290）。
//
// 用户令（2026-12-06）：「scheme 中如何修改 6 个核心开发的并发……用浏览器操作」——
// taskScheduler.perService/perRepo/maxConcurrent 这类 scheme 声明自标「可调」的字段，
// 此前只能 ssh 登部署机 sed /home/friddle/core-ops/scheme-runtime.yaml + pkill cored
// 红线重启（#290 背景①）。本面把编辑入口从文件搬到 HTTP：
//
//	GET  /v1/scheme/tunable  白名单字段表 + 当前真实值（d.sch.Spec.Runtime 现读——
//	                         不是 /v1/scheme 的计数投影）+ hotReload 徽标 + writable
//	POST /v1/scheme/tunable  {values:{taskScheduler:{…}}, fieldManager, reasonRef}
//	                         白名单+类型/越界 400 → 写前备份（src+.bak-<ts>）→
//	                         YAML map 精改（只动白名单叶子）→ 原子写（tmp→
//	                         scheme.LoadFile 契约校验→rename）→ 回读校验逐字段比对 →
//	                         sch.Replace 内存热刷新（scheduler 每拍 ConfigOf 现读，
//	                         下一拍生效零重启——runtime/task-scheduler.md §3）
//
// 只读部署（applier 缺席 / scheme 来源文件缺席）= 405 带「只读」词形，不静默。
//
// 关键坑（前次实现踩过）：runtime 段在 **spec.runtime** 之下（Scheme spec 契约，读面
// Spec.Runtime 同源）——写顶层 runtime 会造幽灵段、回读校验恒不符。本实现的 YAML 精改
// 走 yaml.Node 树：根→spec→runtime→taskScheduler 逐层定位（缺席则建），只覆盖白名单叶子，
// 其余声明（注释/键序/无关段）原样保留。
package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"gopkg.in/yaml.v3"
)

// tunableField 白名单字段描述行（GET 投影的 fields 数组元素）。
type tunableField struct {
	Path      string `json:"path"`                // 全路径（spec.runtime 前缀在读面省略，词形 taskScheduler.x）
	Type      string `json:"type"`                // bool|int
	Min       *int   `json:"min,omitempty"`       // int 型下界（#290 白名单统一 Min=1）
	HotReload bool   `json:"hotReload"`           // true=调度器每拍 ConfigOf 现读，下一拍生效零重启
	Desc      string `json:"desc"`                // 中文说明（与 scheme.yaml runtime.taskScheduler 注释同源）
}

// schemeTunableWhitelist #290 可调字段白名单（唯一权威——写面只认这五个叶子，
// 其余键一律 400 拒收；顺序即 GET 投影顺序）。
func schemeTunableWhitelist() []tunableField {
	one := 1
	return []tunableField{
		{Path: "taskScheduler.enabled", Type: "bool", HotReload: true,
			Desc: "任务调度器总开关（缺省 false=关断是缺省行为面；开/关下一拍生效零重启）"},
		{Path: "taskScheduler.maxConcurrent", Type: "int", Min: &one, HotReload: true,
			Desc: "全局并发上限（6 个核心开发的并发把总闸——#290 实操 10→14）"},
		{Path: "taskScheduler.perService", Type: "int", Min: &one, HotReload: true,
			Desc: "同服务并发上限（键=scopeRef 归一——#290 实操 6→10）"},
		{Path: "taskScheduler.perRepo", Type: "int", Min: &one, HotReload: true,
			Desc: "同仓并发上限（键=touches.repos；缺省 1=串行——#290 实操 6→10）"},
		{Path: "taskScheduler.maxAttempts", Type: "int", Min: &one, HotReload: true,
			Desc: "失败重试上限（超限=failed）"},
	}
}

// schemeTunableGet GET /v1/scheme/tunable：白名单字段表 + 当前真实值投影。
// 当前值从 d.sch.Spec.Runtime["taskScheduler"] 现读（与 scheduler.ConfigOf 同一读面
// 同源），缺席字段=null 不冒充缺省。writable=false 时明示原因（只读部署不静默）。
func schemeTunableGet(d *deps, w http.ResponseWriter) {
	fields := schemeTunableWhitelist()
	cur := map[string]any{}
	// 现读 spec.runtime.taskScheduler（Spec.Runtime 与 scheduler.ConfigOf 同源——
	// 不是 /v1/scheme 计数投影；sch 锁由 scheme 包方法语境覆盖，此处只读投影同 docmap 口径）。
	rt, _ := d.sch.Spec.Runtime["taskScheduler"].(map[string]any)
	for _, f := range fields {
		leaf := f.Path[len("taskScheduler."):]
		cur[leaf] = tunableCoerce(rt[leaf], f.Type)
	}
	writable, reason := schemeTunableWritable(d)
	resp := map[string]any{
		"fields":    fields,
		"values":    map[string]any{"taskScheduler": cur},
		"hotReload": true, // 全部白名单字段 hot：调度器每拍 ConfigOf(sch) 现读，Replace 后下一拍生效零重启
		"writable":  writable,
	}
	if !writable {
		resp["readOnlyReason"] = reason
	}
	if d.sch.Source != "" {
		resp["source"] = d.sch.Source
	}
	writeJSON(w, http.StatusOK, resp)
}

// tunableCoerce 把声明原值按白名单类型收敛（JSON 投影友好：int 收敛为 int、bool 收敛
// 为 bool；缺席/类型残缺=nil 不冒充缺省——诚实显示「未声明」）。
func tunableCoerce(v any, typ string) any {
	switch typ {
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil
		}
		return b
	case "int":
		switch n := v.(type) {
		case int:
			return n
		case int64:
			return int(n)
		case float64:
			return int(n)
		}
		return nil
	}
	return nil
}

// schemeTunableWritable 写能力判据：applier 在册（--allow-apply）且 scheme 来源文件
// 在册（--scheme 装载——LoadFile 会填 Source；纯内存 scheme 无落盘目标=不可写）。
// 不可写时返回原因词形（405 与 GET readOnlyReason 同源，不静默）。
func schemeTunableWritable(d *deps) (bool, string) {
	if d.applier == nil {
		return false, "只读部署：写面未开启（cored 缺 --allow-apply）"
	}
	if d.sch.Source == "" {
		return false, "只读部署：scheme 无落盘来源文件（非 --scheme 文件装载），无可改目标"
	}
	return true, ""
}

// schemeTunablePostBody POST 请求体（#290 词形：values.taskScheduler 只收白名单叶子）。
type schemeTunablePostBody struct {
	Values struct {
		TaskScheduler map[string]any `json:"taskScheduler"`
	} `json:"values"`
	FieldManager string `json:"fieldManager"`
	ReasonRef    string `json:"reasonRef"`
	// DesignAck design 先行闸回执（issue #277 C：scheme 字段改动默认必须先触发改设计文档）。
	// true=调用方确认已先落设计文档（concepts/scheme.md——scheme 结构变更的设计真源）；
	// 缺省 false=写面 409 拒绝（reason=design-first），前端带「设计先行」确认词形回显。
	DesignAck bool `json:"designAck"`
}

// schemeTunablePost POST /v1/scheme/tunable：白名单校验 → 备份 → YAML 精改 → 原子写 →
// 回读校验 → Replace 热刷新。任一环失败原文件不动、错误词面可见。
func schemeTunablePost(d *deps, w http.ResponseWriter, r *http.Request) {
	if writable, reason := schemeTunableWritable(d); !writable {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": reason + "——scheme 可调字段写面拒绝（issue #290）"})
		return
	}
	var body schemeTunablePostBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON: " + err.Error()})
		return
	}
	if len(body.Values.TaskScheduler) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "values.taskScheduler 为空——无可应用变更（只 POST 变更字段）"})
		return
	}
	// ① 白名单+类型/越界校验（任一违规=400，原文件不动）。
	whitelist := map[string]tunableField{}
	for _, f := range schemeTunableWhitelist() {
		whitelist[f.Path[len("taskScheduler."):]] = f
	}
	changes := map[string]any{}
	for k, v := range body.Values.TaskScheduler {
		f, ok := whitelist[k]
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("字段 %q 不在可调白名单（issue #290 只开放 taskScheduler.enabled/maxConcurrent/perService/perRepo/maxAttempts）", k)})
			return
		}
		cv, err := tunableCheck(v, f)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("字段 %s 校验失败: %v", f.Path, err)})
			return
		}
		changes[k] = cv
	}
	// design 先行闸（issue #277 C）：scheme 字段改动前必须先落设计文档——designAck=false
	// =写面 409（405/400 形态判据优先；设计文档锚=concepts/scheme.md，编辑走 /v1/design-docs apply 面）。
	if !body.DesignAck {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "design 先行：scheme 字段改动默认必须先触发改设计文档（concepts/scheme.md）——确认后随请求带 designAck=true 重放",
			"reason":    "design-first",
			"designDoc": map[string]any{"repo": "core_design", "path": "concepts/scheme.md"},
		})
		return
	}
	// ② 读原文 → ③ YAML Node 树精改（只动白名单叶子，注释/键序/无关段保留）。
	src := d.sch.Source
	raw, err := os.ReadFile(src)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "读取 scheme 来源文件失败: " + err.Error()})
		return
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scheme 来源文件 YAML 解析失败（不改动）: " + err.Error()})
		return
	}
	if err := tunablePatchTaskScheduler(&doc, changes); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scheme YAML 精改失败（不改动）: " + err.Error()})
		return
	}
	patched, err := yaml.Marshal(&doc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scheme YAML 再序列化失败（不改动）: " + err.Error()})
		return
	}
	// ④ 写前备份（src+.bak-<ts>；备份失败=中止，原文件不动）。
	bak := src + ".bak-" + time.Now().UTC().Format("20060102T150405")
	if err := os.WriteFile(bak, raw, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写前备份失败（" + bak + "，不改动）: " + err.Error()})
		return
	}
	// ⑤ 原子写：tmp 落盘 → scheme.LoadFile 契约校验 → rename（校验失败 tmp 即删、原文件不动）。
	tmp := src + ".tmp-tunable"
	if err := os.WriteFile(tmp, patched, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "临时文件落盘失败（原文件不动）: " + err.Error()})
		return
	}
	if _, err := scheme.LoadFile(tmp); err != nil {
		os.Remove(tmp)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "改后 scheme 未通过契约校验（已回退，原文件不动）: " + err.Error()})
		return
	}
	if err := os.Rename(tmp, src); err != nil {
		os.Remove(tmp)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "原子 rename 失败（原文件不动）: " + err.Error()})
		return
	}
	// ⑥ 回读校验：逐字段比对落盘真值（关键坑防线——runtime 段必须落在 spec.runtime 下，
	// 写顶层 runtime 会造幽灵段、回读恒不符）。
	fresh, err := scheme.LoadFile(src)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "改后回读失败: " + err.Error()})
		return
	}
	rt, _ := fresh.Spec.Runtime["taskScheduler"].(map[string]any)
	for k, want := range changes {
		f := whitelist[k]
		if got := tunableCoerce(rt[k], f.Type); got != want {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": fmt.Sprintf("回读校验不符（字段 %s 落盘=%v 期望=%v）——文件已落盘但热刷新中止，请检查 %s", f.Path, got, want, bak)})
			return
		}
	}
	// ⑦ sch.Replace 内存热刷新：scheduler 每拍 ConfigOf 现读，下一拍生效零重启。
	d.sch.Replace(fresh)
	applied := make([]string, 0, len(changes))
	for k := range changes {
		applied = append(applied, "taskScheduler."+k)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied":      applied,
		"appliedCount": len(applied),
		"backup":       bak,
		"source":       src,
		"hotReload":    true,
		"note":         "已落盘并热刷新内存 scheme——调度器每拍 ConfigOf 现读，下一拍生效零重启（issue #290）",
		"fieldManager": body.FieldManager,
		"reasonRef":    body.ReasonRef,
	})
}

// tunableCheck 单字段类型/越界校验（白名单 int 统一 Min=1，bool 只收布尔——#290）。
func tunableCheck(v any, f tunableField) (any, error) {
	switch f.Type {
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("需要 bool，得到 %T(%v)", v, v)
		}
		return b, nil
	case "int":
		var n int64
		switch x := v.(type) {
		case float64: // JSON decode 的数字词形
			n = int64(x)
			if float64(n) != x {
				return nil, fmt.Errorf("需要整数，得到 %v", x)
			}
		case int:
			n = int64(x)
		default:
			return nil, fmt.Errorf("需要 int，得到 %T(%v)", v, v)
		}
		if f.Min != nil && n < int64(*f.Min) {
			return nil, fmt.Errorf("越界：最小值 %d，得到 %d", *f.Min, n)
		}
		return int(n), nil
	}
	return nil, fmt.Errorf("白名单字段类型未知: %s", f.Type)
}

// tunablePatchTaskScheduler 在 yaml.Node 树上精改 spec.runtime.taskScheduler 白名单叶子。
// 逐层定位 根→spec→runtime→taskScheduler，缺席则建（**必须挂在 spec.runtime 下**——
// 写顶层 runtime 会造幽灵段、回读校验恒不符，前次实现的坑）；其余内容原样保留。
func tunablePatchTaskScheduler(doc *yaml.Node, changes map[string]any) error {
	root := doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return fmt.Errorf("空文档")
		}
		root = root.Content[0]
	}
	sec, err := tunableEnsureMapping(root, "spec")
	if err != nil {
		return err
	}
	sec, err = tunableEnsureMapping(sec, "runtime")
	if err != nil {
		return err
	}
	sec, err = tunableEnsureMapping(sec, "taskScheduler")
	if err != nil {
		return err
	}
	for k, v := range changes {
		node := &yaml.Node{Kind: yaml.ScalarNode}
		switch x := v.(type) {
		case bool:
			node.Tag = "!!bool"
			node.Value = fmt.Sprintf("%v", x)
		case int:
			node.Tag = "!!int"
			node.Value = fmt.Sprintf("%d", x)
		default:
			return fmt.Errorf("不支持的叶值类型 %T", v)
		}
		if !tunableSetMappingValue(sec, k, node) {
			sec.Content = append(sec.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, node)
		}
	}
	return nil
}

// tunableEnsureMapping 在 mapping 节点 m 中定位 key 子 mapping，缺席则建空 mapping。
func tunableEnsureMapping(m *yaml.Node, key string) (*yaml.Node, error) {
	if m.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("期望 mapping 节点，得到 Kind=%d", m.Kind)
	}
	if existing := tunableMappingChild(m, key); existing != nil {
		if existing.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%q 段不是 mapping（Kind=%d）", key, existing.Kind)
		}
		return existing, nil
	}
	child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, child)
	return child, nil
}

// tunableMappingChild 取 mapping m 中 key 的值节点（缺席=nil）。
func tunableMappingChild(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// tunableSetMappingValue 覆盖 mapping m 中 key 的值节点（缺席=false 零副作用）。
func tunableSetMappingValue(m *yaml.Node, key string, val *yaml.Node) bool {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return true
		}
	}
	return false
}

// registerSchemeTunableRoutes 注册 #290 scheme 可调字段读/写面（server.go 路由表同域）。
func registerSchemeTunableRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/scheme/tunable", func(w http.ResponseWriter, _ *http.Request) {
		schemeTunableGet(d, w)
	})
	mux.HandleFunc("POST /v1/scheme/tunable", func(w http.ResponseWriter, r *http.Request) {
		schemeTunablePost(d, w, r)
	})
}
