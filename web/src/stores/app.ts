import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'

function load<T>(k: string, d: T): T {
  try {
    const v = localStorage.getItem(k)
    return v === null ? d : (JSON.parse(v) as T)
  } catch {
    return d
  }
}
function save(k: string, v: unknown) {
  try { localStorage.setItem(k, JSON.stringify(v)) } catch { /* ignore */ }
}

export const useAppStore = defineStore('app', () => {
  const prefersDark = typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches
  const dark = ref<boolean>(load('stander_dark', prefersDark))
  const collapsed = ref<boolean>(load('stander_collapsed', false))
  /** 用户手填的控制端地址（host:port 或 https 地址）；空表示使用默认值 */
  const controllerAddr = ref<string>(load('stander_controller', ''))
  /**
   * 默认控制端地址（spec 0005）：
   * - 控制台走 HTTPS 时用当前 origin（如 https://sf.byte.gs），宿主机 nginx 把 agent 的两个接口转给 stander-gateway，需要 agent v1.1.0+；
   * - 否则（http 访问、本地开发）用当前域名的 agent 网关 :8123，所有版本 agent 都支持。
   */
  const defaultControllerAddr = computed(() => {
    if (typeof window === 'undefined') return ''
    const { protocol, origin, hostname } = window.location
    return protocol === 'https:' ? origin : `${hostname}:8123`
  })
  /** 生成安装命令实际使用的地址 */
  const effectiveControllerAddr = computed(() => controllerAddr.value.trim() || defaultControllerAddr.value)
  /** 安装脚本地址 */
  const installScript = ref<string>(
    load('stander_install_script', 'https://raw.githubusercontent.com/lvgj-stack/stander-forward/main/controller/scripts/install.sh'),
  )

  watch(dark, (v) => {
    save('stander_dark', v)
    document.documentElement.dataset.theme = v ? 'dark' : 'light'
  }, { immediate: true })
  watch(collapsed, (v) => save('stander_collapsed', v))
  watch(controllerAddr, (v) => save('stander_controller', v))
  watch(installScript, (v) => save('stander_install_script', v))

  return { dark, collapsed, controllerAddr, defaultControllerAddr, effectiveControllerAddr, installScript }
})
