<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  NButton, NIcon, NInput, NInputNumber, NModal, NForm, NFormItem, NSelect, NSwitch, NSpace, NTag, NPopconfirm,
  NSkeleton, NTooltip, useMessage,
} from 'naive-ui'
import { Plus, Refresh, Trash, Stack2, X } from '@vicons/tabler'
import { chainApi, chainGroupApi } from '@/api'
import type { Chain, ChainGroup, ChainGroupMember } from '@/api/types'
import EmptyState from '@/components/EmptyState.vue'

const message = useMessage()
const loading = ref(false)
const groups = ref<ChainGroup[]>([])

async function load() {
  loading.value = true
  try {
    groups.value = (await chainGroupApi.list()).pageData || []
  } catch (e: any) {
    message.error(e.message)
  } finally {
    loading.value = false
  }
}

async function remove(g: ChainGroup) {
  try {
    await chainGroupApi.remove(g.ChainGroupID)
    message.success('已删除')
    load()
  } catch (e: any) {
    message.error(e.message)
  }
}

/* ---------- 新建 ---------- */
const show = ref(false)
const saving = ref(false)
const chains = ref<Chain[]>([])
const name = ref('')
const members = ref<(Omit<ChainGroupMember, 'ID'> & { ID: number | null })[]>([])
const chainOptions = computed(() =>
  chains.value.map((c) => ({ label: `${c.chainName} · ${c.protocol} · ${c.node?.nodeName ?? ''}`, value: c.id })),
)
const blank = () => ({ ID: null, Backup: false, MaxFails: 2, Timeout: 10, Weight: 1 })

async function openCreate() {
  name.value = ''
  members.value = [blank(), blank()]
  show.value = true
  try {
    chains.value = (await chainApi.list({ PageNo: -1 })).pageData || []
  } catch (e: any) {
    message.error(e.message)
  }
}

async function submit() {
  const valid = members.value.filter((m) => m.ID)
  if (!name.value.trim()) return message.warning('请输入隧道组名称')
  if (!valid.length) return message.warning('至少选择一条隧道')
  saving.value = true
  try {
    await chainGroupApi.add({ Name: name.value.trim(), Chains: valid as ChainGroupMember[] })
    message.success('隧道组已创建')
    show.value = false
    load()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    saving.value = false
  }
}

