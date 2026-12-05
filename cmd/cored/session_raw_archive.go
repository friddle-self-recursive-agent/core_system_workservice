// session_raw_archive.go —— #276 service/agent 原始会话对话 raw 落稿 + git commit 关联提取。
//
// 原则（2026-12-05 用户令）：
//   - 执行面改动了什么，`.agent` / dsh 里的 session 对话要作为原始 raw 落稿保存（不摘要、不加工），
//     存 docs DB（kind=SessionLog, scope=global, name=session-raw-run<N>-<node>），从 run 视图可展开；
//   - 无论会话完成还是失败退出都落稿（失败会话的原始对话往往是最关键的排障证据）；
//   - 同拍提取分支真实 commit（sha + message + files + GitHub URL）挂入 run.relations.commits。
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// rawSessionMaxBytes 单条原始对话落稿上限（4MB——常规会话 20KB~500KB 全量原样保留，仅防异常巨文件打爆 SQLite）。
const rawSessionMaxBytes = 4 << 20

// sessionRawDocName 原始会话落稿对象名（同 run 同节点幂等锚）。
func sessionRawDocName(runN int64, node string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(node)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == ' ' || r == '/' {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "session"
	}
	return fmt.Sprintf("session-raw-run%d-%s", runN, slug)
}

// findRawSessionSource 定位原始会话对话文件（按优先级：显式 LogPath → .agent/dsh 会话文件 → 约定 service-*.log）。
func findRawSessionSource(spawnRec workflow.ServiceSpawnRecord, sessionID string) (string, []byte) {
	candidates := make([]string, 0, 8)
	if p := strings.TrimSpace(spawnRec.LogPath); p != "" {
		candidates = append(candidates, p)
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if sid := strings.TrimSpace(sessionID); sid != "" && !strings.HasPrefix(sid, "pid:") {
			candidates = append(candidates,
				filepath.Join(home, ".agent", "sessions", sid+".jsonl"),
				filepath.Join(home, ".agent", "sessions", sid+".log"),
				filepath.Join(home, ".agent", sid+".jsonl"),
				filepath.Join(home, ".dsh", "sessions", sid+".jsonl"),
				filepath.Join(home, ".dsh", "logs", sid+".log"),
			)
		}
		if fallback := serviceLogPath(spawnRec, ""); fallback != "" {
			candidates = append(candidates, fallback)
		}
		if spawnRec.Workflow != "" && spawnRec.Run > 0 && spawnRec.Node != "" {
			candidates = append(candidates, filepath.Join(home, ".dsh",
				fmt.Sprintf("service-session-%s_%d_%s.md", spawnRec.Workflow, spawnRec.Run, spawnRec.Node)))
		}
	} else if fallback := serviceLogPath(spawnRec, ""); fallback != "" {
		candidates = append(candidates, fallback)
	}
	seen := map[string]bool{}
	for _, p := range candidates {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		data, err := readRawFileBounded(p, rawSessionMaxBytes)
		if err == nil && len(data) > 0 {
			return p, data
		}
	}
	return "", nil
}

// readRawFileBounded 读取原始文件字节（不改写不摘要；超出 maxBytes 时按字节上限截断并留显式尾注）。
func readRawFileBounded(path string, maxBytes int) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	n := st.Size()
	truncated := false
	if maxBytes > 0 && n > int64(maxBytes) {
		n = int64(maxBytes)
		truncated = true
	}
	buf := make([]byte, n)
	readN, err := f.Read(buf)
	if err != nil && readN == 0 {
		return nil, err
	}
	buf = buf[:readN]
	if truncated {
		buf = append(buf, []byte("\n[raw transcript truncated at 4MiB ceiling]\n")...)
	}
	return buf, nil
}

// buildSessionLogYAML 把原始对话原文无损包装为 SessionLog 文档对象（YAML 字面量安全序列化，不摘要不加工）。
func buildSessionLogYAML(docName string, run workflow.RunRecord, spawnRec workflow.ServiceSpawnRecord, sessionID, sourcePath, capturedAt, raw string) ([]byte, error) {
	doc := struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name   string            `yaml:"name"`
			Scope  string            `yaml:"scope"`
			Labels map[string]string `yaml:"labels"`
		} `yaml:"metadata"`
		Spec struct {
			Run        int64  `yaml:"run"`
			Workflow   string `yaml:"workflow"`
			Node       string `yaml:"node"`
			Phase      string `yaml:"phase"`
			SessionID  string `yaml:"sessionId,omitempty"`
			SourcePath string `yaml:"sourcePath,omitempty"`
			CapturedAt string `yaml:"capturedAt"`
			Format     string `yaml:"format"`
			Raw        string `yaml:"raw"`
		} `yaml:"spec"`
	}{
		APIVersion: "core/v1",
		Kind:       "SessionLog",
	}
	doc.Metadata.Name = docName
	doc.Metadata.Scope = "global"
	doc.Metadata.Labels = map[string]string{
		"core/origin": "workflow-engine",
		"run":         fmt.Sprint(run.Run),
	}
	doc.Spec.Run = run.Run
	doc.Spec.Workflow = run.Workflow
	doc.Spec.Node = spawnRec.Node
	doc.Spec.Phase = spawnRec.Phase
	doc.Spec.SessionID = sessionID
	doc.Spec.SourcePath = sourcePath
	doc.Spec.CapturedAt = capturedAt
	doc.Spec.Format = "raw"
	doc.Spec.Raw = raw
	return yaml.Marshal(&doc)
}

