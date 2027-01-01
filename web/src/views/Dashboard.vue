<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NButton, NIcon, NSkeleton, NTag, NTooltip } from 'naive-ui'
import { Route, Server, Plus, Calendar, Refresh, ChartArea } from '@vicons/tabler'
import RelayMap, { type MapRoute } from '@/components/RelayMap.vue'
import TrafficChart from '@/components/TrafficChart.vue'
import HourlyChart from '@/components/HourlyChart.vue'
import UsageRing from '@/components/UsageRing.vue'
import EmptyState from '@/components/EmptyState.vue'
import { chainApi, nodeApi, ruleApi, standerUserApi, statsApi } from '@/api'
import type { NodeOnline, NodeStatus, PlanInfo, Rule, StanderNode, TrafficPoint } from '@/api/types'
import { useUserStore } from '@/stores/user'
import { failRate, formatBytes, formatRate, formatTime, fromNow, isValidTime, nodeAddress, PLAN_STATUS_TAG } from '@/utils/format'
import dayjs from 'dayjs'

const user = useUserStore()
const router = useRouter()

const loading = ref(true)
const counts = ref({ rules: 0, nodes: 0, chains: 0 })
const topRules = ref<Rule[]>([])
const allRules = ref<Rule[]>([])
const totalTraffic = ref(0)
const nodes = ref<StanderNode[]>([])
const plan = ref<PlanInfo | null>(null)
const planLoading = ref(true)
const GB = 1024 ** 3
// 近 24 小时逐小时统计与节点运行状态（spec 0011）；控制面是旧版本时为 null，退回按地址判断接入
const hourly = ref<TrafficPoint[]>([])
const hourlyLoading = ref(true)
const nodeStatus = ref<Map<number, NodeStatus> | null>(null)

const greeting = computed(() => {
  const h = new Date().getHours()
  if (h < 6) return '夜深了'
  if (h < 12) return '早上好'
  if (h < 14) return '中午好'
  if (h < 18) return '下午好'
  return '晚上好'
})

const daily = computed(() => {
  if (!plan.value?.DailyTraffics?.length) return []
  const map = new Map(plan.value.DailyTraffics.map((d) => [dayjs(d.Date).format('MM-DD'), d.Bytes ?? d.Traffic * GB]))
  const out: { date: string; value: number }[] = []
  for (let i = 29; i >= 0; i--) {
    const k = dayjs().subtract(i, 'day').format('MM-DD')
    out.push({ date: k, value: map.get(k) ?? 0 })
  }
  return out
})

const maxRuleTraffic = computed(() => Math.max(1, ...topRules.value.map((r) => r.traffic || 0)))
// 节点状态：有运行指标的按最近上报判断；旧版 agent（unknown）或旧控制面退回「有地址即已接入」
function nodeState(n: StanderNode): NodeOnline {
  const s = nodeStatus.value?.get(n.id)
  if (s && s.Status !== 'unknown') return s.Status
  return nodeAddress(n) ? 'unknown' : 'offline'
}
const onlineNodes = computed(() => nodes.value.filter((n) => nodeState(n) !== 'offline').length)
function nodeSub(n: StanderNode) {
  const s = nodeStatus.value?.get(n.id)
  if (s && s.Status === 'online') {
    const parts = [`CPU ${s.CPUPercent.toFixed(0)}%`]
    if (s.MemTotal) parts.push(`内存 ${Math.round((s.MemUsed / s.MemTotal) * 100)}%`)
    parts.push(`↓${formatRate(s.RxRate)} ↑${formatRate(s.TxRate)}`)
    return parts.join(' · ')
  }
  if (s && s.Status === 'offline') return `离线，最近上报 ${fromNow(s.LastReportAt)}`
  return nodeAddress(n) || '等待 agent 接入'
}
// 是否绑定了套餐（spec 0013）：新控制面看 PlanId；旧控制面没有该字段，退回看套餐总量
const hasPlan = computed(() => {
  const p = plan.value
  if (!p) return false
  return p.PlanId !== undefined ? p.PlanId > 0 : !!(p.PlanBytes || p.PlanTraffic)
})
const exceeded = computed(() => plan.value?.Status === 'exceeded')
const usedBytes = computed(() => plan.value?.UsedBytes ?? (plan.value?.UsedTraffic ?? 0) * GB)
const planBytes = computed(() => plan.value?.PlanBytes ?? (plan.value?.PlanTraffic ?? 0) * GB)
const day = computed(() => {
  const sum = (k: keyof TrafficPoint) => hourly.value.reduce((s, p) => s + (p[k] as number), 0)
  const conns = sum('Conns')
  const fails = sum('DialFails')
  return {
    up: sum('Up'), down: sum('Down'), raw: sum('Raw'), billed: sum('Billed'), conns, fails,
    failPct: failRate(fails, conns),
    active: nodeStatus.value ? [...nodeStatus.value.values()].reduce((s, n) => s + (n.ActiveConns || 0) + (n.UDPSessions || 0), 0) : null,
  }
})
const daysLeft = computed(() => {
  if (!plan.value || !isValidTime(plan.value.ExpirationTime)) return null
  return dayjs(plan.value.ExpirationTime).diff(dayjs(), 'day')
})

