<script setup lang="ts">
import type { Component } from 'vue'
import { NIcon, NSkeleton } from 'naive-ui'

defineProps<{
  label: string
  value: string | number
  sub?: string
  icon: Component
  tone?: 'indigo' | 'cyan' | 'violet' | 'emerald' | 'amber'
  loading?: boolean
}>()
</script>

<template>
  <div class="stat panel" :class="tone || 'indigo'">
    <div class="icon"><NIcon :component="icon" :size="20" /></div>
    <div class="body">
      <div class="label">{{ label }}</div>
      <NSkeleton v-if="loading" text style="width: 60%; height: 28px; margin-top: 4px" />
      <div v-else class="value">{{ value }}</div>
      <div v-if="sub" class="sub">{{ sub }}</div>
    </div>
  </div>
</template>

<style scoped>
.stat { position: relative; overflow: hidden; display: flex; gap: 14px; padding: 18px 20px; }
.stat::after { content: ''; position: absolute; right: -40px; top: -40px; width: 120px; height: 120px; border-radius: 50%; background: var(--tone); opacity: 0.08; }
.icon { width: 40px; height: 40px; border-radius: 12px; display: grid; place-items: center; color: var(--tone); background: color-mix(in srgb, var(--tone) 14%, transparent); flex-shrink: 0; }
.label { font-size: 13px; color: var(--text-3); }
.value { font-size: 26px; font-weight: 700; letter-spacing: -0.02em; margin-top: 2px; font-variant-numeric: tabular-nums; }
.sub { font-size: 12px; color: var(--text-3); margin-top: 2px; }
.indigo { --tone: #6366f1; }
.cyan { --tone: #06b6d4; }
.violet { --tone: #a855f7; }
.emerald { --tone: #10b981; }
.amber { --tone: #f59e0b; }
</style>
