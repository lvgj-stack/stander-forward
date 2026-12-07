<script setup lang="ts">
import { computed, h, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  NButton, NDataTable, NIcon, NInput, NInputNumber, NModal, NForm, NFormItem, NSelect, NPopconfirm, NSpace,
  NTooltip, NSpin, NAlert, NResult, useMessage, type DataTableColumns, type FormInst, type FormRules, type SelectOption,
} from 'naive-ui'
import { Plus, Search, Refresh, Pencil, Trash, Bolt, Route } from '@vicons/tabler'
import { nodeApi, ruleApi, statsApi } from '@/api'
import type { Chain, Rule, RuleStats, StanderNode, TestRuleResult } from '@/api/types'
import { useTable } from '@/composables/useTable'
import { failRate, formatBytes, formatRate, formatTime, fromNow, nodeAddress } from '@/utils/format'
import RoutePath from '@/components/RoutePath.vue'
import PingResult from '@/components/PingResult.vue'
import EmptyState from '@/components/EmptyState.vue'
import CopyText from '@/components/CopyText.vue'

const message = useMessage()
const route = useRoute()
const keyword = ref('')
const sort = ref<{ OrderBy?: string; Asc?: boolean }>({})

const { rows, loading, pagination, load, search } = useTable<Rule>((PageNo, PageSize) =>
  ruleApi.list({ PageNo, PageSize, RuleName: keyword.value || undefined, ...sort.value }),
)

// 规则最近 24 小时汇总与实时状态（spec 0011）：表格数据刷新时一起刷新；接口不可用时这两列显示「—」
const ruleStats = ref(new Map<number, RuleStats>())
async function loadStats() {
  try {
    ruleStats.value = new Map((await statsApi.rules(24)).map((s) => [s.RuleId, s]))
  } catch {
    ruleStats.value = new Map()
  }
}
watch(rows, loadStats)

function statsLine(k: string, v: string) {
  return h('div', { style: 'display:flex;justify-content:space-between;gap:16px' }, [h('span', k), h('b', v)])
}

function onSorter(s: { columnKey: string; order: 'ascend' | 'descend' | false } | null) {
  if (!s || !s.order) sort.value = {}
  else sort.value = { OrderBy: s.columnKey === 'traffic' ? 'traffic' : s.columnKey === 'listenPort' ? 'listen_port' : 'created_at', Asc: s.order === 'ascend' }
  search()
}

/* ---------- 表单（新建 / 编辑） ---------- */
const show = ref(false)
const saving = ref(false)
const editing = ref<Rule | null>(null)
const formRef = ref<FormInst | null>(null)
const inbounds = ref<StanderNode[]>([])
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

const inboundOptions = computed<SelectOption[]>(() =>
  inbounds.value.map((n) => ({
    label: `${n.nodeName}${nodeAddress(n) ? ' · ' + nodeAddress(n) : '（未接入）'}`,
    value: n.id,
    disabled: !nodeAddress(n),
  })),
)
const chainOptions = computed<SelectOption[]>(() => [
  { label: '不使用隧道（入口直连目标）', value: 0, disabled: !!editing.value },
  ...nodeChains.value.map((c) => ({ label: `${c.chainName} · ${c.protocol} · ${c.node?.nodeName ?? ''}`, value: c.id })),
])
const selectedInbound = computed(() => inbounds.value.find((n) => n.id === form.NodeId))
const selectedChain = computed(() => nodeChains.value.find((c) => c.id === form.ChainId))

