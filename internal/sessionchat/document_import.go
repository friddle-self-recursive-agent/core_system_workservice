package sessionchat

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docimport"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type documentDraft struct {
	File string `json:"file"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	At   int64  `json:"at"`
}

const documentScopePattern = `\bscope\s*[:：=]?\s*([a-z0-9][a-z0-9-]*(?:/[a-z0-9][a-z0-9-]*)?)`

var documentScope = regexp.MustCompile("(?i)" + documentScopePattern)

// Match a whole command. Discussion of an import feature, an example or a
// negation must not write documents or consume the user's other instructions.
var documentImportRequest = regexp.MustCompile(`(?i)^\s*(?:请|帮我|请帮我)?\s*` +
	`(?:(?:把|将)?(?:这个|这些|该|本次)?(?:附件|文档|文件|压缩包|zip)\s*)?` +
	`(?:(?:导入|入库|归档)(?:附件|文件|文档|压缩包|zip)?(?:到|至)?(?:文档库)?` +
	`|存到文档库|import(?:\s+(?:file|zip|attachment))?(?:\s+to)?)` +
	`(?:\s*` + documentScopePattern + `)?\s*[。！!]?\s*$`)

func wantsDocumentImport(text string) bool {
	return documentImportRequest.MatchString(text)
}

// sessionVisible is called while holding the session lock.
func sessionVisible(r *http.Request, sess *Session) bool {
	if sess == nil {
		return false
	}
	ctx := r.Context()
	if sess.Creator != "" && sess.Creator != repository.DocumentActor(ctx) {
		return false
	}
	return sess.DocumentScope == "" || repository.DocumentAllowed(ctx, sess.DocumentScope, "read")
}

func (s *Service) sessionForRequest(r *http.Request) *Session {
	sess := s.sessions()[r.PathValue("id")]
	if !sessionVisible(r, sess) {
		return nil
	}
	return sess
}

func (s *Service) attachDocumentDraft(header *multipart.FileHeader) (*documentDraft, error) {
	entries, _ := os.ReadDir(s.DocumentStaging)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "document-upload-") || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err == nil && s.now().Sub(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(s.DocumentStaging, entry.Name()))
		}
	}
	source, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer source.Close()
	file, err := os.CreateTemp(s.DocumentStaging, "document-upload-")
	if err != nil {
		return nil, err
	}
	n, writeErr := io.Copy(file, io.LimitReader(source, maxFileBytes+1))
	if err := errors.Join(writeErr, file.Close()); err != nil || n != header.Size || n > maxFileBytes {
		_ = os.Remove(file.Name())
		return nil, errors.New("附件暂存失败")
	}
	return &documentDraft{File: filepath.Base(file.Name()), Name: attachmentName(header.Filename), Size: n, At: s.now().UnixMilli()}, nil
}

// handleDocumentTurn consumes an ordinary conversation attachment or a follow-up
// asking to import the staged attachment. It does not send the payload to chatWith.
func (s *Service) handleDocumentTurn(w http.ResponseWriter, r *http.Request, text, requestID string, files []*multipart.FileHeader) bool {
	importing := wantsDocumentImport(text)
	staging := text == "" && s.DocumentImport != nil && len(files) == 1 && strings.EqualFold(path.Ext(files[0].Filename), ".zip")
	s.mu.Lock()
	sess := s.sessionForRequest(r)
	if sess != nil && sess.DocumentDraft != nil && len(files) == 0 && documentScope.FindString(text) == text && text != "" {
		importing = true
	}
	if !staging && (!importing || len(files) == 0 && (sess == nil || sess.DocumentDraft == nil)) {
		s.mu.Unlock()
		return false
	}
	if sess == nil || sess.Creator == "" || sess.Creator != repository.DocumentActor(r.Context()) {
		s.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "请在当前登录账号创建的对话中提交文档"})
		return true
	}
	for _, event := range sess.Events {
		if requestID != "" && event.Type == schemelib.ChatEventTypeUserMessage && event.Data["requestId"] == requestID {
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": event.Seq})
			return true
		}
	}
	if waitingForAnswer(sess) {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "请先回答会话中的问题"})
		return true
	}
	if sess.turning && r.Context().Value(queuedTurnKey{}) == nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "请等当前处理结束"})
		return true
	}
	if s.DocumentImport == nil || s.DocumentStaging == "" {
		s.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "cored 未启用文档导入"})
		return true
	}
	if len(files) > 1 || len(files) == 1 && !docimport.Supported(files[0].Filename) {
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请发送一个文件或包含整批文件的 ZIP"})
		return true
	}
	scope := sess.Scope
	if sess.Target != nil && sess.Target.Scope != "" {
		scope = sess.Target.Scope
	}
	if match := documentScope.FindStringSubmatch(text); len(match) == 2 {
		scope = strings.ToLower(match[1])
	}
	if sess.DocumentScope != "" && scope != "" && sess.DocumentScope != scope {
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "此对话已有文档 scope，请在目标 scope 的对话中继续"})
		return true
	}
	pending := sess.DocumentDraft
	sess.turning = true
	s.mu.Unlock()
	defer s.endTurn(sess)

	ctx := r.Context()
	var reply string
	if len(files) == 1 {
		draft, err := s.attachDocumentDraft(files[0])
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "附件暂存失败"})
			return true
		}
		if pending != nil {
			_ = os.Remove(filepath.Join(s.DocumentStaging, pending.File))
		}
		pending = draft
	}
	var result docimport.Result
	switch {
	case !importing:
		reply = "已暂存 ZIP 一小时。可以直接说明要核对或执行的附件需求。仅需入库时请回复「导入附件到 scope：系统名」。"
	case scope == "" || scope == "global" || scope == "builtin":
		reply = "需要目标 system 的 scope。可以在当前对话里回复，例如「导入到 scope：devops」。"
	case !repository.DocumentAllowed(ctx, scope, "read") || !repository.DocumentAllowed(ctx, scope, "write"):
		reply = "当前身份缺少目标 system 和 scope 的文档读写权限。"
	case pending == nil || s.now().Sub(time.UnixMilli(pending.At)) > time.Hour:
		reply = "附件暂存已过期，请重新发送附件。"
		if pending != nil {
			_ = os.Remove(filepath.Join(s.DocumentStaging, pending.File))
			pending = nil
		}
	default:
		file, err := os.Open(filepath.Join(s.DocumentStaging, filepath.Base(pending.File)))
		if err == nil {
			result, err = s.DocumentImport.Import(ctx, scope, sess.Creator, pending.Name, file, pending.Size)
			_ = file.Close()
		}
		if err != nil {
			reply = "导入未完成。"
			// The converter reports safe summary errors. OS paths and database errors
			// are kept out of the conversation.
			if detail, ok := docimport.UserError(err); ok {
				reply += detail
			}
		} else {
			link := "#/obj/Doc/" + url.PathEscape(scope) + "/" + url.PathEscape(result.FirstDoc)
			reply = fmt.Sprintf("已导入 %d 篇文档，登记 %d 个待核验 Provider、%d 张待审图片和 %d 处 Secret，跳过 %d 个辅助条目。[打开文档](%s)",
				result.Documents, result.Providers, result.Images, result.Secrets, result.Skipped, link)
			if result.Documents > 0 && s.SystemFileChanged != nil {
				if ref := s.SystemFileChanged(ctx, scope, result.FirstDoc, pending.File); strings.HasPrefix(ref, "ChangePlan/") {
					reply += " [查看系统变更](#/obj/" + ref + ")"
				}
			}
			_ = os.Remove(filepath.Join(s.DocumentStaging, pending.File))
			pending = nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.DocumentDraft = pending
	if result.Documents > 0 {
		sess.DocumentScope = scope
	}
	if sess.Title == "" {
		sess.Title = "文档附件"
	}
	s.appendEvent(sess, schemelib.ChatEventTypeUserMessage, map[string]any{
		"content":   []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: "文档附件处理请求"}},
		"requestId": requestID,
	})
	s.appendEvent(sess, schemelib.ChatEventTypeAssistantMessage, map[string]any{
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: reply}},
	})
	s.save(sess)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": sess.Seq})
	return true
}
