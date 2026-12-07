<script setup lang="ts">
import type { TestRuleResult } from '@/api/types'
defineProps<{ result: TestRuleResult; entry: string }>()
const tone = (ms?: number) => (ms === undefined || ms === null ? 'na' : ms < 60 ? 'good' : ms < 150 ? 'mid' : 'bad')
</script>

<template>
  <div class="ping">
    <div class="hop">
      <div class="dot" />
      <div class="name">{{ result.inboundName || entry }}</div>
      <div class="sub muted">入口节点</div>
    </div>
    <template v-if="result.inboundTo">
      <div class="seg" :class="tone(result.inboundPing)">
        <div class="ms">{{ result.inboundPing ?? '—' }}<small>ms</small></div>
        <div class="line" />
        <div class="to mono">{{ result.inboundTo }}</div>
      </div>
      <div class="hop">
        <div class="dot" />
        <div class="name">{{ result.outboundName }}</div>
        <div class="sub muted">隧道出口</div>
      </div>
    </template>
    <div class="seg" :class="tone(result.outboundPing)">
      <div class="ms">{{ result.outboundPing ?? '—' }}<small>ms</small></div>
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
    端到端估算：<b>{{ (result.inboundPing || 0) + (result.outboundPing || 0) }} ms</b>
    <span class="muted">（TCP 握手耗时，分段相加）</span>
  </div>
</template>

<style scoped>
.ping { display: flex; align-items: flex-start; gap: 0; padding: 18px 4px 8px; overflow-x: auto; }
.hop { display: flex; flex-direction: column; align-items: center; min-width: 92px; text-align: center; }
.dot { width: 14px; height: 14px; border-radius: 50%; background: var(--surface); border: 3px solid #6366f1; margin-bottom: 8px; }
.dot.target { border-color: #10b981; }
.name { font-weight: 600; font-size: 13px; }
.sub { font-size: 11.5px; max-width: 140px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.seg { flex: 1; min-width: 120px; display: flex; flex-direction: column; align-items: center; position: relative; top: -14px; }
.ms { font-size: 18px; font-weight: 700; font-variant-numeric: tabular-nums; }
.ms small { font-size: 11px; margin-left: 2px; color: var(--text-3); font-weight: 500; }
.line { height: 3px; width: 100%; border-radius: 2px; margin: 4px 0; background: var(--tone); }
.to { font-size: 11px; color: var(--text-3); }
.good { --tone: #10b981; } .good .ms { color: #10b981; }
.mid { --tone: #f59e0b; } .mid .ms { color: #f59e0b; }
.bad { --tone: #ef4444; } .bad .ms { color: #ef4444; }
.na { --tone: var(--line); }
.total { font-size: 13px; padding: 12px 14px; background: var(--surface-2); border-radius: 10px; border: 1px solid var(--line); }
</style>
