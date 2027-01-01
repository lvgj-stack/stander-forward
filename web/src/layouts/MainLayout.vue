<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NLayout, NLayoutSider, NLayoutHeader, NLayoutContent, NButton, NIcon, NDropdown, NTooltip, NDrawer, NDrawerContent, useMessage,
} from 'naive-ui'
import {
  Sun, Moon, LayoutSidebarLeftCollapse, LayoutSidebarLeftExpand, Logout, Settings, Menu2, SwitchHorizontal, ChevronDown,
} from '@vicons/tabler'
import { useAppStore } from '@/stores/app'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'
import { renderIcon } from '@/components/AppIcon'
import CowCat from '@/components/CowCat.vue'
import FloatingAssistant from '@/components/FloatingAssistant.vue'
import SideNav from '@/components/SideNav.vue'

const app = useAppStore()
const user = useUserStore()
const route = useRoute()
const router = useRouter()
const message = useMessage()
const mobileOpen = ref(false)
// Requests read localStorage. Drop the previous conversation if another tab signs in.
const sessionMatches = ref(getToken() === user.token)
function checkSession() {
  sessionMatches.value = getToken() === user.token
}
onMounted(() => window.addEventListener('storage', checkSession))
onBeforeUnmount(() => window.removeEventListener('storage', checkSession))

const title = computed(() => route.meta.title || '')
// 有助手时页面底部多留白，别让猫压住分页和按钮
const hasAssistant = computed(() => !!user.detail?.assistant && sessionMatches.value)

const roleOptions = computed(() =>
  (user.detail?.roles || []).filter((r) => r.enable).map((r) => ({
    key: r.code,
    label: r.name,
    disabled: r.code === user.detail?.currentRole?.code,
  })),
)

/** 版本（spec 0008）：侧栏底部与用户菜单都显示，覆盖收起侧栏和移动端 */
onMounted(() => app.loadVersion())
const versionText = computed(() => `控制面 ${app.controllerVersion || '…'} · 前端 ${app.webVersion}`)

const userMenu = computed(() => [
  { key: 'profile', label: '个人设置', icon: renderIcon(Settings) },
  { type: 'divider', key: 'd1' },
  { key: 'logout', label: '退出登录', icon: renderIcon(Logout) },
  { type: 'divider', key: 'd2' },
  { key: 'version', label: versionText.value, disabled: true },
])

async function onUserMenu(key: string) {
  if (key === 'profile') router.push({ name: 'profile' })
  if (key === 'logout') {
    await user.logout()
    router.replace({ name: 'login' })
  }
}

async function onSwitchRole(code: string) {
  try {
    await user.switchRole(code)
    message.success(`已切换为「${user.detail?.currentRole?.name}」`)
    router.replace({ name: 'dashboard', query: { t: Date.now() } })
  } catch (e: any) {
    message.error(e.message)
  }
}

const avatarText = computed(() => (user.displayName || 'U').slice(0, 1).toUpperCase())
</script>

<template>
  <NLayout has-sider class="shell" position="absolute">
    <NLayoutSider
      class="sider hide-mobile"
      collapse-mode="width"
      :collapsed-width="72"
      :width="228"
      :collapsed="app.collapsed"
      :native-scrollbar="false"
      content-style="min-height: 100%; display: flex; flex-direction: column"
    >
      <div class="brand" :class="{ collapsed: app.collapsed }">
        <CowCat class="brand-cat" />
        <div v-if="!app.collapsed" class="brand-text">
          <strong>Stander</strong>
          <span>转发控制台</span>
        </div>
      </div>
      <SideNav :collapsed="app.collapsed" />
      <div v-if="!app.collapsed" class="sider-foot">
        <span class="status-dot on" />
        {{ user.detail?.currentRole?.name || '未分配角色' }}
        <div class="version mono">控制面 {{ app.controllerVersion || '…' }}</div>
        <div class="version mono">前端 {{ app.webVersion }}</div>
      </div>
    </NLayoutSider>

    <NDrawer v-model:show="mobileOpen" placement="left" :width="248" class="side-drawer">
      <NDrawerContent body-content-style="padding: 0">
        <div class="brand">
          <CowCat class="brand-cat" />
          <div class="brand-text"><strong>Stander</strong><span>转发控制台</span></div>
        </div>
        <SideNav @navigate="mobileOpen = false" />
      </NDrawerContent>
    </NDrawer>

    <NLayout class="main" :native-scrollbar="false">
      <NLayoutHeader class="header">
        <NTooltip>
          <template #trigger>
            <NButton quaternary circle class="hide-mobile" :aria-label="app.collapsed ? '展开侧栏' : '收起侧栏'" @click="app.collapsed = !app.collapsed">
              <template #icon>
                <NIcon :component="app.collapsed ? LayoutSidebarLeftExpand : LayoutSidebarLeftCollapse" />
              </template>
            </NButton>
          </template>
          {{ app.collapsed ? '展开侧栏' : '收起侧栏' }}
        </NTooltip>
        <NButton quaternary circle class="show-mobile" aria-label="打开菜单" @click="mobileOpen = true">
          <template #icon><NIcon :component="Menu2" /></template>
        </NButton>
        <div class="crumb">{{ title }}</div>
        <div class="spacer" />

        <NDropdown v-if="roleOptions.length > 1" :options="roleOptions" trigger="click" @select="onSwitchRole">
          <NButton quaternary size="small" class="hide-mobile">
            <template #icon><NIcon :component="SwitchHorizontal" /></template>
            {{ user.detail?.currentRole?.name }}
          </NButton>
        </NDropdown>
        <span v-else-if="user.detail?.currentRole" class="role hide-mobile">{{ user.detail?.currentRole?.name }}</span>

        <NTooltip>
          <template #trigger>
            <NButton quaternary circle :aria-label="app.dark ? '切换到浅色' : '切换到深色'" @click="app.dark = !app.dark">
              <template #icon><NIcon :component="app.dark ? Sun : Moon" /></template>
            </NButton>
          </template>
          {{ app.dark ? '切换到浅色' : '切换到深色' }}
        </NTooltip>

        <NDropdown :options="userMenu" trigger="click" @select="onUserMenu">
          <button type="button" class="user-btn">
            <span class="avatar">{{ avatarText }}</span>
            <span class="hide-mobile">{{ user.displayName }}</span>
            <NIcon :component="ChevronDown" class="hide-mobile muted" />
          </button>
        </NDropdown>
      </NLayoutHeader>

      <NLayoutContent class="content" :class="{ 'has-assistant': hasAssistant }">
        <RouterView v-slot="{ Component }">
          <Transition name="fade" mode="out-in">
            <component :is="Component" :key="route.fullPath" />
          </Transition>
        </RouterView>
      </NLayoutContent>
    </NLayout>
  </NLayout>
  <FloatingAssistant
    v-if="user.detail?.assistant && sessionMatches"
    :key="JSON.stringify([user.detail.id, user.detail.currentRole?.code])"
    v-show="!route.query.assistant && !mobileOpen"
  />
