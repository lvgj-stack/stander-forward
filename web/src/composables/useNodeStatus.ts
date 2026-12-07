import { onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import { statsApi } from '@/api'
import { openStream } from '@/api/stream'
import type { NodeStatus } from '@/api/types'

/** connecting：正在建立实时连接；live：实时连接已建立；report：实时连接不可用，显示上报数据 */
export type StatusMode = 'connecting' | 'live' | 'report'

const MIN_BACKOFF = 2000
const MAX_BACKOFF = 30000

/**
 * 节点实时状态（spec 0016）：为 ids 建立 SSE 订阅，控制面转发 agent 推送的实时状态，取不到的节点由控制面给出上报数据。
 * SSE 本身不可用或断开时退回 stats/ListNodeStatus 的上报数据，并按 2s → 30s 退避重连；页面隐藏时断开，回到页面时重连。
 */
export function useNodeStatus(ids: Ref<number[]>) {
  const status = shallowRef(new Map<number, NodeStatus>())
  const mode = ref<StatusMode>('connecting')
  let ctrl: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let backoff = MIN_BACKOFF
  let gen = 0

  function put(s: NodeStatus) {
    const m = new Map(status.value)
    m.set(s.NodeId, s)
    status.value = m
  }

  async function loadReported() {
    const my = gen
    try {
      const list = await statsApi.nodes()
      if (my === gen) status.value = new Map(list.map((s) => [s.NodeId, s])) // 期间已重连则丢弃，避免覆盖实时数据
    } catch {
      /* 保留已有数据 */
    }
  }

  function stop() {
    gen++
    ctrl?.abort()
    ctrl = null
    clearTimeout(timer)
  }

  function schedule(ms: number) {
    clearTimeout(timer)
    timer = setTimeout(connect, ms)
  }

  function connect() {
    stop()
    if (!ids.value.length || document.hidden) return
    const my = gen
    const c = new AbortController()
    ctrl = c
    if (mode.value !== 'live') mode.value = 'connecting'
    openStream('node-status', { ids: ids.value.join(',') }, {
      onOpen: () => {
        if (my !== gen) return
        mode.value = 'live'
        backoff = MIN_BACKOFF
      },
      onEvent: (event, data) => {
        if (my === gen && event === 'status') put(data as NodeStatus)
      },
    }, c.signal).then(
      () => {
        if (my === gen) schedule(1000) // 服务端到期结束（10 分钟），稍后重连
      },
      (e) => {
        if (my !== gen) return
        mode.value = 'report'
        loadReported()
        if (e?.code === 401) return
        schedule(backoff)
        backoff = Math.min(backoff * 2, MAX_BACKOFF)
      },
    )
  }

  /** 立即重连（手动刷新时调用） */
  function reconnect() {
    backoff = MIN_BACKOFF
    connect()
  }

  function onVisibility() {
    if (document.hidden) stop() // 没人看时不让 agent 高频推送
    else connect()
  }

  watch(ids, (n, o) => {
    if (n.join(',') !== o?.join(',')) connect()
  }, { immediate: true })
  document.addEventListener('visibilitychange', onVisibility)
  onBeforeUnmount(() => {
    document.removeEventListener('visibilitychange', onVisibility)
    stop()
  })

  return { status, mode, reconnect }
}