// archiveServiceSessionRaw 把 service 会话原始对话落稿为 SessionLog 并回写 run.rawSessions。
func (b *serviceSpawnBridge) archiveServiceSessionRaw(run workflow.RunRecord, spawnRec workflow.ServiceSpawnRecord, sessionID string) {
	if b == nil || b.repo == nil || run.Run <= 0 {
		return
	}
	srcPath, rawBytes := findRawSessionSource(spawnRec, sessionID)
	if len(rawBytes) == 0 {
		return
	}
	docName := sessionRawDocName(run.Run, spawnRec.Node)
	capturedAt := time.Now().UTC().Format(time.RFC3339Nano)
	content, err := buildSessionLogYAML(docName, run, spawnRec, sessionID, srcPath, capturedAt, string(rawBytes))
	if err != nil {
		b.logf("service 桥 raw session 序列化失败（run=%d node=%s）: %v", run.Run, spawnRec.Node, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	obj := &repository.Object{
		Kind:    "SessionLog",
		Scope:   "global",
		Name:    docName,
		Content: content,
	}
	// 同 run 同节点重入时带旧 RV 覆写，避免 ErrAlreadyExists 丢最新完整对话。
	if old, gerr := b.repo.Get(ctx, "SessionLog", "global", docName); gerr == nil && old != nil {
		obj.ResourceVersion = old.ResourceVersion
	}
	if _, _, err := b.repo.Write(ctx, obj, "workflow-engine", fmt.Sprintf("session-raw:run:%d:%s", run.Run, spawnRec.Node)); err != nil {
		b.logf("service 桥 raw session 落稿失败（run=%d node=%s doc=%s）: %v", run.Run, spawnRec.Node, docName, err)
		return
	}
	if b.runs != nil {
		b.runs.RecordRawSession(run.Run, workflow.RawSessionRef{
			Node:       spawnRec.Node,
			Phase:      spawnRec.Phase,
			SessionID:  sessionID,
			DocKind:    "SessionLog",
			DocScope:   "global",
			DocName:    docName,
			SourcePath: srcPath,
			Bytes:      len(rawBytes),
			CapturedAt: capturedAt,
		})
	}
}

// collectBranchCommits 提取分支 agent/issue-<N> 相对 main 的真实 commit 列表（sha+message+files+URL）。
func collectBranchCommits(devRoot, repo, issue, ghOwner string) []workflow.RunCommitRef {
	if strings.TrimSpace(devRoot) == "" || strings.TrimSpace(repo) == "" || strings.TrimSpace(issue) == "" {
		return nil
	}
	dir := filepath.Join(devRoot, repo)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil
	}
	key := strings.TrimSpace(issue)
	candidates := []string{"agent/issue-" + key}
	if i := strings.LastIndex(key, ":"); i >= 0 {
		candidates = append(candidates, "agent/issue-"+key[i+1:])
	}
	for _, br := range candidates {
		out, err := exec.Command("git", "-C", dir, "log", "--format=%H\x1f%s", "main.."+br).Output()
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		var commits []workflow.RunCommitRef
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			parts := strings.SplitN(ln, "\x1f", 2)
			sha := strings.TrimSpace(parts[0])
			if sha == "" {
				continue
			}
			msg := ""
			if len(parts) > 1 {
				msg = strings.TrimSpace(parts[1])
			}
			var files []string
			if fout, ferr := exec.Command("git", "-C", dir, "diff-tree", "--no-commit-id", "--name-only", "-r", sha).Output(); ferr == nil {
				files = trimWritebackItems(strings.Split(string(fout), "\n"))
			}
			short := sha
			if len(short) > 7 {
				short = short[:7]
			}
			url := ""
			if ghOwner != "" {
				url = fmt.Sprintf("https://github.com/%s/%s/commit/%s", ghOwner, repo, sha)
			}
			commits = append(commits, workflow.RunCommitRef{
				SHA:     sha,
				Short:   short,
				Repo:    repo,
				Branch:  br,
				Message: msg,
				URL:     url,
				Files:   files,
			})
		}
		return commits
	}
	return nil
}
