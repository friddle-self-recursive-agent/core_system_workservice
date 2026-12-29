// Package report implements the generic runtime Report pipeline.
//
// Runtime reports are run/plan/loop-scoped evidence and triggers (DiffReport,
// BugReport, AssistantReport, PrecheckReport, AcceptanceReport, StageReport,
// StateReport, ConvergenceReport, ...). They describe a change, problem or
// verification result and drive system state transitions. They are NOT
// documents: reports have no document version/status and are never final
// design documents. ChangePlan orchestrates and references reports; it does
// not own a second report status. Every report is idempotent by a deterministic
// name derived from its identity, and can link run / plan / loop / revision.
package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	Kind = schemelib.KindReport

	TypeDiff         = "DiffReport"
	TypeBug          = "BugReport"
	TypeAssistant    = "AssistantReport"
	TypePrecheck     = "PrecheckReport"
	TypeAcceptance   = "AcceptanceReport"
	TypeStage        = "StageReport"
	TypeState        = "StateReport"
	TypeConvergence  = "ConvergenceReport"
	TypeStatus       = "StatusReport"
	FieldManagerAuto = "system:report"
)

// Spec is the typed report body. Extensible: unknown Type values remain valid
// as long as they are non-empty; known types receive dedicated behavior in the
// lifecycle pipeline.
type Spec struct {
	Type      string         `json:"type" yaml:"type"`
	Alias     string         `json:"alias,omitempty" yaml:"alias,omitempty"`
	System    string         `json:"system,omitempty" yaml:"system,omitempty"`
	Target    string         `json:"target,omitempty" yaml:"target,omitempty"`
	Source    string         `json:"source,omitempty" yaml:"source,omitempty"`
	Run       int64          `json:"run,omitempty" yaml:"run,omitempty"`
	Plan      string         `json:"plan,omitempty" yaml:"plan,omitempty"`
	Loop      string         `json:"loop,omitempty" yaml:"loop,omitempty"`
	Stage     string         `json:"stage,omitempty" yaml:"stage,omitempty"`
	Action    string         `json:"action,omitempty" yaml:"action,omitempty"`
	Revision  string         `json:"revision,omitempty" yaml:"revision,omitempty"`
	Outcome   string         `json:"outcome,omitempty" yaml:"outcome,omitempty"`
	Verdict   string         `json:"verdict,omitempty" yaml:"verdict,omitempty"`
	Summary   string         `json:"summary" yaml:"summary"`
	Evidence  []string       `json:"evidence,omitempty" yaml:"evidence,omitempty"`
	Diff      map[string]any `json:"diff,omitempty" yaml:"diff,omitempty"`
	CreatedAt string         `json:"createdAt,omitempty" yaml:"createdAt,omitempty"`
}

// WithWriteAccess marks the context as allowed to write scoped runtime
// reports; callers that already set repository document access keep it.
func WithWriteAccess(ctx context.Context) context.Context {
	return repository.WithDocumentAccess(ctx, "system:report", func(_, action string) bool {
		return action == "read" || action == "write"
	})
}

// Writer is the repository subset required to persist reports.
type Writer interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
	Write(ctx context.Context, o *repository.Object, fieldManager, reasonRef string) (int64, string, error)
}

