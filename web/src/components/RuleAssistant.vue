<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NDrawer, NDrawerContent, NIcon, NInput, NSelect, NSpace, NTag, NTooltip } from 'naive-ui'
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Ban,
  ChartBar,
  Check,
  CircleCheck,
  CircleX,
  Clock,
  Cpu,
  Link,
  Lock,
  PlayerPause,
  PlayerPlay,
  Refresh,
  Robot,
  Route,
  Search,
  Send,
  Server,
  ShieldCheck,
} from '@vicons/tabler'
import { ApiError } from '@/api/http'
import { openStream } from '@/api/stream'
import { assistantApi } from '@/api'
import type { AssistantEvent, AssistantRun, Rule } from '@/api/types'

const props = defineProps<{
  ruleId: number
  writable: boolean
  rule?: Rule | null
}>()
const emit = defineEmits<{ changed: [] }>()

const router = useRouter()
const route = useRoute()

type ModeKey = 'fleet' | 'diagnose' | 'pause' | 'resume'
type ActionKind = '' | 'start' | 'reload' | 'poll' | 'approve' | 'reject' | 'cancel'

interface ModeOption {
  key: ModeKey
  title: string
  desc: string
  submitText: string
  defaultPrompt: string
  presets: string[]
}

const MODE_OPTIONS: ModeOption[] = [
  {
    key: 'diagnose',
    title: '仅诊断',
    desc: '只读采集规则、节点与流量证据，零写入',
    submitText: '开始诊断',
    defaultPrompt: '这条规则为什么没有流量？请检查入口节点和近期连接。',
    presets: [
      '这条规则为什么没有流量？请检查入口节点和近期连接。',
      '最近拨号失败或连接异常，请核查节点上报和流量样本。',
      '帮我全面检查这条规则当前状态与近 24 小时运行情况。',
    ],
  },
  {
    key: 'pause',
    title: '申请暂停',
    desc: '先诊断再生成暂停监听方案，需人工确认后执行',
    submitText: '生成暂停方案',
    defaultPrompt: '请检查当前状态，并提出暂停这条规则的方案。',
    presets: [
      '请检查当前状态，并提出暂停这条规则的方案。',
      '排查异常流量后，如仍在运行请给出暂停方案。',
    ],
  },
  {
    key: 'resume',
    title: '申请恢复',
    desc: '先诊断再生成恢复转发方案，需人工确认后执行',
    submitText: '生成恢复方案',
    defaultPrompt: '请检查当前状态，如果已暂停，请提出恢复这条规则的方案。',
    presets: [
      '请检查当前状态，如果已暂停，请提出恢复这条规则的方案。',
      '规则没有流量，如处于暂停状态请提出恢复方案。',
    ],
  },
]

const fleet = props.ruleId === 0
if (fleet) {
  MODE_OPTIONS.splice(0, MODE_OPTIONS.length, {
    key: 'fleet',
    title: '全局巡检',
    desc: '只读检查可见节点与规则，比较最近两个完整的 24 小时窗口',
    submitText: '开始巡检',
    defaultPrompt: '检查所有可见节点，找出流量下降超过 50% 的规则，分析原因并提出修复建议。',
    presets: ['汇总离线节点和缺少上报的节点。', '请委派节点和流量专项复核，按影响整理排查顺序。'],
  })
}

const STATE_META: Record<string, { label: string; tone: 'neutral' | 'info' | 'warn' | 'ok' | 'danger'; pulsing?: boolean }> = {
  queued: { label: '排队中', tone: 'info', pulsing: true },
  running: { label: '诊断中', tone: 'info', pulsing: true },
  waiting: { label: '待人工确认', tone: 'warn', pulsing: true },
  approved: { label: '已批准 · 待执行', tone: 'info', pulsing: true },
  executing: { label: '下发执行中', tone: 'warn', pulsing: true },
  verifying: { label: '复核状态中', tone: 'info', pulsing: true },
  done: { label: '已完成', tone: 'ok' },
  cancelled: { label: '已取消', tone: 'neutral' },
  rejected: { label: '已拒绝', tone: 'neutral' },
  failed: { label: '已停止', tone: 'danger' },
  expired: { label: '已失效', tone: 'neutral' },
  uncertain: { label: '需人工核查', tone: 'warn' },
}

const ACTIVE_STATES = new Set(['queued', 'running', 'waiting', 'approved', 'executing', 'verifying'])
const NON_CANCELLABLE_STATES = new Set(['executing', 'verifying'])
const EVIDENCE_KINDS = new Set(['rule', 'node', 'traffic', 'fleet', 'fleet_nodes', 'fleet_drops', 'compare', 'connections', 'external'])
const TERMINAL_KINDS = new Set(['done', 'uncertain', 'failed', 'rejected', 'cancelled', 'expired'])

const skill = ref<string | null>(null)
const skillOptions = ref<{ label: string; value: string }[]>([])
const skillLabels: Record<string, string> = { diagnose: '规则诊断', traffic: '流量对比', fleet: '全局巡检' }
async function loadSkills() {
  try {
    const catalog = await assistantApi.skills()
    const names = fleet ? catalog.Fleet : catalog.Rules
    skillOptions.value = names.map(value => ({ value, label: skillLabels[value] ?? value }))
  } catch {
    // Older controllers continue to support automatic selection.
  }
}

const mode = ref<ModeKey>(MODE_OPTIONS[0].key)
const question = ref(MODE_OPTIONS[0].defaultPrompt)
const run = ref<AssistantRun>()
const events = ref<AssistantEvent[]>([])
const error = ref('')
const busy = ref<ActionKind>('')
const runId = ref(String(route.query.run || ''))
const nowUnix = ref(Math.floor(Date.now() / 1000))
const highlightedSeq = ref<number | null>(null)
const copiedLink = ref(false)
const timelineEndRef = ref<HTMLElement | null>(null)

const visibleModes = computed(() => (props.writable ? MODE_OPTIONS : [MODE_OPTIONS[0]]))
const currentMode = computed(() => MODE_OPTIONS.find((m) => m.key === mode.value) ?? MODE_OPTIONS[0])
const proposal = computed(() => run.value?.Proposal ?? null)
const stateMeta = computed(() => (run.value ? (STATE_META[run.value.State] ?? { label: run.value.State, tone: 'neutral' as const }) : null))
const active = computed(() => ACTIVE_STATES.has(run.value?.State ?? ''))
const isActionBusy = computed(() => busy.value !== '' && busy.value !== 'poll')
const canCancel = computed(() => active.value && !NON_CANCELLABLE_STATES.has(run.value?.State ?? ''))
const inExecutionPhase = computed(() => NON_CANCELLABLE_STATES.has(run.value?.State ?? ''))

