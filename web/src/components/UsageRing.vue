<script setup lang="ts">
import { computed } from 'vue'
const props = defineProps<{ used: number; total: number; size?: number }>()
const pct = computed(() => (props.total > 0 ? Math.min(props.used / props.total, 1) : 0))
const r = 52
const c = 2 * Math.PI * r
const tone = computed(() => (pct.value >= 0.9 ? '#EF4444' : pct.value >= 0.7 ? '#F59E0B' : 'url(#ring)'))
</script>
<template>
  <div class="ring" :style="{ width: (size || 140) + 'px', height: (size || 140) + 'px' }">
    <svg viewBox="0 0 120 120">
      <defs>
        <linearGradient id="ring" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stop-color="#22d3ee" /><stop offset="1" stop-color="#6366f1" />
        </linearGradient>
      </defs>
      <circle cx="60" cy="60" :r="r" class="track" />
      <circle cx="60" cy="60" :r="r" class="bar" :stroke="tone" :stroke-dasharray="`${c * pct} ${c}`" />
    </svg>
    <div class="center">
      <div class="pct">{{ Math.round(pct * 100) }}<small>%</small></div>
      <div class="lbl">已用</div>
    </div>
  </div>
</template>
<style scoped>
.ring { position: relative; flex-shrink: 0; }
svg { width: 100%; height: 100%; transform: rotate(-90deg); }
.track { fill: none; stroke: var(--line); stroke-width: 10; }
.bar { fill: none; stroke-width: 10; stroke-linecap: round; transition: stroke-dasharray 0.8s ease; }
.center { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; }
.pct { font-size: 28px; font-weight: 700; font-variant-numeric: tabular-nums; }
.pct small { font-size: 14px; color: var(--text-3); margin-left: 1px; }
.lbl { font-size: 12px; color: var(--text-3); }
</style>