// Body renders a Report object.
func Body(scope, name string, spec Spec) *repository.Object {
	if strings.TrimSpace(spec.Alias) == "" {
		spec.Alias = AliasOf(spec)
	}
	if spec.CreatedAt == "" {
		spec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	doc := map[string]any{
		schemelib.EnvelopeFieldApiVersion: "core/v1",
		schemelib.EnvelopeFieldKind:       Kind,
		schemelib.EnvelopeFieldMetadata:   map[string]any{"scope": scope, "name": name},
		schemelib.EnvelopeFieldSpec:       spec,
	}
	raw, _ := yaml.Marshal(doc)
	return &repository.Object{Kind: Kind, Scope: scope, Name: name, Content: raw}
}

// Parse reads a Report spec from a stored object.
func Parse(raw []byte) (Spec, bool) {
	var doc struct {
		Spec Spec `yaml:"spec"`
	}
	if yaml.Unmarshal(raw, &doc) != nil {
		return Spec{}, false
	}
	spec := doc.Spec
	spec.Type = strings.TrimSpace(spec.Type)
	spec.Alias = strings.TrimSpace(spec.Alias)
	spec.System = strings.TrimSpace(spec.System)
	spec.Target = strings.TrimSpace(spec.Target)
	spec.Source = strings.TrimSpace(spec.Source)
	spec.Summary = strings.TrimSpace(spec.Summary)
	spec.Plan = strings.TrimSpace(spec.Plan)
	spec.Loop = strings.TrimSpace(spec.Loop)
	spec.Stage = strings.TrimSpace(spec.Stage)
	spec.Outcome = strings.TrimSpace(spec.Outcome)
	spec.Verdict = strings.TrimSpace(spec.Verdict)
	if spec.Type == "" || spec.Summary == "" {
		return spec, false
	}
	// Allow the pipeline to accept an existing object where "run" was stored
	// as a string by an external writer; keep numeric values authoritative.
	if spec.Run < 0 {
		spec.Run = 0
	}
	if spec.Alias == "" {
		spec.Alias = AliasOf(spec)
	}
	return spec, true
}

// Object parses a stored Report object.
func Object(o *repository.Object) (Spec, bool) {
	if o == nil || o.Kind != Kind {
		return Spec{}, false
	}
	return Parse(o.Content)
}

var validType = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

// ValidType reports whether a report type name is safe for object naming.
func ValidType(t string) bool { return validType.MatchString(strings.TrimSpace(t)) }

// TypeLabel returns the human-readable report kind used in aliases.
func TypeLabel(typ string) string {
	switch strings.TrimSpace(typ) {
	case TypeDiff:
		return "文档差异"
	case TypeBug:
		return "缺陷报告"
	case TypeAssistant:
		return "协作报告"
	case TypePrecheck:
		return "预验报告"
	case TypeAcceptance:
		return "验收报告"
	case TypeStage:
		return "阶段报告"
	case TypeState:
		return "状态报告"
	case TypeConvergence:
		return "收敛报告"
	case TypeDaily:
		return "工作流日报"
	case TypeStatus:
		return "状态汇总"
	default:
		if typ = strings.TrimSpace(typ); typ != "" {
			return typ
		}
		return "报告"
	}
}

func aliasWord(word string, labels map[string]string) string {
	word = strings.TrimSpace(word)
	if label, ok := labels[strings.ToLower(word)]; ok {
		return label
	}
	return word
}

var stageAliasWords = map[string]string{
	"document": "文档", "bootstrap": "初始化", "development": "开发",
	"deployment": "发布", "verification": "验收", "operations": "运维",
}

var statusAliasWords = map[string]string{
	"succeeded": "已完成", "success": "已完成", "passed": "通过", "pass": "通过",
	"failed": "失败", "fail": "失败", "error": "失败", "blocked": "受阻",
	"running": "运行中", "pending": "待执行", "waiting": "等待中", "skipped": "跳过",
	"insync": "已同步", "syncing": "同步中", "outofsync": "未同步",
	"design": "设计中", "disable": "已停用", "predelete": "待删除",
	"delete": "已删除", "depending": "等待协助", "awaitingevidence": "待证据",
	"committed": "已提交", "converged": "已收敛", "completed": "已完成",
}

func aliasTarget(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if parts := strings.Split(target, "/"); len(parts) > 0 {
		if base := strings.TrimSpace(parts[len(parts)-1]); base != "" {
			return base
		}
	}
	return target
}

func aliasInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case uint64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func clipAlias(text string, limit int) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" || limit <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-1]) + "…"
}

