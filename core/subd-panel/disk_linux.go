//go:build linux

package main

import "syscall"

// readDisk 返回根分区已用 / 总容量（GB）与使用百分比。
// 用 syscall.Statfs 而不是调 df：不依赖外部命令，也不受 locale 影响。
func readDisk() (usedGB, totalGB float64, pct float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, 0, 0
	}
	const g = 1024.0 * 1024 * 1024
	total := float64(st.Blocks) * float64(st.Bsize)
	free := float64(st.Bavail) * float64(st.Bsize)
	used := total - free
	if total > 0 {
		pct = used / total * 100
	}
	return used / g, total / g, pct
}
