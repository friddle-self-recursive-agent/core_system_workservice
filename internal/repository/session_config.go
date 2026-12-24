// session_config.go —— Agent Flow 控制面存储（session.md §5/§8；scheme.yaml
// runtime.context.sessionStages/sessionBackground/sessionMeta 的数据库承载行）。
// GET/PUT /v1/session-config 读写（PUT 随 --allow-apply 门控）；第三段·元数据回写
// （apply 触发）的账目落 session_writeback 表——规则版默认自动（importance +5 封顶
// 100 + 会话 tag 并入侧车），LLM 判断回整=declared-deferred，Mode 字段诚实标注。
package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// sidecarImportanceRe 侧车 importance 行（metadatainfo 侧车形态「importance: 82」）。
var sidecarImportanceRe = regexp.MustCompile(`^(\s*importance:\s*)(\d+)\s*$`)

// SessionStages 三段描述（页面可编辑——「我想控制一些描述」的承载面）。
type SessionStages struct {
	S1 string `json:"s1"` // 第一段·背景装配描述
	S2 string `json:"s2"` // 第二段·预更新草稿描述
	S3 string `json:"s3"` // 第三段·元数据回写描述
}

// SessionStageLLM 单段 LLM 参数（#137：提示词/tier/规则引用/少量示例全部 scheme 可编辑；
// 前端零硬编码——改后经 PUT /v1/session-config 草稿→校验→入库，下一次会话读取生效）。
type SessionStageLLM struct {
	Provider     string   `json:"provider"`
	ModelTier    string   `json:"modelTier"` // low|standard|high
	SystemPrompt string   `json:"systemPrompt"`
	RuleRefs     []string `json:"ruleRefs"`
	FewShot      []string `json:"fewShot"`
}

// SessionStageScheme 三段之一的可配置面（session.md 三段式；issue #137 审批版）。
// Composer=off|on（S1/S3 禁插对话、S2 可插）；CanEditDoc=S1 允许改文档（草稿→Apply 闸）。
type SessionStageScheme struct {
	ID         string          `json:"id"` // s1|s2|s3
	Label      string          `json:"label"`
	SessionID  string          `json:"sessionId,omitempty"` // 独立 dsh 会话锚（缺席=同会话，诚实降级）
	Composer   string          `json:"composer"`            // off|on
	CanEditDoc bool            `json:"canEditDoc"`
	LLM        SessionStageLLM `json:"llm"`
	Outputs    []string        `json:"outputs"`
	Adapters   []string        `json:"adapters"`
	Structure  []string        `json:"structure"`
	Special    string          `json:"special"`         // 特殊要求（业务术语表/审批档位等）
	Scope      string          `json:"scope,omitempty"` // 声明来源 scope（空=builtin 基线）
}

// SessionConfig Agent Flow 控制面（单行存储；缺省=scheme.yaml 声明值硬对齐）。
type SessionConfig struct {
	Stages             SessionStages                   `json:"stages"`
	Scheme             []SessionStageScheme            `json:"scheme"`                // #137 三段 scheme（可见可编辑）
	ScopeScheme        map[string][]SessionStageScheme `json:"scopeScheme,omitempty"` // #137 跨 scope 增量覆盖（scope→段声明）
	BackgroundMaxChars int                             `json:"backgroundMaxChars"`    // 背景默认最多字数（5000）
	BlockAttribution   bool                            `json:"blockAttribution"`      // 背景逐块标识资源/文件（默认 true）
	MetaAutoUpdate     bool                            `json:"metaAutoUpdate"`        // 第三段元数据回写默认自动（默认 true）
	MetaScope          []string                        `json:"metaScope"`             // 回整属性域（ref/tag/importance/metainfo）
	Provider           string                          `json:"provider"`              // 会话默认 Provider（openai-default）
	Model              string                          `json:"model"`                 // 会话默认模型（reasoning-tier）
	UpdatedAt          string                          `json:"updatedAt"`
}

// SessionWriteback 第三段回整账行（apply 触发一次一行；界面「自动回整」来源标记的数据源）。
// #217 结构化升级（2026-12-01 用户令「跨任务记忆从文字结论升级为改动账」）：FilesTouched/
// Verdict/Lessons 三列随行——改动账={filesTouched[], verdict(done|blocked), lessons[]}，
// 装配器按 repo 聚合注入「上次改动账」+ 仓级 lessons（跨 issue 复用）。
type SessionWriteback struct {
	At              string   `json:"at"`
	Resource        string   `json:"resource"` // <repo>/<path>
	Subject         string   `json:"subject"`  // 触发主体（apply subject 名）
	SessionID       string   `json:"sessionId,omitempty"`
	Mode            string   `json:"mode"`            // rule-default（LLM 回整 declared-deferred）
	ImportanceDelta int      `json:"importanceDelta"` // 实际侧车 importance 增量（0=侧车缺席/未动）
	TagsAdded       []string `json:"tagsAdded"`       // 并入侧车的会话 tag
	Note            string   `json:"note,omitempty"`
	FilesTouched    []string `json:"filesTouched,omitempty"` // #217 本会话改动文件（相对 repo 根路径——改动账主键）
	Verdict         string   `json:"verdict,omitempty"`      // #217 done|blocked（空=未声明——apply 通路缺省 done 语义由调用面显式给）
	Lessons         []string `json:"lessons,omitempty"`      // #217 仓级教训（build 前先 go mod tidy 等——repo 键聚合去重上限 10）
}

