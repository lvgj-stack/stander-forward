<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NButton, NDataTable, NDatePicker, NIcon, NInput, NInputGroup, NInputGroupLabel, NInputNumber, NModal, NForm, NFormItem, NSelect, NPopconfirm, NSpace,
  NTag, NTooltip, NSpin, NAlert, NResult, useMessage, type DataTableColumns, type FormInst, type FormRules, type SelectOption,
} from 'naive-ui'
import { Plus, Search, Refresh, Pencil, Trash, Bolt, Route, FilterOff, PlayerPause, PlayerPlay, World, Robot } from '@vicons/tabler'
import dayjs, { type Dayjs } from 'dayjs'
import { chainApi, domainApi, nodeApi, RULE_DIRECT, RULE_ORDER_RANGE_TRAFFIC, ruleApi, standerUserApi, statsApi, type RuleStatus } from '@/api'
import type { Chain, Rule, RuleDomain, RuleStats, StanderNode, StanderUser, TestRuleResult } from '@/api/types'
import RuleAssistant from '@/components/RuleAssistant.vue'
import RuleDomains from '@/components/RuleDomains.vue'
import { useUserStore } from '@/stores/user'
import { useTable } from '@/composables/useTable'
import { failRate, formatBytes, formatRate, formatTime, fromNow, nodeAddress } from '@/utils/format'
import RoutePath from '@/components/RoutePath.vue'
import PingResult from '@/components/PingResult.vue'
import EmptyState from '@/components/EmptyState.vue'
import CopyText from '@/components/CopyText.vue'

const message = useMessage()
const route = useRoute()
const router = useRouter()
const user = useUserStore()
const bindingRule = ref<Rule | null>(null)
const bindings = ref<RuleDomain[]>([])
const narrow = window.matchMedia('(max-width: 650px)')
const compact = ref(narrow.matches)
const syncWidth = () => { compact.value = narrow.matches }
narrow.addEventListener('change', syncWidth)
onBeforeUnmount(() => narrow.removeEventListener('change', syncWidth))

function closeBinding() {
  bindingRule.value = null
  if (route.query.bindRule) router.replace({ name: 'rules', query: { ...route.query, bindRule: undefined } })
}

function bindingButton(r: Rule) {
  if (!user.isAdmin) return null
  const list = bindings.value.filter(b => b.RuleId === r.id)
  const label = list.length ? list[0].Name + (list.length > 1 ? ' +' + (list.length - 1) : '') : '绑定域名'
  return h(NButton, {
    text: true, size: 'tiny', class: 'bind-domain', title: label,
    type: list.some(b => b.Stale || b.State !== 'active') ? 'warning' : 'primary',
    onClick: () => { bindingRule.value = r },
  }, { icon: () => h(NIcon, { component: World }), default: () => label })
}

async function openBinding(id: number) {
  try {
    const result = await ruleApi.list({ RuleId: id })
    const rule = result.pageData?.find(r => r.id === id)
    if (!rule) return message.warning('未找到关联规则，请刷新后重试')
    if (user.isAdmin) bindingRule.value = rule
  } catch (e: any) {
    message.error(e.message)
  }
}
const sort = ref<{ OrderBy?: string; Asc?: boolean }>({})

/* ---------- 筛选（spec 0014） ---------- */
const emptyFilter = () => ({
  name: '',
  nodeId: null as number | null,
  chainId: null as number | null, // RULE_DIRECT 表示只看直连
  port: null as number | null,
  remoteAddr: '',
  userId: null as number | null,
  status: null as RuleStatus | null, // spec 0021
})
const filter = reactive(emptyFilter())
const statusOptions: SelectOption[] = [
  { label: '运行中', value: 'running' },
  { label: '已暂停', value: 'paused' },
]
const filtered = computed(() => Object.entries(emptyFilter()).some(([k, v]) => filter[k as keyof typeof filter] !== v))

