<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  NButton, NDataTable, NFormItem, NIcon, NInput, NModal, NRadioButton, NRadioGroup, NSpace,
  useDialog, useMessage, type DataTableColumns,
} from 'naive-ui'
import { Pencil, Plus, Refresh, Search, Trash, World } from '@vicons/tabler'
import { domainApi } from '@/api'
import type { Domain, DomainMode, RuleDomain } from '@/api/types'
import CopyText from '@/components/CopyText.vue'
import DNSLookupModal from '@/components/DNSLookupModal.vue'
import DNSRecordsDrawer from '@/components/DNSRecordsDrawer.vue'
import EmptyState from '@/components/EmptyState.vue'
import RowMenu from '@/components/RowMenu.vue'
import { formatTime } from '@/utils/format'

const message = useMessage()
const router = useRouter()
const dialog = useDialog()
const narrowQuery = window.matchMedia('(max-width: 760px)')
const narrow = ref(narrowQuery.matches)
const onNarrow = (e: MediaQueryListEvent) => (narrow.value = e.matches)
narrowQuery.addEventListener('change', onNarrow)
onBeforeUnmount(() => narrowQuery.removeEventListener('change', onNarrow))

const domains = ref<Domain[]>([])
const bindings = ref<RuleDomain[]>([])
function domainName(d: Domain) {
  const links = bindings.value.filter(b => b.DomainId === d.id)
  return h('div', [h(CopyText, { text: d.name }), ...links.map(b =>
    h('div', h(NButton, {
      text: true, size: 'tiny', type: b.Stale || b.State !== 'active' ? 'warning' : 'primary',
      onClick: () => router.push({ name: 'rules', query: { bindRule: b.RuleId } }),
    }, () => b.Name.split('.')[0] + ' → 规则 #' + b.RuleId)),
  )])
}
const configured = ref(false)
const loading = ref(false)
const keyword = ref('')
const records = ref<Domain | null>(null)
const lookup = ref<{ domain: Domain; host: string } | null>(null)
const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return domains.value.filter((d) => d.name.includes(q) || d.remark.toLowerCase().includes(q))
})

let sequence = 0
async function load() {
  const current = ++sequence
  loading.value = true
  try {
    const [res, linked] = await Promise.all([domainApi.list(), domainApi.bindings().catch(() => null)])
    if (current !== sequence) return
    bindings.value = linked?.Bindings || []
    domains.value = res.Domains
    configured.value = res.CloudflareConfigured
  } catch (e: any) {
    if (current === sequence) message.error(e.message)
  } finally {
    if (current === sequence) loading.value = false
  }
}

const showForm = ref(false)
const saving = ref(false)
const form = reactive({ id: 0, name: '', remark: '', mode: 'lookup' as DomainMode })
function openForm(domain?: Domain) {
  form.id = domain?.id ?? 0
  form.name = domain?.name ?? ''
  form.remark = domain?.remark ?? ''
  form.mode = domain?.mode ?? 'lookup'
  showForm.value = true
}