const remainingSec = computed(() => {
  if (!proposal.value) return 0
  return Math.max(0, proposal.value.ExpiresUnix - nowUnix.value)
})
const proposalExpired = computed(() => !!proposal.value && remainingSec.value <= 0)
const proposalUrgent = computed(() => !!proposal.value && remainingSec.value > 0 && remainingSec.value <= 60)
const proposalPercent = computed(() => Math.min(100, Math.max(0, Math.round((remainingSec.value / 300) * 100))))

const startedAtUnix = computed(() => events.value[0]?.AtUnix ?? 0)
const elapsedSec = computed(() => (startedAtUnix.value ? Math.max(0, nowUnix.value - startedAtUnix.value) : 0))

const eventMap = computed(() => {
  const m = new Map<number, AssistantEvent>()
  for (const e of events.value) m.set(e.Seq, e)
  return m
})

const hasProposalFlow = computed(() => {
  if (proposal.value) return true
  const s = run.value?.State ?? ''
  if (['waiting', 'approved', 'executing', 'verifying', 'rejected', 'expired', 'uncertain'].includes(s)) return true
  return events.value.some((e) => ['waiting', 'approved', 'executing', 'verifying', 'rejected', 'expired', 'uncertain'].includes(e.Kind))
})

type StepStatus = 'done' | 'active' | 'warn' | 'error' | 'pending'
interface ProgressStep {
  key: string
  label: string
  status: StepStatus
}

const progressSteps = computed<ProgressStep[]>(() => {
  const s = run.value?.State ?? ''
  const kinds = new Set(events.value.map((e) => e.Kind))
  const hasFacts = events.value.some(e => EVIDENCE_KINDS.has(e.Kind))
  const hasModel = kinds.has('model') || kinds.has('analysis')
  const hasAnalysis = kinds.has('analysis')

  if (!hasProposalFlow.value) {
    let s1: StepStatus = 'pending'
    let s2: StepStatus = 'pending'
    let s3: StepStatus = 'pending'

    if (s === 'queued') {
      s1 = 'active'
    } else if (s === 'running') {
      if (hasModel) {
        s1 = 'done'
        s2 = hasAnalysis ? 'done' : 'active'
        s3 = hasAnalysis ? 'active' : 'pending'
      } else {
        s1 = 'active'
      }
    } else if (s === 'done') {
      s1 = 'done'
      s2 = 'done'
      s3 = 'done'
    } else {
      // failed / cancelled
      s1 = hasFacts ? 'done' : 'error'
      s2 = hasAnalysis ? 'done' : hasModel ? 'error' : 'pending'
      s3 = hasAnalysis ? 'error' : 'pending'
    }
    return [
      { key: 'facts', label: '采集事实', status: s1 },
      { key: 'model', label: '模型推理', status: s2 },
      { key: 'done', label: '诊断结论', status: s3 },
    ]
  }

  let s1: StepStatus = 'done'
  let s2: StepStatus = 'done'
  let s3: StepStatus = 'pending'
  let s4: StepStatus = 'pending'
  let s5: StepStatus = 'pending'

  if (s === 'waiting') {
    s3 = 'warn'
  } else if (s === 'approved') {
    s3 = 'done'
    s4 = 'active'
  } else if (s === 'executing') {
    s3 = 'done'
    s4 = 'active'
  } else if (s === 'verifying') {
    s3 = 'done'
    s4 = 'done'
    s5 = 'active'
  } else if (s === 'done') {
    s3 = 'done'
    s4 = 'done'
    s5 = 'done'
  } else if (s === 'uncertain') {
    s3 = 'done'
    s4 = 'done'
    s5 = 'warn'
  } else {
    // rejected / expired / cancelled / failed
    s1 = hasFacts ? 'done' : 'error'
    s2 = hasAnalysis ? 'done' : hasModel ? 'error' : 'pending'
    s3 = 'error'
  }

  return [
    { key: 'facts', label: '采集事实', status: s1 },
    { key: 'model', label: '推理', status: s2 },
    { key: 'approve', label: '人工确认', status: s3 },
    { key: 'exec', label: '下发执行', status: s4 },
    { key: 'verify', label: '复核', status: s5 },
  ]
})

const liveHint = computed(() => {
  const s = run.value?.State
  if (s === 'queued') return '任务已入队，等待后台 worker 认领…'
  if (s === 'running') {
    const last = events.value.at(-1)?.Kind
    if (last === 'model' || last === 'progress' || last === 'brief') return '模型正在基于已采集事实进行推理…'
    if (last === 'analysis') return '正在汇总结果与下一步方案…'
    return '正在按白名单采集规则、节点和流量事实…'
  }
  if (s === 'approved') return '已记录人工确认，正在获取规则互斥锁并准备下发…'
  if (s === 'executing') return '正在向节点下发变更，此阶段不可撤销…'
  if (s === 'verifying') return '正在读回控制面与节点观测以复核状态…'
  return ''
})

let pollTimer: number | undefined
let tickTimer: number | undefined
let highlightTimer: number | undefined
let copyTimer: number | undefined
let disposed = false
let syncEpoch = 0
let requestId = ''
let previousInput = ''
let expiredSynced = false

function makeUUID() {
  return (
    crypto.randomUUID?.() ??
    'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => {
      const n = crypto.getRandomValues(new Uint8Array(1))[0] & 15
      return (c === 'x' ? n : (n & 3) | 8).toString(16)
    })
  )
}

function formatClock(at: number) {
  return new Date(at * 1000).toLocaleTimeString('zh-CN', { hour12: false })
}

