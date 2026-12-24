// model_pool.go —— spec.runtime.modelPool 读面：模型账号池成员状态巡检周期。
//
// 周期由实例在根 Scheme 声明。未声明、不可解析或非正数一律视为关断——观察只随真实
// 调用更新，既有部署面零变化。巡检循环每轮现读本值，Scheme 热刷新后下一轮生效。
package scheme

import (
	"strings"
	"time"
)

// ModelPoolHealthCheckInterval 解析 spec.runtime.modelPool.healthCheckInterval（Go duration 形态）。
func (s *Scheme) ModelPoolHealthCheckInterval() time.Duration {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	rt := s.Spec.Runtime
	s.mu.RUnlock()
	section, ok := rt["modelPool"].(map[string]any)
	if !ok {
		return 0
	}
	text, ok := section["healthCheckInterval"].(string)
	if !ok {
		return 0
	}
	d, err := time.ParseDuration(strings.TrimSpace(text))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}