const MAP_LIMIT = 8
const mapRoutes = computed<MapRoute[]>(() =>
  [...allRules.value]
    .sort((a, b) => (b.traffic || 0) - (a.traffic || 0))
    .slice(0, MAP_LIMIT)
    .map((r) => ({
      id: r.id,
      name: r.ruleName || `#${r.id}`,
      entryKey: r.nodeId ?? 0,
      entry: r.node?.nodeName || `节点 #${r.nodeId}`,
      port: r.listenPort,
      via: r.chain?.id ? { key: r.chain.id, name: r.chain.chainName || `#${r.chain.id}`, proto: r.chain.protocol || r.protocol } : undefined,
      target: r.remoteAddr || '—',
      traffic: r.traffic || 0,
    })),
)
const hovered = ref<MapRoute | null>(null)
// 窄屏用更窄的视图宽度，线路图文字才不会被缩得太小（容器内可横向滚动）
const narrowQuery = window.matchMedia('(max-width: 760px)')
const narrow = ref(narrowQuery.matches)
const onNarrow = (e: MediaQueryListEvent) => (narrow.value = e.matches)
narrowQuery.addEventListener('change', onNarrow)
onBeforeUnmount(() => narrowQuery.removeEventListener('change', onNarrow))
const lineClass = (r: Rule) => (!r.chain?.id ? 'direct' : (r.chain.protocol || r.protocol || '').toUpperCase() === 'TCP' ? 'tcp' : 'tls')