async function save() {
  if (saving.value || !form.name.trim()) return
  saving.value = true
  try {
    const fields = { Mode: form.mode, Remark: form.remark.trim() }
    if (form.id) {
      await domainApi.edit({ ...fields, ID: form.id })
    } else {
      await domainApi.add({ ...fields, Name: form.name.trim() })
      keyword.value = ''
    }
    message.success(form.id ? '域名已更新' : '域名已添加')
    showForm.value = false
    await load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}

function confirmRemoval(domain: Domain) {
  const prompt = dialog.warning({
    title: '移除域名',
    content: `移除「${domain.name}」的本地登记？服务商的域名和解析记录将保留。`,
    style: { maxWidth: '94vw', overflowWrap: 'anywhere' },
    negativeText: '取消',
    positiveText: '移除',
    onPositiveClick: async () => {
      prompt.loading = true
      try {
        await domainApi.remove(domain.id)
        message.success('已移除本地登记')
        await load()
      } catch (e: any) {
        message.error(e.message)
      }
    },
  })
}

function openLookup(domain: Domain, host = '@') {
  lookup.value = { domain, host }
}

function renderActions(d: Domain) {
  return h(NSpace, { size: 2, wrap: narrow.value }, () => [
    h(NButton, { size: 'small', quaternary: true, onClick: () => openLookup(d) }, () => 'DNS 查询'),
    d.mode === 'cloudflare'
      ? h(NButton, {
          size: 'small', type: 'primary', quaternary: true, disabled: !configured.value,
          onClick: () => { records.value = d },
        }, () => '解析记录')
      : null,
    h(NButton, { size: 'small', quaternary: true, onClick: () => router.push({ name: 'nginx', query: { domain: d.name } }) }, () => 'Nginx'),
    h(RowMenu, {
      name: d.name,
      actions: [
        { label: '编辑', icon: Pencil, run: () => openForm(d) },
        { label: '移除', icon: Trash, danger: true, run: () => confirmRemoval(d) },
      ],
    }),
  ])
}

const compactColumns: DataTableColumns<Domain> = [{
  key: 'domain',
  render: (d) => h('div', { class: 'compact' }, [
    domainName(d),
    h('div', { class: 'text-2' }, [d.mode === 'lookup' ? '仅查询' : 'Cloudflare', d.remark && ` · ${d.remark}`]),
    renderActions(d),
  ]),
}]

const columns: DataTableColumns<Domain> = [
  {
    title: '域名', key: 'name', minWidth: 210, ellipsis: true,
    render: domainName,
  },
  {
    title: '接入方式', key: 'mode', width: 145,
    render: (d) => d.mode === 'cloudflare'
      ? h('span', { class: 'stop-tag inbound' }, configured.value ? 'Cloudflare' : '缺少令牌')
      : h('span', { class: 'stop-tag' }, '仅查询'),
  },
  { title: '备注', key: 'remark', minWidth: 150, ellipsis: { tooltip: true }, render: (d) => d.remark || '—' },
  { title: '添加时间', key: 'createdAt', width: 165, render: (d) => h('span', { class: 'text-2' }, formatTime(d.createdAt)) },
  { title: '操作', key: 'actions', width: 300, fixed: 'right', render: renderActions },
]
onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>域名管理</h1>
        <p>从控制面查询 DNS 解析结果，或将 Cloudflare 记录指向入口节点。</p>
      </div>
      <NButton type="primary" @click="openForm()">
        <template #icon><NIcon :component="Plus" /></template>添加域名
      </NButton>
    </div>
    <div class="panel">
      <div class="toolbar">
        <NInput v-model:value="keyword" clearable placeholder="搜索域名或备注" style="width: 250px; max-width: 100%">
          <template #prefix><NIcon :component="Search" /></template>
        </NInput>
        <div class="spacer" />
        <NButton quaternary aria-label="刷新域名" :loading="loading" @click="load">
          <template #icon><NIcon :component="Refresh" /></template>
        </NButton>
      </div>
      <NDataTable :columns="narrow ? compactColumns : columns" :data="filtered" :loading="loading" :bordered="false"
        :row-key="(d: Domain) => d.id" :scroll-x="narrow ? undefined : 970" :pagination="{ pageSize: 10 }" :paginate-single-page="false">
        <template #empty>
          <EmptyState v-if="!loading" :icon="World" :title="keyword ? '没有匹配的域名' : '还没有域名'"
            :desc="keyword ? '尝试其他域名或备注' : '添加已有域名后，即可查询根域名和子域名。'" />
        </template>
      </NDataTable>
    </div>

    <NModal v-model:show="showForm" preset="card" :title="form.id ? '编辑域名' : '添加域名'"
      style="width: 490px; max-width: 94vw" :closable="!saving" :mask-closable="!saving" :close-on-esc="!saving">
      <NFormItem label="域名">
        <NInput v-model:value="form.name" :disabled="!!form.id" placeholder="example.com" :maxlength="254" />
      </NFormItem>
      <NFormItem label="接入方式">
        <div>
          <NRadioGroup v-model:value="form.mode">
            <NRadioButton value="lookup">仅查询</NRadioButton>
            <NRadioButton value="cloudflare" :disabled="!configured">Cloudflare</NRadioButton>
          </NRadioGroup>
          <div v-if="!configured" class="hint">
            如需管理解析记录，请在控制面配置 <code>STANDER_CLOUDFLARE_API_TOKEN</code>。
          </div>
          <div v-else class="hint">
            {{ form.mode === 'cloudflare' ? '匹配令牌可访问的同名区域，记录变更会直接提交给 Cloudflare。' : '可查询任意服务商的域名。切回仅查询时会保留线上记录。' }}
          </div>
        </div>
      </NFormItem>
      <NFormItem label="备注" :show-feedback="false">
        <NInput v-model:value="form.remark" :maxlength="255" placeholder="可选，例如华东入口" @keyup.enter="save" />
      </NFormItem>
      <template #footer>
        <NSpace justify="end">
          <NButton :disabled="saving" @click="showForm = false">取消</NButton>
          <NButton type="primary" :loading="saving" :disabled="!form.name.trim()" @click="save">{{ form.id ? '保存' : '添加' }}</NButton>
        </NSpace>
      </template>
    </NModal>
    <DNSRecordsDrawer v-if="records" :domain="records" :bindings="bindings" :narrow="narrow" @close="records = null" @lookup="openLookup" />
    <DNSLookupModal v-if="lookup" :domain="lookup.domain" :host="lookup.host" @close="lookup = null" />
  </div>
</template>

<style scoped>
.panel { overflow: hidden; }
@media (max-width: 760px) {
  :deep(.n-data-table-thead) { display: none; }
  :deep(.compact .txt) { white-space: pre-wrap; overflow-wrap: anywhere; }
}
:deep(.compact) { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; overflow-wrap: anywhere; }
.hint { margin-top: 8px; font-size: 12px; line-height: 1.6; color: var(--text-2); overflow-wrap: anywhere; }
</style>
