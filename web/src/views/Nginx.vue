<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { NButton, NIcon, NInput, NModal, NSelect, NSpace, NSpin, useDialog, useMessage } from 'naive-ui'
import { FileCode, History, Plus, Refresh, Search } from '@vicons/tabler'
import { createPatch, OMIT_HEADERS } from 'diff'
import { domainApi } from '@/api'
import type { NginxChange, NginxFile, NginxSnapshot } from '@/api/types'
import { useUserStore } from '@/stores/user'
import { copyText, formatTime } from '@/utils/format'
import EmptyState from '@/components/EmptyState.vue'
import NginxEditor from '@/components/NginxEditor.vue'
import NginxSiteForm from '@/components/NginxSiteForm.vue'

const user = useUserStore()
const message = useMessage()
const dialog = useDialog()
const route = useRoute()
const router = useRouter()
const domain = String(route.query.domain || '')
const query = ref(domain)
const edgeId = ref(String(route.query.edge || ''))
const snapshot = ref<NginxSnapshot>()
const edges = computed(() => snapshot.value?.Edges || [])
const edgeOptions = computed(() => edges.value.map((e) => ({
  value: e.id,
  label: `${e.name}${e.ip ? ` (${e.ip})` : ''} · ${e.tlsMode === 'acme' ? 'ACME' : '泛证书'}`,
})))
const activeEdge = computed(() => edges.value.find((e) => e.id === (snapshot.value?.EdgeId || edgeId.value)))
const files = computed(() => snapshot.value?.Files || [])
const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return files.value.filter((f) => [f.name, ...f.hosts].some((v) => v.toLowerCase().includes(q)))
})
const previous = computed(() => snapshot.value?.Previous)
const selected = ref('')
const managedRuleId = computed(() => /^zz-stander-rule-(\d+)-/.exec(selected.value)?.[1])
const file = computed(() => files.value.find((f) => f.name === selected.value))
const content = ref('')
const revision = ref(0)
const editor = ref<InstanceType<typeof NginxEditor>>()
const dirty = computed(() => !!selected.value && content.value !== file.value?.content)
const editable = computed(() => snapshot.value?.Writable && (file.value?.editable ?? true))
const busy = ref<'load' | 'check' | 'publish' | ''>('')
const error = ref('')
const feedback = ref('')
const createForm = ref(false)
const preview = ref<NginxChange>()
const history = ref(false)
const showDialog = computed(() => !!preview.value || history.value)
const diff = computed(() => {
  if (!showDialog.value) return []
  const name = preview.value?.Name || previous.value!.name
  const current = files.value.find((f) => f.name === name)?.content || ''
  const before = history.value ? previous.value!.content : current
  const after = history.value ? current : preview.value!.Content
  return createPatch(name, before, after, '', '', { context: 3, timeout: 300, headerOptions: OMIT_HEADERS })?.split('\n').slice(0, -1)
})

function discard() {
  if (!dirty.value || !user.isAdmin) return Promise.resolve(true)
  return new Promise<boolean>((resolve) => {
    dialog.warning({
      title: '放弃未发布的修改？',
      content: selected.value + ' 的草稿尚未发布，离开后将丢失。',
      positiveText: '放弃修改', negativeText: '继续编辑',
      onPositiveClick: () => resolve(true), onAfterLeave: () => resolve(false),
    })
  })
}

function unload(e: BeforeUnloadEvent) {
  if (dirty.value) e.preventDefault()
}
onBeforeRouteLeave(() => !user.isAdmin || (busy.value !== 'publish' && discard()))
onMounted(() => {
  window.addEventListener('beforeunload', unload)
  load()
})
onBeforeUnmount(() => window.removeEventListener('beforeunload', unload))

function resetStatus() {
  feedback.value = ''
  error.value = ''
}

function open(name: string, draft?: string) {
  selected.value = name
  content.value = draft ?? file.value?.content ?? ''
  revision.value++
  resetStatus()
}

async function select(f: NginxFile, host?: string) {
  if (busy.value) return
  if (f.name !== selected.value) {
    if (!(await discard())) return
    open(f.name)
    await nextTick()
  }
  if (host && !editor.value?.jump(host)) message.info('当前草稿中已找不到该域名')
}

