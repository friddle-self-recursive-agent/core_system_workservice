// Command connectops-docs builds, publishes or independently checks a
// pinned YAML document set. Each installation has exactly one trusted role.
// It never interprets a prompt, command, checkout URL or path from a run.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/codeaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	check  = "document-lint"
	lesson = "发布 YAML 文档集时统一使用 LF 换行，核对发布目录与规范化源文件的逐文件摘要，并对发布目录执行 cored-lint。"
)

type config struct {
	System, Repo, Unit, Role, Root, Scheme, SourceSHA256 string
}
type request struct {
	Op      string
	Payload struct {
		Execution                  workflow.WorkerReport
		Delivery                   delivery.Assignment
		Model, ContextToken        string
		ContextDirectory, Checkout json.RawMessage
	}
}
type tree map[string][]byte

func readTree(dir string) (tree, error) {
	out := tree{}
	remaining := int64(16 << 20)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if !entry.Type().IsRegular() || len(out) >= 1024 || !strings.HasSuffix(name, ".yaml") || strings.Contains("/"+name+"/", "/.git/") {
			return errors.New("unexpected document entry")
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, remaining+1))
		remaining -= int64(len(raw))
		if err != nil || remaining < 0 || len(bytes.TrimSpace(raw)) == 0 {
			return errors.New("invalid or oversized document set")
		}
		out[name] = raw
		return nil
	})
	if err == nil && len(out) == 0 {
		err = errors.New("empty document set")
	}
	return out, err
}

func (t tree) hash() string {
	files := map[string]string{}
	for name, raw := range t {
		files[name] = workcontext.Hash(string(raw))
	}
	return workcontext.ID(files)
}

// Publish a complete immutable snapshot by rename. Concurrent writers cannot
// replace a nonempty tree. Only the builder records its dispatch identity.
func (t tree) publish(parent, name string, origin *workflow.WorkerReport) error {
	tmp, err := os.MkdirTemp(parent, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for path, raw := range t {
		file := filepath.Join(tmp, "docs", path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(file, raw, 0600); err != nil {
			return err
		}
	}
	if origin != nil {
		raw, err := json.Marshal(origin)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, "origin.json"), raw, 0600); err != nil {
			return err
		}
	}
	return os.Rename(tmp, filepath.Join(parent, name))
}

