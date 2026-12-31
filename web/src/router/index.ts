import { createRouter, createWebHashHistory, type RouteRecordRaw } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'

declare module 'vue-router' {
  interface RouteMeta {
    title?: string
    icon?: string
    admin?: boolean
    public?: boolean
    hidden?: boolean
    group?: string
  }
}

export const menuRoutes: RouteRecordRaw[] = [
  { path: '/dashboard', name: 'dashboard', component: () => import('@/views/Dashboard.vue'), meta: { title: '概览', icon: 'dashboard', group: '总览' } },
  { path: '/traffic', name: 'traffic', component: () => import('@/views/Traffic.vue'), meta: { title: '流量统计', icon: 'chart', group: '总览' } },
  { path: '/rules', name: 'rules', component: () => import('@/views/Rules.vue'), meta: { title: '转发规则', icon: 'route', group: '转发' } },
  { path: '/nodes', name: 'nodes', component: () => import('@/views/Nodes.vue'), meta: { title: '节点', icon: 'server', group: '转发' } },
  { path: '/domains', name: 'domains', component: () => import('@/views/Domains.vue'), meta: { title: '域名管理', icon: 'world', admin: true, group: '转发' } },
  { path: '/nginx', name: 'nginx', component: () => import('@/views/Nginx.vue'), meta: { title: 'Nginx 配置', icon: 'file-code', admin: true, group: '转发' } },
  { path: '/chains', name: 'chains', component: () => import('@/views/Chains.vue'), meta: { title: '隧道', icon: 'link', group: '转发' } },
  { path: '/chain-groups', name: 'chain-groups', component: () => import('@/views/ChainGroups.vue'), meta: { title: '隧道组', icon: 'stack', group: '转发' } },
  { path: '/users', name: 'users', component: () => import('@/views/Users.vue'), meta: { title: '用户与套餐', icon: 'users', admin: true, group: '系统' } },
  { path: '/profile', name: 'profile', component: () => import('@/views/Profile.vue'), meta: { title: '个人设置', icon: 'settings', group: '系统' } },
]

const routes: RouteRecordRaw[] = [
  { path: '/login', name: 'login', component: () => import('@/views/Login.vue'), meta: { public: true, title: '登录' } },
  {
    path: '/',
    component: () => import('@/layouts/MainLayout.vue'),
    redirect: '/dashboard',
    children: menuRoutes,
  },
  { path: '/:pathMatch(.*)*', name: 'notfound', component: () => import('@/views/NotFound.vue'), meta: { public: true, title: '404' } },
]

const router = createRouter({ history: createWebHashHistory(), routes })

router.beforeEach(async (to) => {
  if (to.meta.public) return true
  if (!getToken()) return { name: 'login', query: { redirect: to.fullPath } }
  const user = useUserStore()
  if (!user.detail) {
    try {
      await user.fetchDetail()
    } catch {
      user.reset()
      return { name: 'login', query: { redirect: to.fullPath } }
    }
  }
  if (to.meta.admin && !user.isAdmin) return { name: 'dashboard' }
  return true
})

router.afterEach((to) => {
  document.title = to.meta.title ? `${to.meta.title} · Stander` : 'Stander · 转发控制台'
})

export default router
