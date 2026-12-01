//go:build !linux

package main

// readDisk 的非 Linux 占位实现：只为让本机（Windows）能做语法检查，
// 生产环境只会编译 linux 版本。
func readDisk() (usedGB, totalGB float64, pct float64) {
	return 0, 0, 0
}
