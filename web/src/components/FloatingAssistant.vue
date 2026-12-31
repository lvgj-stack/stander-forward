<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { NIcon } from 'naive-ui'
import { ArrowUp, ChevronRight, MessagePlus, Messages, Minus, Robot, X } from '@vicons/tabler'
import { assistantApi, statsApi } from '@/api'
import { ApiError } from '@/api/http'
import { makeUUID } from '@/utils/uuid'

interface Turn {
  question: string
  prompt: string
  requestId: string
  runId: string
  after: number
  reply: string
  progress: string
  error: string
  retry: boolean
  complete: boolean
}

const expanded = ref(false)
const unread = ref(false)
const turns = ref<Turn[]>([])
const busy = ref(false)
const draft = ref('')
const input = ref<HTMLTextAreaElement>()
const launcher = ref<HTMLButtonElement>()
const log = ref<HTMLElement>()
const offline = ref<number[]>([])
const dismissed = ref('')
const signature = computed(() => offline.value.join(','))
const alert = computed(() => signature.value && dismissed.value !== signature.value)
const suggestions = ['哪些节点需要排查？', '哪些规则的流量明显下降？']
let disposed = false
let scanning = false
let timer: number
let scanTimer: number

async function scan() {
  if (scanning || document.hidden || !navigator.onLine) return
  scanning = true
  try {
    const rows = await statsApi.nodes()
    if (disposed) return
    offline.value = rows.filter(r => r.Status === 'offline').map(r => r.NodeId).sort((a, b) => a - b)
    if (!signature.value || (expanded.value && !turns.value.length)) dismissed.value = signature.value
  } catch {
    offline.value = []
  } finally {
    scanning = false
  }
}

function scrollEnd() {
  void nextTick(() => {
    if (log.value) log.value.scrollTop = log.value.scrollHeight
  })
}

function toggle(show: boolean) {
  expanded.value = show
  if (show) {
    unread.value = false
    dismissed.value = signature.value
    scrollEnd()
  }
  void nextTick(() => (show ? input.value : launcher.value)?.focus({ preventScroll: true }))
}

function reset() {
  turns.value = []
  draft.value = ''
  input.value?.focus()
}

// Keep the current question intact. Prior answers are context, never fresh evidence.
function contextualize(question: string) {
  const history = turns.value.filter(t => t.complete).slice(-2)
    .map(t => '问：' + t.question + '\n答：' + t.reply).join('\n')
  if (!history) return question
  const label = '此前对话仅供理解指代，请根据本轮证据回答。\n'
  const current = '\n本次提问：' + question
  const remaining = 1000 - Array.from(label + current).length
  return remaining < 40 ? question : label + Array.from(history).slice(-remaining).join('') + current
}

function send(text = draft.value) {
  const question = text.trim()
  if (!question || busy.value) return
  const prompt = contextualize(question)
  draft.value = ''
  turns.value.push({
    question, prompt, requestId: makeUUID(), runId: '', after: 0, reply: '',
    progress: '', error: '', retry: false, complete: false,
  })
  void run(turns.value[turns.value.length - 1])
}

async function run(turn: Turn, retries = 0) {
  busy.value = true
  turn.error = ''
  turn.retry = false
  if (!turn.after) turn.progress = '正在核对节点与流量…'
  if (!turn.runId) scrollEnd()
  try {
    const result = turn.runId
      ? await assistantApi.get(turn.runId, turn.after)
      : await assistantApi.start(0, turn.prompt, 'fleet', turn.requestId)
    if (disposed) return
    if (result.RuleID !== 0 || (turn.runId && result.RunID !== turn.runId)) throw new Error('巡检任务不匹配')
    turn.runId = result.RunID
    for (const event of result.Events) {
      if (event.Seq <= turn.after) continue
      turn.after = event.Seq
      if (event.Kind === 'analysis') turn.reply = event.Text
      if (event.Kind === 'brief') turn.progress = event.Text
      if (event.Kind === 'model' && !turn.reply) turn.progress = '正在分析巡检结果…'
      if (['failed', 'cancelled', 'uncertain'].includes(event.Kind)) turn.error = event.Text
    }
    if (result.HasMore || ['queued', 'running'].includes(result.State)) {
      timer = window.setTimeout(() => run(turn), result.HasMore ? 0 : 1200)
      return
    }
    turn.complete = result.State === 'done' && !!turn.reply
    if (!turn.complete && !turn.error) turn.error = '未得到有效结论，请查看巡检详情。'
  } catch (e) {
    if (disposed) return
    const transient = e instanceof ApiError && ([-1, 408, 429].includes(e.code) || (e.code >= 500 && e.code < 600))
    if (turn.runId && transient && retries < 4) {
      turn.progress = '连接中断，正在重试读取…'
      timer = window.setTimeout(() => run(turn, retries + 1), 1000 * 2 ** retries)
      return
    }
    turn.retry = transient
    turn.error = e instanceof Error ? e.message : '请求失败'
  }
  busy.value = false
  unread.value = !expanded.value
  scrollEnd()
}