// RepoOf 改动账 repo 键解析（Resource=<repo>/<path> 形态；首段即 repo 名——聚合/过滤同源）。
func (wb SessionWriteback) RepoOf() string {
	i := strings.Index(wb.Resource, "/")
	if i <= 0 {
		return wb.Resource
	}
	return wb.Resource[:i]
}

// SessionConfigStore 三段控制面存储接口。
type SessionConfigStore interface {
	GetSessionConfig(ctx context.Context) (SessionConfig, error)
	SetSessionConfig(ctx context.Context, cfg SessionConfig) (SessionConfig, error)
	AppendSessionWriteback(ctx context.Context, wb SessionWriteback) error
	LastSessionWritebacks(ctx context.Context, n int) ([]SessionWriteback, error)
}

// DefaultSessionScheme 三段 scheme 基线（#137：builtin 默认声明，scope 可增量覆盖）。
// 形态=背景装配（S1）/预更新草稿（S2）/属性回整（S3）——旧三段形态退役（#137）。
// 纪律：S1/S3 composer=off（禁插对话），S2 composer=on；S1 canEditDoc=true（改文档走草稿→Apply）。
func DefaultSessionScheme() []SessionStageScheme {
	return []SessionStageScheme{
		{
			ID: "s1", Label: "背景装配", Composer: "off", CanEditDoc: true,
			LLM: SessionStageLLM{Provider: "openai-default", ModelTier: "high",
				SystemPrompt: "你是背景装配器：先用系统检索面查上下文，再产出结构化 ContextPack；禁编造来源。",
				RuleRefs:     []string{"rule/rule_ctx.md"}, FewShot: []string{}},
			Outputs:   []string{"ContextPack"},
			Adapters:  []string{"ctx37-pack", "rag"},
			Structure: []string{"来源", "命中", "score", "摘要"},
			Special:   "禁插入对话；允许修改上下文文档（草稿→Apply 闸，不旁路写）",
		},
		{
			ID: "s2", Label: "预更新草稿", Composer: "on", CanEditDoc: true,
			LLM: SessionStageLLM{Provider: "openai-default", ModelTier: "high",
				SystemPrompt: "你是预更新草稿会话：读→答→盘→问→PLAN→确认→draft+中文小结→可改→apply；会话不直接执行命令。",
				RuleRefs:     []string{"rule/rule_ux.md"}, FewShot: []string{}},
			Outputs:   []string{"DocDraft"},
			Adapters:  []string{"doc-draft", "apply"},
			Structure: []string{"问题", "PLAN", "draft", "apply"},
			Special:   "",
		},
		{
			ID: "s3", Label: "属性回整", Composer: "off", CanEditDoc: false,
			LLM: SessionStageLLM{Provider: "openai-default", ModelTier: "standard",
				SystemPrompt: "你是属性回整器：只读 apply 前后差异，产出 DocDiff 与元数据回写账；不插对话。",
				RuleRefs:     []string{"concepts/session.md"}, FewShot: []string{}},
			Outputs:   []string{"DocDiff", "SessionWriteback"},
			Adapters:  []string{"doc-diff", "writeback"},
			Structure: []string{"改前", "改后", "触发 apply 锚"},
			Special:   "默认自动 session；不插对话",
		},
	}
}

// DefaultSessionConfig scheme.yaml runtime.context 声明值硬对齐（存储未初始化/读失败时的诚实缺省）。
func DefaultSessionConfig() SessionConfig {
	return SessionConfig{
		Stages: SessionStages{
			S1: "第一段·背景装配：LLM 描述命令 → tag 分析先查 CtxCache → 三路注入（工具使用 / service 描述及 tag / global index 及 tag）→ builtin RAG 查询 → 类似 session 导入描述 → developer_system 定位代码仓库 → 层层整理 → 背景 ≤5k 字逐块溯源",
			S2: "第二段·预更新草稿：反复 ask 询问；会话没有命令——能做的永远是文档预更新（draft）；命令都到 workflow 的 agent 节点执行；等待用户 apply",
			S3: "第三段·属性回整：apply 触发——展示 DocDiff（改前→改后）+ LLM 判断 ref/tag/重要程度/metainfo 回整；内容类 Proposal 仍人审",
		},
		Scheme:             DefaultSessionScheme(),
		ScopeScheme:        map[string][]SessionStageScheme{},
		BackgroundMaxChars: 5000,
		BlockAttribution:   true,
		MetaAutoUpdate:     true,
		MetaScope:          []string{"ref", "tag", "importance", "metainfo"},
		Provider:           "openai-default",
		Model:              "reasoning-tier",
		UpdatedAt:          "",
	}
}

// stageOrder 三段固定顺序（校验/合并都按此序输出，前端零排序假设）。
var stageOrder = []string{"s1", "s2", "s3"}

// stageAdapters 合法 adapter 词表（显式拒绝未声明 adapter——冲突不静默合并）。
var stageAdapters = map[string]bool{
	"ctx37-pack": true, "rag": true, "doc-draft": true, "apply": true,
	"doc-diff": true, "writeback": true, "llm": true,
}

