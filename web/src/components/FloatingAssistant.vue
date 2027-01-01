<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { NIcon } from 'naive-ui'
import { ChevronRight, MessagePlus, Minus, X } from '@vicons/tabler'
import CowCat, { type CatMood } from '@/components/CowCat.vue'
import PawIcon from '@/components/PawIcon.vue'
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
const hovering = ref(false)
// 猫的表情就是状态：分析中踩奶，有回复眯眼笑，有离线提醒瞪眼，没事打盹（摸一下会醒）
const mood = computed<CatMood>(() =>
  busy.value ? 'busy' : unread.value ? 'happy' : alert.value ? 'alert' : hovering.value ? 'idle' : 'sleep')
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
  hovering.value = false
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
  <div class="assistant-dock" :class="{ open: expanded }" @keydown.esc="toggle(false)">
    <template v-if="!expanded">
      <div v-if="alert && !unread && !busy" class="nudge">
        <button type="button" @click="toggle(true)">喵，{{ offline.length }} 个节点离线了，一起看看？</button>
        <button type="button" aria-label="忽略本次离线提醒" @click="dismissed = signature"><NIcon :component="X" /></button>
      </div>
      <button
        ref="launcher" type="button" class="launcher" aria-label="打开 AI 运维助手"
        @click="toggle(true)" @mouseenter="hovering = true" @mouseleave="hovering = false"
      >
        <span class="name-tag" :class="{ show: busy || unread }">{{ unread ? '有新回复' : busy ? '分析中' : 'AI 助手' }}</span>
        <CowCat :mood="mood" paws />
        <span v-if="unread || alert" class="red-dot" />
      </button>
    </template>
    <section v-else role="dialog" aria-label="AI 运维助手" class="chat">
      <svg class="chat-ear left" viewBox="0 0 44 24" aria-hidden="true">
        <path class="outer" d="M2 24 11 3q2-3 5 0l26 21Z" /><path class="inner" d="m11 22 3-12 14 12Z" />
      </svg>
      <svg class="chat-ear right" viewBox="0 0 44 24" aria-hidden="true">
        <path class="outer" d="M42 24 33 3q-2-3-5 0L2 24Z" /><path class="inner" d="m33 22-3-12-14 12Z" />
      </svg>
      <div class="window">
        <header>
          <div class="face"><CowCat :mood="busy ? 'busy' : 'idle'" /></div>
          <div class="heading"><strong>运维助手</strong><small>只读 · 当前可见节点与规则</small></div>
          <button type="button" title="新对话" aria-label="新对话" :disabled="busy" @click="reset"><NIcon :component="MessagePlus" /></button>
          <button type="button" title="收起" aria-label="收起助手" @click="toggle(false)"><NIcon :component="Minus" /></button>
        </header>
        <div ref="log" class="messages" role="log" aria-live="polite">
          <div v-if="!turns.length" class="welcome">
            <strong>{{ offline.length ? '有 ' + offline.length + ' 个节点离线' : '有什么需要排查？' }}</strong>
            <p>{{ offline.length ? '要我检查最近的上报和流量变化吗？' : '我可以检查节点状态、对比流量变化，帮你判断下一步该查什么。' }}</p>
            <button v-for="q in suggestions" :key="q" type="button" class="suggestion" @click="send(q)">
              <PawIcon /><span>{{ q }}</span><NIcon :component="ChevronRight" />
            </button>
          </div>
          <article v-for="(turn, index) in turns" :key="turn.requestId">
            <div class="question">{{ turn.question }}</div>
            <div v-if="turn.reply" class="answer">{{ turn.reply }}</div>
            <p v-else-if="!turn.error" class="progress">{{ turn.progress }}</p>
            <p v-if="turn.error" class="error">{{ turn.error }}</p>
            <button v-if="turn.retry && index === turns.length - 1" type="button" class="link" @click="run(turn)">重试</button>
            <RouterLink v-if="turn.runId" class="link" :to="{ name: 'rules', query: { assistant: 'fleet', run: turn.runId } }" @click="toggle(false)">
              查看巡检依据 <NIcon :component="ChevronRight" />
            </RouterLink>
          </article>
        </div>
        <footer>
          <div class="composer">
            <textarea ref="input" v-model="draft" aria-label="向运维助手提问" maxlength="1000" rows="2"
              :placeholder="turns.length ? '继续追问…' : '描述你遇到的问题…'" @keydown="onKey" />
            <button type="button" class="send" aria-label="发送" :disabled="busy || !draft.trim()" @click="send()"><PawIcon /></button>
          </div>
          <small>问题、近期对话和脱敏观测会发送给模型，请勿输入凭据。</small>
        </footer>
      </div>
    </section>
  </div>
</template>

<style scoped>
.assistant-dock {
  position: fixed; z-index: 100; right: 20px; bottom: env(safe-area-inset-bottom, 0px);
  display: flex; align-items: flex-end; flex-direction: column; gap: 6px; color: var(--text-1);
  --lift: 0 16px 40px -14px rgba(10, 9, 14, 0.45);
}
.assistant-dock.open { bottom: max(16px, env(safe-area-inset-bottom)); }
button { display: inline-flex; align-items: center; justify-content: center; gap: 8px; font: inherit; color: inherit; background: none; border: 0; cursor: pointer; min-height: 44px; border-radius: 12px; }
button:disabled { cursor: default; opacity: 0.45; }

