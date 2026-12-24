// alias_resolve.go —— Alias 的装配期展开（concepts/alias.md）。
//
// 引用方写 Alias/global/<name>，装配时替换为其 spec.target 的实际对象引用；版本同时
// 钉住别名与目标（目标版本由调用方照常钉），任一变化都使装配失效重新装配。别名不授权、
// 不参与观察——凭据、模型配置与权限仍按目标对象校验，健康观察记在目标引用上。
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// aliasResolve 把引用展开到实际对象。非 Alias 引用原样返回（aliasRV=0 表示无别名）；
// Alias 的版本钉进 versions。装配面与 apply 准入同语义拒绝嵌套别名。
func aliasResolve(ctx context.Context, src sessionpolicy.Reader, versions map[string]int64, ref string) (string, int64, error) {
	kind, _, _, err := sessionpolicy.Split(ref)
	if err != nil || kind != schemelib.KindAlias {
		return ref, 0, err
	}
	var doc struct {
		Target string `yaml:"target"` // DecodeObjectSpec 只解 spec 段
	}
	rv, err := sessionpolicy.Read(ctx, src, ref, &doc)
	if err != nil {
		return "", 0, fmt.Errorf("别名不可读 %s: %w", ref, err)
	}
	target := strings.TrimSpace(doc.Target)
	tKind, tScope, tName, err := sessionpolicy.Split(target)
	if err != nil || tKind == "" || tScope == "" || tName == "" {
		return "", 0, fmt.Errorf("别名 %s 的 target 须为 Kind/scope/name 引用", ref)
	}
	if tKind == schemelib.KindAlias {
		return "", 0, fmt.Errorf("别名 %s 不可指向别名（禁嵌套）", ref)
	}
	if versions != nil {
		versions[ref] = rv
	}
	return tKind + "/" + tScope + "/" + tName, rv, nil
}
