import { defineStore } from 'pinia'
import { ref, watch } from 'vue'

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
  /** agent 安装时使用的控制端地址（stander 控制面 host:port） */
  const controllerAddr = ref<string>(load('stander_controller', ''))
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

  return { dark, collapsed, controllerAddr, installScript }
})