// ValidateSessionScheme 三段 scheme 校验（Lint 口径：非法/冲突显式拒绝，不静默兜底）。
//   - id 必须恰为 s1/s2/s3 且不重复；label 非空；
//   - composer 只能是 off|on；S1/S3 必须 off、S2 必须 on（审批版边界）；
//   - S1 canEditDoc 必须 true（允许改文档）；S3 canEditDoc 必须 false（复盘只读）；
//   - modelTier ∈ low|standard|high；adapters 只允许词表内词。
func ValidateSessionScheme(scheme []SessionStageScheme) error {
	if len(scheme) != len(stageOrder) {
		return fmt.Errorf("sessionScheme 必须恰含 s1/s2/s3 三段（got %d）", len(scheme))
	}
	seen := map[string]bool{}
	for _, st := range scheme {
		id := strings.TrimSpace(st.ID)
		if id == "" || (id != "s1" && id != "s2" && id != "s3") {
			return fmt.Errorf("sessionScheme 段 id 非法：%q（只允许 s1/s2/s3）", st.ID)
		}
		if seen[id] {
			return fmt.Errorf("sessionScheme 段 id 重复：%s（冲突显式拒绝）", id)
		}
		seen[id] = true
		if strings.TrimSpace(st.Label) == "" {
			return fmt.Errorf("sessionScheme %s label 不能为空", id)
		}
		if st.Composer != "off" && st.Composer != "on" {
			return fmt.Errorf("sessionScheme %s composer 只能是 off|on（got %q）", id, st.Composer)
		}
		switch id {
		case "s1", "s3":
			if st.Composer != "off" {
				return fmt.Errorf("sessionScheme %s 禁插对话（composer=off）", id)
			}
		case "s2":
			if st.Composer != "on" {
				return fmt.Errorf("sessionScheme s2 预更新草稿必须可插对话（composer=on）")
			}
		}
		if id == "s1" && !st.CanEditDoc {
			return fmt.Errorf("sessionScheme s1 背景装配允许改文档（canEditDoc=true）")
		}
		if id == "s3" && st.CanEditDoc {
			return fmt.Errorf("sessionScheme s3 属性回整只读（canEditDoc=false）")
		}
		if tier := strings.TrimSpace(st.LLM.ModelTier); tier != "" &&
			tier != "low" && tier != "standard" && tier != "high" {
			return fmt.Errorf("sessionScheme %s modelTier 非法：%q（low|standard|high）", id, tier)
		}
		for _, a := range st.Adapters {
			if !stageAdapters[strings.TrimSpace(a)] {
				return fmt.Errorf("sessionScheme %s adapter 未声明：%q（冲突显式拒绝）", id, a)
			}
		}
	}
	return nil
}

// MergeSessionScheme 跨 scope 覆盖（继承+覆盖语义）：builtin 基线逐段被 scope 同 id 声明覆盖，
// 未声明的段保留基线；scope 声明不得新增段 id（新增=冲突显式拒绝）。返回按 s1/s2/s3 定序。
func MergeSessionScheme(base, override []SessionStageScheme) ([]SessionStageScheme, error) {
	if err := ValidateSessionScheme(base); err != nil {
		return nil, fmt.Errorf("builtin sessionScheme 非法：%w", err)
	}
	if len(override) == 0 {
		return append([]SessionStageScheme{}, base...), nil
	}
	byID := map[string]SessionStageScheme{}
	for _, st := range base {
		byID[st.ID] = st
	}
	for _, ov := range override {
		id := strings.TrimSpace(ov.ID)
		cur, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("scope sessionScheme 不得新增段 %q（只允许覆盖 s1/s2/s3）", id)
		}
		if strings.TrimSpace(ov.Label) != "" {
			cur.Label = ov.Label
		}
		if strings.TrimSpace(ov.Composer) != "" {
			cur.Composer = ov.Composer
		}
		// 布尔字段无三态：s1/s3 的可编辑边界是审批版硬约束，scope 只继承不翻转；
		// s2 可放开（true），false 沿用基线——省略字段的 false 不得被误读为「收紧」。
		switch id {
		case "s1":
			cur.CanEditDoc = true
		case "s3":
			cur.CanEditDoc = false
		case "s2":
			if ov.CanEditDoc {
				cur.CanEditDoc = true
			}
		}
		if strings.TrimSpace(ov.LLM.Provider) != "" {
			cur.LLM.Provider = ov.LLM.Provider
		}
		if strings.TrimSpace(ov.LLM.ModelTier) != "" {
			cur.LLM.ModelTier = ov.LLM.ModelTier
		}
		if strings.TrimSpace(ov.LLM.SystemPrompt) != "" {
			cur.LLM.SystemPrompt = ov.LLM.SystemPrompt
		}
		if len(ov.LLM.RuleRefs) > 0 {
			cur.LLM.RuleRefs = append([]string{}, ov.LLM.RuleRefs...)
		}
		if len(ov.LLM.FewShot) > 0 {
			cur.LLM.FewShot = append([]string{}, ov.LLM.FewShot...)
		}
		if len(ov.Outputs) > 0 {
			cur.Outputs = append([]string{}, ov.Outputs...)
		}
		if len(ov.Adapters) > 0 {
			cur.Adapters = append([]string{}, ov.Adapters...)
		}
		if len(ov.Structure) > 0 {
			cur.Structure = append([]string{}, ov.Structure...)
		}
		if strings.TrimSpace(ov.Special) != "" {
			cur.Special = ov.Special
		}
		cur.Scope = strings.TrimSpace(ov.Scope)
		byID[id] = cur
	}
	out := make([]SessionStageScheme, 0, len(stageOrder))
	for _, id := range stageOrder {
		out = append(out, byID[id])
	}
	// 合并后仍须过同一组边界校验（scope 覆盖不能把 S1 composer 打开等）。
	if err := ValidateSessionScheme(out); err != nil {
		return nil, fmt.Errorf("scope sessionScheme 覆盖后非法：%w", err)
	}
	return out, nil
}

