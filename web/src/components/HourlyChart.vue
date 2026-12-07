<script setup lang="ts">
import { computed } from 'vue'
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { BarChart, LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import dayjs from 'dayjs'
import { useAppStore } from '@/stores/app'
import type { TrafficPoint } from '@/api/types'
import { formatBytes } from '@/utils/format'

use([BarChart, LineChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

/**
 * 逐小时流量（spec 0011）：上行 / 下行堆叠柱，旧版 agent 上报的未拆分流量单独一段；折线为新建连接数（右轴）。
 * daily 为 true 时每个点代表一天（spec 0015 流量统计页的多日视图），只改坐标与提示的时间格式；
 * hideBilled 为 true 时提示框不显示计费值（机器视图用原始字节，spec 0017）。
 */
const props = defineProps<{ points: TrafficPoint[]; daily?: boolean; hideBilled?: boolean }>()
const app = useAppStore()

const option = computed(() => {
  const dark = app.dark
  const up = dark ? '#FFB43C' : '#E8970F'
  const down = dark ? 'rgba(143,168,255,0.75)' : 'rgba(63,91,216,0.7)'
  const other = dark ? 'rgba(147,161,194,0.35)' : 'rgba(12,22,48,0.18)'
  const conn = dark ? '#5FD3A6' : '#1F9D6E'
  const axis = dark ? '#5D6C90' : '#7D89A6'
  const grid = dark ? 'rgba(147,161,194,0.12)' : 'rgba(12,22,48,0.07)'
  const pts = props.points
  const unsplit = pts.map((p) => Math.max(p.Raw - p.Up - p.Down, 0))
  const hasUnsplit = unsplit.some((v) => v > 0)
  const bar = (name: string, data: number[], color: string) => ({
    name, type: 'bar', stack: 'traffic', barWidth: '62%', data, itemStyle: { color }, emphasis: { focus: 'series' },
  })
  return {
    grid: { left: 4, right: 8, top: 34, bottom: 4, containLabel: true },
    legend: { top: 0, right: 0, itemWidth: 10, itemHeight: 10, textStyle: { color: axis, fontSize: 12 } },
    tooltip: {
      trigger: 'axis',
      backgroundColor: dark ? '#13213C' : '#fff',
      borderColor: dark ? '#1C2A47' : '#D9E0EC',
      textStyle: { color: dark ? '#E9EEFA' : '#0C1630', fontSize: 12 },
      formatter: (ps: any[]) => {
        const p = pts[ps[0].dataIndex]
        const rows = [
          ['上行', formatBytes(p.Up)],
          ['下行', formatBytes(p.Down)],
          ...(p.Raw > p.Up + p.Down ? [['未拆分', formatBytes(p.Raw - p.Up - p.Down)]] : []),
          ...(props.hideBilled ? [] : [['计费', formatBytes(p.Billed)]]),
          ['新建连接', String(p.Conns)],
          ...(p.DialFails ? [['建连失败', String(p.DialFails)]] : []),
          ...(p.AvgDialMs ? [['平均建连', `${p.AvgDialMs} ms`]] : []),
        ]
        return `<div style="font-size:12px;opacity:.7;margin-bottom:4px">${dayjs(p.Time).format(props.daily ? 'YYYY-MM-DD ddd' : 'MM-DD HH:00')}</div>` +
          rows.map(([k, v]) => `<div style="display:flex;justify-content:space-between;gap:16px"><span>${k}</span><b>${v}</b></div>`).join('')
      },
    },
    xAxis: {
      type: 'category',
      data: pts.map((p) => dayjs(p.Time).format(props.daily ? 'MM-DD' : 'HH:00')),
      axisLine: { lineStyle: { color: grid } },
      axisTick: { show: false },
      axisLabel: { color: axis, fontSize: 11, hideOverlap: true },
    },
    yAxis: [
      { type: 'value', min: 0, splitLine: { lineStyle: { color: grid } }, axisLabel: { color: axis, fontSize: 11, formatter: (v: number) => formatBytes(v, 1).replace('.0 ', ' ') } },
      { type: 'value', min: 0, minInterval: 1, splitLine: { show: false }, axisLabel: { color: axis, fontSize: 11 } },
    ],
    series: [
      bar('上行', pts.map((p) => p.Up), up),
      bar('下行', pts.map((p) => p.Down), down),
      ...(hasUnsplit ? [bar('未拆分', unsplit, other)] : []),
      { name: '新建连接', type: 'line', yAxisIndex: 1, smooth: true, symbol: 'none', data: pts.map((p) => p.Conns), lineStyle: { width: 1.5, color: conn }, itemStyle: { color: conn } },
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
