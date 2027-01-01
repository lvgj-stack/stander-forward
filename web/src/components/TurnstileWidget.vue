<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { loadTurnstile, type TurnstileApi } from '@/utils/turnstile'

const props = defineProps<{ siteKey: string }>()
/** 一次性令牌；空串表示还没通过、已过期或已用掉 */
const token = defineModel<string>('token', { required: true })

const box = useTemplateRef<HTMLDivElement>('box')
const state = ref<'loading' | 'ready' | 'failed'>('loading')
const compact = ref(false)
let api: TurnstileApi | null = null
let widgetId = ''

async function mount() {
  state.value = 'loading'
  token.value = ''
  try {
    api = await loadTurnstile()
  } catch {
    state.value = 'failed'
    return
  }
  if (!box.value) return // 加载期间组件已卸载
  // flexible 最窄 300px，放不下时用紧凑样式
  compact.value = box.value.clientWidth < 300
  widgetId = api.render(box.value, {
    sitekey: props.siteKey,
    action: 'login', // 后端核对同名 action（controller/pkg/console/turnstile.go）
    theme: 'dark', // 登录页表单侧固定深色
    language: 'zh-cn',
    size: compact.value ? 'compact' : 'flexible',
    callback: (value: string) => (token.value = value),
    'expired-callback': () => (token.value = ''),
    'error-callback': () => {
      token.value = ''
    },
  })
  state.value = 'ready'
}

/** 令牌只能用一次：每次提交失败后重新验证 */
function reset() {
  token.value = ''
  if (api && widgetId) api.reset(widgetId)
}

defineExpose({ reset })
onMounted(mount)
onBeforeUnmount(() => {
  if (api && widgetId) api.remove(widgetId)
})
</script>

<template>
  <div class="turnstile">
    <div class="frame" :class="{ ready: state === 'ready', compact }">
      <div ref="box" class="box"></div>
    </div>
    <p v-if="state === 'loading'" class="hint muted">人机验证加载中…</p>
    <p v-else-if="state === 'failed'" class="hint" role="alert">
      人机验证加载失败，请检查网络后<button type="button" @click="mount">重试</button>
    </p>
  </div>
</template>

<style scoped>
.turnstile { min-height: 65px; display: flex; flex-direction: column; justify-content: center; }
.box { text-align: center; }
/* 组件在 iframe 里自带一圈亮边、近似直角，和表单控件不搭，内部又改不了样式：
   外面套圆角框，四边各裁掉 2px（只裁 1px 的话，非整数缩放下会露一条亮线），换成和卡片一致的描边。
   标志和隐私链接离边缘有 8px 以上，不受影响。
   尺寸按 Turnstile 固定的组件大小算：flexible 高 65，compact 150×140，各减 4 再加描边 2。 */
.frame.ready { height: 63px; overflow: hidden; border: 1px solid var(--line-strong); border-radius: 10px; }
.frame.ready .box { margin: -2px; }
.frame.ready.compact { width: 148px; height: 138px; margin-inline: auto; }
.hint { margin: 0; font-size: 13px; text-align: center; }
.hint button { border: none; background: none; padding: 0; margin-left: 4px; font: inherit; color: var(--signal-text); cursor: pointer; }
.hint button:hover { text-decoration: underline; }
</style>
