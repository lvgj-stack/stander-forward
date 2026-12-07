import { reactive, ref, shallowRef } from 'vue'
import { useMessage } from 'naive-ui'
import type { PageData } from '@/api/types'

/** 通用分页表格：fetcher 接收 (pageNo, pageSize) 返回 {pageData,total} */
export function useTable<T>(fetcher: (pageNo: number, pageSize: number) => Promise<PageData<T>>, defaultSize = 10) {
  const message = useMessage()
  const rows = shallowRef<T[]>([])
  const loading = ref(false)
  const pagination = reactive({
    page: 1,
    pageSize: defaultSize,
    itemCount: 0,
    showSizePicker: true,
    pageSizes: [10, 20, 50, 100],
    prefix: ({ itemCount }: { itemCount?: number }) => `共 ${itemCount ?? 0} 条`,
    onChange: (p: number) => {
      pagination.page = p
      load()
    },
    onUpdatePageSize: (s: number) => {
      pagination.pageSize = s
      pagination.page = 1
      load()
    },
  })

  // 只采用最后一次加载的结果：条件连续变化时，先发出的慢请求不会覆盖后发出的
  let seq = 0
  async function load() {
    const my = ++seq
    loading.value = true
    try {
      const res = await fetcher(pagination.page, pagination.pageSize)
      if (my !== seq) return
      rows.value = res?.pageData ?? []
      pagination.itemCount = Number(res?.total ?? rows.value.length)
    } catch (e: any) {
      if (my === seq) message.error(e.message || '加载失败')
    } finally {
      if (my === seq) loading.value = false
    }
  }

  function search() {
    pagination.page = 1
    return load()
  }

  return { rows, loading, pagination, load, search }
}
