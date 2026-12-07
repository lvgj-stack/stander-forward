//go:build !linux

package sysinfo

// 非 Linux（开发机）只采集 CPU 核数。
func (c *Collector) collect(*Stats) {}
