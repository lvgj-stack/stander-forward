// Package sysinfo 采集 agent 所在节点的运行指标（spec 0011）：CPU 使用率、load1、内存、网卡累计收发字节。
// Linux 读 /proc；其他系统只返回 CPU 核数。解析函数接收 io.Reader，便于单测。
package sysinfo

import (
	"bufio"
	"errors"
	"io"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Stats 是一次采集结果。不支持的指标为 0。
type Stats struct {
	CPUs       int
	CPUPercent float64 // 距上次采集的平均 CPU 使用率（首次为开机以来平均）
	Load1      float64
	MemTotal   int64 // 字节
	MemUsed    int64 // MemTotal - MemAvailable
	NetRx      int64 // 网卡累计接收字节（不含回环与容器 / 隧道等虚拟网卡）
	NetTx      int64
}

// Collector 记住上次的 CPU 计数，用于计算两次采集之间的使用率。并发安全。
type Collector struct {
	mu                  sync.Mutex
	prevBusy, prevTotal uint64
}

// Collect 采集当前指标；单项失败只把该项留空。
func (c *Collector) Collect() Stats {
	s := Stats{CPUs: runtime.NumCPU()}
	c.collect(&s)
	return s
}

// cpuPercent 由累计计数计算距上次的使用率。
func (c *Collector) cpuPercent(busy, total uint64) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, dt := busy-c.prevBusy, total-c.prevTotal
	if busy < c.prevBusy || total < c.prevTotal { // 计数回绕：按开机以来平均
		db, dt = busy, total
	}
	c.prevBusy, c.prevTotal = busy, total
	if dt == 0 {
		return 0
	}
	return float64(db) * 100 / float64(dt)
}

// parseCPU 解析 /proc/stat 的 cpu 汇总行，返回忙碌与总 jiffies（idle + iowait 视为空闲，不含 guest，guest 已计入 user）。
func parseCPU(r io.Reader) (busy, total uint64, err error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var idle uint64
		for i, v := range f[1:] {
			if i >= 8 { // guest、guest_nice 已包含在 user / nice 中
				break
			}
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return 0, 0, err
			}
			total += n
			if i == 3 || i == 4 { // idle、iowait
				idle += n
			}
		}
		return total - idle, total, nil
	}
	return 0, 0, errors.New("cpu line not found")
}

// parseLoad 解析 /proc/loadavg 的 1 分钟负载。
func parseLoad(r io.Reader) (float64, error) {
	b, err := io.ReadAll(io.LimitReader(r, 256))
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, errors.New("empty loadavg")
	}
	return strconv.ParseFloat(f[0], 64)
}

// parseMem 解析 /proc/meminfo，返回总内存与已用内存（MemTotal - MemAvailable），单位字节。
func parseMem(r io.Reader) (total, used int64, err error) {
	var avail int64 = -1
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			avail = n * 1024
		}
	}
	if total == 0 || avail < 0 {
		return 0, 0, errors.New("MemTotal / MemAvailable not found")
	}
	return total, total - avail, nil
}

// 不计入节点流量的虚拟网卡前缀：回环、容器、网桥、隧道等，避免同一份流量被重复统计。
var virtualIfaces = []string{"lo", "veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "kube", "tunl", "vxlan", "tailscale", "wg"}

func virtualIface(name string) bool {
	for _, p := range virtualIfaces {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// parseNetDev 解析 /proc/net/dev，返回物理网卡累计收发字节。
func parseNetDev(r io.Reader) (rx, tx int64, err error) {
	sc := bufio.NewScanner(r)
	found := false
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if len(f) < 9 || virtualIface(name) {
			continue
		}
		r, err1 := strconv.ParseInt(f[0], 10, 64)
		t, err2 := strconv.ParseInt(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rx, tx, found = rx+r, tx+t, true
	}
	if !found {
		return 0, 0, errors.New("no interface found")
	}
	return rx, tx, nil
}
