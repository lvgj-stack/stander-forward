<script setup lang="ts">
import { NButton } from 'naive-ui'
</script>
<template>
  <div class="nf">
    <div class="code grad-text">404</div>
    <p class="muted">页面不存在或已被移除</p>
    <RouterLink to="/"><NButton type="primary">返回控制台</NButton></RouterLink>
  </div>
</template>
<style scoped>
.nf { height: 100vh; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; }
.code { font-size: 96px; font-weight: 800; letter-spacing: -0.04em; }
</style>
