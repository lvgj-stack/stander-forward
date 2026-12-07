<script setup lang="ts">
import { NButton } from 'naive-ui'
</script>
<template>
  <div class="nf">
    <div class="code num">404</div>
    <p class="muted">这一站不存在，可能已被移除或地址有误</p>
    <RouterLink to="/"><NButton type="primary">返回控制台</NButton></RouterLink>
  </div>
</template>
<style scoped>
.nf { height: 100vh; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; }
.code { font-size: 96px; font-weight: 700; color: var(--signal-text); }
</style>
