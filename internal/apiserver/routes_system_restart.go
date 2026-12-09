// routes_system_restart.go —— POST /v1/system/restart（issue #432：配置保存+自动重启通路）。
//
// 用户裁决（12-09）：「改值要重启 cored 才生效——这个 ok。加上自动重启按钮即可。」
// 通路：console 保存 scheme-runtime（/v1/scheme/tunable 既有写面）→ 本端点触发 cored
// 优雅自重启。语义：
//   - 先落留痕再退出：对每个将中断的 running run 追加 history 行（on=config-restart，
//     note 携带 Actor=user 与运行面快照计数）；响应同源携带 runningRuns 计数（恢复后对账）。
//   - 优雅退出=进程内 self-exit：装配层注入的 shutdown 通路（http server Shutdown 后
//     os.Exit(0)），由外部 start-cored.sh 循环拉起新进程。
//   - 无 supervisor=诚实报：supervisor 探测面（装配层/env）判负 → 409「需手动拉起」，
//     不发退出指令不冒充能重启。
//   - 安全：仅 admin 角色可过（复用既有权限面——内置 global/admin 字面量 + permission
//     System global×write 判定，与 manual run / apply 写面同门）；GET 同路径=重启前预读
//     （running run 数 + supervisor 词形），供二次确认弹窗展示，零副作用。
package apiserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// EnvRestartSupervised supervisor 在场声明 env（部署侧 start-cored.sh 导出；
// 缺席/空=无外部拉起者——重启端点诚实 409「需手动拉起」，不盲退）。
const EnvRestartSupervised = "CORE_SYSTEM_RESTART_SUPERVISED"

// restartHistoryOn 留痕行 on 词形（与 on=manual-resume / on=self-upgrade-dispatch 同族——
// run history 可解析词形，恢复后按 run 对账「谁在何时重启中断了我」）。
const restartHistoryOn = "config-restart"

// RestartShutdownFace 优雅退出通路（装配层注入——cmd/cored 把 http server Shutdown +
// 收尾 + os.Exit(0) 收敛成一根闭包；nil=面未装配 405 代际判别器）。
type RestartShutdownFace func(reason string) error

// RunRestartTraceFace run 轨迹追加口面（workflow.RunLog 满足的可选能力；缺席=只计数
// 不逐 run 留痕——快照计数仍在响应/事件里，不阻塞重启）。
type RunRestartTraceFace interface {
	AppendHistory(runID int64, on, note string) bool
}

// restartRequest POST /v1/system/restart 请求体（subject 可选——桥接方不便改头时随体声明，
// 与 events/apply 同形；reasonRef=触发因由留痕词）。
type restartRequest struct {
	Subject   *subjectRequest `json:"subject"`
	ReasonRef string          `json:"reasonRef"`
}

// WithSystemRestart 注入优雅退出通路与 supervisor 探测面（issue #432）。
// shutdown=nil=重启面未装配（405 代际判别器）；supervised=nil=读 EnvRestartSupervised。
func WithSystemRestart(shutdown RestartShutdownFace, supervised func() bool) Option {
	return func(o *options) {
		o.restartShutdown = shutdown
		o.restartSupervised = supervised
	}
}

// restartSupervisedOf supervisor 判定：显式探测面优先，缺席回退 env。
func restartSupervisedOf(d *deps) bool {
	if d.o.restartSupervised != nil {
		return d.o.restartSupervised()
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvRestartSupervised)))
	return v == "1" || v == "true" || v == "on" || v == "yes"
}

// restartAdminAllowed admin 角色判定（复用既有权限面）：内置 global/admin 字面量恒过
// （permission.Check 同一放行词形）；其余主体走 permission System global×write 判定
// （与 manual run / apply 写面同门——Role 对象授权面在册=按账放行，缺席=fail-closed）。
func restartAdminAllowed(d *deps, sub *permission.Subject) error {
	sys := d.o.perm
	if sys == nil {
		sys = &permission.System{} // 零值系统：仅内置 admin 字面量可过（fail-closed 不降级）
	}
	return sys.Check(*sub, "global", "write", permission.ByRole)
}

// restartRunningOf 重启前运行面快照（workflow.RunLog.State 现读——running 态 run 全列；
// status 词=run 侧原词，suspended/triggered 不冒充 running）。
func restartRunningOf(d *deps) (count int, rows []map[string]any) {
	rows = []map[string]any{}
	if d.runs == nil {
		return 0, rows
	}
	for _, r := range d.runs.State().Runs {
		if r.Status != workflow.RunRunning {
			continue
		}
		count++
		rows = append(rows, map[string]any{
			"run": r.Run, "workflow": r.Workflow, "phase": r.Phase, "status": r.Status,
		})
	}
	return count, rows
}

