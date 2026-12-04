//go:build linux

// disk_linux.go —— 根分区占用（个人运维最常被撑爆的一项：日志/DB/镜像）。
// 口径：statfs("/") 的 Blocks/Bfree —— used = total - free（含 root 保留块）、
// percent = used/total*100。只报根分区，不做多挂载点枚举（多盘是后续需求，先不编造）。
package hostmetrics

import "syscall"

// readDisk 根分区总量/已用（bytes）。失败=error（不落 0 冒充空盘）。
func readDisk() (total, used uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	total = st.Blocks * bs
	free := st.Bfree * bs
	if total == 0 {
		return 0, 0, syscall.EINVAL
	}
	if free > total {
		free = total
	}
	return total, total - free, nil
}
