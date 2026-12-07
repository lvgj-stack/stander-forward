<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import dayjs from 'dayjs'
import {
  NDataTable, NDrawer, NDrawerContent, NRadioButton, NRadioGroup, NSpin, NTag, type DataTableColumns,
} from 'naive-ui'
import { statsApi } from '@/api'
import type { NodeRuleTraffic, NodeTrafficDetail, StanderNode, TrafficPoint } from '@/api/types'
import { formatBytes } from '@/utils/format'
import HourlyChart from './HourlyChart.vue'

/**
 * 机器流量详情（spec 0017）：该机器作为入口 / 出口的转发流量走势与规则拆分，原始字节、不乘倍率。
 * 24 小时逐小时显示；7 / 30 天在前端按本地日期汇总成每天一根柱。
 */
const props = defineProps<{ node: StanderNode | null }>()
const emit = defineEmits<{ close: [] }>()

const RANGES = [
  { hours: 24, label: '24 小时' },
  { hours: 168, label: '7 天' },
  { hours: 720, label: '30 天' },
]
const hours = ref(24)
const loading = ref(false)
const error = ref('')
const detail = ref<NodeTrafficDetail>({ Points: [], Rules: [] })

let seq = 0
async function load() {
  const node = props.node
  if (!node) return
  const my = ++seq // 快速切换时丢弃过期响应
  loading.value = true
  error.value = ''
  try {
    const d = await statsApi.node(node.id, hours.value)
    if (my === seq) detail.value = d
  } catch (e) {
    if (my === seq) {
      detail.value = { Points: [], Rules: [] }
      error.value = e instanceof Error ? e.message : String(e)
    }
  } finally {
    if (my === seq) loading.value = false
  }
}
watch(() => props.node?.id, (id) => {
  if (!id) return
  if (hours.value !== 24) hours.value = 24 // 由下面的 watch(hours) 触发加载，避免重复请求
  else load()
})
watch(hours, load)

const totals = computed(() => {
  let entry = 0, exit = 0
  for (const r of detail.value.Rules) {
    if (r.Role === 'entry') entry += r.Raw
    else exit += r.Raw
  }
  return { entry, exit, all: entry + exit }
})

/** 逐小时点按本地日期汇总为每天一个点（平均建连耗时无法按天还原，置 0 不显示） */
function byDay(points: TrafficPoint[]): TrafficPoint[] {
  const days = new Map<string, TrafficPoint>()
  for (const p of points) {
    const key = dayjs(p.Time).format('YYYY-MM-DD')
    const d = days.get(key) ?? { Time: dayjs(p.Time).startOf('day').toISOString(), Up: 0, Down: 0, Raw: 0, Billed: 0, Conns: 0, DialFails: 0, AvgDialMs: 0 }
    d.Up += p.Up
    d.Down += p.Down
    d.Raw += p.Raw
    d.Conns += p.Conns
    d.DialFails += p.DialFails
    days.set(key, d)
  }
  return [...days.values()]
}
const daily = computed(() => hours.value > 24)
const points = computed(() => (daily.value ? byDay(detail.value.Points) : detail.value.Points))

const columns = computed<DataTableColumns<NodeRuleTraffic>>(() => [
  {
    title: '规则',
    key: 'RuleName',
    minWidth: 150,
    ellipsis: { tooltip: true },
    render: (r) => h('span', { style: 'display:inline-flex;align-items:center;gap:6px' }, [
      h('span', { class: r.Deleted ? 'muted' : '' }, r.RuleName || `#${r.RuleId}`),
      r.Deleted ? h(NTag, { size: 'tiny', bordered: false }, () => '已删除') : null,
    ]),
  },
  {
    title: '用户',
    key: 'Username',
    width: 90,
    ellipsis: { tooltip: true },
    render: (r) => (r.Username ? r.Username : h('span', { class: 'muted' }, r.UserId ? `#${r.UserId}` : '—')),
  },
  {
    title: '经过方式',
    key: 'Role',
    width: 86,
    render: (r) => h('span', { class: ['stop-tag', r.Role === 'entry' ? 'inbound' : 'outbound'] }, r.Role === 'entry' ? '入口' : '出口'),
  },
  {
    title: '流量',
    key: 'Raw',
    width: 150,
    render: (r) => h('div', { class: 'mono', style: 'line-height:1.45;white-space:nowrap' }, [
      h('div', { style: 'font-weight:600' }, formatBytes(r.Raw)),
      r.Up || r.Down ? h('div', { class: 'muted', style: 'font-size:11.5px' }, `↑${formatBytes(r.Up, 1)} ↓${formatBytes(r.Down, 1)}`) : null,
    ]),
  },
  {
    title: '占比',
    key: 'share',
    width: 110,
    render: (r) => {
      const pct = totals.value.all ? (r.Raw / totals.value.all) * 100 : 0
      return h('div', { class: 'share' }, [
        h('span', { class: 'share-bar' }, [h('i', { style: { width: `${Math.max(pct, pct > 0 ? 2 : 0)}%` } })]),
        h('span', { class: 'mono share-v' }, `${pct >= 10 || pct === 0 ? pct.toFixed(0) : pct.toFixed(1)}%`),
      ])
    },
  },
])
</script>

