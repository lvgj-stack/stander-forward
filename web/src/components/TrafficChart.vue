<script setup lang="ts">
import { computed } from 'vue'
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { BarChart } from 'echarts/charts'
import { GridComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { useAppStore } from '@/stores/app'

use([BarChart, GridComponent, TooltipComponent, CanvasRenderer])

/** 每日计费流量柱状图；最后一根（今天）用钠灯色点亮，历史日为冷色。传 format 时按它格式化数值（如字节），否则显示「数值 unit」 */
const props = defineProps<{ data: { date: string; value: number }[]; unit?: string; format?: (v: number) => string }>()
const app = useAppStore()

const option = computed(() => {
  const dark = app.dark
  const signal = dark ? '#FFB43C' : '#E8970F'
  const past = dark ? 'rgba(143,168,255,0.32)' : 'rgba(63,91,216,0.28)'
  const axis = dark ? '#5D6C90' : '#7D89A6'
  const grid = dark ? 'rgba(147,161,194,0.12)' : 'rgba(12,22,48,0.07)'
  const unit = props.unit ?? 'GB'
  const fmt = props.format ?? ((v: number) => `${v} ${unit}`)
  const last = props.data.length - 1
  return {
    grid: { left: 4, right: 8, top: 12, bottom: 4, containLabel: true },
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'shadow', shadowStyle: { color: dark ? 'rgba(143,168,255,0.06)' : 'rgba(12,22,48,0.04)' } },
      backgroundColor: dark ? '#13213C' : '#fff',
      borderColor: dark ? '#1C2A47' : '#D9E0EC',
      textStyle: { color: dark ? '#E9EEFA' : '#0C1630', fontSize: 12 },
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