async function load() {
  loading.value = true
  planLoading.value = true
  const tasks = [
    ruleApi.list({ PageNo: -1, OrderBy: 'traffic' }).then((r) => {
      const all = r.pageData || []
      // PageNo=-1 时后端 total 不可靠（会带上负 offset），直接用返回条数
      counts.value.rules = all.length
      allRules.value = all
      totalTraffic.value = all.reduce((s, x) => s + (x.traffic || 0), 0)
      topRules.value = [...all].sort((a, b) => (b.traffic || 0) - (a.traffic || 0)).slice(0, 6)
    }),
    nodeApi.list({ PageNo: -1 }).then((r) => {
      nodes.value = r.pageData || []
      counts.value.nodes = nodes.value.length
    }),
    chainApi.list({ PageNo: 1, PageSize: 1 }).then((r) => (counts.value.chains = Number(r.total))),
    statsApi.nodes().then((l) => (nodeStatus.value = new Map(l.map((s) => [s.NodeId, s])))).catch(() => (nodeStatus.value = null)),
  ]
  hourlyLoading.value = true
  statsApi.series({ Hours: 24 })
    .then((p) => (hourly.value = p))
    .catch(() => (hourly.value = []))
    .finally(() => (hourlyLoading.value = false))
  Promise.allSettled(tasks).finally(() => (loading.value = false))
  if (user.detail) {
    standerUserApi
      .planInfo(user.detail.id)
      .then((p) => (plan.value = p))
      .catch(() => (plan.value = null))
      .finally(() => (planLoading.value = false))
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <section class="panel hero">
      <header class="hero-head">
        <div>
          <h1>{{ greeting }}，{{ user.displayName }}</h1>
          <p>{{ dayjs().format('M月D日 dddd') }}，{{ counts.rules }} 条转发线路在运行</p>
        </div>
        <div class="hero-actions">
          <NButton secondary @click="load">
            <template #icon><NIcon :component="Refresh" /></template>刷新
          </NButton>
          <NButton type="primary" @click="router.push({ name: 'rules', query: { create: '1' } })">
            <template #icon><NIcon :component="Plus" /></template>新建转发
          </NButton>
        </div>
      </header>

      <div class="map-wrap">
        <NSkeleton v-if="loading" height="300px" :sharp="false" />
        <RelayMap v-else-if="mapRoutes.length" :routes="mapRoutes" :width="narrow ? 720 : 1000" @hover="hovered = $event" />
        <EmptyState v-else :icon="Route" title="还没有转发线路" desc="新建一条规则，线路图会从入口节点画到目标地址">
          <NButton type="primary" size="small" @click="router.push({ name: 'rules', query: { create: '1' } })">新建转发</NButton>
        </EmptyState>
        <p v-if="counts.rules > MAP_LIMIT" class="map-note">图中显示流量最高的 {{ MAP_LIMIT }} 条线路</p>
      </div>

      <dl class="readouts">
        <div class="lead">
          <dt>{{ hovered ? hovered.name : '累计计费流量' }}</dt>
          <dd class="num">
            <NSkeleton v-if="loading" text style="width: 160px" />
            <template v-else>{{ formatBytes(hovered ? hovered.traffic : totalTraffic) }}</template>
          </dd>
        </div>
        <div>
          <dt>转发规则</dt>
          <dd class="num">{{ loading ? '–' : counts.rules }}</dd>
        </div>
        <div>
          <dt>节点在线</dt>
          <dd class="num">{{ loading ? '–' : onlineNodes }}<small>/{{ counts.nodes }}</small></dd>
        </div>
        <div>
          <dt>隧道</dt>
          <dd class="num">{{ loading ? '–' : counts.chains }}</dd>
        </div>
      </dl>
    </section>

    <section class="panel card day">
      <div class="card-head">
        <div>
          <h3>近 24 小时</h3>
          <span class="muted">逐小时上下行流量与新建连接</span>
        </div>
      </div>
      <div class="day-body">
        <div class="day-chart">
          <NSkeleton v-if="hourlyLoading" height="260px" :sharp="false" />
          <HourlyChart v-else-if="day.raw > 0 || day.conns > 0" :points="hourly" />
          <EmptyState v-else :icon="ChartArea" title="近 24 小时没有流量" desc="规则产生流量后，agent 每分钟上报一次" />
        </div>
        <dl class="day-sum">
          <div><dt>上行</dt><dd class="num">{{ formatBytes(day.up) }}</dd></div>
          <div><dt>下行</dt><dd class="num">{{ formatBytes(day.down) }}</dd></div>
          <div><dt>计费流量</dt><dd class="num">{{ formatBytes(day.billed) }}</dd></div>
          <div><dt>新建连接</dt><dd class="num">{{ day.conns.toLocaleString() }}</dd></div>
          <div>
            <dt>建连失败率</dt>
            <dd class="num" :class="{ warn: (day.failPct ?? 0) >= 5 }">{{ day.failPct === null ? '—' : day.failPct.toFixed(1) + '%' }}</dd>
          </div>
          <div><dt>当前连接</dt><dd class="num">{{ day.active ?? '—' }}</dd></div>
        </dl>
      </div>
    </section>

    <div class="grid-2">
      <section class="panel card">
        <div class="card-head">
          <div>
            <h3>近 30 天流量</h3>
            <span class="muted">每日计费流量</span>
          </div>
        </div>
        <NSkeleton v-if="planLoading" height="260px" :sharp="false" />
        <TrafficChart v-else-if="daily.length" :data="daily" :format="(v: number) => formatBytes(v, 1)" />
        <EmptyState v-else :icon="ChartArea" title="暂无流量数据" desc="账号尚未绑定套餐，或近 30 天没有产生流量" />
      </section>

      <section class="panel card plan">
        <div class="card-head">
          <div>
            <h3>我的套餐</h3>
            <span class="muted">流量配额与有效期</span>
          </div>
          <NTag v-if="hasPlan && plan?.PlanName" type="primary" :bordered="false" round>{{ plan.PlanName }}</NTag>
        </div>
        <NSkeleton v-if="planLoading" height="200px" :sharp="false" />
        <template v-else-if="hasPlan && plan">
          <div class="plan-body">
            <UsageRing :used="usedBytes" :total="planBytes" />
            <div class="plan-meta">
              <div class="kv">
                <span>本期已用</span>
                <b class="num">
                  <NTag v-if="exceeded" size="small" :type="PLAN_STATUS_TAG.exceeded.type" :bordered="false" style="margin-right: 6px">{{ PLAN_STATUS_TAG.exceeded.label }}</NTag>
                  {{ formatBytes(usedBytes) }}
                </b>
              </div>
              <div class="kv"><span>套餐总量</span><b class="num">{{ formatBytes(planBytes) }}</b></div>
              <div class="kv"><span>剩余</span><b class="num">{{ formatBytes(Math.max(planBytes - usedBytes, 0)) }}</b></div>
            </div>
          </div>
          <div class="plan-foot">
            <div>
              <NIcon :component="Calendar" />
              <template v-if="daysLeft !== null">
                {{ formatTime(plan.ExpirationTime, 'YYYY-MM-DD') }} 到期
                <NTag size="small" :type="daysLeft < 0 ? 'error' : daysLeft < 7 ? 'warning' : 'success'" :bordered="false">
                  {{ daysLeft < 0 ? '已过期' : `剩 ${daysLeft} 天` }}
                </NTag>
              </template>
              <template v-else>永不过期</template>
            </div>
            <div v-if="isValidTime(plan.ResetTrafficTime)" class="muted">{{ formatTime(plan.ResetTrafficTime, 'YYYY-MM-DD HH:mm') }} 重置流量</div>
          </div>
        </template>
        <EmptyState v-else :icon="Calendar" title="未绑定套餐" desc="管理员账号通常不绑定套餐，可在「用户与套餐」中为用户分配" />
      </section>
    </div>

    <div class="grid-2">
      <section class="panel card">
        <div class="card-head">
          <div>
            <h3>流量排行</h3>
            <span class="muted">按累计计费流量，颜色为线路协议</span>
          </div>
          <NButton text type="primary" @click="router.push({ name: 'rules' })">全部规则</NButton>
        </div>
        <NSkeleton v-if="loading" text :repeat="5" />
        <ol v-else-if="topRules.length" class="bars">
          <li v-for="r in topRules" :key="r.id" class="bar-row">
            <div class="bar-label">
              <span class="cell-title">{{ r.ruleName }}</span>
              <span class="mono muted">:{{ r.listenPort }} 到 {{ r.remoteAddr }}</span>
            </div>
            <NTooltip>
              <template #trigger>
                <div class="bar-track">
                  <div class="bar-fill" :class="lineClass(r)" :style="{ width: Math.max(((r.traffic || 0) / maxRuleTraffic) * 100, 1.5) + '%' }" />
                </div>
              </template>
              {{ r.ruleName }}：{{ formatBytes(r.traffic) }}
            </NTooltip>
            <div class="bar-val num">{{ formatBytes(r.traffic) }}</div>
          </li>
        </ol>
        <EmptyState v-else :icon="Route" title="还没有转发规则" desc="创建第一条规则，把入口节点的端口转发到目标地址">
          <NButton type="primary" size="small" @click="router.push({ name: 'rules', query: { create: '1' } })">新建转发</NButton>
        </EmptyState>
      </section>

      <section class="panel card">
        <div class="card-head">
          <div>
            <h3>节点状态</h3>
            <span class="muted">{{ onlineNodes }}/{{ nodes.length }} 在线</span>
          </div>
          <NButton text type="primary" @click="router.push({ name: 'nodes' })">管理节点</NButton>
        </div>
        <NSkeleton v-if="loading" text :repeat="5" />
        <ul v-else-if="nodes.length" class="node-list">
          <li v-for="n in nodes.slice(0, 7)" :key="n.id" class="node-row">
            <span class="status-dot" :class="{ on: nodeState(n) === 'online', off: nodeState(n) === 'offline', unknown: nodeState(n) === 'unknown' }" />
            <div class="node-name">
              <div class="cell-title">{{ n.nodeName }}</div>
              <div class="cell-sub mono">{{ nodeSub(n) }}</div>
            </div>
            <span class="stop-tag" :class="n.nodeType">{{ n.nodeType === 'inbound' ? '入口' : '出口' }}</span>
            <span class="muted rate mono">×{{ n.rate }}</span>
            <span class="muted when">{{ fromNow(n.updatedAt) }}</span>
          </li>
        </ul>
        <EmptyState v-else :icon="Server" title="还没有节点" desc="添加节点后，在服务器上执行一键安装命令即可接入">
          <NButton type="primary" size="small" @click="router.push({ name: 'nodes', query: { create: '1' } })">添加节点</NButton>
        </EmptyState>
      </section>
    </div>
  </div>
</template>

<style scoped>
.hero { position: relative; overflow: hidden; padding: 26px 28px 0; margin-bottom: 16px; background-color: var(--surface); background-image: radial-gradient(var(--map-dot) 1.2px, transparent 1.2px); background-size: 22px 22px; }
.hero-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; }
.hero-head h1 { margin: 0; font-size: 28px; font-weight: 800; letter-spacing: -0.01em; }
.hero-head p { margin: 6px 0 0; color: var(--text-2); font-size: 14px; }
.hero-actions { display: flex; gap: 8px; }
.map-wrap { padding: 18px 0 8px; overflow-x: auto; }
.map-wrap :deep(.relay-map) { min-width: 560px; }
.map-note { margin: 8px 0 0; font-size: 12px; color: var(--text-3); }

.readouts { display: grid; grid-template-columns: minmax(0, 2fr) repeat(3, minmax(0, 1fr)); margin: 12px -28px 0; border-top: 1px solid var(--line); background: color-mix(in srgb, var(--surface) 88%, transparent); }
.readouts > div { padding: 18px 28px 20px; min-width: 0; }
.readouts > div + div { border-left: 1px solid var(--line); }
.readouts dt { font-size: 12.5px; color: var(--text-3); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.readouts dd { margin: 6px 0 0; font-size: 26px; font-weight: 600; line-height: 1.1; }
.readouts dd small { font-size: 15px; color: var(--text-3); font-weight: 500; }
.readouts .lead dt { color: var(--signal-text); }
.readouts .lead dd { font-size: 34px; color: var(--text-1); }

.day { margin-bottom: 16px; }
.day-body { display: grid; grid-template-columns: minmax(0, 1fr) 220px; gap: 24px; align-items: stretch; }
.day-chart { min-width: 0; }
.day-sum { display: grid; grid-template-columns: 1fr 1fr; gap: 0; margin: 0; align-content: start; border-left: 1px solid var(--line); padding-left: 20px; }
.day-sum > div { padding: 10px 0; border-bottom: 1px solid var(--line); min-width: 0; }
.day-sum > div:nth-last-child(-n + 2) { border-bottom: none; }
.day-sum dt { font-size: 12px; color: var(--text-3); }
.day-sum dd { margin: 4px 0 0; font-size: 17px; font-weight: 600; white-space: nowrap; }
.day-sum dd.warn { color: var(--alert); }
.grid-2 { display: grid; grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr); gap: 16px; margin-bottom: 16px; }
.card { padding: 22px 24px; }
.card-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 16px; }
.card-head h3 { margin: 0; font-size: 16px; font-weight: 700; }
.card-head span { font-size: 12.5px; }
.plan-body { display: flex; align-items: center; gap: 24px; padding: 6px 0 14px; }
.plan-meta { display: flex; flex-direction: column; gap: 12px; flex: 1; }
.kv { display: flex; justify-content: space-between; align-items: baseline; font-size: 13px; color: var(--text-3); border-bottom: 1px solid var(--line); padding-bottom: 8px; }
.kv b { font-size: 17px; color: var(--text-1); font-weight: 600; }
.kv small { font-family: var(--font-ui); font-size: 12px; color: var(--text-3); font-weight: 500; margin-left: 4px; }
.plan-foot { display: flex; flex-direction: column; gap: 6px; font-size: 13px; padding-top: 12px; }
.plan-foot > div:first-child { display: flex; align-items: center; gap: 6px; }