/* ---------- 流量时间范围（spec 0018）：不算筛选，不影响「重置」 ---------- */
type RangeKey = '24h' | 'today' | 'yesterday' | '7d' | '30d' | 'month' | 'lastMonth' | 'custom'
const MAX_DAYS = 90 // 小时表保留 90 天
const today = () => dayjs().startOf('day')
/** 按本地自然日的预设：[开始日, 结束日]（含） */
const DAY_PRESETS: Record<Exclude<RangeKey, '24h' | 'custom'>, () => [Dayjs, Dayjs]> = {
  today: () => [today(), today()],
  yesterday: () => [today().subtract(1, 'day'), today().subtract(1, 'day')],
  '7d': () => [today().subtract(6, 'day'), today()],
  '30d': () => [today().subtract(29, 'day'), today()],
  month: () => [today().startOf('month'), today()],
  lastMonth: () => {
    const m = today().subtract(1, 'month')
    return [m.startOf('month'), m.endOf('month').startOf('day')]
  },
}
const rangeOptions: SelectOption[] = [
  { label: '近 24 小时', value: '24h' },
  { label: '今天', value: 'today' },
  { label: '昨天', value: 'yesterday' },
  { label: '近 7 天', value: '7d' },
  { label: '近 30 天', value: '30d' },
  { label: '本月', value: 'month' },
  { label: '上月', value: 'lastMonth' },
  { label: '自定义', value: 'custom' },
]
const rangeKey = ref<RangeKey>('24h')
const customRange = ref<[number, number]>([today().subtract(6, 'day').valueOf(), today().valueOf()])
const dateDisabled = (ts: number) => ts > today().endOf('day').valueOf() || ts < today().subtract(MAX_DAYS - 1, 'day').valueOf()

/** 查询用的 [From, To)（Unix 秒），每次加载时现算：「近 24 小时」随时间滚动，To 缺省即到当前小时末尾 */
function rangeSpan(): { From: number; To?: number } {
  if (rangeKey.value === '24h') return { From: dayjs().startOf('hour').subtract(23, 'hour').unix() }
  const [a, b] = rangeKey.value === 'custom'
    ? customRange.value.map((v) => dayjs(v).startOf('day'))
    : DAY_PRESETS[rangeKey.value]()
  return { From: a.unix(), To: b.add(1, 'day').unix() }
}
const rangeLabel = computed(() => {
  if (rangeKey.value !== 'custom') return String(rangeOptions.find((o) => o.value === rangeKey.value)?.label)
  const fmt = (d: Dayjs) => d.format(d.year() === dayjs().year() ? 'MM-DD' : 'YYYY-MM-DD')
  const [a, b] = customRange.value.map((v) => dayjs(v))
  return a.isSame(b, 'day') ? fmt(a) : `${fmt(a)} ~ ${fmt(b)}`
})
watch([rangeKey, customRange], () => search())

// 规则在所选时间段的汇总与实时状态（spec 0011 / 0018）：与列表并行请求、同一个 [From, To)，一起更新；
// 统计接口失败时为 null（流量列显示「—」），不影响列表。shownRange 是当前数据对应的时间段名称。
const ruleStats = ref<Map<number, RuleStats> | null>(null)
const shownRange = ref(rangeLabel.value)
let statsSeq = 0 // 与 useTable 一样只采用最后一次加载（useTable 每次加载调用一次 fetcher，两边序号同步）

const { rows, loading, pagination, load, search } = useTable<Rule>(async (PageNo, PageSize) => {
  const my = ++statsSeq
  const span = rangeSpan()
  const label = rangeLabel.value
  const [page, stats, domains] = await Promise.all([
    ruleApi.list({
      PageNo,
      PageSize,
      ...sort.value,
      ...(sort.value.OrderBy === RULE_ORDER_RANGE_TRAFFIC ? span : {}),
      RuleName: filter.name.trim() || undefined,
      NodeId: filter.nodeId ?? undefined,
      ChainId: filter.chainId ?? undefined,
      ListenPort: filter.port ?? undefined,
      RemoteAddr: filter.remoteAddr.trim() || undefined,
      UserId: user.isAdmin ? filter.userId ?? undefined : undefined,
      Status: filter.status ?? undefined,
    }),
    statsApi.rules(span).catch(() => null),
    user.isAdmin ? domainApi.bindings().catch(() => null) : null,
  ])
  if (my === statsSeq) {
    bindings.value = domains?.Bindings || []
    ruleStats.value = stats ? new Map(stats.map((s) => [s.RuleId, s])) : null
    shownRange.value = label
  }
  return page
})

function resetFilter() {
  Object.assign(filter, emptyFilter())
  search()
}

// 下拉选项：页面加载时取一次；失败时选项为空，不影响列表本身
const filterChains = ref<Chain[]>([])
const filterUsers = ref<StanderUser[]>([])
async function loadFilterOptions() {
  const [chains, users] = await Promise.all([
    chainApi.list({ PageNo: -1 }).then((r) => r.pageData || []).catch(() => []),
    user.isAdmin
      ? standerUserApi.list({ PageNo: 1, PageSize: 1000 }).then((r) => r.pageData || []).catch(() => [])
      : Promise.resolve([] as StanderUser[]),
  ])
  filterChains.value = chains
  filterUsers.value = users
}
const nodeFilterOptions = computed<SelectOption[]>(() =>
  ruleNodes.value.map((n) => ({ label: n.nodeName || `#${n.id}`, value: n.id })),
)
const chainFilterOptions = computed<SelectOption[]>(() => [
  { label: '直连', value: RULE_DIRECT },
  ...filterChains.value.map((c) => ({ label: `${c.chainName} · ${c.protocol}`, value: c.id })),
])
const userFilterOptions = computed<SelectOption[]>(() =>
  filterUsers.value.map((u) => ({ label: u.username || `#${u.id}`, value: u.id })),
)

