package sysinfo

import "os"

func (c *Collector) collect(s *Stats) {
	read := func(path string, parse func(f *os.File)) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		parse(f)
	}
	read("/proc/stat", func(f *os.File) {
		if busy, total, err := parseCPU(f); err == nil {
			s.CPUPercent = c.cpuPercent(busy, total)
		}
	})
	read("/proc/loadavg", func(f *os.File) {
		if l, err := parseLoad(f); err == nil {
			s.Load1 = l
		}
	})
	read("/proc/meminfo", func(f *os.File) {
		if t, u, err := parseMem(f); err == nil {
			s.MemTotal, s.MemUsed = t, u
		}
	})
	read("/proc/net/dev", func(f *os.File) {
		if rx, tx, err := parseNetDev(f); err == nil {
			s.NetRx, s.NetTx = rx, tx
		}
	})
}
