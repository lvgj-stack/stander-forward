<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { NAlert, NButton, NInput, NModal, NRadioButton, NRadioGroup, NSelect, NSpace, NSpin, NTag, useDialog, useMessage } from 'naive-ui'
import { domainApi } from '@/api'
import type { Domain, EdgeSummary, PresetInfo, ProxyPreset, Rule, RuleDomain, RuleDomainInput, RuleDomainPlan } from '@/api/types'
import CopyText from './CopyText.vue'

const props = defineProps<{ rule: Rule }>()
const emit = defineEmits<{ close: []; change: [] }>()
const message = useMessage()
const dialog = useDialog()
const domains = ref<Domain[]>([])
const bindings = ref<RuleDomain[]>([])
const covered = ref<string[]>([])
const edges = ref<EdgeSummary[]>([])
const presets = ref<PresetInfo[]>([
  { id: 'standard', label: '标准 Web', description: '通用 HTTP/HTTPS 反向代理，适合常规网站和管理面板' },
  { id: 'stream', label: '流式 / 长连接', description: '关闭代理缓冲、1h 长超时、128m 请求体，适合 SSE、WebSocket 与远程桌面' },
  { id: 'ai-gateway', label: 'AI 网关（Magpie）', description: '流式长连接 + 关闭访问日志 + HSTS + /v1 与 /v1beta 剥离 Cookie' },
])
const domainId = ref<number | null>(null)
const edgeId = ref<string>('')
const mode = ref<RuleDomain['Mode']>('http')
const preset = ref<ProxyPreset>('standard')
const originCert = ref<string>('')
const host = ref('')
const busy = ref<'' | 'load' | 'preview' | 'bind' | 'unbind'>('')
const error = ref('')
const preview = ref<RuleDomainPlan>()
const current = computed(() => preview.value?.Binding)
const selected = computed(() => domains.value.find(d => d.id === domainId.value))
const matchingEdges = computed(() => {
  const name = selected.value?.name
  if (!name) return []
  return edges.value.filter(e => e.writable && !!e.ip && (e.domains || []).includes(name))
})
const selectedEdge = computed(() => matchingEdges.value.find(e => e.id === edgeId.value) || matchingEdges.value[0])
const web = computed(() => !!selected.value && (matchingEdges.value.length > 0 || covered.value.includes(selected.value.name)))
const originCertOptions = computed(() => [
  { label: '系统 CA（默认，校验域名）', value: '' },
  ...(selectedEdge.value?.originCerts || []).map(c => ({ label: `固定回源证书 · ${c}`, value: c })),
])
const options = computed(() => domains.value.map(d => ({
  label: d.name + (covered.value.includes(d.name) ? '' : ' · 仅 DNS'), value: d.id,
})))
const edgeOptions = computed(() => matchingEdges.value.map(e => ({
  label: `${e.name} (${e.ip} · ${e.tlsMode === 'acme' ? '自动证书' : '泛证书'})`, value: e.id,
})))
const presetLabels: Record<string, string> = { standard: '标准 Web', stream: '流式', 'ai-gateway': 'AI 网关' }
const labels = { http: 'HTTP 回源', https: 'HTTPS 回源', dns: '仅 DNS' }
const states = { pending: '待完成', active: '已提交', removing: '待解绑' }
const activePreset = computed(() => presets.value.find(p => p.id === preset.value))

const input = (): RuleDomainInput => {
  const base: RuleDomainInput = { RuleId: props.rule.id, DomainId: domainId.value!, Host: host.value.trim(), Mode: mode.value }
  if (mode.value !== 'dns') {
    if (selectedEdge.value) base.EdgeId = selectedEdge.value.id
    if (preset.value !== 'standard') base.Preset = preset.value
    if (mode.value === 'https' && originCert.value) base.OriginCert = originCert.value
  }
  return base
}
const address = (b: RuleDomain) => b.Mode === 'dns' ? b.Name + b.Target.slice(b.Target.lastIndexOf(':')) : 'https://' + b.Name

