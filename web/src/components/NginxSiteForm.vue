<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NFormItem, NInput, NModal, NSelect, NSpace } from 'naive-ui'
import type { NginxFile } from '@/api/types'

const props = defineProps<{ domains: string[]; targets: string[]; files: NginxFile[]; preferred: string }>()
const emit = defineEmits<{ close: []; create: [name: string, content: string] }>()
const domain = ref(props.domains.find((d) => d === props.preferred) || props.domains[0] || '')
const host = ref('')
const target = ref<string | null>(null)
const proto = ref('http')
const options = (values: string[]) => values.map((value) => ({ value, label: value }))
const fqdn = computed(() => host.value.trim().toLowerCase() + '.' + domain.value)
const name = computed(() => 'zz-' + fqdn.value + '.conf')
const issue = computed(() => {
  if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(host.value.trim().toLowerCase())) return '请填写一级子域名'
  if (name.value.length > 128) return '生成的配置文件名过长'
  if (props.files.some((f) => f.name === name.value || f.hosts.includes(fqdn.value))) return '站点或文件已存在，请直接编辑原文件'
  if (!target.value || !/^[a-z0-9][a-z0-9.-]*:\d{1,5}$/.test(target.value)) return '请选择授权上游，或填写允许范围内的主机和端口'
  const wildcard = target.value.replace(/^[^.]+\./, '*.')
  if (!props.targets.includes(target.value) && !props.targets.includes(wildcard)) return '该上游不在允许范围内'
  return ''
})

function create() {
  if (issue.value) return
  const lines = [
    'server {',
    '    listen 443 ssl;',
    '    http2 on;',
    '    server_name ' + fqdn.value + ';',
    '',
    '    location / {',
    '        include /etc/nginx/conf.d/proxy_headers.inc;',
    ...(proto.value === 'https' ? [
      '        proxy_ssl_server_name on;',
      '        proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;',
      '        proxy_ssl_verify on;',
    ] : []),
    '        proxy_pass ' + proto.value + '://' + target.value + ';',
    '    }',
    '}', '',
  ]
  emit('create', name.value, lines.join('\n'))
}
</script>

<template>
  <NModal show preset="card" title="新建 HTTPS 站点" style="width: 540px; max-width: 94vw" @update:show="emit('close')">
    <NFormItem label="站点域名">
      <div class="pair">
        <NInput v-model:value="host" placeholder="例如 files" :maxlength="63" autofocus />
        <NSelect v-model:value="domain" :options="domains.map((d) => ({ value: d, label: '.' + d }))" />
      </div>
    </NFormItem>
    <NFormItem label="上游服务" :show-feedback="false">
      <div class="pair target">
        <NSelect v-model:value="proto" :options="options(['http', 'https'])" />
        <NSelect v-model:value="target" filterable tag clearable :options="options(targets)" placeholder="选择或输入主机:端口" />
      </div>
    </NFormItem>
    <p class="text-2">复用入口的泛域名证书，默认转发所有路径。生成后可在编辑器里添加路径限制。DNS 记录需在域名管理中单独配置。</p>
    <div class="mono" style="overflow-wrap: anywhere">{{ issue || name }}</div>
    <template #footer>
      <NSpace justify="end">
        <NButton @click="emit('close')">取消</NButton>
        <NButton type="primary" :disabled="!!issue" @click="create">生成草稿</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.pair { width: 100%; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 8px; }
.target { grid-template-columns: 96px minmax(0, 1fr); }
</style>
