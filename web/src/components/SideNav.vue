<script setup lang="ts">
import { computed, type Component } from 'vue'
import { useRoute, RouterLink } from 'vue-router'
import { NIcon, NTooltip } from 'naive-ui'
import { menuRoutes } from '@/router'
import { useUserStore } from '@/stores/user'
import { iconOf } from '@/components/AppIcon'

/** 墨黑侧栏上的菜单：当前页用猫眼黄点亮 */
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
  <nav class="menu" :class="{ collapsed }" aria-label="主导航">
    <div v-for="g in groups" :key="g.label" class="grp">
      <div class="grp-label">{{ g.label }}</div>
      <NTooltip v-for="it in g.items" :key="it.name" placement="right" :disabled="!collapsed">
        <template #trigger>
          <RouterLink
            :to="{ name: it.name }"
            class="item"
            :class="{ active: route.name === it.name }"
            :aria-current="route.name === it.name ? 'page' : undefined"
            @click="emit('navigate')"
          >
            <NIcon :component="it.icon" :size="18" />
            <span class="lbl">{{ it.title }}</span>
          </RouterLink>
        </template>
        {{ it.title }}
      </NTooltip>
    </div>
  </nav>
</template>

<style scoped>
.menu { padding: 4px 12px 16px; }
.grp + .grp { margin-top: 6px; }
.grp-label { font-size: 12px; color: var(--side-muted); padding: 10px 0 4px 12px; height: 30px; }
.collapsed .grp-label { visibility: hidden; height: 12px; padding: 0; }

.item { display: flex; align-items: center; gap: 12px; height: 40px; margin-bottom: 2px; padding: 0 12px; border-radius: 12px; color: var(--side-text); text-decoration: none; font-size: 14px; transition: color 0.15s, background 0.15s; }
.item:hover { color: var(--milk); background: var(--side-hover); }
.item:focus-visible { outline-color: var(--signal); }
.item.active { color: var(--ink); background: var(--signal); font-weight: 700; }
.collapsed .item { justify-content: center; padding: 0; }
.lbl { white-space: nowrap; overflow: hidden; }
.collapsed .lbl { display: none; }
</style>
