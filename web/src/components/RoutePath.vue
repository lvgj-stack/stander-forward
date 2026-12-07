<script setup lang="ts">
import { NIcon, NTooltip } from 'naive-ui'
import { ArrowNarrowRight } from '@vicons/tabler'

/** 可视化一条转发链路：入口节点:端口 → (隧道) → 目标 */
defineProps<{
  entry: string
  entryAddr?: string
  port?: number
  chain?: string
  chainProto?: string
  target?: string
}>()
</script>

<template>
  <div class="path">
    <NTooltip :disabled="!entryAddr">
      <template #trigger>
        <span class="hop entry"><b>{{ entry }}</b><i v-if="port" class="mono">:{{ port }}</i></span>
      </template>
      {{ entryAddr }}:{{ port }}
    </NTooltip>
    <NIcon :component="ArrowNarrowRight" class="arrow" />
    <template v-if="chain">
      <span class="hop chain">
        <em v-if="chainProto" :class="chainProto.toLowerCase()">{{ chainProto }}</em>{{ chain }}
      </span>
      <NIcon :component="ArrowNarrowRight" class="arrow" />
    </template>
    <span class="hop target mono">{{ target || '—' }}</span>
  </div>
</template>

<style scoped>
.path { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; font-size: 12.5px; }
.hop { display: inline-flex; align-items: center; gap: 4px; padding: 3px 8px; border-radius: 7px; border: 1px solid var(--line); background: var(--surface-2); white-space: nowrap; }
.hop b { font-weight: 600; }
.hop i { font-style: normal; color: #6366f1; }
.chain em { font-style: normal; font-size: 10.5px; font-weight: 700; padding: 0 5px; border-radius: 4px; background: rgba(99, 102, 241, 0.14); color: #6366f1; }
.chain em.tcp { background: rgba(6, 182, 212, 0.14); color: #0891b2; }
.target { color: var(--text-2); }
.arrow { color: var(--text-3); }
</style>
