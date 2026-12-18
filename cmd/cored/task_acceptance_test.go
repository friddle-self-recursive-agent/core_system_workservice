package main

import (
	"strings"
	"testing"
	"time"
)

func TestReleaseEvidence(t *testing.T) {
	now := time.Now()
	base, commit := strings.Repeat("a", 40), strings.Repeat("b", 40)
	digest := "sha256:" + strings.Repeat("e", 64)
	plan := deliveryPlan{Base: base, Session: "session", EventID: "original", Repo: "team/project", Branch: "main", Service: "instance", Preflight: "stamp"}
	proof := releaseEvidence{Run: 3, Session: "session", Event: "original", Service: "instance", Base: base, Repo: "team/project", Branch: "main", Approver: "editor", Preflight: "stamp", Image: digest, PodImageID: digest, DeploymentImage: digest, Commit: commit, Version: commit[:12], Tests: strings.Repeat("d", 64), TestGroups: 1, Target: "dev/service", Replicas: 1, Ready: 1, Updated: 1, ObservedAt: now.Unix(), Docs: map[string]string{"a": "1", "b": "2", "c": "3", "d": "4"}}
	if msg := proof.validate(3, plan, "editor", now); msg != "" {
		t.Fatal(msg)
	}
	for _, mutate := range []func(*releaseEvidence){
		func(p *releaseEvidence) { p.Run++ }, func(p *releaseEvidence) { p.Approver = "other" }, func(p *releaseEvidence) { p.Event = "other" },
		func(p *releaseEvidence) { p.ObservedAt -= 1000 }, func(p *releaseEvidence) { p.ObservedAt += 100 },
		func(p *releaseEvidence) { p.Ready = 0 }, func(p *releaseEvidence) { p.Updated = 0 },
		func(p *releaseEvidence) { p.DeploymentImage = "wrong" }, func(p *releaseEvidence) { p.PodImageID = "wrong" },
		func(p *releaseEvidence) { p.Tests = "" }, func(p *releaseEvidence) { p.Docs = nil },
		func(p *releaseEvidence) { p.Commit = base; p.Version = base[:12] },
	} {
		copy := proof
		mutate(&copy)
		if copy.validate(3, plan, "editor", now) == "" {
			t.Fatal("bad proof accepted")
		}
	}
}
