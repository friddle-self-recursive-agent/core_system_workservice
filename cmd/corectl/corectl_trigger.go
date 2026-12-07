// corectl_trigger.go —— #336 流程问题 2：CLI 触发元数据抽取与 design-doc publish/apply 闭环。
//
// 病灶：文档经 git CLI 提交后，publish/apply 面缺从 git commit / 侧车 / frontmatter 提取
// 结构化触发元数据（core/trigger-run / core/trigger-event / core/trigger-issue /
// core/trigger-kind / core/lesson-repeat）的入口，导致 provenance 落不到对象 metadata 与
// apply_log。本文件为 corectl apply 与 corectl design-apply 提供统一的抽取、校验与投递面。
package main

import (
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
)

type triggerFlags struct {
	fromGit      bool
	commit       string
	triggerRun   string
	triggerEvent string
	triggerIssue string
	triggerKind  string
	lessonRepeat string
	reasonRef    string
}

func (f *triggerFlags) register(fs *flag.FlagSet, defaultFromGit bool) {
	fs.BoolVar(&f.fromGit, "from-git", defaultFromGit, "从 git commit 信息提取结构化触发元数据（core/trigger-* trailers）")
	fs.StringVar(&f.commit, "commit", "", "指定提取触发元数据的 git commit 引用（默认文件最近一次提交）")
	fs.StringVar(&f.triggerRun, "trigger-run", "", "结构化触发源 core/trigger-run（纯数字 run 序号）")
	fs.StringVar(&f.triggerEvent, "trigger-event", "", "结构化触发源 core/trigger-event")
	fs.StringVar(&f.triggerIssue, "trigger-issue", "", "结构化触发源 core/trigger-issue")
	fs.StringVar(&f.triggerKind, "trigger-kind", "", "结构化触发源 core/trigger-kind（如 rule-gap）")
	fs.StringVar(&f.lessonRepeat, "lesson-repeat", "", "结构化触发源 core/lesson-repeat（正整数）")
	fs.StringVar(&f.reasonRef, "reason-ref", "", "审计回链 reasonRef（存在触发元数据时自动附带结构化三元组）")
}

func (f *triggerFlags) cliMap() map[string]string {
	out := map[string]string{}
	set := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	set(apply.LabelTriggerRun, f.triggerRun)
	set(apply.LabelTriggerEvent, f.triggerEvent)
	set(apply.LabelTriggerIssue, f.triggerIssue)
	set(apply.LabelTriggerKind, f.triggerKind)
	set(apply.LabelLessonRepeat, f.lessonRepeat)
	return out
}

var (
	commitTrailerRe = regexp.MustCompile(`(?i)^(core/(?:trigger-run|trigger-event|trigger-issue|trigger-kind|lesson-repeat))\s*:\s*(.+)$`)
	commitInlineRe  = regexp.MustCompile(`(?i)\b(core/(?:trigger-run|trigger-event|trigger-issue|trigger-kind|lesson-repeat))=([^\s,;]+)`)
	commentProvRe   = regexp.MustCompile(`(?i)<!--\s*provenance:\s*([^>]+?)\s*-->`)
)

// extractTriggerLabelsFromCommitMsg 从 git commit message 提取结构化触发元数据（支持
// git trailers `core/trigger-run: 28886`、行内 `core/trigger-run=28886` 与 provenance 注释）。
func extractTriggerLabelsFromCommitMsg(msg string) map[string]string {
	out := map[string]string{}
	for _, m := range commentProvRe.FindAllStringSubmatch(msg, -1) {
		for _, seg := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ';' || r == ' ' || r == '\t' }) {
			if k, v, ok := strings.Cut(seg, "="); ok {
				k = strings.ToLower(strings.TrimSpace(k))
				v = trimQuotes(v)
				if apply.IsTriggerLabelKey(k) && v != "" {
					out[k] = v
				}
			}
		}
	}
	for _, ln := range strings.Split(msg, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if m := commitTrailerRe.FindStringSubmatch(t); len(m) == 3 {
			k := strings.ToLower(strings.TrimSpace(m[1]))
			if v := trimQuotes(m[2]); v != "" {
				out[k] = v
			}
			continue
		}
		for _, m := range commitInlineRe.FindAllStringSubmatch(t, -1) {
			k := strings.ToLower(strings.TrimSpace(m[1]))
			if v := trimQuotes(m[2]); v != "" {
				out[k] = v
			}
		}
	}
	return out
}

// extractTriggerLabelsFromSidecar 读取同目录 `<file>.metadatainfo` 侧车中的 labels: 块。
func extractTriggerLabelsFromSidecar(sidecarPath string) map[string]string {
	b, err := os.ReadFile(sidecarPath)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	inLabels := false
	for _, ln := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "labels:") {
			inLabels = true
			continue
		}
		if !inLabels {
			continue
		}
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if !strings.HasPrefix(ln, " ") && !strings.HasPrefix(ln, "\t") && !strings.HasPrefix(t, "-") {
			inLabels = false
			continue
		}
		item := strings.TrimSpace(strings.TrimPrefix(t, "- "))
		if k, v, ok := strings.Cut(item, ":"); ok {
			k = strings.TrimSpace(k)
			v = trimQuotes(v)
			if apply.IsTriggerLabelKey(k) && v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func extractTriggerLabelsFromGit(dir, commitRef, relPath string) map[string]string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	args := []string{"-C", dir, "log", "-1", "--format=%B"}
	if strings.TrimSpace(commitRef) != "" {
		args = append(args, strings.TrimSpace(commitRef))
	} else if strings.TrimSpace(relPath) != "" {
		args = append(args, "--", relPath)
	}
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return nil
	}
	return extractTriggerLabelsFromCommitMsg(string(out))
}