func (c config) execute(ctx context.Context, req request) (map[string]any, error) {
	input := req.Payload
	d, w := input.Delivery, input.Execution
	if c.System == "" || c.Unit == "" || c.Repo == "" || !filepath.IsAbs(c.Root) || w.Run < 1 || w.Node == "" || w.Attempt == "" ||
		!strings.HasPrefix(w.Plan, "ChangePlan/"+c.System+"/") || d.Unit.Repo != c.Repo || d.Unit.Name != c.Unit ||
		d.Digest == "" || c.Role != d.Stage || req.Op != "docs-"+c.Role || input.Model != "" || input.ContextToken != "" ||
		len(input.ContextDirectory) != 0 || len(input.Checkout) != 0 || !slices.Equal(d.Unit.AcceptanceRefs, []string{check}) ||
		len(d.Acceptance) != 1 || d.Acceptance[check].Level != "unit" || d.Acceptance[check].Owner != c.Unit || !slices.Equal(d.Acceptance[check].Evidence, []string{check}) {
		return nil, errors.New("wrong document assignment")
	}
	src, err := readTree(filepath.Join(c.Root, "source"))
	if err != nil || src.hash() != c.SourceSHA256 {
		return nil, errors.New("source pin mismatch")
	}
	paths := []string{}
	for name, raw := range src {
		if !d.Unit.Allows(name) {
			return nil, errors.New("outside unit")
		}
		src[name] = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
		if bytes.ContainsRune(src[name], '\r') {
			return nil, errors.New("unsupported line endings")
		}
		paths = append(paths, name)
	}
	slices.Sort(paths)
	hash := src.hash()
	dir := filepath.Join(c.Root, workcontext.ID([]string{w.Plan, d.Digest, c.Unit}))
	candidate := filepath.Join(dir, "candidate")
	release := filepath.Join(dir, "release", "docs")
	ws := delivery.WriteSet{Repo: c.Repo, InputDigest: d.Digest, Paths: []string{}}
	result := map[string]any{"status": "completed", "decision": "advance", "writeSet": &ws}
	var lessons []string
	summary := fmt.Sprintf("%s · %d YAML · sha256=%s", d.Stage, len(src), hash)
	switch c.Role {
	case schemelib.StageKindDevelopment:
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := src.publish(dir, "candidate", &w); err != nil {
			return nil, err
		}
		ws.Paths = paths
		result["artifactSHA256"] = hash
		lessons = []string{lesson}
	case schemelib.StageKindDeployment:
		built, err := readTree(filepath.Join(candidate, "docs"))
		if err != nil || built.hash() != hash {
			return nil, errors.New("build mismatch")
		}
		if err := built.publish(dir, "release", nil); err != nil {
			return nil, err
		}
		ws.Paths = paths
	case schemelib.StageKindVerification:
		var origin workflow.WorkerReport
		raw, err := os.ReadFile(filepath.Join(candidate, "origin.json"))
		if err != nil || json.Unmarshal(raw, &origin) != nil || origin.Plan != w.Plan || origin.Run < 1 || origin.Run == w.Run || origin.Attempt == "" || origin.Node == "" {
			return nil, errors.New("missing origin")
		}
		live, err := readTree(release)
		if err != nil || live.hash() != hash {
			return nil, errors.New("release mismatch")
		}
		params, _ := json.Marshal(map[string]any{"target": release, "schemePath": c.Scheme, "checks": []map[string]string{{"checker": codeaudit.CheckerCoreLint, "mode": "code", "severity": "error", "rule": "R-PUB-1"}}})
		audit, err := codeaudit.New().Invoke(ctx, codeaudit.OpAudit, params)
		var report codeaudit.Result
		if err != nil || json.Unmarshal(audit, &report) != nil || !report.OK || report.AuditID == "" || len(report.Unbound)+len(report.Skipped)+len(report.Findings) != 0 {
			return nil, errors.New("lint failed")
		}
		again, err := readTree(release)
		if err != nil || again.hash() != hash {
			return nil, errors.New("release changed while auditing")
		}
		summary += " · cored-lint " + report.AuditID
		result["verification"] = workflow.ConnectorVerification{Run: w.Run, Plan: w.Plan, Revision: hash, InputDigest: d.Digest,
			Checks: []workflow.ConnectorCheck{{ID: check, Passed: true, Evidence: summary, EvidenceSHA256: workcontext.Hash(summary)}},
			Proofs: []delivery.Proof{{Criterion: check, Owner: c.Unit, Level: "unit", Checks: []string{check}}}}
		result["lessonApprovals"] = []map[string]any{{"sourceRun": origin.Run, "sourceNode": origin.Node, "sourceAttempt": origin.Attempt, "criterion": check, "lessonSHA256": workcontext.Hash(lesson)}}
	default:
		return nil, errors.New("unknown role")
	}
	body, _ := json.Marshal(map[string]any{"result": summary, "summary": summary, "verdict": "done", "lessons": lessons, "filesTouched": ws.Paths})
	result["summary"] = string(body)
	result["messages"] = []string{string(body)}
	return result, nil
}

// A supervisor observes process exit and releases the exclusive stage lock
// before returning the completion receipt. A crash leaves a lock for review.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Println(`{"ok":false,"error":"document delivery refused or incomplete"}`)
		os.Exit(1)
	}
}
func run() error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	cfg, err := os.ReadFile(bin + ".json")
	if err != nil {
		return err
	}
	var c config
	if err := json.Unmarshal(cfg, &c); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	var req request
	if err != nil || len(raw) >= 4<<20 || json.Unmarshal(raw, &req) != nil || len(os.Args) != 4 || os.Args[1] != req.Op || os.Args[3] != "-" {
		return errors.New("invalid envelope")
	}
	if os.Args[2] == "--child" {
		result, err := c.execute(context.Background(), req)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if os.Args[2] != "--payload-file" {
		return errors.New("invalid invocation")
	}
	w := req.Payload.Execution
	id := workcontext.ID([]any{w.Plan, req.Payload.Delivery.Digest, c.Unit})
	lock := filepath.Join(c.Root, ".lock-"+id)
	if err := os.Mkdir(lock, 0700); err != nil {
		return err
	}
	cmd := exec.Command(bin, req.Op, "--child", "-")
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if removeErr := os.Remove(lock); removeErr != nil {
		return removeErr
	}
	if err != nil {
		return err
	}
	var result map[string]any
	if err := json.Unmarshal(out, &result); err != nil {
		return err
	}
	session := "docs-" + workcontext.ID([]any{w.Run, w.Plan, w.Node, w.Attempt})[:24]
	result["worker"] = workflow.WorkerReport{Run: w.Run, Plan: w.Plan, Node: w.Node, Attempt: w.Attempt, Session: session, Process: "exited", WorkspaceLock: "released", ObservedAt: time.Now().UTC()}
	result["sessionId"] = session
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "result": result})
}
