package sysinfo

import (
	"math"
	"strings"
	"testing"
)

func TestParseProcCPU(t *testing.T) {
	stat := "cpu  100 10 50 800 40 0 0 0 7 0\ncpu0 50 5 25 400 20 0 0 0 0 0\nintr 1\n"
	busy, total, err := parseCPU(strings.NewReader(stat))
	if err != nil {
		t.Fatal(err)
	}
	if total != 1000 || busy != 160 {
		t.Fatalf("busy/total = %d/%d, want 160/1000", busy, total)
	}

	var c Collector
	if p := c.cpuPercent(160, 1000); math.Abs(p-16) > 1e-9 {
		t.Fatalf("first percent = %v", p)
	}
	if p := c.cpuPercent(210, 1100); math.Abs(p-50) > 1e-9 { // 100 个 jiffies 里 50 个忙
		t.Fatalf("delta percent = %v", p)
	}
	if p := c.cpuPercent(210, 1100); p != 0 { // 无变化
		t.Fatalf("no change percent = %v", p)
	}
}

func TestParseProcLoadMem(t *testing.T) {
	l, err := parseLoad(strings.NewReader("0.52 0.40 0.31 1/234 5678\n"))
	if err != nil || l != 0.52 {
		t.Fatalf("load = %v, %v", l, err)
	}
	mem := "MemTotal:        2000 kB\nMemFree:          100 kB\nMemAvailable:     500 kB\n"
	total, used, err := parseMem(strings.NewReader(mem))
	if err != nil || total != 2000*1024 || used != 1500*1024 {
		t.Fatalf("mem = %d/%d, %v", used, total, err)
	}
	if _, _, err := parseMem(strings.NewReader("MemTotal: 1 kB\n")); err == nil {
		t.Fatal("expected error without MemAvailable")
	}
}

func TestParseProcNetDev(t *testing.T) {
	dev := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999       10    0    0    0     0          0         0     9999      10    0    0    0     0       0          0
  eth0: 1000       10    0    0    0     0          0         0     2000      20    0    0    0     0       0          0
  ens5: 300        3     0    0    0     0          0         0      400       4    0    0    0     0       0          0
docker0: 777       1     0    0    0     0          0         0      777       1    0    0    0     0       0          0
vethab12: 5        1     0    0    0     0          0         0        5       1    0    0    0     0       0          0
`
	rx, tx, err := parseNetDev(strings.NewReader(dev))
	if err != nil || rx != 1300 || tx != 2400 {
		t.Fatalf("rx/tx = %d/%d, %v", rx, tx, err)
	}
}
