<script setup lang="ts">
import { computed } from 'vue'
import { NInput, NAlert, NFormItem } from 'naive-ui'
import CopyText from './CopyText.vue'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ nodeKey: string; nodeName?: string }>()
const app = useAppStore()
const cmd = computed(
  () => `bash <(curl -fsSL ${app.installScript}) ${app.effectiveControllerAddr || '<控制端地址>'} ${props.nodeKey}`,
)
const upgradeCmd = computed(() => `bash <(curl -fsSL ${app.installScript}) upgrade`)
</script>

<template>
  <div class="guide">
    <NAlert type="info" :bordered="false" style="margin-bottom: 16px">
      在{{ nodeName ? `「${nodeName}」所在的` : '' }}服务器上以 root 身份执行下方命令，agent 会注册为 systemd 服务并自动上报 IP。
    </NAlert>
    <NFormItem label="控制端地址（host:port 或 https 地址，留空使用默认值）" :show-feedback="false" style="margin-bottom: 14px">
      <NInput v-model:value="app.controllerAddr" :placeholder="app.defaultControllerAddr" clearable />
    </NFormItem>
    <div class="label">节点密钥</div>
    <CopyText :text="nodeKey" block />
    <div class="label">一键安装命令</div>
    <CopyText :text="cmd" block />
    <div class="label">升级命令（已安装的节点，保留现有启动参数；在已安装节点上重复执行安装命令也会升级）</div>
    <CopyText :text="upgradeCmd" block />
    <div class="hint">默认安装最新 release，可追加 <code>--version vX.Y.Z</code> 指定版本；升级后 15 秒内启动失败会自动回滚，也可执行 <code>… rollback</code> 手动回滚。</div>
    <details class="adv">
      <summary>自定义安装脚本地址</summary>
      <NInput v-model:value="app.installScript" size="small" style="margin-top: 8px" />
    </details>
  </div>
</template>

<style scoped>
.label { font-size: 12.5px; color: var(--text-3); margin: 14px 0 6px; }
.hint { font-size: 12px; color: var(--text-3); margin-top: 6px; line-height: 1.6; }
.adv { margin-top: 14px; font-size: 12.5px; color: var(--text-3); }
.adv summary { cursor: pointer; }
</style>