/** 流量占比条：以本页所选时间段计费流量最大的规则为满格，便于一眼比较；有流量的至少露出一点 */
const maxTraffic = computed(() => Math.max(0, ...rows.value.map((r) => ruleStats.value?.get(r.id)?.Billed || 0)))
function trafficShare(t?: number) {
  if (!t || !maxTraffic.value) return 0
  return Math.max(t / maxTraffic.value, 0.03)
}

function statsLine(k: string, v: string) {
  return h('div', { style: 'display:flex;justify-content:space-between;gap:16px' }, [h('span', k), h('b', v)])
}

function onSorter(s: { columnKey: string; order: 'ascend' | 'descend' | false } | null) {
  if (!s || !s.order) sort.value = {}
  else sort.value = { OrderBy: s.columnKey === 'traffic' ? RULE_ORDER_RANGE_TRAFFIC : s.columnKey === 'listenPort' ? 'listen_port' : 'created_at', Asc: s.order === 'ascend' }
  search()
}

/* ---------- 表单（新建 / 编辑） ---------- */
const show = ref(false)
const saving = ref(false)
const editing = ref<Rule | null>(null)
const formRef = ref<FormInst | null>(null)
// 规则可以建在入口节点上，也可以建在出口节点上（同样可选直连或隧道），所以取全部节点
const ruleNodes = ref<StanderNode[]>([])
const nodeChains = ref<Chain[]>([])
const chainsLoading = ref(false)
const form = reactive({
  RuleName: '',
  NodeId: null as number | null,
  ChainId: 0 as number,
  ListenPort: null as number | null,
  RemoteAddr: '',
})
const formRules: FormRules = {
  RuleName: { required: true, message: '请输入规则名称', trigger: 'blur' },
  NodeId: { required: true, type: 'number', message: '请选择入口节点', trigger: 'change' },
  ListenPort: { required: true, type: 'number', message: '请输入监听端口', trigger: 'blur' },
  RemoteAddr: {
    required: true,
    trigger: 'blur',
    validator: (_r, v: string) => {
      if (!v) return new Error('请输入目标地址')
      if (!/^(\[[0-9a-fA-F:]+\]|[^\s:]+):\d{1,5}$/.test(v.trim())) return new Error('格式应为 host:port，IPv6 需写成 [addr]:port')
      return true
    },
  },
}

const nodeOption = (n: StanderNode): SelectOption => ({
  label: `${n.nodeName}${nodeAddress(n) ? ' · ' + nodeAddress(n) : '（未接入）'}`,
  value: n.id,
  disabled: !nodeAddress(n),
})
const ruleNodeOptions = computed<SelectOption[]>(() =>
  [
    { type: 'group', label: '入口节点', key: 'inbound', children: ruleNodes.value.filter((n) => n.nodeType !== 'outbound').map(nodeOption) },
    { type: 'group', label: '出口节点', key: 'outbound', children: ruleNodes.value.filter((n) => n.nodeType === 'outbound').map(nodeOption) },
  ].filter((g) => g.children.length),
)
const selectedNode = computed(() => ruleNodes.value.find((n) => n.id === form.NodeId))
const chainLabel = (c: Chain) =>
  `${c.chainName} · ${c.protocol} · ${c.node?.nodeName ?? ruleNodes.value.find((n) => n.id === c.nodeId)?.nodeName ?? ''}`
const chainOptions = computed<SelectOption[]>(() => {
  // 隧道落在规则所在节点上等于绕回自己，不提供（编辑时保留规则当前的隧道）
  const list = nodeChains.value
    .filter((c) => c.nodeId !== form.NodeId || c.id === editing.value?.chainId)
    .map((c) => ({ label: chainLabel(c), value: c.id }))
  // 当前隧道可能已不在可选范围内（如管理员限制了该入口的可选出口，spec 0020）：仍显示它，不改隧道就能照常保存
  const cur = editing.value?.chain
  if (cur?.id && !list.some((o) => o.value === cur.id)) list.unshift({ label: `${chainLabel(cur)}（当前）`, value: cur.id })
  return [{ label: '不使用隧道（直连目标）', value: 0, disabled: !!editing.value }, ...list]
})
const selectedChain = computed(() =>
  nodeChains.value.find((c) => c.id === form.ChainId) ??
  (form.ChainId && editing.value?.chain?.id === form.ChainId ? editing.value.chain : undefined),
)

