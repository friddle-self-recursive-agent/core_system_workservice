// session_raw_archive.go —— #276 service/agent 原始会话对话 raw 写入 + git commit 关联提取。
//
// 原则（2026-12-05 用户令）：
//   - 执行面改动了什么，`.agent` / dsh 里的 session 对话要作为原始 raw 写入保存（不摘要、不加工），
//     存 docs DB（kind=SessionLog, scope=global, name=session-raw-run<N>-<node>），从 run 视图可展开；
//   - 无论会话完成还是失败退出都写入（失败会话的原始对话往往是最关键的排障证据）；
//   - 同轮提取分支真实 commit（sha + message + files + GitHub URL）挂入 run.relations.commits。
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/klauspost/compress/zstd"
	"gopkg.in/yaml.v3"
)

// rawSessionMaxBytes 单条原始对话写入上限（4MB——常规会话 20KB~500KB 全量原样保留，仅防异常巨文件打爆 SQLite）。
const rawSessionMaxBytes = 4 << 20

// sessionRawDocName 原始会话写入对象名（同 run 同节点幂等锚）。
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

// sessionTranscriptUncapturedPrefix #312 显式未捕获形态。
const sessionTranscriptUncapturedPrefix = "transcript 未捕获（原因："

// serviceSessionTag 宿主 service-session.mjs 同形态 tag（wf_run_node，非法字符→下划线）。
// 宿主侧据此落 service-<tag>.log 与 service-<tag>.session.jsonl.zstd（#312 会话侧车）。
func serviceSessionTag(spawnRec workflow.ServiceSpawnRecord) string {
	raw := fmt.Sprintf("%s_%d_%s", spawnRec.Workflow, spawnRec.Run, spawnRec.Node)
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// sessionTranscriptSidecarPath dsh 会话导出侧车路径（宿主 service-session.mjs 会话退出后
// 把新建 dsh 会话的 session.v4.jsonl.zstd 原样拷贝到 logs/——#312 pid 锚 transcript 来源）。
func sessionTranscriptSidecarPath(spawnRec workflow.ServiceSpawnRecord) string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, "logs", "service-"+serviceSessionTag(spawnRec)+".session.jsonl.zstd")
}

// sessionPromptPath 首轮 prompt 落盘路径（service-session.mjs writeFileSync 同形态）。
func sessionPromptPath(spawnRec workflow.ServiceSpawnRecord) string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".dsh", "service-session-"+serviceSessionTag(spawnRec)+".md")
}

// readSessionPromptText 读首轮 prompt 原文（缺席=空串，不炸）。
func readSessionPromptText(spawnRec workflow.ServiceSpawnRecord) string {
	p := sessionPromptPath(spawnRec)
	if p == "" {
		return ""
	}
	data, err := readRawFileBounded(p, rawSessionMaxBytes)
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(data), "\n")
}

// findSessionTranscript #312/#331：service 会话 transcript 捕获（无完成回执附带字段的兼容入口）。
func findSessionTranscript(spawnRec workflow.ServiceSpawnRecord, sessionID string) (string, string, string) {
	return findSessionTranscriptWithReceipt(spawnRec, sessionID, workflow.TriggerRecord{})
}

// isZstdPayload 判断字节或路径是否为 zstd 压缩流（魔数 0x28 0xB5 0x2F 0xFD 或 .zstd 后缀）。
func isZstdPayload(path string, data []byte) bool {
	if len(data) >= 4 && data[0] == 0x28 && data[1] == 0xb5 && data[2] == 0x2f && data[3] == 0xfd {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(path)), ".zstd")
}

