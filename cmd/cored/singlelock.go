// singlelock.go —— cored 单实例锁（2026-12-04 事故后根治项）。
//
// 事故：某处在反复拉起 cored，实例数从 1 涨到 8 个、再到 31 个；每个实例各带一个
// 任务调度器读同一个 sqlite 库 → 同一文档被派 N 遍（run 号涨到 9963、主机 load 442/317）。
// 人工 kill 只是治标：杀掉 31 个，立刻又有新的被拉起。
//
// 根治：启动即抢 `~/.dsh/cored.lock` 的排他 flock；抢不到说明**已有实例在跑**，
// 打印持有者 pid 后**以 0 退出**（不是错误：这是守护重复拉起时的正常拒绝）。
// 单实例由此在机制上成立，无论谁来拉。
//
// 关闭：CORE_SYSTEM_SINGLE_INSTANCE=0（排障时允许并存，默认开启）。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// acquireSingleInstance 抢单实例锁。返回 release（进程退出时由内核自动释放，正常路径可不调）。
// path="" 时用 ~/.dsh/cored.lock。
func acquireSingleInstance(path string) (release func(), err error) {
	if strings.TrimSpace(path) == "" {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return nil, herr
		}
		path = filepath.Join(home, ".dsh", "cored.lock")
	}
	if d := filepath.Dir(path); d != "" {
		_ = os.MkdirAll(d, 0o755)
	}
	f, oerr := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if oerr != nil {
		return nil, oerr
	}
	if ferr := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); ferr != nil {
		// 已被占用：读出持有者 pid 便于人话报错
		buf := make([]byte, 32)
		n, _ := f.ReadAt(buf, 0)
		holder := strings.TrimSpace(string(buf[:n]))
		_ = f.Close()
		return nil, fmt.Errorf("已有实例在跑（pid=%s，锁=%s）", holder, path)
	}
	// 写入本进程 pid（仅供人读；锁语义靠 flock 本身）
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
