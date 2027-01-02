<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NFormItem, NInput, NModal, NRadioButton, NRadioGroup, NSelect, NSpace } from 'naive-ui'
import type { EdgeTLSMode, NginxFile, ProxyPreset } from '@/api/types'

const props = defineProps<{
  domains: string[]
  targets: string[]
  files: NginxFile[]
  preferred: string
  tlsMode?: EdgeTLSMode
}>()
const emit = defineEmits<{ close: []; create: [name: string, content: string] }>()
const domain = ref(props.domains.find((d) => d === props.preferred) || props.domains[0] || '')
const host = ref('')
const target = ref<string | null>(null)
const proto = ref('http')
const preset = ref<ProxyPreset>('standard')
const options = (values: string[]) => values.map((value) => ({ value, label: value }))
const fqdn = computed(() => host.value.trim().toLowerCase() + '.' + domain.value)
const name = computed(() => 'zz-' + fqdn.value + '.conf')
const issue = computed(() => {
  if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(host.value.trim().toLowerCase())) return '请填写一级子域名'
  if (name.value.length > 128) return '生成的配置文件名过长'
  if (props.files.some((f) => f.name === name.value || f.hosts.includes(fqdn.value))) return '站点或文件已存在，请直接编辑原文件'
  if (!target.value || !/^([a-z0-9][a-z0-9.-]*|\[[0-9a-fA-F:]+\]):\d{1,5}$/.test(target.value)) return '请选择授权上游，或填写允许范围内的主机和端口'
  const wildcard = target.value.replace(/^[^.]+\./, '*.')
  if (!props.targets.includes(target.value) && !props.targets.includes(wildcard)) return '该上游不在允许范围内'
  return ''
})

function create() {
  if (issue.value) return
  const lines: string[] = []
  if (props.tlsMode === 'acme') {
    lines.push(
      'server {',
      '    listen 80;',
      '    server_name ' + fqdn.value + ';',
      '',
      '    location ^~ /.well-known/acme-challenge/ {',
      '        root /var/www/acme-challenge;',
      '        default_type "text/plain";',
      '    }',
      '',
      '    location / {',
      '        return 308 https://$host$request_uri;',
      '    }',
      '}',
      '',
    )
  }
  lines.push(
    'server {',
    '    listen 443 ssl;',
    '    http2 on;',
    '    server_name ' + fqdn.value + ';',
  )
  if (props.tlsMode === 'acme') {
    lines.push(
      '    ssl_certificate /etc/nginx/ssl/' + fqdn.value + '.pem;',
      '    ssl_certificate_key /etc/nginx/ssl/' + fqdn.value + '.key;',
      '    ssl_protocols TLSv1.2 TLSv1.3;',
    )
  }
  if (preset.value === 'stream' || preset.value === 'ai-gateway') {
    if (preset.value === 'ai-gateway') {
      lines.push(
        '    access_log off;',
        '    error_log /dev/null crit;',
        '    add_header Referrer-Policy no-referrer always;',
        '    add_header Strict-Transport-Security "max-age=31536000" always;',
      )
    }
    lines.push(
      '    client_max_body_size 128m;',
      '    proxy_buffering off;',
      '    proxy_request_buffering off;',
      '    proxy_read_timeout 1h;',
      '    proxy_send_timeout 1h;',
    )
  }
  const tlsLines = proto.value === 'https'
    ? [
        '        proxy_ssl_server_name on;',
        '        proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;',
        '        proxy_ssl_verify on;',
      ]
    : []
  if (preset.value === 'ai-gateway') {
    lines.push(
      '',
      '    location ~ ^/v1(beta)?(/|$) {',
      '        include /etc/nginx/conf.d/proxy_headers.inc;',
      '        proxy_set_header Cookie "";',
      ...tlsLines,
      '        proxy_pass ' + proto.value + '://' + target.value + ';',
      '    }',
      '',
      '    location / {',
      '        include /etc/nginx/conf.d/proxy_headers.inc;',
      '        proxy_cookie_flags ~ secure httponly samesite=lax;',
      ...tlsLines,
      '        proxy_pass ' + proto.value + '://' + target.value + ';',
      '    }',
    )
  } else {
    lines.push(
      '',
      '    location / {',
      '        include /etc/nginx/conf.d/proxy_headers.inc;',
      ...tlsLines,
      '        proxy_pass ' + proto.value + '://' + target.value + ';',
      '    }',
    )
  }
  lines.push('}', '')
  emit('create', name.value, lines.join('\n'))
}
</script>

<template>
  <NModal show preset="card" title="新建 HTTPS 站点" style="width: 560px; max-width: 94vw" @update:show="emit('close')">
    <NFormItem label="站点域名">
      <div class="pair">
        <NInput v-model:value="host" placeholder="例如 files" :maxlength="63" autofocus />
        <NSelect v-model:value="domain" :options="domains.map((d) => ({ value: d, label: '.' + d }))" />
      </div>
    </NFormItem>
    <NFormItem label="上游服务">
      <div class="pair target">
        <NSelect v-model:value="proto" :options="options(['http', 'https'])" />
        <NSelect v-model:value="target" filterable tag clearable :options="options(targets)" placeholder="选择或输入主机:端口" />
      </div>
    </NFormItem>
    <NFormItem label="反代预设" :show-feedback="false">
      <NRadioGroup v-model:value="preset" size="small">
        <NRadioButton value="standard">标准 Web</NRadioButton>
        <NRadioButton value="stream">流式 / 长连接</NRadioButton>
        <NRadioButton value="ai-gateway">AI 网关（Magpie）</NRadioButton>
      </NRadioGroup>
    </NFormItem>
    <p class="text-2">
      {{ tlsMode === 'acme'
        ? '当前为 ACME 边缘：发布前请确保 DNS 已指向该节点，发布时将自动签发证书并配置 HTTP-01 续期。'
        : '复用入口的泛域名证书，默认转发所有路径。生成后可在编辑器里添加路径限制。DNS 记录需在域名管理中单独配置。' }}
    </p>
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