function formatCountdown(sec: number) {
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

function modeHint(key: ModeKey): string {
  if (!props.rule) return ''
  if (key === 'pause' && props.rule.paused) return '当前已暂停'
  if (key === 'resume' && !props.rule.paused) return '当前运行中'
  return ''
}

function selectMode(next: ModeKey) {
  if (isActionBusy.value) return
  const allDefaults = MODE_OPTIONS.flatMap((m) => [m.defaultPrompt, ...m.presets])
  mode.value = next
  const target = MODE_OPTIONS.find((m) => m.key === next)!
  if (!question.value.trim() || allDefaults.includes(question.value.trim())) {
    question.value = target.defaultPrompt
  }
}

function applyPreset(text: string) {
  if (isActionBusy.value) return
  question.value = text
}

function close() {
  router.replace({ query: { ...route.query, assistant: undefined, run: undefined } })
}

function read() {
  return assistantApi.get(runId.value, events.value.at(-1)?.Seq ?? 0)
}

let retryDelay = 0
function resumeOnline() {
  if (retryDelay) void sync(read, 'poll')
}

function schedulePoll(delay: number) {
  clearTimeout(pollTimer)
  if (disposed || !runId.value) return
  pollTimer = window.setTimeout(() => {
    if (!isActionBusy.value && !disposed) {
      void sync(() => read(), 'poll')
    }
  }, delay)
}

let stream: AbortController | undefined
function stopStream() {
  stream?.abort()
  stream = undefined
}

function applyRun(next: AssistantRun) {
  if (next.RuleID !== props.ruleId) throw new Error('任务与当前规则不匹配')

  if (!runId.value) {
    runId.value = next.RunID
    router.replace({ query: { ...route.query, run: next.RunID } })
  }

  const prevCount = events.value.length
  const prevProposalId = run.value?.Proposal?.ProposalID
  retryDelay = 0
  run.value = next
  error.value = ''
  expiredSynced = false

  const after = events.value.at(-1)?.Seq ?? 0
  const appended = next.Events.filter((e) => e.Seq > after)
  if (appended.length) events.value.push(...appended)

  if (appended.length > 0 || (next.Proposal && next.Proposal.ProposalID !== prevProposalId)) {
    void nextTick(() => {
      if (prevCount === 0 || appended.length > 0 || next.Proposal) {
        const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
        timelineEndRef.value?.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'end' })
      }
    })
  }

}

// Resume by event sequence. If the gateway cannot stream, GetRun remains available.
function connectStream() {
  stopStream()
  const controller = new AbortController()
  stream = controller
  const params = { run: runId.value, after: String(events.value.at(-1)?.Seq ?? 0) }
  void openStream('assistant', params, {
    onEvent(name, data) {
      if (name !== 'run' || disposed || controller.signal.aborted) return
      const next = data as AssistantRun
      if (next.RunID !== runId.value || next.Version < (run.value?.Version ?? 0)) return
      applyRun(next)
      if (!active.value && !next.HasMore) emit('changed')
    },
  }, controller.signal).catch(() => {
    // The fallback request surfaces authentication and network errors.
  }).finally(() => {
    if (stream === controller && !disposed && active.value) schedulePoll(2000)
  })
}

async function sync(request: () => Promise<AssistantRun>, kind: ActionKind) {
  if (disposed) return
  if (kind === 'poll' && busy.value !== '') return
  if (kind !== 'poll' && isActionBusy.value) return

  clearTimeout(pollTimer)
  stopStream()
  const myEpoch = ++syncEpoch
  busy.value = kind
  if (kind !== 'poll') error.value = ''

  try {
    const next = await request()
    if (disposed || myEpoch !== syncEpoch) return
    applyRun(next)
    if (ACTIVE_STATES.has(next.State) || next.HasMore) {
      if (next.HasMore) schedulePoll(0)
      else connectStream()
    } else {
      emit('changed')
    }
  } catch (e) {
    if (disposed || myEpoch !== syncEpoch) return
    error.value = e instanceof Error ? e.message : String(e)
    if (runId.value && e instanceof ApiError &&
      ([-1, 408, 429].includes(e.code) || (e.code >= 500 && e.code < 600))) {
      retryDelay = Math.min(30000, retryDelay ? retryDelay * 2 : 1000)
      schedulePoll(retryDelay)
    } else {
      retryDelay = 0
    }
    if (kind === 'start' && events.value.length === 0) {
      run.value = undefined
      events.value = []
    }
  } finally {
    if (myEpoch === syncEpoch) busy.value = ''
  }
}

function start() {
  if (!question.value.trim() || isActionBusy.value) return
  const input = JSON.stringify([mode.value, question.value, skill.value])
  if (input !== previousInput) {
    previousInput = input
    requestId = makeUUID()
  }
  void sync(() => assistantApi.start(props.ruleId, question.value, mode.value, requestId, skill.value ?? undefined), 'start')
}

function onInputKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
    e.preventDefault()
    start()
  }
}

function decide(decision: 'approve' | 'reject') {
  if (!run.value?.Proposal || isActionBusy.value) return
  if (decision === 'approve' && proposalExpired.value) return
  void sync(() => assistantApi.decide(run.value!, decision), decision)
}

function cancelTask() {
  if (!runId.value || !canCancel.value || isActionBusy.value) return
  void sync(() => assistantApi.cancel(runId.value), 'cancel')
}

function reloadRun() {
  if (!runId.value || isActionBusy.value) return
  void sync(read, 'reload')
}

function reset() {
  retryDelay = 0
  stopStream()
  clearTimeout(pollTimer)
  syncEpoch++
  previousInput = ''
  requestId = ''
  run.value = undefined
  runId.value = ''
  events.value = []
  error.value = ''
  busy.value = ''
  highlightedSeq.value = null
  router.replace({ query: { ...route.query, run: undefined } })
}

function jumpToEvidence(seq: number) {
  const el = document.querySelector<HTMLElement>(`[data-assistant-seq="${seq}"]`)
  if (!el) return
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  el.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'center' })
  highlightedSeq.value = seq
  clearTimeout(highlightTimer)
  highlightTimer = window.setTimeout(() => {
    highlightedSeq.value = null
  }, 1800)
}

async function copyRunLink() {
  try {
    await navigator.clipboard.writeText(window.location.href)
    copiedLink.value = true
    clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copiedLink.value = false
    }, 1800)
  } catch {
    // 忽略剪贴板权限拒绝
  }
}

function evidenceTitle(kind: string): string {
  if (kind === 'fleet_nodes') return '节点巡检'
  if (kind === 'fleet_drops') return '流量下降巡检'
  if (kind === 'fleet') return '全局巡检'
  if (kind === 'compare') return '流量对比'
  if (kind === 'connections') return '连接状态'
  if (kind === 'review') return '专项复核'
  if (kind === 'external') return '外部工具'
  if (kind === 'rule') return '规则快照'
  if (kind === 'node') return '入口节点健康'
  if (kind === 'traffic') return '流量与连接统计'
  return '观测事实'
}

