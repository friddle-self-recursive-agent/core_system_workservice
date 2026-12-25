package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/install"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func assembleProjectGuide(fl *coredFlags, sch *scheme.Scheme, svc *setup.Service, runs *workflow.RunLog) *setup.ProjectGuide {
	state := *fl.GuideState
	if state == "" {
		state = filepath.Join(filepath.Dir(*fl.SchemePath), "project-guide.json")
		if ops := *fl.OpsDB; filepath.IsAbs(ops) {
			state = filepath.Join(filepath.Dir(ops), "project-guide.json")
		}
	}
	setup.RegisterGuideDocument(sch)
	g := &setup.ProjectGuide{Path: state, Init: *fl.InitGuide || fl.SetupMode, Setup: svc,
		GitHosts: strings.FieldsFunc(strings.ToLower(*fl.GuideGitHosts), func(r rune) bool { return r == ',' || r == ' ' })}
	g.Install = func(ctx context.Context, item install.MarketItem) error {
		root := filepath.Join(filepath.Dir(state), "guide-plugins")
		in := install.New(install.Options{Execute: true, CloneRoot: filepath.Join(root, item.Name), BinDir: filepath.Join(root, "bin"),
			LedgerPath: filepath.Join(root, "install-ledger.jsonl"), MarketItem: &item,
			ApplyObject: func(ctx context.Context, kind, scope, name string, raw []byte) error {
				if getter, ok := svc.Objects.(interface {
					Get(context.Context, string, string, string) (*repository.Object, error)
				}); ok {
					if obj, err := getter.Get(ctx, kind, scope, name); err == nil && obj != nil {
						return nil
					}
				}
				_, err := svc.Applier.Apply(ctx, &repository.Object{Kind: kind, Scope: scope, Name: name, Content: raw},
					apply.Options{FieldManager: "project-guide", ReasonRef: "market/" + item.Name})
				return err
			}})
		rep, err := in.Run(ctx, []scheme.RequireDecl{{Type: scheme.RequireTypeComponent, From: "market", Key: item.Name}})
		if err != nil || rep == nil || !rep.Satisfied {
			if rep != nil {
				for _, step := range rep.Steps {
					if step.Status == "failed" {
						return fmt.Errorf("%s：%s", step.Kind, step.Detail)
					}
				}
			}
			return errors.New("插件没有完成安装")
		}
		return nil
	}
	g.StartRun = func(name string) (int64, error) {
		now := time.Now().UTC()
		rec := workflow.TriggerRecord{EventID: fmt.Sprintf("guide-%s-%d", name, now.UnixNano()),
			Type: workflow.ProjectGuideEvent, Source: "manual", Involved: "ServiceDesc/global/" + name,
			Route: "workflows/simple-task", At: now, ReceivedAt: now, Level: "info"}
		result := runs.StartRunOutcome(rec, workflow.ExecutorBinding{})
		if !result.Accepted {
			return 0, fmt.Errorf("引导运行未受理：%s", result.Reason)
		}
		runs.Advance()
		return result.RunID, nil
	}
	g.Record = func(run int64, on, note string) { runs.AppendHistory(run, on, note) }
	g.FinishRun = func(run int64) {
		now := time.Now().UTC()
		runs.ResumeSignal(workflow.TriggerRecord{Type: schemelib.EventTypeApprovalGranted, Involved: "Workflow/global/simple-task",
			TargetRun: run, Source: "manual", At: now, ReceivedAt: now, Note: "工作流 Ask 和项目资料已提交"})
		runs.Advance()
	}
	return g
}
