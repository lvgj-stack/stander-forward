<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NForm, NFormItem, NInput, NButton, NIcon, NCheckbox, useMessage, type FormInst, type FormRules } from 'naive-ui'
import { User, Lock, ShieldLock, Sun, Moon } from '@vicons/tabler'
import { authApi } from '@/api'
import { useUserStore } from '@/stores/user'
import { useAppStore } from '@/stores/app'

const app = useAppStore()
const user = useUserStore()
const router = useRouter()
const route = useRoute()
const message = useMessage()

const formRef = ref<FormInst | null>(null)
const loading = ref(false)
const captchaSrc = ref('')
const captchaId = ref('')
const captchaLoading = ref(false)
const remember = ref(true)

function loadRemembered() {
  try { return localStorage.getItem('stander_last_user') || '' } catch { return '' }
}
const form = reactive({ username: loadRemembered(), password: '', captcha: '' })
const rules: FormRules = {
  username: { required: true, message: '请输入用户名', trigger: 'blur' },
  password: { required: true, message: '请输入密码', trigger: 'blur' },
  captcha: { required: true, message: '请输入验证码', trigger: 'blur' },
}

async function refreshCaptcha() {
  if (captchaLoading.value) return
  captchaLoading.value = true
  form.captcha = ''
  try {
    const { id, url } = await authApi.captcha()
    if (captchaSrc.value) URL.revokeObjectURL(captchaSrc.value)
    captchaSrc.value = url
    captchaId.value = id
  } catch (e: any) {
    message.error(e?.message ? `验证码加载失败：${e.message}` : '验证码加载失败，请检查后端地址')
  } finally {
    captchaLoading.value = false
  }
}
onBeforeUnmount(() => captchaSrc.value && URL.revokeObjectURL(captchaSrc.value))

async function submit() {
  try { await formRef.value?.validate() } catch { return }
  loading.value = true
  try {
    await user.login(form.username.trim(), form.password, form.captcha.trim(), captchaId.value)
    try {
      if (remember.value) localStorage.setItem('stander_last_user', form.username.trim())
      else localStorage.removeItem('stander_last_user')
    } catch { /* ignore */ }
    message.success(`欢迎回来，${user.displayName}`)
    const redirect = (route.query.redirect as string) || '/dashboard'
    router.replace(redirect)
  } catch (e: any) {
    message.error(e.message || '登录失败')
    refreshCaptcha()
  } finally {
    loading.value = false
  }
}

onMounted(refreshCaptcha)
</script>

<template>
  <div class="login">
    <section class="hero">
      <div class="hero-inner">
        <div class="logo-row">
          <img src="/logo.svg" alt="" />
          <span>Stander</span>
        </div>
        <h1>
          稳定、可观测的<br />
          <span class="grad-text">端口转发控制台</span>
        </h1>
        <p>统一管理入口节点、出口隧道与转发规则。实时测速、流量统计、套餐配额，一屏掌控。</p>

        <svg class="topo" viewBox="0 0 520 240" fill="none">
          <defs>
            <linearGradient id="lg" x1="0" x2="1">
              <stop offset="0" stop-color="#22d3ee" />
              <stop offset="1" stop-color="#a855f7" />
            </linearGradient>
          </defs>
          <path class="wire" d="M60 120 C 140 120, 160 60, 260 60 S 380 120, 460 120" stroke="url(#lg)" />
          <path class="wire" d="M60 120 C 140 120, 160 180, 260 180 S 380 120, 460 120" stroke="url(#lg)" />
          <path class="flow" d="M60 120 C 140 120, 160 60, 260 60 S 380 120, 460 120" />
          <path class="flow f2" d="M60 120 C 140 120, 160 180, 260 180 S 380 120, 460 120" />
          <g class="node"><circle cx="60" cy="120" r="22" /><text x="60" y="160">入口</text></g>
          <g class="node"><circle cx="260" cy="60" r="18" /><text x="260" y="30">TLS 隧道</text></g>
          <g class="node"><circle cx="260" cy="180" r="18" /><text x="260" y="222">TCP 隧道</text></g>
          <g class="node"><circle cx="460" cy="120" r="22" /><text x="460" y="160">目标</text></g>
        </svg>

        <div class="feat">
          <div><strong>多级链路</strong><span>入口 → 隧道 → 目标</span></div>
          <div><strong>一键测速</strong><span>分段延迟可视化</span></div>
          <div><strong>流量计费</strong><span>倍率与周期套餐</span></div>
        </div>
      </div>
    </section>

    <section class="form-side">
      <button class="theme-btn" @click="app.dark = !app.dark" :aria-label="app.dark ? '浅色' : '深色'">
        <NIcon :component="app.dark ? Sun : Moon" :size="18" />
      </button>
      <div class="card">
        <h2>登录</h2>
        <p class="muted">使用管理员分配的账号登录控制台</p>
        <NForm ref="formRef" :model="form" :rules="rules" size="large" :show-label="false" @keyup.enter="submit">
          <NFormItem path="username">
            <NInput v-model:value="form.username" placeholder="用户名" :input-props="{ autocomplete: 'username' }">
              <template #prefix><NIcon :component="User" /></template>
            </NInput>
          </NFormItem>
          <NFormItem path="password">
            <NInput v-model:value="form.password" type="password" show-password-on="click" placeholder="密码" :input-props="{ autocomplete: 'current-password' }">
              <template #prefix><NIcon :component="Lock" /></template>
            </NInput>
          </NFormItem>
          <NFormItem path="captcha">
            <div class="captcha-row">
              <NInput v-model:value="form.captcha" placeholder="验证码" :maxlength="8">
                <template #prefix><NIcon :component="ShieldLock" /></template>
              </NInput>
              <img v-if="captchaSrc" :src="captchaSrc" class="captcha" title="看不清？点击刷新" alt="验证码" @click="refreshCaptcha" />
              <button v-else type="button" class="captcha captcha-retry" @click="refreshCaptcha">{{ captchaLoading ? '加载中…' : '点击加载' }}</button>
            </div>
          </NFormItem>
          <div class="row-between">
            <NCheckbox v-model:checked="remember">记住用户名</NCheckbox>
            <a class="link" @click="refreshCaptcha">换一张验证码</a>
          </div>
          <NButton type="primary" block size="large" :loading="loading" class="submit" @click="submit">登 录</NButton>
        </NForm>
      </div>
      <div class="foot muted">Powered by naive-admin-go · stander-forward</div>
    </section>
  </div>
