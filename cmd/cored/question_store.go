package main

import (
	"path/filepath"
	"strings"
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
