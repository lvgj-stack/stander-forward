<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NButton, NDataTable, NIcon, NInput, NInputNumber, NModal, NForm, NFormItem, NRadioGroup, NRadioButton,
  NSelect, NSpace, NTooltip, NSpin, useMessage, type DataTableColumns, type FormInst, type SelectOption,
} from 'naive-ui'
import { Plus, Search, Refresh, Terminal2, Pencil, Trash, Server, ChartBar } from '@vicons/tabler'
import { nodeApi, roleApi, statsApi } from '@/api'
import type { Chain, Grant, NodeExits, NodeTraffic, NodeType, Role, StanderNode } from '@/api/types'
import { useUserStore } from '@/stores/user'
import { useNodeStatus } from '@/composables/useNodeStatus'
import { useTable } from '@/composables/useTable'
import { formatBytes, formatDuration, formatRate, fromNow, formatTime, nodeAddress } from '@/utils/format'
import { grantRoleOptions, roleName } from '@/utils/grants'
import CopyText from '@/components/CopyText.vue'
import InstallGuide from '@/components/InstallGuide.vue'
import EmptyState from '@/components/EmptyState.vue'
import RowMenu from '@/components/RowMenu.vue'
import NodeTrafficDrawer from '@/components/NodeTrafficDrawer.vue'

const message = useMessage()
const route = useRoute()
const router = useRouter()
const user = useUserStore()
const filter = reactive({ name: '', type: '' as NodeType | '' })

const { rows, loading, pagination, load, search } = useTable<StanderNode>((PageNo, PageSize) =>
  nodeApi.list({ PageNo, PageSize, NodeName: filter.name || undefined, nodeType: filter.type || undefined }),
)

/* ---------- 运行状态 ---------- */
// 当前页节点经 SSE 订阅实时状态（spec 0016）；取不到实时状态的节点显示上报数据（spec 0011）
const pageIds = computed(() => rows.value.map((r) => r.id))
const { status, mode, reconnect } = useNodeStatus(pageIds)

/* ---------- 近 24 小时转发流量（spec 0017） ---------- */
// 作为入口 + 作为出口的规则流量；null 表示接口不可用（旧控制面 / 缺列），整列显示「—」
const traffic = ref<Map<number, NodeTraffic> | null>(new Map())
async function loadTraffic() {
  try {
    traffic.value = new Map((await statsApi.nodeTraffic(24)).map((t) => [t.NodeId, t]))
  } catch {
    traffic.value = null
  }
}
watch(rows, loadTraffic)
const maxTraffic = computed(() => Math.max(0, ...[...(traffic.value?.values() ?? [])].map((t) => t.Raw)))
const trafficNode = ref<StanderNode | null>(null)

const MODE_TEXT = {
  connecting: ['连接中', '正在建立实时连接…'],
  live: ['实时', '已建立实时连接：agent 在线的节点约每 5 秒刷新一次；其余节点显示最近一次上报的数据。'],
  report: ['上报数据', '实时连接不可用，显示 agent 每分钟上报的数据，正在后台重连。'],
} as const

const LIVE_ERROR_TEXT: Record<string, string> = {
  'not-connected': 'agent 未与控制面建立实时连接（旧版本 agent、节点离线或网关未放行），显示最近一次上报的数据',
  'no-data': 'agent 已连接但没有推送实时状态，显示最近一次上报的数据',
}

function stateOf(r: StanderNode): { cls: string; text: string; tip?: string } {
  const s = status.value.get(r.id)
  const addr = !!nodeAddress(r)
  if (!s) {
    if (addr && mode.value !== 'report') return { cls: 'pending', text: '获取中…' }
    return addr ? { cls: 'unknown', text: '已接入（旧版 agent 无运行指标）' } : { cls: 'off', text: '等待 agent 接入' }
  }
  if (s.Source === 'live') return { cls: 'on', text: `在线 · 运行 ${formatDuration(s.AgentUptime)}` }
  const tip = s.LiveError ? LIVE_ERROR_TEXT[s.LiveError] : undefined
  if (s.Status === 'online') return { cls: 'on', text: `在线 · ${fromNow(s.LastReportAt)}上报`, tip }
  if (s.Status === 'offline') return { cls: 'off', text: `离线 · ${fromNow(s.LastReportAt)}上报`, tip }
  if (addr) return { cls: 'unknown', text: s.LastReportAt ? `已接入 · ${fromNow(s.LastReportAt)}上报流量` : '已接入（旧版 agent 无运行指标）', tip }
  return { cls: 'off', text: '等待 agent 接入' }
}

