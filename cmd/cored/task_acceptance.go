package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type currentSource struct {
	Base, Repo, Branch string
	Docs               map[string]string
}

type deliveryPlan struct {
	Service, Session, Request, Repo, Branch, Base, Preflight, EventID string
}

// Written only by the paired release operator on an administrator-controlled
// volume. Never take the origin, digest or test results from chat or the model.
type releaseEvidence struct {
	Run                                                                      int64
	Session, Event, Preflight, Approver, Base, Commit, Service, Repo, Branch string
	Target, Image, PodImageID, DeploymentImage, Tests, Origin, Version       string
	TestGroups, Replicas, Ready, Updated                                     int
	ObservedAt                                                               int64
	Docs                                                                     map[string]string
}

var commitID = regexp.MustCompile(`^[a-f0-9]{40}$`)
var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func (b *chatTaskBridge) CheckAcceptance(ctx context.Context, sid, scope string, id int64) (string, bool) {
	if b == nil || b.audit == nil || b.runs == nil {
		return "未配置验收。", false
	}
	run, ok := b.runs.RunOf(id)
	if !ok || run.Involved != sessionchat.ChatTaskInvolved(sid) || run.Type != sessionchat.ChatTaskEventType || run.ReplayOf != 0 {
		return "本会话未找到该任务的原始运行，无法验收。", false
	}
	return b.audit(ctx, sid, scope, run)
}

func projectAudit(bridge *nodeExecuteBridge, docs *docrepo.Set, dir string) func(context.Context, string, string, workflow.RunRecord) (string, bool) {
	return func(ctx context.Context, sid, scope string, run workflow.RunRecord) (string, bool) {
		prefix := fmt.Sprintf("运行 #%d · %s / %s。", run.Run, run.Status, run.Phase)
		fail := func(s string) (string, bool) { return prefix + "未通过交付验收。" + s, false }
		if run.Status != workflow.RunConverged {
			return fail("工作流未收敛，不能据此确认发布。")
		}
		var plan deliveryPlan
		if json.Unmarshal(nodeExecutionOutput(run, "planItem"), &plan) != nil || plan.Session != sid || plan.EventID != run.EventID || !taskDigest.MatchString(plan.Preflight) || !commitID.MatchString(plan.Base) || run.DedupKey != sessionchat.ChatTaskDedupKey(sid, plan.Request) {
			return fail("缺少绑定原事件和预检的计划。")
		}
		key := instanceOf(plan.Request)
		if key == nil || plan.Service != "ServiceInstance/"+key[1]+"/"+key[2] || (scope != "" && scope != "global" && scope != key[1]) || !repository.DocumentAllowed(ctx, key[1], "read") || !repository.DocumentAllowed(ctx, key[1], "call") {
			return fail("实例映射或访问权限不完整。")
		}
		approver := ""
		for _, h := range run.History {
			if h.On == "ApprovalGranted" && h.From == "AwaitingApproval" && strings.HasPrefix(h.Actor, "user/") {
				approver = h.Actor
			}
		}
		if approver == "" {
			return fail("未找到人工审批记录。")
		}
		if !filepath.IsAbs(dir) {
			return fail("未配置受信发布凭据目录。")
		}
		data, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%d.json", run.Run)))
		var proof releaseEvidence
		if err != nil || len(data) > 32768 || json.Unmarshal(data, &proof) != nil {
			return fail("已完成设计交接，缺少配对执行器的发布与测试记录。")
		}
		if reason := proof.validate(run.Run, plan, approver, time.Now()); reason != "" {
			return fail(reason)
		}
		var live currentSource
		_, _, err = projectCheckWithProof(bridge, docs, &live)(ctx, run.Workflow, scope, sid, plan.Request)
		if err != nil {
			return fail("只读复核当前项目失败。" + err.Error())
		}
		if live.Repo != plan.Repo || live.Branch != plan.Branch || live.Base != proof.Commit || !maps.Equal(live.Docs, proof.Docs) {
			return fail("当前仓库、分支、提交或四份设计版本与验收记录不同，请重新核验。")
		}
		if !proof.online(ctx) {
			return fail("在线版本、健康、旧版拒绝或异常参数检查未通过。")
		}
		return prefix + fmt.Sprintf("系统交付验收通过。仅核验系统版本。\n\n- %s · %s · %s\n- 审批 %s，预检 %s\n- %s@%s，基线及回退点 %s，当前提交 %s\n- 配对执行器于 %s 记录 %s 滚动完成，副本 %d/%d，实际镜像 %s\n- 现场请求健康与目标版本 %s 通过，旧版本 409，异常参数 400\n- 隔离测试 %d 组通过，日志 SHA256 %s，四份系统文档版本已复核。", sid, plan.Service, run.Workflow, approver, plan.Preflight, plan.Repo, plan.Branch, plan.Base, proof.Commit, time.Unix(proof.ObservedAt, 0).UTC().Format(time.RFC3339), proof.Target, proof.Ready, proof.Replicas, proof.Image, proof.Version, proof.TestGroups, proof.Tests), true
	}
}

func (p releaseEvidence) validate(id int64, plan deliveryPlan, actor string, now time.Time) string {
	if p.Run != id || p.Session != plan.Session || p.Event != plan.EventID || p.Service != plan.Service || p.Approver != actor || p.Preflight != plan.Preflight || p.Base != plan.Base || p.Repo != plan.Repo || p.Branch != plan.Branch {
		return "发布记录与原运行不匹配。"
	}
	if age := now.Sub(time.Unix(p.ObservedAt, 0)); age < 0 || age > 15*time.Minute {
		return "滚动及副本证据已过期，请刷新只读观测。"
	}
	if !commitID.MatchString(p.Commit) || p.Version != p.Commit[:12] || p.Version == plan.Base[:12] || !imageID.MatchString(p.Image) || p.PodImageID != p.Image || p.DeploymentImage != p.Image || p.Target == "" || p.Replicas <= 0 || p.Ready != p.Replicas || p.Updated != p.Replicas {
		return "版本、镜像或副本未对齐。"
	}
	if !taskDigest.MatchString(p.Tests) || p.TestGroups <= 0 || len(p.Docs) != 4 {
		return "缺少测试与文档证据。"
	}
	return ""
}

func (p releaseEvidence) online(ctx context.Context) bool {
	u, err := url.Parse(p.Origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return false
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, test := range []struct {
		path   string
		status int
	}{
		{"/healthz", 200}, {"/releasez?expected=" + p.Version, 200}, {"/releasez?expected=" + p.Base[:12], 409}, {"/releasez?expected=invalid", 400}, {"/releasez?expected=" + p.Version + "&expected=" + p.Version, 400},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Origin+test.path, nil)
		if err != nil {
			return false
		}
		r, err := client.Do(req)
		if err != nil {
			return false
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 4097))
		r.Body.Close()
		if err != nil || len(data) > 4096 || r.StatusCode != test.status {
			return false
		}
		var res struct {
			OK                   bool
			Kind, Version, Error string
			Schema               int
		}
		if json.Unmarshal(data, &res) != nil {
			return false
		}
		if test.status == 400 {
			if res.Error == "" {
				return false
			}
		} else if res.Version != p.Version || (test.path == "/healthz" && !res.OK) || (test.path != "/healthz" && (res.Kind != "release" || res.Schema != 1)) {
			return false
		}
	}
	return true
}
