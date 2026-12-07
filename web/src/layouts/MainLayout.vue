<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import {
  NLayout, NLayoutSider, NLayoutHeader, NLayoutContent, NMenu, NButton, NIcon, NDropdown, NAvatar,
  NTooltip, NDrawer, NDrawerContent, NTag, useMessage, type MenuOption,
} from 'naive-ui'
import {
  Sun, Moon, LayoutSidebarLeftCollapse, LayoutSidebarLeftExpand, Logout, Settings, Menu2, SwitchHorizontal, ChevronDown,
} from '@vicons/tabler'
import { menuRoutes } from '@/router'
import { useAppStore } from '@/stores/app'
import { useUserStore } from '@/stores/user'
import { renderIcon } from '@/components/AppIcon'

const app = useAppStore()
const user = useUserStore()
const route = useRoute()
const router = useRouter()
const message = useMessage()
const mobileOpen = ref(false)

const menuOptions = computed<MenuOption[]>(() => {
  const groups = new Map<string, MenuOption[]>()
  for (const r of menuRoutes) {
    if (r.meta?.hidden) continue
    if (r.meta?.admin && !user.isAdmin) continue
    const g = r.meta?.group || '其他'
    if (!groups.has(g)) groups.set(g, [])
    groups.get(g)!.push({
      key: r.name as string,
      icon: renderIcon(r.meta?.icon || 'dashboard', 18),
      label: () => h(RouterLink, { to: { name: r.name as string } }, { default: () => r.meta?.title }),
    })
  }
  return [...groups.entries()].map(([g, children]) => ({ type: 'group', key: `g-${g}`, label: g, children }))
})

const activeKey = computed(() => route.name as string)
const title = computed(() => route.meta.title || '')

const roleOptions = computed(() =>
  (user.detail?.roles || []).filter((r) => r.enable).map((r) => ({
    key: r.code,
    label: r.name,
    disabled: r.code === user.detail?.currentRole?.code,
  })),
)

const userMenu = [
  { key: 'profile', label: '个人设置', icon: renderIcon(Settings) },
  { type: 'divider', key: 'd1' },
  { key: 'logout', label: '退出登录', icon: renderIcon(Logout) },
]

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
      bordered
      collapse-mode="width"
      :collapsed-width="72"
      :width="236"
      :collapsed="app.collapsed"
      :native-scrollbar="false"
    >
      <div class="brand" :class="{ collapsed: app.collapsed }">
        <img src="/logo.svg" alt="" />
        <div v-if="!app.collapsed" class="brand-text">
          <strong>Stander</strong>
          <span>Forward Console</span>
        </div>
      </div>
      <NMenu
        :value="activeKey"
        :options="menuOptions"
        :collapsed="app.collapsed"
        :collapsed-width="72"
        :collapsed-icon-size="20"
        :indent="18"
      />
      <div v-if="!app.collapsed" class="sider-foot">
        <div class="role-chip">
          <span class="status-dot on" />
          {{ user.detail?.currentRole?.name || '未分配角色' }}
        </div>
      </div>
    </NLayoutSider>

    <NDrawer v-model:show="mobileOpen" placement="left" :width="248">
      <NDrawerContent body-content-style="padding: 0">
        <div class="brand">
          <img src="/logo.svg" alt="" />
          <div class="brand-text"><strong>Stander</strong><span>Forward Console</span></div>
        </div>
        <NMenu :value="activeKey" :options="menuOptions" @update:value="mobileOpen = false" />
      </NDrawerContent>
    </NDrawer>

    <NLayout class="main" :native-scrollbar="false">
      <NLayoutHeader class="header">
        <NButton quaternary circle class="hide-mobile" @click="app.collapsed = !app.collapsed">
          <template #icon>
            <NIcon :component="app.collapsed ? LayoutSidebarLeftExpand : LayoutSidebarLeftCollapse" />
          </template>
        </NButton>
        <NButton quaternary circle class="show-mobile" @click="mobileOpen = true">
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
        <NTag v-else-if="user.detail?.currentRole" size="small" :bordered="false" type="primary" class="hide-mobile">
          {{ user.detail?.currentRole?.name }}
        </NTag>

        <NTooltip>
          <template #trigger>
            <NButton quaternary circle @click="app.dark = !app.dark">
              <template #icon><NIcon :component="app.dark ? Sun : Moon" /></template>
            </NButton>
          </template>
          {{ app.dark ? '切换到浅色' : '切换到深色' }}
        </NTooltip>

        <NDropdown :options="userMenu" trigger="click" @select="onUserMenu">
          <div class="user-btn">
            <NAvatar round :size="30" class="avatar">{{ avatarText }}</NAvatar>
            <span class="hide-mobile">{{ user.displayName }}</span>
            <NIcon :component="ChevronDown" class="hide-mobile muted" />
          </div>
        </NDropdown>
      </NLayoutHeader>

      <NLayoutContent class="content">
        <RouterView v-slot="{ Component }">
          <Transition name="fade-slide" mode="out-in">
            <component :is="Component" :key="route.fullPath" />
          </Transition>
        </RouterView>
      </NLayoutContent>
    </NLayout>
  </NLayout>
</template>

<style scoped>
.shell { height: 100vh; }
.brand { display: flex; align-items: center; gap: 10px; height: 64px; padding: 0 20px; }
.brand.collapsed { justify-content: center; padding: 0; }
.brand img { width: 32px; height: 32px; border-radius: 9px; box-shadow: 0 6px 16px -6px rgba(99, 102, 241, 0.6); }
.brand-text { display: flex; flex-direction: column; line-height: 1.15; }
.brand-text strong { font-size: 16px; letter-spacing: 0.01em; }
.brand-text span { font-size: 11px; color: var(--text-3); letter-spacing: 0.06em; text-transform: uppercase; }
.sider :deep(.n-layout-sider-scroll-container) { display: flex; flex-direction: column; }
.sider-foot { margin-top: auto; padding: 16px; }
.role-chip { font-size: 12px; color: var(--text-2); background: var(--surface-2); border: 1px solid var(--line); border-radius: 10px; padding: 8px 12px; }
.header { position: sticky; top: 0; z-index: 10; height: 60px; display: flex; align-items: center; gap: 8px; padding: 0 20px; backdrop-filter: saturate(180%) blur(12px); border-bottom: 1px solid var(--line); }
.crumb { font-weight: 600; font-size: 15px; margin-left: 4px; }
.spacer { flex: 1; }
.user-btn { display: flex; align-items: center; gap: 8px; cursor: pointer; padding: 4px 8px 4px 4px; border-radius: 999px; transition: background 0.2s; font-size: 13.5px; }
.user-btn:hover { background: var(--surface-2); }
.avatar { background: var(--grad); color: #fff; font-weight: 600; }
.content { min-height: calc(100vh - 60px); }
.show-mobile { display: none; }
@media (max-width: 768px) {
  .hide-mobile { display: none !important; }
  .show-mobile { display: inline-flex; }
  .header { padding: 0 12px; }
}
</style>

<style>
.fade-slide-enter-active, .fade-slide-leave-active { transition: opacity 0.18s ease, transform 0.18s ease; }
.fade-slide-enter-from { opacity: 0; transform: translateY(6px); }
.fade-slide-leave-to { opacity: 0; transform: translateY(-4px); }
</style>