function syncEdgeSelection() {
  const list = matchingEdges.value
  if (!list.length) {
    edgeId.value = ''
    originCert.value = ''
    return
  }
  if (!list.some(e => e.id === edgeId.value)) {
    const def = list.find(e => e.default) || list[0]
    edgeId.value = def.id
  }
  const certs = selectedEdge.value?.originCerts || []
  if (originCert.value && !certs.includes(originCert.value)) originCert.value = ''
}

function selectDomain(id: number) {
  domainId.value = id
  syncEdgeSelection()
  mode.value = web.value ? 'http' : 'dns'
}

watch(edgeId, () => {
  const certs = selectedEdge.value?.originCerts || []
  if (originCert.value && !certs.includes(originCert.value)) originCert.value = ''
})

watch(mode, (m) => {
  if (m !== 'https') originCert.value = ''
})

async function reload(initial = false) {
  const [list, settings] = await Promise.all([domainApi.list(), domainApi.bindings()])
  bindings.value = settings.Bindings.filter(b => b.RuleId === props.rule.id)
  edges.value = settings.Edges || []
  if (settings.Presets?.length) presets.value = settings.Presets
  const edgeDomains = edges.value.filter(e => e.writable && e.ip).flatMap(e => e.domains || [])
  covered.value = edgeDomains.length ? [...new Set(edgeDomains)] : (settings.EdgeIP ? settings.Domains || [] : [])
  domains.value = list.CloudflareConfigured ? list.Domains.filter(d => d.mode === 'cloudflare') : []
  const first = domains.value.find(d => covered.value.includes(d.name)) || domains.value[0]
  if (first && (initial || !selected.value || (!web.value && mode.value !== 'dns'))) selectDomain(first.id)
  else syncEdgeSelection()
}

async function load() {
  busy.value = 'load'
  error.value = ''
  try {
    await reload(true)
  } catch (e: any) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}
onMounted(load)

