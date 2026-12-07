<script setup lang="ts">
import { computed, h, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryValue } from 'vue-router'
import { NAlert, NButton, NDataTable, NDatePicker, NIcon, NSelect, NSkeleton, type DataTableColumns, type SelectOption } from 'naive-ui'
import { ChartArea, FilterOff, Refresh } from '@vicons/tabler'
import dayjs, { type Dayjs } from 'dayjs'
import HourlyChart from '@/components/HourlyChart.vue'
import EmptyState from '@/components/EmptyState.vue'
import { nodeApi, ruleApi, statsApi } from '@/api'
import type { Rule, RuleStats, StanderNode, TrafficPoint } from '@/api/types'
import { failRate, formatBytes } from '@/utils/format'

/**
 * 流量统计（spec 0015）：按入口节点 / 规则与日期范围查询，按浏览器本地时区的自然日汇总。
 * 后端返回逐小时点（小时表保留 90 天），这里再归到自然日。
 */
const route = useRoute()
const router = useRouter()

const MAX_DAYS = 90
const DATE_FMT = 'YYYY-MM-DD'
const today = () => dayjs().startOf('day')
const earliest = () => today().subtract(MAX_DAYS - 1, 'day')
const last7 = (): [number, number] => [today().subtract(6, 'day').valueOf(), today().valueOf()]

/* ---------- 筛选条件（同步到 URL） ---------- */
const filter = reactive({
  nodeId: null as number | null,
  ruleId: null as number | null,
  range: last7(),
})
const fromDay = computed(() => dayjs(filter.range[0]).startOf('day'))
const toDay = computed(() => dayjs(filter.range[1]).startOf('day'))
const dayCount = computed(() => toDay.value.diff(fromDay.value, 'day') + 1)
const singleDay = computed(() => dayCount.value === 1)
const tooLong = computed(() => dayCount.value > MAX_DAYS)
const isDefault = computed(() => {
  const [a, b] = last7()
  return filter.nodeId === null && filter.ruleId === null && fromDay.value.valueOf() === a && toDay.value.valueOf() === b
})

const shortcuts: Record<string, () => [number, number]> = {
  今天: () => [today().valueOf(), today().valueOf()],
  昨天: () => [today().subtract(1, 'day').valueOf(), today().subtract(1, 'day').valueOf()],
  '近 7 天': last7,
  '近 30 天': () => [today().subtract(29, 'day').valueOf(), today().valueOf()],
  本月: () => [today().startOf('month').valueOf(), today().valueOf()],
  上月: () => {
    const m = today().subtract(1, 'month')
    return [m.startOf('month').valueOf(), m.endOf('month').startOf('day').valueOf()]
  },
}
const dateDisabled = (ts: number) => ts > today().endOf('day').valueOf() || ts < earliest().valueOf()

function one(v: LocationQueryValue | LocationQueryValue[] | undefined) {
  return Array.isArray(v) ? v[0] : v
}
function positiveInt(v: LocationQueryValue | LocationQueryValue[] | undefined) {
  const n = Number(one(v))
  return Number.isInteger(n) && n > 0 ? n : null
}
function parseDay(v: LocationQueryValue | LocationQueryValue[] | undefined): Dayjs | null {
  const s = one(v)
  if (!s || !/^\d{4}-\d{2}-\d{2}$/.test(s)) return null
  const d = dayjs(s)
  return d.isValid() && d.format(DATE_FMT) === s ? d.startOf('day') : null
}
/** 从 URL 恢复条件；非法值忽略，回到默认 */
function readQuery() {
  filter.nodeId = positiveInt(route.query.node)
  filter.ruleId = positiveInt(route.query.rule)
  const from = parseDay(route.query.from)
  const to = parseDay(route.query.to)
  const ok = from && to && !from.isAfter(to) && !from.isBefore(earliest()) && !to.isAfter(today())
  filter.range = ok ? [from.valueOf(), to.valueOf()] : last7()
}
function writeQuery() {
  const query: Record<string, string> = {}
  if (filter.nodeId) query.node = String(filter.nodeId)
  if (filter.ruleId) query.rule = String(filter.ruleId)
  if (!isDefault.value) {
    query.from = fromDay.value.format(DATE_FMT)
    query.to = toDay.value.format(DATE_FMT)
  }
  router.replace({ query })
}

