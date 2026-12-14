<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import {
  NButton, NDataTable, NIcon, NInput, NInputNumber, NModal, NForm, NFormItem, NRadioGroup, NRadioButton, NSelect,
  NPopconfirm, NSpace, NSwitch, NTooltip, useMessage, type DataTableColumns, type FormInst, type FormRules,
} from 'naive-ui'
import { Plus, Search, Refresh, Pencil, Trash, Link, Users } from '@vicons/tabler'
import { chainApi, nodeApi, roleApi } from '@/api'
import type { Chain, Grant, Role, StanderNode } from '@/api/types'
import { useUserStore } from '@/stores/user'
import { useTable } from '@/composables/useTable'
import { formatTime, fromNow, nodeAddress } from '@/utils/format'
import { grantRoleOptions, roleName } from '@/utils/grants'
import CopyText from '@/components/CopyText.vue'
import EmptyState from '@/components/EmptyState.vue'

const message = useMessage()
const user = useUserStore()
const filter = reactive({ name: '', proto: '' })
const { rows, loading, pagination, load, search } = useTable<Chain>((PageNo, PageSize) =>
  chainApi.list({ PageNo, PageSize, ChainName: filter.name || undefined, Protocol: filter.proto || undefined }),
)

/* ---------- 新建 ---------- */
const showCreate = ref(false)
const saving = ref(false)
const formRef = ref<FormInst | null>(null)
const nodes = ref<StanderNode[]>([])
const form = reactive({ Name: '', NodeId: null as number | null, Port: null as number | null, ChainType: 'TLS', PreferIpv6: false })
const rules: FormRules = {
  Name: { required: true, message: '请输入隧道名称', trigger: 'blur' },
  NodeId: { required: true, type: 'number', message: '请选择出口节点', trigger: 'change' },
  Port: { required: true, type: 'number', message: '请输入端口', trigger: 'blur' },
}
const nodeOptions = computed(() =>
  nodes.value.map((n) => ({
    label: `${n.nodeName}${nodeAddress(n) ? ' · ' + nodeAddress(n) : '（未接入）'}`,
    value: n.id,
    disabled: !nodeAddress(n),
  })),
)
const selectedNode = computed(() => nodes.value.find((n) => n.id === form.NodeId))