watch(
  () => form.NodeId,
  async (id) => {
    nodeChains.value = []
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

async function loadInbounds() {
  try {
    inbounds.value = (await nodeApi.list({ PageNo: -1, nodeType: 'inbound' })).pageData || []
  } catch (e: any) {
    message.error(e.message)
  }
}

function openCreate() {
  editing.value = null
  Object.assign(form, { RuleName: '', NodeId: null, ChainId: 0, ListenPort: null, RemoteAddr: '' })
  show.value = true
  loadInbounds()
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
  loadInbounds()
}

async function submit() {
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
      await ruleApi.add({
        RuleName: form.RuleName,
        NodeId: form.NodeId!,
        ListenPort: form.ListenPort!,
        RemoteAddr: form.RemoteAddr.trim(),
        ChainId: form.ChainId || 0,
        ChainType: selectedChain.value?.protocol || 'TCP',
      })
      message.success('规则已创建，转发已生效')
    }
    show.value = false
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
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

const columns: DataTableColumns<Rule> = [
  {
    title: '规则',
    key: 'ruleName',
    minWidth: 170,
    render: (r) =>
      h('div', [
        h('div', { class: 'cell-title' }, r.ruleName || `#${r.id}`),
        h('div', { class: 'cell-sub' }, [
          entryAddr(r)
            ? h(CopyText, { text: `${entryAddr(r)}:${r.listenPort}`, display: `${entryAddr(r)}:${r.listenPort}` })
            : `端口 ${r.listenPort}`,
        ]),
      ]),
  },
  {
    title: '链路',
    key: 'path',
    minWidth: 380,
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
    title: '已用流量',
    key: 'traffic',
    width: 130,
    sorter: true,
    render: (r) => h('span', { class: 'mono', style: 'font-weight:600' }, formatBytes(r.traffic)),
  },
  {
    title: '近 24 小时',
    key: 'day',
    width: 150,
    render: (r) => {
      const s = ruleStats.value.get(r.id)
      if (!s || (!s.Raw && !s.Conns)) return h('span', { class: 'muted' }, '—')
      const fail = failRate(s.DialFails, s.Conns)
      return h(NTooltip, null, {
        trigger: () =>
          h('div', { class: 'mono', style: 'font-size:12px;line-height:1.5' }, [
            s.Up || s.Down
              ? [h('div', `↑ ${formatBytes(s.Up)}`), h('div', `↓ ${formatBytes(s.Down)}`)]
              : h('div', formatBytes(s.Raw)),
            fail !== null && fail >= 5 ? h('div', { style: 'color:var(--alert)' }, `失败 ${fail.toFixed(1)}%`) : null,
          ]),
        default: () =>
          h('div', { style: 'min-width:180px' }, [
            statsLine('上行', formatBytes(s.Up)),
            statsLine('下行', formatBytes(s.Down)),
            s.Raw > s.Up + s.Down ? statsLine('未拆分（旧版 agent）', formatBytes(s.Raw - s.Up - s.Down)) : null,
            statsLine('计费', formatBytes(s.Billed)),
            statsLine('新建连接', String(s.Conns)),
            statsLine('峰值并发', String(s.PeakConns)),
            statsLine('建连失败', fail === null ? '—' : `${s.DialFails}（${fail.toFixed(1)}%）`),
            statsLine('平均建连', s.AvgDialMs ? `${s.AvgDialMs} ms` : '—'),
          ]),
      })
    },
  },
  {
    title: '实时',
    key: 'live',
    width: 130,
    render: (r) => {
      const s = ruleStats.value.get(r.id)
      if (!s?.UpdatedAt) return h('span', { class: 'muted' }, '—')
      const conns = s.ActiveConns + s.UDPSessions
      return h(NTooltip, null, {
        trigger: () =>
          h('div', { class: 'mono', style: 'font-size:12px;line-height:1.5' }, [
            h('div', { style: conns ? 'font-weight:600' : '' }, `${conns} 连接`),
            h('div', { class: 'muted' }, `${formatRate(s.UpRate + s.DownRate)}`),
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
    width: 110,
    sorter: true,
    render: (r) =>
      h(NTooltip, null, { trigger: () => h('span', { class: 'muted' }, fromNow(r.createdAt)), default: () => formatTime(r.createdAt) }),
  },
  {
    title: '操作',
    key: 'actions',
    width: 210,
    fixed: 'right',
    render: (r) =>
      h(NSpace, { size: 4, wrap: false }, () => [
        h(NButton, { size: 'small', quaternary: true, type: 'primary', onClick: () => test(r) }, { icon: () => h(NIcon, { component: Bolt }), default: () => '测速' }),
        h(NButton, { size: 'small', quaternary: true, onClick: () => openEdit(r) }, { icon: () => h(NIcon, { component: Pencil }), default: () => '编辑' }),
        h(NPopconfirm, { onPositiveClick: () => remove(r) }, {
          trigger: () => h(NButton, { size: 'small', quaternary: true, type: 'error' }, { icon: () => h(NIcon, { component: Trash }) }),
          default: () => `删除规则「${r.ruleName}」？端口 ${r.listenPort} 将立即停止转发`,
        }),
      ]),
  },
]

onMounted(() => {
  load()
  if (route.query.create) openCreate()
})
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>转发规则</h1>
        <p>入口节点监听端口，可经隧道中转后转发到目标地址。流量按链路上节点倍率计费。</p>
      </div>
      <NButton type="primary" @click="openCreate"><template #icon><NIcon :component="Plus" /></template>新建转发</NButton>
    </div>

    <div class="panel">
      <div class="toolbar">
        <NInput v-model:value="keyword" placeholder="搜索规则名称" clearable style="width: 240px" @keyup.enter="search" @clear="search">
          <template #prefix><NIcon :component="Search" /></template>
        </NInput>
        <NButton secondary @click="search">搜索</NButton>
        <div class="spacer" />
        <NButton quaternary @click="load"><template #icon><NIcon :component="Refresh" /></template></NButton>
      </div>
      <NDataTable
        remote
        :columns="columns"
        :data="rows"
        :loading="loading"
        :pagination="pagination"
        :row-key="(r: Rule) => r.id"
        :bordered="false"
        :scroll-x="1380"
        @update:sorter="onSorter"
      >
        <template #empty>
          <EmptyState :icon="Route" title="还没有转发规则" desc="选择入口节点和端口，填写目标地址即可开始转发">
            <NButton type="primary" size="small" @click="openCreate">新建转发</NButton>
          </EmptyState>
        </template>
      </NDataTable>
    </div>

    <!-- 新建 / 编辑 -->
    <NModal v-model:show="show" preset="card" :title="editing ? '编辑转发规则' : '新建转发规则'" style="width: 600px; max-width: 94vw" :mask-closable="!saving">
      <NForm ref="formRef" :model="form" :rules="formRules" label-placement="top">
        <NFormItem label="规则名称" path="RuleName"><NInput v-model:value="form.RuleName" placeholder="例如：游戏加速-东京" /></NFormItem>
        <div class="row2">
          <NFormItem label="入口节点" path="NodeId">
            <NSelect v-model:value="form.NodeId" :options="inboundOptions" filterable placeholder="选择入口节点" :disabled="!!editing" />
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
          :entry="selectedInbound?.nodeName || '入口节点'"
          :entry-addr="nodeAddress(selectedInbound)"
          :port="form.ListenPort || undefined"
          :chain="selectedChain?.chainName"
          :chain-proto="selectedChain?.protocol"
          :target="form.RemoteAddr || '目标地址'"
        />
      </div>
      <NAlert v-if="editing" type="default" :bordered="false" style="margin-top: 12px; font-size: 12.5px">
        入口节点不可修改；如需改为直连，请删除后重建。
      </NAlert>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="show = false">取消</NButton>
          <NButton type="primary" :loading="saving" @click="submit">{{ editing ? '保存' : '创建并生效' }}</NButton>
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
  </div>
</template>

<style scoped>
.row2 { display: grid; grid-template-columns: 1fr 160px; gap: 12px; }
.preview { padding: 14px 16px; border-radius: 12px; border: 1px dashed var(--line); background: var(--surface-2); }
.testing { display: flex; flex-direction: column; align-items: center; gap: 14px; padding: 40px 0; }
@media (max-width: 560px) { .row2 { grid-template-columns: 1fr; } }
</style>