function milestoneLabel(kind: string): string {
  const map: Record<string, string> = {
    queued: '任务已提交',
    running: '采集准备',
    model: '模型分析',
    plan: '执行计划',
    progress: '模型输出',
    brief: '阶段结论',
    waiting: '等待审批',
    approved: '人工已批准',
    executing: '下发执行',
    verifying: '状态复核',
  }
  return map[kind] ?? kind
}

function terminalTitle(kind: string): string {
  const map: Record<string, string> = {
    done: '任务已完成',
    uncertain: '执行结果未知 · 需人工核查',
    failed: '任务已停止',
    rejected: '已拒绝变更',
    cancelled: '任务已取消',
    expired: '提案已失效',
  }
  return map[kind] ?? '任务已结束'
}

watch(proposalExpired, (expired) => {
  if (expired && !expiredSynced && runId.value && !isActionBusy.value) {
    expiredSynced = true
    schedulePoll(1200)
  }
})

onMounted(() => {
  window.addEventListener('online', resumeOnline)
  void loadSkills()
  tickTimer = window.setInterval(() => {
    nowUnix.value = Math.floor(Date.now() / 1000)
  }, 1000)
  if (runId.value) void sync(() => read(), 'poll')
})

onBeforeUnmount(() => {
  window.removeEventListener('online', resumeOnline)
  stopStream()
  disposed = true
  clearTimeout(pollTimer)
  clearInterval(tickTimer)
  clearTimeout(highlightTimer)
  clearTimeout(copyTimer)
})
</script>

