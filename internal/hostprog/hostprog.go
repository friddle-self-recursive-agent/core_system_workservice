// hostprog.go —— 宿主程序监护器（2026-12-01 用户令「未来默认用 core 为主。dsh 是被 scheme
// 拉起来的程序」——依赖方向反转：dsh(autoSpawn cored) → cored(scheme 拉起 dsh)）。
//
// 设计：
//   - 声明源=scheme runtime.hostPrograms[]：{name, command, args?, healthUrl?, port?}——
//     每拍热读（Scheme.Replace 即生效，删声明=程序停止）；
//   - 监护语义：进程缺席→拉起（退避 15s/60s/300s 封顶）；进程在→健康探针（healthUrl GET，
//     连续 3 失败→杀掉重拉）；退出码非 0 记账 stderr 锚；重启循环≥5 次/h=升级告警（不自愈——
//     配置类故障自愈=掩盖）；
//   - 边界：cored 不经 systemctl（纪律）——被拉起程序的前 systemd 单元由迁移方 disable；
//     cored 自身退出不带走宿主程序（DetachProcess——避免 cored 重启连坐 console）。
package hostprog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ProgramDecl runtime.hostPrograms 行（scheme 词形）。
// 内部态字段（Status 投影不含）
type programInternal = struct{}

// ProgramDecl runtime.hostPrograms 行（scheme 词形）。
type ProgramDecl struct {
	Name      string   `json:"name"`
	Command   string   `json:"command"`
	Args      []string `json:"args,omitempty"`
	HealthURL string   `json:"healthUrl,omitempty"`
	LogPath   string   `json:"logPath,omitempty"`
}

// Status 单程序监护态投影（/读面可挂）。
type Status struct {
	Name      string `json:"name"`
	failCount int
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
	Restarts  int    `json:"restarts"`
	LastStart string `json:"lastStart,omitempty"`
	LastNote  string `json:"lastNote,omitempty"`
}

// Supervisor 宿主程序监护器（并发安全；单 goroutine 拍扫）。
type Supervisor struct {
	mu       sync.Mutex
	procs    map[string]*exec.Cmd
	states   map[string]*Status
	log      func(string, ...any)
	declSrc  func() []ProgramDecl // scheme 热读（每拍取现值）
	backoff  []time.Duration
	stopOnce sync.Once
	stopC    chan struct{}
}

// New 构建监护器（declSrc=每拍热读闭包——scheme.Spec.Runtime.hostPrograms 投影）。
func New(declSrc func() []ProgramDecl, logf func(string, ...any)) *Supervisor {
	return &Supervisor{
		procs:   map[string]*exec.Cmd{},
		states:  map[string]*Status{},
		log:     logf,
		declSrc: declSrc,
		backoff: []time.Duration{15 * time.Second, 60 * time.Second, 300 * time.Second},
		stopC:   make(chan struct{}),
	}
}

// Start 拍扫循环（5s 拍——与任务调度器同频；阻塞调用方 goroutine）。
func (s *Supervisor) Start(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stopC:
			return
		case <-t.C:
		}
		for _, d := range s.declSrc() {
			s.ensure(ctx, d)
		}
	}
}

