import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import 'dayjs/locale/zh-cn'
dayjs.extend(relativeTime)
dayjs.locale('zh-cn')

export function formatBytes(bytes?: number | null, digits = 2): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  return `${(bytes / 1024 ** i).toFixed(i === 0 ? 0 : digits)} ${units[i]}`
}

/** 速率（B/s）：0 显示为 0 B/s */
export function formatRate(bytesPerSec?: number | null): string {
  return `${formatBytes(bytesPerSec, 1)}/s`
}

/** 时长（秒）：如 3天4时、5时12分、8分 */
export function formatDuration(sec?: number | null): string {
  if (!sec || sec <= 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d) return `${d}天${h}时`
  if (h) return `${h}时${m}分`
  return `${Math.max(m, 1)}分`
}

/** 建连失败率（%）：conns 已包含失败的连接（UDP 会话失败另计，故取较大者），无连接时返回 null */
export function failRate(fails: number, conns: number): number | null {
  const attempts = Math.max(conns, fails)
  return attempts > 0 ? (fails / attempts) * 100 : null
}

export function formatTime(t?: string | null, fmt = 'YYYY-MM-DD HH:mm'): string {
  if (!t || t.startsWith('0001-')) return '—'
  return dayjs(t).format(fmt)
}

export function fromNow(t?: string | null): string {
  if (!t || t.startsWith('0001-')) return '—'
  return dayjs(t).fromNow()
}

export function isValidTime(t?: string | null) {
  return !!t && !t.startsWith('0001-')
}

export const PERIOD_LABEL: Record<number, string> = { 0: '月付', 1: '季付', 2: '半年付', 3: '年付' }

/** 套餐状态的展示（spec 0013）；active / none 不单独展示 */
export const PLAN_STATUS_TAG: Record<string, { label: string; type: 'warning' | 'error' }> = {
  exceeded: { label: '流量用尽', type: 'warning' },
  expired: { label: '已过期', type: 'error' },
}

export function nodeAddress(n?: { ipv4?: string; ipv6?: string; ip?: string; managerIp?: string } | null) {
  if (!n) return ''
  return n.ipv4 || n.ip || n.ipv6 || n.managerIp || ''
}

export function pingLevel(ms?: number) {
  if (ms === undefined || ms === null) return 'default'
  if (ms < 60) return 'success'
  if (ms < 150) return 'warning'
  return 'error'
}

export async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  }
}