async function check(retry?: RuleDomain) {
  if (busy.value) return
  error.value = ''
  if (retry) {
    domainId.value = retry.DomainId
    host.value = retry.Name.split('.')[0]
    mode.value = retry.Mode
    edgeId.value = retry.EdgeId || ''
    preset.value = (retry.Preset as ProxyPreset) || 'standard'
    originCert.value = retry.OriginCert || ''
    syncEdgeSelection()
  }
  if (!selected.value || !host.value.trim()) return
  busy.value = 'preview'
  try {
    preview.value = await domainApi.preview(input())
  } catch (e: any) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

// 即使提交超时也重新读取，保留部分成功时可重试的绑定。
async function submit(remove?: RuleDomain) {
  if (busy.value || (!remove && !preview.value)) return
  busy.value = remove ? 'unbind' : 'bind'
  error.value = ''
  try {
    if (remove) {
      await domainApi.unbind(remove.ID)
      message.success('已解绑，转发规则保留')
    } else {
      await domainApi.bind({ ...input(), Revision: preview.value!.Revision })
      message.success(mode.value === 'dns' ? '已提交，请等待 DNS 生效' : '已提交，请等待入口同步和 DNS 生效')
      host.value = ''
    }
  } catch (e: any) {
    error.value = e.message
  } finally {
    preview.value = undefined
    emit('change')
    try { await reload() } catch { error.value += ' 无法刷新绑定，请重新加载核对结果。' }
    busy.value = ''
  }
}

function confirmRemoval(b: RuleDomain) {
  dialog.warning({
    title: '解绑 ' + b.Name,
    content: (b.File ? '将移除该规则生成的站点。' : '') +
      (b.Reused ? '复用的解析将保留。' : '只删除本次绑定创建且内容仍匹配的解析。') + '转发规则将保留。',
    style: { maxWidth: '94vw', overflowWrap: 'anywhere' },
    positiveText: '确认解绑', negativeText: '取消',
    onPositiveClick: () => submit(b),
  })
}
</script>

<template>
  <NModal show preset="card" :title="preview ? '确认域名绑定' : '绑定域名'" style="width: 600px; max-width: 94vw"
    :mask-closable="!busy" :closable="!busy" :close-on-esc="!busy" @update:show="v => !v && emit('close')">
    <div class="rule-context">
      <strong>{{ rule.ruleName || '#' + rule.id }}</strong>
      <span class="muted">{{ rule.node?.nodeName }} · 端口 {{ rule.listenPort }}</span>
    </div>
    <NSpin :show="busy === 'load' || busy === 'unbind'">
      <div v-if="preview && current" class="stack">
        <CopyText :text="address(current)" block />
        <dl>
          <dt>Cloudflare</dt>
          <dd>{{ preview.CreateRecord ? '新增' : current.Reused ? '复用已有' : '保留' }} {{ current.Address.includes(':') ? 'AAAA' : 'A' }} 记录 · 仅 DNS<br><span class="mono">{{ current.Name }} → {{ current.Address }}</span></dd>
          <template v-if="current.File">
            <dt>边缘节点</dt>
            <dd>
              {{ preview.EdgeName || current.EdgeName || current.EdgeId || '默认边缘' }}
              · {{ preview.TLSMode === 'acme' ? '按站点 ACME 自动签发证书（先写解析再签发）' : '复用入口泛域名证书' }}
            </dd>
            <dt>Nginx</dt>
            <dd>
              {{ preview.CreateSite ? '新增' : '保留' }} HTTPS 站点 · {{ labels[current.Mode] }} · {{ presetLabels[current.Preset || 'standard'] || current.Preset }}
              <template v-if="current.OriginCert"> · 回源证书 {{ current.OriginCert }}</template>
              <br><span class="mono">{{ current.File }}</span>
            </dd>
          </template>
          <dt>转发路径</dt>
          <dd class="mono">{{ current.File ? 'HTTPS 入口 → ' : '' }}{{ current.Target }} → {{ preview.ChainName || '直连' }} → {{ preview.RemoteAddr }}</dd>
        </dl>
        <details v-if="preview.Config">
          <summary>查看 Nginx 配置</summary>
          <pre>{{ preview.Config }}</pre>
        </details>
        <NAlert type="info" :bordered="false">
          确认后提交配置。{{ preview.TLSMode === 'acme' ? '将先写入 DNS 记录再由边缘节点签发证书，如遇传播延迟可在绑定列表一键重试。' : (current.File ? '入口同步和 ' : '') + 'DNS 生效需要时间。' }}
        </NAlert>
      </div>
      <div v-else class="stack">
        <div v-for="b in bindings" :key="b.ID" class="bound">
          <CopyText :text="address(b)" />
          <NSpace align="center" :size="10">
            <NTag size="small" :type="b.Stale || b.State !== 'active' ? 'warning' : 'success'" :bordered="false">
              {{ b.Stale ? '入口已变化，请解绑后重绑' : states[b.State] }}
            </NTag>
            <span class="muted">
              {{ labels[b.Mode] }}
              <template v-if="b.EdgeName"> · {{ b.EdgeName }}</template>
              <template v-if="b.Preset && b.Preset !== 'standard'"> · {{ presetLabels[b.Preset] || b.Preset }}</template>
              <template v-if="b.OriginCert"> · 证书 {{ b.OriginCert }}</template>
              · {{ b.Target }}
            </span>
            <RouterLink v-if="b.File" :to="{ name: 'nginx', query: { domain: b.Name, ...(b.EdgeId ? { edge: b.EdgeId } : {}) } }">查看站点</RouterLink>
            <NButton v-if="b.State === 'pending' && !b.Stale && !rule.paused && domains.length" text type="primary" :disabled="!!busy" @click="check(b)">重试</NButton>
            <NButton text type="error" :disabled="!!busy" @click="confirmRemoval(b)">{{ b.State === 'removing' ? '重试解绑' : '解绑' }}</NButton>
          </NSpace>
        </div>
        <NAlert v-if="rule.paused" type="warning" :bordered="false">转发已暂停，原绑定保留。请先启动规则再添加域名。</NAlert>
        <template v-else-if="domains.length">
          <div class="fields">
            <label>子域名
              <NInput v-model:value="host" placeholder="例如 files" :disabled="!!busy" @keyup.enter="check()" />
            </label>
            <label>托管域名
              <NSelect :value="domainId" :options="options" :disabled="!!busy" @update:value="selectDomain" />
            </label>
          </div>
          <div>
            <div class="caption">接入方式</div>
            <NRadioGroup v-model:value="mode" :disabled="!!busy" size="small">
              <NRadioButton value="http" :disabled="!web">HTTP 回源</NRadioButton>
              <NRadioButton value="https" :disabled="!web">HTTPS 回源</NRadioButton>
              <NRadioButton value="dns">仅 DNS</NRadioButton>
            </NRadioGroup>
          </div>
          <template v-if="mode !== 'dns'">
            <div v-if="matchingEdges.length > 1" class="field-row">
              <label>边缘入口节点
                <NSelect v-model:value="edgeId" :options="edgeOptions" :disabled="!!busy" />
              </label>
            </div>
            <div>
              <div class="caption">反代预设</div>
              <NRadioGroup v-model:value="preset" :disabled="!!busy" size="small">
                <NRadioButton v-for="p in presets" :key="p.id" :value="p.id">{{ p.label }}</NRadioButton>
              </NRadioGroup>
            </div>
            <div v-if="mode === 'https' && (selectedEdge?.originCerts?.length || 0) > 0" class="field-row">
              <label>HTTPS 回源证书校验
                <NSelect v-model:value="originCert" :options="originCertOptions" :disabled="!!busy" />
              </label>
            </div>
          </template>
          <div class="hint">
            <strong class="mono">{{ mode === 'dns' ? '' : 'https://' }}{{ host.trim() || '子域名' }}.{{ selected?.name }}{{ mode === 'dns' ? ':' + rule.listenPort : '' }}</strong>
            <div v-if="mode === 'http'">
              用户通过 HTTPS 访问，经 {{ selectedEdge?.name || '边缘入口' }}（{{ selectedEdge?.tlsMode === 'acme' ? '自动签发证书' : '泛域名证书' }}）以 HTTP 回源转发端口。{{ activePreset?.description }}
            </div>
            <div v-else-if="mode === 'https'">
              访问和回源都使用 HTTPS。{{ originCert ? `回源固定校验已登记证书「${originCert}」。` : '目标服务需提供受信任且覆盖此域名的证书。' }}{{ activePreset?.description }}
            </div>
            <div v-else>{{ !web ? '此域名未配置 HTTPS 入口。' : '' }}直接解析到节点公网 IP，使用原监听端口，适用于 SSH、游戏等服务。</div>
          </div>
        </template>
        <NAlert v-else-if="!busy && !error" type="info" :bordered="false">请先在 <RouterLink to="/domains">域名管理</RouterLink> 接入 Cloudflare 托管域名并配置令牌。</NAlert>
        <NAlert v-if="error" type="error" :bordered="false">{{ error }} <NButton text :disabled="!!busy" @click="load">刷新</NButton></NAlert>
      </div>
    </NSpin>
    <template #footer>
      <NSpace justify="end">
        <NButton :disabled="!!busy" @click="preview ? preview = undefined : emit('close')">{{ preview ? '返回修改' : '关闭' }}</NButton>
        <NButton v-if="preview" type="primary" :loading="busy === 'bind'" @click="submit()">确认绑定</NButton>
        <NButton v-else-if="domains.length && !rule.paused" type="primary" :loading="busy === 'preview'" :disabled="!!busy || !host.trim()" @click="check()">预览绑定</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.rule-context { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 12px; margin-bottom: 18px; overflow-wrap: anywhere; }
.stack { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; overflow-wrap: anywhere; }
.fields { display: grid; grid-template-columns: 1fr 1.25fr; gap: 14px; }
.fields label, .field-row label { display: grid; gap: 6px; min-width: 0; }
.caption { margin-bottom: 6px; }
.hint, pre { padding: 12px 14px; background: var(--surface-2); border-radius: 10px; }
.hint, .muted, dt { font-size: 13px; color: var(--text-2); }
.hint strong { color: var(--text-1); display: block; margin-bottom: 4px; font-size: 14px; }
.bound { min-width: 0; padding-bottom: 12px; border-bottom: 1px solid var(--line); }
.bound :deep(.copy) { margin-bottom: 6px; }
dl { margin: 0; display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 12px 16px; }
dd { margin: 0; }
a, summary { color: var(--signal-text); cursor: pointer; }
pre { margin-bottom: 0; overflow: auto; font-size: 12px; }
@media (max-width: 480px) {
  .fields, dl { grid-template-columns: minmax(0, 1fr); gap: 8px; }
}
</style>
