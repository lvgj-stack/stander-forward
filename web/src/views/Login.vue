<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref, useTemplateRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NConfigProvider, darkTheme, NForm, NFormItem, NInput, NButton, NIcon, NCheckbox, useMessage, type FormInst, type FormRules } from 'naive-ui'
import { User, Lock, ShieldLock } from '@vicons/tabler'
import { authApi } from '@/api'
import { useUserStore } from '@/stores/user'
import { darkOverrides } from '@/styles/theme'
import RelayMap, { type MapRoute } from '@/components/RelayMap.vue'
import CowCat from '@/components/CowCat.vue'
import TurnstileWidget from '@/components/TurnstileWidget.vue'

const user = useUserStore()
const router = useRouter()
const route = useRoute()
const message = useMessage()

const formRef = ref<FormInst | null>(null)
const loading = ref(false)
const captchaSrc = ref('')
const captchaId = ref('')
const captchaLoading = ref(false)
// 用哪种人机验证由控制面决定（spec 0032）；读到配置前为空，避免先闪一下验证码
const check = ref<'' | 'captcha' | 'turnstile'>('')
const siteKey = ref('')
const turnstileToken = ref('')
const turnstile = useTemplateRef<InstanceType<typeof TurnstileWidget>>('turnstile')
const remember = ref(true)
// 输密码时猫闭上眼，不偷看
const secret = ref(false)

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

// 进页面和每次登录失败后调用：重读配置并换一个新的验证（验证码和 Turnstile 令牌都只能用一次）
async function renewCheck() {
  // 先作废用过的值，免得配置还没读回来时又被提交一次
  turnstileToken.value = ''
  form.captcha = ''
  try {
    siteKey.value = (await authApi.options()).turnstileSiteKey || ''
  } catch { /* 读不到就沿用上次的值；旧版控制面没有这个接口，一直为空，即图片验证码 */ }
  if (siteKey.value) {
    check.value = 'turnstile'
    turnstile.value?.reset()
  } else {
    check.value = 'captcha'
    await refreshCaptcha()
  }
}

async function submit() {
  if (loading.value || !check.value) return
  try { await formRef.value?.validate() } catch { return }
  if (check.value === 'turnstile' && !turnstileToken.value) {
    message.warning('请先完成人机验证')
    return
  }
  loading.value = true
  try {
    const proof = check.value === 'turnstile'
      ? { turnstileToken: turnstileToken.value }
      : { captcha: form.captcha.trim(), captchaId: captchaId.value }
    await user.login(form.username.trim(), form.password, proof)
    try {
      if (remember.value) localStorage.setItem('stander_last_user', form.username.trim())
      else localStorage.removeItem('stander_last_user')
    } catch { /* ignore */ }
    message.success(`欢迎回来，${user.displayName}`)
    const redirect = (route.query.redirect as string) || '/dashboard'
    router.replace(redirect)
  } catch (e: any) {
    message.error(e.message || '登录失败')
    renewCheck()
  } finally {
    loading.value = false
  }
}

onMounted(renewCheck)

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
  <div class="login">
    <section class="hero daylight">
      <svg class="spot top" viewBox="0 0 240 200" aria-hidden="true">
        <path d="M40 20C70-4 130 0 170 12c38 12 72 36 68 78-3 34-36 34-50 58-16 28-20 48-56 44-32-3-30-34-50-54-22-20-62-16-70-52-6-28 4-50 28-66Z" />
        <path d="M26 150c10-8 26-2 26 10s-14 20-25 15-10-17-1-25Z" />
      </svg>
      <svg class="spot bottom" viewBox="0 0 240 180" aria-hidden="true">
        <path d="M14 60c18-30 58-24 86-40 30-16 72-22 92 6 18 26-6 46 6 72 14 30 40 34 30 58-12 30-60 22-100 22-46 0-104 8-118-28-10-28-10-62 4-90Z" />
      </svg>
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

    <section class="form-side night">
      <div class="card">
        <div class="peek"><CowCat :mood="secret ? 'happy' : 'idle'" paws /></div>
        <div class="box">
          <h2>登录控制台</h2>
          <p class="muted">使用管理员分配的账号</p>
          <NForm ref="formRef" :model="form" :rules="rules" size="large" :show-label="false" @keyup.enter="submit">
            <NFormItem path="username">
              <NInput v-model:value="form.username" placeholder="用户名" :input-props="{ autocomplete: 'username', 'aria-label': '用户名' }">
                <template #prefix><NIcon :component="User" /></template>
              </NInput>
            </NFormItem>
            <NFormItem path="password">
              <NInput
                v-model:value="form.password" type="password" show-password-on="click" placeholder="密码"
                :input-props="{ autocomplete: 'current-password', 'aria-label': '密码' }" @focus="secret = true" @blur="secret = false"
              >
                <template #prefix><NIcon :component="Lock" /></template>
              </NInput>
            </NFormItem>
            <NFormItem v-if="check === 'captcha'" path="captcha">
              <div class="captcha-row">
                <NInput v-model:value="form.captcha" placeholder="验证码" :maxlength="8" :input-props="{ 'aria-label': '验证码' }">
                  <template #prefix><NIcon :component="ShieldLock" /></template>
                </NInput>
                <img v-if="captchaSrc" :src="captchaSrc" class="captcha" title="看不清？点击换一张" alt="验证码，点击换一张" @click="refreshCaptcha" />
                <button v-else type="button" class="captcha captcha-retry" @click="refreshCaptcha">{{ captchaLoading ? '加载中…' : '加载验证码' }}</button>
              </div>
            </NFormItem>
            <TurnstileWidget
              v-else-if="check === 'turnstile'" :key="siteKey" ref="turnstile"
              v-model:token="turnstileToken" :site-key="siteKey" class="check-slot"
            />
            <div v-else class="check-slot"></div>
            <div class="row-between">
              <NCheckbox v-model:checked="remember">记住用户名</NCheckbox>
              <button v-if="check === 'captcha'" type="button" class="link" @click="refreshCaptcha">换一张验证码</button>
            </div>
            <NButton type="primary" block size="large" :loading="loading" class="submit" @click="submit">登录</NButton>
          </NForm>
        </div>
      </div>
    </section>
  </div>
  </NConfigProvider>