</template>

<style scoped>
.shell { height: 100vh; background: var(--bg); }
.sider { position: relative; --cat-edge: #807d89; color: var(--side-text); }
.sider :deep(.n-scrollbar) { z-index: 1; }
.brand { position: relative; z-index: 1; display: flex; align-items: center; gap: 12px; height: 72px; padding: 0 18px; }
.brand.collapsed { justify-content: center; padding: 0; }
.brand .brand-cat { width: 42px; flex: none; }
.brand-text { display: flex; flex-direction: column; line-height: 1.2; }
.brand-text strong { font-family: var(--font-display); font-size: 16px; font-weight: 700; letter-spacing: -0.01em; color: var(--milk); }
.brand-text span { font-size: 12px; color: var(--side-muted); }
.sider-foot { margin-top: auto; padding: 16px 20px 20px; font-size: 12.5px; border-top: 1px solid var(--side-line); }
.sider-foot .version { margin-top: 4px; font-size: 11.5px; color: var(--side-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
/* 侧栏底部的两块奶牛斑 */
.sider::after {
  content: ''; position: absolute; left: 0; bottom: 0; width: 100%; height: 190px; pointer-events: none; opacity: 0.09;
  background: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 228 190' fill='%23fffdf8'%3E%3Cpath d='M0 40c34-14 70 4 74 34 3 22-17 32-9 54 6 17 27 20 22 40-2 10-9 17-17 22H0Z'/%3E%3Cpath d='M138 112c24-19 66-10 72 17 5 22-21 24-33 39-13 16-43 17-51-4-6-19-1-40 12-52Z'/%3E%3C/svg%3E") left bottom / 228px 190px no-repeat;
}
.header { position: sticky; top: 0; z-index: 10; height: 60px; display: flex; align-items: center; gap: 8px; padding: 0 20px; background: color-mix(in srgb, var(--bg) 82%, transparent); backdrop-filter: saturate(160%) blur(14px); border-bottom: 1px solid var(--line); }
.crumb { font-weight: 650; font-size: 15px; margin-left: 4px; }
.spacer { flex: 1; }
.role { font-size: 12.5px; color: var(--text-2); padding: 0 8px; }
.user-btn { display: flex; align-items: center; gap: 8px; cursor: pointer; padding: 4px 10px 4px 4px; border-radius: 999px; border: none; background: transparent; color: var(--text-1); font: inherit; font-size: 13.5px; transition: background 0.2s; }
.user-btn:hover { background: var(--surface-2); }
.avatar { width: 30px; height: 30px; border-radius: 50%; display: grid; place-items: center; font-family: var(--font-display); font-size: 13px; font-weight: 700; background: var(--text-1); color: var(--surface); box-shadow: 0 0 0 2px var(--signal); }
.content { min-height: calc(100vh - 60px); }
.show-mobile { display: none; }
@media (max-width: 768px) {
  .hide-mobile { display: none !important; }
  .show-mobile { display: inline-flex; }
  .header { padding: 0 12px; }
}
</style>

<style>
.fade-enter-active, .fade-leave-active { transition: opacity 0.16s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
/* 移动端菜单抽屉与侧栏同色 */
.side-drawer.n-drawer { background: var(--side-bg); color: var(--side-text); --cat-edge: #807d89; }
</style>
