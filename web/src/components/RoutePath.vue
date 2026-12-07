<script setup lang="ts">
import { computed } from 'vue'
import { NTooltip } from 'naive-ui'

/** 迷你线路：入口站:端口 ━━ 隧道换乘站 ━━ 目标站；线路颜色表示协议 */
const props = defineProps<{
  entry: string
  entryAddr?: string
  port?: number
  chain?: string
  chainProto?: string
  target?: string
}>()
const cls = computed(() => (!props.chain ? 'direct' : (props.chainProto || '').toUpperCase() === 'TCP' ? 'tcp' : 'tls'))
</script>

<template>
  <div class="path" :class="cls">
    <NTooltip :disabled="!entryAddr">
      <template #trigger>
        <span class="hop"><span class="stn entry" /><b>{{ entry }}</b><i v-if="port" class="mono">:{{ port }}</i></span>
      </template>
      {{ entryAddr }}:{{ port }}
    </NTooltip>
    <span v-if="chain" class="hop"><span class="seg" /><span class="stn via"><em>{{ chainProto }}</em></span>{{ chain }}</span>
    <span class="hop target"><span class="seg" /><span class="stn end" /><span class="mono">{{ target || '—' }}</span></span>
  </div>
</template>

<style scoped>
.path { --c: var(--line-direct); display: flex; align-items: center; flex-wrap: wrap; row-gap: 6px; font-size: 12.5px; }
.path.tls { --c: var(--line-tls); }
.path.tcp { --c: var(--line-tcp); }
.hop { display: inline-flex; align-items: center; gap: 6px; white-space: nowrap; }
.hop b { font-weight: 600; }
.hop i { font-style: normal; color: var(--signal-text); font-weight: 600; }
.seg { width: 26px; height: 3px; border-radius: 2px; background: var(--c); margin: 0 2px 0 8px; flex-shrink: 0; }
.stn { display: inline-grid; place-items: center; flex-shrink: 0; }
.stn.entry { width: 10px; height: 10px; border-radius: 50%; background: var(--signal); box-shadow: 0 0 0 3px var(--signal-soft); }
.stn.via { height: 16px; padding: 0 6px; border-radius: 8px; border: 2px solid var(--c); background: var(--surface); }
.stn.via em { font-style: normal; font-family: var(--font-display); font-size: 9px; font-weight: 700; color: var(--c); line-height: 1; }
.stn.end { width: 10px; height: 10px; border-radius: 50%; border: 2px solid var(--text-2); background: var(--surface); }
.target { color: var(--text-2); }
</style>
