<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NConfigProvider, darkTheme, NForm, NFormItem, NInput, NButton, NIcon, NCheckbox, useMessage, type FormInst, type FormRules } from 'naive-ui'
import { User, Lock, ShieldLock } from '@vicons/tabler'
import { authApi } from '@/api'
import { useUserStore } from '@/stores/user'
import { darkOverrides } from '@/styles/theme'
import RelayMap, { type MapRoute } from '@/components/RelayMap.vue'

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

// 登录前没有真实数据，用示意线路（文档保留地址段）
const demo: MapRoute[] = [
  { id: 1, name: '', entryKey: 'sh', entry: '上海 入口', via: { key: 'tk', name: '东京', proto: 'TLS' }, target: '203.0.113.8:443', traffic: 9 },
  { id: 2, name: '', entryKey: 'gz', entry: '广州 入口', via: { key: 'hk', name: '香港', proto: 'TLS' }, target: '198.51.100.20:27015', traffic: 5 },
  { id: 3, name: '', entryKey: 'gz', entry: '广州 入口', via: { key: 'hk2', name: '香港', proto: 'TCP' }, target: '192.0.2.50:8080', traffic: 3 },
  { id: 4, name: '', entryKey: 'sh', entry: '上海 入口', target: '10.0.0.8:22', traffic: 1 },
]
</script>

<template>
  <NConfigProvider :theme="darkTheme" :theme-overrides="darkOverrides" abstract>
  <div class="login night">
    <section class="hero">
      <div class="logo-row">
        <img src="/logo.svg" alt="" />
        <span>Stander</span>
      </div>
      <div class="hero-body">
        <h1>把每个端口，<br />接到该去的地方</h1>
        <p>管理入口节点、隧道和转发规则，查看每条线路的流量与延迟。</p>
        <RelayMap class="map" :routes="demo" :captions="false" :interactive="false" :width="760" aria-hidden="true" />
      </div>
    </section>

    <section class="form-side">
      <div class="card">
        <h2>登录控制台</h2>
        <p class="muted">使用管理员分配的账号</p>
        <NForm ref="formRef" :model="form" :rules="rules" size="large" :show-label="false" @keyup.enter="submit">
          <NFormItem path="username">
            <NInput v-model:value="form.username" placeholder="用户名" :input-props="{ autocomplete: 'username', 'aria-label': '用户名' }">
              <template #prefix><NIcon :component="User" /></template>
            </NInput>
          </NFormItem>
          <NFormItem path="password">
            <NInput v-model:value="form.password" type="password" show-password-on="click" placeholder="密码" :input-props="{ autocomplete: 'current-password', 'aria-label': '密码' }">
              <template #prefix><NIcon :component="Lock" /></template>
            </NInput>
          </NFormItem>
          <NFormItem path="captcha">
            <div class="captcha-row">
              <NInput v-model:value="form.captcha" placeholder="验证码" :maxlength="8" :input-props="{ 'aria-label': '验证码' }">
                <template #prefix><NIcon :component="ShieldLock" /></template>
              </NInput>
              <img v-if="captchaSrc" :src="captchaSrc" class="captcha" title="看不清？点击换一张" alt="验证码，点击换一张" @click="refreshCaptcha" />
              <button v-else type="button" class="captcha captcha-retry" @click="refreshCaptcha">{{ captchaLoading ? '加载中…' : '加载验证码' }}</button>
            </div>
          </NFormItem>
          <div class="row-between">
            <NCheckbox v-model:checked="remember">记住用户名</NCheckbox>
            <button type="button" class="link" @click="refreshCaptcha">换一张验证码</button>
          </div>
          <NButton type="primary" block size="large" :loading="loading" class="submit" @click="submit">登录</NButton>
        </NForm>
      </div>
    </section>
  </div>
  </NConfigProvider>
</template>

<style scoped>
.login { min-height: 100vh; display: grid; grid-template-columns: minmax(0, 1.35fr) minmax(380px, 1fr); background: var(--bg); color: var(--text-1); }
.hero { position: relative; overflow: hidden; display: flex; flex-direction: column; padding: 40px 48px 48px; background-image: radial-gradient(var(--map-dot) 1.2px, transparent 1.2px); background-size: 24px 24px; }
.logo-row { display: flex; align-items: center; gap: 12px; font-family: var(--font-display); font-weight: 700; font-size: 18px; }
.logo-row img { width: 36px; height: 36px; border-radius: 10px; box-shadow: 0 0 0 1px var(--line); }
.hero-body { margin: auto 0; padding: 40px 0 24px; }
.hero h1 { font-size: clamp(32px, 3.6vw, 48px); line-height: 1.18; margin: 0 0 16px; font-weight: 800; letter-spacing: -0.01em; }
.hero p { color: var(--text-2); font-size: 15px; line-height: 1.7; margin: 0; max-width: 30em; }
.map { margin-top: 40px; max-width: 820px; }

.form-side { display: flex; align-items: center; justify-content: center; padding: 40px 32px; background: var(--surface); border-left: 1px solid var(--line); }
.card { width: 100%; max-width: 360px; }
.card h2 { font-size: 24px; margin: 0 0 6px; font-weight: 800; }
.card > p { margin: 0 0 28px; font-size: 13.5px; }
.captcha-row { display: flex; gap: 10px; width: 100%; }
.captcha { height: 40px; width: 120px; border-radius: 8px; cursor: pointer; border: 1px solid var(--line); background: #fff; object-fit: cover; flex-shrink: 0; }
.captcha-retry { font-size: 12px; color: #44506e; font-family: inherit; }
.row-between { display: flex; justify-content: space-between; align-items: center; margin: -4px 0 20px; font-size: 13px; }
.link { border: none; background: none; padding: 0; font: inherit; font-size: 13px; color: var(--signal-text); cursor: pointer; }
.link:hover { text-decoration: underline; }
.submit { height: 46px; font-size: 15px; }
@media (max-width: 960px) {
  .login { grid-template-columns: 1fr; }
  .hero { padding: 28px 20px 8px; }
  .hero-body { padding: 28px 0 0; }
  .hero h1 { font-size: 28px; }
  .map { display: none; }
  .form-side { border-left: none; align-items: flex-start; padding: 28px 20px 48px; background: var(--bg); }
}
</style>