// SchemeForScope 取 scope 生效的三段 scheme（空 scope=builtin 基线；scope 覆盖=继承+覆盖）。
func (c SessionConfig) SchemeForScope(scope string) ([]SessionStageScheme, error) {
	base := c.Scheme
	if len(base) == 0 {
		base = DefaultSessionScheme()
	}
	scope = strings.TrimSpace(scope)
	if scope == "" || len(c.ScopeScheme) == 0 {
		if err := ValidateSessionScheme(base); err != nil {
			return nil, err
		}
		return append([]SessionStageScheme{}, base...), nil
	}
	ov, ok := c.ScopeScheme[scope]
	if !ok {
		if err := ValidateSessionScheme(base); err != nil {
			return nil, err
		}
		return append([]SessionStageScheme{}, base...), nil
	}
	return MergeSessionScheme(base, ov)
}

// ensureSessionConfigTables 建 session_config（单行）与 session_writeback（账目）两表。
func (r *SQLiteRepo) ensureSessionConfigTables(ctx context.Context) error {
	// DDL 双形态（issue #268）：MariaDB TEXT 列不得带 DEFAULT → VARCHAR；AUTOINCREMENT
	// → AUTO_INCREMENT。列集与语义两后端一致（sqlcompat 方言层只管 DML 形态）。
	// DDL 双形态（issue #268）：MariaDB TEXT 列不得带 DEFAULT → VARCHAR；AUTOINCREMENT
	// → AUTO_INCREMENT；CHECK 单行约束 MariaDB 10.2+ 原生。列集与语义两后端一致
	// （sqlcompat 方言层只管 DML 形态，DDL 逐形态显式书写）。
	ddlCfg := `CREATE TABLE IF NOT EXISTS session_config (
		id                    INTEGER PRIMARY KEY CHECK (id = 1),
		stage_s1              TEXT NOT NULL DEFAULT '',
		stage_s2              TEXT NOT NULL DEFAULT '',
		stage_s3              TEXT NOT NULL DEFAULT '',
		background_max_chars  INTEGER NOT NULL DEFAULT 5000,
		block_attribution     INTEGER NOT NULL DEFAULT 1,
		meta_auto_update      INTEGER NOT NULL DEFAULT 1,
		meta_scope            TEXT NOT NULL DEFAULT '',
		provider              TEXT NOT NULL DEFAULT 'openai-default',
		model                 TEXT NOT NULL DEFAULT 'reasoning-tier',
		stage_scheme          TEXT NOT NULL DEFAULT '',
		scope_scheme          TEXT NOT NULL DEFAULT '',
		updated_at            TEXT NOT NULL DEFAULT ''
	);`
	ddlWb := `CREATE TABLE IF NOT EXISTS session_writeback (
		id               INTEGER PRIMARY KEY AUTOINCREMENT,
		at               TEXT NOT NULL,
		resource         TEXT NOT NULL,
		subject          TEXT NOT NULL DEFAULT '',
		session_id       TEXT NOT NULL DEFAULT '',
		mode             TEXT NOT NULL DEFAULT 'rule-default',
		importance_delta INTEGER NOT NULL DEFAULT 0,
		tags_added       TEXT NOT NULL DEFAULT '',
		note             TEXT NOT NULL DEFAULT '',
		files_touched    TEXT NOT NULL DEFAULT '',
		verdict          TEXT NOT NULL DEFAULT '',
		lessons          TEXT NOT NULL DEFAULT ''
	);`
	if r.backend == sqlcompat.MariaDB {
		ddlCfg = `CREATE TABLE IF NOT EXISTS session_config (
		id                    INT NOT NULL PRIMARY KEY,
		stage_s1              VARCHAR(4096) NOT NULL,
		stage_s2              VARCHAR(4096) NOT NULL,
		stage_s3              VARCHAR(4096) NOT NULL,
		background_max_chars  INT NOT NULL DEFAULT 5000,
		block_attribution     INT NOT NULL DEFAULT 1,
		meta_auto_update      INT NOT NULL DEFAULT 1,
		meta_scope            VARCHAR(1024) NOT NULL,
		provider              VARCHAR(255) NOT NULL,
		model                 VARCHAR(255) NOT NULL,
		stage_scheme          MEDIUMTEXT NOT NULL,
		scope_scheme          MEDIUMTEXT NOT NULL,
		updated_at            VARCHAR(64) NOT NULL
	);`
		ddlWb = `CREATE TABLE IF NOT EXISTS session_writeback (
		id               INT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		at               VARCHAR(64) NOT NULL,
		resource         VARCHAR(255) NOT NULL,
		subject          VARCHAR(255) NOT NULL,
		session_id       VARCHAR(255) NOT NULL,
		mode             VARCHAR(64) NOT NULL,
		importance_delta INT NOT NULL DEFAULT 0,
		tags_added       VARCHAR(1024) NOT NULL,
		note             MEDIUMTEXT NOT NULL,
		files_touched    MEDIUMTEXT NOT NULL,
		verdict          VARCHAR(64) NOT NULL,
		lessons          MEDIUMTEXT NOT NULL
	);`
	}
	if _, err := r.db.ExecContext(ctx, ddlCfg); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, ddlWb); err != nil {
		return err
	}
	// #217 既有 DB 升级：session_writeback 补结构化改动账三列（files_touched/verdict/
	// lessons——幂等升列，duplicate column 容忍与 opslog 同款口径）。历史行缺省空=读侧
	// 投影诚实缺席（不编造），新行随 Append 全量入库。
	if r.backend != sqlcompat.MariaDB { // mariadb 建表 DDL 已含全部列——升列仅 sqlite 存量库路径
		for _, mig := range [][2]string{
			{"stage_scheme", `ALTER TABLE session_config ADD COLUMN stage_scheme TEXT NOT NULL DEFAULT ''`},
			{"scope_scheme", `ALTER TABLE session_config ADD COLUMN scope_scheme TEXT NOT NULL DEFAULT ''`},
			{"files_touched", `ALTER TABLE session_writeback ADD COLUMN files_touched TEXT NOT NULL DEFAULT ''`},
			{"verdict", `ALTER TABLE session_writeback ADD COLUMN verdict TEXT NOT NULL DEFAULT ''`},
			{"lessons", `ALTER TABLE session_writeback ADD COLUMN lessons TEXT NOT NULL DEFAULT ''`},
		} {
			if _, err := r.db.ExecContext(ctx, mig[1]); err != nil &&
				!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return err
			}
		}
	}
	def := DefaultSessionConfig()
	now := time.Now().UTC().Format(time.RFC3339)
	schemeJSON, scopeJSON := "", ""
	if b, err := json.Marshal(def.Scheme); err == nil {
		schemeJSON = string(b)
	}
	if b, err := json.Marshal(def.ScopeScheme); err == nil {
		scopeJSON = string(b)
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO session_config (id, stage_s1, stage_s2, stage_s3, background_max_chars, block_attribution, meta_auto_update, meta_scope, provider, model, stage_scheme, scope_scheme, updated_at)
		 VALUES (1, ?, ?, ?, ?, 1, 1, ?, ?, ?, ?, ?, ?)`,
		def.Stages.S1, def.Stages.S2, def.Stages.S3, def.BackgroundMaxChars,
		strings.Join(def.MetaScope, ","), def.Provider, def.Model, schemeJSON, scopeJSON, now)
	return err
}

// GetSessionConfig 读三段控制面（表/行缺席=缺省值+error 随行——调用方决定是否降级形态）。
func (r *SQLiteRepo) GetSessionConfig(ctx context.Context) (SessionConfig, error) {
	if err := r.ensureSessionConfigTables(ctx); err != nil {
		return DefaultSessionConfig(), err
	}
	var s1, s2, s3, scope, provider, model, stageScheme, scopeScheme, updatedAt string
	var maxChars, blockAttr, autoUpdate int
	err := r.db.QueryRowContext(ctx,
		`SELECT stage_s1, stage_s2, stage_s3, background_max_chars, block_attribution, meta_auto_update, meta_scope, provider, model, stage_scheme, scope_scheme, updated_at FROM session_config WHERE id = 1`).
		Scan(&s1, &s2, &s3, &maxChars, &blockAttr, &autoUpdate, &scope, &provider, &model, &stageScheme, &scopeScheme, &updatedAt)
	if err != nil {
		return DefaultSessionConfig(), err
	}
	def := DefaultSessionConfig()
	cfg := SessionConfig{
		Stages:             SessionStages{S1: s1, S2: s2, S3: s3},
		BackgroundMaxChars: maxChars,
		BlockAttribution:   blockAttr != 0,
		MetaAutoUpdate:     autoUpdate != 0,
		MetaScope:          splitCSV(scope),
		Provider:           provider,
		Model:              model,
		UpdatedAt:          updatedAt,
	}
	if len(cfg.MetaScope) == 0 {
		cfg.MetaScope = def.MetaScope
	}
	if strings.TrimSpace(stageScheme) != "" {
		_ = json.Unmarshal([]byte(stageScheme), &cfg.Scheme)
	}
	if strings.TrimSpace(scopeScheme) != "" {
		_ = json.Unmarshal([]byte(scopeScheme), &cfg.ScopeScheme)
	}
	if len(cfg.Scheme) == 0 {
		cfg.Scheme = def.Scheme
	}
	if cfg.ScopeScheme == nil {
		cfg.ScopeScheme = map[string][]SessionStageScheme{}
	}
	return cfg, nil
}

// SetSessionConfig 全量覆盖三段控制面（PUT 语义；返回存储轮现行值）。
func (r *SQLiteRepo) SetSessionConfig(ctx context.Context, cfg SessionConfig) (SessionConfig, error) {
	if err := r.ensureSessionConfigTables(ctx); err != nil {
		return SessionConfig{}, err
	}
	if cfg.BackgroundMaxChars <= 0 {
		cfg.BackgroundMaxChars = DefaultSessionConfig().BackgroundMaxChars
	}
	if len(cfg.MetaScope) == 0 {
		cfg.MetaScope = DefaultSessionConfig().MetaScope
	}
	if len(cfg.Scheme) == 0 {
		cfg.Scheme = DefaultSessionScheme()
	}
	if err := ValidateSessionScheme(cfg.Scheme); err != nil {
		return SessionConfig{}, err
	}
	if cfg.ScopeScheme == nil {
		cfg.ScopeScheme = map[string][]SessionStageScheme{}
	}
	for scope, ov := range cfg.ScopeScheme {
		if strings.TrimSpace(scope) == "" {
			return SessionConfig{}, fmt.Errorf("scopeScheme 的 scope 不能为空")
		}
		if _, err := MergeSessionScheme(cfg.Scheme, ov); err != nil {
			return SessionConfig{}, err
		}
	}
	schemeJSON, err := json.Marshal(cfg.Scheme)
	if err != nil {
		return SessionConfig{}, err
	}
	scopeJSON, err := json.Marshal(cfg.ScopeScheme)
	if err != nil {
		return SessionConfig{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = r.db.ExecContext(ctx,
		`UPDATE session_config SET stage_s1=?, stage_s2=?, stage_s3=?, background_max_chars=?, block_attribution=?, meta_auto_update=?, meta_scope=?, provider=?, model=?, stage_scheme=?, scope_scheme=?, updated_at=? WHERE id = 1`,
		cfg.Stages.S1, cfg.Stages.S2, cfg.Stages.S3, cfg.BackgroundMaxChars,
		boolInt(cfg.BlockAttribution), boolInt(cfg.MetaAutoUpdate),
		strings.Join(cfg.MetaScope, ","), cfg.Provider, cfg.Model,
		string(schemeJSON), string(scopeJSON), now)
	if err != nil {
		return SessionConfig{}, err
	}
	return r.GetSessionConfig(ctx)
}

// AppendSessionWriteback 追加第三段回整账行。
func (r *SQLiteRepo) AppendSessionWriteback(ctx context.Context, wb SessionWriteback) error {
	if err := r.ensureSessionConfigTables(ctx); err != nil {
		return err
	}
	if wb.At == "" {
		wb.At = time.Now().UTC().Format(time.RFC3339)
	}
	if wb.Mode == "" {
		wb.Mode = "rule-default"
	}
	files, lessons := strings.Join(wb.FilesTouched, ","), strings.Join(wb.Lessons, ",")
	if wb.Mode == "work-memory" {
		f, _ := json.Marshal(wb.FilesTouched)
		l, _ := json.Marshal(wb.Lessons)
		files, lessons = string(f), string(l)
	}
	query := `INSERT INTO session_writeback (at, resource, subject, session_id, mode, importance_delta, tags_added, note, files_touched, verdict, lessons) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`
	args := []any{wb.At, wb.Resource, wb.Subject, wb.SessionID, wb.Mode, wb.ImportanceDelta,
		strings.Join(wb.TagsAdded, ","), wb.Note, files, wb.Verdict, lessons}
	if wb.Mode == "work-memory" && strings.HasPrefix(wb.Note, "work-event/") {
		query += " WHERE NOT EXISTS (SELECT 1 FROM session_writeback WHERE mode=? AND resource=? AND note=?)"
		args = append(args, wb.Mode, wb.Resource, wb.Note)
	}
	_, err := r.db.ExecContext(ctx, query, args...)
	return err
}

// LastSessionWritebacks 最近 n 条回整账（新→旧）。
func (r *SQLiteRepo) LastSessionWritebacks(ctx context.Context, n int) ([]SessionWriteback, error) {
	return r.readWritebacks(ctx, "WHERE mode <> 'work-memory'", n)
}

// MemoryRows narrows the partition before applying the limit. Private rows
// never enter the general metadata feed or the legacy unscoped prompt.
func (r *SQLiteRepo) MemoryRows(ctx context.Context, key string, n int) ([]SessionWriteback, error) {
	if key == "" {
		return nil, nil
	}
	return r.readWritebacks(ctx, "WHERE mode = 'work-memory' AND resource = ?", n, key)
}
func (r *SQLiteRepo) readWritebacks(ctx context.Context, where string, n int, args ...any) ([]SessionWriteback, error) {
	if err := r.ensureSessionConfigTables(ctx); err != nil {
		return nil, err
	}
	if n <= 0 {
		n = 10
	}
	rows, err := r.db.QueryContext(ctx, `SELECT at, resource, subject, session_id, mode, importance_delta, tags_added, note, files_touched, verdict, lessons FROM session_writeback `+where+` ORDER BY id DESC LIMIT ?`, append(args, n)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SessionWriteback, 0, n)
	for rows.Next() {
		var wb SessionWriteback
		var tags, files, lessons string
		if err := rows.Scan(&wb.At, &wb.Resource, &wb.Subject, &wb.SessionID, &wb.Mode, &wb.ImportanceDelta, &tags, &wb.Note, &files, &wb.Verdict, &lessons); err != nil {
			return nil, err
		}
		wb.TagsAdded = splitCSV(tags)
		if wb.Mode != "work-memory" || json.Unmarshal([]byte(files), &wb.FilesTouched) != nil {
			wb.FilesTouched = splitCSV(files)
		}
		if wb.Mode != "work-memory" || json.Unmarshal([]byte(lessons), &wb.Lessons) != nil {
			wb.Lessons = splitCSV(lessons)
		}
		out = append(out, wb)
	}
	return out, rows.Err()
}

// SidecarTag 侧车 tag 行投影（tags 面读出形态 {tag, tag_type}——tagType 缺省可空）。
type SidecarTag struct {
	Tag     string `json:"tag"`
	TagType string `json:"tag_type,omitempty"`
}

// parseSidecarTagItem 单行 tag 项（三形态：{tag: x, tag_type: y} / bare / domain:b）。
func parseSidecarTagItem(raw string) (SidecarTag, bool) {
	item := strings.TrimSpace(raw)
	item = strings.TrimPrefix(item, "- ")
	item = strings.TrimSpace(item)
	item = strings.Trim(item, "{}")
	var tag, tt string
	if i := strings.Index(item, "tag_type:"); i >= 0 {
		tt = strings.Trim(strings.TrimSpace(item[i+len("tag_type:"):]), `",`)
		item = strings.TrimSpace(item[:i])
		item = strings.TrimSuffix(strings.TrimSpace(item), ",")
	}
	if i := strings.Index(item, "tag:"); i >= 0 {
		tag = strings.Trim(strings.TrimSpace(item[i+len("tag:"):]), `",`)
	} else {
		tag = strings.Trim(item, `",`)
		if j := strings.Index(tag, ":"); j > 0 { // domain:b 裸前缀形态
			tt, tag = tag[:j], tag[j+1:]
		}
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return SidecarTag{}, false
	}
	return SidecarTag{Tag: tag, TagType: strings.TrimSpace(tt)}, true
}