<template>
  <NDrawer show :width="'min(100vw, 560px)'" :auto-focus="false" @update:show="close">
    <NDrawerContent closable :native-scrollbar="false" body-content-class="assistant-body">
      <template #header>
        <div class="drawer-head">
          <div class="drawer-title">
            <span class="agent-badge" aria-hidden="true">
              <NIcon :component="Robot" :size="17" />
            </span>
            <div>
              <div class="title-row">
                <span>AI 运维助手</span>
                <span class="perm-pill" :class="writable ? 'writable' : 'readonly'">
                  <NIcon :component="writable ? ShieldCheck : Lock" :size="12" />
                  {{ writable ? '可提案变更' : '只读诊断' }}
                </span>
              </div>
            </div>
          </div>
          <div class="head-actions">
            <span v-if="stateMeta" class="state-pill" :class="stateMeta.tone">
              <span class="state-dot" :class="{ pulsing: stateMeta.pulsing }" aria-hidden="true" />
              {{ stateMeta.label }}
            </span>
            <NTooltip v-if="runId" trigger="hover">
              <template #trigger>
                <button
                  type="button"
                  class="icon-btn"
                  :aria-label="copiedLink ? '已复制任务链接' : '复制任务链接'"
                  @click="copyRunLink"
                >
                  <NIcon :component="copiedLink ? Check : Link" :size="15" />
                </button>
              </template>
              {{ copiedLink ? '已复制任务链接' : '复制任务链接（支持刷新或回看）' }}
            </NTooltip>
          </div>
        </div>
      </template>

      <!-- 目标规则上下文条 -->
      <div class="context-bar">
        <div class="context-main">
          <span v-if="!fleet" class="context-id mono">#{{ ruleId }}</span>
          <strong class="context-name">{{ fleet ? '所有可见节点与规则' : rule?.ruleName || `转发规则 #${ruleId}` }}</strong>
          <NTag v-if="rule" size="tiny" :type="rule.paused ? 'warning' : 'success'" :bordered="false">
            {{ rule.paused ? '已暂停' : '运行中' }}
          </NTag>
        </div>
        <div v-if="rule" class="context-meta mono">
          <span v-if="rule.node?.nodeName">{{ rule.node.nodeName }}</span>
          <span v-if="rule.listenPort">:{{ rule.listenPort }}</span>
          <span class="sep">·</span>
          <span>{{ rule.chain?.id ? `隧道 ${rule.chain.chainName}` : '直连' }}</span>
        </div>
      </div>

      <!-- 视图 A：任务发起表单 -->
      <section v-if="!runId" class="compose" aria-label="发起运维诊断">
        <div class="field-block">
          <div class="field-label">
            <span>任务目标</span>
            <span v-if="!writable && !fleet" class="muted">当前账号未开通变更权限，仅支持只读诊断</span>
          </div>
          <div class="intent-grid" :class="{ single: !writable }" role="radiogroup" aria-label="选择任务目标">
            <button
              v-for="item in visibleModes"
              :key="item.key"
              type="button"
              role="radio"
              class="intent-card"
              :class="{ selected: mode === item.key }"
              :aria-checked="mode === item.key"
              :disabled="isActionBusy"
              @click="selectMode(item.key)"
            >
              <div class="intent-top">
                <NIcon
                  :component="item.key === 'diagnose' || item.key === 'fleet' ? Search : item.key === 'pause' ? PlayerPause : PlayerPlay"
                  :size="16"
                  class="intent-icon"
                />
                <span class="intent-title">{{ item.title }}</span>
                <span v-if="modeHint(item.key)" class="intent-hint">{{ modeHint(item.key) }}</span>
              </div>
              <p class="intent-desc">{{ item.desc }}</p>
            </button>
          </div>
        </div>

        <div class="field-block">
          <div class="field-label">
            <label for="assistant-question">描述要排查的问题</label>
            <NSelect v-if="skillOptions.length > 1" v-model:value="skill" size="small" clearable
              aria-label="诊断技能" placeholder="自动匹配技能" :options="skillOptions" :disabled="isActionBusy" style="width: 150px" />
            <span class="kbd-hint mono">⌘ / Ctrl + Enter 提交</span>
          </div>
          <NInput
            id="assistant-question"
            v-model:value="question"
            type="textarea"
            :rows="4"
            :maxlength="1000"
            show-count
            placeholder="例如：这条规则为什么没有流量？请检查入口节点和近期连接。"
            :disabled="isActionBusy"
            @keydown="onInputKeydown"
          />
          <div class="presets" aria-label="快捷问题">
            <button
              v-for="preset in currentMode.presets"
              :key="preset"
              type="button"
              class="preset-chip"
              :class="{ active: question.trim() === preset }"
              :disabled="isActionBusy"
              @click="applyPreset(preset)"
            >
              {{ preset }}
            </button>
          </div>
        </div>

        <div class="boundary-note">
          <NIcon :component="Lock" :size="15" class="boundary-icon" />
          <div>
            <strong>数据与操作边界：</strong>
            模型会收到问题、脱敏观测与相关历史摘要。请勿输入 IP、域名、密码或令牌。任何变更都需要您点击确认按钮后才会执行。
          </div>
        </div>

        <div v-if="error" class="inline-error" role="alert">
          <NIcon :component="CircleX" :size="16" class="inline-error-icon" />
          <div class="inline-error-body">
            <div class="inline-error-title">无法提交任务</div>
            <div>{{ error }}</div>
          </div>
        </div>
      </section>

      <!-- 视图 B：实时执行与可审计时间线 -->
      <section v-else class="run-view" aria-label="运维任务执行时间线">
        <!-- 阶段进度条 -->
        <ol v-if="run" class="stepper" :aria-label="hasProposalFlow ? '变更执行进度' : '诊断执行进度'">
          <li v-for="(step, idx) in progressSteps" :key="step.key" class="step" :class="step.status">
            <span class="step-node mono" aria-hidden="true">
              <NIcon v-if="step.status === 'done'" :component="Check" :size="11" />
              <NIcon v-else-if="step.status === 'error'" :component="CircleX" :size="11" />
              <NIcon v-else-if="step.status === 'warn'" :component="AlertTriangle" :size="11" />
              <template v-else>{{ idx + 1 }}</template>
            </span>
            <span class="step-label">{{ step.label }}</span>
          </li>
        </ol>

        <!-- 时间线事件流 -->
        <div class="timeline">
          <template v-for="event in events" :key="event.Seq">
            <!-- 1. 客观事实卡片（服务端白名单采集） -->
            <article
              v-if="EVIDENCE_KINDS.has(event.Kind)"
              :data-assistant-seq="event.Seq"
              class="card evidence-card"
              :class="[`kind-${event.Kind}`, { highlighted: highlightedSeq === event.Seq }]"
            >
              <header class="card-head">
                <div class="card-tag fact-tag">
                  <NIcon
                    :component="event.Kind === 'rule' ? Route : event.Kind === 'node' ? Server : ChartBar"
                    :size="14"
                  />
                  <span>{{ event.Kind === 'external' ? '待核实' : '服务端事实' }} · {{ evidenceTitle(event.Kind) }}</span>
                </div>
                <span class="seq-meta mono">#{{ event.Seq }} · {{ formatClock(event.AtUnix) }}</span>
              </header>
              <p class="card-text">{{ event.Text }}</p>
            </article>

            <!-- 2. AI 推断卡片（独立视觉层，附证据溯源芯片） -->
            <article
              v-else-if="event.Kind === 'analysis' || event.Kind === 'brief' || event.Kind === 'review'"
              :data-assistant-seq="event.Seq"
              class="card analysis-card"
              :class="{ highlighted: highlightedSeq === event.Seq }"
            >
              <header class="card-head">
                <div class="card-tag ai-tag">
                  <NIcon :component="Cpu" :size="14" />
                  <span>{{ event.Kind === 'brief' ? 'AI 阶段结论' : event.Kind === 'review' ? 'AI 专项复核' : 'AI 推断' }}</span>
                  <span class="ai-sub">基于上方脱敏事实</span>
                </div>
                <span class="seq-meta mono">#{{ event.Seq }} · {{ formatClock(event.AtUnix) }}</span>
              </header>
              <div class="card-text analysis-text">{{ event.Text }}</div>
              <footer v-if="event.Evidence?.length" class="evidence-refs">
                <span class="refs-label">引用依据</span>
                <button
                  v-for="refSeq in event.Evidence"
                  :key="refSeq"
                  type="button"
                  class="ref-chip mono"
                  :title="eventMap.get(refSeq)?.Text || `跳转到事件 #${refSeq}`"
                  @click="jumpToEvidence(refSeq)"
                >
                  #{{ refSeq }}
                  <span v-if="eventMap.get(refSeq)" class="ref-kind">{{ evidenceTitle(eventMap.get(refSeq)!.Kind) }}</span>
                </button>
              </footer>
            </article>

            <!-- 3. 终态结果卡片 -->
            <article
              v-else-if="TERMINAL_KINDS.has(event.Kind)"
              :data-assistant-seq="event.Seq"
              class="card terminal-card"
              :class="`term-${event.Kind}`"
            >
              <header class="card-head">
                <div class="card-tag">
                  <NIcon
                    :component="
                      event.Kind === 'done'
                        ? CircleCheck
                        : event.Kind === 'uncertain'
                          ? AlertTriangle
                          : event.Kind === 'failed'
                            ? CircleX
                            : Ban
                    "
                    :size="15"
                  />
                  <span>{{ terminalTitle(event.Kind) }}</span>
                </div>
                <span class="seq-meta mono">#{{ event.Seq }} · {{ formatClock(event.AtUnix) }}</span>
              </header>
              <p class="card-text">{{ event.Text }}</p>
              <p v-if="event.Kind === 'uncertain'" class="terminal-extra">
                请对照节点实际监听端口与规则列表进行人工确认；为避免重复下发引发冲突，系统不会自动重试。
              </p>
            </article>

            <!-- 4. 轻量工作流里程碑 -->
            <div v-else :data-assistant-seq="event.Seq" class="milestone">
              <span class="milestone-dot" :class="`m-${event.Kind}`" aria-hidden="true" />
              <div class="milestone-body">
                <div class="milestone-head">
                  <span class="milestone-kind">{{ milestoneLabel(event.Kind) }}</span>
                  <span class="seq-meta mono">#{{ event.Seq }} · {{ formatClock(event.AtUnix) }}</span>
                </div>
                <div class="milestone-text">{{ event.Text }}</div>
              </div>
            </div>
          </template>

          <!-- 实时运行中指示条 -->
          <div v-if="active && !proposal" class="live-strip" aria-live="polite" aria-busy="true">
            <span class="live-spinner" aria-hidden="true">
              <NIcon :component="Activity" :size="15" />
            </span>
            <span class="live-text">{{ liveHint || '正在同步任务进展…' }}</span>
            <span v-if="elapsedSec > 0" class="live-elapsed mono">{{ elapsedSec }}s</span>
          </div>
        </div>

        <!-- 人工审批卡片（Human-in-the-Loop） -->
        <section
          v-if="proposal"
          class="proposal-card"
          :class="{ expired: proposalExpired, urgent: proposalUrgent }"
          aria-label="变更确认提案"
        >
          <header class="proposal-head">
            <div class="proposal-title">
              <NIcon :component="proposalExpired ? Clock : ShieldCheck" :size="18" />
              <span>{{ proposalExpired ? '确认窗口已过期' : '需要您确认变更方案' }}</span>
            </div>
            <span class="countdown mono" :class="{ urgent: proposalUrgent, expired: proposalExpired }">
              <NIcon :component="Clock" :size="13" />
              {{ proposalExpired ? '00:00' : formatCountdown(remainingSec) }}
            </span>
          </header>

          <div class="countdown-track" aria-hidden="true">
            <div class="countdown-fill" :style="{ width: `${proposalPercent}%` }" />
          </div>

          <div class="state-transition">
            <span class="state-chip before">{{ proposal.Before }}</span>
            <NIcon :component="ArrowRight" :size="16" class="transition-arrow" />
            <span class="state-chip after" :class="proposal.Action">{{ proposal.After }}</span>
          </div>

          <dl class="proposal-meta">
            <div>
              <dt>目标规则</dt>
              <dd class="mono">#{{ proposal.RuleID }}</dd>
            </div>
            <div>
              <dt>监听端口</dt>
              <dd class="mono">{{ proposal.Port }}</dd>
            </div>
            <div>
              <dt>规则所属用户</dt>
              <dd class="mono">#{{ proposal.OwnerID }}</dd>
            </div>
            <div>
              <dt>确认截止</dt>
              <dd class="mono">{{ formatClock(proposal.ExpiresUnix) }}</dd>
            </div>
          </dl>

          <div class="proposal-impact">
            <NIcon :component="AlertTriangle" :size="15" class="impact-icon" />
            <span>{{ proposal.Impact }}。仅接受当前登录账号本人点击按钮批准。</span>
          </div>

          <div class="proposal-actions">
            <NButton
              secondary
              :disabled="isActionBusy"
              :loading="busy === 'reject'"
              @click="decide('reject')"
            >
              拒绝变更
            </NButton>
            <NButton
              :type="proposal.Action === 'pause' ? 'warning' : 'primary'"
              :disabled="isActionBusy || proposalExpired"
              :loading="busy === 'approve'"
              @click="decide('approve')"
            >
              <template #icon>
                <NIcon :component="proposal.Action === 'pause' ? PlayerPause : PlayerPlay" />
              </template>
              {{ proposal.Action === 'pause' ? `确认暂停端口 ${proposal.Port}` : `确认恢复端口 ${proposal.Port}` }}
            </NButton>
          </div>
        </section>

        <!-- 无损错误提示（保留已有时间线，支持一键重新同步） -->
        <div v-if="error" class="inline-error" role="alert">
          <NIcon :component="CircleX" :size="16" class="inline-error-icon" />
          <div class="inline-error-body">
            <div class="inline-error-title">{{ events.length ? '同步中断（已保留上方记录）' : '无法读取任务' }}</div>
            <div>{{ error }}</div>
          </div>
          <NButton size="tiny" secondary :loading="isActionBusy" @click="reloadRun">
            <template #icon><NIcon :component="Refresh" /></template>
            重新读取
          </NButton>
        </div>

        <div ref="timelineEndRef" class="timeline-end" />
      </section>

      <template #footer>
        <div class="drawer-foot">
          <div class="foot-meta mono">
            <template v-if="runId">
              <span>RUN {{ runId.slice(0, 8) }}</span>
              <span v-if="inExecutionPhase" class="lock-hint"> · 执行阶段不可取消</span>
            </template>
            <template v-else>
              <span>{{ fleet ? '全局只读巡检' : writable ? '单规则诊断与审批' : '单规则只读诊断' }}</span>
            </template>
          </div>
          <NSpace :size="8">
            <template v-if="!runId">
              <NButton :disabled="isActionBusy" @click="close">关闭</NButton>
              <NButton
                type="primary"
                :disabled="!question.trim() || isActionBusy"
                :loading="busy === 'start'"
                @click="start"
              >
                <template #icon><NIcon :component="Send" /></template>
                {{ currentMode.submitText }}
              </NButton>
            </template>
            <template v-else>
              <NButton
                v-if="canCancel"
                secondary
                :disabled="isActionBusy"
                :loading="busy === 'cancel'"
                @click="cancelTask"
              >
                取消任务
              </NButton>
              <NButton v-if="!active" type="primary" :disabled="isActionBusy" @click="reset">
                发起新诊断
              </NButton>
              <NButton @click="close">关闭</NButton>
            </template>
          </NSpace>
        </div>
      </template>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