.bars, .node-list { list-style: none; margin: 0; padding: 0; }
.bars { display: flex; flex-direction: column; gap: 14px; }
.bar-row { display: grid; grid-template-columns: minmax(0, 220px) 1fr 96px; gap: 14px; align-items: center; }
.bar-label { display: flex; flex-direction: column; min-width: 0; }
.bar-label span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bar-label .mono { font-size: 11.5px; }
.bar-track { height: 8px; background: var(--surface-2); border-radius: 4px; overflow: hidden; cursor: default; }
.bar-fill { height: 100%; border-radius: 4px; background: var(--line-direct); transition: width 0.6s ease; }
.bar-fill.tls { background: var(--line-tls); }
.bar-fill.tcp { background: var(--line-tcp); }
.bar-val { text-align: right; font-size: 13px; color: var(--text-2); }
.node-row { display: flex; align-items: center; gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); }
.node-row:last-child { border-bottom: none; }
.node-name { flex: 1; min-width: 0; }
.node-name .cell-sub { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rate { font-size: 12px; width: 40px; text-align: right; }
.when { font-size: 12px; width: 72px; text-align: right; }
@media (max-width: 1200px) {
  /* 下限取 0：单列时不让卡片里不换行的文字把列撑出手机屏幕 */
  .grid-2 { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 900px) {
  .day-body { grid-template-columns: 1fr; }
  .day-sum { border-left: none; padding-left: 0; grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .day-sum > div:nth-last-child(-n + 3) { border-bottom: none; }
}
@media (max-width: 760px) {
  .hero { padding: 20px 16px 0; }
  .hero-head h1 { font-size: 22px; }
  .readouts { grid-template-columns: repeat(3, minmax(0, 1fr)); margin: 12px -16px 0; }
  .readouts .lead { grid-column: 1 / -1; border-bottom: 1px solid var(--line); }
  .readouts > div { padding: 14px 16px; }
  .readouts > div:nth-child(2) { border-left: none; }
  .readouts dd { font-size: 20px; }
  .readouts .lead dd { font-size: 28px; }
  .bar-row { grid-template-columns: 1fr 88px; }
  .bar-track { display: none; }
  .when { display: none; }
}
</style>
