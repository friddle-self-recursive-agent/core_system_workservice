// store.go —— global Skill 文件存储（issue #261：控制台 Skill 面）。
//
// 用户裁决（2026-12-02）：`#/network` 位置要的是 Skill 面——对话式沉淀 + global skill
// 清单/启停，不是镜像源配置。本文件只做**全局技能目录**的读写与解析（SKILL.md 词形），
// 零编造：目录未接线=面缺席（503）；文件损坏=跳过并在列表里如实缺失，不伪造技能。
//
// SKILL.md 词形（frontmatter + 正文步骤）：
//
//	---
//	name: patrol-drift
//	description: 每日巡检漂移并出建议
//	when: 巡检/漂移分析
//	source: global
//	enabled: true
//	updatedAt: 2026-12-02T16:00:00Z
//	---
//	# 步骤
//	1. 读最近运行记录
//	2. …
package skill

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ErrNotFound 技能不在册（API 404；与目录未接线 503 分立）。
var ErrNotFound = errors.New("skill: 技能不在册")

// ErrInvalid 技能名/正文不合法（API 400）。
var ErrInvalid = errors.New("skill: 技能不合法")

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Entry 一条 global skill（frontmatter 字段 + 正文）。
type Entry struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
	When        string `yaml:"when,omitempty" json:"when,omitempty"`
	Source      string `yaml:"source,omitempty" json:"source,omitempty"`
	Tags        []string `yaml:"tags,omitempty" json:"tags,omitempty"`   // 技能标签（记忆系统/相关度用；缺省空=不打标）
	Enabled     bool   `yaml:"enabled" json:"enabled"`
	UpdatedAt   string `yaml:"updatedAt,omitempty" json:"updatedAt,omitempty"`
	Body        string `yaml:"-" json:"body,omitempty"`
	// ParseError 单文件解析失败原因（列表行可见——不把坏文件伪装成空技能）。
	ParseError string `yaml:"-" json:"parseError,omitempty"`

	// —— Provider 契约缓存面（provider.md 规则 8 / skill.md 来源二，2026-12-03）——
	// 「能力→Provider→Skill 缓存」：可复用工具能力先以 Provider 登记，首次成功调用后沉淀为
	// Skill（注入提示+成功调用示例）。下面六字段是**缓存出处**，只在 origin=provider-cache
	// 的条目上出现；人写/对话沉淀的条目留空=不参与 Provider 变更自动失效（缓存不是真相，
	// 但手写经验不是 Provider 的派生品）。
	Provider   string `yaml:"provider,omitempty" json:"provider,omitempty"`     // 出处 Provider 名（能力登记处）
	SourceOps  string `yaml:"sourceOps,omitempty" json:"sourceOps,omitempty"`   // 出处工具 op（connector/op 或裸 op 名）
	Origin     string `yaml:"origin,omitempty" json:"origin,omitempty"`         // provider-cache | dialogue | human（空=human）
	ProviderRv int64  `yaml:"providerRv,omitempty" json:"providerRv,omitempty"` // 沉淀时 Provider 的 resourceVersion（比对失效用）
	CachedAt   string `yaml:"cachedAt,omitempty" json:"cachedAt,omitempty"`     // 沉淀时刻（RFC3339）
	// Stale 缓存失效标记（Provider 契约变更/版本升级/TTL 到期）：失效条目不进 PromptSection，
	// 但**保留证据**（列表可见 stale+reason+at），可人工复核后删除或重新沉淀覆盖。
	Stale       bool   `yaml:"stale,omitempty" json:"stale,omitempty"`
	StaleReason string `yaml:"staleReason,omitempty" json:"staleReason,omitempty"`
	StaleAt     string `yaml:"staleAt,omitempty" json:"staleAt,omitempty"`
}

// DryRun 试跑投影（只展示「它会怎么执行」，不真的跑）。
type DryRun struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Steps   []string `json:"steps"`
	Note    string   `json:"note"`
}

// FileStore 全局技能目录（<dir>/<name>.md）。
type FileStore struct {
	Dir string
	now func() time.Time
}

// NewFileStore 构建目录存储（dir 空=未接线）。
func NewFileStore(dir string) *FileStore {
	return &FileStore{Dir: strings.TrimSpace(dir), now: time.Now}
}

// Configured 目录是否接线。
func (s *FileStore) Configured() bool { return s != nil && s.Dir != "" }

// ValidName 技能名规则（小写字母/数字/连字符，1-64）。
func ValidName(name string) bool { return nameRe.MatchString(strings.TrimSpace(name)) }

func (s *FileStore) pathOf(name string) string { return filepath.Join(s.Dir, name+".md") }

