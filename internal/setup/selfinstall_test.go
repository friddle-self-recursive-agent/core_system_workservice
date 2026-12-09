// selfinstall_test.go —— #243 内置自装模板 + 升级语义（不是模型现编、不是硬删重来）。
package setup

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSelfInstallTemplateExecutableSpec(t *testing.T) {
	c := SelfInstallTemplate("")
	if c.Name != "cored" || c.Image != SelfImageRepo+":latest" {
		t.Fatalf("自装模板镜像/名称不符：%+v", c)
	}
	if !c.SelfInstall || !c.Builtin {
		t.Fatalf("模板必须标内置自装（页面置顶/可辨）：%+v", c)
	}
	if c.ContainerPort != 36711 || len(c.Ports) != 1 || c.Ports[0] != 36711 {
		t.Fatalf("端口必须是 36711（容器内/宿主同号）：%+v", c)
	}
	if c.HealthPath != "/v1/version" {
		t.Fatalf("健康检查必须是 GET /v1/version：%q", c.HealthPath)
	}
	if c.NetworkMode != "host" {
		t.Fatalf("必须与手工 compose 同源（host 网络）：%q", c.NetworkMode)
	}
	joinedVol := strings.Join(c.Volumes, ",")
	for _, want := range []string{"/data/docs", "/data/ops", "/data/scheme", "/var/run/docker.sock"} {
		if !strings.Contains(joinedVol, want) {
			t.Fatalf("缺卷 %s：%v", want, c.Volumes)
		}
	}
	joinedCmd := strings.Join(c.Command, " ")
	for _, want := range []string{"--docs", "--docs-backend sqlite", "--ops-db", "--secrets-db", "--install-exec docker", "--scheme /data/scheme/scheme.yaml"} {
		if !strings.Contains(joinedCmd, want) {
			t.Fatalf("缺必需旗标 %q：%v", want, c.Command)
		}
	}
	if len(c.Env) == 0 || !strings.Contains(strings.Join(c.Env, ","), "CORE_SYSTEM_ADDR=0.0.0.0:36711") {
		t.Fatalf("缺监听地址环境变量：%v", c.Env)
	}

	pinned := SelfInstallTemplate("sha256:deadbeef")
	if pinned.Image != SelfImageRepo+"@sha256:deadbeef" || pinned.ImageDigest != "sha256:deadbeef" {
		t.Fatalf("digest 非空时镜像必须钉到 digest：%+v", pinned)
	}
}

func TestWithSelfTemplateReplacesModelFabricatedCoredAndDocs(t *testing.T) {
	self := SelfInstallTemplate("")
	got, replaced := withSelfTemplate([]Component{
		{Name: "cored", Image: "fio/cored:latest"},
		{Name: "docs", Image: "fio/docs-sqlite:latest"},
		{Name: "nginx", Image: "nginx:alpine"},
	}, self)
	if !replaced {
		t.Fatal("模型给了 cored/docs 必须报告已替换")
	}
	if len(got) != 2 || got[0].Name != "cored" || !got[0].SelfInstall {
		t.Fatalf("内置模板必须置顶：%+v", got)
	}
	if got[0].Image != SelfImageRepo+":latest" {
		t.Fatalf("不能保留模型编造的 fio/cored:latest：%s", got[0].Image)
	}
	if got[1].Name != "nginx" {
		t.Fatalf("周边组件应保留：%+v", got[1])
	}
}

func TestBuildStepsUpgradeAddsCleanupAndHealthPath(t *testing.T) {
	steps := BuildSteps([]Component{{Name: "cored", Image: "x/cored:1", Upgrade: true, HealthPath: "/v1/version", Ports: []int{36711}}})
	if len(steps) != 4 {
		t.Fatalf("升级组件应有 pull/up/health/cleanup 四步：%d", len(steps))
	}
	if steps[3].ID != "cored/cleanup" || steps[3].Phase != "Verifying" {
		t.Fatalf("清理旧版本必须是健康后的独立步：%+v", steps[3])
	}
	if got := steps[2].MCP.Args["healthPath"]; got != "/v1/version" {
		t.Fatalf("健康步要带真实健康路径：%v", got)
	}
	if got := steps[1].MCP.Args["upgrade"]; got != true {
		t.Fatalf("起服务步要标升级语义：%v", got)
	}
}

type fakeUpgradeExec struct {
	*fakeExec
	mu       sync.Mutex
	restored int
	cleaned  int
	upgraded bool
}

func newUpgradeExec() *fakeUpgradeExec {
	return &fakeUpgradeExec{fakeExec: &fakeExec{}}
}