// AliasOf returns a stable human-readable label for a report. Explicit aliases
// win; otherwise the alias is derived from the structured identity so older
// reports without spec.alias are still readable without a data migration.
func AliasOf(s Spec) string {
	if alias := clipAlias(s.Alias, 100); alias != "" {
		return alias
	}
	label := TypeLabel(s.Type)
	system := strings.TrimSpace(s.System)
	target := strings.TrimSpace(s.Target)
	parts := make([]string, 0, 4)
	runPart := ""
	if s.Run > 0 {
		runPart = "#" + strconv.FormatInt(s.Run, 10)
	}
	switch s.Type {
	case TypeDiff:
		path := ""
		added, removed := 0, 0
		if s.Diff != nil {
			if v, ok := s.Diff["path"].(string); ok {
				path = strings.TrimSpace(v)
			}
			added = aliasInt(s.Diff["added"])
			removed = aliasInt(s.Diff["removed"])
		}
		if path == "" {
			path = aliasTarget(target)
		}
		if path != "" {
			parts = append(parts, aliasTarget(path))
		} else if system != "" {
			parts = append(parts, system)
		}
		if added > 0 || removed > 0 {
			parts = append(parts, fmt.Sprintf("+%d/-%d", added, removed))
		}
	case TypeStage:
		if stage := aliasWord(s.Stage, stageAliasWords); stage != "" {
			parts = append(parts, stage)
		}
		if system == "" {
			system = aliasTarget(target)
		}
		if system != "" {
			parts = append(parts, system)
		}
		if runPart != "" {
			parts = append(parts, runPart)
		}
		state := strings.TrimPrefix(s.Action, "stage:")
		if s.Action == "run" || strings.EqualFold(s.Outcome, "running") {
			parts = append(parts, "运行中")
		} else if state != "" {
			parts = append(parts, aliasWord(state, statusAliasWords))
		} else if s.Outcome != "" {
			parts = append(parts, aliasWord(s.Outcome, statusAliasWords))
		}
	case TypeAcceptance, TypePrecheck:
		if system != "" {
			parts = append(parts, system)
		}
		if runPart != "" {
			parts = append(parts, runPart)
		}
		if s.Outcome != "" && !(s.Type == TypePrecheck && strings.EqualFold(s.Outcome, "running")) {
			parts = append(parts, aliasWord(s.Outcome, statusAliasWords))
		}
	case TypeState, TypeConvergence, TypeStatus:
		if system != "" {
			parts = append(parts, system)
		} else if target != "" {
			parts = append(parts, aliasTarget(target))
		}
		if s.Outcome != "" {
			parts = append(parts, aliasWord(s.Outcome, statusAliasWords))
		}
	case TypeAssistant:
		if system != "" {
			parts = append(parts, system)
		}
		if action := strings.TrimSpace(s.Action); action != "" {
			parts = append(parts, aliasWord(action, statusAliasWords))
		}
		if source := strings.TrimSpace(s.Source); source != "" {
			parts = append(parts, "来源 "+source)
		}
	default:
		if system != "" {
			parts = append(parts, system)
		} else if target != "" {
			parts = append(parts, aliasTarget(target))
		}
		if runPart != "" {
			parts = append(parts, runPart)
		}
		if s.Outcome != "" {
			parts = append(parts, aliasWord(s.Outcome, statusAliasWords))
		}
		if len(parts) == 0 && strings.TrimSpace(s.Summary) != "" {
			parts = append(parts, s.Summary)
		}
	}
	parts = uniqueAliasParts(parts)
	if len(parts) == 0 {
		return clipAlias(label, 100)
	}
	return clipAlias(label+" · "+strings.Join(parts, " · "), 100)
}