function refresh() {
  load()
  chainsOf.value = {}
  loadExits()
  loadGrants()
  if (mode.value === 'report') reconnect()
}

function meter(label: string, pct: number, text: string) {
  const tone = pct >= 90 ? 'var(--alert)' : pct >= 70 ? 'var(--warn)' : 'var(--ok)'
  return h('div', { class: 'meter' }, [
    h('span', { class: 'meter-k' }, label),
    h('span', { class: 'meter-bar' }, [h('i', { style: { width: `${Math.min(pct, 100)}%`, background: tone } })]),
    h('span', { class: 'meter-v mono' }, text),
  ])
}

/* ---------- 可选出口（spec 0020，仅超级管理员） ---------- */
// 节点（规则所在的入口）-> 可选出口节点 ID；没有键表示不限制。null 表示接口不可用（旧控制面），不显示该信息
const exitsOf = ref<Map<number, number[]> | null>(null)
const outboundNodes = ref<StanderNode[]>([])
async function loadExits() {
  if (!user.isAdmin) return
  const [exits, outs] = await Promise.all([
    nodeApi.exits().then((l) => l || []).catch(() => null as NodeExits[] | null),
    nodeApi.list({ PageNo: -1, nodeType: 'outbound' }).then((r) => r.pageData || []).catch(() => [] as StanderNode[]),
  ])
  exitsOf.value = exits ? new Map(exits.map((e) => [e.NodeId, e.ExitNodeIds])) : null
  outboundNodes.value = outs
}
const exitName = (id: number) => outboundNodes.value.find((n) => n.id === id)?.nodeName || `#${id}`
const sameIds = (a: number[], b: number[]) => a.length === b.length && [...a].sort().join() === [...b].sort().join()

/* ---------- 授权角色（spec 0022，仅超级管理员） ---------- */
// 节点 -> 授权的角色 code；没有键表示没有角色授权。null 表示接口不可用（旧控制面），不显示该信息
const grantsOf = ref<Map<number, string[]> | null>(null)
const roles = ref<Role[]>([])
async function loadGrants() {
  if (!user.isAdmin) return
  const [grants, all] = await Promise.all([
    nodeApi.grants().then((l) => l || []).catch(() => null as Grant[] | null),
    roleApi.all().catch(() => [] as Role[]),
  ])
  grantsOf.value = grants ? new Map(grants.map((g) => [g.ID, g.RoleCodes])) : null
  roles.value = all
}
const sameCodes = (a: string[], b: string[]) => [...a].sort().join() === [...b].sort().join()

/* ---------- 新增 / 编辑 ---------- */
const formRef = ref<FormInst | null>(null)
const showForm = ref(false)
const saving = ref(false)
const editing = ref<StanderNode | null>(null)
const form = reactive({ NodeName: '', NodeType: 'inbound' as NodeType, Rate: 1, ExitNodeIds: [] as number[], RoleCodes: [] as string[] })
// 可选出口只能在编辑时设置（新建时还没有节点 ID）
const showExits = computed(() => user.isAdmin && !!editing.value && exitsOf.value !== null)
// 授权角色同样只能在编辑时设置
const showGrants = computed(() => user.isAdmin && !!editing.value && grantsOf.value !== null)
const roleOptions = computed<SelectOption[]>(() => grantRoleOptions(roles.value))
const exitOptions = computed<SelectOption[]>(() =>
  outboundNodes.value
    .filter((n) => n.id !== editing.value?.id)
    .map((n) => ({ label: n.nodeName || `#${n.id}`, value: n.id })),
)

