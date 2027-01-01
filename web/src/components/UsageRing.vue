<script setup lang="ts">
import { computed } from 'vue'
const props = defineProps<{ used: number; total: number; size?: number }>()
const pct = computed(() => (props.total > 0 ? Math.min(props.used / props.total, 1) : 0))
const r = 52
const c = 2 * Math.PI * r
// 用量越高越接近告警色
const tone = computed(() => (pct.value >= 0.9 ? 'var(--alert)' : pct.value >= 0.7 ? 'var(--warn)' : 'var(--text-1)'))
</script>
<template>
  <div class="ring" :style="{ width: (size || 140) + 'px', height: (size || 140) + 'px' }" role="img" :aria-label="`已用 ${Math.round(pct * 100)}%`">
    <svg viewBox="0 0 120 120">
      <circle cx="60" cy="60" :r="r" class="track" />
      <circle cx="60" cy="60" :r="r" class="ticks" />
      <circle cx="60" cy="60" :r="r" class="bar" :style="{ stroke: tone }" :stroke-dasharray="`${c * pct} ${c}`" />
    </svg>
    <div class="center">
      <div class="pct num">{{ Math.round(pct * 100) }}<small>%</small></div>
      <div class="lbl">已用</div>
    </div>
  </div>
</template>
<style scoped>
.ring { position: relative; flex-shrink: 0; }
svg { width: 100%; height: 100%; transform: rotate(-90deg); }
.track { fill: none; stroke: var(--surface-2); stroke-width: 10; }
.ticks { fill: none; stroke: var(--line); stroke-width: 10; stroke-dasharray: 1 7.17; }
.bar { fill: none; stroke-width: 10; stroke-linecap: round; transition: stroke-dasharray 0.8s ease; }
.center { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; }
.pct { font-size: 27px; font-weight: 600; }
.pct small { font-size: 13px; color: var(--text-3); margin-left: 1px; }
.lbl { font-size: 12px; color: var(--text-3); }
</style>
