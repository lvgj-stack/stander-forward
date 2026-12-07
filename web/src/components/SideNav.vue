<script setup lang="ts">
import { computed, type Component } from 'vue'
import { useRoute, RouterLink } from 'vue-router'
import { NIcon, NTooltip } from 'naive-ui'
import { menuRoutes } from '@/router'
import { useUserStore } from '@/stores/user'
import { iconOf } from '@/components/AppIcon'

/** 侧栏菜单画成一条竖向线路：每个页面是一个站，当前页点亮 */
defineProps<{ collapsed?: boolean }>()
const emit = defineEmits<{ navigate: [] }>()

const user = useUserStore()
const route = useRoute()

const groups = computed(() => {
  const map = new Map<string, { name: string; title: string; icon: Component | undefined }[]>()
  for (const r of menuRoutes) {
    if (r.meta?.hidden) continue
    if (r.meta?.admin && !user.isAdmin) continue
    const g = r.meta?.group || '其他'
    if (!map.has(g)) map.set(g, [])
    map.get(g)!.push({ name: r.name as string, title: r.meta?.title || '', icon: iconOf(r.meta?.icon || 'dashboard') })
  }
  return [...map.entries()].map(([label, items]) => ({ label, items }))
})
</script>

<template>
  <nav class="line" :class="{ collapsed }" aria-label="主导航">
    <div v-for="g in groups" :key="g.label" class="grp">
      <div class="grp-label">{{ g.label }}</div>
      <NTooltip v-for="it in g.items" :key="it.name" placement="right" :disabled="!collapsed">
        <template #trigger>
          <RouterLink
            :to="{ name: it.name }"
            class="stop"
            :class="{ active: route.name === it.name }"
            :aria-current="route.name === it.name ? 'page' : undefined"
            @click="emit('navigate')"
          >
            <span class="station"><NIcon :component="it.icon" :size="16" /></span>
            <span class="lbl">{{ it.title }}</span>
          </RouterLink>
        </template>
        {{ it.title }}
      </NTooltip>
    </div>
  </nav>
</template>

<style scoped>
.line { position: relative; padding: 8px 12px 16px; }
/* 贯穿所有站点的轨道 */
.line::before { content: ''; position: absolute; left: 31px; top: 59px; bottom: 37px; width: 2px; border-radius: 2px; background: var(--line); }
.line.collapsed::before { left: 35px; top: 43px; }
.grp + .grp { margin-top: 6px; }
.grp-label { font-size: 12px; color: var(--text-3); padding: 10px 0 4px 48px; height: 30px; }
.collapsed .grp-label { visibility: hidden; height: 14px; padding: 0; }

.stop { position: relative; display: flex; align-items: center; gap: 14px; height: 42px; padding: 0 8px; border-radius: 10px; color: var(--text-2); text-decoration: none; font-size: 14px; transition: color 0.15s, background 0.15s; }
.collapsed .stop { padding: 0 12px; }
.stop:hover { color: var(--text-1); background: var(--surface-2); }
.station { position: relative; z-index: 1; flex-shrink: 0; width: 24px; height: 24px; border-radius: 50%; display: grid; place-items: center; background: var(--surface); border: 2px solid var(--line); color: var(--text-3); transition: border-color 0.2s, color 0.2s, box-shadow 0.2s; }
.stop:hover .station { border-color: var(--text-3); color: var(--text-2); }
.stop.active { color: var(--text-1); font-weight: 650; }
.stop.active .station { border-color: var(--signal); background: var(--signal); color: #1a1203; box-shadow: 0 0 0 4px var(--signal-soft), 0 0 18px -2px var(--signal); }
.lbl { white-space: nowrap; overflow: hidden; }
.collapsed .lbl { display: none; }
</style>