// ParseSidecarMeta 侧车只读投影（2026-11-28 用户裁决：metadatainfo 展示——console 元数据
// header 组件数据源）：`<文件>.metadatainfo` 内容 → (tags, importance, ok)。行级解析
// （与 Bump/Merge 同族零 yaml 依赖）：`tags:` 块逐项收、`importance: N` 整数。
// 两缺=ok=false；importance 缺席而 tags 在=0。
func ParseSidecarMeta(content string) ([]SidecarTag, int, bool) {
	var tags []SidecarTag
	importance := -1
	inTags := false
	for _, ln := range strings.Split(content, "\n") {
		if strings.HasPrefix(ln, "tags:") {
			inTags = true
			continue
		}
		if inTags {
			trimmed := strings.TrimSpace(ln)
			if strings.HasPrefix(ln, "  - ") || strings.HasPrefix(ln, "- ") {
				if t, ok := parseSidecarTagItem(ln); ok {
					tags = append(tags, t)
				}
				continue
			}
			if trimmed != "" { // 顶格键=块结束——本行落回主流程继续判 importance
				inTags = false
			} else {
				continue // 空行仍在块内（容忍空行）
			}
		}
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "importance:") {
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(trimmed, "importance:"))); err == nil {
				importance = n
			}
		}
	}
	if len(tags) == 0 && importance < 0 {
		return nil, 0, false
	}
	if importance < 0 {
		importance = 0
	}
	return tags, importance, true
}

