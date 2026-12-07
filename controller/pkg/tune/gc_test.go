package tune

import "testing"

func TestPlanGC(t *testing.T) {
	const gib = 1 << 30
	cases := []struct {
		name              string
		cfg               GCConfig
		gogcEnv, limitEnv bool
		total             uint64
		wantGOGC          int
		wantLimit         int64
	}{
		{"默认：GOGC 400，上限为可用内存一半", GCConfig{GOGC: DefaultGOGC}, false, false, 2 * gib, 400, gib},
		{"小内存机器上限不低于 64MiB", GCConfig{GOGC: DefaultGOGC}, false, false, 100 << 20, 400, 64 << 20},
		{"拿不到内存信息不设上限", GCConfig{GOGC: DefaultGOGC}, false, false, 0, 400, -1},
		{"环境变量优先于默认值", GCConfig{GOGC: DefaultGOGC}, true, true, 2 * gib, -1, -1},
		{"显式参数优先于环境变量", GCConfig{GOGC: 200, GOGCSet: true, MemoryLimitMiB: 300, MemoryLimitSet: true}, true, true, 2 * gib, 200, 300 << 20},
		{"--gogc 0 不调整", GCConfig{GOGC: 0, GOGCSet: true}, false, false, 2 * gib, -1, gib},
		{"--memory-limit -1 不设上限", GCConfig{GOGC: DefaultGOGC, MemoryLimitMiB: -1, MemoryLimitSet: true}, false, false, 2 * gib, 400, -1},
		{"显式 --memory-limit 0 覆盖环境变量，按自动计算", GCConfig{GOGC: DefaultGOGC, MemoryLimitSet: true}, false, true, 2 * gib, 400, gib},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := plan(c.cfg, c.gogcEnv, c.limitEnv, c.total)
			if p.GOGC != c.wantGOGC || p.Limit != c.wantLimit {
				t.Fatalf("plan = %+v, want GOGC=%d Limit=%d", p, c.wantGOGC, c.wantLimit)
			}
		})
	}
}

func TestParseCgroupLimit(t *testing.T) {
	cases := []struct {
		in   string
		want uint64
		ok   bool
	}{
		{"max\n", 0, false},
		{"536870912\n", 512 << 20, true},
		{"9223372036854771712\n", 9223372036854771712, true}, // v1 不限，调用方与物理内存取小
		{"", 0, false},
		{"0", 0, false},
		{"abc", 0, false},
	}
	for _, c := range cases {
		got, ok := parseCgroupLimit(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseCgroupLimit(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
