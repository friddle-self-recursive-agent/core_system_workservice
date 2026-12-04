//go:build !linux

// disk_stub.go —— 非 Linux 无 statfs 面：显式不支持（调用方按「本机不可用」成态，不编造 0）。
package hostmetrics

import "errors"

func readDisk() (total, used uint64, err error) {
	return 0, 0, errors.New("hostmetrics: 磁盘占用仅支持 Linux（statfs 缺失）")
}