// restartTraceRunningRuns 逐 running run 落留痕（on=config-restart，Actor=user）。
// face 缺席=零逐 run 留痕（计数留痕在响应/事件面——不冒充已逐条记）。
func restartTraceRunningRuns(d *deps, rows []map[string]any, count int, actor, reasonRef string) int {
	rt, ok := d.runs.(RunRestartTraceFace)
	if !ok || rt == nil {
		return 0
	}
	traced := 0
	for _, row := range rows {
		runNo, _ := row["run"].(int64)
		note := fmt.Sprintf("config-restart：Actor=%s 因由=%s；重启前运行面 running=%d（本 run 在列）",
			actor, reasonRef, count)
		if rt.AppendHistory(runNo, restartHistoryOn, note) {
			traced++
		}
	}
	return traced
}

// restartSupervisedWord supervisor 词形（诚实二态——不把「没探到」装成「会自动回来」）。
func restartSupervisedWord(on bool) string {
	if on {
		return "外部 supervisor 在场（start-cored.sh）——退出后将自动拉起"
	}
	return "无外部 supervisor——退出后需手动拉起（start-cored.sh）"
}

// registerSystemRestartRoutes issue #432 重启域路由（server.go New 尾段装配）：
//
//	GET  /v1/system/restart  重启前预读（runningRuns 计数+清单+supervisor 词形）——零副作用，
//	                         console 二次确认弹窗数据源；面未装配=405。
//	POST /v1/system/restart  admin 角色闸 → 运行面快照 → 逐 running run 落 history
//	                         on=config-restart 留痕 → 响应 202（accepted+快照同源）→
//	                         异步优雅退出（装配层 shutdown；start-cored.sh 拉起新进程）。
func registerSystemRestartRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/system/restart", func(w http.ResponseWriter, _ *http.Request) {
		if d.o.restartShutdown == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "重启面未装配（cored 旧构建或缺 WithSystemRestart）"})
			return
		}
		count, rows := restartRunningOf(d)
		sup := restartSupervisedOf(d)
		writeJSON(w, http.StatusOK, map[string]any{
			"runningRuns": count,
			"running":     rows,
			"supervised":  sup,
			"note":        restartSupervisedWord(sup),
		})
	})
	mux.HandleFunc("POST /v1/system/restart", func(w http.ResponseWriter, r *http.Request) {
		if d.o.restartShutdown == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "重启面未装配（cored 旧构建或缺 WithSystemRestart）"})
			return
		}
		var req restartRequest
		// 空 body 合法（subject 走头/回退）；非空但不可解析才 400。
		if r.Body != nil {
			raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
			if len(strings.TrimSpace(string(raw))) > 0 {
				if err := json.Unmarshal(raw, &req); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
					return
				}
			}
		}
		sub := subjectFrom(r, req.Subject)
		if err := restartAdminAllowed(d, sub); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "重启需 admin 角色（403）——权限判定拒绝：" + err.Error(),
			})
			return
		}
		if !restartSupervisedOf(d) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "无外部 supervisor（" + EnvRestartSupervised + " 缺席）——本机退出后无人拉起，需手动重启（SSH 跑 start-cored.sh）",
				"code":  "no-supervisor",
			})
			return
		}
		count, rows := restartRunningOf(d)
		actor := sub.ID()
		reason := strings.TrimSpace(req.ReasonRef)
		if reason == "" {
			reason = "console:scheme-save"
		}
		// 先落留痕再退出：逐 running run 追加 history on=config-restart（Actor=user+快照计数）。
		// run history=权威留痕面（与 on=manual-resume / on=self-upgrade-dispatch 同族可解析词形）；
		// 进程级不另发事件——eventTypes 注册表无 config-restart 词形，借词发布=冒充，不做。
		traced := restartTraceRunningRuns(d, rows, count, actor, reason)
		// 响应先行（202 已受理+快照同源），退出交给异步段——客户端凭响应计数对账、
		// 凭 /v1/version commit 轮询确认新进程就绪。
		writeJSON(w, http.StatusAccepted, map[string]any{
			"accepted":    true,
			"runningRuns": count,
			"running":     rows,
			"traced":      traced,
			"reason":      reason,
			"note":        "优雅退出中——由 start-cored.sh 拉起新进程；轮询 /v1/version commit 变化确认就绪",
		})
		go func() {
			if err := d.o.restartShutdown(reason); err != nil {
				fmt.Fprintf(os.Stderr, "apiserver: config-restart 优雅退出失败: %v（进程未退，需人工介入）\n", err)
			}
		}()
	})
}