func trimQuotes(s string) string {
	s = strings.TrimSpace(s)
	return strings.Trim(s, `"'`+"`")
}

// resolveTriggerLabels 合并并校验结构化触发标签（优先级低→高：侧车 < git commit < 文件正文 < CLI 显式参数）。
func resolveTriggerLabels(gitDir, filePath, relPath string, content []byte, tf triggerFlags) (map[string]string, error) {
	merged := map[string]string{}
	mergeIn := func(m map[string]string) {
		for k, v := range m {
			if apply.IsTriggerLabelKey(k) && strings.TrimSpace(v) != "" {
				merged[k] = strings.TrimSpace(v)
			}
		}
	}
	if filePath != "" && filePath != "-" {
		mergeIn(extractTriggerLabelsFromSidecar(filePath + ".metadatainfo"))
	}
	if tf.fromGit || strings.TrimSpace(tf.commit) != "" {
		mergeIn(extractTriggerLabelsFromGit(gitDir, tf.commit, relPath))
	}
	fromDoc, err := apply.ExtractTriggerLabels(content)
	if err != nil {
		return nil, err
	}
	mergeIn(fromDoc)
	mergeIn(tf.cliMap())
	if len(merged) == 0 {
		return nil, nil
	}
	if err := apply.ValidateTriggerLabels(merged); err != nil {
		return nil, err
	}
	return merged, nil
}

type designApplyBody struct {
	Repo         string            `json:"repo"`
	Path         string            `json:"path"`
	BaseSha      string            `json:"baseSha"`
	Content      string            `json:"content"`
	FieldManager string            `json:"fieldManager,omitempty"`
	ReasonRef    string            `json:"reasonRef,omitempty"`
	DryRun       bool              `json:"dryRun,omitempty"`
	Subject      *subject          `json:"subject,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	TriggerRun   string            `json:"triggerRun,omitempty"`
	TriggerEvent string            `json:"triggerEvent,omitempty"`
	TriggerIssue string            `json:"triggerIssue,omitempty"`
	TriggerKind  string            `json:"triggerKind,omitempty"`
	LessonRepeat string            `json:"lessonRepeat,omitempty"`
}

// cmdDesignApply 把本地/git 提交的设计文档经 POST /v1/design-docs/apply 同步进 cored，
// 自动拉取 git commit / 侧车 / frontmatter 中的结构化触发元数据并随请求上报。
func (a *app) cmdDesignApply(args []string) int {
	fs := flag.NewFlagSet("design-apply", flag.ContinueOnError)
	fs.SetOutput(a.err)
	repo := fs.String("repo", "", "设计仓名（缺省从 --dir 的 origin remote 或目录名推导）")
	docPath := fs.String("path", "", "仓内相对文档路径（如 rule/rule_ctx.md；必填）")
	dir := fs.String("dir", ".", "本地设计仓目录（缺省当前目录）")
	file := fs.String("f", "", "本地源文件路径（缺省 <dir>/<path>）")
	baseSha := fs.String("base-sha", "", "乐观锁 baseSha（缺省先 GET 当前文档 blob sha，404 视作新建）")
	fm := fs.String("field-manager", "corectl:design-apply", "fieldManager（审计）")
	dry := fs.Bool("dry-run", false, "只准入校验，不落盘")
	var tf triggerFlags
	tf.register(fs, true)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	relPath := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(*docPath), "./"))
	if relPath == "" {
		fmt.Fprintln(a.err, "用法：corectl design-apply --path <relpath> [--repo R] [--dir DIR] [--from-git] [--commit REV] [--trigger-run N] [--dry-run]")
		return 2
	}
	repoName := strings.TrimSpace(*repo)
	if repoName == "" {
		if _, r, err := publishRepoFromRemote(*dir); err == nil && r != "" {
			repoName = r
		} else if abs, err := filepath.Abs(*dir); err == nil {
			repoName = filepath.Base(abs)
		}
	}
	if repoName == "" {
		fmt.Fprintln(a.err, "错误：缺 --repo（无法从 --dir 推导设计仓名）")
		return 2
	}
	srcFile := strings.TrimSpace(*file)
	if srcFile == "" {
		srcFile = filepath.Join(*dir, filepath.FromSlash(relPath))
	}
	content, err := os.ReadFile(srcFile)
	if err != nil {
		return fail(a, err)
	}
	labels, err := resolveTriggerLabels(*dir, srcFile, relPath, content, tf)
	if err != nil {
		return fail(a, err)
	}
	sha := strings.TrimSpace(*baseSha)
	if sha == "" {
		var cur struct {
			Sha string `json:"sha"`
		}
		getPath := "/v1/design-docs/" + url.PathEscape(repoName) + "/" + relPath
		if err := a.getJSON(getPath, nil, &cur); err == nil {
			sha = cur.Sha
		}
	}
	reasonRef := apply.FormatTriggerReasonRef(tf.reasonRef, labels)
	body := designApplyBody{
		Repo: repoName, Path: relPath, BaseSha: sha,
		Content: string(content), FieldManager: *fm, ReasonRef: reasonRef,
		DryRun: *dry, Subject: &a.subject, Labels: labels,
		TriggerRun:   labels[apply.LabelTriggerRun],
		TriggerEvent: labels[apply.LabelTriggerEvent],
		TriggerIssue: labels[apply.LabelTriggerIssue],
		TriggerKind:  labels[apply.LabelTriggerKind],
		LessonRepeat: labels[apply.LabelLessonRepeat],
	}
	raw, err := a.request(http.MethodPost, "/v1/design-docs/apply", body)
	if err != nil {
		return fail(a, err)
	}
	return a.emit(raw)
}
