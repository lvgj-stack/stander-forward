import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { authApi, userApi } from '@/api'
import type { UserDetail } from '@/api/types'
import { clearToken, getToken, setToken } from '@/utils/auth'

export const useUserStore = defineStore('user', () => {
  const token = ref(getToken())
  const detail = ref<UserDetail | null>(null)

  const isAdmin = computed(() => detail.value?.currentRole?.code === 'SUPER_ADMIN')
  const displayName = computed(
    () => detail.value?.profile?.nickName || detail.value?.profile?.NickName || detail.value?.username || '用户',
  )

  async function login(username: string, password: string, captcha: string, captchaId: string) {
    const res = await authApi.login({ username, password, captcha, captchaId })
    token.value = res.accessToken
    setToken(res.accessToken)
    await fetchDetail()
  }

  async function fetchDetail() {
    detail.value = await userApi.detail()
    return detail.value
  }

  async function switchRole(code: string) {
    const res = await authApi.switchRole(code)
    token.value = res.accessToken
    setToken(res.accessToken)
    await fetchDetail()
  }

  function reset() {
    token.value = ''
    detail.value = null
    clearToken()
  }

  async function logout() {
    try { await authApi.logout() } catch { /* ignore */ }
    reset()
  }

  return { token, detail, isAdmin, displayName, login, fetchDetail, switchRole, logout, reset }
})
