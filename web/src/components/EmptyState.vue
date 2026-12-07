<script setup lang="ts">
import type { Component } from 'vue'
import { NIcon } from 'naive-ui'
defineProps<{ icon: Component; title: string; desc?: string }>()
</script>
<template>
  <div class="empty">
    <div class="ic"><NIcon :component="icon" :size="26" /></div>
    <div class="t">{{ title }}</div>
    <div v-if="desc" class="d">{{ desc }}</div>
    <div class="actions"><slot /></div>
  </div>
</template>
<style scoped>
.empty { display: flex; flex-direction: column; align-items: center; padding: 48px 16px; text-align: center; }
.ic { width: 58px; height: 58px; border-radius: 50%; display: grid; place-items: center; color: var(--signal-text); border: 2px dashed color-mix(in srgb, var(--signal) 55%, transparent); margin-bottom: 14px; }
.t { font-weight: 600; font-size: 15px; }
.d { color: var(--text-3); font-size: 13px; margin-top: 4px; max-width: 360px; }
.actions { margin-top: 16px; }
</style>
