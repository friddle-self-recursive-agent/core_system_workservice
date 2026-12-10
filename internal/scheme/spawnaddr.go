// spawnaddr.go —— spawn 桥地址 scheme 直配（2026-12-10 用户裁定「尽量能少 env 就少 env，
// 大部分走 cored 自己 root 的 scheme 来触发配置」）：
//
//	CORE_SYSTEM_SERVICE_SPAWN_ADDR / CORE_SYSTEM_TASK_SPAWN_ADDR 两条 env 链退役——
//	地址解析改走声明面：runtime.serviceSpawn / runtime.taskSpawn 叶子（scheme-runtime.yaml）：
//	  addr:     静态地址（直配；桥固定端口部署用）
//	  addrFile: 动态地址文件路径（桥每次起监听回写 port——dsh 插件桥既有词形；缺省
//	            /home/friddle/.dsh/<service|task>-spawn.addr）
//	解析序：scheme addr > addrFile 内容 > env（旧代兜底，新部署零 env）。文件读不到/空=
//	下一候选；全缺席=off（既有口径：桥缺席显式失败不静默）。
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

// spawnAddrLeaf runtime.<kind>Spawn 声明叶子解析（nil scheme/未声明=零值）。
func spawnAddrLeaf(s *Scheme, kind string) (addr, addrFile string, ok bool) {
	if s == nil || s.Spec.Runtime == nil {
		return "", "", false
	}
	rt, _ := s.Spec.Runtime[kind+"Spawn"].(map[string]any)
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

// SpawnAddr 解析 spawn 桥生效地址（kind="service"|"task"）。envBase=旧代 env 值（最末兜底）。
// 返回空=全候选缺席（调用方走 off 词形显式失败）。
func (s *Scheme) SpawnAddr(kind, envBase string) string {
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
	return strings.TrimSpace(envBase)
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

// FallbackStr 直配回退链取值（primary 空回退 secondary——env 退役面的通用兜底词形）。
func FallbackStr(primary, secondary string) string {
	if strings.TrimSpace(primary) != "" {
		return primary
	}
	return secondary
}