watch(
  () => form.NodeId,
  async (id) => {
    nodeChains.value = []
    if (!editing.value) form.ChainId = 0 // 换了节点，之前选的隧道不一定还可用
    if (!id) return
    chainsLoading.value = true
    try {
      nodeChains.value = (await nodeApi.chains(id)) || []
    } catch {
      nodeChains.value = []
    } finally {
      chainsLoading.value = false
    }
  },
)

async function loadRuleNodes() {
  try {
    ruleNodes.value = (await nodeApi.list({ PageNo: -1 })).pageData || []
  } catch (e: any) {
    message.error(e.message)
  }
}

function openCreate() {
  editing.value = null
  Object.assign(form, { RuleName: '', NodeId: null, ChainId: 0, ListenPort: null, RemoteAddr: '' })
  show.value = true
  loadRuleNodes()
}
function openEdit(r: Rule) {
  editing.value = r
  Object.assign(form, {
    RuleName: r.ruleName || '',
    NodeId: r.nodeId ?? null,
    ChainId: r.chainId || 0,
    ListenPort: r.listenPort ?? null,
    RemoteAddr: r.remoteAddr || '',
  })
  show.value = true
  loadRuleNodes()
}

async function submit(bind = false) {
  if (saving.value) return
  try { await formRef.value?.validate() } catch { return }
  saving.value = true
  try {
    if (editing.value) {
      await ruleApi.modify({
        ID: editing.value.id,
        RuleName: form.RuleName,
        ListenPort: form.ListenPort!,
        RemoteAddr: form.RemoteAddr.trim(),
        ChainId: form.ChainId || undefined,
      })
      message.success('规则已更新')
    } else {
      const created = await ruleApi.add({
        RuleName: form.RuleName,
        NodeId: form.NodeId!,
        ListenPort: form.ListenPort!,
        RemoteAddr: form.RemoteAddr.trim(),
        ChainId: form.ChainId || 0,
        ChainType: selectedChain.value?.protocol || 'TCP',
      })
      message.success('规则已创建，转发已生效')
      if (bind && created?.RuleId && user.isAdmin) openBinding(created.RuleId)
    }
    show.value = false
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}

/* ---------- 暂停 / 启动（spec 0021） ---------- */
const toggling = reactive(new Set<number>()) // 正在暂停 / 启动的规则，按钮显示加载中
async function setPaused(r: Rule, paused: boolean) {
  toggling.add(r.id)
  try {
    await (paused ? ruleApi.pause(r.id) : ruleApi.resume(r.id))
    message.success(paused ? `已暂停，端口 ${r.listenPort} 停止转发` : `已启动，端口 ${r.listenPort} 恢复转发`)
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    toggling.delete(r.id)
  }
}

async function remove(r: Rule) {
  try {
    await ruleApi.remove(r.id)
    message.success('已删除')
    load()
  } catch (e: any) {
    message.error(e.message)
  }
}

/* ---------- 测速 ---------- */
const testing = ref<{ rule: Rule; loading: boolean; result?: TestRuleResult; error?: string } | null>(null)
async function test(r: Rule) {
  testing.value = { rule: r, loading: true }
  try {
    const result = await ruleApi.test(r.id)
    if (testing.value?.rule.id === r.id) testing.value = { rule: r, loading: false, result }
  } catch (e: any) {
    if (testing.value?.rule.id === r.id) testing.value = { rule: r, loading: false, error: e.message }
  }
}

const entryAddr = (r: Rule) => nodeAddress(r.node)

const columns = computed<DataTableColumns<Rule>>(() => [
  {
    title: '规则',
    key: 'ruleName',
    width: 210,
    render: (r) =>
      h('div', [
        h('div', { class: 'cell-title rule-title' }, [
          h('span', { class: 'rule-name' }, r.ruleName || `#${r.id}`),
          r.paused ? h(NTag, { size: 'tiny', type: 'warning', bordered: false }, () => '已暂停') : null,
        ]),
        h('div', { class: 'cell-sub' }, [
          entryAddr(r)
            ? h(CopyText, { text: `${entryAddr(r)}:${r.listenPort}`, display: `${entryAddr(r)}:${r.listenPort}` })
            : `端口 ${r.listenPort}`,
        ]),
        bindingButton(r),
      ]),
  },
  {
    // 不设宽度：固定布局下吃掉剩余宽度（scroll-x 保证至少约 530px，放得下常见的「入口 ━ 隧道 ━ 目标」），超长目标地址截断
    title: '链路',
    key: 'path',
    render: (r) =>
      h(RoutePath, {
        entry: r.node?.nodeName || `#${r.nodeId}`,
        entryAddr: entryAddr(r),
        port: r.listenPort,
        chain: r.chain?.id ? r.chain.chainName : undefined,
        chainProto: r.chain?.id ? r.chain.protocol || r.protocol : undefined,
        target: r.remoteAddr,
      }),
  },
  {
    // 所选时间段的计费流量（spec 0018），排序也按它；累计计费流量在悬浮提示里
    title: () => h('span', { class: 'traffic-th' }, ['流量', h('span', { class: 'traffic-th-range' }, ` · ${shownRange.value}`)]),
    key: 'traffic',
    width: 210,
    sorter: true,
    render: (r) => {
      const stats = ruleStats.value
      const s = stats?.get(r.id)
      const has = !!s && (s.Raw > 0 || s.Conns > 0)
      const fail = has ? failRate(s.DialFails, s.Conns) : null
      const cell = h('div', { class: 'traffic' }, [
        h('div', { class: 'traffic-head' }, [
          h('span', { class: 'traffic-total' }, stats ? formatBytes(s?.Billed) : '—'),
          fail !== null && fail >= 5 ? h('span', { class: 'traffic-fail' }, `失败 ${fail.toFixed(fail >= 10 ? 0 : 1)}%`) : null,
        ]),
        h('div', { class: 'traffic-bar' }, h('i', { style: { width: `${trafficShare(s?.Billed) * 100}%` } })),
        h('div', { class: 'traffic-day' }, !has ? '—' : s.Up || s.Down ? `↑${formatBytes(s.Up, 1)} ↓${formatBytes(s.Down, 1)}` : formatBytes(s.Raw, 1)),
      ])
      return h(NTooltip, null, {
        trigger: () => cell,
        default: () =>
          h('div', { style: 'min-width:200px' }, [
            h('div', { style: 'margin-bottom:4px;opacity:.7' }, stats ? shownRange.value : '时间段统计暂不可用'),
            ...(has
              ? [
                  statsLine('上行', formatBytes(s.Up)),
                  statsLine('下行', formatBytes(s.Down)),
                  s.Raw > s.Up + s.Down ? statsLine('未拆分（旧版 agent）', formatBytes(s.Raw - s.Up - s.Down)) : null,
                  statsLine('计费', formatBytes(s.Billed)),
                  statsLine('新建连接', String(s.Conns)),
                  statsLine('峰值并发', String(s.PeakConns)),
                  statsLine('建连失败', fail === null ? '—' : `${s.DialFails}（${fail.toFixed(1)}%）`),
                  statsLine('平均建连', s.AvgDialMs ? `${s.AvgDialMs} ms` : '—'),
                ]
              : stats ? [h('div', '该时间段没有流量')] : []),
            h('div', { style: 'height:1px;margin:6px 0;background:currentColor;opacity:.2' }),
            statsLine('累计计费（创建以来）', formatBytes(r.traffic)),
          ]),
      })
    },
  },
  {
    title: '实时',
    key: 'live',
    width: 140,
    render: (r) => {
      if (r.paused) {
        return h('div', { class: 'live idle' }, [h('span', { class: 'status-dot off' }), h('div', { class: 'live-conns' }, '已暂停')])
      }
      const s = ruleStats.value?.get(r.id)
      if (!s?.UpdatedAt) return h('span', { class: 'muted' }, '—')
      const conns = s.ActiveConns + s.UDPSessions
      return h(NTooltip, null, {
        trigger: () =>
          h('div', { class: ['live', { idle: conns <= 0 }] }, [
            h('span', { class: ['status-dot', conns > 0 ? 'on' : 'off'] }),
            h('div', [
              h('div', { class: 'live-conns' }, `${conns} 连接`),
              h('div', { class: 'live-rate' }, formatRate(s.UpRate + s.DownRate)),
            ]),
          ]),
        default: () =>
          h('div', { style: 'min-width:160px' }, [
            statsLine('TCP 连接', String(s.ActiveConns)),
            statsLine('UDP 会话', String(s.UDPSessions)),
            statsLine('上行速率', formatRate(s.UpRate)),
            statsLine('下行速率', formatRate(s.DownRate)),
            statsLine('更新于', fromNow(s.UpdatedAt)),
          ]),
      })
    },
  },
  {
    title: '创建',
    key: 'createdAt',
    width: 100,
    sorter: true,
    render: (r) =>
      h(NTooltip, null, { trigger: () => h('span', { class: 'muted' }, fromNow(r.createdAt)), default: () => formatTime(r.createdAt) }),
  },
  {
    title: '操作',
    key: 'actions',
    width: user.detail?.assistant ? 372 : 292, // 诊断 / 测速 / 暂停或启动 / 编辑 / 删除，内容约 266px + 单元格左右内边距
    fixed: compact.value ? undefined : 'right',
    render: (r) =>
      h(NSpace, { size: 4, wrap: false }, () => [
        h(NButton, { size: 'small', quaternary: true, type: 'primary', onClick: () => test(r) }, { icon: () => h(NIcon, { component: Bolt }), default: () => '测速' }),
        user.detail?.assistant
          ? h(
              NButton,
              { size: 'small', quaternary: true, type: 'info', onClick: () => router.replace({ query: { ...route.query, assistant: r.id, run: undefined } }) },
              { icon: () => h(NIcon, { component: Robot }), default: () => 'AI 诊断' },
            )
          : null,
        r.paused
          ? h(NButton, { size: 'small', quaternary: true, type: 'success', loading: toggling.has(r.id), onClick: () => setPaused(r, false) }, {
              icon: () => h(NIcon, { component: PlayerPlay }),
              default: () => '启动',
            })
          : h(NPopconfirm, { onPositiveClick: () => setPaused(r, true) }, {
              trigger: () =>
                h(NButton, { size: 'small', quaternary: true, loading: toggling.has(r.id) }, {
                  icon: () => h(NIcon, { component: PlayerPause }),
                  default: () => '暂停',
                }),
              default: () => `暂停规则「${r.ruleName}」？端口 ${r.listenPort} 将立即停止转发，配置与流量统计保留，可随时启动`,
            }),
        h(NButton, { size: 'small', quaternary: true, onClick: () => openEdit(r) }, { icon: () => h(NIcon, { component: Pencil }), default: () => '编辑' }),
        h(NPopconfirm, { onPositiveClick: () => remove(r) }, {
          trigger: () => h(NButton, { size: 'small', quaternary: true, type: 'error' }, { icon: () => h(NIcon, { component: Trash }) }),
          default: () => (r.paused ? `删除已暂停的规则「${r.ruleName}」？` : `删除规则「${r.ruleName}」？端口 ${r.listenPort} 将立即停止转发`),
        }),
      ]),
  },
])

onMounted(() => {
  load()
  loadRuleNodes()
  loadFilterOptions()
  if (route.query.create) openCreate()
  else if (user.isAdmin && Number(route.query.bindRule)) openBinding(Number(route.query.bindRule))
})
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>转发规则</h1>
        <p>入口节点监听端口，可经隧道中转后转发到目标地址。流量按链路上节点倍率计费。</p>
      </div>
      <NSpace>
        <NButton v-if="user.detail?.assistant" @click="router.replace({ query: { ...route.query, assistant: 'fleet', run: undefined } })">
          AI 巡检
        </NButton>
        <NButton type="primary" @click="openCreate"><template #icon><NIcon :component="Plus" /></template>新建转发</NButton>
      </NSpace>
    </div>

    <div class="panel">
      <div class="toolbar">
        <div class="filters">
          <NInput v-model:value="filter.name" placeholder="规则名称" clearable class="f-text" @keyup.enter="search" @clear="search">
            <template #prefix><NIcon :component="Search" /></template>
          </NInput>
          <NSelect v-model:value="filter.nodeId" :options="nodeFilterOptions" placeholder="入口节点" filterable clearable class="f-select" @update:value="search" />
          <NSelect v-model:value="filter.chainId" :options="chainFilterOptions" placeholder="隧道 / 直连" filterable clearable class="f-select" @update:value="search" />
          <NInputNumber
            v-model:value="filter.port" placeholder="监听端口" :min="1" :max="65535" :show-button="false" :update-value-on-input="false"
            clearable class="f-port" @update:value="search"
          />
          <NInput v-model:value="filter.remoteAddr" placeholder="目标地址" clearable class="f-text mono" @keyup.enter="search" @clear="search" />
          <NSelect v-if="user.isAdmin" v-model:value="filter.userId" :options="userFilterOptions" placeholder="所属用户" filterable clearable class="f-select" @update:value="search" />
          <NSelect v-model:value="filter.status" :options="statusOptions" placeholder="状态" clearable class="f-status" @update:value="search" />
          <NInputGroup class="f-range">
            <NInputGroupLabel>流量</NInputGroupLabel>
            <NSelect v-model:value="rangeKey" :options="rangeOptions" :consistent-menu-width="false" aria-label="流量时间范围" />
          </NInputGroup>
          <NDatePicker
            v-if="rangeKey === 'custom'" v-model:value="customRange" type="daterange" :is-date-disabled="dateDisabled"
            :clearable="false" class="f-date"
          />
        </div>
        <NButton secondary @click="search">搜索</NButton>
        <NButton v-if="filtered" quaternary @click="resetFilter"><template #icon><NIcon :component="FilterOff" /></template>重置</NButton>
        <NButton quaternary @click="load"><template #icon><NIcon :component="Refresh" /></template></NButton>
      </div>
      <NDataTable
        remote
        :columns="columns"
        :data="rows"
        :loading="loading"
        :pagination="pagination"
        :row-key="(r: Rule) => r.id"
        :row-class-name="(r: Rule) => (r.paused ? 'row-paused' : '')"
        :bordered="false"
        :scroll-x="user.detail?.assistant ? 1562 : 1482"
        table-layout="fixed"
        @update:sorter="onSorter"
      >
        <template #empty>
          <EmptyState v-if="filtered" :icon="Search" title="没有符合条件的规则" desc="换个条件试试，或清空全部筛选">
            <NButton size="small" @click="resetFilter">重置筛选</NButton>
          </EmptyState>
          <EmptyState v-else :icon="Route" title="还没有转发规则" desc="选择入口节点和端口，填写目标地址即可开始转发">
            <NButton type="primary" size="small" @click="openCreate">新建转发</NButton>
          </EmptyState>
        </template>
      </NDataTable>
    </div>

    <RuleDomains v-if="user.isAdmin && bindingRule" :rule="bindingRule" @close="closeBinding" @change="load" />

    <!-- 新建 / 编辑 -->
    <NModal v-model:show="show" preset="card" :title="editing ? '编辑转发规则' : '新建转发规则'" style="width: 600px; max-width: 94vw" :mask-closable="!saving">
      <NForm ref="formRef" :model="form" :rules="formRules" label-placement="top">
        <NFormItem label="规则名称" path="RuleName"><NInput v-model:value="form.RuleName" placeholder="例如：游戏加速-东京" /></NFormItem>
        <div class="row2">
          <NFormItem label="入口节点" path="NodeId">
            <NSelect v-model:value="form.NodeId" :options="ruleNodeOptions" filterable placeholder="选择入口节点" :disabled="!!editing" />
          </NFormItem>
          <NFormItem label="监听端口" path="ListenPort">
            <NInputNumber v-model:value="form.ListenPort" :min="1" :max="65535" :show-button="false" placeholder="1-65535" style="width: 100%" />
          </NFormItem>
        </div>
        <NFormItem label="中转隧道">
          <NSelect v-model:value="form.ChainId" :options="chainOptions" :loading="chainsLoading" :disabled="!form.NodeId" placeholder="先选择入口节点" />
        </NFormItem>
        <NFormItem label="目标地址" path="RemoteAddr">
          <NInput v-model:value="form.RemoteAddr" placeholder="例如 203.0.113.8:443 或 example.com:443" class="mono" />
        </NFormItem>
      </NForm>
      <div class="preview">
        <div class="muted" style="font-size: 12px; margin-bottom: 8px">链路预览</div>
        <RoutePath
          :entry="selectedNode?.nodeName || '入口节点'"
          :entry-addr="nodeAddress(selectedNode)"
          :port="form.ListenPort || undefined"
          :chain="selectedChain?.chainName"
          :chain-proto="selectedChain?.protocol"
          :target="form.RemoteAddr || '目标地址'"
          wrap
        />
      </div>
      <NAlert v-if="editing?.paused" type="warning" :bordered="false" style="margin-top: 12px; font-size: 12.5px">
        该规则已暂停：保存只更新配置，不会自动启动；启动后按新配置转发。
      </NAlert>
      <NAlert v-if="editing" type="default" :bordered="false" style="margin-top: 12px; font-size: 12.5px">
        入口节点不可修改；如需改为直连，请删除后重建。
      </NAlert>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="show = false">取消</NButton>
          <NButton v-if="!editing && user.isAdmin" type="primary" secondary :disabled="saving" @click="submit(true)">创建并绑定域名</NButton>
          <NButton type="primary" :loading="saving" @click="submit()">{{ editing ? '保存' : '创建并生效' }}</NButton>
        </NSpace>
      </template>
    </NModal>

    <!-- 测速 -->
    <NModal :show="!!testing" preset="card" :title="`链路测速：${testing?.rule.ruleName ?? ''}`" style="width: 680px; max-width: 95vw"
      @update:show="(v: boolean) => !v && (testing = null)">
      <div v-if="testing?.loading" class="testing">
        <NSpin size="large" />
        <div class="muted">正在从各节点发起 TCP 探测…</div>
      </div>
      <NResult v-else-if="testing?.error" status="error" title="测速失败" :description="testing.error" size="small" />
      <PingResult v-else-if="testing?.result" :result="testing.result" :entry="testing.rule.node?.nodeName || ''" />
      <template #footer>
        <NSpace justify="end">
          <NButton :disabled="testing?.loading" @click="testing && test(testing.rule)">
            <template #icon><NIcon :component="Refresh" /></template>重新测速
          </NButton>
        </NSpace>
      </template>
    </NModal>
    <RuleAssistant v-if="user.detail?.assistant && (route.query.assistant === 'fleet' || Number(route.query.assistant) > 0)" :writable="route.query.assistant !== 'fleet' && user.detail.assistant === 'propose'" :key="String(route.query.assistant)"
      :rule-id="route.query.assistant === 'fleet' ? 0 : Number(route.query.assistant)" :rule="rows.find((r) => r.id === Number(route.query.assistant)) ?? null" @changed="load" />
  </div>
</template>

<style scoped>
/* 表格单元格由 NDataTable 渲染，需 :deep 才能命中 */
.panel :deep(.traffic) { width: 100%; max-width: 172px; }
.panel :deep(.traffic-head) { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; }
.panel :deep(.traffic-total) { font-family: var(--font-mono); font-size: 14px; font-weight: 700; font-variant-numeric: tabular-nums; color: var(--text-1); }
.panel :deep(.traffic-fail) { font-size: 11px; font-weight: 600; color: var(--alert); white-space: nowrap; }
.panel :deep(.traffic-bar) { height: 4px; margin: 6px 0 5px; border-radius: 2px; background: var(--surface-2); overflow: hidden; }
.panel :deep(.traffic-bar i) { display: block; height: 100%; border-radius: 2px; background: var(--signal); }
.panel :deep(.traffic-day) { font-family: var(--font-mono); font-size: 11.5px; color: var(--text-2); white-space: nowrap; }
.panel :deep(.live) { display: grid; grid-template-columns: auto 1fr; align-items: start; font-family: var(--font-mono); font-size: 12px; line-height: 1.55; }
.panel :deep(.live .status-dot) { margin: 5px 10px 0 2px; }
.panel :deep(.live-conns) { font-weight: 700; color: var(--text-1); }
.panel :deep(.live-rate) { color: var(--text-2); }
.panel :deep(.live.idle .live-conns), .panel :deep(.live.idle .live-rate) { color: var(--text-3); font-weight: 500; }
/* 筛选区占满工具栏剩余宽度，控件按宽度自动换行；按钮留在右侧 */
.filters { flex: 1 1 560px; min-width: 0; display: flex; flex-wrap: wrap; gap: 10px; }
.filters > * { flex: 1 1 140px; min-width: 0; max-width: 240px; }
.filters > .f-port { flex: 0 1 110px; }
.filters > .f-status { flex: 0 1 120px; }
.filters > .f-range { flex: 0 1 190px; }
.filters > .f-date { flex: 1 1 240px; max-width: 280px; }
.panel :deep(.traffic-th) { white-space: normal; }
/* 已暂停（spec 0021）：名称旁打标签，链路 / 流量 / 时间弱化；名称与操作列保持原样 */
.panel :deep(.rule-title) { display: flex; align-items: center; gap: 6px; min-width: 0; }
.panel :deep(.rule-name) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.panel :deep(.rule-title .n-tag) { flex: none; }
.panel :deep(.bind-domain) { max-width: 100%; margin-top: 5px; }
.panel :deep(.bind-domain .n-button__content) { display: block; overflow: hidden; text-overflow: ellipsis; }
.panel :deep(.row-paused td:not(:first-child):not(:last-child) > *) { opacity: 0.5; }
.panel :deep(.traffic-th-range) { font-weight: 500; color: var(--text-3); }
.row2 { display: grid; grid-template-columns: 1fr 160px; gap: 12px; }
.preview { padding: 14px 16px; border-radius: 12px; border: 1px dashed var(--line); background: var(--surface-2); }
.testing { display: flex; flex-direction: column; align-items: center; gap: 14px; padding: 40px 0; }
@media (max-width: 560px) {
  .row2 { grid-template-columns: 1fr; }
  .filters > * { max-width: none; }
}
</style>