function onKey(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
    e.preventDefault()
    send()
  }
}

onMounted(() => {
  void scan()
  scanTimer = window.setInterval(scan, 60_000)
  document.addEventListener('visibilitychange', scan)
})
onBeforeUnmount(() => {
  disposed = true
  clearTimeout(timer)
  clearInterval(scanTimer)
  document.removeEventListener('visibilitychange', scan)
})
</script>

<template>
  <div class="assistant-dock" @keydown.esc="toggle(false)">
    <template v-if="!expanded">
      <div v-if="alert && !unread && !busy" class="nudge">
        <button @click="toggle(true)">{{ offline.length }} 个节点离线，要一起排查吗？</button>
        <button aria-label="忽略本次离线提醒" @click="dismissed = signature"><NIcon :component="X" /></button>
      </div>
      <button ref="launcher" class="launcher" aria-label="打开 AI 运维助手" @click="toggle(true)">
        <NIcon :component="Messages" :size="23" />
        <span>{{ unread ? '有新回复' : busy ? '分析中' : 'AI 助手' }}</span>
        <i v-if="unread || alert" />
      </button>
    </template>
    <section v-else role="dialog" aria-label="AI 运维助手" class="chat">
      <header>
        <div class="avatar"><NIcon :component="Robot" :size="22" /></div>
        <div class="heading"><strong>运维助手</strong><small>只读 · 当前可见节点与规则</small></div>
        <button title="新对话" aria-label="新对话" :disabled="busy" @click="reset"><NIcon :component="MessagePlus" /></button>
        <button title="收起" aria-label="收起助手" @click="toggle(false)"><NIcon :component="Minus" /></button>
      </header>
      <div ref="log" class="messages" role="log" aria-live="polite">
        <div v-if="!turns.length" class="welcome">
          <strong>{{ offline.length ? '有 ' + offline.length + ' 个节点离线' : '有什么需要排查？' }}</strong>
          <p>{{ offline.length ? '要我检查最近的上报和流量变化吗？' : '我可以检查节点状态、对比流量变化，帮你判断下一步该查什么。' }}</p>
          <button v-for="q in suggestions" :key="q" class="suggestion" @click="send(q)">
            {{ q }}<NIcon :component="ChevronRight" />
          </button>
        </div>
        <article v-for="(turn, index) in turns" :key="turn.requestId">
          <div class="question">{{ turn.question }}</div>
          <div v-if="turn.reply" class="answer">{{ turn.reply }}</div>
          <p v-else-if="!turn.error" class="progress">{{ turn.progress }}</p>
          <p v-if="turn.error" class="error">{{ turn.error }}</p>
          <button v-if="turn.retry && index === turns.length - 1" class="link" @click="run(turn)">重试</button>
          <RouterLink v-if="turn.runId" class="link" :to="{ name: 'rules', query: { assistant: 'fleet', run: turn.runId } }" @click="toggle(false)">
            查看巡检依据 <NIcon :component="ChevronRight" />
          </RouterLink>
        </article>
      </div>
      <footer>
        <div class="composer">
          <textarea ref="input" v-model="draft" aria-label="向运维助手提问" maxlength="1000" rows="2"
            :placeholder="turns.length ? '继续追问…' : '描述你遇到的问题…'" @keydown="onKey" />
          <button class="send" aria-label="发送" :disabled="busy || !draft.trim()" @click="send()"><NIcon :component="ArrowUp" /></button>
        </div>
        <small>问题、近期对话和脱敏观测会发送给模型，请勿输入凭据。</small>
      </footer>
    </section>
  </div>
