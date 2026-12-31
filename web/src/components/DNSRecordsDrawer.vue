<script setup lang="ts">
import { h, onMounted, ref } from 'vue'
import {
  NButton, NDataTable, NDrawer, NDrawerContent, NIcon, NInput, NSpace,
  useDialog, useMessage, type DataTableColumns,
} from 'naive-ui'
import { Plus, Refresh, Search } from '@vicons/tabler'
import { domainApi } from '@/api'
import type { Domain, DNSRecord, RuleDomain } from '@/api/types'
import { RouterLink } from 'vue-router'
import { useTable } from '@/composables/useTable'
import CopyText from './CopyText.vue'
import DNSRecordEditor, { recordTypes } from './DNSRecordEditor.vue'

const props = defineProps<{ domain: Domain; bindings: RuleDomain[]; narrow: boolean }>()
const emit = defineEmits<{ close: []; lookup: [domain: Domain, host: string] }>()
const message = useMessage()
const dialog = useDialog()
const keyword = ref('')
const { rows, loading, pagination, load, search } = useTable<DNSRecord>((PageNo, PageSize) =>
  domainApi.records({ DomainId: props.domain.id, Name: keyword.value.trim(), PageNo, PageSize }),
)

const editor = ref<{ record?: DNSRecord; host: string } | null>(null)
function hostOf(name: string) {
  return name === props.domain.name ? '@' : name.slice(0, -(props.domain.name.length + 1))
}
function saved() {
  if (!editor.value?.record) {
    keyword.value = ''
    search()
  } else {
    load()
  }
  editor.value = null
}

function confirmDeletion(record: DNSRecord) {
  const prompt = dialog.warning({
    title: '删除解析记录',
    content: () => h('div', [
      `确认从 Cloudflare 删除 ${record.name} 的 ${record.type} 记录？`,
      h('div', { class: 'mono', style: 'max-height: 40vh; overflow: auto' }, record.content),
    ]),
    style: { maxWidth: '94vw', overflowWrap: 'anywhere' },
    negativeText: '取消',
    positiveText: '删除线上记录',
    positiveButtonProps: { type: 'error' },
    onPositiveClick: async () => {
      prompt.loading = true
      try {
        await domainApi.removeRecord(props.domain.id, record.id)
        message.success('Cloudflare 记录已删除')
        if (rows.value.length === 1 && pagination.page > 1) pagination.page--
        await load()
      } catch (e: any) {
        message.error(e.message)
      }
    },
  })
}

function renderActions(r: DNSRecord) {
  const binding = props.bindings.find(b => b.Name === r.name && b.Address === r.content && ['A', 'AAAA'].includes(r.type))
  if (binding) {
    return h(RouterLink, { to: { name: 'rules', query: { bindRule: binding.RuleId } } }, () => '转发规则 #' + binding.RuleId)
  }
  return h(NSpace, { size: 2, wrap: false }, () => [
    h(NButton, { size: 'small', quaternary: true, onClick: () => emit('lookup', props.domain, hostOf(r.name)) }, () => '查询'),
    recordTypes.includes(r.type)
      ? h(NButton, {
          size: 'small', quaternary: true,
          onClick: () => { editor.value = { record: r, host: hostOf(r.name) } },
        }, () => '编辑')
      : null,
    h(NButton, { type: 'error', size: 'small', quaternary: true, onClick: () => confirmDeletion(r) }, () => '删除'),
  ])
}

const ttlLabel = (r: DNSRecord) => r.ttl === 1 ? '自动' : `${r.ttl} 秒`
const compactColumns: DataTableColumns<DNSRecord> = [{
  key: 'record',
  render: (r) => h('div', { class: 'compact' }, [
    h('div', { class: 'name' }, [h('span', { class: 'proto-chip' }, r.type), h(CopyText, { text: r.name })]),
    h(CopyText, { text: r.content }),
    h('div', { class: 'cell-sub' }, [
      `TTL ${ttlLabel(r)} · ${r.proxied ? '已代理' : '仅 DNS'}`,
      r.priority != null ? ` · 优先级 ${r.priority}` : null,
    ]),
    renderActions(r),
  ]),
}]

const columns: DataTableColumns<DNSRecord> = [
  {
    title: '类型', key: 'type', width: 92,
    render: (r) => h('span', { class: 'proto-chip' }, r.type),
  },
  {
    title: '主机记录', key: 'name', minWidth: 150, ellipsis: { tooltip: true },
    render: (r) => h(CopyText, { text: r.name, display: hostOf(r.name) }),
  },
  {
    title: '记录值', key: 'content', minWidth: 200, ellipsis: { tooltip: true },
    render: (r) => h('div', [
      h(CopyText, { text: r.content }),
      r.priority != null ? h('div', { class: 'cell-sub' }, `优先级 ${r.priority}`) : null,
    ]),
  },
  { title: 'TTL', key: 'ttl', width: 95, render: ttlLabel },
  {
    title: '代理状态', key: 'proxied', width: 96,
    render: (r) => r.proxied ? h('span', { class: 'stop-tag inbound' }, '已代理') : '仅 DNS',
  },
  { title: '操作', key: 'actions', width: 182, fixed: 'right', render: renderActions },
]
onMounted(load)
</script>

<template>
  <NDrawer show placement="right" :width="1020" style="max-width: 100vw" @update:show="emit('close')">
    <NDrawerContent closable :native-scrollbar="false">
      <template #header>
        <div class="title">解析记录 <span class="mono">{{ domain.name }}</span></div>
      </template>
      <div class="panel">
        <div class="toolbar">
          <NInput v-model:value="keyword" clearable placeholder="搜索主机名，回车查询" style="width: 230px; max-width: 100%"
            @keyup.enter="search" @clear="search">
            <template #prefix><NIcon :component="Search" /></template>
          </NInput>
          <div class="spacer" />
          <NButton quaternary aria-label="刷新记录" :loading="loading" @click="load">
            <template #icon><NIcon :component="Refresh" /></template>
          </NButton>
          <NButton type="primary" @click="editor = { host: '@' }">
            <template #icon><NIcon :component="Plus" /></template>添加记录
          </NButton>
        </div>
        <NDataTable remote :columns="narrow ? compactColumns : columns" :data="rows" :loading="loading"
          :pagination="narrow ? { ...pagination, simple: true, showSizePicker: false } : pagination" :bordered="false"
          :row-key="(r: DNSRecord) => r.id" :scroll-x="narrow ? undefined : 820" />
      </div>
      <DNSRecordEditor v-if="editor" :domain="domain" :record="editor.record" :host="editor.host"
        @close="editor = null" @saved="saved" />
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
@media (max-width: 760px) {
  :deep(.n-data-table-thead) { display: none; }
}
:deep(.compact) { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; }
:deep(.compact .name) { display: flex; align-items: center; gap: 8px; }
:deep(.compact .txt) { white-space: pre-wrap; overflow-wrap: anywhere; }
.title { display: flex; gap: 12px; align-items: baseline; flex-wrap: wrap; }
.title span { color: var(--text-2); overflow-wrap: anywhere; }
</style>
