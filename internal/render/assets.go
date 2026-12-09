// assets.go —— 受控文件服务路径闸（issue #394：--asset-root 白名单 + 路径穿越拒绝）。
//
// 语义：请求词形为白名单根内的相对路径；clean 后必须仍落在某个根内——含 ".." 逃出根、
// 绝对路径、空段穿越一律拒绝。拒绝即错误，绝不降级放行（穿越闸是硬红线）。
package render

import (
	"fmt"
	"path/filepath"
	"strings"
)

// DefaultAssetRoot 出厂默认白名单根（daily-page-audit 截图落盘根——issue #394 现状词形）。
const DefaultAssetRoot = "/home/friddle/core-ops/page-audit"

// AssetRoots 归一白名单根清单（缺席=出厂默认；相对路径=拒绝——根必须是部署侧绝对路径）。
func AssetRoots(roots []string) ([]string, error) {
	if len(roots) == 0 {
		roots = []string{DefaultAssetRoot}
	}
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if !filepath.IsAbs(r) {
			return nil, fmt.Errorf("render: asset root %q 必须是绝对路径", r)
		}
		out = append(out, filepath.Clean(r))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("render: asset root 清单为空")
	}
	return out, nil
}

// ResolveAssetPath 路径穿越闸：raw（/v1/assets/ 之后的相对路径词形）必须 clean 后落在
// 白名单某根之内；返回命中根内的绝对路径。任何逃逸=错误。
func ResolveAssetPath(roots []string, raw string) (string, error) {
	safe, err := AssetRoots(roots)
	if err != nil {
		return "", err
	}
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "file://")
	if raw == "" {
		return "", fmt.Errorf("render: asset 路径缺席")
	}
	if strings.Contains(raw, "\x00") {
		return "", fmt.Errorf("render: asset 路径含非法字符")
	}
	// 词形闸：任何 ".." 段一律拒绝（即便 clean 后仍落根内——穿越意图零放行，硬红线）。
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("render: asset 路径穿越被拒（%q）", raw)
		}
	}
	// 绝对词形（含 file:// 剥离后的绝对路径）：必须直接落在白名单根内，否则拒绝。
	if filepath.IsAbs(raw) {
		abs := filepath.Clean(raw)
		for _, root := range safe {
			if rel, rerr := filepath.Rel(root, abs); rerr == nil && !strings.HasPrefix(rel, "..") {
				return abs, nil
			}
		}
		return "", fmt.Errorf("render: asset 路径 %q 不在白名单根内", raw)
	}
	clean := filepath.Clean("/" + raw) // 强制相对词形起点（前导 / 仅作 clean 锚，随即剥离）
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" {
		return "", fmt.Errorf("render: asset 路径为空")
	}
	for _, root := range safe {
		abs := filepath.Clean(filepath.Join(root, clean))
		rel, rerr := filepath.Rel(root, abs)
		if rerr != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		return abs, nil
	}
	return "", fmt.Errorf("render: asset 路径 %q 不在白名单根内", raw)
}
