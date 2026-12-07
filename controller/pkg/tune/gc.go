// Package tune 在 agent 启动时调整 Go 运行时参数（spec 0010）。
package tune

import (
	"log"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const (
	// DefaultGOGC 是 agent 默认的 GC 百分比。转发的短连接每次 TLS 握手约分配 200KB，默认 100 时 GC 过于频繁；
	// spec 0009 对比测试中 400 让短连接吞吐约翻倍。
	DefaultGOGC = 400
	// 自动内存上限取可用内存的比例与下限
	autoLimitDivisor = 2
	minAutoLimit     = 64 << 20
)

// GCConfig 对应 agent 的 --gogc / --memory-limit 参数。
type GCConfig struct {
	// GOGC > 0 时设置 GC 百分比；0 表示不调整
	GOGC int
	// MemoryLimitMiB > 0 时为内存软上限（MiB）；0 自动（可用内存的 1/2）；< 0 不设置
	MemoryLimitMiB int64
	// 是否在命令行显式传了对应参数：显式传参优先于环境变量
	GOGCSet, MemoryLimitSet bool
}

// GCPlan 是实际要应用的设置；-1 表示不调整。
type GCPlan struct {
	GOGC  int
	Limit int64 // 字节
}

// plan 计算要应用的设置。env 为 GOGC / GOMEMLIMIT 环境变量是否已设置；total 为可用内存字节数（未知为 0）。
func plan(c GCConfig, gogcEnv, limitEnv bool, total uint64) GCPlan {
	p := GCPlan{GOGC: -1, Limit: -1}
	if c.GOGC > 0 && (c.GOGCSet || !gogcEnv) {
		p.GOGC = c.GOGC
	}
	if limitEnv && !c.MemoryLimitSet {
		return p
	}
	switch {
	case c.MemoryLimitMiB > 0:
		p.Limit = c.MemoryLimitMiB << 20
	case c.MemoryLimitMiB == 0 && total > 0:
		p.Limit = max(int64(total/autoLimitDivisor), minAutoLimit)
	}
	return p
}

// ApplyGC 按配置调整 GC，并打印生效的参数。
func ApplyGC(c GCConfig) GCPlan {
	_, gogcEnv := os.LookupEnv("GOGC")
	_, limitEnv := os.LookupEnv("GOMEMLIMIT")
	var total uint64
	if c.MemoryLimitMiB == 0 {
		total = availableMemory()
	}
	p := plan(c, gogcEnv, limitEnv, total)
	if p.GOGC > 0 {
		debug.SetGCPercent(p.GOGC)
	}
	if p.Limit > 0 {
		debug.SetMemoryLimit(p.Limit)
	}
	gogc := debug.SetGCPercent(-1)
	debug.SetGCPercent(gogc)
	limit := debug.SetMemoryLimit(-1)
	limitText := "off"
	if limit != 1<<63-1 {
		limitText = formatMiB(limit)
	}
	log.Printf("gc: GOGC=%d, memory limit=%s (available memory: %s)", gogc, limitText, formatMiB(int64(total)))
	return p
}

func formatMiB(n int64) string {
	if n <= 0 {
		return "unknown"
	}
	return strconv.FormatInt(n>>20, 10) + "MiB"
}

// parseCgroupLimit 解析 cgroup 内存限制；"max"（v2 不限）或解析失败返回 false。
// v1 不限时是一个接近 2^63 的数，调用方与物理内存取小即可。
func parseCgroupLimit(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "max" {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	return n, true
}
