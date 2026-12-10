// spawnaddr.go —— spawn 桥地址 scheme 直配（2026-12-10 用户裁定「尽量能少 env 就少 env，
// 大部分走 cored 自己 root 的 scheme 来触发配置」）：
//
//	CORE_SYSTEM_SERVICE_SPAWN_ADDR / CORE_SYSTEM_TASK_SPAWN_ADDR 两条 env 链退役——
//	地址解析改走声明面：runtime.serviceSpawn / runtime.taskSpawn 叶子（scheme-runtime.yaml）：
//	  addr:     静态地址（直配；桥固定端口部署用）
//	  addrFile: 动态地址文件路径（桥每次起监听回写 port——dsh 插件桥既有词形；缺省
//	            /home/friddle/.dsh/<service|task>-spawn.addr）
//	解析序：scheme addr > addrFile 内容。全缺席=空串（调用方 off 词形显式失败不静默）。
//	[2026-12-10 用户裁定] env 兜底已删除——「不要有冗余和兜底代码，兜底不能暴露真正错误」：
//	配置通路单一（scheme/addrFile），读不到就是读不到，缺口可见不伪装。
package scheme

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultSpawnAddrFile 动态地址文件缺省路径（dsh 插件桥回写词形）。
func DefaultSpawnAddrFile(kind string) string {
	return filepath.Join("/home/friddle/.dsh", kind+"-spawn.addr")
}

// spawnAddrLeaf runtime.spawnBridges.<kind>Spawn 声明叶子解析（nil scheme/未声明=零值）。
func spawnAddrLeaf(s *Scheme, kind string) (addr, addrFile string, ok bool) {
	if s == nil || s.Spec.Runtime == nil {
		return "", "", false
	}
	bridges, _ := s.Spec.Runtime["spawnBridges"].(map[string]any)
	rt, _ := bridges[kind+"Spawn"].(map[string]any)
	if rt == nil {
		return "", "", false
	}
	if v, _ := rt["addr"].(string); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), "", true
	}
	if v, _ := rt["addrFile"].(string); strings.TrimSpace(v) != "" {
		return "", strings.TrimSpace(v), true
	}
	return "", "", true
}

// SpawnAddr 解析 spawn 桥生效地址（kind="service"|"task"|"plan"|"agentcli"|"wake"）。
// scheme addr > addrFile；全缺席=空串（调用方 off 词形显式失败——无 env 兜底，见文件头裁定）。
func (s *Scheme) SpawnAddr(kind string) string {
	if addr, _, ok := spawnAddrLeaf(s, kind); ok && addr != "" {
		return addr
	}
	file := DefaultSpawnAddrFile(kind)
	if _, af, ok := spawnAddrLeaf(s, kind); ok && af != "" {
		file = af
	}
	if b, err := os.ReadFile(file); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return v
		}
	}
	return ""
}

// RuntimeString runtime.<section>.<leaf> 字符串叶子直配（2026-12-10 env 退役面——
// 尽量少 env，宿主可调配置走 root scheme 声明；未声明=空串，调用方自定回退链）。
func (s *Scheme) RuntimeString(section, leaf string) string {
	if s == nil || s.Spec.Runtime == nil {
		return ""
	}
	rt, _ := s.Spec.Runtime[section].(map[string]any)
	if rt == nil {
		return ""
	}
	v, _ := rt[leaf].(string)
	return strings.TrimSpace(v)
}

// SchemeMaxInt runtime.<section>.<section2>.<leaf> 整数叶子直配（缺省 def；解析失败=def）。
func SchemeMaxInt(s *Scheme, section, sub, leaf string, def int) int {
	if s == nil || s.Spec.Runtime == nil {
		return def
	}
	top, _ := s.Spec.Runtime[section].(map[string]any)
	if top == nil {
		return def
	}
	sub_, _ := top[sub].(map[string]any)
	if sub_ == nil {
		return def
	}
	switch v := sub_[leaf].(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return def
}

// GhIssueWatchWaveConcurrency 波内并发直配（#461 单波门——runtime.ghIssueWatch.
// wave.concurrency；缺省 1=串行；解析失败/未声明=1）。
func (s *Scheme) GhIssueWatchWaveConcurrency() int {
	if s == nil || s.Spec.Runtime == nil {
		return 1
	}
	rt, _ := s.Spec.Runtime["ghIssueWatch"].(map[string]any)
	if rt == nil {
		return 1
	}
	w, _ := rt["wave"].(map[string]any)
	if w == nil {
		return 1
	}
	switch v := w["concurrency"].(type) {
	case int:
		if v >= 1 {
			return v
		}
	case float64:
		if v >= 1 {
			return int(v)
		}
	}
	return 1
}
