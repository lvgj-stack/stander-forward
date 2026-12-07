//go:build !linux

package tune

// availableMemory 在非 Linux 上不探测，不自动设置内存上限。
func availableMemory() uint64 { return 0 }