<template>
  <NDrawer :show="!!node" :width="660" style="max-width: 100vw" placement="right" @update:show="(v: boolean) => !v && emit('close')">
    <NDrawerContent closable :native-scrollbar="false">
      <template #header>
        <div class="head">
          <span>{{ node?.nodeName || `#${node?.id}` }}</span>
          <span class="stop-tag" :class="node?.nodeType">{{ node?.nodeType === 'inbound' ? '入口节点' : '出口节点' }}</span>
        </div>
      </template>

      <div class="summary">
        <div>
          <div class="muted label">近 {{ RANGES.find((r) => r.hours === hours)?.label }}转发流量</div>
          <div class="total mono">{{ formatBytes(totals.all) }}</div>
          <div class="split mono">
            <span><span class="stop-tag inbound">入口</span> {{ formatBytes(totals.entry) }}</span>
            <span><span class="stop-tag outbound">出口</span> {{ formatBytes(totals.exit) }}</span>
          </div>
        </div>
        <NRadioGroup v-model:value="hours" size="small">
          <NRadioButton v-for="r in RANGES" :key="r.hours" :value="r.hours">{{ r.label }}</NRadioButton>
        </NRadioGroup>
      </div>

      <NSpin :show="loading">
        <div v-if="error" class="muted empty">流量数据暂不可用：{{ error }}</div>
        <template v-else>
          <HourlyChart :points="points" :daily="daily" hide-billed />
          <h4 class="section">规则拆分</h4>
          <NDataTable
            size="small"
            :columns="columns"
            :data="detail.Rules"
            :row-key="(r: NodeRuleTraffic) => r.RuleId"
            :bordered="false"
            :scroll-x="586"
          >
            <template #empty><div class="muted empty">这段时间没有经过该机器的流量</div></template>
          </NDataTable>
        </template>
      </NSpin>

      <p class="muted note">
        原始字节，不乘倍率。经隧道的规则会同时计入入口机器和出口机器，所以各机器流量之和大于规则流量合计。
      </p>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.head { display: flex; align-items: center; gap: 12px; }
.summary { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; flex-wrap: wrap; margin-bottom: 12px; }
.label { font-size: 12px; }
.total { font-size: 24px; font-weight: 700; font-variant-numeric: tabular-nums; color: var(--text-1); margin: 2px 0 4px; }
.split { display: flex; gap: 16px; font-size: 12.5px; color: var(--text-2); }
.split > span { display: inline-flex; align-items: center; gap: 6px; }
.section { margin: 16px 0 8px; font-size: 13px; font-weight: 600; color: var(--text-1); }
.empty { padding: 24px 0; text-align: center; font-size: 13px; }
.note { font-size: 12px; margin: 14px 0 0; line-height: 1.6; }
:deep(.share) { display: grid; grid-template-columns: 1fr 40px; align-items: center; gap: 8px; }
:deep(.share-bar) { height: 6px; border-radius: 3px; background: var(--surface-2); overflow: hidden; }
:deep(.share-bar i) { display: block; height: 100%; border-radius: 3px; background: var(--signal); }
:deep(.share-v) { text-align: right; font-size: 12px; }
</style>
