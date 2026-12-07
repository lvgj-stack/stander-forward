<script setup lang="ts">
import { computed } from 'vue'
import { NInput, NAlert, NFormItem } from 'naive-ui'
import CopyText from './CopyText.vue'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ nodeKey: string; nodeName?: string }>()
const app = useAppStore()
const cmd = computed(
  () => `bash <(curl -fsSL ${app.installScript}) ${app.controllerAddr || '<控制端地址:端口>'} ${props.nodeKey}`,
)
</script>

<template>
  <div class="guide">
    <NAlert type="info" :bordered="false" style="margin-bottom: 16px">
      在{{ nodeName ? `「${nodeName}」所在的` : '' }}服务器上以 root 身份执行下方命令，agent 会注册为 systemd 服务并自动上报 IP。
    </NAlert>
    <NFormItem label="控制端地址（stander 控制面 host:port）" :show-feedback="false" style="margin-bottom: 14px">
      <NInput v-model:value="app.controllerAddr" placeholder="例如 1.2.3.4:8123" />
    </NFormItem>
    <div class="label">节点密钥</div>
    <CopyText :text="nodeKey" block />
    <div class="label">一键安装命令</div>
    <CopyText :text="cmd" block />
    <details class="adv">
      <summary>自定义安装脚本地址</summary>
      <NInput v-model:value="app.installScript" size="small" style="margin-top: 8px" />
    </details>
  </div>
</template>

<style scoped>
.label { font-size: 12.5px; color: var(--text-3); margin: 14px 0 6px; }
.adv { margin-top: 14px; font-size: 12.5px; color: var(--text-3); }
.adv summary { cursor: pointer; }
</style>
