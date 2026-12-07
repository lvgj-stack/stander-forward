import { API_BASE, ApiError, handleUnauthorized } from './http'
import { getToken } from '@/utils/auth'

export interface StreamHandlers {
  /** 流已建立（收到 event-stream 响应头） */
  onOpen?: () => void
  onEvent: (event: string, data: unknown) => void
}

/**
 * 打开控制台 SSE 流 GET /stream/{name}（spec 0016）。
 * EventSource 不能带 Authorization 头，这里用 fetch 读流。
 * - 流正常结束（服务端到期关闭）或被 signal 中止时 resolve；
 * - 建立失败（非 200、不是 event-stream、业务错误、网络错误）、中途断开或收到 error 事件时 reject（ApiError）；
 * - idleMs 内没有收到任何字节（服务端每 15 秒至少发一次事件或注释）视为连接已失效，reject。
 *   代理或网络半开时连接可能既不报错也不结束，只能靠这个发现。
 */
export async function openStream(
  name: string, params: Record<string, string>, h: StreamHandlers, signal: AbortSignal, idleMs = 40000,
): Promise<void> {
  const qs = new URLSearchParams(params).toString()
  const url = `${API_BASE}/stream/${name}${qs ? `?${qs}` : ''}`
  const headers: Record<string, string> = { Accept: 'text/event-stream' }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  // 外部中止与空闲超时共用一个 AbortController
  const inner = new AbortController()
  const onAbort = () => inner.abort()
  signal.addEventListener('abort', onAbort)
  let idle = false
  let watchdog: ReturnType<typeof setTimeout> | undefined
  const kick = () => {
    clearTimeout(watchdog)
    watchdog = setTimeout(() => { idle = true; inner.abort() }, idleMs)
  }
  kick()

  try {
    const res = await fetch(url, { headers, signal: inner.signal, cache: 'no-store' })
    if (res.status === 401) {
      handleUnauthorized()
      throw new ApiError(401, '登录已失效，请重新登录')
    }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    if (!(res.headers.get('content-type') || '').includes('text/event-stream')) {
      // 控制台的错误响应是 {code, message}（未登录、未知流）
      const body = await res.json().catch(() => null)
      if (body?.code === 401 || body?.code === 10002) handleUnauthorized()
      throw new ApiError(body?.code ?? -1, body?.message || '实时连接不可用')
    }
    if (!res.body) throw new ApiError(-1, '浏览器不支持流式响应')
    h.onOpen?.()

    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    let buf = ''
    for (;;) {
      const { value, done } = await reader.read()
      if (done) return
      kick()
      buf += decoder.decode(value, { stream: true })
      let i: number
      while ((i = buf.search(/\r?\n\r?\n/)) >= 0) {
        const block = buf.slice(0, i)
        buf = buf.slice(i + (buf[i] === '\r' ? 4 : 2))
        dispatch(block, h)
      }
    }
  } catch (e: any) {
    if (signal.aborted) return
    if (idle) throw new ApiError(-1, '实时连接超时')
    throw e instanceof ApiError ? e : new ApiError(-1, e?.message || '实时连接已断开')
  } finally {
    clearTimeout(watchdog)
    signal.removeEventListener('abort', onAbort)
    inner.abort() // 结束后释放底层连接
  }
}

/** 解析一个事件块：event / data 行，冒号开头的注释行忽略 */
function dispatch(block: string, h: StreamHandlers) {
  let event = 'message'
  const data: string[] = []
  for (const line of block.split(/\r?\n/)) {
    if (!line || line.startsWith(':')) continue
    const c = line.indexOf(':')
    const field = c < 0 ? line : line.slice(0, c)
    const val = c < 0 ? '' : line.slice(c + 1).replace(/^ /, '')
    if (field === 'event') event = val
    else if (field === 'data') data.push(val)
  }
  if (!data.length) return
  let payload: any
  try {
    payload = JSON.parse(data.join('\n'))
  } catch {
    return
  }
  if (event === 'error') throw new ApiError(-1, payload?.message || '实时连接出错')
  h.onEvent(event, payload)
}
