<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NButton, NIcon, NSkeleton, NTag, NTooltip } from 'naive-ui'
import { Route, Server, Link, Activity, Plus, Calendar, Refresh, ChartArea } from '@vicons/tabler'
import StatCard from '@/components/StatCard.vue'
import TrafficChart from '@/components/TrafficChart.vue'
import UsageRing from '@/components/UsageRing.vue'
import EmptyState from '@/components/EmptyState.vue'
import { chainApi, nodeApi, ruleApi, standerUserApi } from '@/api'
import type { PlanInfo, Rule, StanderNode } from '@/api/types'
import { useUserStore } from '@/stores/user'
import { formatBytes, formatTime, fromNow, isValidTime, nodeAddress } from '@/utils/format'
import dayjs from 'dayjs'

const user = useUserStore()
const router = useRouter()

const loading = ref(true)
const counts = ref({ rules: 0, nodes: 0, chains: 0 })
const topRules = ref<Rule[]>([])
const totalTraffic = ref(0)
const nodes = ref<StanderNode[]>([])
const plan = ref<PlanInfo | null>(null)
const planLoading = ref(true)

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
  const map = new Map(plan.value.DailyTraffics.map((d) => [dayjs(d.Date).format('MM-DD'), d.Traffic]))
  const out: { date: string; value: number }[] = []
  for (let i = 29; i >= 0; i--) {
    const k = dayjs().subtract(i, 'day').format('MM-DD')
    out.push({ date: k, value: map.get(k) ?? 0 })
  }
  return out
})

const maxRuleTraffic = computed(() => Math.max(1, ...topRules.value.map((r) => r.traffic || 0)))
const onlineNodes = computed(() => nodes.value.filter((n) => !!nodeAddress(n)).length)
const daysLeft = computed(() => {
  if (!plan.value || !isValidTime(plan.value.ExpirationTime)) return null
  return dayjs(plan.value.ExpirationTime).diff(dayjs(), 'day')
})

