<script setup lang="ts">
import { NIcon, NTooltip, useMessage } from 'naive-ui'
import { Copy } from '@vicons/tabler'
import { copyText } from '@/utils/format'

const props = defineProps<{ text: string; display?: string; block?: boolean }>()
const message = useMessage()
async function copy() {
  if (await copyText(props.text)) message.success('已复制')
  else message.error('复制失败，请手动复制')
}
</script>

<template>
  <span class="copy" :class="{ block }">
    <span class="mono txt">{{ display ?? text }}</span>
    <NTooltip>
      <template #trigger>
        <button class="btn" type="button" @click.stop="copy"><NIcon :component="Copy" :size="14" /></button>
      </template>
      复制
    </NTooltip>
  </span>
</template>

<style scoped>
.copy { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; }
.copy.block { display: flex; justify-content: space-between; background: var(--surface-2); border: 1px solid var(--line); border-radius: 10px; padding: 10px 12px; }
.txt { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.copy.block .txt { white-space: pre-wrap; word-break: break-all; }
.btn { border: none; background: transparent; color: var(--text-3); cursor: pointer; padding: 2px; border-radius: 6px; display: inline-grid; place-items: center; }
.btn:hover { color: #6366f1; background: color-mix(in srgb, #6366f1 10%, transparent); }
</style>