// BumpSidecarImportance 第三段规则版侧车手术（纯函数）：importance 行 +delta 封顶 100。
// 返回 (新内容, 实际增量, found)；侧车无 importance 行=found=false 原样返回。
func BumpSidecarImportance(content string, delta int) (string, int, bool) {
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if !sidecarImportanceRe.MatchString(ln) {
			continue
		}
		m := sidecarImportanceRe.FindStringSubmatch(ln)
		var cur int
		_, _ = fmt.Sscanf(m[2], "%d", &cur)
		next := cur + delta
		if next > 100 {
			next = 100
		}
		if next < 0 {
			next = 0
		}
		lines[i] = m[1] + fmt.Sprintf("%d", next)
		return strings.Join(lines, "\n"), next - cur, true
	}
	return content, 0, false
}

// MergeSidecarTags 第三段规则版侧车手术（纯函数）：会话 tag 并入 tags: 块（tag_type: session，
// 已存在即跳过；无 tags: 块则在 importance 行前插入新块；两缺=文末追加）。返回 (新内容, 实际并入)。
func MergeSidecarTags(content string, tags []string) (string, []string) {
	var add []string
	for _, t := range tags {
		key := strings.TrimSpace(t)
		if key == "" || strings.Contains(content, "{tag: "+key+",") || strings.Contains(content, "{tag: "+key+"}") {
			continue
		}
		add = append(add, key)
	}
	if len(add) == 0 {
		return content, nil
	}
	sort.Strings(add)
	lines := strings.Split(content, "\n")
	var entries []string
	for _, t := range add {
		entries = append(entries, "  - {tag: "+t+", tag_type: session}")
	}
	if has, last := sidecarTagsTail(lines); has {
		out := append([]string{}, lines[:last+1]...)
		out = append(out, entries...)
		out = append(out, lines[last+1:]...)
		return strings.Join(out, "\n"), add
	}
	insIdx := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln, "importance:") {
			insIdx = i
			break
		}
	}
	if insIdx >= 0 {
		out := append([]string{}, lines[:insIdx]...)
		out = append(out, "tags:")
		out = append(out, entries...)
		out = append(out, lines[insIdx:]...)
		return strings.Join(out, "\n"), add
	}
	out := append([]string{}, lines...)
	out = append(out, "tags:")
	out = append(out, entries...)
	return strings.Join(out, "\n"), add
}