</template>

<style scoped>
.login { min-height: 100vh; display: grid; grid-template-columns: 1.15fr 1fr; background: var(--bg); }
.hero { position: relative; overflow: hidden; color: #e6e8f0; background: radial-gradient(1200px 600px at -10% -20%, rgba(34, 211, 238, 0.25), transparent 60%), radial-gradient(900px 500px at 110% 120%, rgba(168, 85, 247, 0.28), transparent 60%), #0b0d14; display: flex; align-items: center; justify-content: center; padding: 48px; }
.hero::before { content: ''; position: absolute; inset: 0; background-image: linear-gradient(rgba(255,255,255,0.04) 1px, transparent 1px), linear-gradient(90deg, rgba(255,255,255,0.04) 1px, transparent 1px); background-size: 36px 36px; mask-image: radial-gradient(ellipse at center, #000 30%, transparent 75%); }
.hero-inner { position: relative; max-width: 560px; width: 100%; }
.logo-row { display: flex; align-items: center; gap: 10px; font-weight: 700; font-size: 18px; margin-bottom: 40px; }
.logo-row img { width: 36px; height: 36px; border-radius: 10px; }
.hero h1 { font-size: 40px; line-height: 1.2; margin: 0 0 16px; letter-spacing: -0.02em; }
.hero p { color: #a3a9bc; font-size: 15px; line-height: 1.7; margin: 0 0 28px; }
.topo { width: 100%; height: auto; margin: 8px 0 28px; }
.wire { stroke-width: 2; opacity: 0.35; }
.flow { stroke: #fff; stroke-width: 2.5; stroke-linecap: round; stroke-dasharray: 6 60; animation: flow 2.4s linear infinite; opacity: 0.9; }
.flow.f2 { animation-delay: -1.2s; }
@keyframes flow { to { stroke-dashoffset: -264; } }
.node circle { fill: #151926; stroke: url(#lg); stroke-width: 2; }
.node text { fill: #a3a9bc; font-size: 12px; text-anchor: middle; }
.feat { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; }
.feat div { background: rgba(255, 255, 255, 0.04); border: 1px solid rgba(255, 255, 255, 0.08); border-radius: 12px; padding: 12px 14px; display: flex; flex-direction: column; gap: 2px; }
.feat strong { font-size: 13.5px; }
.feat span { font-size: 12px; color: #8a90a6; }

.form-side { position: relative; display: flex; flex-direction: column; align-items: center; justify-content: center; padding: 40px 24px; }
.theme-btn { position: absolute; top: 20px; right: 20px; border: 1px solid var(--line); background: var(--surface); color: var(--text-2); width: 36px; height: 36px; border-radius: 10px; display: grid; place-items: center; cursor: pointer; }
.card { width: 100%; max-width: 380px; }
.card h2 { font-size: 26px; margin: 0 0 6px; }
.card > p { margin: 0 0 28px; font-size: 13.5px; }
.captcha-row { display: flex; gap: 10px; width: 100%; }
.captcha { height: 40px; width: 120px; border-radius: 10px; cursor: pointer; border: 1px solid var(--line); background: #fff; object-fit: cover; flex-shrink: 0; }
.captcha-retry { font-size: 12px; color: #64748b; font-family: inherit; }
.row-between { display: flex; justify-content: space-between; align-items: center; margin: -4px 0 18px; font-size: 13px; }
.link { color: var(--n-color, #6366f1); cursor: pointer; font-size: 13px; color: #6366f1; }
.submit { height: 44px; font-weight: 600; letter-spacing: 0.2em; background: var(--grad); border: none; }
.foot { position: absolute; bottom: 20px; font-size: 12px; }
@media (max-width: 960px) {
  .login { grid-template-columns: 1fr; }
  .hero { display: none; }
}
</style>
