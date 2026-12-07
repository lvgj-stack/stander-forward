<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import {
  NButton, NDataTable, NIcon, NInput, NInputNumber, NModal, NForm, NFormItem, NSelect, NSwitch, NTag, NPopconfirm, NSpace, NProgress,
  NDatePicker, NCheckbox, NTooltip, useMessage, type DataTableColumns, type FormInst, type FormRules,
} from 'naive-ui'
import { Plus, Search, Refresh, Trash, Key, Calendar, Pencil, Users as UsersIcon } from '@vicons/tabler'
import { planApi, roleApi, standerUserApi, userApi } from '@/api'
import type { AdminUser, Role, StanderUser, TrafficPlan } from '@/api/types'
import { useTable } from '@/composables/useTable'
import { formatBytes, formatTime, isValidTime, PERIOD_LABEL, PLAN_STATUS_TAG } from '@/utils/format'
import { useUserStore } from '@/stores/user'
import EmptyState from '@/components/EmptyState.vue'
import dayjs from 'dayjs'

const message = useMessage()
const me = useUserStore()
const keyword = ref('')
const roles = ref<Role[]>([])
const plans = ref<TrafficPlan[]>([])
const planUsers = ref<Map<number, StanderUser>>(new Map())

const { rows, loading, pagination, load, search } = useTable<AdminUser>(async (pageNo, pageSize) => {
  const [list, su] = await Promise.all([
    userApi.list({ pageNo, pageSize, username: keyword.value || undefined }),
    standerUserApi.list({ PageNo: 1, PageSize: 1000 }).catch(() => ({ pageData: [] as StanderUser[], total: 0 })),
  ])
  planUsers.value = new Map((su.pageData || []).map((u) => [Number(u.id), u]))
  return list
})

const GB = 1024 ** 3
/** 字节 → GB，最多两位小数（套餐流量可以不是整 GB，spec 0019） */
const gbOf = (bytes: number) => +(bytes / GB).toFixed(2)

/* ---------- 套餐管理（spec 0019） ---------- */
// 每个套餐的绑定用户数（来自用户列表，删除前提示用；后端另有校验）
const planUserCount = computed(() => {
  const m = new Map<number, number>()
  for (const u of planUsers.value.values()) if (u.planId) m.set(u.planId, (m.get(u.planId) ?? 0) + 1)
  return m
})
const periodOptions = Object.entries(PERIOD_LABEL).map(([v, label]) => ({ label, value: Number(v) }))
function loadPlans() {
  return planApi.list().then((p) => (plans.value = p)).catch(() => {})
}

const planDlg = reactive({ show: false, id: 0, saving: false })
const planDlgRef = ref<FormInst | null>(null)
const planEdit = reactive({ name: '', gb: null as number | null, period: 0 })
// 编辑时 GB 值未改动则提交原字节数，避免两位小数的取整改动存量套餐
let planEditOrig = { gb: 0, bytes: 0 }
const planEditRules: FormRules = {
  name: { required: true, trigger: ['blur', 'input'], validator: (_r, v: string) => (v?.trim() ? true : new Error('请输入套餐名称')) },
  gb: { required: true, type: 'number', trigger: ['blur', 'change'], validator: (_r, v: number | null) => (v && v > 0 ? true : new Error('每周期流量必须大于 0')) },
}
const planEditHint = computed(() => {
  const n = planDlg.id ? planUserCount.value.get(planDlg.id) ?? 0 : 0
  return n ? `已有 ${n} 位用户使用该套餐：名称与流量立即生效；周期变化从各用户下一次重置起生效。` : ''
})
function openPlanCreate() {
  Object.assign(planEdit, { name: '', gb: 100, period: 0 })
  Object.assign(planDlg, { show: true, id: 0 })
}
function openPlanEdit(p: TrafficPlan) {
  planEditOrig = { gb: gbOf(p.totalTraffic), bytes: p.totalTraffic }
  Object.assign(planEdit, { name: p.planName ?? '', gb: planEditOrig.gb, period: p.period ?? 0 })
  Object.assign(planDlg, { show: true, id: p.id })
}
async function submitPlanEdit() {
  try { await planDlgRef.value?.validate() } catch { return }
  const gb = planEdit.gb!
  const body = {
    PlanName: planEdit.name.trim(),
    TotalTraffic: planDlg.id && gb === planEditOrig.gb ? planEditOrig.bytes : Math.round(gb * GB),
    Period: planEdit.period,
  }
  planDlg.saving = true
  try {
    if (planDlg.id) await planApi.edit({ ID: planDlg.id, ...body })
    else await planApi.add(body)
    message.success(planDlg.id ? '套餐已更新' : '套餐已创建')
    planDlg.show = false
    await loadPlans()
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    planDlg.saving = false
  }
}
async function removePlan(p: TrafficPlan) {
  try {
    await planApi.remove(p.id)
    message.success('套餐已删除')
    loadPlans()
  } catch (e: any) {
    message.error(e.message)
  }
}

