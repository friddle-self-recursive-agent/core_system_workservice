package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
	"gopkg.in/yaml.v3"
)

// documentProposal requests a brand-new design document. Existing documents
// are still edited with documentIssues; keeping creation separate avoids
// silently overwriting a document that appeared after the worker read it.
type documentProposal struct {
	Repo         string   `json:"repo,omitempty"`
	Path         string   `json:"path"`
	DocType      string   `json:"docType"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary,omitempty"`
	Body         string   `json:"body,omitempty"`
	Content      string   `json:"content,omitempty"`
	Reason       string   `json:"reason"`
	Tags         []string `json:"tags,omitempty"`
	ProviderRef  string   `json:"providerRef,omitempty"`
	ProviderRefs []string `json:"providerRefs,omitempty"`
	Environments []string `json:"environments,omitempty"`
}

// providerProposal requests a Provider object create or update. The worker
// supplies the declaration fields only; Cored builds the envelope and stages
// the result as an ordinary reviewable draft.
type providerProposal struct {
	Name   string         `json:"name"`
	Action string         `json:"action,omitempty"` // create | update
	Reason string         `json:"reason"`
	Spec   map[string]any `json:"spec"`
}

// secretProposal asks Cored to generate a secret or store one obtained while
// installing a service. A supplied value travels out-of-band from the
// sanitized worker reply and is never persisted in the reply or its record.
type secretProposal struct {
	Name      string `json:"name"`
	System    string `json:"system,omitempty"`
	Generate  bool   `json:"generate,omitempty"`
	Length    int    `json:"length,omitempty"`
	Value     string `json:"value,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
}

type workSecretStore interface {
	Set(name, value string) error
	SetForSystem(name, value, system string) error
	List() ([]secretstore.SecretInfo, error)
}

var (
	workProposalName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	workSecretName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	workDocType      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
	workProposalTag  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$`)
	workEnvironment  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,31}$`)
)

// sanitizeWorkFeedbackSecrets removes plaintext secret proposal values from a
// worker reply before it is archived, snapshotted or measured. The extracted
// proposals are kept only in memory and consumed by recordContext.
func workFeedbackJSON(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "```") {
		text = strings.TrimPrefix(text, "```")
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			first := strings.TrimSpace(text[:i])
			if first == "" || strings.EqualFold(first, "json") {
				text = text[i+1:]
			}
		}
		text = strings.TrimSpace(text)
		if strings.HasSuffix(text, "```") {
			text = strings.TrimSuffix(text, "```")
		}
		text = strings.TrimSpace(text)
	}
	return text, strings.HasPrefix(text, "{") && strings.HasSuffix(text, "}")
}