func uniqueAliasParts(parts []string) []string {
	seen := make(map[string]bool, len(parts))
	out := parts[:0]
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

// Validate rejects malformed reports while keeping types extensible.
func ValidateSpec(s Spec) error {
	if !ValidType(s.Type) {
		return errors.New("报告类型无效（需以字母开头，仅含字母、数字、下划线和短横线）")
	}
	if strings.TrimSpace(s.Summary) == "" {
		return errors.New("报告需要摘要 summary")
	}
	if len([]rune(strings.TrimSpace(s.Alias))) > 160 {
		return errors.New("报告别名过长（最多 160 字符）")
	}
	if strings.TrimSpace(s.Type) == TypeDaily {
		return validateDaily(s)
	}
	return nil
}

func typePrefix(typ string) string {
	switch typ {
	case TypeDiff:
		return "diff"
	case TypeBug:
		return "bug"
	case TypeAssistant:
		return "assistant"
	case TypePrecheck:
		return "precheck"
	case TypeAcceptance:
		return "acceptance"
	case TypeStage:
		return "stage"
	case TypeState:
		return "state"
	case TypeConvergence:
		return "converge"
	case TypeStatus:
		return "status"
	}
	var b strings.Builder
	for _, r := range strings.ToLower(typ) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "-._")
	if out == "" {
		return "report"
	}
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func hashName(prefix string, parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + "-" + hex.EncodeToString(h[:])[:16]
}

// NameForDiff is the deterministic idempotency name for a document DiffReport.
// It depends only on the committed target and revision so the apply event
// handler and the report writer agree on the same reference before persistence.
func NameForDiff(target, revision string) string {
	return hashName("diff", TypeDiff, target, revision)
}

// RefForDiff returns the object reference of a document DiffReport.
func RefForDiff(target, revision string) string {
	return Kind + "/global/" + NameForDiff(target, revision)
}

// NameOf returns the deterministic idempotency name for any report spec.
func NameOf(s Spec) string {
	if s.Type == TypeDiff {
		return NameForDiff(s.Target, s.Revision)
	}
	run := strconv.FormatInt(s.Run, 10)
	if run == "0" {
		run = ""
	}
	return hashName(typePrefix(s.Type), s.Type, s.System, s.Target, s.Source, s.Revision,
		s.Plan, s.Loop, s.Stage, s.Action, s.Outcome, s.Verdict, run, s.Summary)
}

// Record persists a report idempotently and returns its object reference
// (Report/global/<name>). Repeating the same identity is a no-op.
func Record(ctx context.Context, repo Writer, spec Spec) (string, error) {
	if repo == nil {
		return "", errors.New("报告写入面不可用")
	}
	if err := ValidateSpec(spec); err != nil {
		return "", err
	}
	spec.Type = strings.TrimSpace(spec.Type)
	if spec.Type == TypeDaily {
		version, err := DailyRuleVersion(ctx, repo)
		if err != nil {
			return "", err
		}
		if spec.Evidence[0] != version {
			return "", errors.New("日报验收规则已变化，请重新核对")
		}
	}
	spec.Summary = strings.TrimSpace(spec.Summary)
	if spec.CreatedAt == "" {
		spec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if spec.Diff == nil {
		// keep omitempty semantics stable
	}
	scope := "global"
	name := NameOf(spec)
	ref := Kind + "/" + scope + "/" + name
	if _, err := repo.Get(ctx, Kind, scope, name); err == nil {
		return ref, nil
	} else if !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrNotRegistered) {
		return "", err
	}
	obj := Body(scope, name, spec)
	if _, _, err := repo.Write(ctx, obj, FieldManagerAuto, "report:"+spec.Type); err != nil {
		return "", fmt.Errorf("记录报告 %s: %w", spec.Type, err)
	}
	return ref, nil
}

// DiffInput describes a committed document change for a DiffReport.
type DiffInput struct {
	Repo      string
	Path      string
	Action    string
	FromSha   string
	ToSha     string
	Old       []byte
	New       []byte
	Field     string
	ReasonRef string
	Source    string
}

// DiffCounts returns a compact line delta for report summaries.
func DiffCounts(oldContent, newContent []byte) (added, removed int) {
	oldLines := splitLines(oldContent)
	newLines := splitLines(newContent)
	if len(oldContent) == 0 {
		return len(newLines), 0
	}
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	removed = len(oldLines) - prefix - suffix
	added = len(newLines) - prefix - suffix
	if added < 0 {
		added = 0
	}
	if removed < 0 {
		removed = 0
	}
	return added, removed
}

func splitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// RecordDiff writes the DiffReport produced by a document apply. It records the
// diff relative to the previously effective version and returns the report ref.
func RecordDiff(ctx context.Context, repo Writer, in DiffInput) (string, error) {
	if repo == nil {
		return "", errors.New("报告写入面不可用")
	}
	action := in.Action
	if action == "" {
		action = "update"
	}
	if action == "create" || in.FromSha == "" {
		action = "create"
	}
	target := "DesignDoc/" + in.Repo + "/" + in.Path
	added, removed := DiffCounts(in.Old, in.New)
	summary := fmt.Sprintf("%s %s（+%d/-%d）", action, target, added, removed)
	diff := map[string]any{
		"path": in.Path, "repo": in.Repo, "action": action,
		"from": in.FromSha, "to": in.ToSha, "added": added, "removed": removed,
	}
	spec := Spec{
		Type: TypeDiff, Target: target, Source: in.Source, Action: action,
		Revision: in.ToSha, Outcome: "committed", Summary: summary, Diff: diff,
		Evidence: []string{"DesignDoc/" + in.Repo + "/" + in.Path},
	}
	if in.FromSha != "" {
		spec.Evidence = append(spec.Evidence, "DesignDoc/"+in.Repo+"/"+in.Path+"@"+in.FromSha)
	}
	ref := Kind + "/global/" + NameForDiff(target, in.ToSha)
	if _, err := repo.Get(ctx, Kind, "global", NameForDiff(target, in.ToSha)); err == nil {
		return ref, nil
	} else if !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrNotRegistered) {
		return "", err
	}
	obj := Body("global", NameForDiff(target, in.ToSha), spec)
	if _, _, err := repo.Write(ctx, obj, FieldManagerAuto, "diff:"+target); err != nil {
		return "", fmt.Errorf("记录 DiffReport: %w", err)
	}
	return ref, nil
}
