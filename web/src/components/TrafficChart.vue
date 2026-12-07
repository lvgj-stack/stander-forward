<script setup lang="ts">
import { computed } from 'vue'
import VChart from 'vue-echarts'
import { use, graphic } from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { useAppStore } from '@/stores/app'

use([LineChart, GridComponent, TooltipComponent, CanvasRenderer])

const props = defineProps<{ data: { date: string; value: number }[]; unit?: string }>()
const app = useAppStore()

const option = computed(() => {
  const dark = app.dark
  const line = dark ? '#818CF8' : '#6366F1'
  const axis = dark ? '#6B7287' : '#94A3B8'
  const grid = dark ? 'rgba(255,255,255,0.06)' : 'rgba(15,23,42,0.06)'
  const unit = props.unit ?? 'GB'
  return {
    grid: { left: 8, right: 16, top: 16, bottom: 4, containLabel: true },
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'line', lineStyle: { color: axis, type: 'dashed' } },
      backgroundColor: dark ? '#181C2A' : '#fff',
      borderColor: dark ? '#232838' : '#E7E8EE',
      textStyle: { color: dark ? '#E6E8F0' : '#0F172A', fontSize: 12 },
      formatter: (ps: any[]) => {
        const p = ps[0]
        return `<div style="font-size:12px;opacity:.7">${p.axisValue}</div><div style="font-weight:600;margin-top:2px">${p.value} ${unit}</div>`
      },
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: props.data.map((d) => d.date),
      axisLine: { lineStyle: { color: grid } },
      axisTick: { show: false },
      axisLabel: { color: axis, fontSize: 11, hideOverlap: true },
    },
    yAxis: {
      type: 'value',
      min: 0,
      splitLine: { lineStyle: { color: grid } },
      axisLabel: { color: axis, fontSize: 11, formatter: `{value} ${unit}` },
    },
    series: [
      {
        type: 'line',
        smooth: 0.3,
        smoothMonotone: 'x',
        symbol: 'circle',
        symbolSize: 8,
        showSymbol: false,
        lineStyle: { width: 2, color: line },
        itemStyle: { color: line, borderColor: dark ? '#12151F' : '#fff', borderWidth: 2 },
        areaStyle: {
          color: new graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: dark ? 'rgba(129,140,248,0.35)' : 'rgba(99,102,241,0.22)' },
            { offset: 1, color: 'rgba(99,102,241,0)' },
          ]),
        },
        data: props.data.map((d) => d.value),
      },
    ],
  }
})
</script>

<template>
  <VChart class="chart" :option="option" autoresize />
</template>

<style scoped>
.chart { width: 100%; height: 280px; }
</style>