async function load() {
  loading.value = true
  planLoading.value = true
  const tasks = [
    ruleApi.list({ PageNo: -1, OrderBy: 'traffic' }).then((r) => {
      const all = r.pageData || []
      // PageNo=-1 时后端 total 不可靠（会带上负 offset），直接用返回条数
      counts.value.rules = all.length
      totalTraffic.value = all.reduce((s, x) => s + (x.traffic || 0), 0)
      topRules.value = [...all].sort((a, b) => (b.traffic || 0) - (a.traffic || 0)).slice(0, 6)
    }),
    nodeApi.list({ PageNo: -1 }).then((r) => {
      nodes.value = r.pageData || []
      counts.value.nodes = nodes.value.length
    }),
    chainApi.list({ PageNo: 1, PageSize: 1 }).then((r) => (counts.value.chains = Number(r.total))),
  ]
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
    <div class="page-head">
      <div>
        <h1>{{ greeting }}，{{ user.displayName }}</h1>
        <p>这里是你的转发服务运行概况 · {{ dayjs().format('YYYY年M月D日 dddd') }}</p>
      </div>
      <div style="display: flex; gap: 8px">
        <NButton secondary @click="load">
          <template #icon><NIcon :component="Refresh" /></template>刷新
        </NButton>
        <NButton type="primary" @click="router.push({ name: 'rules', query: { create: '1' } })">
          <template #icon><NIcon :component="Plus" /></template>新建转发
        </NButton>
      </div>
    </div>

    <div class="stats">
      <StatCard label="转发规则" :value="counts.rules" sub="当前账号可见" :icon="Route" tone="indigo" :loading="loading" />
      <StatCard label="节点" :value="counts.nodes" :sub="`${onlineNodes} 个已接入`" :icon="Server" tone="cyan" :loading="loading" />
      <StatCard label="隧道" :value="counts.chains" sub="TLS / TCP 中转" :icon="Link" tone="violet" :loading="loading" />
      <StatCard label="累计计费流量" :value="formatBytes(totalTraffic)" sub="所有规则（已乘倍率）" :icon="Activity" tone="emerald" :loading="loading" />
    </div>

    <div class="grid-2">
      <div class="panel card">
        <div class="card-head">
          <div>
            <h3>近 30 天流量</h3>
            <span class="muted">每日计费流量（GB）</span>
          </div>
        </div>
        <NSkeleton v-if="planLoading" height="280px" :sharp="false" />
        <TrafficChart v-else-if="daily.length" :data="daily" unit="GB" />
        <EmptyState v-else :icon="ChartArea" title="暂无流量数据" desc="账号尚未绑定套餐或近 30 天没有产生流量" />
      </div>

      <div class="panel card plan">
        <div class="card-head">
          <div>
            <h3>我的套餐</h3>
            <span class="muted">流量配额与有效期</span>
          </div>
          <NTag v-if="plan?.PlanName" type="primary" :bordered="false" round>{{ plan.PlanName }}</NTag>
        </div>
        <NSkeleton v-if="planLoading" height="200px" :sharp="false" />
        <template v-else-if="plan">
          <div class="plan-body">
            <UsageRing :used="plan.UsedTraffic" :total="plan.PlanTraffic" />
            <div class="plan-meta">
              <div class="kv"><span>本期已用</span><b>{{ plan.UsedTraffic }} <small>GB</small></b></div>
              <div class="kv"><span>套餐总量</span><b>{{ plan.PlanTraffic }} <small>GB</small></b></div>
              <div class="kv"><span>剩余</span><b>{{ Math.max(plan.PlanTraffic - plan.UsedTraffic, 0) }} <small>GB</small></b></div>
            </div>
          </div>
          <div class="plan-foot">
            <div>
              <NIcon :component="Calendar" />
              到期：{{ formatTime(plan.ExpirationTime, 'YYYY-MM-DD') }}
              <NTag v-if="daysLeft !== null" size="small" :type="daysLeft < 0 ? 'error' : daysLeft < 7 ? 'warning' : 'success'" :bordered="false">
                {{ daysLeft < 0 ? '已过期' : `剩 ${daysLeft} 天` }}
              </NTag>
            </div>
            <div class="muted">流量重置：{{ formatTime(plan.ResetTrafficTime, 'YYYY-MM-DD') }}</div>
          </div>
        </template>
        <EmptyState v-else :icon="Calendar" title="未绑定套餐" desc="管理员账号通常不绑定套餐，可在「用户与套餐」中为用户分配" />
      </div>
    </div>

    <div class="grid-2">
      <div class="panel card">
        <div class="card-head">
          <div>
            <h3>流量排行</h3>
            <span class="muted">按累计计费流量</span>
          </div>
          <NButton text type="primary" @click="router.push({ name: 'rules' })">全部规则 →</NButton>
        </div>
        <NSkeleton v-if="loading" text :repeat="5" />
        <div v-else-if="topRules.length" class="bars">
          <div v-for="r in topRules" :key="r.id" class="bar-row">
            <div class="bar-label">
              <span class="cell-title">{{ r.ruleName }}</span>
              <span class="mono muted">:{{ r.listenPort }} → {{ r.remoteAddr }}</span>
            </div>
            <NTooltip>
              <template #trigger>
                <div class="bar-track">
                  <div class="bar-fill" :style="{ width: Math.max(((r.traffic || 0) / maxRuleTraffic) * 100, 1.5) + '%' }" />
                </div>
              </template>
              {{ r.ruleName }}：{{ formatBytes(r.traffic) }}
            </NTooltip>
            <div class="bar-val mono">{{ formatBytes(r.traffic) }}</div>
          </div>
        </div>
        <EmptyState v-else :icon="Route" title="还没有转发规则" desc="创建第一条规则，把入口节点的端口转发到目标地址">
          <NButton type="primary" size="small" @click="router.push({ name: 'rules', query: { create: '1' } })">新建转发</NButton>
        </EmptyState>
      </div>

      <div class="panel card">
        <div class="card-head">
          <div>
            <h3>节点状态</h3>
            <span class="muted">{{ onlineNodes }}/{{ nodes.length }} 已接入</span>
          </div>
          <NButton text type="primary" @click="router.push({ name: 'nodes' })">管理节点 →</NButton>
        </div>
        <NSkeleton v-if="loading" text :repeat="5" />
        <div v-else-if="nodes.length" class="node-list">
          <div v-for="n in nodes.slice(0, 7)" :key="n.id" class="node-row">
            <span class="status-dot" :class="nodeAddress(n) ? 'on' : 'off'" />
            <div class="node-name">
              <div class="cell-title">{{ n.nodeName }}</div>
              <div class="cell-sub mono">{{ nodeAddress(n) || '等待 agent 接入' }}</div>
            </div>
            <NTag size="small" :bordered="false" :type="n.nodeType === 'inbound' ? 'info' : 'primary'">
              {{ n.nodeType === 'inbound' ? '入口' : '出口' }}
            </NTag>
            <span class="muted rate">×{{ n.rate }}</span>
            <span class="muted when">{{ fromNow(n.updatedAt) }}</span>
          </div>
        </div>
        <EmptyState v-else :icon="Server" title="还没有节点" desc="添加节点后，在服务器上执行一键安装命令即可接入">
          <NButton type="primary" size="small" @click="router.push({ name: 'nodes', query: { create: '1' } })">添加节点</NButton>
        </EmptyState>
      </div>
    </div>
  </div>
</template>

<style scoped>
.stats { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; margin-bottom: 16px; }
.grid-2 { display: grid; grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr); gap: 16px; margin-bottom: 16px; }
.card { padding: 20px 22px; }
.card-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 14px; }
.card-head h3 { margin: 0; font-size: 15px; font-weight: 650; }
.card-head span { font-size: 12px; }
.plan-body { display: flex; align-items: center; gap: 24px; padding: 6px 0 14px; }
.plan-meta { display: flex; flex-direction: column; gap: 12px; flex: 1; }
.kv { display: flex; justify-content: space-between; align-items: baseline; font-size: 13px; color: var(--text-3); border-bottom: 1px dashed var(--line); padding-bottom: 8px; }
.kv b { font-size: 18px; color: var(--text-1); font-variant-numeric: tabular-nums; }
.kv small { font-size: 12px; color: var(--text-3); font-weight: 500; }
.plan-foot { display: flex; flex-direction: column; gap: 6px; font-size: 13px; padding-top: 12px; border-top: 1px solid var(--line); }
.plan-foot > div:first-child { display: flex; align-items: center; gap: 6px; }
.bars { display: flex; flex-direction: column; gap: 14px; }
.bar-row { display: grid; grid-template-columns: minmax(0, 220px) 1fr 90px; gap: 14px; align-items: center; }
.bar-label { display: flex; flex-direction: column; min-width: 0; }
.bar-label span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bar-label .mono { font-size: 11.5px; }
.bar-track { height: 10px; background: var(--surface-2); border-radius: 4px; overflow: hidden; cursor: default; }
.bar-fill { height: 100%; background: #6366f1; border-radius: 0 4px 4px 0; transition: width 0.6s ease; }
.bar-val { text-align: right; color: var(--text-2); }
.node-list { display: flex; flex-direction: column; }
.node-row { display: flex; align-items: center; gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); }
.node-row:last-child { border-bottom: none; }
.node-name { flex: 1; min-width: 0; }
.node-name .cell-sub { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rate { font-size: 12px; width: 40px; text-align: right; }
.when { font-size: 12px; width: 72px; text-align: right; }
@media (max-width: 1200px) {
  .stats { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .grid-2 { grid-template-columns: 1fr; }
}
@media (max-width: 560px) {
  .stats { gap: 10px; }
  .stats :deep(.stat) { padding: 14px; gap: 10px; flex-direction: column; }
  .stats :deep(.value) { font-size: 20px; }
  .bar-row { grid-template-columns: 1fr 80px; }
  .bar-track { display: none; }
  .when { display: none; }
}
</style>
