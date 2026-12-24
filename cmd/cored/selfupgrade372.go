// selfupgrade372.go —— issue #372 cored 节点自动重启升级「最后一公里」的引擎派发面。
//
// 背景（#360 close-on-merge 分型的产源半边补全）：运行时面修复合并 main 后 needs-deploy
// 分型挂起（merge≠deploy），close 链（DeployEvidence360→VersionCoversFix→回帖+close）与
// deploy 事实事件（GhDeployEvent）都已就位——缺的正是产线侧「构建→替换部署→READY→版本实证」
// 的自动执行（此前全部人工，#360 reopen 洗牌的根源之一）。本文件把引擎侧派发半边补齐：
//
//	① 触发面 A（repo-push 即轮）：repo-push 批次真实合并且 commit 触碰运行时行为面
//	   （deployKindForRunCommit 命中——#360 同一判据零分叉）时，同轮派发独立升级执行件
//	   （scripts/cored-self-upgrade.sh，setsid 派生——鸡生蛋保险：cored 自我重启期间
//	   脚本不随父死亡，start-cored.sh 启动新进程接续；#362 boot 重派兜底链恢复）；
//	② 触发面 B（启动对账）：进程启动后延迟自检——线上 bin commit 落后 远端默认分支 HEAD
//	   且本机版本可核对时才补派一次
//	   （missed/failed 升级跨重启自愈）；最近一次升级结果 failed → Escalate 事件
//	   （回滚已由执行件完成——升级失败绝不静默）。
//	③ 频控（issue 通路 6）：执行件自带 flock 单飞 + 冷却窗（30m 缺省）；派发面出发前
//	   探一次 flock（在途=skip 不堆单）与冷却戳（窗内=skip）——双层防抖不叠锁。
//
// 安全边界（零翻转纪律，与 w5drain/w6resume 同款）：
//   - CORE_SYSTEM_SELF_UPGRADE=on 显式装配才动作（缺省 off=零翻转——既有部署面零变化）；
//   - 执行件默认 dry-run（SELFUPGRADE_APPLY=1 才真实替换部署——设计仓/单测机永远不置）；
//     派发面注入 SELFUPGRADE_APPLY=1 与目标 commit，部署语义由部署装配决定；
//   - 出站不执行任何 git push/远端动作；执行件只做本机构建/替换部署/重启/校验/回滚；
//   - 全部路径 env 参数化（缺省=部署面真值，与 start-cored.sh 同款），测试注入临时目录。
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 部署装配 env 契约（公开仓不含真实路径——缺省值=部署面真值，测试注入覆盖）。
const (
	SelfUpgrade372EnvOn        = "CORE_SYSTEM_SELF_UPGRADE"            // "on"=装配派发面（缺省 off=零翻转）
	SelfUpgrade372EnvScript    = "CORE_SYSTEM_SELF_UPGRADE_SCRIPT"     // 执行件路径（缺省 ~/bin/cored-self-upgrade.sh）
	SelfUpgrade372EnvRepo      = "CORE_SYSTEM_SELF_UPGRADE_REPO"       // 代码仓检出（缺省 --code-repo core_system_workservice 映射）
	SelfUpgrade372EnvState     = "CORE_SYSTEM_SELF_UPGRADE_STATE"      // 状态目录（缺省 ~/.local/state）
	SelfUpgrade372EnvBin       = "CORE_SYSTEM_SELF_UPGRADE_BIN"        // 线上二进制（缺省 ~/bin/cored——启动对账读面）
	SelfUpgrade372EnvCooldown  = "CORE_SYSTEM_SELF_UPGRADE_COOLDOWN"   // 派发面冷却窗（秒；缺省 1800=30m）
	SelfUpgrade372EnvBootDelay = "CORE_SYSTEM_SELF_UPGRADE_BOOT_DELAY" // 启动自检延迟（秒；缺省 60s——避让就绪竞速）

	selfUpgrade372Script = "cored-self-upgrade.sh"
	selfUpgrade372Stamp  = "cored-self-upgrade.last"   // 执行件冷却戳（任一终态都写）
	selfUpgrade372Result = "cored-self-upgrade.result" // 执行件结果文件（verdict\ttarget\tnote）
	selfUpgrade372Lock   = "cored-self-upgrade.lock"   // 执行件单飞锁（flock 探活判在途）

	selfUpgrade372HistoryOn = "self-upgrade-dispatch" // run history 留痕行 on 形态
	selfUpgrade372Cooldown  = 30 * time.Minute
	selfUpgrade372BootDelay = 60 * time.Second
	selfUpgrade372Bin       = "cored" // 线上二进制名（缺省 ~/bin/cored）
)

