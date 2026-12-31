import axios, { type AxiosRequestConfig } from 'axios'
import type { ApiResp } from './types'
import type { StanderAction, StanderGroup } from './actions.gen'
import { getToken, clearToken } from '@/utils/auth'

export class ApiError extends Error {
  code: number
  constructor(code: number, message: string) {
    super(message)
    this.code = code
  }
}

/** 后端地址：默认走同源 /api 代理；设置 VITE_API_BASE_URL 后可直接跨域访问控制面（需设置控制面的 CORS_ORIGINS） */
export const API_BASE = (import.meta.env.VITE_API_BASE_URL || '/api').replace(/\/+$/, '')

export const instance = axios.create({ baseURL: API_BASE, timeout: 30000 })

instance.interceptors.request.use((cfg) => {
  const token = getToken()
  if (token) cfg.headers.Authorization = `Bearer ${token}`
  return cfg
})

let onUnauthorized: (() => void) | null = null
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}
/** 登录失效：清掉令牌并跳登录页（fetch 发起的请求也走这里，见 stream.ts） */
export function handleUnauthorized() {
  clearToken()
  onUnauthorized?.()
}

async function request<T>(cfg: AxiosRequestConfig): Promise<T> {
  let res
  try {
    res = await instance.request<ApiResp<T>>(cfg)
  } catch (e: any) {
    const status = e?.response?.status
    if (status === 401) {
      handleUnauthorized()
      throw new ApiError(401, '登录已失效，请重新登录')
    }
    throw new ApiError(status || -1, e?.response?.data?.message || e?.message || '网络异常')
  }
  const body = res.data
  if (body && typeof body === 'object' && 'code' in body) {
    if (body.code === 0) return body.data
    if (body.code === 401 || body.code === 10002) handleUnauthorized()
    throw new ApiError(body.code, body.message || '请求失败')
  }
  return body as unknown as T
}

export const http = {
  get: <T>(url: string, params?: Record<string, unknown>) => request<T>({ url, method: 'GET', params }),
  post: <T>(url: string, data?: unknown) => request<T>({ url, method: 'POST', data }),
  patch: <T>(url: string, data?: unknown) => request<T>({ url, method: 'PATCH', data }),
  delete: <T>(url: string) => request<T>({ url, method: 'DELETE' }),
  /** stander 风格接口：POST /stander/{group}?Action=xxx；group / action 必须在 spec 中（actions.gen.ts） */
  action: <T = unknown, G extends StanderGroup = StanderGroup>(group: G, action: StanderAction<G>, data: unknown = {}, timeout?: number) =>
    request<T>({ url: `/stander/${group}`, method: 'POST', params: { Action: action }, data, timeout }),
}
