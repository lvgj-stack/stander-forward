<script setup lang="ts">
import type { TestRuleResult } from '@/api/types'
defineProps<{ result: TestRuleResult; entry: string }>()
const tone = (ms?: number) => (ms === undefined || ms === null ? 'na' : ms < 60 ? 'good' : ms < 150 ? 'mid' : 'bad')
</script>

<template>
  <div class="ping">
    <div class="hop">
      <div class="dot entry" />
      <div class="name">{{ result.inboundName || entry }}</div>
      <div class="sub muted">入口节点</div>
    </div>
    <template v-if="result.inboundTo">
      <div class="seg" :class="tone(result.inboundPing)">
        <div class="ms num">{{ result.inboundPing ?? '—' }}<small>ms</small></div>
        <div class="line" />
        <div class="to mono">{{ result.inboundTo }}</div>
      </div>
      <div class="hop">
        <div class="dot via" />
        <div class="name">{{ result.outboundName }}</div>
        <div class="sub muted">隧道出口</div>
      </div>
    </template>
    <div class="seg" :class="tone(result.outboundPing)">
      <div class="ms num">{{ result.outboundPing ?? '—' }}<small>ms</small></div>
      <div class="line" />
      <div class="to mono">{{ result.outboundTo }}</div>
    </div>
    <div class="hop">
      <div class="dot target" />
      <div class="name">目标</div>
      <div class="sub muted mono">{{ result.outboundTo }}</div>
    </div>
  </div>
  <div class="total">
    端到端估算 <b class="num">{{ (result.inboundPing || 0) + (result.outboundPing || 0) }}<small>ms</small></b>
    <span class="muted">各段 TCP 握手耗时相加</span>
  </div>
</template>

<style scoped>
.ping { display: flex; align-items: flex-start; padding: 22px 4px 10px; overflow-x: auto; }
.hop { display: flex; flex-direction: column; align-items: center; min-width: 92px; text-align: center; }
.dot { width: 16px; height: 16px; border-radius: 50%; margin-bottom: 8px; }
.dot.entry { background: var(--text-1); box-shadow: 0 0 0 4px var(--signal-soft); }
.dot.via { width: 26px; border-radius: 8px; border: 3px solid var(--line-tls); background: var(--surface); }
.dot.target { border: 3px solid var(--text-2); background: var(--surface); }
.name { font-weight: 600; font-size: 13px; }
.sub { font-size: 11.5px; max-width: 140px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.seg { flex: 1; min-width: 120px; display: flex; flex-direction: column; align-items: center; position: relative; top: -18px; }
.ms { font-size: 20px; font-weight: 600; color: var(--tone); }
.ms small { font-family: var(--font-ui); font-size: 11px; margin-left: 2px; color: var(--text-3); font-weight: 500; }
.line { height: 4px; width: 100%; border-radius: 2px; margin: 5px 0; background: var(--tone); }
.to { font-size: 11px; color: var(--text-3); }
.good { --tone: var(--ok); }
.mid { --tone: var(--warn); }
.bad { --tone: var(--alert); }
.na { --tone: var(--line); }
.total { display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap; font-size: 13px; padding: 12px 14px; background: var(--surface-2); border-radius: 10px; border: 1px solid var(--line); }
.total b { font-size: 18px; font-weight: 600; }
.total b small { font-family: var(--font-ui); font-size: 12px; color: var(--text-3); margin-left: 2px; }
</style>
