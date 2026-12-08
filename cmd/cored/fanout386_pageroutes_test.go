// fanout386_pageroutes_test.go —— #386 页级 fanout（daily-page-audit 按页扇出 audit-pages 子链）：
//  1. enumerate 落账的 routes → 每页一子 run 键、页面锚 route/expectState/expectActions 随载荷；
//  2. 每页独立不并簇（ClusterTag=页键）；
//  3. ChildStarted 把单页路由绑进子 run 的 page-audit:routes 账（audit-pages routesFromMemo 只读本页）；
//  4. 路由键 git ref 合法、无路由零扇出（不冒充完成）。
package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test386PageRouteFanout(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	memo.Set(10, routeMemoKey, []string{"#/home", "#/workflows", "#/objects"})

	node := workflow.NodeView{
		Name: "audit-pages-fanout", Unit: "workflow",
		Fanout: &workflow.FanoutView{From: routeMemoKey, Workflow: "daily-page-audit-page", Entry: "sub:page-audit"},
		Params: map[string]any{
			"navSequence": []map[string]string{
				{"route": "#/home", "expectState": "home-rendered", "expectActions": "点击工具区"},
				{"route": "#/objects", "expectState": "objects-rendered", "expectActions": "新建对象"},
			},
		},
	}
	run := workflow.RunRecord{Run: 10, Involved: "Workflow/global/daily-page-audit"}
	specs := b.LaunchChildRuns(run, node)
	if len(specs) != 3 {
		t.Fatalf("每页一子链：应扇出 3 项，实际 %d（%+v）", len(specs), specs)
	}

	wantKey := map[string]bool{"page-home": true, "page-workflows": true, "page-objects": true}
	got := map[string]workflow.ChildRunSpec{}
	for _, s := range specs {
		if !wantKey[s.Key] {
			t.Fatalf("未知页键 %q", s.Key)
		}
		got[s.Key] = s
		if s.Workflow != "daily-page-audit-page" || s.Type != "sub:page-audit" {
			t.Fatalf("子链 workflow/entry 应取 fanout 声明，得 %q/%q", s.Workflow, s.Type)
		}
		if rt, _ := s.Payload["route"].(string); rt == "" {
			t.Fatalf("载荷缺页面锚 route：%+v", s.Payload)
		}
	}
	if len(got) != 3 {
		t.Fatalf("页键重复（应互不碰撞）：%+v", got)
	}
	if v, _ := got["page-home"].Payload["expectState"].(string); v != "home-rendered" {
		t.Fatalf("home 页 expectState 应注入，得 %v", got["page-home"].Payload["expectState"])
	}
	if v, _ := got["page-objects"].Payload["expectActions"].(string); v != "新建对象" {
		t.Fatalf("objects 页 expectActions 应注入，得 %v", got["page-objects"].Payload["expectActions"])
	}
	if v, _ := got["page-workflows"].Payload["expectState"].(string); v != "" {
		t.Fatalf("workflows 页无 navSequence 锚时应诚实缺席，得 %v", v)
	}
	// #216 并簇不得吞页：ClusterTag=页键（非空→fanLaunchItems 原样透传）
	if v, _ := got["page-home"].Payload["clusterTag"].(string); v != "page-home" {
		t.Fatalf("每页应独立不并簇，clusterTag 得 %v", v)
	}
}

func Test386PageRouteChildBind(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	item := workflow.ChildRunSpec{Key: "page-home", Payload: map[string]any{
		"route": "#/home", "expectState": "home-rendered", "routeKey": "page-home",
	}}
	b.ChildStarted(10, 11, item)
	routes := decodeRoutes(mustMemoGet(t, memo, 11, routeMemoKey))
	if len(routes) != 1 || routes[0] != "#/home" {
		t.Fatalf("子链 page-audit:routes 应只含本页，得 %v", routes)
	}
	pi := memo.GetMap(11, "planItem")
	if pi == nil {
		t.Fatal("子链 planItem 未绑定")
	}
	if v, _ := pi["route"].(string); v != "#/home" {
		t.Fatalf("planItem 应带页面锚 route，得 %v", pi["route"])
	}
	if v, _ := pi["key"].(string); v != "page-home" {
		t.Fatalf("planItem 键应随绑定补全，得 %v", pi["key"])
	}
}

func Test386PageRouteZeroAndNonPageMode(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	// 无路由清单 + 无执行计划 → 零扇出（不冒充完成，交 FanoutZero 判定）
	specs := b.LaunchChildRuns(workflow.RunRecord{Run: 20}, workflow.NodeView{
		Fanout: &workflow.FanoutView{From: routeMemoKey},
	})
	if len(specs) != 0 {
		t.Fatalf("无路由应零扇出，得 %d", len(specs))
	}
	// 非页级 fanout（原词形）零翻转：仍读 planItems
	memo.Set(21, "planItems", []fanItem{{Key: "42", Action: "fix"}})
	specs = b.LaunchChildRuns(workflow.RunRecord{Run: 21}, workflow.NodeView{
		Fanout: &workflow.FanoutView{From: "plan"},
	})
	if len(specs) != 1 || specs[0].Key != "42" {
		t.Fatalf("非页级 fanout 应原样读计划，得 %+v", specs)
	}
}

func Test386PageRouteKeySanitized(t *testing.T) {
	cases := map[string]string{
		"#/home":              "page-home",
		"#/workflows?tab=all": "page-workflows-tab-all",
		"#/a/b/c":             "page-a-b-c",
		"":                    "",
	}
	for in, want := range cases {
		if got := pageRouteKey(in); got != want {
			t.Fatalf("pageRouteKey(%q)=%q want %q", in, got, want)
		}
	}
}

func mustMemoGet(t *testing.T, memo *workflow.RunMemo, run int64, key string) any {
	t.Helper()
	v, ok := memo.Get(run, key)
	if !ok {
		t.Fatalf("memo[%d][%s] 缺席", run, key)
	}
	return v
}