// findSessionTranscriptWithReceipt #312/#331：service 会话 transcript 捕获。
// 优先级：
//  1. 完成回执（ServiceSessionCompleted）直接内联的 rec.Transcript 正文；
//  2. 完成回执携带的 rec.TranscriptPath（宿主侧车或 dsh session 存储路径，支持 zstd jsonl / 纯 jsonl / 纯文本）；
//  3. 确定性侧车路径 logs/service-<tag>.session.jsonl.zstd（兼容旧版宿主未传 transcriptPath）；
//  4. 真实 session-* 锚的 dsh 会话存储直读兜底（~/.dsh/sessions/*/<sid>/session.v4.jsonl.zstd）。
//
// 返回 (来源路径, transcript 正文, 未捕获原因)。transcript 空=未捕获，原因必非空。
func findSessionTranscriptWithReceipt(spawnRec workflow.ServiceSpawnRecord, sessionID string, rec workflow.TriggerRecord) (string, string, string) {
	path, text, note, _ := dshTranscriptAndReply(spawnRec, sessionID, rec)
	return path, text, note
}

func dshTranscriptAndReply(spawnRec workflow.ServiceSpawnRecord, sessionID string, rec workflow.TriggerRecord) (string, string, string, string) {
	if inline := strings.TrimSpace(rec.Transcript); inline != "" {
		return strings.TrimSpace(rec.TranscriptPath), inline, "", ""
	}
	explicitPath := strings.TrimSpace(rec.TranscriptPath)
	rawCandidates := make([]string, 0, 6)
	if explicitPath != "" {
		rawCandidates = append(rawCandidates, explicitPath)
	}
	rawCandidates = append(rawCandidates, sessionTranscriptSidecarPath(spawnRec))
	// 真实 session-* 锚：宿主侧车缺席时直读 dsh 会话存储（<home>/.dsh/sessions/<slug>/<sid>/
	// session.v4.jsonl.zstd）——正文本就在此，侧车只是拷贝。pid 锚无真实 sid，跳过此路。
	for _, rawSID := range []string{rec.SessionID, sessionID} {
		if sid := strings.TrimSpace(rawSID); sid != "" && !strings.HasPrefix(sid, "pid:") {
			rawCandidates = append(rawCandidates, sessionDshStoreCandidates(sid)...)
		}
	}
	seen := map[string]bool{}
	var lastPath string
	var lastNote string
	for _, p := range rawCandidates {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		lastPath = p
		data, err := readRawFileBounded(p, rawSessionMaxBytes)
		if err != nil {
			lastNote = sessionTranscriptUncapturedPrefix + "宿主 dsh 会话侧车缺席 " + p +
				"（旧版宿主命令未落侧车或会话未持久化））"
			continue
		}
		var tr, reply string
		if isZstdPayload(p, data) {
			jsonl, err := zstdDecodeBounded(data)
			if err != nil {
				lastNote = sessionTranscriptUncapturedPrefix + "侧车 zstd 解码失败 " + p + "（" + err.Error() + "））"
				continue
			}
			tr, reply = extractDshConversation(jsonl)
		} else {
			tr, reply = extractDshConversation(data)
			if strings.TrimSpace(tr) == "" && p == explicitPath {
				tr = strings.TrimSpace(string(data))
			}
		}
		if strings.TrimSpace(tr) == "" {
			lastNote = sessionTranscriptUncapturedPrefix + "侧车 jsonl 无 user/assistant 消息形态 " + p + "）"
			continue
		}
		return p, tr, "", reply
	}
	if lastPath == "" {
		return "", "", sessionTranscriptUncapturedPrefix + "HOME 缺席，侧车路径无从拼起）", ""
	}
	return lastPath, "", lastNote, ""
}

// sessionDshStoreCandidates 真实 session-* 锚在 dsh 会话存储里的直读候选（#331 兜底）。
// 布局=<home>/.dsh/sessions/<slug>/<sid>/session.v4.jsonl.zstd（slug 由 cwd 派生，不可猜
// 故 Glob 一层）；sid 仅作目录名，形态校验防路径穿越（只认 [A-Za-z0-9._-]）。
func sessionDshStoreCandidates(sessionID string) []string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil
	}
	for _, r := range sessionID {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_') {
			return nil
		}
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".dsh", "sessions", "*", sessionID, "session.v4.jsonl.zstd"))
	return matches
}