/* ---------- 新建 ---------- */
const show = ref(false)
const saving = ref(false)
const formRef = ref<FormInst | null>(null)
const form = reactive({ username: '', password: '', roleIds: [] as number[], planId: null as number | null, enable: true })
const rules: FormRules = {
  username: { required: true, message: '请输入用户名', trigger: 'blur' },
  password: { required: true, min: 6, message: '密码至少 6 位', trigger: 'blur' },
  roleIds: { required: true, type: 'array', min: 1, message: '至少选择一个角色', trigger: 'change' },
}
const roleOptions = computed(() => roles.value.map((r) => ({ label: r.name, value: r.id, disabled: !r.enable })))
const planOptions = computed(() =>
  plans.value.map((p) => ({ label: `${p.planName} · ${gbOf(p.totalTraffic)} GB / ${PERIOD_LABEL[p.period ?? 0] ?? ''}`, value: p.id })),
)

function openCreate() {
  Object.assign(form, { username: '', password: '', roleIds: [], planId: plans.value[0]?.id ?? null, enable: true })
  show.value = true
}
async function submit() {
  try { await formRef.value?.validate() } catch { return }
  saving.value = true
  try {
    await userApi.add({ username: form.username.trim(), password: form.password, roleIds: form.roleIds, enable: form.enable, planId: form.planId ?? 0 })
    message.success('用户已创建')
    show.value = false
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}

async function toggleEnable(u: AdminUser, v: boolean) {
  try {
    await userApi.update(u.id, { enable: v })
    u.enable = v
    message.success(v ? '已启用' : '已禁用')
  } catch (e: any) {
    message.error(e.message)
  }
}

async function remove(u: AdminUser) {
  try {
    await userApi.remove(u.id)
    message.success('已删除')
    load()
  } catch (e: any) {
    message.error(e.message)
  }
}

/* ---------- 重置密码 ---------- */
const pwdUser = ref<AdminUser | null>(null)
const newPwd = ref('')
async function submitPwd() {
  if (!pwdUser.value) return
  if (newPwd.value.length < 6) {
    message.warning('密码至少 6 位')
    return false
  }
  try {
    await userApi.resetPassword(pwdUser.value.id, newPwd.value)
    message.success('密码已重置')
    pwdUser.value = null
  } catch (e: any) {
    message.error(e.message)
    return false
  }
}

/* ---------- 套餐与到期（spec 0013） ---------- */
const planUser = ref<AdminUser | null>(null)
const planForm = reactive({ planId: 0, expiration: null as number | null, resetTraffic: false })
const planOrig = reactive({ planId: 0, expiration: null as number | null })
const planSelectOptions = computed(() => [{ label: '不绑定套餐', value: 0 }, ...planOptions.value])
// 对话框里的说明：换套餐时周期如何处理（与后端 EditUser 一致）
const planHint = computed(() => {
  if (planForm.planId === planOrig.planId) return ''
  if (planForm.planId === 0) return '解绑后不再计量套餐用量，本期已用清零。'
  if (planOrig.planId === 0) return '绑定后从现在开始新的流量周期。'
  return '保留当前流量周期与已用流量；需要重新计算请勾选下方「从现在开始新周期」。'
})
function openPlan(u: AdminUser) {
  const su = planUsers.value.get(u.id)
  planOrig.planId = su?.planId ?? 0
  planOrig.expiration = su && isValidTime(su.expirationTime) ? dayjs(su.expirationTime!).valueOf() : null
  Object.assign(planForm, { planId: planOrig.planId, expiration: planOrig.expiration, resetTraffic: false })
  planUser.value = u
}
function extend(days: number) {
  const base = planForm.expiration && planForm.expiration > Date.now() ? planForm.expiration : Date.now()
  planForm.expiration = dayjs(base).add(days, 'day').valueOf()
}
async function submitPlan() {
  if (!planUser.value) return
  // 只提交有变化的部分
  const body: Parameters<typeof standerUserApi.edit>[0] = { ID: planUser.value.id }
  if (planForm.expiration !== planOrig.expiration) {
    if (planForm.expiration) body.ExpirationTime = dayjs(planForm.expiration).toISOString()
    else body.NeverExpire = true
  }
  if (planForm.planId !== planOrig.planId) body.PlanId = planForm.planId
  if (planForm.resetTraffic && planForm.planId !== 0) body.ResetTraffic = true
  if (Object.keys(body).length === 1) {
    planUser.value = null
    return
  }
  try {
    await standerUserApi.edit(body)
    message.success('套餐已更新')
    planUser.value = null
    load()
  } catch (e: any) {
    message.error(e.message)
    return false
  }
}

const columns: DataTableColumns<AdminUser> = [
  {
    title: '用户',
    key: 'username',
    minWidth: 200,
    render: (u) =>
      h('div', { style: 'display:flex;align-items:center;gap:10px' }, [
        h('div', { class: 'u-avatar' }, (u.username || '?').slice(0, 1).toUpperCase()),
        h('div', [
          h('div', { class: 'cell-title' }, [u.username, u.id === me.detail?.id ? h('span', { class: 'muted', style: 'font-weight:400;margin-left:6px;font-size:12px' }, '（我）') : null]),
          h('div', { style: 'margin-top:3px;display:flex;gap:4px;flex-wrap:wrap' },
            (u.roles || []).map((r) => h(NTag, { size: 'tiny', bordered: false, type: r.code === 'SUPER_ADMIN' ? 'warning' : 'default' }, { default: () => r.name }))),
        ]),
      ]),
  },
  {
    title: '套餐',
    key: 'plan',
    minWidth: 140,
    render: (u) => {
      const su = planUsers.value.get(u.id)
      const p = su?.traffic_plan
      if (!su?.planId || !p?.id) return h('span', { class: 'muted' }, '未绑定')
      return h('div', [h('div', p.planName), h('div', { class: 'cell-sub' }, `${gbOf(p.totalTraffic)} GB · ${PERIOD_LABEL[p.period ?? 0] ?? ''}`)])
    },
  },
  {
    title: '本期用量',
    key: 'usage',
    minWidth: 200,
    render: (u) => {
      const su = planUsers.value.get(u.id)
      const total = su?.traffic_plan?.totalTraffic || 0
      if (!su?.planId || !total) return h('span', { class: 'muted' }, '—')
      const used = su.UsedBytes ?? (su.UsedTraffic || 0) * GB
      const pct = Math.min((used / total) * 100, 100)
      const exceeded = su.Status === 'exceeded'
      return h('div', { style: 'min-width:160px' }, [
        h('div', { style: 'display:flex;justify-content:space-between;font-size:12px;margin-bottom:4px' }, [
          h('span', { class: 'mono' }, `${formatBytes(used, 1)} / ${gbOf(total)} GB`),
          exceeded
            ? h(NTag, { size: 'tiny', bordered: false, type: PLAN_STATUS_TAG.exceeded.type }, { default: () => PLAN_STATUS_TAG.exceeded.label })
            : h('span', { class: 'muted' }, `${pct.toFixed(0)}%`),
        ]),
        h(NProgress, { type: 'line', percentage: pct, showIndicator: false, height: 6, status: pct >= 90 ? 'error' : pct >= 70 ? 'warning' : 'success' }),
        isValidTime(su.resetTrafficTime) ? h('div', { class: 'cell-sub' }, `${formatTime(su.resetTrafficTime, 'YYYY-MM-DD')} 重置`) : null,
      ])
    },
  },
  {
    title: '到期',
    key: 'exp',
    width: 150,
    render: (u) => {
      const su = planUsers.value.get(u.id)
      if (!su?.planId) return h('span', { class: 'muted' }, '—')
      if (!isValidTime(su.expirationTime)) return h('span', { class: 'muted' }, '永不过期')
      const days = dayjs(su.expirationTime).diff(dayjs(), 'day')
      return h('div', [
        h('div', formatTime(su.expirationTime, 'YYYY-MM-DD')),
        h(NTag, { size: 'tiny', bordered: false, type: days < 0 ? 'error' : days < 7 ? 'warning' : 'success' }, { default: () => (days < 0 ? '已过期' : `剩 ${days} 天`) }),
      ])
    },
  },
  {
    title: '启用',
    key: 'enable',
    width: 80,
    render: (u) => h(NSwitch, { value: u.enable, size: 'small', disabled: u.id === me.detail?.id, onUpdateValue: (v: boolean) => toggleEnable(u, v) }),
  },
  {
    title: '操作',
    key: 'actions',
    width: 220,
    fixed: 'right',
    render: (u) =>
      h(NSpace, { size: 4, wrap: false }, () => [
        h(NButton, { size: 'small', quaternary: true, onClick: () => openPlan(u) }, { icon: () => h(NIcon, { component: Calendar }), default: () => '套餐' }),
        h(NButton, { size: 'small', quaternary: true, onClick: () => { pwdUser.value = u; newPwd.value = '' } }, { icon: () => h(NIcon, { component: Key }), default: () => '重置密码' }),
        h(NPopconfirm, { onPositiveClick: () => remove(u) }, {
          trigger: () => h(NButton, { size: 'small', quaternary: true, type: 'error', disabled: u.id === me.detail?.id }, { icon: () => h(NIcon, { component: Trash }) }),
          default: () => `删除用户「${u.username}」？`,
        }),
      ]),
  },
]

onMounted(async () => {
  load()
  roleApi.all().then((r) => (roles.value = r || [])).catch(() => {})
  loadPlans()
})
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>用户与套餐</h1>
        <p>管理控制台账号、角色、流量套餐与到期时间。</p>
      </div>
      <NButton type="primary" @click="openCreate"><template #icon><NIcon :component="Plus" /></template>新建用户</NButton>
    </div>

    <div class="plans">
      <div v-for="p in plans" :key="p.id" class="plan-chip panel">
        <div class="chip-head">
          <div class="cell-title chip-name" :title="p.planName">{{ p.planName }}</div>
          <div class="chip-actions">
            <NButton size="tiny" quaternary circle aria-label="编辑套餐" @click="openPlanEdit(p)">
              <template #icon><NIcon :component="Pencil" /></template>
            </NButton>
            <NTooltip v-if="planUserCount.get(p.id)">
              <template #trigger>
                <span><NButton size="tiny" quaternary circle disabled aria-label="删除套餐"><template #icon><NIcon :component="Trash" /></template></NButton></span>
              </template>
              {{ planUserCount.get(p.id) }} 位用户在使用，先为他们更换或解绑套餐
            </NTooltip>
            <NPopconfirm v-else @positive-click="removePlan(p)">
              <template #trigger>
                <NButton size="tiny" quaternary circle type="error" aria-label="删除套餐"><template #icon><NIcon :component="Trash" /></template></NButton>
              </template>
              删除套餐「{{ p.planName }}」？
            </NPopconfirm>
          </div>
        </div>
        <div class="big">{{ gbOf(p.totalTraffic) }}<small> GB</small></div>
        <div class="muted" style="font-size: 12px">{{ PERIOD_LABEL[p.period ?? 0] }} · {{ planUserCount.get(p.id) ?? 0 }} 位用户</div>
      </div>
      <button type="button" class="plan-chip plan-add" @click="openPlanCreate">
        <NIcon :component="Plus" :size="18" />
        <span>新建套餐</span>
      </button>
    </div>

    <div class="panel">
      <div class="toolbar">
        <NInput v-model:value="keyword" placeholder="搜索用户名" clearable style="width: 220px" @keyup.enter="search" @clear="search">
          <template #prefix><NIcon :component="Search" /></template>
        </NInput>
        <div class="spacer" />
        <NButton quaternary @click="load"><template #icon><NIcon :component="Refresh" /></template></NButton>
      </div>
      <NDataTable remote :columns="columns" :data="rows" :loading="loading" :pagination="pagination" :row-key="(u: AdminUser) => u.id" :bordered="false" :scroll-x="1100">
        <template #empty><EmptyState :icon="UsersIcon" title="没有用户" /></template>
      </NDataTable>
    </div>

    <NModal v-model:show="show" preset="card" title="新建用户" style="width: 480px; max-width: 92vw">
      <NForm ref="formRef" :model="form" :rules="rules" label-placement="top">
        <NFormItem label="用户名" path="username"><NInput v-model:value="form.username" :input-props="{ autocomplete: 'off' }" /></NFormItem>
        <NFormItem label="初始密码" path="password"><NInput v-model:value="form.password" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" /></NFormItem>
        <NFormItem label="角色" path="roleIds"><NSelect v-model:value="form.roleIds" multiple :options="roleOptions" /></NFormItem>
        <NFormItem label="流量套餐"><NSelect v-model:value="form.planId" :options="planOptions" placeholder="不绑定套餐" clearable /></NFormItem>
        <NFormItem label="立即启用" :show-feedback="false"><NSwitch v-model:value="form.enable" /></NFormItem>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="show = false">取消</NButton>
          <NButton type="primary" :loading="saving" @click="submit">创建</NButton>
        </NSpace>
      </template>
    </NModal>

    <NModal v-model:show="planDlg.show" preset="card" :title="planDlg.id ? '编辑套餐' : '新建套餐'" style="width: 440px; max-width: 92vw">
      <NForm ref="planDlgRef" :model="planEdit" :rules="planEditRules" label-placement="top">
        <NFormItem label="套餐名称" path="name">
          <NInput v-model:value="planEdit.name" :maxlength="64" show-count placeholder="如：月付 200G" />
        </NFormItem>
        <NFormItem label="每周期流量" path="gb">
          <NInputNumber v-model:value="planEdit.gb" :min="0.01" :precision="2" :step="10" style="width: 100%">
            <template #suffix>GB</template>
          </NInputNumber>
        </NFormItem>
        <NFormItem label="周期" :feedback="planEditHint" :show-feedback="!!planEditHint">
          <NSelect v-model:value="planEdit.period" :options="periodOptions" />
        </NFormItem>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="planDlg.show = false">取消</NButton>
          <NButton type="primary" :loading="planDlg.saving" @click="submitPlanEdit">{{ planDlg.id ? '保存' : '创建' }}</NButton>
        </NSpace>
      </template>
    </NModal>

    <NModal :show="!!pwdUser" preset="dialog" :title="`重置「${pwdUser?.username}」的密码`" positive-text="确认重置" negative-text="取消"
      @update:show="(v: boolean) => !v && (pwdUser = null)" @positive-click="submitPwd">
      <NInput v-model:value="newPwd" type="password" show-password-on="click" placeholder="新密码（至少 6 位）" style="margin-top: 8px" />
    </NModal>

    <NModal :show="!!planUser" preset="dialog" :title="`「${planUser?.username}」的套餐`" positive-text="保存" negative-text="取消"
      style="width: 460px; max-width: 92vw" @update:show="(v: boolean) => !v && (planUser = null)" @positive-click="submitPlan">
      <NForm label-placement="top" style="margin-top: 8px">
        <NFormItem label="流量套餐" :feedback="planHint" :show-feedback="!!planHint">
          <NSelect v-model:value="planForm.planId" :options="planSelectOptions" />
        </NFormItem>
        <NFormItem label="到期时间" :show-feedback="false">
          <div style="width: 100%">
            <NDatePicker v-model:value="planForm.expiration" type="datetime" clearable placeholder="永不过期" style="width: 100%" />
            <NSpace style="margin-top: 8px" :size="6">
              <NButton size="tiny" secondary @click="extend(30)">+30 天</NButton>
              <NButton size="tiny" secondary @click="extend(90)">+90 天</NButton>
              <NButton size="tiny" secondary @click="extend(180)">+180 天</NButton>
              <NButton size="tiny" secondary @click="extend(365)">+1 年</NButton>
              <NButton size="tiny" quaternary @click="planForm.expiration = null">永不过期</NButton>
            </NSpace>
          </div>
        </NFormItem>
        <NCheckbox v-model:checked="planForm.resetTraffic" :disabled="planForm.planId === 0" style="margin-top: 14px">
          从现在开始新的流量周期（本期已用清零）
        </NCheckbox>
      </NForm>
    </NModal>
  </div>
</template>

<style scoped>
.plans { display: grid; grid-template-columns: repeat(auto-fill, minmax(190px, 1fr)); gap: 12px; margin-bottom: 16px; }
.plan-chip { padding: 14px 16px; min-width: 0; }
.chip-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; margin: -4px -6px 0 0; }
.chip-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.chip-actions { display: flex; gap: 2px; flex-shrink: 0; }
.plan-add {
  display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 6px; min-height: 96px;
  border: 1.5px dashed var(--line); border-radius: 14px; background: transparent; color: var(--text-3);
  font: inherit; font-size: 13px; cursor: pointer; transition: color 0.15s, border-color 0.15s, background 0.15s;
}
.plan-add:hover, .plan-add:focus-visible { color: var(--signal-text); border-color: var(--signal); background: var(--signal-soft); outline: none; }
.big { font-size: 24px; font-weight: 700; margin: 4px 0 2px; font-variant-numeric: tabular-nums; }
.big small { font-size: 13px; color: var(--text-3); font-weight: 500; }
:deep(.u-avatar) { width: 32px; height: 32px; border-radius: 50%; display: grid; place-items: center; font-family: var(--font-display); font-size: 13px; font-weight: 700; color: #1a1203; background: var(--signal); flex-shrink: 0; }
</style>