async function resetDraft() {
  if (await discard()) open(file.value?.name || filtered.value[0]?.name || '')
}

async function load(targetEdge?: string) {
  if (busy.value || !(await discard())) return
  const nextEdge = targetEdge !== undefined ? targetEdge : edgeId.value
  busy.value = 'load'
  resetStatus()
  try {
    snapshot.value = await domainApi.nginx(nextEdge)
    if (snapshot.value.EdgeId) edgeId.value = snapshot.value.EdgeId
    open(file.value?.name || filtered.value[0]?.name || '')
  } catch (e: any) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function switchEdge(next: string) {
  if (next === edgeId.value) return
  if (!(await discard())) return
  selected.value = ''
  content.value = ''
  await load(next)
  router.replace({ name: 'nginx', query: { ...route.query, edge: next } })
}

async function startSite() {
  if (await discard()) createForm.value = true
}

function draft(name: string, value: string) {
  query.value = ''
  createForm.value = false
  open(name, value)
}

async function restore() {
  const old = previous.value!
  history.value = false
  if (!(await discard())) return
  if (old.existed) draft(old.name, old.content)
  else {
    open(old.name)
    await check(true, true)
  }
}

async function check(review = false, remove = false) {
  if (busy.value || !editable.value || !selected.value) return
  const change: NginxChange = {
    EdgeId: snapshot.value?.EdgeId || edgeId.value || undefined,
    Name: selected.value,
    Version: snapshot.value!.Version,
    Content: remove ? '' : content.value,
    Delete: remove,
  }
  busy.value = 'check'
  resetStatus()
  try {
    await domainApi.checkNginx(change)
    if (review) preview.value = change
    else feedback.value = 'nginx -t 通过，尚未发布。'
  } catch (e: any) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function publish() {
  if (busy.value || !preview.value) return
  const change = preview.value
  busy.value = 'publish'
  resetStatus()
  try {
    snapshot.value = await domainApi.publishNginx(change)
    open(change.Delete ? (filtered.value[0]?.name || '') : change.Name)
    feedback.value = '已提交版本 ' + snapshot.value.Version + '，等待入口同步并热重载。'
    message.success(feedback.value)
  } catch (e: any) {
    error.value = e.message
  } finally {
    busy.value = ''
    preview.value = undefined
  }
}

async function copy() {
  if (await copyText(content.value)) message.success('已复制配置原文')
  else message.error('复制失败，请手动选择原文')
}
</script>

<template>
  <div v-if="user.isAdmin" class="page">
    <div class="page-head">
      <div>
        <h1>Nginx 配置</h1>
        <p>
          直接管理边缘入口的站点文件。
          <template v-if="activeEdge">
            当前边缘：{{ activeEdge.name }}（{{ activeEdge.tlsMode === 'acme' ? '独立节点 · ACME 按站点自动签发证书' : '集群边缘 · 泛域名证书统一维护' }}）
          </template>
          <template v-else>证书和公共规则由入口统一维护。</template>
        </p>
      </div>
      <NSpace align="center">
        <NSelect v-if="edges.length > 1" :value="edgeId" :options="edgeOptions" :disabled="!!busy"
          style="width: 240px" aria-label="选择边缘节点" @update:value="switchEdge" />
        <NButton :loading="busy === 'load'" :disabled="!!busy" aria-label="刷新配置" @click="load()">
          <template #icon><NIcon :component="Refresh" /></template>
        </NButton>
        <NButton v-if="previous" :disabled="!!busy" @click="history = true">
          <template #icon><NIcon :component="History" /></template>最近变更
        </NButton>
        <NButton v-if="snapshot?.Writable" type="primary" :disabled="!!busy" @click="startSite">
          <template #icon><NIcon :component="Plus" /></template>新建站点
        </NButton>
      </NSpace>
    </div>
    <div v-if="error" role="alert" class="notice failure">{{ error }}</div>
    <div v-if="feedback" role="status" class="notice">{{ feedback }}</div>
    <NSpin :show="busy === 'load'">
      <div v-if="snapshot?.Version" class="workspace panel">
        <aside>
          <NInput v-model:value="query" clearable placeholder="搜索域名或文件名">
            <template #prefix><NIcon :component="Search" /></template>
          </NInput>
          <div class="list-title">配置文件 · {{ filtered.length }} <span class="mono">版本 {{ snapshot.Version }}</span></div>
          <nav aria-label="Nginx 配置文件">
            <div v-for="f of filtered" :key="f.name" class="entry" :class="{ active: f.name === selected }">
              <button :disabled="!!busy" class="row" @click="select(f)">
                <strong class="mono">{{ f.name }}</strong><small v-if="!f.editable">只读</small>
              </button>
              <div v-if="f.hosts.length" class="hosts">
                <button v-for="host of f.hosts" :key="host" :disabled="!!busy" :title="'定位 ' + host" @click="select(f, host)">{{ host }}</button>
              </div>
            </div>
            <div v-if="!filtered.length" class="no-results">
              没有匹配的配置
              <NButton v-if="query" size="small" text @click="query = ''">显示全部</NButton>
            </div>
          </nav>
        </aside>
        <section v-if="selected">
          <div class="toolbar">
            <strong class="mono">{{ selected }}</strong>
            <span v-if="dirty" class="badge">{{ file ? '有修改' : '新草稿' }}</span>
            <span v-else-if="!editable" class="badge">只读</span>
            <div class="spacer" />
            <NButton size="small" quaternary @click="copy">复制</NButton>
            <NButton v-if="dirty" size="small" :disabled="!!busy" @click="resetDraft">放弃修改</NButton>
            <template v-if="editable">
              <NButton size="small" :loading="busy === 'check'" :disabled="!!busy" @click="check()">校验</NButton>
              <NButton size="small" type="primary" :disabled="!!busy || !dirty" @click="check(true)">预览发布</NButton>
            </template>
          </div>
          <NginxEditor ref="editor" :key="revision" :initial="content" :readonly="!editable || !!busy" @change="(v) => { content = v; resetStatus() }" />
          <div class="foot">
            <RouterLink v-if="managedRuleId" :to="{ name: 'rules', query: { bindRule: managedRuleId } }">由转发规则 #{{ managedRuleId }} 管理，查看域名绑定</RouterLink>
            <span v-else-if="!editable">{{ snapshot.Writable ? '公共配置只读，由部署仓库或边缘宿主机维护。' : '当前入口为只读模式。' }}</span>
            <span v-else>发布将更新整个文件，入口通过校验后自动热重载。</span>
            <NButton v-if="file && editable" size="small" quaternary type="error" :disabled="dirty || !!busy" @click="check(true, true)">删除文件</NButton>
          </div>
        </section>
        <EmptyState v-else :icon="FileCode" title="请选择配置文件" desc="从列表打开文件，或新建站点生成一份配置草稿。" />
      </div>
      <div v-else class="panel">
        <EmptyState v-if="!busy" :icon="FileCode" :title="error ? '读取入口配置失败' : '尚未接入 Nginx'"
          :desc="error ? '请检查控制面和入口的连接后重试。' : '在控制面配置 STANDER_NGINX_CONFIGMAP 或 STANDER_NGINX_EDGES 即可查看入口文件。'" />
      </div>
    </NSpin>
    <NginxSiteForm v-if="createForm" :domains="snapshot?.Domains || []" :targets="snapshot?.Targets || []" :files="files"
      :preferred="domain" :tls-mode="snapshot?.TLSMode" @close="createForm = false" @create="draft" />
    <NModal :show="showDialog" preset="card" :title="history ? '最近一次变更' : preview?.Delete ? '确认删除整个配置文件' : '确认发布配置'"
      style="width: 880px; max-width: 94vw" :closable="!busy" :mask-closable="!busy" :close-on-esc="!busy"
      @update:show="() => { preview = undefined; history = false }">
      <div class="mono" style="overflow-wrap: anywhere">{{ preview?.Name || previous?.name }}</div>
      <p v-if="history && previous" class="text-2">管理员 #{{ previous.userId }} · {{ formatTime(previous.time) }} · 对比变更前与当前配置。只保留最近一次平台变更前的备份。</p>
      <p v-else-if="preview?.Delete" class="danger">文件中的所有站点将一同移除，DNS 记录会保留。{{ file?.hosts.join('、') }}</p>
      <p v-else class="text-2">nginx -t 已通过。确认后将再次校验并更新整个文件，其他站点文件保持不变。</p>
      <div class="diff mono"><div v-for="(line, i) of diff" :key="i" :class="{ add: line.startsWith('+'), del: line.startsWith('-'), range: line.startsWith('@@') }">{{ line || ' ' }}</div></div>
      <p v-if="!diff" class="danger">变更过大，无法生成对比，请分次修改。</p>
      <template #footer>
        <NSpace justify="end">
          <NButton :disabled="!!busy" @click="preview = undefined; history = false">取消</NButton>
          <NButton v-if="history && snapshot?.Writable && !previous?.name.startsWith('zz-stander-rule-')" :disabled="!diff?.length" @click="restore">{{ previous?.existed ? '将旧版载入草稿' : '预览撤销新增' }}</NButton>
          <NButton v-if="preview" :type="preview.Delete ? 'error' : 'primary'" :loading="busy === 'publish'" :disabled="!diff?.length" @click="publish">
            {{ preview.Delete ? '确认删除' : '确认发布' }}
          </NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.workspace { display: grid; grid-template-columns: minmax(235px, 25%) minmax(0, 1fr); overflow: hidden; }
aside { min-width: 0; border-right: 1px solid var(--line); padding: 16px 12px; }
.list-title, .row, .foot { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.list-title { padding: 18px 6px 8px; color: var(--text-2); font-size: 12px; }
.list-title .mono { color: var(--text-3); }
nav { max-height: calc(55vh + 18px); overflow-y: auto; }
.entry { border-radius: 8px; color: var(--text-1); }
.entry:hover { background: var(--surface-2); }
.entry.active { background: var(--signal-soft); color: var(--signal-text); }
.entry button { background: none; text-align: left; cursor: pointer; border: 0; padding: 0; color: inherit; }
.entry .row { width: 100%; padding: 10px; }
.row strong, .toolbar strong { overflow-wrap: anywhere; }
.row small { color: var(--text-3); flex-shrink: 0; }
.hosts { display: flex; flex-wrap: wrap; gap: 3px 12px; color: var(--text-2); padding: 0 10px 10px; margin-top: -5px; }
.hosts button { font: 12px/1.6 var(--font-ui); overflow-wrap: anywhere; }
.hosts button:hover { color: var(--signal-text); text-decoration: underline; }
.no-results { display: grid; gap: 12px; text-align: center; padding: 18px; color: var(--text-3); }
section { min-width: 0; }
.toolbar { min-height: 62px; gap: 8px; }
.badge { color: var(--signal-text); font-size: 12px; }
.foot { min-height: 50px; border-top: 1px solid var(--line); padding: 10px 16px; color: var(--text-2); font-size: 12px; }
.notice { border-radius: 8px; padding: 10px 14px; margin: 0 0 14px; color: var(--line-tcp); background: color-mix(in srgb, var(--line-tcp) 8%, transparent); white-space: pre-wrap; overflow-wrap: anywhere; }
.diff { overflow: auto; max-height: 50vh; white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.75; border: 1px solid var(--line); border-radius: 8px; }
.diff div { padding: 1px 12px; }
.add { background: color-mix(in srgb, var(--ok) 13%, transparent); }
.del, .failure { color: var(--alert); background: color-mix(in srgb, var(--alert) 9%, transparent); }
.danger { color: var(--alert); }
.range { color: var(--text-2); background: var(--surface-2); }
@media (max-width: 960px) {
  .workspace { grid-template-columns: minmax(0, 1fr); }
  aside { border: none; border-bottom: 1px solid var(--line); }
  nav { max-height: 145px; }
  .toolbar { padding: 12px; }
  .foot { flex-wrap: wrap; }
}
</style>
