package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// A plan attachment is supplied by the operator, never fetched on the
// worker's behalf. It must match the approved input byte for byte. The
// worker is not granted access to the document store or its history.
type planAttachment struct {
	Plan       string            `json:"plan"`
	Document   string            `json:"document"`
	Workflow   string            `json:"workflow"`
	Recipients map[string]string `json:"recipients"`
	ExpiresAt  time.Time         `json:"expiresAt"`
	Text       string            `json:"text"`
}

func queuedAttachment(run workflow.RunRecord, node workflow.NodeView) (string, error) {
	dir := os.Getenv("CORE_SYSTEM_WORK_ATTACHMENTS")
	b, q := run.ReviewedInputs(), run.RunRequest
	if dir == "" || b == nil || b.QueuedDocument == "" || q == nil {
		return "", nil
	}
	path := filepath.Join(dir, workcontext.Hash(run.Involved)+".json")
	stat, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 4<<20 {
		return "", fmt.Errorf("工作附件必须是受限的常规文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("不能读取工作附件")
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(stat, actual) {
		return "", fmt.Errorf("工作附件已改变")
	}
	var a planAttachment
	raw, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 || json.Unmarshal(raw, &a) != nil ||
		run.ReplayOf != 0 || run.ParentRun != 0 || run.Run < 1 || b.StageScheme == "" ||
		a.Plan != run.Involved || a.Document != b.QueuedDocument || q.Stage == "" || node.AgentRef == "" ||
		a.Workflow != q.WorkflowRef || a.Workflow != "Workflow/"+run.WorkflowScope+"/"+run.Workflow ||
		a.Recipients[q.Stage] != node.AgentRef || !time.Now().Before(a.ExpiresAt) ||
		a.Text == "" || workcontext.Hash(a.Text) != b.Documents[a.Document] {
		return "", fmt.Errorf("工作附件与计划、阶段、执行者、有效期或文档摘要不符")
	}
	return a.Text, nil
}