// sidecarTagsTail 定位 tags: 块最后一个条目行（缩进 "  -" 形态）；无块=has=false。
func sidecarTagsTail(lines []string) (bool, int) {
	has := false
	last := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln, "tags:") {
			has = true
			last = i
			continue
		}
		if has && strings.HasPrefix(ln, "  - ") {
			last = i
		}
	}
	return has, last
}

// ParseSidecarLabels #335 provenance 侧车只读投影：`<path>.metadatainfo` 的 `labels:` 块
// （`  - core/trigger-run: "28477"` 形态）→ {key:value}。行级解析（与 tags/importance 同族
// 零 yaml 依赖）；缺席=空 map（诚实缺席不编造）。值与 tags 同口径去包裹引号。
func ParseSidecarLabels(content string) map[string]string {
	out := map[string]string{}
	inLabels := false
	for _, ln := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(ln), "labels:") {
			inLabels = true
			continue
		}
		if !inLabels {
			continue
		}
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "- ") {
			item := strings.TrimSpace(strings.TrimPrefix(t, "- "))
			k, v, ok := strings.Cut(item, ":")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.Trim(strings.TrimSpace(v), "`\"'")
			if k != "" && v != "" {
				out[k] = v
			}
			continue
		}
		if t != "" { // 顶格新键=块结束
			inLabels = false
		}
	}
	return out
}

