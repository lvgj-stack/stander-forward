<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { loadTurnstile, type TurnstileApi } from '@/utils/turnstile'

const props = defineProps<{ siteKey: string }>()
/** 一次性令牌；空串表示还没通过、已过期或已用掉 */
const token = defineModel<string>('token', { required: true })

const box = useTemplateRef<HTMLDivElement>('box')
const state = ref<'loading' | 'ready' | 'failed'>('loading')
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
  widgetId = api.render(box.value, {
    sitekey: props.siteKey,
    action: 'login', // 后端核对同名 action（controller/pkg/console/turnstile.go）
    theme: 'dark', // 登录页表单侧固定深色
    language: 'zh-cn',
    // flexible 最窄 300px，放不下时用紧凑样式
    size: box.value.clientWidth < 300 ? 'compact' : 'flexible',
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
    <div ref="box" class="box"></div>
    <p v-if="state === 'loading'" class="hint muted">人机验证加载中…</p>
    <p v-else-if="state === 'failed'" class="hint" role="alert">
      人机验证加载失败，请检查网络后<button type="button" @click="mount">重试</button>
    </p>
  </div>
</template>

<style scoped>
.turnstile { min-height: 65px; display: flex; flex-direction: column; justify-content: center; }
.box { text-align: center; }
.hint { margin: 0; font-size: 13px; text-align: center; }
.hint button { border: none; background: none; padding: 0; margin-left: 4px; font: inherit; color: var(--signal-text); cursor: pointer; }
.hint button:hover { text-decoration: underline; }
</style>
