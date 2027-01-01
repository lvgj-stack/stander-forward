<script setup lang="ts">
import { computed } from 'vue'
import { NTooltip } from 'naive-ui'

/**
 * 迷你线路：入口站:端口 ━━ 隧道换乘站 ━━ 目标站；线路颜色表示协议。
 * 默认单行，放不下时截断目标地址；wrap 时允许折行（表单预览里用）；stacked 时上下三站（表格里用）。
 */
const props = defineProps<{
  entry: string
  entryAddr?: string
  port?: number
  chain?: string
  chainProto?: string
  target?: string
  wrap?: boolean
  stacked?: boolean
}>()
const cls = computed(() => (!props.chain ? 'direct' : (props.chainProto || '').toUpperCase() === 'TCP' ? 'tcp' : 'tls'))
</script>

<template>
  <div v-if="stacked" class="path stacked" :class="cls">
    <div class="row">
      <span class="stn entry" />
      <NTooltip :disabled="!entryAddr">
        <template #trigger><b class="clip">{{ entry }}</b></template>
        {{ entryAddr }}:{{ port }}
      </NTooltip>
      <i v-if="port" class="mono">:{{ port }}</i>
    </div>
    <div class="row mid">
      <span class="rail" />
      <template v-if="chain">
        <span v-if="chainProto" class="proto-chip" :class="cls">{{ chainProto }}</span>
        <span class="clip" :title="chain">{{ chain }}</span>
      </template>
      <span v-else class="muted">直连</span>
    </div>
    <div class="row target">
      <span class="stn end" />
      <span class="mono clip" :title="target">{{ target || '—' }}</span>
    </div>
  </div>
  <div v-else class="path" :class="[cls, { wrap }]">
    <NTooltip :disabled="!entryAddr">
      <template #trigger>
        <span class="hop"><span class="stn entry" /><b>{{ entry }}</b><i v-if="port" class="mono">:{{ port }}</i></span>
      </template>
      {{ entryAddr }}:{{ port }}
    </NTooltip>
    <span v-if="chain" class="hop via-hop"><span class="seg" /><span class="stn via"><em>{{ chainProto }}</em></span><span class="clip" :title="chain">{{ chain }}</span></span>
    <span class="hop target"><span class="seg" /><span class="stn end" /><span class="mono clip" :title="target">{{ target || '—' }}</span></span>
  </div>
</template>

<style scoped>
.path { --c: var(--line-direct); display: flex; align-items: center; flex-wrap: nowrap; min-width: 0; font-size: 12.5px; }
.path.wrap { flex-wrap: wrap; row-gap: 6px; }
.path.tls { --c: var(--line-tls); }
.path.tcp { --c: var(--line-tcp); }
.hop { display: inline-flex; align-items: center; gap: 6px; white-space: nowrap; }
.hop b { font-weight: 600; }
.hop i { font-style: normal; color: var(--signal-text); font-weight: 600; }
.seg { width: 26px; height: 3px; border-radius: 2px; background: var(--c); margin: 0 2px 0 8px; flex-shrink: 0; }
.stn { display: inline-grid; place-items: center; flex-shrink: 0; }
.stn.entry { width: 10px; height: 10px; border-radius: 50%; background: var(--text-1); box-shadow: 0 0 0 3px var(--signal-soft); }
.stn.via { height: 16px; padding: 0 6px; border-radius: 8px; border: 2px solid var(--c); background: var(--surface); }
.stn.via em { font-style: normal; font-family: var(--font-display); font-size: 9px; font-weight: 700; color: var(--c); line-height: 1; }
.stn.end { width: 10px; height: 10px; border-radius: 50%; border: 2px solid var(--text-2); background: var(--surface); }
.target { color: var(--text-2); }
/* 单行时：只有目标地址随列宽收缩，隧道名过长单独截断（悬停看全称） */
.path:not(.wrap) .hop { flex-shrink: 0; }
.path:not(.wrap) .target { flex-shrink: 1; min-width: 0; }
.path:not(.wrap) .clip { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.path:not(.wrap) .via-hop .clip { max-width: 140px; }
/* 三站竖排：标记列固定 10px，长名称各自截断，不撑宽表格 */
.path.stacked { flex-direction: column; align-items: stretch; }
.stacked .row { display: flex; align-items: center; gap: 8px; min-width: 0; height: 20px; white-space: nowrap; }
.stacked .rail { width: 3px; height: 20px; margin: 0 3.5px; border-radius: 2px; background: var(--c); flex: none; }
.stacked .row b { font-weight: 600; }
.stacked .row i { font-style: normal; color: var(--signal-text); font-weight: 600; flex: none; }
.stacked .clip { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.stacked .mid { color: var(--text-2); }
</style>
