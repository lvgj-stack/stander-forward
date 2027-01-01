<script setup lang="ts">
import { computed } from 'vue'
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { BarChart } from 'echarts/charts'
import { GridComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { useAppStore } from '@/stores/app'
import { chartColors } from '@/styles/theme'

use([BarChart, GridComponent, TooltipComponent, CanvasRenderer])

/** 每日计费流量柱状图；最后一根（今天）点成猫眼黄，历史日是墨色。传 format 时按它格式化数值（如字节），否则显示「数值 unit」 */
const props = defineProps<{ data: { date: string; value: number }[]; unit?: string; format?: (v: number) => string }>()
const app = useAppStore()

const option = computed(() => {
  const c = chartColors(app.dark)
  const { today: signal, past, axis, grid } = c
  const unit = props.unit ?? 'GB'
  const fmt = props.format ?? ((v: number) => `${v} ${unit}`)
  const last = props.data.length - 1
  return {
    grid: { left: 4, right: 8, top: 12, bottom: 4, containLabel: true },
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'shadow', shadowStyle: { color: c.hover } },
      backgroundColor: c.tipBg,
      borderColor: c.tipLine,
      textStyle: { color: c.tipText, fontSize: 12 },
      formatter: (ps: any[]) => {
        const p = ps[0]
        return `<div style="font-size:12px;opacity:.7">${p.axisValue}</div><div style="font-weight:600;margin-top:2px">${fmt(p.value)}</div>`
      },
    },
    xAxis: {
      type: 'category',
      data: props.data.map((d) => d.date),
      axisLine: { lineStyle: { color: grid } },
      axisTick: { show: false },
      axisLabel: { color: axis, fontSize: 11, hideOverlap: true },
    },
    yAxis: {
      type: 'value',
      min: 0,
      splitLine: { lineStyle: { color: grid } },
      axisLabel: { color: axis, fontSize: 11, formatter: (v: number) => fmt(v) },
    },
    series: [
      {
        type: 'bar',
        barWidth: '58%',
        data: props.data.map((d, i) => ({
          value: d.value,
          itemStyle: { color: i === last ? signal : past, borderRadius: [3, 3, 0, 0] },
        })),
        emphasis: { itemStyle: { color: signal } },
      },
    ],
  }
})
</script>

<template>
  <VChart class="chart" :option="option" autoresize />
</template>

<style scoped>
.chart { width: 100%; height: 264px; }
</style>
