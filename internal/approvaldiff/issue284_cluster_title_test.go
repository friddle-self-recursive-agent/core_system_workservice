package approvaldiff

import "testing"

// issue #284 附带数据 bug：簇成员 title 被簇头（首项）覆盖——plan-run26597 实测 ui 簇里
// #282/#273 的 title 都显示成 #283 的标题。根因：judge 的 cluster 成员常只有 key
// （["5","6"] 词形），expandClusterItems 旧实现 m.Title=="" 时保留簇头的 c.Title，
// withIssueMeta 又只在空时回填——簇员全部顶着簇头标题。修后：m.Title 无条件落
// （空=清空），由 issue 批元数据回填本项自己的 title。
func TestExpandClusterMemberTitleNotHeadOverwritten(t *testing.T) {
	meta := map[string]batchIssueMeta{
		"283": {Key: "283", Title: "审批 token 只读会话", Body: "web/ 审批屏"},
		"282": {Key: "282", Title: "文档页通道缺席", Body: "web/src/editor"},
		"273": {Key: "273", Title: "收件箱计数漂移", Body: "internal/flowbind"},
	}
	items := []planItem{{
		Key: "283", Title: "审批 token 只读会话", Action: "fix", Risk: "low",
		Cluster: []planMember{{Key: "283"}, {Key: "282"}, {Key: "273"}}, // judge 只给 key（无 title）
	}}
	flat := expandClusterItems(items, meta, "core_system_workservice")
	if len(flat) != 3 {
		t.Fatalf("簇应展开 3 项，得 %d", len(flat))
	}
	byKey := map[string]planItem{}
	for _, it := range flat {
		byKey[it.Key] = it
	}
	for k, want := range map[string]string{
		"283": "审批 token 只读会话", "282": "文档页通道缺席", "273": "收件箱计数漂移",
	} {
		if byKey[k].Title != want {
			t.Fatalf("#%s title=%q（期望 %q——簇员标题按各自 issue 回填，不被簇头覆盖）", k, byKey[k].Title, want)
		}
	}
}