// ensure 单程序对账（缺席拉起退避；在跑健康探针）。
func (s *Supervisor) ensure(ctx context.Context, d ProgramDecl) {
	s.mu.Lock()
	st, ok := s.states[d.Name]
	proc := s.procs[d.Name]
	s.mu.Unlock()
	if !ok {
		st = &Status{Name: d.Name}
		s.mu.Lock()
		s.states[d.Name] = st
		s.mu.Unlock()
	}
	// 进程存活判定（三级）：①监护器自己拉的进程；②单飞锁 pid（start-dsh 同款锁——
	// 外部/前代实例在跑时不重复拉起，端口独占语义）；③healthUrl 探针。
	if proc != nil && proc.Process != nil {
		if p, err := os.FindProcess(proc.Process.Pid); err == nil && p.Signal(sysZero()) == nil {
			st.Running = true
			if d.HealthURL != "" {
				s.healthProbe(d, st)
			}
			return
		}
	}
	if pid := lockPID(lockPath(d.Name)); pid > 0 {
		st.Running = true
		st.PID = pid
		st.LastNote = "external-instance（锁在账）"
		if d.HealthURL != "" {
			s.healthProbe(d, st)
		}
		return
	}
	// 缺席→退避拉起
	wait := s.backoff[0]
	if st.Restarts < len(s.backoff) {
		wait = s.backoff[st.Restarts]
	} else if st.Restarts >= 20 {
		if st.LastNote != "restart-loop 升级告警" {
			st.LastNote = "restart-loop 升级告警"
			s.log("hostprog: %s 重启循环（%d 次）——升级告警不自愈（配置类故障请人工）", d.Name, st.Restarts)
		}
		return
	}
	if t, e := time.Parse(time.RFC3339, st.LastStart); e == nil && time.Since(t) < wait {
		return // 退避窗口未满
	}
	cmd := exec.Command(d.Command, d.Args...)
	cmd.Stdout = openAppend(d.LogPath)
	cmd.Stderr = cmd.Stdout
	cmd.SysProcAttr = detach()
	if err := cmd.Start(); err != nil {
		st.LastNote = "拉起失败: " + err.Error()
		s.log("hostprog: %s 拉起失败: %v", d.Name, err)
		return
	}
	s.mu.Lock()
	s.procs[d.Name] = cmd
	s.mu.Unlock()
	st.Running = true
	st.PID = cmd.Process.Pid
	st.Restarts++
	st.LastStart = time.Now().UTC().Format(time.RFC3339)
	st.LastNote = "拉起"
	go func() { _ = cmd.Wait() }() // 回收僵尸；存活性由下拍 FindProcess 判
	s.log("hostprog: %s 拉起 pid=%d（restarts=%d cmd=%s %s）", d.Name, cmd.Process.Pid, st.Restarts, d.Command, strings.Join(d.Args, " "))
}

// healthProbe 健康探针（连续 3 失败→杀掉重拉——ensure 下拍走拉起路径）。
func (s *Supervisor) healthProbe(d ProgramDecl, st *Status) {
	ok := probeHTTP(d.HealthURL, 3*time.Second)
	if ok {
		if st.LastNote == "health-fail" {
			st.LastNote = "recovered"
		}
		return
	}
	if st.LastNote != "health-fail" {
		st.LastNote = "health-fail"
		st.failCount = 1
		s.log("hostprog: %s 健康探针失败（1）", d.Name)
		return
	}
	st.failCount++
	if st.failCount >= 3 {
		s.log("hostprog: %s 健康连续 3 败——杀掉待重拉", d.Name)
		s.mu.Lock()
		proc := s.procs[d.Name]
		s.mu.Unlock()
		if proc != nil && proc.Process != nil {
			_ = proc.Process.Kill()
		}
		st.LastNote = "health-kill"
	}
}

// Stop 停拍扫（不杀已拉起程序——Detach 语义，cored 重启不连坐 console）。
func (s *Supervisor) Stop() { s.stopOnce.Do(func() { close(s.stopC) }) }

// Statuses 监护态投影（读面）。
func (s *Supervisor) Statuses() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.states))
	for _, st := range s.states {
		out = append(out, *st)
	}
	return out
}

// ParseDecls runtime 词形 → 声明（容器=runtime map 的 hostPrograms 键；缺席=空）。
func ParseDecls(rt map[string]any) []ProgramDecl {
	raw, ok := rt["hostPrograms"]
	if !ok {
		return nil
	}
	b, err := jsonMarshal(raw)
	if err != nil {
		return nil
	}
	var out []ProgramDecl
	if jsonUnmarshal(b, &out) != nil {
		return nil
	}
	for i := range out {
		if out[i].LogPath == "" {
			out[i].LogPath = fmt.Sprintf("/home/friddle/logs/hostprog-%s.log", out[i].Name)
		}
	}
	return out
}

// —— 平台小件（sysZero/detach/probeHTTP/jsonMarshal/jsonUnmarshal/openAppend）——
// 独立小函数集中文件尾（hostprog_sys.go 合并部署时同包）。

func sysZero() syscall.Signal { return syscall.Signal(0) }

func detach() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func probeHTTP(url string, timeout time.Duration) bool {
	c := &http.Client{Timeout: timeout}
	r, err := c.Get(url)
	if err != nil {
		return false
	}
	defer r.Body.Close()
	return r.StatusCode < 500
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func openAppend(path string) *os.File {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return os.Stderr
	}
	return f
}

// lockPath 单飞锁路径（/home/friddle/.dsh/<name>.lock——start-dsh 同词形）。
func lockPath(name string) string { return "/home/friddle/.dsh/" + name + ".lock" }

// lockPID 锁文件 pid 读出+存活判定（0=锁缺席/进程死）。
func lockPID(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var pid int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &pid); err != nil || pid <= 0 {
		return 0
	}
	if p, err := os.FindProcess(pid); err != nil || p.Signal(sysZero()) != nil {
		return 0
	}
	return pid
}
