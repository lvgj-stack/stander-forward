<script setup lang="ts">
import type { Component } from 'vue'
import { NIcon } from 'naive-ui'
import CowCat from '@/components/CowCat.vue'
defineProps<{ icon: Component; title: string; desc?: string }>()
</script>
<template>
  <div class="empty">
    <div class="nap">
      <svg class="spot" viewBox="0 0 132 92" aria-hidden="true">
        <path d="M20 58C8 38 26 12 50 17c15 3 22-12 43-9 24 4 37 24 29 43-6 15-21 10-31 23-12 16-38 17-48 5-8-10-17-10-23-21Z" />
      </svg>
      <CowCat mood="sleep" />
    </div>
    <div class="t"><NIcon :component="icon" />{{ title }}</div>
    <div v-if="desc" class="d">{{ desc }}</div>
    <div class="actions"><slot /></div>
  </div>
</template>
<style scoped>
.empty { display: flex; flex-direction: column; align-items: center; padding: 40px 16px; text-align: center; }
/* 没东西的时候，猫在一块奶牛斑上打盹 */
.nap { position: relative; display: grid; place-items: center; width: 132px; height: 92px; margin-bottom: 10px; }
.spot { position: absolute; inset: 0; fill: color-mix(in srgb, var(--text-1) 9%, transparent); }
.nap .cow-cat { position: relative; width: 88px; }
.t { display: flex; align-items: center; gap: 6px; font-weight: 600; font-size: 15px; }
.d { color: var(--text-3); font-size: 13px; margin-top: 4px; max-width: 360px; }
.actions { margin-top: 16px; }
</style>
