<script lang="ts">
export const recordTypes = ['A', 'AAAA', 'CNAME', 'MX', 'TXT']
</script>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  NButton, NCheckbox, NFormItem, NInput, NInputNumber, NModal, NSelect, NSpace, NSwitch, useMessage,
} from 'naive-ui'
import { domainApi, nodeApi } from '@/api'
import type { Domain, DNSRecord, DNSRecordInput, StanderNode } from '@/api/types'

const props = defineProps<{ domain: Domain; record?: DNSRecord; host: string }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const message = useMessage()
const saving = ref(false)
const typeOptions = recordTypes.map((value) => ({ label: value, value }))
const placeholders: Record<string, string> = {
  A: 'IPv4 地址，例如 192.0.2.10',
  AAAA: 'IPv6 地址，例如 2001:db8::10',
  CNAME: '目标域名，例如 edge.example.com',
  MX: '邮件服务器，例如 mail.example.com',
  TXT: '文本，例如站点验证值',
}
const form = reactive({
  type: props.record?.type ?? 'A',
  host: props.host,
  content: props.record?.content ?? '',
  proxied: props.record?.proxied ?? false,
  auto: !props.record || props.record.ttl === 1,
  ttl: (props.record && props.record.ttl > 1 ? props.record.ttl : 300) as number | null,
  priority: (props.record?.priority ?? 10) as number | null,
})

const fullName = computed(() => {
  const host = form.host.trim()
  return host === '@' ? props.domain.name : `${host}.${props.domain.name}`
})
const isAddress = computed(() => form.type === 'A' || form.type === 'AAAA')
const canProxy = computed(() => isAddress.value || form.type === 'CNAME')
const automatic = computed(() => form.auto || form.proxied)
const valid = computed(() => form.host.trim() && form.content.trim()
  && (automatic.value || (form.ttl != null && form.ttl >= 60 && form.ttl <= 86400))
  && (form.type !== 'MX' || form.priority != null))

const nodes = ref<StanderNode[]>([])
const nodeOptions = computed(() => {
  const ipv6 = form.type === 'AAAA'
  return nodes.value.flatMap((n) => {
    const fallback = n.ip && n.ip.includes(':') === ipv6 ? n.ip : ''
    const address = (ipv6 ? n.ipv6 : n.ipv4) || fallback
    return address ? [{ label: `${n.nodeName || '#' + n.id} · ${address}`, value: n.id, address }] : []
  })
})
function fillNode(id: number) {
  const node = nodeOptions.value.find((item) => item.value === id)
  if (node) form.content = node.address
}

onMounted(async () => {
  if (!isAddress.value) return
  try {
    nodes.value = (await nodeApi.list({ PageNo: -1, nodeType: 'inbound' })).pageData ?? []
  } catch (e: any) {
    message.warning(`入口节点加载失败，可手动填写地址。 ${e.message}`)
  }
})

async function save() {
  if (!valid.value || saving.value) return
  const body: DNSRecordInput = {
    DomainId: props.domain.id,
    Host: form.host.trim(),
    Type: form.type,
    Content: form.content,
    TTL: automatic.value ? 1 : form.ttl!,
    Priority: form.type === 'MX' ? form.priority! : undefined,
    Proxied: form.proxied,
  }
  saving.value = true
  try {
    if (props.record) await domainApi.editRecord({ ...body, RecordId: props.record.id })
    else await domainApi.addRecord(body)
    message.success('已提交到 Cloudflare')
    emit('saved')
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal show preset="card" :title="record ? '编辑解析记录' : '添加解析记录'" style="width: 540px; max-width: 94vw"
    :closable="!saving" :mask-closable="!saving" :close-on-esc="!saving" @update:show="emit('close')">
    <div class="pair">
      <NFormItem label="类型">
        <NSelect v-model:value="form.type" :options="typeOptions" :disabled="!!record"
          @update:value="form.content = ''; form.proxied = false" />
      </NFormItem>
      <NFormItem label="主机记录">
        <NInput v-model:value="form.host" placeholder="@、* 或 www" :maxlength="253" />
      </NFormItem>
    </div>
    <div class="preview mono">{{ form.host.trim() ? fullName : '@ 表示根域名' }}</div>
    <NFormItem label="记录值">
      <div class="field">
        <NInput v-model:value="form.content" :placeholder="placeholders[form.type]" />
        <NSelect v-if="isAddress && nodeOptions.length" :value="null" filterable :options="nodeOptions"
          placeholder="从入口节点填入当前地址" @update:value="fillNode" />
      </div>
    </NFormItem>
    <NFormItem v-if="form.type === 'MX'" label="优先级">
      <NInputNumber v-model:value="form.priority" :min="0" :max="65535" :precision="0" />
    </NFormItem>
    <NFormItem label="TTL（秒）">
      <NSpace align="center">
        <NCheckbox v-model:checked="form.auto" :disabled="form.proxied">自动</NCheckbox>
        <NInputNumber v-if="!automatic" v-model:value="form.ttl" :min="60" :max="86400" :precision="0" placeholder="60–86400" />
      </NSpace>
    </NFormItem>
    <NFormItem v-if="canProxy" label="Cloudflare 代理" :show-feedback="false">
      <NSpace align="center">
        <NSwitch v-model:value="form.proxied" @update:value="(on: boolean) => { if (on) form.auto = true }" />
        <span class="text-2">{{ form.proxied ? '已代理，适用于 HTTP / HTTPS' : '仅 DNS，适用于 TCP / UDP 端口转发' }}</span>
      </NSpace>
    </NFormItem>
    <template #footer>
      <NSpace justify="end">
        <NButton :disabled="saving" @click="emit('close')">取消</NButton>
        <NButton type="primary" :loading="saving" :disabled="!valid" @click="save">保存到 Cloudflare</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.pair { display: grid; grid-template-columns: 110px minmax(0, 1fr); gap: 12px; }
.preview { color: var(--text-2); margin: -15px 0 18px 122px; overflow-wrap: anywhere; }
.field { width: 100%; display: grid; grid-template-columns: minmax(0, 1fr); gap: 8px; }
</style>