// selfUpgradeConfig372 派发面生效配置（env 在册值现读；测试注入覆盖同形态）。
type selfUpgradeConfig372 struct {
	On       bool
	Script   string
	Repo     string
	StateDir string
	Bin      string // 线上二进制（启动对账版本判据读面；空=缺省 ~/bin/cored）
	Cooldown time.Duration
	BootAt   time.Time
}

// selfUpgradeConfig372Of env → 生效配置（on 缺省 false=零翻转；repo 缺席=派发面不动作
// ——不猜测检出位置，显式缺口 stderr 可见）。
func selfUpgradeConfig372Of() selfUpgradeConfig372 {
	home, _ := os.UserHomeDir()
	cfg := selfUpgradeConfig372{
		On:       strings.TrimSpace(os.Getenv(SelfUpgrade372EnvOn)) == "on",
		Script:   filepath.Join(home, "bin", selfUpgrade372Script),
		Repo:     strings.TrimSpace(os.Getenv(SelfUpgrade372EnvRepo)),
		StateDir: filepath.Join(home, ".local", "state"),
		Bin:      filepath.Join(home, "bin", selfUpgrade372Bin),
		Cooldown: selfUpgrade372Cooldown,
		BootAt:   time.Now(),
	}
	if v := strings.TrimSpace(os.Getenv(SelfUpgrade372EnvBin)); v != "" {
		cfg.Bin = v
	}
	if v := strings.TrimSpace(os.Getenv(SelfUpgrade372EnvScript)); v != "" {
		cfg.Script = v
	}
	if v := strings.TrimSpace(os.Getenv(SelfUpgrade372EnvState)); v != "" {
		cfg.StateDir = v
	}
	if v := strings.TrimSpace(os.Getenv(SelfUpgrade372EnvRepo)); v == "" {
		// 缺省=--code-repo core_system_workservice 的本地检出映射（#341 同源——repo-push
		// 派发面同款解析；映射缺席=留空，派发时显式缺口不猜测）。
		if dir, ok := approvaldiff.ResolveRepoDir("core_system_workservice"); ok {
			cfg.Repo = dir
		}
	}
	if v := strings.TrimSpace(os.Getenv(SelfUpgrade372EnvCooldown)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.Cooldown = time.Duration(n) * time.Second // 0=关断冷却（测试面）
		}
	}
	if v := strings.TrimSpace(os.Getenv(SelfUpgrade372EnvBootDelay)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.BootAt = time.Now().Add(-time.Duration(n) * time.Second) // 测试面：伪造已过延迟
		}
	}
	return cfg
}

// selfUpgradeBehind372 线上 bin commit 是否落后目标（版本未知时不自动变更，
// timeout 兜底防旧 bin 误启常驻——#29/selfupdate_core.sh/watchdog 同形态零分叉）。
// checked=false 表示未取得可比较的提交号。
func selfUpgradeBehind372(binPath, target string) (behind, checked bool) {
	target = strings.ToLower(strings.TrimSpace(target))
	if len(target) < 7 || binPath == "" {
		return false, false
	}
	if _, err := os.Stat(binPath); err != nil {
		return false, false
	}
	out, err := exec.Command("timeout", "5s", binPath, "version").Output()
	if err != nil {
		return false, false // timeout/误启常驻被杀=不可判（unknown 由下方空串兜底）
	}
	cur := "unknown"
	for _, f := range strings.Fields(string(out)) {
		if v, ok := strings.CutPrefix(f, "commit="); ok && v != "" {
			cur = strings.ToLower(v)
			break
		}
	}
	if len(cur) < 7 || len(cur) > 64 || len(target) > 64 ||
		strings.Trim(cur, "0123456789abcdef") != "" || strings.Trim(target, "0123456789abcdef") != "" {
		return false, false
	}
	if len(cur) > len(target) {
		cur, target = target, cur
	}
	return !strings.HasPrefix(target, cur), true
}

