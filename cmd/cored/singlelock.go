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
//
// #361（2026-12-08）死 pid 残留锁：锁内 pid 只是给人读的备注（锁本体是 flock，
// 进程死时内核自动释放），但 SIGKILL 后来不及擦掉备注——人先看 pid 会误判「实例在跑」。
// 两层配合：cored 抢到锁时把残留 pid 以 stale-lock-reaped 词形喊出来并覆盖；
// 优雅退出（SIGTERM/SIGINT）时 release 清空备注；SIGKILL 场景靠 start-cored.sh
// 启动前的 stale-lock 闸删文件兜底。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	// 抢到锁=锁本体已无活持有者：锁内若还有 pid，必为前一次 SIGKILL 的残留备注。
	// 词形告警 + 覆盖（#361：不让死 pid 冒充「有实例在跑」误导运维）。
	var staleBuf [32]byte
	if n, _ := f.ReadAt(staleBuf[:], 0); n > 0 {
		if stale := strings.TrimSpace(string(staleBuf[:n])); stale != "" {
			if _, err := strconv.Atoi(stale); err == nil {
				fmt.Fprintf(os.Stderr, "cored: stale-lock-reaped：锁内残留 pid=%s 已覆盖（锁文件=%s）\n", stale, path)
			}
		}
	}
	// 写入本进程 pid（仅供人读；锁语义靠 flock 本身）
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return func() {
		// 优雅退出清空 pid 备注（SIGTERM/SIGINT → main 正常返回 → defer release）。
		// 不 unlink 文件：unlock 后新实例可能已在同一 path 建文件并写入自己的 pid，
		// 那时删文件会抹掉新实例的备注 inode（flock 按 inode 计，会造成双实例误判）。
		// truncate 只清备注、不换 inode，零竞态；残留空锁由 start-cored.sh 的闸清理。
		_ = f.Truncate(0)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