/* 扒在屏幕下沿的猫 */
.launcher { position: relative; display: block; width: 92px; padding: 0; border-radius: 40px 40px 0 0; }
.launcher .cow-cat { transition: transform 0.18s ease; transform-origin: 50% 100%; }
.launcher:hover .cow-cat { transform: scale(1.06); }
.name-tag {
  position: absolute; right: 100%; bottom: 14px; margin-right: 2px; padding: 3px 10px; white-space: nowrap;
  font-size: 12px; font-weight: 600; background: var(--surface); border: 1.5px solid var(--line-strong); border-radius: 12px;
  opacity: 0; pointer-events: none; transition: opacity 0.15s;
}
.name-tag.show, .launcher:hover .name-tag, .launcher:focus-visible .name-tag { opacity: 1; }
.red-dot { position: absolute; right: 8px; top: 2px; width: 14px; height: 14px; border-radius: 50%; background: var(--alert); border: 2.5px solid var(--surface); }

.nudge { position: relative; display: flex; align-items: center; margin-right: 6px; padding-left: 6px; font-size: 13px; background: var(--surface); border: 1.5px solid var(--line-strong); border-radius: 16px; box-shadow: var(--lift); }
.nudge::after { content: ''; position: absolute; right: 36px; bottom: -6px; width: 9px; height: 9px; background: var(--surface); border-right: 1.5px solid var(--line-strong); border-bottom: 1.5px solid var(--line-strong); transform: rotate(45deg); }
.nudge button:last-child { width: 40px; color: var(--text-3); font-size: 17px; }

/* 对话窗：头顶两只耳朵 */
.chat { position: relative; width: min(400px, calc(100vw - 32px)); padding-top: 18px; }
.chat-ear { position: absolute; top: 0; width: 46px; height: 25px; overflow: visible; }
.chat-ear.left { left: 26px; }
.chat-ear.right { right: 26px; }
.chat-ear .outer { fill: var(--ink); stroke: var(--cat-edge); stroke-width: 2; stroke-linejoin: round; }
.chat-ear .inner { fill: var(--nose); }
.window { position: relative; display: flex; flex-direction: column; height: min(580px, calc(100dvh - 112px)); overflow: hidden; background: var(--bg); border: 2px solid var(--cat-edge); border-radius: 22px; box-shadow: var(--lift); }

header { display: flex; align-items: center; gap: 2px; padding: 10px 8px 10px 14px; background: var(--ink); color: var(--milk); }
header button { width: 40px; font-size: 19px; color: #c4c1b9; }
header button:hover:not(:disabled) { background: rgba(255, 253, 248, 0.12); color: var(--milk); }
header button:focus-visible { outline-color: var(--signal); }
.face { display: grid; place-items: center; width: 44px; height: 44px; padding: 3px; border-radius: 50%; background: #efece5; flex: none; --cat-edge: var(--ink); }
.heading { flex: 1; min-width: 0; margin-left: 8px; }
.heading strong { font-size: 15px; }
.heading small { color: #aba8a0; }
small { display: block; font-size: 12px; line-height: 1.55; color: var(--text-3); }

.messages { flex: 1; overflow: auto; overscroll-behavior: contain; padding: 18px 16px; font-size: 14px; line-height: 1.75; overflow-wrap: anywhere; }
.welcome { padding-top: 6px; }
.welcome strong { font-size: 18px; }
.welcome p { margin: 6px 0 18px; color: var(--text-2); }
.suggestion { display: flex; width: 100%; justify-content: flex-start; gap: 10px; margin-top: 10px; padding: 0 14px; text-align: left; background: var(--surface); border: 1.5px solid var(--line); }
.suggestion span { flex: 1; }
.suggestion:hover { border-color: var(--line-strong); }
article + article { margin-top: 16px; }
.question, .answer { white-space: pre-wrap; }
.question { width: fit-content; max-width: 88%; margin: 0 0 12px auto; padding: 8px 14px; background: var(--text-1); color: var(--surface); border-radius: 18px 18px 4px 18px; }
.answer { width: fit-content; max-width: 94%; padding: 10px 14px; background: var(--surface); border: 1.5px solid var(--line); border-radius: 18px 18px 18px 4px; }
.progress, .error { margin: 0; color: var(--text-2); }
.error { border-left: 3px solid var(--alert); padding-left: 8px; }
.link { display: inline-flex; align-items: center; gap: 4px; margin-right: 12px; min-height: 40px; font-size: 13px; font-weight: 700; color: var(--text-1); text-decoration: underline; text-decoration-color: var(--signal); text-decoration-thickness: 3px; text-underline-offset: 3px; }

footer { padding: 0 12px 10px; }
footer small { margin: 7px 6px 0; }
.composer { display: flex; align-items: flex-end; gap: 6px; padding: 7px 7px 7px 10px; background: var(--surface); border: 1.5px solid var(--line-strong); border-radius: 24px; }
.composer:focus-within { box-shadow: 0 0 0 3px var(--signal-soft); }
textarea { flex: 1; min-width: 0; font: inherit; line-height: 1.6; border: none; padding: 5px 4px; resize: none; color: inherit; background: transparent; outline: none; }
textarea::placeholder { color: var(--text-3); }
.send { width: 44px; font-size: 21px; background: var(--signal); color: var(--ink); border-radius: 50%; flex: none; }
.send:hover:not(:disabled) { filter: brightness(1.05); }

@media (max-width: 600px) {
  .assistant-dock { right: 6px; }
  .assistant-dock.open { right: 8px; bottom: max(8px, env(safe-area-inset-bottom)); }
  .chat { width: calc(100vw - 16px); }
  .window { height: min(590px, calc(100dvh - 34px - env(safe-area-inset-bottom))); }
  .launcher { width: 74px; }
  textarea { font-size: 16px; }
}
</style>
