<script setup lang="ts">
import { computed } from 'vue'
import { NInput, NAlert, NFormItem, NCheckbox } from 'naive-ui'
import CopyText from './CopyText.vue'
import { useAppStore } from '@/stores/app'
import { buildInstallArgs } from '@/utils/install'

const props = defineProps<{ nodeKey: string; nodeName?: string }>()
const app = useAppStore()
const args = computed(() => buildInstallArgs(app.installOpts))
const tail = (a: string[]) => (a.length ? ` ${a.join(' ')}` : '')
const cmd = computed(
  () => `bash <(curl -fsSL ${app.installScript}) ${app.effectiveControllerAddr || '<控制端地址>'} ${props.nodeKey}${tail(args.value.install)}`,
)
const upgradeCmd = computed(() => `bash <(curl -fsSL ${app.installScript}) upgrade${tail(args.value.upgrade)}`)
</script>

<template>
  <div class="guide">
    <NAlert type="info" :bordered="false" style="margin-bottom: 16px">
      在{{ nodeName ? `「${nodeName}」所在的` : '' }}服务器上以 root 身份执行下方命令，agent 会注册为 systemd 服务并自动上报 IP。
    </NAlert>
    <NFormItem label="控制端地址（host:port 或 https 地址，留空使用默认值）" :show-feedback="false" style="margin-bottom: 14px">
      <NInput v-model:value="app.controllerAddr" :placeholder="app.defaultControllerAddr" clearable />
    </NFormItem>
    <div class="label">安装参数</div>
    <div class="opts">
      <NCheckbox v-model:checked="app.installOpts.gost">内置 gost（--enable-gost）</NCheckbox>
      <NCheckbox v-model:checked="app.installOpts.preferIpv6">优先 IPv6（--prefer-ipv6）</NCheckbox>
      <NCheckbox v-model:checked="app.installOpts.disableUdp">关闭 UDP（--enable-udp=false）</NCheckbox>
      <NCheckbox v-model:checked="app.installOpts.tuneNet">网络调优：BBR + TCP 窗口（--tune-net）</NCheckbox>
      <NCheckbox v-model:checked="app.installOpts.noLog">关闭日志（--no-log）</NCheckbox>
    </div>
    <div v-if="app.installOpts.noLog" class="hint">agent 的错误日志也会被丢弃。要恢复日志，请取消勾选并重新执行安装命令。</div>
    <div class="opt-row">
      <NInput v-model:value="app.installOpts.version" size="small" placeholder="版本，留空安装最新 release，如 v1.2.0" clearable />
      <NInput v-model:value="app.installOpts.extra" size="small" placeholder="其他 agent 参数，如 --listen-ip 0.0.0.0" clearable />
    </div>
    <div v-for="e in args.errors" :key="e" class="err">{{ e }}</div>
    <div class="label">节点密钥</div>
    <CopyText :text="nodeKey" block />
    <div class="label">一键安装命令</div>
    <CopyText :text="cmd" block />
    <div class="label">升级命令（已安装的节点，保留现有启动参数；要修改参数请重新执行安装命令，会覆盖安装）</div>
    <CopyText :text="upgradeCmd" block />
    <div class="hint">升级后 15 秒内启动失败会自动回滚，也可执行 <code>… rollback</code> 手动回滚。</div>
    <details class="adv">
      <summary>自定义安装脚本地址</summary>
      <NInput v-model:value="app.installScript" size="small" style="margin-top: 8px" />
    </details>
  </div>
</template>

<style scoped>
.label { font-size: 12.5px; color: var(--text-3); margin: 14px 0 6px; }
.hint { font-size: 12px; color: var(--text-3); margin-top: 6px; line-height: 1.6; }
.opts { display: flex; flex-wrap: wrap; gap: 6px 18px; }
.opt-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr); gap: 8px; margin-top: 10px; }
@media (max-width: 560px) { .opt-row { grid-template-columns: 1fr; } }
.err { font-size: 12px; color: var(--alert); margin-top: 6px; }
.adv { margin-top: 14px; font-size: 12.5px; color: var(--text-3); }
.adv summary { cursor: pointer; }
</style>