async function openCreate() {
  Object.assign(form, { Name: '', NodeId: null, Port: null, ChainType: 'TLS', PreferIpv6: false })
  showCreate.value = true
  try {
    nodes.value = (await nodeApi.list({ PageNo: -1, nodeType: 'outbound', Scene: 'AddChainScene' })).pageData || []
  } catch (e: any) {
    message.error(e.message)
  }
}
async function submitCreate() {
  try { await formRef.value?.validate() } catch { return }
  saving.value = true
  try {
    await chainApi.add({ Name: form.Name, NodeId: form.NodeId!, Port: form.Port!, ChainType: form.ChainType, PreferIpv6: form.PreferIpv6 })
    message.success('隧道已创建')
    showCreate.value = false
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}

/* ---------- 重命名 ---------- */
const renaming = ref<Chain | null>(null)
const newName = ref('')
function openRename(c: Chain) {
  renaming.value = c
  newName.value = c.chainName || ''
}
async function submitRename() {
  if (!renaming.value || !newName.value.trim()) return
  try {
    await chainApi.edit({ ID: renaming.value.id, ChainName: newName.value.trim() })
    message.success('已更新')
    renaming.value = null
    load()
  } catch (e: any) {
    message.error(e.message)
  }
}

async function remove(c: Chain) {
  try {
    await chainApi.remove(c.id)
    message.success('已删除')
    load()
  } catch (e: any) {
    message.error(e.message)
  }
}

/* ---------- 授权角色（spec 0022，仅超级管理员） ---------- */
// 隧道 -> 授权的角色 code；null 表示接口不可用（旧控制面），不显示授权列和按钮
const grantsOf = ref<Map<number, string[]> | null>(null)
const roles = ref<Role[]>([])
async function loadGrants() {
  if (!user.isAdmin) return
  const [grants, all] = await Promise.all([
    chainApi.grants().then((l) => l || []).catch(() => null as Grant[] | null),
    roleApi.all().catch(() => [] as Role[]),
  ])
  grantsOf.value = grants ? new Map(grants.map((g) => [g.ID, g.RoleCodes])) : null
  roles.value = all
}
const roleOptions = computed(() => grantRoleOptions(roles.value))
const granting = ref<Chain | null>(null)
const grantCodes = ref<string[]>([])
const grantSaving = ref(false)
function openGrant(c: Chain) {
  granting.value = c
  grantCodes.value = [...(grantsOf.value?.get(c.id) ?? [])]
}
async function submitGrant() {
  if (!granting.value) return
  grantSaving.value = true
  try {
    await chainApi.setGrants(granting.value.id, grantCodes.value)
    message.success('授权已更新')
    granting.value = null
    loadGrants()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    grantSaving.value = false
  }
}
function refresh() {
  load()
  loadGrants()
}

const addr = (c: Chain) => (c.ip ? (c.ip.includes(':') ? `[${c.ip}]:${c.port}` : `${c.ip}:${c.port}`) : '')

const grantColumn: DataTableColumns<Chain>[number] = {
  title: '授权角色',
  key: 'grants',
  minWidth: 180,
  render: (r) => {
    const codes = grantsOf.value?.get(r.id)
    if (!codes?.length) return h('span', { class: 'muted' }, '无')
    return h('div', { class: 'chips' }, codes.map((code) =>
      h(NTooltip, null, { trigger: () => h('span', { class: 'role-chip' }, roleName(roles.value, code)), default: () => code })))
  },
}
const showGrants = computed(() => user.isAdmin && grantsOf.value !== null)
const columns = computed<DataTableColumns<Chain>>(() => [
  {
    title: '隧道',
    key: 'chainName',
    minWidth: 200,
    render: (r) =>
      h('div', [h('div', { class: 'cell-title' }, r.chainName || `#${r.id}`), h('div', { class: 'cell-sub' }, `ID ${r.id}`)]),
  },
  {
    title: '协议',
    key: 'protocol',
    width: 90,
    render: (r) => h('span', { class: ['proto-chip', (r.protocol || 'TCP').toLowerCase()] }, r.protocol || 'TCP'),
  },
  {
    title: '出口节点',
    key: 'node',
    minWidth: 180,
    render: (r) =>
      h('div', { style: 'display:flex;align-items:center;gap:8px' }, [
        h('span', { class: ['status-dot', nodeAddress(r.node) ? 'on' : 'off'] }),
        h('span', r.node?.nodeName || `#${r.nodeId}`),
      ]),
  },
  {
    title: '隧道地址',
    key: 'ip',
    minWidth: 220,
    render: (r) => (addr(r) ? h(CopyText, { text: addr(r) }) : h('span', { class: 'muted' }, '—')),
  },
  ...(showGrants.value ? [grantColumn] : []),
  {
    title: '创建',
    key: 'createdAt',
    width: 120,
    render: (r) =>
      h(NTooltip, null, { trigger: () => h('span', { class: 'muted' }, fromNow(r.createdAt)), default: () => formatTime(r.createdAt) }),
  },
  {
    title: '操作',
    key: 'actions',
    width: showGrants.value ? 210 : 140,
    fixed: 'right',
    render: (r) =>
      h(NSpace, { size: 4, wrap: false }, () => [
        h(NButton, { size: 'small', quaternary: true, onClick: () => openRename(r) }, { icon: () => h(NIcon, { component: Pencil }), default: () => '重命名' }),
        showGrants.value
          ? h(NButton, { size: 'small', quaternary: true, onClick: () => openGrant(r) }, { icon: () => h(NIcon, { component: Users }), default: () => '授权' })
          : null,
        h(NPopconfirm, { onPositiveClick: () => remove(r) }, {
          trigger: () => h(NButton, { size: 'small', quaternary: true, type: 'error' }, { icon: () => h(NIcon, { component: Trash }) }),
          default: () => `删除隧道「${r.chainName}」？使用它的规则将中断`,
        }),
      ]),
  },
])

onMounted(() => {
  load()
  loadGrants()
})
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>隧道</h1>
        <p>隧道部署在出口节点上，入口节点通过 TLS / TCP 隧道把流量中转到目标，提升线路质量。</p>
      </div>
      <NButton type="primary" @click="openCreate"><template #icon><NIcon :component="Plus" /></template>新建隧道</NButton>
    </div>

    <div class="panel">
      <div class="toolbar">
        <NInput v-model:value="filter.name" placeholder="搜索隧道名称" clearable style="width: 220px" @keyup.enter="search" @clear="search">
          <template #prefix><NIcon :component="Search" /></template>
        </NInput>
        <NRadioGroup v-model:value="filter.proto" @update:value="search">
          <NRadioButton value="">全部</NRadioButton>
          <NRadioButton value="TLS">TLS</NRadioButton>
          <NRadioButton value="TCP">TCP</NRadioButton>
        </NRadioGroup>
        <div class="spacer" />
        <NButton quaternary @click="refresh"><template #icon><NIcon :component="Refresh" /></template></NButton>
      </div>
      <NDataTable remote :columns="columns" :data="rows" :loading="loading" :pagination="pagination" :row-key="(r: Chain) => r.id" :bordered="false" :scroll-x="showGrants ? 1210 : 960">
        <template #empty>
          <EmptyState :icon="Link" title="还没有隧道" desc="先添加出口节点，再在其上创建隧道">
            <NButton type="primary" size="small" @click="openCreate">新建隧道</NButton>
          </EmptyState>
        </template>
      </NDataTable>
    </div>

    <NModal v-model:show="showCreate" preset="card" title="新建隧道" style="width: 520px; max-width: 92vw">
      <NForm ref="formRef" :model="form" :rules="rules" label-placement="top">
        <NFormItem label="隧道名称" path="Name"><NInput v-model:value="form.Name" placeholder="例如：日本-IIJ-TLS" /></NFormItem>
        <NFormItem label="出口节点" path="NodeId">
          <NSelect v-model:value="form.NodeId" :options="nodeOptions" filterable placeholder="选择已接入的出口节点" />
        </NFormItem>
        <div class="row2">
          <NFormItem label="隧道端口" path="Port">
            <NInputNumber v-model:value="form.Port" :min="1" :max="65535" :show-button="false" placeholder="1-65535" style="width: 100%" />
          </NFormItem>
          <NFormItem label="协议">
            <NRadioGroup v-model:value="form.ChainType">
              <NRadioButton value="TLS">TLS 加密</NRadioButton>
              <NRadioButton value="TCP">TCP 直传</NRadioButton>
            </NRadioGroup>
          </NFormItem>
        </div>
        <NFormItem label="优先使用 IPv6" :show-feedback="false">
          <NSpace align="center">
            <NSwitch v-model:value="form.PreferIpv6" :disabled="!selectedNode?.ipv6" />
            <span class="muted" style="font-size: 12px">{{ selectedNode?.ipv6 ? selectedNode.ipv6 : '所选节点没有 IPv6 地址' }}</span>
          </NSpace>
        </NFormItem>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="showCreate = false">取消</NButton>
          <NButton type="primary" :loading="saving" @click="submitCreate">创建</NButton>
        </NSpace>
      </template>
    </NModal>

    <NModal :show="!!renaming" preset="dialog" title="重命名隧道" positive-text="保存" negative-text="取消"
      @update:show="(v: boolean) => !v && (renaming = null)" @positive-click="submitRename">
      <NInput v-model:value="newName" placeholder="隧道名称" style="margin-top: 8px" @keyup.enter="submitRename" />
    </NModal>

    <NModal :show="!!granting" preset="card" :title="`授权隧道「${granting?.chainName ?? ''}」`" style="width: 480px; max-width: 92vw"
      :mask-closable="!grantSaving" @update:show="(v: boolean) => !v && (granting = null)">
      <NFormItem label="授权角色" :show-feedback="false">
        <NSelect v-model:value="grantCodes" :options="roleOptions" multiple filterable clearable placeholder="不授权（仅超级管理员与创建者可用）" />
      </NFormItem>
      <div class="muted" style="font-size: 12px; margin-top: 8px">当前角色在列的用户新建 / 编辑规则时可以选这条隧道（仍受入口的可选出口限制）。撤销授权不影响已有规则。</div>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="granting = null">取消</NButton>
          <NButton type="primary" :loading="grantSaving" @click="submitGrant">保存</NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.row2 { display: grid; grid-template-columns: 1fr auto; gap: 12px; }
:deep(.chips) { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
:deep(.role-chip) { font-size: 12.5px; padding: 2px 10px; border: 1px solid var(--line); border-radius: 14px; background: var(--surface-2); }
</style>