const totalWeight = (g: ChainGroup) => g.Chains.filter((c) => !c.Backup).reduce((s, c) => s + (c.Weight || 0), 0) || 1
onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1>隧道组</h1>
        <p>把多条隧道组合成负载均衡 / 主备池，按权重分流，失败自动切换到备用隧道。</p>
      </div>
      <NSpace>
        <NButton secondary @click="load"><template #icon><NIcon :component="Refresh" /></template>刷新</NButton>
        <NButton type="primary" @click="openCreate"><template #icon><NIcon :component="Plus" /></template>新建隧道组</NButton>
      </NSpace>
    </div>

    <div v-if="loading" class="grid">
      <div v-for="i in 3" :key="i" class="panel g-card"><NSkeleton text :repeat="4" /></div>
    </div>
    <div v-else-if="groups.length" class="grid">
      <div v-for="g in groups" :key="g.ChainGroupID" class="panel g-card">
        <div class="g-head">
          <div class="g-icon"><NIcon :component="Stack2" :size="18" /></div>
          <div class="g-title">
            <div class="cell-title">{{ g.ChainGroupName }}</div>
            <div class="cell-sub mono">{{ g.ChainGroupID }}</div>
          </div>
          <NPopconfirm @positive-click="remove(g)">
            <template #trigger>
              <NButton quaternary circle size="small" type="error"><template #icon><NIcon :component="Trash" /></template></NButton>
            </template>
            删除隧道组「{{ g.ChainGroupName }}」？
          </NPopconfirm>
        </div>
        <div class="members">
          <div v-for="m in g.Chains" :key="m.ID" class="member">
            <div class="m-top">
              <span class="m-name">{{ m.ChainName || `#${m.ID}` }}</span>
              <NTag v-if="m.Backup" size="tiny" type="warning" :bordered="false">备用</NTag>
              <span v-else class="mono muted m-w">{{ Math.round(((m.Weight || 0) / totalWeight(g)) * 100) }}%</span>
            </div>
            <NTooltip>
              <template #trigger>
                <div class="m-bar"><div :class="{ backup: m.Backup }" :style="{ width: m.Backup ? '100%' : ((m.Weight || 0) / totalWeight(g)) * 100 + '%' }" /></div>
              </template>
              权重 {{ m.Weight }} · 最大失败 {{ m.MaxFails }} 次 · 超时 {{ m.Timeout }}s
            </NTooltip>
          </div>
        </div>
        <div class="g-foot muted">{{ g.Chains.length }} 条隧道 · {{ g.Chains.filter((c) => c.Backup).length }} 条备用</div>
      </div>
    </div>
    <div v-else class="panel">
      <EmptyState :icon="Stack2" title="还没有隧道组" desc="隧道组可以让一条转发规则同时使用多条隧道">
        <NButton type="primary" size="small" @click="openCreate">新建隧道组</NButton>
      </EmptyState>
    </div>

    <NModal v-model:show="show" preset="card" title="新建隧道组" style="width: 760px; max-width: 95vw">
      <NForm label-placement="top">
        <NFormItem label="隧道组名称"><NInput v-model:value="name" placeholder="例如：日本负载池" /></NFormItem>
      </NForm>
      <div class="m-head">
        <span>成员隧道</span><span>权重</span><span>最大失败</span><span>超时(s)</span><span>备用</span><span />
      </div>
      <div v-for="(m, i) in members" :key="i" class="m-row">
        <NSelect v-model:value="m.ID" :options="chainOptions" filterable placeholder="选择隧道" />
        <NInputNumber v-model:value="m.Weight" :min="1" :show-button="false" />
        <NInputNumber v-model:value="m.MaxFails" :min="1" :show-button="false" />
        <NInputNumber v-model:value="m.Timeout" :min="1" :show-button="false" />
        <NSwitch v-model:value="m.Backup" />
        <NButton quaternary circle size="small" :disabled="members.length <= 1" @click="members.splice(i, 1)">
          <template #icon><NIcon :component="X" /></template>
        </NButton>
      </div>
      <NButton dashed block style="margin-top: 8px" @click="members.push(blank())">
        <template #icon><NIcon :component="Plus" /></template>添加成员
      </NButton>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="show = false">取消</NButton>
          <NButton type="primary" :loading="saving" @click="submit">创建</NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 16px; }
.g-card { padding: 18px 20px; display: flex; flex-direction: column; gap: 14px; }
.g-head { display: flex; align-items: center; gap: 12px; }
.g-icon { width: 36px; height: 36px; border-radius: 10px; display: grid; place-items: center; color: var(--line-tls); border: 2px solid var(--line-tls); border-radius: 50%; background: var(--surface); }
.g-title { flex: 1; min-width: 0; }
.g-title .cell-sub { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 11px; }
.members { display: flex; flex-direction: column; gap: 10px; }
.m-top { display: flex; align-items: center; gap: 6px; font-size: 13px; margin-bottom: 4px; }
.m-name { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.m-w { font-size: 12px; }
.m-bar { height: 6px; background: var(--surface-2); border-radius: 3px; overflow: hidden; }
.m-bar div { height: 100%; background: var(--line-tls); border-radius: 3px; }
.m-bar div.backup { background: repeating-linear-gradient(45deg, color-mix(in srgb, var(--signal) 55%, transparent) 0 4px, transparent 4px 8px); }
.g-foot { font-size: 12px; border-top: 1px solid var(--line); padding-top: 10px; }
.m-head, .m-row { display: grid; grid-template-columns: minmax(0, 1fr) 80px 80px 80px 50px 32px; gap: 8px; align-items: center; }
.m-head { font-size: 12px; color: var(--text-3); margin-bottom: 6px; }
.m-row { margin-bottom: 8px; }
@media (max-width: 640px) {
  .m-head { display: none; }
  .m-row { grid-template-columns: 1fr 1fr 1fr; }
  .m-row > :first-child { grid-column: 1 / -1; }
}
</style>
