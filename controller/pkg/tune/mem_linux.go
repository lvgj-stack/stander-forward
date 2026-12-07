package tune

import (
	"os"
	"syscall"
)

// availableMemory 返回进程可用的内存字节数：cgroup 限制与物理内存取小；拿不到时返回 0。
func availableMemory() uint64 {
	var total uint64
	var si syscall.Sysinfo_t
	if syscall.Sysinfo(&si) == nil {
		total = uint64(si.Totalram) * uint64(si.Unit)
	}
	for _, f := range []string{
		"/sys/fs/cgroup/memory.max",                   // cgroup v2
		"/sys/fs/cgroup/memory/memory.limit_in_bytes", // cgroup v1
	} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if limit, ok := parseCgroupLimit(string(b)); ok && (total == 0 || limit < total) {
			total = limit
		}
		break
	}
	return total
}