// MergeSidecarLabels #335 provenance 侧车手术（纯函数）：labels: 块并入给定键值；同键同值
// 跳过（幂等），同键异值就地更新（新触发源覆盖旧），新键追加。返回 (新内容, 实际写入键集)。
// 无 labels: 块则在 importance 行前插入；两缺=文末追加。与 MergeSidecarTags 同款形态。
func MergeSidecarLabels(content string, labels map[string]string) (string, []string) {
	if len(labels) == 0 {
		return content, nil
	}
	keys := make([]string, 0, len(labels)) // 排序键序——sidecar 行序确定性（幂等 diff 不抖）
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := strings.Split(content, "\n")
	existing := map[string]int{} // key → 行号
	labelsStart := -1
	labelsEnd := -1
	inLabels := false
	for i, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "labels:") {
			inLabels = true
			labelsStart = i
			labelsEnd = i
			continue
		}
		if inLabels {
			t := strings.TrimSpace(ln)
			if strings.HasPrefix(t, "- ") {
				item := strings.TrimSpace(strings.TrimPrefix(t, "- "))
				if k, _, ok := strings.Cut(item, ":"); ok {
					existing[strings.TrimSpace(k)] = i
				}
				labelsEnd = i
				continue
			}
			if t != "" {
				inLabels = false // 顶格新键=块结束
			}
		}
	}
	var written []string
	for _, k := range keys {
		v := labels[k]
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		entry := "  - " + k + ": \"" + v + "\""
		if idx, ok := existing[k]; ok {
			cur := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[idx]), "- "))
			if _, cv, found := strings.Cut(cur, ":"); found && strings.Trim(strings.TrimSpace(cv), "`\"'") == v {
				continue // 同值幂等
			}
			lines[idx] = entry
			written = append(written, k)
			continue
		}
		if labelsStart < 0 {
			// 无 labels: 块——importance 行前插入，否则文末追加（后续统一 add 条目）
			break
		}
		lines = append(lines[:labelsEnd+1], append([]string{entry}, lines[labelsEnd+1:]...)...)
		labelsEnd++
		written = append(written, k)
	}
	if labelsStart < 0 {
		// 无块：整块插入（importance 行前；两缺=文末）
		block := []string{"labels:"}
		for _, k := range keys {
			v := labels[k]
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" {
				block = append(block, "  - "+k+": \""+v+"\"")
				written = append(written, k)
			}
		}
		if len(block) == 1 {
			return content, nil
		}
		ins := -1
		for i, ln := range lines {
			if strings.HasPrefix(strings.TrimSpace(ln), "importance:") {
				ins = i
				break
			}
		}
		if ins >= 0 {
			out := append([]string{}, lines[:ins]...)
			out = append(out, block...)
			out = append(out, lines[ins:]...)
			return strings.Join(out, "\n"), sortedUnique(written)
		}
		out := append(append([]string{}, lines...), block...)
		return strings.Join(out, "\n"), sortedUnique(written)
	}
	sort.Strings(written)
	return strings.Join(lines, "\n"), written
}

func sortedUnique(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AggregateLessonsByRepo 仓级教训聚合（#217 形态兼容面——#334 起委托语义去重聚合，
// 只回传 Text；repeat/meta 与近同文 collapse 见 AggregateLessonStatsByRepo）。
func AggregateLessonsByRepo(rows []SessionWriteback) map[string][]string {
	stats := AggregateLessonStatsByRepo(rows)
	out := make(map[string][]string, len(stats))
	for repo, ss := range stats {
		for _, s := range ss {
			out[repo] = append(out[repo], s.Text)
		}
	}
	return out
}