func sanitizeWorkFeedbackSecrets(raw string) (string, []secretProposal) {
	if !strings.Contains(raw, `"secretProposals"`) {
		return raw, nil
	}
	payload, ok := workFeedbackJSON(raw)
	if !ok {
		return raw, nil
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(payload), &doc) != nil {
		return raw, nil
	}
	rawFeedback, ok := doc["contextFeedback"]
	if !ok {
		return raw, nil
	}
	var feedback map[string]json.RawMessage
	if json.Unmarshal(rawFeedback, &feedback) != nil {
		return raw, nil
	}
	rawList, ok := feedback["secretProposals"]
	if !ok {
		return raw, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(rawList, &items) != nil {
		return raw, nil
	}
	var proposals []secretProposal
	changed := false
	for i, item := range items {
		var p secretProposal
		if json.Unmarshal(item, &p) != nil {
			continue
		}
		proposals = append(proposals, p)
		if p.Value == "" {
			continue
		}
		changed = true
		var fields map[string]json.RawMessage
		if json.Unmarshal(item, &fields) == nil {
			delete(fields, "value")
			if clean, err := json.Marshal(fields); err == nil {
				items[i] = clean
			}
		}
	}
	if !changed {
		return raw, proposals
	}
	encodedList, err := json.Marshal(items)
	if err != nil {
		return raw, proposals
	}
	feedback["secretProposals"] = encodedList
	encodedFeedback, err := json.Marshal(feedback)
	if err != nil {
		return raw, proposals
	}
	doc["contextFeedback"] = encodedFeedback
	encodedDoc, err := json.Marshal(doc)
	if err != nil {
		return raw, proposals
	}
	return string(encodedDoc), proposals
}

// sanitizeConnectorReceiptSecrets removes plaintext secret proposal values from
// the agent receipt before it reaches snapshots, archives or node artifacts.
// The values are returned only to the in-process S3 processor.
func sanitizeConnectorReceiptSecrets(result *connectorAgentReceipt, reply *[]byte, response *string) []secretProposal {
	if result == nil || reply == nil || response == nil {
		return nil
	}
	var groups [][]secretProposal
	if out, proposals := sanitizeWorkFeedbackSecrets(*response); len(proposals) > 0 {
		*response = out
		groups = append(groups, proposals)
	}
	if result.Summary != "" {
		if out, proposals := sanitizeWorkFeedbackSecrets(result.Summary); len(proposals) > 0 {
			result.Summary = out
			groups = append(groups, proposals)
		}
	}
	for i := range result.Messages {
		if out, proposals := sanitizeWorkFeedbackSecrets(result.Messages[i]); len(proposals) > 0 {
			result.Messages[i] = out
			groups = append(groups, proposals)
		}
	}
	merged := mergeWorkSecretProposals(groups...)
	if len(merged) == 0 {
		return nil
	}
	// Redact any other occurrence of the same value (handoff, prose, report)
	// before the receipt reaches snapshots, archives or node artifacts.
	*response = string(redactWorkSecretValues([]byte(*response), merged))
	result.Summary = string(redactWorkSecretValues([]byte(result.Summary), merged))
	for i := range result.Messages {
		result.Messages[i] = string(redactWorkSecretValues([]byte(result.Messages[i]), merged))
	}
	*reply = redactWorkSecretValues(*reply, merged)
	if len(result.Report) > 0 {
		result.Report = redactWorkSecretValues(result.Report, merged)
	}
	return merged
}

func mergeWorkSecretProposals(groups ...[]secretProposal) []secretProposal {
	seen := map[string]bool{}
	var out []secretProposal
	for _, group := range groups {
		for _, p := range group {
			key := p.Name + "\x00" + p.Value
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

func redactWorkSecretValues(raw []byte, proposals []secretProposal) []byte {
	clean := raw
	for _, p := range proposals {
		if p.Value == "" {
			continue
		}
		clean = bytes.ReplaceAll(clean, []byte(p.Value), []byte("[REDACTED]"))
		if encoded, err := json.Marshal(p.Value); err == nil && len(encoded) > 2 {
			clean = bytes.ReplaceAll(clean, encoded[1:len(encoded)-1], []byte("[REDACTED]"))
		}
	}
	return clean
}

func (r *connectorAgentRuntime) stageWorkDraft(d *draft.Draft, workScope string) error {
	if r.drafts == nil {
		return errors.New("草稿缓存不可用")
	}
	err := r.drafts.PutIfAbsent(d)
	if errors.Is(err, draft.ErrAlreadyStaged) {
		prev, getErr := r.drafts.Get(d.Kind, d.Scope, d.Name)
		if getErr == nil && prev.Anchor == d.Anchor && !prev.Stale() && string(prev.Content) == string(d.Content) {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	if r.autoApproveWorkDraft != nil && d.Kind == docrepo.DraftKind && d.FieldManager == "work-context:proposal" {
		r.autoApproveWorkDraft(d, workScope)
	}
	return nil
}

func workDocRepoFromPack(scope string, p *workcontext.Pack) string {
	repos := map[string]bool{}
	if p != nil {
		for ref := range p.Sources {
			rest, ok := strings.CutPrefix(ref, "DesignDoc/")
			if !ok {
				continue
			}
			repo, path, ok := strings.Cut(rest, "/")
			if ok && repo != "" && (scope == "" || strings.HasPrefix(path, "systems/"+scope+"/")) {
				repos[repo] = true
			}
		}
	}
	if len(repos) == 1 {
		for repo := range repos {
			return repo
		}
	}
	return ""
}

func cleanProposalText(s string, maxLen int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxLen || strings.ContainsAny(s, "\x00\r\n") {
		return "", errors.New("提案字段为空、超长或包含非法字符")
	}
	return s, nil
}

// validateProviderRefs keeps document references typed: only registered
// Provider object addresses are accepted from S3 proposals.
func validateProviderRefs(refs, secretValues []string) ([]string, error) {
	out := []string{}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		parts := strings.Split(ref, "/")
		if len(parts) != 3 || parts[0] != schemelib.KindProvider || parts[1] == "" || parts[2] == "" ||
			strings.ContainsAny(ref, " \t\r\n\x00") || workflow.RedactSecrets(ref) != ref || containsAnySecretValue(ref, secretValues) {
			return nil, errors.New("providerRef 必须为 Provider/<scope>/<name>")
		}
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out, nil
}

func validateProposalTags(tags []string) ([]string, error) {
	if len(tags) > 12 {
		return nil, errors.New("标签过多")
	}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if !workProposalTag.MatchString(tag) || workflow.RedactSecrets(tag) != tag {
			return nil, errors.New("标签形态无效")
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	return out, nil
}

func (r *connectorAgentRuntime) proposeDocument(run workflow.RunRecord, p *workcontext.Pack, issue documentProposal, secretValues []string) error {
	scope := run.WorkScope()
	if scope == "" {
		return errors.New("没有可归属的系统文档域")
	}
	repo := strings.TrimSpace(issue.Repo)
	if repo == "" {
		repo = workDocRepoFromPack(scope, p)
	}
	if !workProposalName.MatchString(repo) {
		return errors.New("文档仓库无效")
	}
	path := strings.TrimSpace(issue.Path)
	if docrepo.ValidateDocPath(path) != nil || !strings.HasSuffix(path, ".md") || strings.HasPrefix(path, "systems/"+scope+"/docs/") == false {
		return errors.New("只能在本系统的 docs 路径下创建文档")
	}
	docType := strings.TrimSpace(issue.DocType)
	if !workDocType.MatchString(docType) {
		return errors.New("文档类型无效")
	}
	title, err := cleanProposalText(issue.Title, 200)
	if err != nil {
		return err
	}
	body := strings.TrimSpace(issue.Body)
	if body == "" {
		body = strings.TrimSpace(issue.Content)
	}
	if body == "" || len(body) > 32<<10 {
		return errors.New("文档正文为空或超过上限")
	}
	if err := validateNewProposalMarkdown(body); err != nil {
		return err
	}
	if containsAnySecretValue(body, secretValues) {
		return errors.New("文档正文包含密钥值")
	}
	reason, err := cleanProposalText(issue.Reason, 1024)
	if err != nil {
		return err
	}
	summary := strings.TrimSpace(issue.Summary)
	if len(summary) > 500 {
		return errors.New("文档摘要过长")
	}
	tags, err := validateProposalTags(issue.Tags)
	if err != nil {
		return err
	}
	providerRefs := append([]string{strings.TrimSpace(issue.ProviderRef)}, issue.ProviderRefs...)
	providerRefs, err = validateProviderRefs(providerRefs, secretValues)
	if err != nil {
		return err
	}
	environments := make([]string, 0, len(issue.Environments))
	for _, env := range issue.Environments {
		env = strings.ToLower(strings.TrimSpace(env))
		if !workEnvironment.MatchString(env) {
			return errors.New("环境标识无效")
		}
		if !slices.Contains(environments, env) {
			environments = append(environments, env)
		}
	}
	if r.workDocs == nil || r.workDocs.Load() == nil {
		return errors.New("设计文档读面不可用")
	}
	docs := *r.workDocs.Load()
	if docs == nil {
		return errors.New("设计文档读面不可用")
	}
	if _, err := docs.Read(repo, path); err == nil {
		return errors.New("文档已存在，请用 documentIssues 修订")
	} else if errors.Is(err, docrepo.ErrNoRepo) {
		return errors.New("文档仓库不在册")
	} else if !errors.Is(err, docrepo.ErrNotFound) {
		return err
	}
	front := map[string]any{"title": title, "docType": docType, "system": scope}
	if summary != "" {
		front["summary"] = summary
	}
	if len(tags) > 0 {
		front["metadata"] = map[string]any{"tags": tags}
	}
	if len(providerRefs) == 1 {
		front["providerRef"] = providerRefs[0]
	} else if len(providerRefs) > 1 {
		front["providerRef"] = providerRefs
	}
	if len(environments) > 0 {
		front["environments"] = environments
	}
	rawFront, err := yaml.Marshal(front)
	if err != nil {
		return err
	}
	content := "---\n" + string(rawFront) + "---\n\n# " + title + "\n\n" + body + "\n"
	d := &draft.Draft{
		Kind: docrepo.DraftKind, Scope: repo, Name: path, BaseSHA: "",
		Content: []byte(content), FieldManager: "work-context:proposal",
		ReasonRef: fmt.Sprintf("run/%d", run.Run),
		Anchor:    "context/new/" + repo + "/" + path + "/" + workTextHash(content),
		Summary:   fmt.Sprintf("运行 #%d 提议新建 DesignDoc/%s/%s：%s。请核对正文与证据后审批。", run.Run, repo, path, trimProposalReason(reason)),
	}
	return r.stageWorkDraft(d, run.WorkScope())
}

func workTextHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func containsAnySecretValue(text string, values []string) bool {
	for _, value := range values {
		if len(value) >= 8 && strings.Contains(text, value) {
			return true
		}
	}
	return false
}

func validateProviderSpec(spec map[string]any, scope string, knownSecrets map[string]bool, secretValues []string) ([]string, error) {
	if len(spec) == 0 {
		return nil, errors.New("Provider 声明为空")
	}
	allowed := map[string]bool{
		"auth": true, "capabilityRefs": true, "config": true, "connector": true,
		"daemon": true, "deprecated": true, "enabled": true, "endpoint": true,
		"kind": true, "labels": true, "promptTemplates": true, "remote": true,
		"system": true, "trustLevel": true, "type": true, "upstreamRef": true,
	}
	for key := range spec {
		if !allowed[key] {
			return nil, fmt.Errorf("Provider spec 含未知字段 %s", key)
		}
	}
	kind, _ := spec[schemelib.ProviderFieldKind].(string)
	if !schemelib.ProviderSpecKind(kind).Valid() {
		return nil, errors.New("Provider kind 无效")
	}
	if err := scheme.ValidateProviderSubtypeSpec(spec); err != nil {
		return nil, err
	}
	if owner, present := spec[schemelib.ProviderFieldSystem]; present {
		text, ok := owner.(string)
		if !ok || text != "" && text != scope {
			return nil, errors.New("Provider 不得声明其他系统归属")
		}
	}
	var refs []string
	if auth, present := spec[schemelib.ProviderFieldAuth]; present {
		m, ok := auth.(map[string]any)
		if !ok {
			return nil, errors.New("Provider auth 必须是对象")
		}
		for key, value := range m {
			switch key {
			case schemelib.ProviderSpecAuthFieldSecret:
				secret, ok := value.(map[string]any)
				if !ok {
					return nil, errors.New("Provider auth.secret 必须是引用对象")
				}
				for sk := range secret {
					if sk != schemelib.ProviderSpecAuthSecretFieldSource && sk != schemelib.ProviderSpecAuthSecretFieldRotation {
						return nil, fmt.Errorf("Provider auth.secret 含未知字段 %s", sk)
					}
				}
				source, _ := secret[schemelib.ProviderSpecAuthSecretFieldSource].(string)
				if source == "" || !isWorkReference(source) {
					return nil, errors.New("Provider auth.secret.source 必须是 secret:/env:/vault:/keychain: 引用")
				}
				refs = append(refs, source)
			case schemelib.ProviderSpecAuthFieldSecretRef:
				ref, ok := value.(string)
				if !ok || ref == "" || !isWorkReference(ref) {
					return nil, errors.New("Provider auth.secretRef 必须是引用式取值")
				}
				refs = append(refs, ref)
			case schemelib.ProviderSpecAuthFieldAccount, schemelib.ProviderSpecAuthFieldScheme:
				if text, ok := value.(string); ok && text != "" && sysref.Protected(key) && !isWorkReference(text) {
					return nil, fmt.Errorf("Provider auth.%s 疑似明文凭据", key)
				}
			default:
				return nil, fmt.Errorf("Provider auth 含未知字段 %s", key)
			}
		}
	}
	for _, ref := range refs {
		if strings.HasPrefix(ref, "secret:") {
			name := strings.TrimPrefix(ref, "secret:")
			if !knownSecrets[name] {
				return nil, fmt.Errorf("Provider 引用的密钥 %s 不在账", ref)
			}
		}
	}
	if err := scanProviderSecrets(spec, "", secretValues); err != nil {
		return nil, err
	}
	return refs, nil
}

func scanProviderSecrets(value any, path string, secretValues []string) error {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			next := key
			if path != "" {
				next = path + "." + key
			}
			if text, ok := item.(string); ok {
				if containsAnySecretValue(text, secretValues) {
					return fmt.Errorf("Provider 声明包含明文密钥值（%s）", next)
				}
				if !isWorkReference(text) && workflow.RedactSecrets(text) != text {
					return fmt.Errorf("Provider 声明疑似包含明文凭据（%s）", next)
				}
			}
			if err := scanProviderSecrets(item, next, secretValues); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range v {
			if err := scanProviderSecrets(item, path, secretValues); err != nil {
				return err
			}
		}
	case []string:
		for _, item := range v {
			if containsAnySecretValue(item, secretValues) || !isWorkReference(item) && workflow.RedactSecrets(item) != item {
				return fmt.Errorf("Provider 声明包含疑似凭据（%s）", path)
			}
		}
	}
	return nil
}

func isWorkReference(s string) bool {
	for _, prefix := range []string{"secret:", "env:", "vault:", "keychain:"} {
		if strings.HasPrefix(s, prefix) && len(strings.TrimPrefix(s, prefix)) > 0 {
			return true
		}
	}
	return false
}

func (r *connectorAgentRuntime) proposeProvider(run workflow.RunRecord, issue providerProposal, knownSecrets map[string]bool, secretValues []string) error {
	name := strings.TrimSpace(issue.Name)
	if !workProposalName.MatchString(name) {
		return errors.New("Provider 名称无效")
	}
	reason, err := cleanProposalText(issue.Reason, 1024)
	if err != nil {
		return err
	}
	if _, err := validateProviderSpec(issue.Spec, run.WorkScope(), knownSecrets, secretValues); err != nil {
		return err
	}
	var current *repository.Object
	if r.repo != nil {
		obj, getErr := r.repo.Get(context.Background(), schemelib.KindProvider, "global", name)
		if getErr == nil {
			current = obj
		} else if !errors.Is(getErr, repository.ErrNotFound) {
			return getErr
		}
	}
	action := strings.ToLower(strings.TrimSpace(issue.Action))
	if action == "" {
		if current != nil {
			action = "update"
		} else {
			action = "create"
		}
	}
	switch action {
	case "create":
		if current != nil {
			return errors.New("Provider 已存在，请使用 action=update")
		}
	case "update":
		if current == nil {
			return errors.New("Provider 不存在，请使用 action=create")
		}
	default:
		return errors.New("Provider action 只支持 create 或 update")
	}
	var baseRV int64
	if current != nil {
		baseRV = current.ResourceVersion
	}
	envelope := map[string]any{
		"apiVersion": "core/v1",
		"kind":       schemelib.KindProvider,
		"metadata":   map[string]any{"name": name, "scope": "global"},
		"spec":       issue.Spec,
	}
	content, err := yaml.Marshal(envelope)
	if err != nil {
		return err
	}
	if len(content) > 64<<10 {
		return errors.New("Provider 声明过大")
	}
	verb := "创建"
	if action == "update" {
		verb = "更新"
	}
	d := &draft.Draft{
		Kind: schemelib.KindProvider, Scope: "global", Name: name, BaseRV: baseRV,
		Content: content, FieldManager: "work-context:proposal",
		ReasonRef: fmt.Sprintf("run/%d", run.Run),
		Anchor:    "context/provider/" + name + "/" + action + "/" + fmt.Sprint(baseRV) + "/" + workTextHash(string(content)),
		Summary:   fmt.Sprintf("运行 #%d 提议%s Provider/global/%s：%s。请核对配置、连接器与密钥引用后审批。", run.Run, verb, name, trimProposalReason(reason)),
	}
	return r.stageWorkDraft(d, run.WorkScope())
}

type workSecretOutcome struct {
	known    map[string]bool
	written  int
	reused   int
	rejected int
	values   []string
}

func (r *connectorAgentRuntime) applyWorkSecrets(run workflow.RunRecord, proposals []secretProposal) workSecretOutcome {
	out := workSecretOutcome{known: map[string]bool{}}
	existing := map[string]string{}
	if r.secrets != nil {
		if rows, err := r.secrets.List(); err == nil {
			for _, row := range rows {
				existing[row.Name] = row.System
				out.known[row.Name] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, p := range proposals {
		name := strings.TrimSpace(p.Name)
		if !workSecretName.MatchString(name) || seen[name] {
			out.rejected++
			continue
		}
		seen[name] = true
		owner := "all"
		if strings.TrimSpace(p.System) != "" {
			system := strings.TrimSpace(p.System)
			if system != "all" && (run.WorkScope() == "" || system != run.WorkScope()) {
				out.rejected++
				continue
			}
			owner = system
		}
		value := p.Value
		generate := p.Generate
		if generate && value != "" {
			out.rejected++
			continue
		}
		if !generate && (len(value) < 8 || len(value) > 4096) {
			out.rejected++
			continue
		}
		if existingOwner, exists := existing[name]; exists {
			if generate && !p.Overwrite {
				if existingOwner != owner && existingOwner != "all" {
					out.rejected++
					continue
				}
				out.reused++
				continue
			}
			if !p.Overwrite || existingOwner != owner && existingOwner != "all" {
				out.rejected++
				continue
			}
		}
		if r.secrets == nil {
			out.rejected++
			continue
		}
		if generate {
			length := p.Length
			if length == 0 {
				length = 32
			}
			if length < 16 || length > 64 {
				out.rejected++
				continue
			}
			raw := make([]byte, length)
			if _, err := rand.Read(raw); err != nil {
				out.rejected++
				continue
			}
			value = base64.RawURLEncoding.EncodeToString(raw)
		}
		if value == "" {
			out.rejected++
			continue
		}
		if err := r.secrets.SetForSystem(name, value, owner); err != nil {
			out.rejected++
			continue
		}
		existing[name] = owner
		out.known[name] = true
		out.values = append(out.values, value)
		out.written++
	}
	return out
}