/* 头部 */
.drawer-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding-right: 8px;
}
.drawer-title {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.agent-badge {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--signal-soft);
  color: var(--signal-text);
  border: 1px solid color-mix(in srgb, var(--signal) 35%, transparent);
  flex: none;
}
.title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 15px;
  font-weight: 700;
  color: var(--text-1);
}
.perm-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  border: 1px solid var(--line);
}
.perm-pill.readonly {
  background: var(--surface-2);
  color: var(--text-2);
}
.perm-pill.writable {
  background: color-mix(in srgb, var(--line-tcp) 12%, transparent);
  border-color: color-mix(in srgb, var(--line-tcp) 35%, transparent);
  color: var(--line-tcp);
}
.head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}
.state-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
  border: 1px solid transparent;
}
.state-pill.info {
  background: color-mix(in srgb, var(--line-tls) 14%, transparent);
  color: var(--line-tls);
  border-color: color-mix(in srgb, var(--line-tls) 32%, transparent);
}
.state-pill.warn {
  background: var(--signal-soft);
  color: var(--signal-text);
  border-color: color-mix(in srgb, var(--signal) 38%, transparent);
}
.state-pill.ok {
  background: color-mix(in srgb, var(--ok) 14%, transparent);
  color: var(--ok);
  border-color: color-mix(in srgb, var(--ok) 32%, transparent);
}
.state-pill.danger {
  background: color-mix(in srgb, var(--alert) 14%, transparent);
  color: var(--alert);
  border-color: color-mix(in srgb, var(--alert) 32%, transparent);
}
.state-pill.neutral {
  background: var(--surface-2);
  color: var(--text-2);
  border-color: var(--line);
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.state-dot.pulsing {
  animation: pulse-dot 1.4s ease-in-out infinite;
}
@keyframes pulse-dot {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.35; transform: scale(0.8); }
}
.icon-btn {
  width: 28px;
  height: 28px;
  border-radius: 7px;
  border: 1px solid var(--line);
  background: var(--surface-2);
  color: var(--text-2);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: border-color 180ms ease, color 180ms ease, background-color 180ms ease;
}
.icon-btn:hover {
  border-color: var(--signal);
  color: var(--text-1);
}

