package main

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// TestAdvanceInterval10s332 issue #332 用户裁决钉面：相位推进量化拍 30s→10s。
// 权威声明面=core/scheme.yaml runtime.scheduler.advanceInterval（scheme 声明 > flag 值，
// #270 B2 单点）；本测试真载仓库 scheme.yaml 断言声明词形=10s，并断言 nil scheme 覆写
// 透传（粒度可配置、缺省零翻转语义不破）。
func TestAdvanceInterval10s332(t *testing.T) {
	sch, err := scheme.LoadFile("../../core_system/core/scheme.yaml")
	if err != nil {
		t.Fatalf("scheme.yaml 载入失败: %v", err)
	}
	base := scheme.SchedulerConfig{AdvanceInterval: 30 * time.Second} // flag 旧缺省作底
	over := sch.SchedulerOver(base)
	if over.AdvanceInterval != 10*time.Second {
		t.Fatalf("scheme advanceInterval = %v, want 10s（issue #332：相位步进粒度 10s，模拟人节奏）", over.AdvanceInterval)
	}
	// 声明缺席路径零翻转：nil scheme 透传原值（粒度可配置、部署可回退 30s/关断 0）。
	var nilSch *scheme.Scheme
	if got := nilSch.SchedulerOver(base).AdvanceInterval; got != 30*time.Second {
		t.Fatalf("nil scheme 覆写改值: %v", got)
	}
}
