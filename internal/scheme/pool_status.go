// pool_status.go —— spec.runtime.pool 读面：池成员状态巡检周期。
//
// 周期由实例在根 Scheme 声明。未声明、不可解析或非正数一律视为关断——观察只随真实
// 调用更新，既有部署面零变化。巡检循环每轮现读本值，Scheme 热刷新后下一轮生效。
package scheme

import (
	"strings"
	"time"
)

// PoolStatusCheckInterval 解析 spec.runtime.pool.statusCheckInterval（Go duration 形态）。
// 池是通用概念：周期覆盖所有成员类型，成员类型的复查实现未注册的成员照旧跳过。
func (s *Scheme) PoolStatusCheckInterval() time.Duration {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	rt := s.Spec.Runtime
	s.mu.RUnlock()
	section, ok := rt["pool"].(map[string]any)
	if !ok {
		return 0
	}
	text, ok := section["statusCheckInterval"].(string)
	if !ok {
		return 0
	}
	d, err := time.ParseDuration(strings.TrimSpace(text))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}