// selfUpgradeInFlight372 执行件单飞探活：flock -n 试锁即释（锁被持有=在途；引擎侧试锁
// 不与执行件争锁——拿到即释，执行件后到照拿）。锁文件缺席=不在途。
func selfUpgradeInFlight372(stateDir string) bool {
	path := filepath.Join(stateDir, selfUpgrade372Lock)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false // 锁不可开=判不在途（执行件侧有独立闸，双保险不叠加死锁）
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true // 被执行件持有=在途（不堆单）
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// selfUpgradeCooldownActive372 冷却窗判定（执行件 .last 戳在窗内=skip——派发面先行一步，
// 与执行件自身闸双层防抖不叠锁）。
func selfUpgradeCooldownActive372(stateDir string, cooldown time.Duration) bool {
	if cooldown <= 0 {
		return false
	}
	st, err := os.Stat(filepath.Join(stateDir, selfUpgrade372Stamp))
	if err != nil {
		return false
	}
	return time.Since(st.ModTime()) < cooldown
}

// dispatchSelfUpgrade372 升级派发（触发面 A/B 共用入口）：on 缺席=零翻转；repo 缺席/
// 在途/冷却窗内=显式跳过形态（不堆单不静默刷屏——每派发一次只留痕一次）；派发=setsid
// 派生独立进程（SELFUPGRADE_APPLY=1 注入——部署语义显式）+ 可选 run history 留痕行。
func dispatchSelfUpgrade372(cfg selfUpgradeConfig372, runs *workflow.RunLog, run *workflow.RunRecord,
	target, logNote string, logf func(string, ...any)) bool {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if !cfg.On {
		return false
	}
	if cfg.Repo == "" {
		logf("#372 自升级派发跳过：代码仓检出缺席（--code-repo 映射或 %s 注入）——不猜测路径", SelfUpgrade372EnvRepo)
		return false
	}
	if _, err := os.Stat(cfg.Script); err != nil {
		logf("#372 自升级派发跳过：执行件缺席 %s（显式缺口——先安装 scripts/%s）", cfg.Script, selfUpgrade372Script)
		return false
	}
	if _, err := os.Stat(cfg.Script); err != nil {
		logf("#372 自升级派发跳过：执行件缺席 %s（显式缺口——先安装 scripts/%s）", cfg.Script, selfUpgrade372Script)
		return false
	}
	if selfUpgradeInFlight372(cfg.StateDir) {
		logf("#372 自升级派发跳过：升级在途（flock 单飞持有）——不堆单")
		return false
	}
	if selfUpgradeCooldownActive372(cfg.StateDir, cfg.Cooldown) {
		logf("#372 自升级派发跳过：冷却窗内（%s 戳未过期）——下一轮再试", selfUpgrade372Stamp)
		return false
	}
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		logf("#372 自升级派发跳过：状态目录不可建 %s: %v", cfg.StateDir, err)
		return false
	}
	cmd := exec.Command("bash", cfg.Script, "--target", target)
	cmd.Env = append(os.Environ(),
		"SELFUPGRADE_APPLY=1",
		"CORED_SELFUPGRADE_STATE="+cfg.StateDir,
		"CORED_REPO="+cfg.Repo,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // 独立进程组（鸡生蛋保险：cored 自我重启不带走升级件）
	if err := cmd.Start(); err != nil {
		logf("#372 自升级派发失败（执行件启动错误，缺口可见）: %v", err)
		return false
	}
	// 非阻塞契约：不 Wait（执行件自管生命周期，结果经 .result 文件对账——触发面 B 启动对账
	// 读面）。进程组已独立（Setpgid），cored 退出不带走升级件（鸡生蛋保险）。
	_ = cmd.Process
	note := "#372 自动升级派发：" + logNote + "（target=" + target + "，独立进程 pid=" + strconv.Itoa(cmd.Process.Pid) + "；执行件构建→替换部署→READY→版本实证→失败回滚）"
	logf("%s", note)
	if run != nil && run.Run > 0 {
		// run history 留痕行（from/to=当前相位原样——不伪造迁移，AppendHistory 同款）。
		// runs 缺席=只留 stderr（装配序缺口诚实降级）。
		if runs != nil {
			_ = runs.AppendHistory(run.Run, selfUpgrade372HistoryOn, note)
		}
	}
	return true
}

// maybeDispatchSelfUpgradeAfterPush 触发面 A：repo-push 合并后按 deploy 事实派发（只对
// 触碰运行时行为面的 commit 派发——deployKindForRunCommit 同一判据零分叉；纯仓内产物
// 不派发=）。
func maybeDispatchSelfUpgradeAfterPush(b *opsRunBridge, run workflow.RunRecord) {
	cfg := selfUpgradeConfig372Of()
	if !cfg.On {
		return // 缺省零翻转——既有部署面零变化
	}
	target := ""
	for _, ref := range run.Relations.Commits {
		if deployKindForRunCommit(ref, run) == "cored" {
			target = ref.SHA // 最后一个 cored 面 commit（swapper 内部再对 origin/main 现算校准）
		}
	}
	if target == "" {
		return // 本批无 cored 面 commit=无部署事实
	}
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	rr := run
	dispatchSelfUpgrade372(cfg, b.runs, &rr, target, "repo-push 合并触碰运行时面（#372 触发面 A）", logf)
}

// bootSelfUpgrade372 触发面 B：启动对账自检（延迟 bootDelay 执行——避让就绪竞速）。
// 两段：① 最近一次执行件结果 failed → Escalate 事件（回滚已由执行件完成——升级失败
// 绝不静默，R-ENG-15 同族）；② 线上 bin commit 落后 远端默认分支 HEAD → 补派一次
// （missed/failed 升级跨重启自愈——事件只在 repo-push 轮发，重启打断的升级走本面兜底）。
func bootSelfUpgrade372(cfg selfUpgradeConfig372, bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	delay := time.Since(cfg.BootAt)
	if delay < selfUpgrade372BootDelay {
		time.Sleep(selfUpgrade372BootDelay - delay)
	}
	// ① 最近结果对账：failed → Escalate（幂等 dedup=结果文件 mtime——重启不重发同一次失败）
	if res := selfUpgradeResult372(cfg.StateDir); res != nil && res.Verdict == "failed" {
		publishSelfUpgradeEscalate372(cfg, res, bus, sch, logf)
	}
	// ② 版本落后补派：线上 bin 不可读/已对齐=不动作
	repo := cfg.Repo
	if repo == "" {
		return
	}
	target := gitHeadOf372(repo, approvaldiff.OriginBase(nil, repo))
	if target == "" {
		logf("#372 启动对账跳过：远端默认分支 HEAD 不可读（%s）——", repo)
		return
	}
	bin := cfg.Bin
	if strings.TrimSpace(bin) == "" {
		bin = filepath.Join(homeDirOf372(), "bin", selfUpgrade372Bin)
	}
	behind, checked := selfUpgradeBehind372(bin, target)
	if !checked {
		logf("#372 启动对账跳过：线上二进制不可读 %s——版本判定缺席", bin)
		return
	}
	if !behind {
		logf("#372 启动对账：版本已对齐（bin commit 与 远端默认分支 一致）——零动作")
		return
	}
	logf("#372 启动对账：线上 commit 落后 远端默认分支（目标=%s）——补派升级（触发面 B）", target[:7])
	dispatchSelfUpgrade372(cfg, nil, nil, target, "启动对账版本落后补派（#372 触发面 B）", logf)
}

// selfUpgradeResult372 执行件最近结果读面（tab 分隔：ts\tverdict\ttarget\tnote；缺席=nil）。
func selfUpgradeResult372(stateDir string) *selfUpgradeResult {
	raw, err := os.ReadFile(filepath.Join(stateDir, selfUpgrade372Result))
	if err != nil {
		return nil
	}
	fields := strings.SplitN(strings.TrimSpace(string(raw)), "\t", 4)
	if len(fields) < 2 {
		return nil
	}
	return &selfUpgradeResult{
		At: fields[0], Verdict: fields[1],
		Target: func() string {
			if len(fields) > 2 {
				return fields[2]
			}
			return ""
		}(),
		Note: func() string {
			if len(fields) > 3 {
				return fields[3]
			}
			return ""
		}(),
	}
}

// selfUpgradeResult 执行件结果投影（对账/Escalate 留痕共用）。
type selfUpgradeResult struct {
	At      string
	Verdict string
	Target  string
	Note    string
}

// publishSelfUpgradeEscalate372 升级失败 Escalate（R-ENG-15 静默失败禁止——升级失败必须
// 可见；回滚事实随 note 随行）。总线/注册表缺席=stderr 注记不发布（诚实降级零旁路）。
func publishSelfUpgradeEscalate372(cfg selfUpgradeConfig372, res *selfUpgradeResult,
	bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) {
	note := "cored 自升级失败（已自动回滚 .bak，产线保留现版）——target=" + res.Target + "：" + res.Note
	if bus == nil || sch == nil {
		logf("#372 升级失败 Escalate 发布缺席（总线/注册表不在册——失败事实在执行件审计账 %s）: %s",
			filepath.Join(cfg.StateDir, "cored-self-upgrade.log"), note)
		return
	}
	pub := &eventpub.Publisher{Sch: sch, Bus: bus}
	if _, err := pub.PublishAs(eventpub.Request{
		Type:     schemelib.EventTypeEscalate,
		Involved: "Repository/global/core_system_workservice",
		Level:    "error",
		DedupKey: "self-upgrade-failed:" + res.At,
		Note:     note,
	}, eventpub.SourceSystem); err != nil {
		logf("#372 升级失败 Escalate 发布失败（非权威——失败事实在执行件审计账）: %v", err)
		return
	}
	logf("#372 升级失败 Escalate 已发（dedup=self-upgrade-failed:%s）——回滚已完成，人工/巡检可核", res.At)
}

// gitHeadOf372 仓内 ref HEAD 读面（缺席=空串——调用方诚实降级不猜测）。
func gitHeadOf372(repo, ref string) string {
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", ref).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func homeDirOf372() string {
	h, _ := os.UserHomeDir()
	return h
}
