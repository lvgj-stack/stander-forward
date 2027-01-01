<script setup lang="ts">
import { reactive, ref } from 'vue'
import { NButton, NForm, NFormItem, NInput, NTag, NSpace, NSwitch, useMessage, type FormInst, type FormRules } from 'naive-ui'
import { userApi } from '@/api'
import { useUserStore } from '@/stores/user'
import { useAppStore } from '@/stores/app'
import { formatTime } from '@/utils/format'

const user = useUserStore()
const app = useAppStore()
const message = useMessage()

const profile = reactive({
  nickName: user.detail?.profile?.nickName || user.detail?.profile?.NickName || '',
  email: user.detail?.profile?.email || '',
  address: user.detail?.profile?.address || '',
})
const savingProfile = ref(false)
async function saveProfile() {
  if (!user.detail) return
  savingProfile.value = true
  try {
    await userApi.updateProfile(user.detail.id, { ...profile, gender: user.detail.profile?.gender ?? 0, avatar: user.detail.profile?.avatar ?? '' })
    await user.fetchDetail()
    message.success('资料已保存')
  } catch (e: any) {
    message.error(e.message)
  } finally {
    savingProfile.value = false
  }
}

const pwdRef = ref<FormInst | null>(null)
const pwd = reactive({ old: '', next: '', confirm: '' })
const pwdRules: FormRules = {
  old: { required: true, message: '请输入当前密码', trigger: 'blur' },
  next: { required: true, min: 6, message: '新密码至少 6 位', trigger: 'blur' },
  confirm: {
    required: true,
    trigger: 'blur',
    validator: (_r, v: string) => (v === pwd.next ? true : new Error('两次输入不一致')),
  },
}
const savingPwd = ref(false)
async function savePwd() {
  try { await pwdRef.value?.validate() } catch { return }
  if (!user.detail) return
  savingPwd.value = true
  try {
    await userApi.changePassword(user.detail.id, pwd.old, pwd.next)
    message.success('密码已修改')
    Object.assign(pwd, { old: '', next: '', confirm: '' })
  } catch (e: any) {
    message.error(e.message)
  } finally {
    savingPwd.value = false
  }
}
</script>

<template>
  <div class="page narrow">
    <div class="page-head">
      <div>
        <h1>个人设置</h1>
        <p>账号资料、安全与控制台偏好</p>
      </div>
    </div>

    <div class="panel hero">
      <div class="avatar">{{ user.displayName.slice(0, 1).toUpperCase() }}</div>
      <div>
        <div class="name">{{ user.displayName }}</div>
        <div class="muted">@{{ user.detail?.username }} · 注册于 {{ formatTime(user.detail?.createTime, 'YYYY-MM-DD') }}</div>
        <NSpace :size="6" style="margin-top: 8px">
          <NTag v-for="r in user.detail?.roles" :key="r.id" size="small" :bordered="false" :type="r.code === user.detail?.currentRole?.code ? 'primary' : 'default'">
            {{ r.name }}
          </NTag>
        </NSpace>
      </div>
    </div>

    <div class="cols">
      <div class="panel sec">
        <h3>基本资料</h3>
        <NForm label-placement="top">
          <NFormItem label="昵称"><NInput v-model:value="profile.nickName" :maxlength="10" show-count /></NFormItem>
          <NFormItem label="邮箱"><NInput v-model:value="profile.email" /></NFormItem>
          <NFormItem label="备注地址"><NInput v-model:value="profile.address" /></NFormItem>
        </NForm>
        <NButton type="primary" :loading="savingProfile" @click="saveProfile">保存资料</NButton>
      </div>

      <div class="panel sec">
        <h3>修改密码</h3>
        <NForm ref="pwdRef" :model="pwd" :rules="pwdRules" label-placement="top">
          <NFormItem label="当前密码" path="old"><NInput v-model:value="pwd.old" type="password" show-password-on="click" /></NFormItem>
          <NFormItem label="新密码" path="next"><NInput v-model:value="pwd.next" type="password" show-password-on="click" /></NFormItem>
          <NFormItem label="确认新密码" path="confirm"><NInput v-model:value="pwd.confirm" type="password" show-password-on="click" /></NFormItem>
        </NForm>
        <NButton type="primary" :loading="savingPwd" @click="savePwd">修改密码</NButton>
      </div>
    </div>

    <div class="panel sec">
      <h3>控制台偏好</h3>
      <div class="pref">
        <div><b>深色模式</b><div class="muted">跟随个人喜好切换界面主题</div></div>
        <NSwitch v-model:value="app.dark" />
      </div>
      <div class="pref">
        <div><b>控制端地址</b><div class="muted">生成节点一键安装命令时使用（host:port 或 https 地址），留空使用默认值</div></div>
        <NInput v-model:value="app.controllerAddr" :placeholder="app.defaultControllerAddr" clearable style="max-width: 260px" />
      </div>
      <div class="pref">
        <div><b>安装脚本地址</b><div class="muted">agent 安装脚本的 URL</div></div>
        <NInput v-model:value="app.installScript" style="max-width: 420px" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.narrow { max-width: 1080px; }
.hero { display: flex; align-items: center; gap: 18px; padding: 22px; margin-bottom: 16px; }
.avatar { width: 64px; height: 64px; border-radius: 50%; background: var(--text-1); color: var(--surface); display: grid; place-items: center; font-family: var(--font-display); font-size: 26px; font-weight: 700; box-shadow: 0 0 0 4px var(--signal); }
.name { font-size: 20px; font-weight: 700; }
.cols { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin-bottom: 16px; }
.sec { padding: 20px 22px; }
.sec h3 { margin: 0 0 16px; font-size: 15px; }
.pref { display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 14px 0; border-top: 1px solid var(--line); }
.pref:first-of-type { border-top: none; }
.pref .muted { font-size: 12px; margin-top: 2px; }
@media (max-width: 800px) {
  .cols { grid-template-columns: 1fr; }
  .pref { flex-direction: column; align-items: flex-start; }
}
</style>
