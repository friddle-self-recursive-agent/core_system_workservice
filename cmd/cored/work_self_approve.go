// work_self_approve.go — self-approval for workflow S3 DesignDoc proposals.
//
// Workflow context feedback stages document proposals as DesignDoc drafts with
// FieldManager=work-context:proposal. Those drafts previously always waited for
// a person in the approval inbox. The deployment policy here is agent self
// approval: when the owning system's approval policy is not human, cored
// applies the validated draft through the same ApplyDraft write path used by
// console approval, records an approval_log row with an agent subject, and
// leaves human review as the fallback whenever the policy says human or the
// apply fails (conflict/invalid content keeps the draft in the inbox).
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	workProposalSelfApproveManager = "work-context:self-approve"
	workProposalSelfApproveSubject = "agent:self-approve"
)

type workProposalApprovalPolicy struct {
	Spec struct {
		Approval struct {
			Mode string `yaml:"mode"`
		} `yaml:"approval"`
	} `yaml:"spec"`
}

// workProposalSystem resolves the owning system for a DesignDoc draft.
// DesignDoc drafts use scope as the design repository and a path under
// systems/<system>/docs/. Callers staging from a workflow supply workScope as
// the fallback.
func workProposalSystem(d *draft.Draft, workScope string) string {
	if d != nil {
		if rest, ok := strings.CutPrefix(d.Name, "systems/"); ok {
			if sys, _, ok := strings.Cut(rest, "/"); ok && strings.TrimSpace(sys) != "" {
				return strings.TrimSpace(sys)
			}
		}
	}
	return strings.TrimSpace(workScope)
}

// systemAllowsWorkProposalSelfApprove reports whether the system's approval
// policy permits self-approval. life-cycle default mode is auto; explicit
// human keeps the draft for a person.
func (boot *coredStartup) systemAllowsWorkProposalSelfApprove(ctx context.Context, system string) bool {
	if system == "" || boot.stores == nil || boot.stores.repo == nil {
		return true
	}
	rows, err := boot.stores.repo.List(ctx, schemelib.KindSystemScheme, system)
	if err != nil {
		return true
	}
	mode := "auto"
	for _, row := range rows {
		if row == nil || len(row.Content) == 0 {
			continue
		}
		var p workProposalApprovalPolicy
		if yaml.Unmarshal(row.Content, &p) != nil {
			continue
		}
		if m := strings.TrimSpace(p.Spec.Approval.Mode); m != "" {
			mode = m
		}
	}
	return mode != "human"
}

func (boot *coredStartup) wireWorkProposalSelfApprove(engine *apply.Engine) {
	if engine == nil {
		return
	}
	approve := func(d *draft.Draft, workScope string) {
		if d == nil || d.Kind != docrepo.DraftKind || d.FieldManager != "work-context:proposal" || d.Stale() {
			return
		}
		if boot.core.drafts == nil {
			return
		}
		cur, err := boot.core.drafts.Get(d.Kind, d.Scope, d.Name)
		if err != nil || cur == nil || cur.Stale() {
			return
		}
		system := workProposalSystem(cur, workScope)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if !boot.systemAllowsWorkProposalSelfApprove(ctx, system) {
			return
		}
		objKey := d.Kind + "/" + d.Scope + "/" + d.Name
		res, err := engine.ApplyDraft(ctx, d.Kind, d.Scope, d.Name, apply.Options{
			FieldManager:           workProposalSelfApproveManager,
			ReasonRef:              "self-approve:" + cur.ReasonRef,
			ExpectedDraftUpdatedAt: cur.UpdatedAt.UTC().Format(time.RFC3339Nano),
			Subject:                &permission.Subject{User: workProposalSelfApproveSubject, Roles: []string{permission.DefaultAdmin}},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "cored: work-context 提案自审未通过 %s（draft 保留，等待人工审阅）: %v\n", objKey, err)
			return
		}
		if boot.stores != nil && boot.stores.store != nil {
			if aerr := boot.stores.store.AppendApproval(opslog.ApprovalLog{
				Ts: time.Now(), ApprovalID: "draft:" + objKey, Obj: objKey,
				Decision: opslog.DecisionGranted, JudgedBy: workProposalSelfApproveSubject,
				FieldManager:    workProposalSelfApproveManager,
				ResourceVersion: res.RV, ReasonRef: cur.ReasonRef,
			}); aerr != nil {
				fmt.Fprintf(os.Stderr, "cored: work-context 提案自审判定记账失败 %s（apply 已成功）: %v\n", objKey, aerr)
			}
		}
		fmt.Fprintf(os.Stderr, "cored: work-context 提案自审通过 %s（system=%s action=%s rv=%d）\n", objKey, system, res.Action, res.RV)
	}

	if b := boot.bridges.cliBridge; b != nil && b.local != nil {
		b.local.autoApproveWorkDraft = approve
	}
	go func() {
		// Give the runtime/http wiring a moment to settle, then process drafts
		// left pending before this build or across restarts.
		time.Sleep(2 * time.Second)
		if boot.core.drafts == nil {
			return
		}
		for _, d := range boot.core.drafts.List() {
			if d != nil && d.Kind == docrepo.DraftKind && d.FieldManager == "work-context:proposal" && !d.Stale() {
				approve(d, "")
			}
		}
	}()
}
