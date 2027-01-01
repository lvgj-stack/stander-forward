<script setup lang="ts">
import { NButton } from 'naive-ui'
import CowCat from '@/components/CowCat.vue'
</script>
<template>
  <div class="nf">
    <div class="peek"><CowCat mood="alert" paws /></div>
    <div class="code num">404</div>
    <p class="muted">这一站不存在，可能已被移除或地址有误</p>
    <RouterLink to="/"><NButton type="primary">返回控制台</NButton></RouterLink>
  </div>
</template>
<style scoped>
.nf { height: 100vh; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; }
/* 爪子扒在数字上沿 */
.peek { position: relative; width: 120px; margin-bottom: -34px; }
.code { font-size: 96px; line-height: 1; font-weight: 700; color: var(--text-1); }
</style>