// zstdDecodeBounded 解码 zstd 字节（解码后超限截断——压缩侧已在读入时限过一次）。
func zstdDecodeBounded(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, os.ErrNotExist
	}
	r, err := zstd.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if len(out) > rawSessionMaxBytes {
		out = append(out[:rawSessionMaxBytes], []byte("\n[transcript truncated at 4MiB ceiling]\n")...)
	}
	return out, nil
}

// dshEventLine 侧车 jsonl 行的最小解析面（只取 transcript 需要的形态，不猜其余）。
type dshEventLine struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Cwd  string `json:"cwd"`
	Data struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		ID      string `json:"id"`
		Cwd     string `json:"cwd"`
		Message *struct {
			Content []struct {
				Type      string `json:"type"`
				Text      string `json:"text"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"content"`
		} `json:"message"`
	} `json:"data"`
}

// extractDshSessionTranscript 从 dsh 会话导出 jsonl 抽 prompt/response 对（原文直取，不摘要）：
// user/message→【user】；assistant/message 的 reasoning/text/tool-call 分形态落行。
func extractDshSessionTranscript(jsonl []byte) string {
	transcript, _ := extractDshConversation(jsonl)
	return transcript
}

func extractDshConversation(jsonl []byte) (string, string) {
	sc := bufio.NewScanner(bytes.NewReader(jsonl))
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	var b strings.Builder
	var reply string
	for sc.Scan() {
		ln := bytes.TrimSpace(sc.Bytes())
		if len(ln) == 0 {
			continue
		}
		var ev dshEventLine
		if json.Unmarshal(ln, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "session":
			fmt.Fprintf(&b, "<!-- dsh session id=%s cwd=%s -->\n\n", ev.ID, ev.Cwd)
		case "user/message":
			texts := dshContentTexts(ev.Data.Content)
			if strings.TrimSpace(texts) == "" {
				continue
			}
			b.WriteString("【user】\n" + texts + "\n\n")
		case "assistant/message":
			if ev.Data.Message == nil {
				continue
			}
			var segs, visible []string
			for _, c := range ev.Data.Message.Content {
				switch c.Type {
				case "reasoning":
					if strings.TrimSpace(c.Text) != "" {
						segs = append(segs, "（思考）"+c.Text)
					}
				case "text":
					if strings.TrimSpace(c.Text) != "" {
						segs = append(segs, c.Text)
						visible = append(visible, c.Text)
					}
				case "tool-call":
					args := c.Arguments
					if len(args) > 400 {
						args = args[:400] + "…"
					}
					segs = append(segs, "⚙ "+c.Name+" "+args)
				}
			}
			if len(visible) > 0 {
				reply = strings.Join(visible, "\n")
			}
			if len(segs) == 0 {
				continue
			}
			b.WriteString("【assistant】\n" + strings.Join(segs, "\n") + "\n\n")
		}
	}
	return b.String(), reply
}