</template>

<style scoped>
.assistant-dock {
  position: fixed; z-index: 100; right: 22px; bottom: max(22px, env(safe-area-inset-bottom));
  display: flex; align-items: flex-end; flex-direction: column; gap: 10px; color: var(--text-1);
  --lift: 0 12px 42px color-mix(in srgb, var(--bg) 78%, black 22%), var(--shadow);
}
button { display: inline-flex; align-items: center; justify-content: center; gap: 8px; font: inherit; color: inherit; background: none; border: 0; cursor: pointer; min-height: 44px; border-radius: 12px; }
button:disabled { cursor: default; opacity: .5; }
button:hover:not(:disabled) { background: var(--surface-2); }
.launcher, .send, .avatar { background: var(--signal); color: #1a1203; }
.launcher { position: relative; height: 50px; padding: 0 18px; border-radius: 26px; font-weight: 650; box-shadow: var(--shadow); }
.launcher:hover:not(:disabled), .send:hover:not(:disabled) { background: var(--signal); filter: brightness(1.06); }
.launcher i { position: absolute; right: 2px; top: 0; width: 13px; height: 13px; border-radius: 50%; background: var(--alert); border: 2px solid var(--surface); }
.nudge, .chat { background: var(--surface); border: 1px solid var(--line); border-radius: 18px; box-shadow: var(--lift); }
.nudge { display: flex; font-size: 13px; padding-left: 8px; }
.nudge button:last-child, header button { width: 44px; color: var(--text-2); font-size: 19px; }
.chat { display: flex; flex-direction: column; width: min(400px, calc(100vw - 36px)); height: min(580px, calc(100dvh - 94px)); overflow: hidden; }
header { display: flex; align-items: center; padding: 14px 10px 14px 18px; border-bottom: 1px solid var(--line); }
.heading { flex: 1; margin-left: 10px; }
.heading strong { font-size: 15px; }
small { display: block; font-size: 12px; line-height: 1.55; color: var(--text-2); }
.avatar { display: grid; place-items: center; width: 38px; height: 38px; border-radius: 13px; }
.messages { flex: 1; overflow: auto; overscroll-behavior: contain; padding: 18px; font-size: 14px; line-height: 1.75; overflow-wrap: anywhere; }
.welcome { padding-top: 10px; }
.welcome strong { font-size: 18px; }
.welcome p { margin: 6px 0 20px; color: var(--text-2); }
.suggestion { display: flex; width: 100%; justify-content: space-between; padding: 0 14px; border: 1px solid var(--line); margin-top: 10px; text-align: left; }
.suggestion .n-icon { color: var(--signal-text); }
article + article { margin-top: 14px; }
.question, .answer { white-space: pre-wrap; }
.question { width: fit-content; max-width: 88%; padding: 9px 14px; background: var(--signal-soft); border-radius: 16px 16px 3px 16px; margin: 0 0 14px auto; }
.progress, .error { margin: 0; color: var(--text-2); }
.error { border-left: 3px solid var(--alert); padding-left: 8px; }
.link { display: inline-flex; align-items: center; gap: 4px; margin-right: 10px; color: var(--signal-text); font-size: 13px; min-height: 44px; text-decoration: none; }
footer { padding: 0 14px 12px; }
footer small { margin: 7px 4px 0; }
.composer { display: flex; align-items: flex-end; padding: 8px; gap: 6px; border: 1px solid var(--line); border-radius: 16px; background: var(--surface-2); }
.composer:focus-within { border-color: var(--signal); }
textarea { flex: 1; min-width: 0; font: inherit; line-height: 1.6; border: none; padding: 4px 6px; resize: none; color: inherit; background: transparent; outline: none; }
textarea::placeholder { color: var(--text-2); }
.send { width: 44px; font-size: 22px; }
@media (max-width: 600px) {
  .assistant-dock { right: 10px; bottom: max(10px, env(safe-area-inset-bottom)); }
  .chat { width: calc(100vw - 20px); height: min(590px, calc(100dvh - 32px - env(safe-area-inset-bottom))); }
  .launcher { width: 50px; padding: 0; }
  .launcher span { position: absolute; width: 1px; height: 1px; overflow: hidden; }
  textarea { font-size: 16px; }
}
</style>