// List 全量清单（按 name 排序；坏文件带 ParseError 行，不静默丢）。
func (s *FileStore) List() ([]Entry, error) {
	if !s.Configured() {
		return nil, nil
	}
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, err
	}
	out := make([]Entry, 0, len(ents))
	for _, de := range ents {
		if de.IsDir() || !strings.HasSuffix(strings.ToLower(de.Name()), ".md") {
			continue
		}
		name := strings.TrimSuffix(de.Name(), filepath.Ext(de.Name()))
		raw, err := os.ReadFile(filepath.Join(s.Dir, de.Name()))
		if err != nil {
			out = append(out, Entry{Name: name, Source: "global", ParseError: err.Error()})
			continue
		}
		e, err := parseEntry(name, string(raw))
		if err != nil {
			out = append(out, Entry{Name: name, Source: "global", ParseError: err.Error()})
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Get 单条技能（不含正文时也返回，正文在 Body）。
func (s *FileStore) Get(name string) (*Entry, error) {
	if !s.Configured() {
		return nil, ErrNotFound
	}
	name = strings.TrimSpace(name)
	if !ValidName(name) {
		return nil, fmt.Errorf("%w: 名称只允许小写字母/数字/连字符", ErrInvalid)
	}
	raw, err := os.ReadFile(s.pathOf(name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	e, err := parseEntry(name, string(raw))
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// Save 落盘（创建或覆盖；rv 由文件句柄原子替换保证，不做跨进程乐观锁）。
func (s *FileStore) Save(e Entry) (*Entry, error) {
	if !s.Configured() {
		return nil, ErrNotFound
	}
	e.Name = strings.TrimSpace(e.Name)
	if !ValidName(e.Name) {
		return nil, fmt.Errorf("%w: 名称只允许小写字母/数字/连字符（1-64）", ErrInvalid)
	}
	e.Body = strings.TrimSpace(e.Body)
	if e.Body == "" {
		return nil, fmt.Errorf("%w: 正文步骤不能为空", ErrInvalid)
	}
	if strings.TrimSpace(e.Description) == "" {
		e.Description = firstLine(e.Body)
	}
	if strings.TrimSpace(e.Source) == "" {
		e.Source = "global"
	}
	// 新建技能缺省启用（零值 false 是「调用方没表态」，不是「要停用」；停用走 SetEnabled）。
	if _, statErr := os.Stat(s.pathOf(e.Name)); errors.Is(statErr, os.ErrNotExist) && !e.Enabled {
		e.Enabled = true
	}
	e.UpdatedAt = s.now().UTC().Format(time.RFC3339)
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return nil, err
	}
	p := s.pathOf(e.Name)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(renderEntry(e)), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return &e, nil
}

// SetEnabled 启停（只改 frontmatter，正文原样保留）。
func (s *FileStore) SetEnabled(name string, enabled bool) (*Entry, error) {
	e, err := s.Get(name)
	if err != nil {
		return nil, err
	}
	e.Enabled = enabled
	return s.Save(*e)
}

// Draft 由自然语言需求生成 SKILL.md 草稿骨架（不执行、不落盘——人审后再 Save）。
// 这是「对话式创建」的服务端整理段：把需求拆成场景/触发/步骤三段，缺口显式留给作者补。
func Draft(name, requirement string) Entry {
	name = strings.TrimSpace(name)
	req := strings.TrimSpace(requirement)
	if !ValidName(name) {
		name = "skill-draft"
	}
	if req == "" {
		req = "（未填写需求——请补一句这条流程要解决什么）"
	}
	first := firstLine(req)
	steps := requirementSteps(req)
	var b strings.Builder
	b.WriteString("# " + name + "\n\n## 适用场景\n" + req + "\n\n")
	b.WriteString("## 触发条件\n- 任务与「" + first + "」相关时启用\n\n")
	b.WriteString("## 步骤\n")
	for i, st := range steps {
		b.WriteString(fmt.Sprintf("%d. %s\n", i+1, st))
	}
	b.WriteString("\n## 验收\n- 执行后复核结果，并在会话回写里记录实际改动面\n")
	return Entry{
		Name:        name,
		Description: first,
		When:        first,
		Source:      "global",
		Enabled:     true,
		Body:        strings.TrimSpace(b.String()),
	}
}

// Draft 目录口面适配（API 注入面要求方法形态；纯函数见包级 Draft）。
func (s *FileStore) Draft(name, requirement string) Entry { return Draft(name, requirement) }

// DryRun 试跑一次：只把正文里的步骤抽出来投影，不执行任何动作。
func (s *FileStore) DryRun(name string) (*DryRun, error) {
	e, err := s.Get(name)
	if err != nil {
		return nil, err
	}
	return &DryRun{
		Name: e.Name, Enabled: e.Enabled, Steps: requirementSteps(e.Body),
		Note: "dry-run 只展示步骤，不执行动作；启停以 agent 注入面为准。",
	}, nil
}

// PromptSection 注入段（只含启用技能；disable 后下一次 ContextPack 立刻不可见）。
// 单条正文裁剪到 maxBody 字符，防技能库膨胀吃掉上下文预算。
func (s *FileStore) PromptSection(maxBody int) string {
	if !s.Configured() {
		return ""
	}
	rows, err := s.List()
	if err != nil {
		return ""
	}
	if maxBody <= 0 {
		maxBody = 2000
	}
	var b strings.Builder
	for _, e := range rows {
		if !e.Enabled || e.ParseError != "" {
			continue
		}
		// 失效缓存不注入（provider.md 规则 8「Provider 契约变更 → 对应 Skill 默认作废；
		// Skill 是缓存不是真相」）：留着证据在清单里，但不拿过期经验指导执行。
		if e.Stale {
			continue
		}
		body := clipRunes(strings.TrimSpace(e.Body), maxBody)
		if body != strings.TrimSpace(e.Body) {
			body += "\n…（截断）"
		}
		b.WriteString("- " + e.Name)
		if e.Description != "" {
			b.WriteString("：" + e.Description)
		}
		if e.When != "" {
			b.WriteString("（适用：" + e.When + "）")
		}
		b.WriteString("\n" + body + "\n")
	}
	return b.String()
}

/* ---------------------------------------------------------------- 解析 */

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	When        string `yaml:"when"`
	Source      string `yaml:"source"`
	Tags        []string `yaml:"tags"`
	Enabled     *bool  `yaml:"enabled"`
	UpdatedAt   string `yaml:"updatedAt"`

	// Provider 契约缓存出处（provider.md 规则 8；空=非缓存条目，序列化时省缺省键）
	Provider    string `yaml:"provider,omitempty"`
	SourceOps   string `yaml:"sourceOps,omitempty"`
	Origin      string `yaml:"origin,omitempty"`
	ProviderRv  int64  `yaml:"providerRv,omitempty"`
	CachedAt    string `yaml:"cachedAt,omitempty"`
	Stale       bool   `yaml:"stale,omitempty"`
	StaleReason string `yaml:"staleReason,omitempty"`
	StaleAt     string `yaml:"staleAt,omitempty"`
}

func parseEntry(fallbackName, raw string) (Entry, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	e := Entry{Name: fallbackName, Source: "global", Enabled: true}
	body := raw
	if strings.HasPrefix(raw, "---\n") {
		rest := raw[len("---\n"):]
		end := strings.Index(rest, "\n---")
		if end < 0 {
			return e, fmt.Errorf("%w: frontmatter 未闭合", ErrInvalid)
		}
		fm := rest[:end]
		body = rest[end+len("\n---"):]
		body = strings.TrimPrefix(body, "\n")
		var f frontmatter
		if err := yaml.Unmarshal([]byte(fm), &f); err != nil {
			return e, fmt.Errorf("%w: frontmatter 解析失败: %v", ErrInvalid, err)
		}
		if strings.TrimSpace(f.Name) != "" {
			e.Name = strings.TrimSpace(f.Name)
		}
		e.Description, e.When, e.Source, e.UpdatedAt = f.Description, f.When, f.Source, f.UpdatedAt
		e.Tags = f.Tags
		e.Provider, e.SourceOps, e.Origin = strings.TrimSpace(f.Provider), strings.TrimSpace(f.SourceOps), strings.TrimSpace(f.Origin)
		e.ProviderRv, e.CachedAt = f.ProviderRv, f.CachedAt
		e.Stale, e.StaleReason, e.StaleAt = f.Stale, f.StaleReason, f.StaleAt
		if f.Enabled != nil {
			e.Enabled = *f.Enabled
		}
	}
	if e.Source == "" {
		e.Source = "global"
	}
	e.Body = strings.TrimSpace(body)
	if e.Description == "" {
		e.Description = firstLine(e.Body)
	}
	return e, nil
}

// RenderEntry 渲染 SKILL.md（frontmatter + 正文；API 预览与落盘同一份词形）。
func RenderEntry(e Entry) string { return renderEntry(e) }

func renderEntry(e Entry) string {
	enabled := e.Enabled
	f := frontmatter{
		Name: e.Name, Description: e.Description, When: e.When,
		Source: e.Source, Enabled: &enabled, UpdatedAt: e.UpdatedAt, Tags: e.Tags,
		Provider: e.Provider, SourceOps: e.SourceOps, Origin: e.Origin,
		ProviderRv: e.ProviderRv, CachedAt: e.CachedAt,
		Stale: e.Stale, StaleReason: e.StaleReason, StaleAt: e.StaleAt,
	}
	fm, err := yaml.Marshal(f)
	if err != nil {
		fm = []byte("name: " + e.Name + "\n")
	}
	return "---\n" + string(fm) + "---\n\n" + strings.TrimSpace(e.Body) + "\n"
}

// clipRunes 按 rune 截断（多字节正文不切坏 UTF-8）。
func clipRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func firstLine(s string) string {
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(strings.TrimLeft(ln, "#-*0123456789. "))
		if ln != "" {
			return ln
		}
	}
	return ""
}

// requirementSteps 从正文/需求抽取步骤：优先编号/项目符号行；没有就按句号/换行切。
func requirementSteps(s string) []string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		for _, p := range []string{"- ", "* ", "• "} {
			if strings.HasPrefix(t, p) {
				t = strings.TrimSpace(strings.TrimPrefix(t, p))
				break
			}
		}
		t = strings.TrimSpace(regexp.MustCompile(`^\d+[.)]\s*`).ReplaceAllString(t, ""))
		if t != "" {
			out = append(out, t)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '。' || r == '；' || r == ';' || r == '\n' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return []string{"读当前状态与相关上下文", "执行这条流程", "复核结果并记录"}
	}
	return out
}
