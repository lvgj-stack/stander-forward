// Cloudflare Turnstile 脚本加载（spec 0032）。只能从 Cloudflare 的固定地址加载，不要自托管或代理。
const SCRIPT_URL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
const LOAD_TIMEOUT = 15000

export interface TurnstileApi {
  render(el: HTMLElement, options: Record<string, unknown>): string
  reset(widgetId: string): void
  remove(widgetId: string): void
}

declare global {
  interface Window {
    turnstile?: TurnstileApi
  }
}

let loading: Promise<TurnstileApi> | null = null

/** 加载失败（网络受限、被拦截、超时）时 reject，再次调用会重新加载。 */
export function loadTurnstile(): Promise<TurnstileApi> {
  if (window.turnstile) return Promise.resolve(window.turnstile)
  loading ??= new Promise<TurnstileApi>((resolve, reject) => {
    const script = document.createElement('script')
    const fail = () => {
      clearTimeout(timer)
      loading = null
      script.remove()
      reject(new Error('Turnstile 脚本加载失败'))
    }
    const timer = setTimeout(fail, LOAD_TIMEOUT)
    script.src = SCRIPT_URL
    script.async = true
    script.onerror = fail
    script.onload = () => {
      if (!window.turnstile) return fail()
      clearTimeout(timer)
      resolve(window.turnstile)
    }
    document.head.appendChild(script)
  })
  return loading
}
