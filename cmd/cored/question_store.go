package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
)

// A database DSN is not a path. Reuse the non-secret instance identity used
// by the database lock when an operator hasn't provided a persistent volume.
func questionDirectory(configured, ops string) (string, error) {
	if dir := strings.TrimSpace(configured); dir != "" {
		return dir, nil
	}
	ops = strings.TrimSpace(ops)
	if strings.HasPrefix(ops, mariadbDSNPrefix) {
		lock, err := singleInstancePath(ops)
		if err != nil {
			return "", err
		}
		return filepath.Join(strings.TrimSuffix(lock, ".lock"), "agent-questions"), nil
	}
	if ops == "" {
		return "", nil
	}
	return filepath.Join(filepath.Dir(ops), "agent-questions"), nil
}

// Resolve the shared storage location once. Opening the registry again during
// HTTP setup would discard observations made by early workflow dispatches.
func (boot *coredStartup) openProviderHealth(registry *providerhealth.Registry) error {
	var hint, ops string
	if boot.flags.QuestionsDir != nil {
		hint = *boot.flags.QuestionsDir
	}
	if boot.flags.OpsDB != nil {
		ops = *boot.flags.OpsDB
	}
	dir, err := questionDirectory(hint, ops)
	if err != nil {
		return fmt.Errorf("智能体提问持久目录配置无效: %w", err)
	}
	boot.http.questionsDir = dir
	if dir != "" {
		if err := registry.Open(filepath.Join(filepath.Dir(dir), "provider-health")); err != nil {
			fmt.Fprintln(os.Stderr, "cored: Provider 状态目录不可写，本次运行仅在内存中记录健康状态")
		}
	}
	return nil
}
