<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import {
  NButton, NDataTable, NIcon, NInput, NModal, NForm, NFormItem, NSelect, NSwitch, NTag, NPopconfirm, NSpace, NProgress,
  NDatePicker, NCheckbox, useMessage, type DataTableColumns, type FormInst, type FormRules,
} from 'naive-ui'
import { Plus, Search, Refresh, Trash, Key, Calendar, Users as UsersIcon } from '@vicons/tabler'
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
  plans.value.map((p) => ({ label: `${p.planName} · ${Math.round(p.totalTraffic / GB)} GB / ${PERIOD_LABEL[p.period ?? 0] ?? ''}`, value: p.id })),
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
      return h('div', [h('div', p.planName), h('div', { class: 'cell-sub' }, `${Math.round(p.totalTraffic / GB)} GB · ${PERIOD_LABEL[p.period ?? 0] ?? ''}`)])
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
          h('span', { class: 'mono' }, `${formatBytes(used, 1)} / ${Math.round(total / GB)} GB`),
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
  planApi.list().then((p) => (plans.value = p)).catch(() => {})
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

    <div v-if="plans.length" class="plans">
      <div v-for="p in plans" :key="p.id" class="plan-chip panel">
        <div class="cell-title">{{ p.planName }}</div>
        <div class="big">{{ Math.round(p.totalTraffic / GB) }}<small> GB</small></div>
        <div class="muted" style="font-size: 12px">{{ PERIOD_LABEL[p.period ?? 0] }} · {{ [...planUsers.values()].filter((u) => u.planId === p.id).length }} 位用户</div>
      </div>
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
.plan-chip { padding: 14px 16px; }
.big { font-size: 24px; font-weight: 700; margin: 4px 0 2px; font-variant-numeric: tabular-nums; }
.big small { font-size: 13px; color: var(--text-3); font-weight: 500; }
:deep(.u-avatar) { width: 32px; height: 32px; border-radius: 50%; display: grid; place-items: center; font-family: var(--font-display); font-size: 13px; font-weight: 700; color: #1a1203; background: var(--signal); flex-shrink: 0; }
</style>
