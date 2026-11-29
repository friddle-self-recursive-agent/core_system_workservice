// Package webdistsync —— 前端 dist 同步闸（issue #110，2026-11-29 用户实证）的纯判定核心。
//
// 背景：#80 等前端 issue 源码已实现、test 全绿，但 dsh 挂载的 dist 是旧产物
// （11-28 20:50，零 data-rn-logs）——用户打开 GUI 看不到新功能。根因是
// 「web/dist 构建产物 → dsh 挂载 dist」没有硬闸：源码上线≠部署面更新。
//
// 本包只放**可单测的判定与留痕格式**（无外部 I/O 副作用、不翻转任何运行行为）：
//   - FileMD5 / FileStates：产物指纹采集（读失败显式 error，不把零值当成功）；
//   - Decide：幂等判定（源/目标产物 md5 全一致→noop，任一不同/缺失→sync）；
//   - AggregateMD5：产物集合的单一指纹（审计行只记一行）；
//   - BackupDir：备份目录命名（时间戳+源指纹，唯一可追溯）；
//   - TraceEvent：同步审计行（JSON 一行，动作/md5/commit/dry-run 字段固定）；
//   - FeaturePresent：「部署面 GUI 可复现」的 dist 特征词判据（HTTP 取 dist 同口径）。
//
// 执行体 deploy/web-dist-sync.sh 消费本包同款 md5 语义：脚本负责 build/cp/restart，
// 本包负责「该不该动、动了怎么记」的判定。dry-run 只置标记、不产生任何写入。
package webdistsync

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Action 同步动作枚举（noop=幂等重入不动，sync=需同步后重载）。
type Action string

const (
	ActionNoop Action = "noop"
	ActionSync Action = "sync"
)

// FileState 单产物指纹。MD5=hex 串；缺失文件时 MD5 为空串（参与判定=需同步）。
type FileState struct {
	Name string `json:"name"`
	MD5  string `json:"md5"`
	Size int64  `json:"size"`
}

// Decision 同步决策（幂等/留痕/dry-run 共用同一套判定）。
type Decision struct {
	Action       Action   `json:"action"`
	Reason       string   `json:"reason"`
	Changed      []string `json:"changed,omitempty"`
	SourceMD5    string   `json:"source_md5"`
	TargetMD5    string   `json:"target_md5"`
	SourceCommit string   `json:"source_commit,omitempty"`
	DryRun       bool     `json:"dry_run"`
}

// FileMD5 计算文件 md5（十六进制）。读失败=显式 error——调用方不得把空指纹当「已同步」。
func FileMD5(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := md5.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// FileStates 采集目录下一组产物的指纹，按名字排序（判定/审计稳定）。
// 缺失文件也占一行（MD5=""），使「目标缺产物」被判为 sync 而非静默跳过；
// 真实读错误（权限/坏盘）显式返回，不吞。
func FileStates(dir string, names []string) ([]FileState, error) {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	out := make([]FileState, 0, len(sorted))
	for _, name := range sorted {
		sum, size, err := FileMD5(filepath.Join(dir, name))
		if err != nil {
			if os.IsNotExist(err) {
				out = append(out, FileState{Name: name})
				continue
			}
			return nil, fmt.Errorf("指纹采集 %s: %w", filepath.Join(dir, name), err)
		}
		out = append(out, FileState{Name: name, MD5: sum, Size: size})
	}
	return out, nil
}

// AggregateMD5 集合指纹：按名字排序后拼 `name:md5;` 再取 md5，空指纹参与拼接
// （「缺文件」与「有文件」指纹必不同）。空集返回空串。
func AggregateMD5(states []FileState) string {
	if len(states) == 0 {
		return ""
	}
	cp := append([]FileState(nil), states...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Name < cp[j].Name })
	var b strings.Builder
	for _, s := range cp {
		fmt.Fprintf(&b, "%s:%s;", s.Name, s.MD5)
	}
	return MD5String(b.String())
}