/* 规则上下文条 */
.context-bar {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 10px 13px;
  margin-bottom: 18px;
  border-radius: 10px;
  background: var(--surface-2);
  border: 1px solid var(--line);
}
.context-main {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.context-id {
  font-size: 11.5px;
  font-weight: 700;
  color: var(--signal-text);
  background: var(--signal-soft);
  padding: 1px 6px;
  border-radius: 5px;
}
.context-name {
  font-size: 13.5px;
  color: var(--text-1);
  overflow-wrap: anywhere;
}
.context-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  font-size: 11.5px;
  color: var(--text-2);
}
.context-meta .sep {
  opacity: 0.5;
  margin: 0 2px;
}

/* 发起任务表单 */
.compose {
  display: flex;
  flex-direction: column;
  gap: 18px;
}
.field-block {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.field-label {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-2);
}
.kbd-hint {
  font-size: 11px;
  font-weight: 500;
  color: var(--text-3);
}
.intent-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}
.intent-grid.single {
  grid-template-columns: 1fr;
}
.intent-card {
  text-align: left;
  padding: 10px 11px;
  border-radius: 10px;
  border: 1px solid var(--line);
  background: var(--surface);
  color: var(--text-1);
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 5px;
  transition: border-color 180ms ease, background-color 180ms ease, box-shadow 180ms ease;
}
.intent-card:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--signal) 55%, var(--line));
  background: var(--surface-2);
}
.intent-card.selected {
  border-color: var(--signal);
  background: var(--signal-soft);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--signal) 35%, transparent);
}
.intent-card:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
.intent-top {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.intent-icon {
  color: var(--signal-text);
  flex: none;
}
.intent-title {
  font-size: 13px;
  font-weight: 700;
}
.intent-hint {
  font-size: 10.5px;
  font-weight: 600;
  color: var(--text-3);
  padding: 0 5px;
  border-radius: 4px;
  background: var(--surface-2);
}
.intent-desc {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--text-2);
}

.presets {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}
.preset-chip {
  text-align: left;
  padding: 5px 9px;
  border-radius: 7px;
  border: 1px solid var(--line);
  background: var(--surface-2);
  color: var(--text-2);
  font-size: 12px;
  line-height: 1.35;
  cursor: pointer;
  transition: border-color 160ms ease, color 160ms ease, background-color 160ms ease;
}
.preset-chip:hover:not(:disabled) {
  border-color: var(--line-tls);
  color: var(--text-1);
}
.preset-chip.active {
  border-color: color-mix(in srgb, var(--line-tls) 60%, var(--line));
  background: color-mix(in srgb, var(--line-tls) 10%, var(--surface-2));
  color: var(--text-1);
}

.boundary-note {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--surface-2);
  border: 1px dashed var(--line);
  font-size: 12px;
  line-height: 1.55;
  color: var(--text-2);
}
.boundary-note strong {
  color: var(--text-1);
}
.boundary-icon {
  color: var(--text-3);
  margin-top: 2px;
  flex: none;
}

/* 阶段进度条 */
.run-view {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.stepper {
  list-style: none;
  margin: 0;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--surface-2);
  border: 1px solid var(--line);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}
.step {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-3);
}
.step-node {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 1.5px solid var(--line);
  background: var(--surface);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 10.5px;
  flex: none;
}
.step-label {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.step.done {
  color: var(--text-1);
}
.step.done .step-node {
  border-color: var(--ok);
  background: color-mix(in srgb, var(--ok) 15%, transparent);
  color: var(--ok);
}
.step.active {
  color: var(--line-tls);
}
.step.active .step-node {
  border-color: var(--line-tls);
  background: color-mix(in srgb, var(--line-tls) 15%, transparent);
  color: var(--line-tls);
}
.step.warn {
  color: var(--signal-text);
}
.step.warn .step-node {
  border-color: var(--signal);
  background: var(--signal-soft);
  color: var(--signal-text);
}
.step.error {
  color: var(--alert);
}
.step.error .step-node {
  border-color: var(--alert);
  background: color-mix(in srgb, var(--alert) 15%, transparent);
  color: var(--alert);
}

/* 时间线 */
.timeline {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.card {
  padding: 12px 14px;
  border-radius: 11px;
  border: 1px solid var(--line);
  background: var(--surface);
  transition: box-shadow 260ms ease, border-color 260ms ease;
}
.card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
}
.card-tag {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 700;
  color: var(--text-1);
}
.seq-meta {
  font-size: 11px;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.card-text {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--text-1);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

/* 客观事实卡片 */
.evidence-card {
  border-left: 3px solid var(--line-tls);
  background: var(--surface-2);
}
.evidence-card .fact-tag {
  color: var(--line-tls);
}
.evidence-card.highlighted,
.analysis-card.highlighted {
  border-color: var(--signal);
  box-shadow: 0 0 0 3px var(--signal-soft);
}

/* AI 推断卡片 */
.analysis-card {
  border: 1px solid color-mix(in srgb, var(--line-tcp) 40%, var(--line));
  border-left: 3px solid var(--line-tcp);
  background: color-mix(in srgb, var(--line-tcp) 7%, var(--surface));
}
.ai-tag {
  color: var(--line-tcp);
}
.ai-sub {
  font-size: 11px;
  font-weight: 500;
  color: var(--text-3);
  padding-left: 4px;
}
.analysis-text {
  font-size: 13.5px;
  line-height: 1.7;
}
.evidence-refs {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px dashed color-mix(in srgb, var(--line-tcp) 28%, var(--line));
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.refs-label {
  font-size: 11.5px;
  color: var(--text-3);
  margin-right: 2px;
}
.ref-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 6px;
  border: 1px solid color-mix(in srgb, var(--line-tls) 35%, var(--line));
  background: var(--surface);
  color: var(--line-tls);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  transition: border-color 160ms ease, background-color 160ms ease, transform 160ms ease;
}
.ref-chip:hover {
  border-color: var(--signal);
  background: var(--signal-soft);
  color: var(--signal-text);
}
.ref-kind {
  font-family: var(--font-ui);
  font-weight: 500;
  color: var(--text-2);
}

/* 终态卡片 */
.terminal-card.term-done {
  border-color: color-mix(in srgb, var(--ok) 45%, var(--line));
  background: color-mix(in srgb, var(--ok) 8%, var(--surface));
}
.terminal-card.term-done .card-tag {
  color: var(--ok);
}
.terminal-card.term-uncertain {
  border-color: color-mix(in srgb, var(--signal) 55%, var(--line));
  background: var(--signal-soft);
}
.terminal-card.term-uncertain .card-tag {
  color: var(--signal-text);
}
.terminal-card.term-failed {
  border-color: color-mix(in srgb, var(--alert) 45%, var(--line));
  background: color-mix(in srgb, var(--alert) 8%, var(--surface));
}
.terminal-card.term-failed .card-tag {
  color: var(--alert);
}
.terminal-card.term-rejected,
.terminal-card.term-cancelled,
.terminal-card.term-expired {
  background: var(--surface-2);
}
.terminal-card.term-rejected .card-tag,
.terminal-card.term-cancelled .card-tag,
.terminal-card.term-expired .card-tag {
  color: var(--text-2);
}
.terminal-extra {
  margin: 8px 0 0;
  padding-top: 8px;
  border-top: 1px dashed color-mix(in srgb, var(--signal) 35%, var(--line));
  font-size: 12px;
  line-height: 1.55;
  color: var(--text-2);
}

/* 轻量里程碑 */
.milestone {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr);
  gap: 8px;
  align-items: start;
  padding: 2px 6px;
}
.milestone-dot {
  width: 8px;
  height: 8px;
  margin-top: 6px;
  margin-left: 4px;
  border-radius: 50%;
  background: var(--text-3);
}
.milestone-dot.m-model {
  background: var(--line-tcp);
}
.milestone-dot.m-waiting,
.milestone-dot.m-executing {
  background: var(--signal);
}
.milestone-dot.m-approved,
.milestone-dot.m-verifying {
  background: var(--line-tls);
}
.milestone-body {
  min-width: 0;
}
.milestone-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.milestone-kind {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-2);
}
.milestone-text {
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--text-2);
  overflow-wrap: anywhere;
}

