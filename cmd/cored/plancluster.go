// plancluster.go —— #216 计划项面聚类簇员读取（service briefing / ops 逐 issue 回评共用）。
//
// planItem.cluster 的载荷词形跨进程/跨路存在多种具体类型（[]fanMember、[]any、字符串
// 数组、对象数组——json 往返与进程内 memo 直写混用）。本文件用 JSON 往返统一归一，
// 读侧单点：簇员=含簇头的全部 issue，键去重、空键丢弃；簇头缺失时补在首位。
package main

import (
	"encoding/json"
	"strconv"
	"strings"
)

// planClusterMember 簇员 issue（载荷最小键——回评/分支/原文读取共用）。
type planClusterMember struct {
	Key      string `json:"key"`
	Title    string `json:"title,omitempty"`
	Involved string `json:"involved,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// planClusterMembers planItem → 簇员列表（无 cluster/单成员=返回 nil——单 issue 项不并簇）。
// 兼容词形：["216","215"] / [{"key":"216",...}] / []fanMember。
func planClusterMembers(plan map[string]any) []planClusterMember {
	if plan == nil {
		return nil
	}
	raw, ok := plan["cluster"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var raws []json.RawMessage
	if json.Unmarshal(b, &raws) != nil {
		return nil
	}
	var rows []planClusterMember
	for _, rb := range raws {
		s := strings.TrimSpace(string(rb))
		if strings.HasPrefix(s, "\"") {
			var key string
			if json.Unmarshal(rb, &key) == nil {
				rows = append(rows, planClusterMember{Key: key})
			}
			continue
		}
		var m planClusterMember
		if json.Unmarshal(rb, &m) == nil {
			rows = append(rows, m)
		}
	}
	headKey, _ := plan["key"].(string)
	headTitle, _ := plan["title"].(string)
	headInvolved, _ := plan["involved"].(string)
	headReason, _ := plan["reason"].(string)
	seen := map[string]struct{}{}
	var out []planClusterMember
	add := func(m planClusterMember) {
		m.Key = strings.TrimSpace(m.Key)
		if m.Key == "" {
			return
		}
		if _, dup := seen[m.Key]; dup {
			return
		}
		seen[m.Key] = struct{}{}
		out = append(out, m)
	}
	if strings.TrimSpace(headKey) != "" {
		add(planClusterMember{Key: headKey, Title: headTitle, Involved: headInvolved, Reason: headReason})
	}
	for _, m := range rows {
		add(m)
	}
	if len(out) < 2 {
		return nil // 单成员簇无并簇收益——按单 issue 项处理
	}
	return out
}

// planClusterTag planItem 聚类标签（面词形；clusterTag 优先，缺省 surface）。
func planClusterTag(plan map[string]any) string {
	if plan == nil {
		return ""
	}
	tag, _ := plan["clusterTag"].(string)
	if strings.TrimSpace(tag) == "" {
		tag, _ = plan["surface"].(string)
	}
	return strings.TrimSpace(tag)
}

// issueNumberOf 簇员键 → issue 号（纯数字才认；其余=0 不冒充）。
func issueNumberOf(key string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