function openCreate() {
  editing.value = null
  Object.assign(form, { NodeName: '', NodeType: 'inbound', Rate: 1 })
  showForm.value = true
}
function openEdit(n: StanderNode) {
  editing.value = n
  Object.assign(form, {
    NodeName: n.nodeName || '',
    NodeType: n.nodeType || 'inbound',
    Rate: n.rate ?? 1,
    ExitNodeIds: [...(exitsOf.value?.get(n.id) ?? [])],
    RoleCodes: [...(grantsOf.value?.get(n.id) ?? [])],
  })
  showForm.value = true
}
async function submit() {
  try { await formRef.value?.validate() } catch { return }
  saving.value = true
  try {
    if (editing.value) {
      const id = editing.value.id
      await nodeApi.edit({ ID: id, NodeName: form.NodeName, Rate: form.Rate })
      if (showExits.value && !sameIds(exitsOf.value?.get(id) ?? [], form.ExitNodeIds)) {
        await nodeApi.setExits(id, form.ExitNodeIds)
        delete chainsOf.value[id] // 展开行的可用隧道随之变化
        loadExits()
      }
      if (showGrants.value && !sameCodes(grantsOf.value?.get(id) ?? [], form.RoleCodes)) {
        await nodeApi.setGrants(id, form.RoleCodes)
        loadGrants()
      }
      message.success('节点已更新')
      showForm.value = false
    } else {
      const key = await nodeApi.add({ NodeName: form.NodeName, NodeType: form.NodeType, Rate: form.Rate })
      message.success('节点已创建')
      showForm.value = false
      install.value = { key, name: form.NodeName }
    }
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}

async function remove(n: StanderNode) {
  try {
    await nodeApi.remove(n.id)
    message.success('已删除')
    load()
  } catch (e: any) {
    message.error(e.message)
  }
}

/* ---------- 安装指引 ---------- */
const install = ref<{ key: string; name?: string } | null>(null)

/* ---------- 可用隧道 ---------- */
const chainsOf = ref<Record<number, Chain[] | 'loading'>>({})
async function loadChains(id: number) {
  if (chainsOf.value[id]) return
  chainsOf.value[id] = 'loading'
  try {
    chainsOf.value[id] = (await nodeApi.chains(id)) || []
  } catch {
    chainsOf.value[id] = []
  }
}

// 手机上固定的操作列会盖住大半张表，窄屏时让它跟着横向滚动（与规则页一致）
const narrow = window.matchMedia('(max-width: 650px)')
const compact = ref(narrow.matches)
const syncWidth = () => { compact.value = narrow.matches }
narrow.addEventListener('change', syncWidth)
onBeforeUnmount(() => narrow.removeEventListener('change', syncWidth))

const columns = computed<DataTableColumns<StanderNode>>(() => [
  {
    type: 'expand',
    // 出口节点只有超级管理员能展开（查看授权角色）
    expandable: (r) => r.nodeType === 'inbound' || (user.isAdmin && grantsOf.value !== null),
    renderExpand: (r) => {
      const grants = grantsOf.value?.get(r.id)
      // 超级管理员看到节点授权给了哪些角色（spec 0022）
      const grantLine = user.isAdmin && grantsOf.value
        ? h('div', { class: 'chips exit-line' }, [
            h('span', { class: 'muted' }, '授权角色：'),
            grants?.length
              ? grants.map((code) => h(NTooltip, null, { trigger: () => h('span', { class: 'exit-chip' }, roleName(roles.value, code)), default: () => code }))
              : h('span', '无（仅超级管理员与所有者可用）'),
            h(NButton, { size: 'tiny', quaternary: true, type: 'primary', onClick: () => openEdit(r) }, () => '修改'),
          ])
        : null
      if (r.nodeType !== 'inbound') return grantLine
      loadChains(r.id)
      const v = chainsOf.value[r.id]
      const exits = exitsOf.value?.get(r.id)
      // 超级管理员额外看到该入口的可选出口（spec 0020）
      const exitLine = user.isAdmin && exitsOf.value
        ? h('div', { class: 'chips exit-line' }, [
            h('span', { class: 'muted' }, '可选出口：'),
            exits?.length
              ? exits.map((id) => h('span', { class: 'exit-chip' }, exitName(id)))
              : h('span', '全部（未限制）'),
            h(NButton, { size: 'tiny', quaternary: true, type: 'primary', onClick: () => openEdit(r) }, () => '修改'),
          ])
        : null
      let chainsLine
      if (!v || v === 'loading') chainsLine = h(NSpin, { size: 'small' })
      else if (!v.length) chainsLine = h('span', { class: 'muted' }, '该入口节点暂无可用隧道')
      else chainsLine = h('div', { class: 'chips' }, [
        h('span', { class: 'muted', style: 'margin-right:8px' }, '可用隧道：'),
        ...v.map((c) =>
          h('span', { class: 'chain-chip' }, [
            h('span', { class: ['proto-chip', (c.protocol || 'TCP').toLowerCase()] }, c.protocol || 'TCP'),
            `${c.chainName}，出口 ${c.node?.nodeName ?? '—'}`,
          ]),
        ),
      ])
      return grantLine || exitLine ? h('div', { class: 'expand-body' }, [grantLine, exitLine, chainsLine]) : chainsLine
    },
  },
  {
    title: '节点',
    key: 'nodeName',
    minWidth: 210,
    render: (r) => {
      const st = stateOf(r)
      const sub = h('div', { class: 'cell-sub' }, st.text)
      return h('div', { style: 'display:flex;align-items:center;gap:10px' }, [
        h('span', { class: ['status-dot', st.cls] }),
        h('div', [
          h('div', { class: 'cell-title' }, r.nodeName || `#${r.id}`),
          st.tip ? h(NTooltip, null, { trigger: () => sub, default: () => st.tip }) : sub,
        ]),
      ])
    },
  },
  {
    title: '类型',
    key: 'nodeType',
    width: 80,
    render: (r) =>
      h('span', { class: ['stop-tag', r.nodeType] }, r.nodeType === 'inbound' ? '入口' : '出口'),
  },
  {
    title: '流量（近 24h）',
    key: 'traffic',
    width: 180,
    render: (r) => {
      const t = traffic.value?.get(r.id)
      if (!t) return h('span', { class: 'muted' }, '—')
      const share = maxTraffic.value ? Math.max(t.Raw / maxTraffic.value, t.Raw ? 0.03 : 0) : 0
      return h(NTooltip, null, {
        trigger: () =>
          h('button', { type: 'button', class: 'traffic', onClick: () => (trafficNode.value = r) }, [
            h('span', { class: 'traffic-total' }, formatBytes(t.Raw)),
            h('span', { class: 'traffic-bar' }, h('i', { style: { width: `${share * 100}%` } })),
            h('span', { class: 'traffic-day' }, t.Up || t.Down ? `↑${formatBytes(t.Up, 1)} ↓${formatBytes(t.Down, 1)}` : t.Raw ? '未拆分' : '暂无流量'),
          ]),
        default: () => `作为入口 ${formatBytes(t.EntryRaw)} · 作为出口 ${formatBytes(t.ExitRaw)}，点击查看走势与规则拆分`,
      })
    },
  },
  {
    title: '地址',
    key: 'ipv4',
    minWidth: 210,
    render: (r) => {
      const items = []
      if (r.ipv4) items.push(h('div', [h(CopyText, { text: r.ipv4 })]))
      if (r.ipv6) items.push(h('div', [h(CopyText, { text: r.ipv6, display: r.ipv6.length > 26 ? r.ipv6.slice(0, 24) + '…' : r.ipv6 })]))
      if (!items.length && r.managerIp) items.push(h(CopyText, { text: r.managerIp }))
      return items.length ? h('div', items) : h('span', { class: 'muted' }, '—')
    },
  },
  {
    title: '负载',
    key: 'load',
    minWidth: 170,
    render: (r) => {
      const s = status.value.get(r.id)
      if (s?.Status !== 'online') return h('span', { class: 'muted' }, '—')
      const mem = s.MemTotal ? (s.MemUsed / s.MemTotal) * 100 : 0
      return h(NTooltip, null, {
        trigger: () =>
          h('div', { style: 'min-width:170px' }, [
            meter('CPU', s.CPUPercent, `${s.CPUPercent.toFixed(0)}%`),
            s.MemTotal ? meter('内存', mem, `${mem.toFixed(0)}%`) : null,
          ]),
        default: () =>
          `${s.CPUs} 核，load1 ${s.Load1.toFixed(2)}；内存 ${formatBytes(s.MemUsed)} / ${formatBytes(s.MemTotal)}；agent 协程 ${s.Goroutines}`,
      })
    },
  },
  {
    title: '网卡 / 连接',
    key: 'net',
    minWidth: 180,
    render: (r) => {
      const s = status.value.get(r.id)
      if (s?.Status !== 'online') return h('span', { class: 'muted' }, '—')
      return h('div', { class: 'mono', style: 'font-size:12px;line-height:1.5;white-space:nowrap' }, [
        h('div', `↓ ${formatRate(s.RxRate)} · ↑ ${formatRate(s.TxRate)}`),
        h('div', { class: 'muted' }, `${s.ActiveConns} TCP · ${s.UDPSessions} UDP`),
      ])
    },
  },
  {
    title: '管理端口',
    key: 'port',
    width: 90,
    render: (r) => h('span', { class: 'mono' }, r.port ? String(r.port) : '—'),
  },
  {
    title: '流量倍率',
    key: 'rate',
    width: 90,
    render: (r) => h('span', { class: 'mono' }, `×${r.rate ?? 1}`),
  },
  {
    title: '版本',
    key: 'agentVersion',
    width: 100,
    render: (r) => (r.agentVersion ? h('span', { class: 'mono' }, r.agentVersion) : h('span', { class: 'muted' }, '未知')),
  },
  {
    title: '更新',
    key: 'updatedAt',
    width: 100,
    render: (r) =>
      h(NTooltip, null, {
        trigger: () => h('span', { class: 'muted' }, fromNow(r.updatedAt)),
        default: () => formatTime(r.updatedAt, 'YYYY-MM-DD HH:mm:ss'),
      }),
  },
  {
    title: '操作',
    key: 'actions',
    width: 208,
    fixed: compact.value ? undefined : 'right',
    render: (r) =>
      h(NSpace, { size: 2, wrap: false }, () => [
        h(NButton, { size: 'small', quaternary: true, type: 'primary', disabled: !r.key, onClick: () => (install.value = { key: r.key!, name: r.nodeName }) },
          { icon: () => h(NIcon, { component: Terminal2 }), default: () => '安装' }),
        // 流量按规则所在节点统计（spec 0015）；出口节点上也可以有直连规则
        h(NButton, { size: 'small', quaternary: true, onClick: () => router.push({ name: 'traffic', query: { node: r.id } }) },
          { icon: () => h(NIcon, { component: ChartBar }), default: () => '流量' }),
        h(RowMenu, {
          name: r.nodeName || `#${r.id}`,
          actions: [
            { label: '编辑', icon: Pencil, run: () => openEdit(r) },
            { label: '删除', icon: Trash, danger: true, run: () => remove(r), confirm: `删除节点「${r.nodeName}」？其上的隧道/规则将无法使用` },
          ],
        }),
      ]),
  },
])

onMounted(() => {
  load()
  loadExits()
  loadGrants()
  if (route.query.create) openCreate()
})
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>节点</h1>
        <p>入口节点接收用户流量，出口节点承载隧道。新建后在服务器执行安装命令即可接入。</p>
      </div>
      <NButton type="primary" @click="openCreate">
        <template #icon><NIcon :component="Plus" /></template>添加节点
      </NButton>
    </div>

    <div class="panel">
      <div class="toolbar">
        <NInput v-model:value="filter.name" placeholder="搜索节点名称" clearable style="width: 220px" @keyup.enter="search" @clear="search">
          <template #prefix><NIcon :component="Search" /></template>
        </NInput>
        <NRadioGroup v-model:value="filter.type" @update:value="search">
          <NRadioButton value="">全部</NRadioButton>
          <NRadioButton value="inbound">入口</NRadioButton>
          <NRadioButton value="outbound">出口</NRadioButton>
        </NRadioGroup>
        <div class="spacer" />
        <NTooltip v-if="rows.length">
          <template #trigger>
            <span class="live-chip" :class="mode"><i />{{ MODE_TEXT[mode][0] }}</span>
          </template>
          {{ MODE_TEXT[mode][1] }}
        </NTooltip>
        <NButton quaternary @click="refresh"><template #icon><NIcon :component="Refresh" /></template></NButton>
      </div>
      <NDataTable
        remote
        :columns="columns"
        :data="rows"
        :loading="loading"
        :pagination="pagination"
        :row-key="(r: StanderNode) => r.id"
        :bordered="false"
        :scroll-x="1658"
      >
        <template #empty>
          <EmptyState :icon="Server" title="还没有节点" desc="添加一个入口或出口节点开始使用">
            <NButton type="primary" size="small" @click="openCreate">添加节点</NButton>
          </EmptyState>
        </template>
      </NDataTable>
    </div>

    <NModal v-model:show="showForm" preset="card" :title="editing ? '编辑节点' : '添加节点'" style="width: 480px; max-width: 92vw" :mask-closable="!saving">
      <NForm ref="formRef" :model="form" label-placement="top">
        <NFormItem label="节点名称" path="NodeName" :rule="{ required: true, message: '请输入节点名称', trigger: 'blur' }">
          <NInput v-model:value="form.NodeName" placeholder="例如：香港-HKT-01" />
        </NFormItem>
        <NFormItem label="节点类型">
          <div class="type-cards">
            <button
              v-for="t in [{ v: 'inbound', t: '入口节点', d: '监听端口，接收用户连接' }, { v: 'outbound', t: '出口节点', d: '承载隧道，转发到目标' }]"
              :key="t.v"
              type="button"
              class="type-card"
              :class="{ active: form.NodeType === t.v, disabled: !!editing }"
              :disabled="!!editing"
              @click="form.NodeType = t.v as NodeType"
            >
              <strong>{{ t.t }}</strong><span>{{ t.d }}</span>
            </button>
          </div>
        </NFormItem>
        <NFormItem label="流量倍率">
          <NInputNumber v-model:value="form.Rate" :min="0" :step="0.1" :precision="2" style="width: 100%">
            <template #prefix>×</template>
          </NInputNumber>
        </NFormItem>
        <div class="muted" style="font-size: 12px; margin-top: -8px">经过该节点的流量按此倍率计入用户套餐，链路上多个节点倍率累加。</div>
        <template v-if="showGrants">
          <NFormItem label="授权角色" style="margin-top: 16px">
            <NSelect v-model:value="form.RoleCodes" :options="roleOptions" multiple filterable clearable placeholder="不授权（仅超级管理员与所有者可用）" />
          </NFormItem>
          <div class="muted" style="font-size: 12px; margin-top: -8px">当前角色在列的用户可以看到该节点并在上面建规则。撤销授权不影响已有规则。</div>
        </template>
        <template v-if="showExits">
          <NFormItem label="可选出口" style="margin-top: 16px">
            <NSelect v-model:value="form.ExitNodeIds" :options="exitOptions" multiple filterable clearable placeholder="全部出口（不限制）" />
          </NFormItem>
          <div class="muted" style="font-size: 12px; margin-top: -8px">该节点上的规则只能选择这些出口上的隧道；留空不限制。已有规则不受影响。</div>
        </template>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="showForm = false">取消</NButton>
          <NButton type="primary" :loading="saving" @click="submit">{{ editing ? '保存' : '创建' }}</NButton>
        </NSpace>
      </template>
    </NModal>

    <NodeTrafficDrawer :node="trafficNode" @close="trafficNode = null" />

    <NModal :show="!!install" preset="card" title="接入节点" style="width: 620px; max-width: 94vw" @update:show="(v: boolean) => !v && (install = null)">
      <InstallGuide v-if="install" :node-key="install.key" :node-name="install.name" />
    </NModal>
  </div>
</template>

<style scoped>
.type-cards { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; width: 100%; }
.type-card { text-align: left; border: 1.5px solid var(--line); background: var(--surface); color: var(--text-1); border-radius: 12px; padding: 12px 14px; display: flex; flex-direction: column; gap: 4px; cursor: pointer; transition: all 0.15s; font: inherit; }
.type-card span { font-size: 12px; color: var(--text-3); }
.type-card:hover:not(.disabled) { border-color: var(--text-3); }
.type-card.active { border-color: var(--signal); background: var(--signal-soft); }
:deep(.chips) { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
:deep(.expand-body) { display: flex; flex-direction: column; gap: 10px; }
:deep(.exit-chip) { font-size: 12.5px; padding: 2px 10px; border: 1px solid var(--line); border-radius: 14px; background: var(--surface-2); }
:deep(.chain-chip) { display: inline-flex; align-items: center; gap: 8px; font-size: 12.5px; padding: 3px 10px 3px 4px; border: 1px solid var(--line); border-radius: 14px; background: var(--surface-2); }
.type-card.disabled { cursor: not-allowed; opacity: 0.6; }
:deep(.meter) { display: grid; grid-template-columns: 30px 1fr 38px; align-items: center; gap: 8px; font-size: 12px; line-height: 1.7; }
:deep(.meter-k) { color: var(--text-3); }
:deep(.meter-bar) { height: 6px; border-radius: 3px; background: var(--surface-2); overflow: hidden; }
:deep(.meter-bar i) { display: block; height: 100%; border-radius: 3px; }
:deep(.meter-v) { text-align: right; }
/* 近 24h 流量列（spec 0017） */
:deep(.traffic) { display: flex; flex-direction: column; width: 100%; max-width: 160px; padding: 0; border: 0; background: none; font: inherit; color: inherit; text-align: left; cursor: pointer; }
:deep(.traffic-total) { font-family: var(--font-mono); font-size: 14px; font-weight: 700; font-variant-numeric: tabular-nums; color: var(--text-1); }
:deep(.traffic:hover .traffic-total) { color: var(--signal-text); }
:deep(.traffic-bar) { display: block; height: 4px; margin: 6px 0 5px; border-radius: 2px; background: var(--surface-2); overflow: hidden; }
:deep(.traffic-bar i) { display: block; height: 100%; border-radius: 2px; background: var(--text-1); }
:deep(.traffic-day) { font-family: var(--font-mono); font-size: 11.5px; color: var(--text-2); white-space: nowrap; }
/* 数据来源（spec 0016） */
.live-chip { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-3); padding: 2px 10px; border: 1px solid var(--line); border-radius: 12px; white-space: nowrap; cursor: default; }
.live-chip i { width: 7px; height: 7px; border-radius: 50%; background: var(--text-3); }
.live-chip.live { color: var(--ok); border-color: color-mix(in srgb, var(--ok) 40%, transparent); }
.live-chip.live i { background: var(--ok); animation: live-pulse 1.6s ease-out infinite; }
.live-chip.connecting i { background: transparent; border: 1.5px dashed var(--text-3); box-sizing: border-box; }
@keyframes live-pulse {
  0% { box-shadow: 0 0 0 0 color-mix(in srgb, var(--ok) 55%, transparent); }
  100% { box-shadow: 0 0 0 7px transparent; }
}
@media (prefers-reduced-motion: reduce) { .live-chip.live i { animation: none; } }
</style>