/* 实时活跃状态条 */
.live-strip {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  border-radius: 9px;
  background: color-mix(in srgb, var(--line-tls) 9%, var(--surface-2));
  border: 1px solid color-mix(in srgb, var(--line-tls) 28%, var(--line));
  font-size: 12.5px;
  color: var(--text-2);
}
.live-spinner {
  color: var(--line-tls);
  display: inline-flex;
  animation: pulse-dot 1.3s ease-in-out infinite;
}
.live-text {
  flex: 1;
  min-width: 0;
}
.live-elapsed {
  font-size: 11.5px;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}

/* 人工审批提案卡 */
.proposal-card {
  padding: 15px 16px;
  border-radius: 12px;
  border: 1.5px solid var(--signal);
  background: color-mix(in srgb, var(--signal) 7%, var(--surface));
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.proposal-card.urgent {
  border-color: var(--alert);
}
.proposal-card.expired {
  border-color: var(--line);
  background: var(--surface-2);
}
.proposal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.proposal-title {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 14px;
  font-weight: 700;
  color: var(--signal-text);
}
.proposal-card.expired .proposal-title {
  color: var(--text-2);
}
.countdown {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  background: var(--signal-soft);
  color: var(--signal-text);
}
.countdown.urgent {
  background: color-mix(in srgb, var(--alert) 15%, transparent);
  color: var(--alert);
}
.countdown.expired {
  background: var(--surface);
  color: var(--text-3);
}
.countdown-track {
  height: 3px;
  border-radius: 2px;
  background: var(--line);
  overflow: hidden;
}
.countdown-fill {
  height: 100%;
  background: var(--signal);
  transition: width 1s linear;
}
.proposal-card.urgent .countdown-fill {
  background: var(--alert);
}

.state-transition {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 9px;
  background: var(--surface);
  border: 1px solid var(--line);
}
.state-chip {
  padding: 3px 10px;
  border-radius: 6px;
  font-size: 12.5px;
  font-weight: 700;
}
.state-chip.before {
  background: var(--surface-2);
  color: var(--text-2);
}
.state-chip.after.pause {
  background: var(--signal-soft);
  color: var(--signal-text);
}
.state-chip.after.resume {
  background: color-mix(in srgb, var(--ok) 15%, transparent);
  color: var(--ok);
}
.transition-arrow {
  color: var(--text-3);
}

.proposal-meta {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 14px;
  margin: 0;
  padding: 10px 12px;
  border-radius: 9px;
  background: var(--surface);
  border: 1px solid var(--line);
}
.proposal-meta dt {
  font-size: 11px;
  color: var(--text-3);
  margin-bottom: 2px;
}
.proposal-meta dd {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-1);
}

.proposal-impact {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--text-2);
}
.impact-icon {
  color: var(--signal-text);
  margin-top: 2px;
  flex: none;
}

.proposal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  padding-top: 2px;
}

/* 错误提示 */
.inline-error {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 11px 13px;
  border-radius: 10px;
  border: 1px solid color-mix(in srgb, var(--alert) 45%, var(--line));
  background: color-mix(in srgb, var(--alert) 9%, var(--surface));
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--text-1);
}
.inline-error-icon {
  color: var(--alert);
  margin-top: 2px;
  flex: none;
}
.inline-error-body {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.inline-error-title {
  font-weight: 700;
  color: var(--alert);
  margin-bottom: 2px;
}

.timeline-end {
  height: 1px;
  scroll-margin-bottom: 16px;
}

/* 底部 */
.drawer-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  flex-wrap: wrap;
}
.foot-meta {
  font-size: 11.5px;
  color: var(--text-3);
}
.lock-hint {
  color: var(--signal-text);
}

@media (max-width: 560px) {
  .intent-grid {
    grid-template-columns: 1fr;
  }
  .stepper {
    overflow-x: auto;
  }
  .proposal-meta {
    grid-template-columns: 1fr;
  }
  .proposal-actions {
    flex-direction: column-reverse;
  }
  .proposal-actions :deep(.n-button) {
    width: 100%;
  }
}

@media (prefers-reduced-motion: reduce) {
  .state-dot.pulsing,
  .live-spinner {
    animation: none;
  }
  .countdown-fill {
    transition: none;
  }
}
</style>