/* ---------- 下拉选项：入口节点与规则，页面加载时取一次 ---------- */
const nodes = ref<StanderNode[]>([])
const rules = ref<Rule[]>([])
const ruleById = computed(() => new Map(rules.value.map((r) => [r.id, r])))
const nodeName = (id?: number) => nodes.value.find((n) => n.id === id)?.nodeName || (id ? `节点 #${id}` : '—')
const nodeOptions = computed<SelectOption[]>(() =>
  nodes.value.filter((n) => n.nodeType === 'inbound').map((n) => ({ label: n.nodeName || `#${n.id}`, value: n.id })),
)
const ruleOptions = computed<SelectOption[]>(() =>
  rules.value
    .filter((r) => !filter.nodeId || r.nodeId === filter.nodeId)
    .map((r) => ({ label: `${r.ruleName || `#${r.id}`} · :${r.listenPort ?? '—'}`, value: r.id })),
)
async function loadOptions() {
  const [n, r] = await Promise.all([
    nodeApi.list({ PageNo: -1 }).then((x) => x.pageData || []).catch(() => [] as StanderNode[]),
    ruleApi.list({ PageNo: -1 }).then((x) => x.pageData || []).catch(() => [] as Rule[]),
  ])
  nodes.value = n
  rules.value = r
}
function onNodeChange() {
  // 已选规则不在新入口上时清空
  const r = filter.ruleId ? ruleById.value.get(filter.ruleId) : undefined
  if (r && filter.nodeId && r.nodeId !== filter.nodeId) filter.ruleId = null
}
function reset() {
  filter.nodeId = null
  filter.ruleId = null
  filter.range = last7()
}

/* ---------- 数据 ---------- */
const points = ref<TrafficPoint[]>([])
const ruleSums = ref<RuleStats[]>([])
const loading = ref(true)
const error = ref('')
let seq = 0

// 先从 URL 恢复条件，再注册 watch，避免首次加载请求两次
readQuery()

async function load() {
  if (tooLong.value) return
  const my = ++seq
  loading.value = true
  error.value = ''
  const span = { NodeId: filter.nodeId ?? undefined, From: fromDay.value.unix(), To: toDay.value.add(1, 'day').unix() }
  try {
    const [p, rs] = await Promise.all([
      statsApi.series({ ...span, RuleId: filter.ruleId ?? undefined }),
      filter.ruleId ? Promise.resolve([] as RuleStats[]) : statsApi.rules(span),
    ])
    if (my !== seq) return
    points.value = p
    ruleSums.value = rs
  } catch (e) {
    if (my !== seq) return
    points.value = []
    ruleSums.value = []
    error.value = (e as Error).message || '查询失败'
  } finally {
    if (my === seq) loading.value = false
  }
}

watch(
  () => [filter.nodeId, filter.ruleId, fromDay.value.valueOf(), toDay.value.valueOf()],
  () => {
    writeQuery()
    load()
  },
)

type Sum = Pick<TrafficPoint, 'Up' | 'Down' | 'Raw' | 'Billed' | 'Conns' | 'DialFails'>
const zero = (): Sum => ({ Up: 0, Down: 0, Raw: 0, Billed: 0, Conns: 0, DialFails: 0 })
function add(a: Sum, b: Sum) {
  a.Up += b.Up
  a.Down += b.Down
  a.Raw += b.Raw
  a.Billed += b.Billed
  a.Conns += b.Conns
  a.DialFails += b.DialFails
}

/** 逐小时点归到本地自然日；范围内每天都有一行（今天只到当前小时） */
const days = computed<TrafficPoint[]>(() => {
  const map = new Map<string, TrafficPoint>()
  const last = toDay.value.isAfter(today()) ? today() : toDay.value
  for (let d = fromDay.value; !d.isAfter(last); d = d.add(1, 'day')) {
    map.set(d.format(DATE_FMT), { Time: d.toISOString(), AvgDialMs: 0, ...zero() })
  }
  for (const p of points.value) {
    const row = map.get(dayjs(p.Time).format(DATE_FMT))
    if (row) add(row, p)
  }
  return [...map.values()]
})
const total = computed(() => {
  const s = zero()
  days.value.forEach((d) => add(s, d))
  return { ...s, failPct: failRate(s.DialFails, s.Conns) }
})
const hasData = computed(() => total.value.Raw > 0 || total.value.Conns > 0)

/* ---------- 表格 ---------- */
const bytesCol = (title: string, key: keyof Sum) => ({
  title,
  key,
  align: 'right' as const,
  render: (r: Sum) => h('span', { class: 'mono' }, formatBytes(r[key])),
})
const connsCol = { title: '新建连接', key: 'Conns', align: 'right' as const, render: (r: Sum) => h('span', { class: 'mono' }, r.Conns.toLocaleString()) }

const dayRows = computed(() => [...days.value].reverse())
const dayColumns: DataTableColumns<TrafficPoint> = [
  {
    title: '日期',
    key: 'Time',
    render: (r) => h('span', { class: 'cell-title' }, dayjs(r.Time).format('YYYY-MM-DD ddd')),
  },
  bytesCol('上行', 'Up'),
  bytesCol('下行', 'Down'),
  bytesCol('原始流量', 'Raw'),
  bytesCol('计费流量', 'Billed'),
  connsCol,
  {
    title: '建连失败率',
    key: 'DialFails',
    align: 'right',
    render: (r) => {
      const pct = failRate(r.DialFails, r.Conns)
      return h('span', { class: ['mono', (pct ?? 0) >= 5 ? 'warn' : ''] }, pct === null ? '—' : pct.toFixed(1) + '%')
    },
  },
]
const dayRowProps = (r: TrafficPoint) => ({
  style: 'cursor: pointer',
  title: '查看这一天',
  onClick: () => {
    const d = dayjs(r.Time).startOf('day').valueOf()
    filter.range = [d, d]
  },
})

interface RuleRow extends Sum {
  key: string
  name: string
  sub: string
  deleted?: boolean
}
/** 按规则明细：只列有流量的现存规则；与区间合计的差额是已删除规则的流量（小时表仍保留） */
const ruleRows = computed<RuleRow[]>(() => {
  const out: RuleRow[] = []
  const sum = zero()
  for (const s of ruleSums.value) {
    if (s.Raw <= 0 && s.Conns <= 0) continue
    add(sum, s)
    const r = ruleById.value.get(s.RuleId)
    out.push({
      key: `r${s.RuleId}`,
      name: r?.ruleName || `规则 #${s.RuleId}`,
      sub: `${r?.node?.nodeName || nodeName(r?.nodeId)} :${r?.listenPort ?? '—'}`,
      Up: s.Up, Down: s.Down, Raw: s.Raw, Billed: s.Billed, Conns: s.Conns, DialFails: s.DialFails,
    })
  }
  out.sort((a, b) => b.Billed - a.Billed)
  const t = total.value
  const rest: RuleRow = {
    key: 'deleted',
    name: '已删除的规则',
    sub: '规则已删除，流量记录仍保留',
    deleted: true,
    Up: Math.max(t.Up - sum.Up, 0),
    Down: Math.max(t.Down - sum.Down, 0),
    Raw: Math.max(t.Raw - sum.Raw, 0),
    Billed: Math.max(t.Billed - sum.Billed, 0),
    Conns: Math.max(t.Conns - sum.Conns, 0),
    DialFails: Math.max(t.DialFails - sum.DialFails, 0),
  }
  if (rest.Raw > 0) out.push(rest)
  return out
})
const ruleColumns: DataTableColumns<RuleRow> = [
  {
    title: '规则',
    key: 'name',
    render: (r) =>
      h('div', [
        h('div', { class: 'cell-title', style: r.deleted ? 'color: var(--text-3)' : undefined }, r.name),
        h('div', { class: 'cell-sub mono' }, r.sub),
      ]),
  },
  bytesCol('上行', 'Up'),
  bytesCol('下行', 'Down'),
  bytesCol('计费流量', 'Billed'),
  connsCol,
]
const pageOf = (n: number) => (n > 20 ? { pageSize: 20 } : false)

const scopeLabel = computed(() => {
  const r = filter.ruleId ? ruleById.value.get(filter.ruleId) : undefined
  if (filter.ruleId) return r?.ruleName || `规则 #${filter.ruleId}`
  if (filter.nodeId) return nodeName(filter.nodeId)
  return '全部入口'
})
const rangeLabel = computed(() =>
  singleDay.value ? fromDay.value.format('YYYY-MM-DD ddd') : `${fromDay.value.format(DATE_FMT)} 至 ${toDay.value.format(DATE_FMT)}，共 ${dayCount.value} 天`,
)

onMounted(() => {
  loadOptions()
  load()
})
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>流量统计</h1>
        <p>按入口节点或规则查看任意一天（最近 {{ MAX_DAYS }} 天内）的流量，日期按本地时间划分。</p>
      </div>
    </div>

    <div class="panel">
      <div class="toolbar">
        <div class="filters">
          <NSelect
            v-model:value="filter.nodeId" :options="nodeOptions" placeholder="全部入口节点" filterable clearable class="f-select"
            @update:value="onNodeChange"
          />
          <NSelect v-model:value="filter.ruleId" :options="ruleOptions" placeholder="全部规则" filterable clearable class="f-select" />
          <NDatePicker
            v-model:value="filter.range" type="daterange" :is-date-disabled="dateDisabled" :shortcuts="shortcuts"
            :clearable="false" class="f-date"
          />
        </div>
        <NButton v-if="!isDefault" quaternary @click="reset"><template #icon><NIcon :component="FilterOff" /></template>重置</NButton>
        <NButton quaternary aria-label="刷新" @click="load"><template #icon><NIcon :component="Refresh" /></template></NButton>
      </div>

      <div class="body">
        <NAlert v-if="tooLong" type="warning" :bordered="false">最多查询 {{ MAX_DAYS }} 天，请缩小日期范围。</NAlert>
        <NAlert v-else-if="error" type="error" :bordered="false">{{ error }}</NAlert>
        <template v-else>
          <div class="scope">
            <span class="cell-title">{{ scopeLabel }}</span>
            <span class="muted">{{ rangeLabel }}</span>
          </div>

          <div class="sum-body">
            <div class="chart">
              <NSkeleton v-if="loading" height="264px" :sharp="false" />
              <HourlyChart v-else-if="hasData" :points="singleDay ? points : days" :daily="!singleDay" />
              <EmptyState v-else :icon="ChartArea" title="该时间段没有流量" desc="换个日期或入口试试；数据保留最近 90 天" />
            </div>
            <dl class="sum">
              <div><dt>上行</dt><dd class="num">{{ formatBytes(total.Up) }}</dd></div>
              <div><dt>下行</dt><dd class="num">{{ formatBytes(total.Down) }}</dd></div>
              <div><dt>计费流量</dt><dd class="num">{{ formatBytes(total.Billed) }}</dd></div>
              <div><dt>原始流量</dt><dd class="num">{{ formatBytes(total.Raw) }}</dd></div>
              <div><dt>新建连接</dt><dd class="num">{{ total.Conns.toLocaleString() }}</dd></div>
              <div>
                <dt>建连失败率</dt>
                <dd class="num" :class="{ warn: (total.failPct ?? 0) >= 5 }">{{ total.failPct === null ? '—' : total.failPct.toFixed(1) + '%' }}</dd>
              </div>
            </dl>
          </div>
        </template>
      </div>
    </div>

    <section v-if="!tooLong && !error && !singleDay" class="panel section">
      <div class="section-head">
        <h3>逐日明细</h3>
        <span class="muted">点击某一天查看当天逐小时流量</span>
      </div>
      <NDataTable
        :columns="dayColumns" :data="dayRows" :loading="loading" :row-key="(r: TrafficPoint) => r.Time" :row-props="dayRowProps"
        :pagination="pageOf(dayRows.length)" :bordered="false" :scroll-x="820" size="small"
      />
    </section>

    <section v-if="!tooLong && !error && !filter.ruleId && (loading || ruleRows.length)" class="panel section">
      <div class="section-head">
        <h3>按规则</h3>
        <span class="muted">该时间段内有流量的规则，按计费流量排序</span>
      </div>
      <NDataTable
        :columns="ruleColumns" :data="ruleRows" :loading="loading" :row-key="(r: RuleRow) => r.key"
        :pagination="pageOf(ruleRows.length)" :bordered="false" :scroll-x="680" size="small"
      />
    </section>
  </div>
</template>

<style scoped>
.filters { flex: 1 1 560px; min-width: 0; display: flex; flex-wrap: wrap; gap: 10px; }
.filters > * { flex: 1 1 160px; min-width: 0; max-width: 260px; }
.filters > .f-date { flex: 1 1 260px; max-width: 300px; }
.body { padding: 18px 20px 20px; }
.scope { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 12px; margin-bottom: 14px; font-size: 14px; }
.scope .muted { font-size: 12.5px; }
.sum-body { display: grid; grid-template-columns: minmax(0, 1fr) 280px; gap: 24px; align-items: stretch; }
.chart { min-width: 0; }
.sum { display: grid; grid-template-columns: 1fr 1fr; column-gap: 16px; margin: 0; align-content: start; border-left: 1px solid var(--line); padding-left: 20px; }
.sum > div { padding: 10px 0; border-bottom: 1px solid var(--line); min-width: 0; }
.sum > div:nth-last-child(-n + 2) { border-bottom: none; }
.sum dt { font-size: 12px; color: var(--text-3); }
.sum dd { margin: 4px 0 0; font-size: 17px; font-weight: 600; white-space: nowrap; }
.warn, .section :deep(.warn) { color: var(--alert); }
.section { margin-top: 16px; overflow: hidden; }
.section-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 12px; padding: 16px 20px 10px; }
.section-head h3 { margin: 0; font-size: 15px; font-weight: 700; }
.section-head span { font-size: 12.5px; }
/* 表格首尾列与标题对齐 */
.section :deep(.n-data-table-th:first-child), .section :deep(.n-data-table-td:first-child) { padding-left: 20px; }
.section :deep(.n-data-table-th:last-child), .section :deep(.n-data-table-td:last-child) { padding-right: 20px; }
@media (max-width: 900px) {
  .sum-body { grid-template-columns: 1fr; }
  .sum { border-left: none; padding-left: 0; grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .sum > div:nth-last-child(-n + 3) { border-bottom: none; }
}
@media (max-width: 560px) {
  .filters > *, .filters > .f-date { max-width: none; flex-basis: 100%; }
  .body { padding: 14px 16px 16px; }
  .sum { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .sum > div:nth-last-child(3) { border-bottom: 1px solid var(--line); }
  .sum dd { font-size: 15px; }
  .section-head { padding: 14px 16px 8px; }
}
</style>