// dshContentTexts 拼 content[].text（跳过系统注入快照外的空文本项）。
func dshContentTexts(items []struct {
	Type string `json:"type"`
	Text string `json:"text"`
}) string {
	var parts []string
	for _, c := range items {
		if strings.TrimSpace(c.Text) != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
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

// sessionLogIssueRef #333 SessionLog 结构化 issue 关联锚（由 run.involved / run.relations.issues 推导）。
type sessionLogIssueRef struct {
	Repo   string `yaml:"repo,omitempty"`
	Number int64  `yaml:"number,omitempty"`
	Key    string `yaml:"key,omitempty"`
	URL    string `yaml:"url,omitempty"`
}

// sessionLogCommitRef #333 SessionLog 结构化 commit 关联锚。
type sessionLogCommitRef struct {
	SHA     string   `yaml:"sha"`
	Short   string   `yaml:"short,omitempty"`
	Repo    string   `yaml:"repo,omitempty"`
	Branch  string   `yaml:"branch,omitempty"`
	Message string   `yaml:"message,omitempty"`
	URL     string   `yaml:"url,omitempty"`
	Files   []string `yaml:"files,omitempty"`
}

// sessionLogDocRef #333 SessionLog 结构化关联文档锚（排除自身避免自环）。
type sessionLogDocRef struct {
	Kind  string `yaml:"kind"`
	Scope string `yaml:"scope,omitempty"`
	Name  string `yaml:"name"`
	Role  string `yaml:"role,omitempty"`
}

// sessionLogRefs #333 SessionLog 写入时写入的结构化 ref 面（前端直接渲染关联区，不再从名字里猜 run 号）。
type sessionLogRefs struct {
	Run      int64                 `yaml:"run,omitempty"`
	Workflow string                `yaml:"workflow,omitempty"`
	Node     string                `yaml:"node,omitempty"`
	Phase    string                `yaml:"phase,omitempty"`
	Involved string                `yaml:"involved,omitempty"`
	Title    string                `yaml:"title,omitempty"` // #359 run 任务名（#339 人读名——会话页标题带任务名）
	Issue    *sessionLogIssueRef   `yaml:"issue,omitempty"`
	Commits  []sessionLogCommitRef `yaml:"commits,omitempty"`
	Docs     []sessionLogDocRef    `yaml:"docs,omitempty"`
}

// buildSessionLogRefs 从 run + spawnRec + 已采集 commits 派生结构化 refs（纯函数）。
func buildSessionLogRefs(docName string, run workflow.RunRecord, spawnRec workflow.ServiceSpawnRecord, commits []workflow.RunCommitRef, ghOwner string) sessionLogRefs {
	refs := sessionLogRefs{
		Run:      run.Run,
		Workflow: strings.TrimSpace(run.Workflow),
		Node:     strings.TrimSpace(spawnRec.Node),
		Phase:    strings.TrimSpace(spawnRec.Phase),
		Involved: strings.TrimSpace(run.Involved),
		// #359：run 任务名随写入归档——会话页标题直接带人读任务名，不再只读「节点 · run #N」。
		Title: strings.TrimSpace(run.Title),
	}
	if refs.Phase == "" {
		refs.Phase = strings.TrimSpace(run.Phase)
	}
	// issue 锚：优先由 run.Involved 推导（Repository/<scope>/<repo>#<n>），缺席回退 run.Relations.Issues[0]。
	if repoName, issueNo := involvedRepoAndIssue(run.Involved); repoName != "" && issueNo != "" {
		num, _ := strconv.ParseInt(issueNo, 10, 64)
		url := ""
		if strings.TrimSpace(ghOwner) != "" && num > 0 {
			url = fmt.Sprintf("https://github.com/%s/%s/issues/%d", strings.TrimSpace(ghOwner), repoName, num)
		}
		// 若 run.Relations.Issues 已有同号条目的 URL，优先保留。
		for _, it := range run.Relations.Issues {
			if (it.Repo == "" || it.Repo == repoName) && (it.Key == issueNo || (num > 0 && it.Number == num)) && strings.TrimSpace(it.URL) != "" {
				url = strings.TrimSpace(it.URL)
				break
			}
		}
		refs.Issue = &sessionLogIssueRef{Repo: repoName, Number: num, Key: issueNo, URL: url}
	} else if len(run.Relations.Issues) > 0 {
		it := run.Relations.Issues[0]
		if it.Repo != "" || it.Number > 0 || it.Key != "" {
			refs.Issue = &sessionLogIssueRef{
				Repo:   strings.TrimSpace(it.Repo),
				Number: it.Number,
				Key:    strings.TrimSpace(it.Key),
				URL:    strings.TrimSpace(it.URL),
			}
		}
	}
	// commits：合并 run.Relations.Commits 与显式传入的 commits，按 SHA 去重保序。
	seenSHA := map[string]bool{}
	appendCommit := func(c workflow.RunCommitRef) {
		sha := strings.TrimSpace(c.SHA)
		if sha == "" || seenSHA[sha] {
			return
		}
		seenSHA[sha] = true
		short := strings.TrimSpace(c.Short)
		if short == "" && len(sha) > 7 {
			short = sha[:7]
		}
		refs.Commits = append(refs.Commits, sessionLogCommitRef{
			SHA:     sha,
			Short:   short,
			Repo:    strings.TrimSpace(c.Repo),
			Branch:  strings.TrimSpace(c.Branch),
			Message: strings.TrimSpace(c.Message),
			URL:     strings.TrimSpace(c.URL),
			Files:   c.Files,
		})
	}
	for _, c := range run.Relations.Commits {
		appendCommit(c)
	}
	for _, c := range commits {
		appendCommit(c)
	}
	// docs：合并 run.NodeArtifacts（排除本条 SessionLog 自身，避免自环）。
	seenDoc := map[string]bool{}
	for _, a := range run.NodeArtifacts {
		kind := strings.TrimSpace(a.Kind)
		name := strings.TrimSpace(a.Name)
		scope := strings.TrimSpace(a.Scope)
		if scope == "" {
			scope = "global"
		}
		if kind == "" || name == "" || (kind == "SessionLog" && name == docName) {
			continue
		}
		k := kind + "/" + scope + "/" + name
		if seenDoc[k] {
			continue
		}
		seenDoc[k] = true
		refs.Docs = append(refs.Docs, sessionLogDocRef{
			Kind:  kind,
			Scope: scope,
			Name:  name,
			Role:  strings.TrimSpace(a.Role),
		})
	}
	return refs
}

// sessionLogStatusOf 从 spawnRec.Status 映射会话终态形态（#333：终态默认只读禁 AI 修改）。
func sessionLogStatusOf(spawnRec workflow.ServiceSpawnRecord) string {
	switch strings.ToLower(strings.TrimSpace(string(spawnRec.Status))) {
	case "completed", "done", "succeeded":
		return "completed"
	case "failed", "error":
		return "failed"
	case "running", "dispatched":
		return "running"
	default:
		return "ended" // 写入动作发生在会话退出后，未显式带态按已结束记
	}
}

// buildSessionLogYAML 把原始对话原文无损包装为 SessionLog 文档对象（YAML 字面量安全序列化，不摘要不加工）。
func buildSessionLogYAML(docName string, run workflow.RunRecord, spawnRec workflow.ServiceSpawnRecord, sessionID, sourcePath, promptPath, prompt, transcriptPath, transcript, transcriptNote, capturedAt, raw string, refs sessionLogRefs) ([]byte, error) {
	doc := struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name   string            `yaml:"name"`
			Scope  string            `yaml:"scope"`
			Labels map[string]string `yaml:"labels"`
		} `yaml:"metadata"`
		Spec struct {
			Run            int64          `yaml:"run"`
			Workflow       string         `yaml:"workflow"`
			Node           string         `yaml:"node"`
			Phase          string         `yaml:"phase"`
			Status         string         `yaml:"status"`
			SessionID      string         `yaml:"sessionId,omitempty"`
			SourcePath     string         `yaml:"sourcePath,omitempty"`
			PromptPath     string         `yaml:"promptPath,omitempty"`
			Prompt         string         `yaml:"prompt,omitempty"`
			TranscriptPath string         `yaml:"transcriptPath,omitempty"`
			Transcript     string         `yaml:"transcript,omitempty"`
			TranscriptNote string         `yaml:"transcriptNote,omitempty"`
			CapturedAt     string         `yaml:"capturedAt"`
			Format         string         `yaml:"format"`
			Raw            string         `yaml:"raw"`
			Refs           sessionLogRefs `yaml:"refs"`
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
	doc.Spec.Status = sessionLogStatusOf(spawnRec)
	doc.Spec.SessionID = sessionID
	doc.Spec.SourcePath = sourcePath
	doc.Spec.PromptPath = promptPath
	doc.Spec.Prompt = prompt
	doc.Spec.TranscriptPath = transcriptPath
	doc.Spec.Transcript = transcript
	doc.Spec.TranscriptNote = transcriptNote
	doc.Spec.CapturedAt = capturedAt
	// #312：raw/transcript 任一真捕获=raw；全缺=metadata。
	if strings.TrimSpace(raw) != "" || strings.TrimSpace(transcript) != "" {
		doc.Spec.Format = "raw"
	} else {
		doc.Spec.Format = "metadata"
	}
	doc.Spec.Raw = raw
	doc.Spec.Refs = refs
	return yaml.Marshal(&doc)
}

// archiveAgentSession writes the common SessionLog and its run reference from
// either a connector receipt or a host session store.
func archiveAgentSession(ctx context.Context, repo repository.Repository, runs *workflow.RunLog,
	run workflow.RunRecord, spawn workflow.ServiceSpawnRecord, name, owner string, session workflow.AgentSession) (workflow.RawSessionRef, workflow.AgentConversation, error) {
	var ref workflow.RawSessionRef
	conversation, err := session.Conversation()
	if err != nil {
		return ref, conversation, err
	}
	capturedAt := time.Now().UTC().Format(time.RFC3339Nano)
	refs := buildSessionLogRefs(name, run, spawn, run.Relations.Commits, owner)
	content, err := buildSessionLogYAML(name, run, spawn, conversation.SessionID, conversation.SourcePath,
		conversation.PromptPath, conversation.Prompt, conversation.TranscriptPath, conversation.Transcript,
		conversation.TranscriptNote, capturedAt, conversation.Raw, refs)
	if err != nil {
		return ref, conversation, err
	}
	obj := &repository.Object{Kind: "SessionLog", Scope: "global", Name: name, Content: content}
	if old, err := repo.Get(ctx, obj.Kind, obj.Scope, obj.Name); err == nil && old != nil {
		obj.ResourceVersion = old.ResourceVersion
	}
	if _, _, err := repo.Write(ctx, obj, "workflow-engine", fmt.Sprintf("session-raw:run:%d:%s", run.Run, spawn.Node)); err != nil {
		return ref, conversation, err
	}
	source := conversation.SourcePath
	if source == "" {
		source = conversation.TranscriptPath
	}
	ref = workflow.RawSessionRef{Node: spawn.Node, Phase: spawn.Phase, SessionID: conversation.SessionID,
		DocKind: obj.Kind, DocScope: obj.Scope, DocName: obj.Name, SourcePath: source, CapturedAt: capturedAt,
		Resume: conversation.Resume,
		Bytes:  len(conversation.Raw) + len(conversation.Transcript) + len(conversation.Prompt)}
	if run.SuspendWhy == workflow.SuspendAgentCLI {
		ref.Attempt = workflow.AttemptID(run)
	}
	if runs != nil && !runs.RecordRawSession(run.Run, ref) {
		return ref, conversation, fmt.Errorf("workflow session reference could not be recorded")
	}
	return ref, conversation, nil
}

type dshAgentSession struct {
	spawn      workflow.ServiceSpawnRecord
	id         string
	completion workflow.TriggerRecord
}

var _ workflow.AgentSession = dshAgentSession{}

func (s dshAgentSession) Conversation() (workflow.AgentConversation, error) {
	sourcePath, raw := findRawSessionSource(s.spawn, s.id)
	prompt := readSessionPromptText(s.spawn)
	path, transcript, note, reply := dshTranscriptAndReply(s.spawn, s.id, s.completion)
	promptPath := ""
	if prompt != "" {
		promptPath = sessionPromptPath(s.spawn)
	}
	if transcript == "" && note == "" && len(raw) == 0 {
		note = sessionTranscriptUncapturedPrefix + "宿主日志与会话文件均缺席（会话锚=" + s.id + "））"
	}
	return workflow.AgentConversation{SessionID: s.id, SourcePath: sourcePath, PromptPath: promptPath, Prompt: prompt,
		TranscriptPath: path, Transcript: transcript, Reply: reply, TranscriptNote: note, Raw: string(raw)}, nil
}

// archiveServiceSessionRaw 把 service 会话原始对话写入为 SessionLog 并回写 run.rawSessions（无回执附带字段的兼容入口）。
// #312：pid 锚（宿主未回 sessionId）也必须有正文——transcript（dsh 会话侧车解码）/prompt/宿主
// 日志任一在场即落 raw；全缺仍写入并带显式「transcript 未捕获（原因）」形态，不再静默缺席。
// #333：写入时同时写入结构化 spec.refs（run/workflow/node/phase/involved/issue/commits/docs）
// 与 spec.status（completed/failed/ended），供会话页直接格式化展示与跳转。
func (b *serviceSpawnBridge) archiveServiceSessionRaw(run workflow.RunRecord, spawnRec workflow.ServiceSpawnRecord, sessionID string) {
	b.archiveServiceSessionRawWithReceipt(run, spawnRec, sessionID, workflow.TriggerRecord{})
}

// archiveServiceSessionRawWithReceipt 把 service 会话原始对话写入为 SessionLog、回写 run.rawSessions，
// 并同步落一条 service-session 类型的 LLM 透明快照（#331：prompt + 回复/transcript 或显式未捕获形态）。
// #312/#331：所有 service 会话锚（真实 session-* 与 pid:*）均捕获正文；全缺仍写入并带显式
// 「transcript 未捕获（原因）」形态，不再静默缺席。
func (b *serviceSpawnBridge) archiveServiceSessionRawWithReceipt(run workflow.RunRecord, spawnRec workflow.ServiceSpawnRecord, sessionID string, rec workflow.TriggerRecord) (replyText string) {
	if b == nil || b.repo == nil || run.Run <= 0 {
		return
	}
	docName := sessionRawDocName(run.Run, spawnRec.Node)
	// 从 runs 读最新关联（若调用方已先 RecordCommits / RecordArtifact，补全 commits 与 docs）。
	latestRun := run
	if b.runs != nil {
		for _, cur := range b.runs.State().Runs {
			if cur.Run == run.Run {
				latestRun = cur
				break
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ref, conversation, err := archiveAgentSession(ctx, b.repo, b.runs, latestRun, spawnRec, docName,
		ghOwnerOf(b.repo), dshAgentSession{spawn: spawnRec, id: sessionID, completion: rec})
	if err != nil {
		b.logf("service 会话归档失败（run=%d node=%s doc=%s）: %v", run.Run, spawnRec.Node, docName, err)
		return
	}
	replyText = strings.TrimSpace(conversation.Reply)
	if replyText == "" {
		replyText = strings.TrimSpace(conversation.Transcript)
	}
	if replyText == "" {
		replyText = strings.TrimSpace(conversation.Raw)
	}
	if conversation.Raw == "" && strings.TrimSpace(conversation.Transcript) == "" && strings.TrimSpace(conversation.Prompt) == "" {
		b.logf("service 会话正文未捕获（run=%d node=%s）: %s", run.Run, spawnRec.Node, conversation.TranscriptNote)
	}
	if b.runs != nil {
		reply := strings.TrimSpace(conversation.Transcript)
		if reply == "" {
			reply = strings.TrimSpace(conversation.Raw)
		}
		if reply == "" {
			reply = conversation.TranscriptNote
		}
		refs := []string{ref.DocKind + "/" + ref.DocScope + "/" + ref.DocName}
		if sid := strings.TrimSpace(ref.SessionID); sid != "" {
			refs = append(refs, sid)
		}
		snap := workflow.NewLLMSnapshot(spawnRec.Node, spawnRec.Phase, spawnRec.Op, "service-session",
			conversation.Prompt, "", "", "", nil, refs).WithResponse(reply).WithAgentReply(conversation.Reply)
		b.runs.AttachLLMSnapshot(run.Run, snap)
	}
	return replyText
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