</template>

<style scoped>
/* 半奶白半墨黑，固定配色，不随控制台主题切换 */
.login { min-height: 100vh; display: grid; grid-template-columns: minmax(0, 1.25fr) minmax(400px, 1fr); }
.hero, .form-side { background: var(--bg); color: var(--text-1); }
.hero { position: relative; overflow: hidden; display: flex; flex-direction: column; padding: 40px 48px 48px; }
.hero > :not(.spot) { position: relative; }
.spot { position: absolute; fill: var(--ink); pointer-events: none; }
.spot.top { top: -46px; right: -40px; width: 320px; }
.spot.bottom { left: -56px; bottom: -80px; width: 260px; }
.logo-row { display: flex; align-items: center; gap: 12px; font-family: var(--font-display); font-weight: 700; font-size: 18px; }
.logo-row img { width: 40px; height: 40px; border-radius: 12px; }
.hero-body { margin: auto 0; padding: 40px 0 24px; }
.hero h1 { font-size: clamp(32px, 3.6vw, 48px); line-height: 1.18; margin: 0 0 16px; font-weight: 800; letter-spacing: -0.01em; }
.hero p { color: var(--text-2); font-size: 15px; line-height: 1.7; margin: 0; max-width: 30em; }
.map { margin-top: 40px; max-width: 820px; }

.form-side { display: flex; align-items: center; justify-content: center; padding: 40px 32px; }
.card { width: 100%; max-width: 380px; }
.peek { position: relative; z-index: 1; width: 128px; margin: 0 auto -13px; }
.box { padding: 30px 28px 28px; background: var(--surface); border: 1.5px solid var(--line-strong); border-radius: 22px; }
.box h2 { font-size: 24px; margin: 0 0 6px; font-weight: 800; text-align: center; }
.box > p { margin: 0 0 26px; font-size: 13.5px; text-align: center; }
.captcha-row { display: flex; gap: 10px; width: 100%; }
/* 与验证码表单项等高，切换时不跳动 */
.check-slot { min-height: 65px; margin-bottom: 18px; }
.captcha { height: 40px; width: 120px; border-radius: 10px; cursor: pointer; border: 1px solid var(--line); background: #fff; object-fit: cover; flex-shrink: 0; }
.captcha-retry { font-size: 12px; color: var(--ink); font-family: inherit; }
.row-between { display: flex; justify-content: space-between; align-items: center; margin: -4px 0 20px; font-size: 13px; }
.link { border: none; background: none; padding: 0; font: inherit; font-size: 13px; color: var(--signal-text); cursor: pointer; }
.link:hover { text-decoration: underline; }
.submit { height: 46px; font-size: 15px; }
@media (max-height: 820px) {
  .spot.bottom { display: none; }
}
@media (max-width: 960px) {
  .login { grid-template-columns: 1fr; grid-template-rows: auto 1fr; }
  .hero { padding: 24px 20px 28px; }
  .hero-body { padding: 28px 0 0; }
  .hero h1 { font-size: 28px; }
  .map { display: none; }
  .spot.top { width: 170px; top: -40px; right: -34px; }
  .spot.bottom { display: none; }
  .form-side { align-items: flex-start; padding: 24px 16px 40px; }
  .box { padding: 24px 18px 22px; }
}
</style>