// MD5String 字符串的 md5 hex（审计/备份命名共用，无安全用途——仅指纹）。
func MD5String(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Decide 幂等判定：逐个源产物比对目标同名产物，任一缺失或 md5 不同=需同步；
// 全部一致=noop（重复执行不备份、不重载）。dryRun 只改标记，不改判定结果。
func Decide(src, dst []FileState, dryRun bool) Decision {
	srcMD5, dstMD5 := AggregateMD5(src), AggregateMD5(dst)
	d := Decision{
		Action:    ActionNoop,
		Reason:    "源/目标产物 md5 全一致（幂等重入：不动 dist、不重载 dsh）",
		SourceMD5: srcMD5,
		TargetMD5: dstMD5,
		DryRun:    dryRun,
	}
	if len(src) == 0 {
		d.Reason = "源 dist 无产物（构建产物缺席）——不触发同步"
		return d
	}
	byName := make(map[string]FileState, len(dst))
	for _, s := range dst {
		byName[s.Name] = s
	}
	for _, s := range src {
		t, ok := byName[s.Name]
		if !ok || t.MD5 != s.MD5 {
			d.Action = ActionSync
			d.Changed = append(d.Changed, s.Name)
		}
	}
	if d.Action == ActionSync {
		d.Reason = fmt.Sprintf("%d 个产物指纹不一致或缺失：%s（需备份→同步→重载 dsh）",
			len(d.Changed), strings.Join(d.Changed, ", "))
	}
	return d
}

// BackupDir 备份目录名：UTC 时间戳 + 源集合指纹前 8 位，唯一且可从审计行回溯。
func BackupDir(base string, now time.Time, sourceMD5 string) string {
	short := sourceMD5
	if len(short) > 8 {
		short = short[:8]
	}
	if short == "" {
		short = "nosrc"
	}
	return filepath.Join(base, now.UTC().Format("20060102T150405Z")+"-"+short)
}

// TraceEvent 同步审计行（一行 JSON；字段固定，机器可消费，失败也要留痕）。
type TraceEvent struct {
	Event           string `json:"event"`             // web-dist-sync
	At              string `json:"at"`                // RFC3339 UTC
	Action          string `json:"action"`            // noop / sync / failed
	SourceMD5       string `json:"source_md5"`        // 源集合指纹
	TargetMD5Before string `json:"target_md5_before"` // 同步前目标集合指纹
	TargetMD5After  string `json:"target_md5_after"`  // 同步后目标集合指纹（noop=同 before）
	SourceCommit    string `json:"source_commit"`     // 源仓 commit（对账锚）
	DryRun          bool   `json:"dry_run"`           // dry-run 不写入任何产物
	Detail          string `json:"detail,omitempty"`  // 人读补充（原因/失败点）
}

// Line 序列化为单行 JSON（末尾无换行，由调用方决定换行/落盘方式）。
func (e TraceEvent) Line() (string, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// NewTraceEvent 由决策构造审计行（at 由调用方注入便于单测钉死时间）。
func NewTraceEvent(at time.Time, d Decision, targetAfter string, detail string) TraceEvent {
	return TraceEvent{
		Event:           "web-dist-sync",
		At:              at.UTC().Format(time.RFC3339),
		Action:          string(d.Action),
		SourceMD5:       d.SourceMD5,
		TargetMD5Before: d.TargetMD5,
		TargetMD5After:  targetAfter,
		SourceCommit:    d.SourceCommit,
		DryRun:          d.DryRun,
		Detail:          detail,
	}
}

// FailedTraceEvent 失败审计行（fail-loud：失败显式告警 + 留痕，不静默吞）。
func FailedTraceEvent(at time.Time, sourceCommit, detail string) TraceEvent {
	return TraceEvent{
		Event:           "web-dist-sync",
		At:              at.UTC().Format(time.RFC3339),
		Action:          "failed",
		SourceCommit:    sourceCommit,
		TargetMD5Before: "",
		TargetMD5After:  "",
		Detail:          detail,
	}
}

// FeaturePresent 检查 dist 文本是否含全部特征词（「部署面 GUI 可复现」判据；
// HTTP 取 dist 正文后同一函数判定）。返回 (全命中, 缺失词列表)；空词忽略。
func FeaturePresent(content []byte, words ...string) (bool, []string) {
	text := string(content)
	var missing []string
	for _, w := range words {
		if w == "" {
			continue
		}
		if !strings.Contains(text, w) {
			missing = append(missing, w)
		}
	}
	return len(missing) == 0, missing
}
