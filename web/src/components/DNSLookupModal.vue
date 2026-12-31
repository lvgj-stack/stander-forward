<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { NButton, NIcon, NInput, NModal, NSpin } from 'naive-ui'
import { Search } from '@vicons/tabler'
import { domainApi } from '@/api'
import type { Domain, DNSLookup } from '@/api/types'
import CopyText from './CopyText.vue'

const props = defineProps<{ domain: Domain; host: string }>()
const emit = defineEmits<{ close: [] }>()
const host = ref(props.host)
const loading = ref(false)
const result = ref<DNSLookup | null>(null)
const error = ref('')

async function query() {
  if (loading.value || !host.value.trim()) return
  loading.value = true
  error.value = ''
  result.value = null
  try {
    result.value = await domainApi.resolve(props.domain.id, host.value.trim())
  } catch (e: any) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(query)
</script>

<template>
  <NModal show preset="card" title="DNS 查询" style="width: 610px; max-width: 94vw" @update:show="emit('close')">
    <div class="query">
      <NInput v-model:value="host" aria-label="主机记录" placeholder="@ 或相对主机名" :disabled="loading" @keyup.enter="query" />
      <NButton type="primary" :loading="loading" :disabled="!host.trim()" @click="query">
        <template #icon><NIcon :component="Search" /></template>查询
      </NButton>
    </div>
    <div class="help">@ 表示 {{ domain.name }}，填写 www 可查询 www.{{ domain.name }}</div>
    <div v-if="loading" class="pending"><NSpin size="small" />控制面查询中</div>
    <div v-else-if="error" role="alert">{{ error }}</div>
    <template v-else-if="result">
      <div class="target">
        <CopyText :text="result.Name" />
        <span class="muted">控制面解析结果</span>
      </div>
      <dl>
        <div v-for="answer in result.Results" :key="answer.type" class="answer">
          <dt class="mono">{{ answer.type }}<small v-if="answer.type === 'CNAME'">最终指向</small></dt>
          <dd>
            <CopyText v-for="(value, index) in answer.values" :key="index" :text="value" />
            <span v-if="answer.error" role="alert">{{ answer.error }}</span>
            <span v-else-if="!answer.values.length" class="muted">未查到</span>
          </dd>
        </div>
      </dl>
    </template>
  </NModal>
</template>

<style scoped>
.query, .pending, .target { display: flex; align-items: center; gap: 10px; }
.help { color: var(--text-2); font-size: 12px; margin: 8px 0 20px; overflow-wrap: anywhere; }
.pending { justify-content: center; color: var(--text-2); padding: 42px 0; }
.target { justify-content: space-between; flex-wrap: wrap; font-size: 12px; margin-bottom: 10px; }
dl { margin: 0; }
.answer { display: grid; grid-template-columns: 86px minmax(0, 1fr); padding: 11px 0; border-top: 1px solid var(--line); }
dt { font-weight: 600; color: var(--line-tls); }
small { display: block; font: 11px var(--font-ui); color: var(--text-3); }
dd { margin: 0; display: grid; gap: 6px; grid-template-columns: minmax(0, 1fr); font-size: 13px; }
dd :deep(.txt) { white-space: pre-wrap; overflow-wrap: anywhere; }
[role="alert"] { color: var(--alert); }
</style>