func (f *fakeUpgradeExec) Up(ctx context.Context, c Component) (string, error) {
	if c.Upgrade {
		f.mu.Lock()
		f.upgraded = true
		f.mu.Unlock()
	}
	return f.fakeExec.Up(ctx, c)
}

func (f *fakeUpgradeExec) RestorePrevious(_ context.Context, c Component) (string, error) {
	f.mu.Lock()
	f.restored++
	f.mu.Unlock()
	f.note("restore:" + c.Name)
	return "restored", nil
}

func (f *fakeUpgradeExec) CleanupPrevious(_ context.Context, c Component) (string, error) {
	f.mu.Lock()
	f.cleaned++
	f.mu.Unlock()
	f.note("cleanup:" + c.Name)
	return "cleaned", nil
}

func TestUpgradeRequiresInitialized(t *testing.T) {
	s := New("", "", nil, nil)
	if _, err := s.Upgrade(context.Background()); err == nil || !strings.Contains(err.Error(), "首次安装") {
		t.Fatalf("未初始化不能走升级：%v", err)
	}
}

func TestUpgradeRunsSelfTemplateWithCleanup(t *testing.T) {
	fe := newUpgradeExec()
	s := New("", "", nil, nil)
	s.Exec = fe
	s.State = State{Initialized: true, Phase: "Done", Target: "本机", Scale: "小团队"}
	if _, err := s.Upgrade(context.Background()); err != nil {
		t.Fatalf("升级应受理：%v", err)
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if st := s.Snapshot(); st.Phase == "Done" {
			if !st.Upgrade || len(st.Components) != 1 || !st.Components[0].Upgrade {
				t.Fatalf("升级态投影不符：%+v", st)
			}
			joined := strings.Join(fe.callsCopy(), ",")
			for _, want := range []string{"pull:" + SelfImageRepo + ":latest", "up:cored", "health:cored", "cleanup:cored"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("升级步骤缺 %q：%s", want, joined)
				}
			}
			fe.mu.Lock()
			upgraded := fe.upgraded
			fe.mu.Unlock()
			if !upgraded {
				t.Fatal("升级必须把 Upgrade=true 传给执行面（保留 -prev 语义）")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("升级未走完：%+v", s.Snapshot().Phase)
}

func TestUpgradeFailureRollbackRestoresPreviousContainer(t *testing.T) {
	fe := newUpgradeExec()
	comp := SelfInstallTemplate("")
	comp.Upgrade = true
	s := New("", "", nil, nil)
	s.Exec = fe
	s.State = State{
		Initialized: true, Phase: "Executing", RollbackPolicy: RollbackPolicyAuto,
		Components: []Component{comp}, Steps: BuildSteps([]Component{comp}),
	}
	s.State.Steps[0].Status = "done" // pull
	s.State.Steps[1].Status = "done" // up（已保留上一版本）
	s.State.Steps[2].Status = "failed"
	s.finishFailed(2)

	st := s.Snapshot()
	if st.Rollback == nil || st.Rollback.Containers != 1 || st.Rollback.Images != 0 {
		t.Fatalf("升级回滚应只计 1 个新容器（restore 不冒充镜像/容器计数）：%+v", st.Rollback)
	}
	fe.mu.Lock()
	restored := fe.restored
	fe.mu.Unlock()
	if restored != 1 {
		t.Fatalf("升级失败必须恢复上一版本容器：restored=%d calls=%v", restored, fe.callsCopy())
	}
}

func upgradeStateFixture(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	comp := SelfInstallTemplate("")
	comp.Upgrade = true
	svc := New(dir+"/setup.json", "", nil, nil)
	svc.State = State{
		Initialized: true, Upgrade: true, Phase: "Executing",
		Components: []Component{comp}, Steps: BuildSteps([]Component{comp}),
	}
	return svc, dir
}

func TestRecoverUpgradeOKMarksDoneAndRemovesMarker(t *testing.T) {
	svc, dir := upgradeStateFixture(t)
	marker := dir + "/setup-upgrade-result"
	if err := os.WriteFile(marker, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.RecoverUpgrade()
	st := svc.Snapshot()
	if st.Phase != "Done" || st.Running {
		t.Fatalf("助手 ok 后应收口为 Done：%+v", st)
	}
	for _, s := range st.Steps {
		if s.Status != "done" {
			t.Fatalf("助手已完成全部切换，步骤应为 done：%+v", s)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("结果标记应被消费掉（避免下一次启动重复收口）：%v", err)
	}
}

func TestRecoverUpgradeFailedKeepsReason(t *testing.T) {
	svc, dir := upgradeStateFixture(t)
	if err := os.WriteFile(dir+"/setup-upgrade-result", []byte("failed: 启动新版本失败：端口被占\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.RecoverUpgrade()
	st := svc.Snapshot()
	if st.Phase != "Failed" || !strings.Contains(st.LastError, "端口被占") {
		t.Fatalf("助手 failed 后应保留可审原因：%+v", st)
	}
}

func TestRecoverUpgradePendingWaitsForFinalMarker(t *testing.T) {
	svc, dir := upgradeStateFixture(t)
	marker := dir + "/setup-upgrade-result"
	if err := os.WriteFile(marker, []byte("pending\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.RecoverUpgrade()
	if st := svc.Snapshot(); st.Phase != "Executing" {
		t.Fatalf("pending 时不能冒充完成：%+v", st)
	}
	time.Sleep(1100 * time.Millisecond)
	if err := os.WriteFile(marker, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if svc.Snapshot().Phase == "Done" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pending → ok 应被轮询收口：%+v", svc.Snapshot())
}

func TestVolumeSourceForOps(t *testing.T) {
	if got := volumeSourceFor([]string{"cored-docs:/data/docs", "my-ops:/data/ops"}, "/data/ops"); got != "my-ops" {
		t.Fatalf("应从 bind 串解析 ops 卷源：%q", got)
	}
	if got := volumeSourceFor(nil, "/data/ops"); got != "" {
		t.Fatalf("缺席应返回空串：%q", got)
	}
}

func TestFailedUpgradeUpDoesNotRemoveOnlyContainer(t *testing.T) {
	fe := newUpgradeExec()
	comp := SelfInstallTemplate("")
	comp.Upgrade = true
	s := New(t.TempDir()+"/setup.json", "", nil, nil)
	s.Exec = fe
	s.State = State{
		Initialized: true, Upgrade: true, Phase: "Executing", RollbackPolicy: RollbackPolicyAuto,
		Components: []Component{comp}, Steps: BuildSteps([]Component{comp}),
	}
	s.State.Steps[0].Status = "done"
	s.State.Steps[1].Status = "failed" // 起新容器失败：旧容器可能仍在原名（prev 不存在）
	s.finishFailed(1)
	for _, c := range fe.callsCopy() {
		if strings.HasPrefix(c, "rm-container:") {
			t.Fatalf("prev 不存在时绝不能删 canonical（那是唯一在跑的服务）：%v", fe.callsCopy())
		}
	}
}

func TestFinishFailedUpgradeOKMarkerDoesNotRollback(t *testing.T) {
	svc, dir := upgradeStateFixture(t)
	fe := newUpgradeExec()
	svc.Exec = fe
	svc.State.Steps[0].Status = "done"
	svc.State.Steps[1].Status = "done"
	svc.State.Steps[2].Status = "failed"
	if err := os.WriteFile(dir+"/setup-upgrade-result", []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.finishFailed(2)
	st := svc.Snapshot()
	if st.Phase != "Done" || st.Rollback != nil {
		t.Fatalf("助手已 ok 时不得按普通失败回滚：%+v", st)
	}
	if calls := fe.callsCopy(); len(calls) != 0 {
		t.Fatalf("不得删除助手刚起的新容器：%v", calls)
	}
}

func TestFinishFailedUpgradeFailedMarkerSkipsRollback(t *testing.T) {
	svc, dir := upgradeStateFixture(t)
	fe := newUpgradeExec()
	svc.Exec = fe
	svc.State.Steps[1].Status = "failed"
	if err := os.WriteFile(dir+"/setup-upgrade-result", []byte("failed: 启动新版本失败\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.finishFailed(1)
	st := svc.Snapshot()
	if st.Phase != "Failed" || !strings.Contains(st.LastError, "启动新版本失败") {
		t.Fatalf("助手 failed 要保留原因：%+v", st)
	}
	if calls := fe.callsCopy(); len(calls) != 0 {
		t.Fatalf("助手已恢复上一版本，父进程不得再删容器：%v", calls)
	}
}

func TestNormalizeDigestPinnedMissingIsUnknownNotHardProblem(t *testing.T) {
	img := SelfImageRepo + "@sha256:deadbeef"
	comps, problems := NormalizeComponents(context.Background(), []Component{{Name: "cored", Image: img}}, newProbe(map[string]bool{}), nil)
	if len(problems) != 0 {
		t.Fatalf("digest 固定镜像不能因 /distribution 探测失败被硬拒：%v", problems)
	}
	if comps[0].ImageState != ImageStateUnknown {
		t.Fatalf("digest 镜像探测不到应标 unknown（诚实缺口）：%q", comps[0].ImageState)
	}
}
