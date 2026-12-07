<script setup lang="ts">
import { computed, ref } from 'vue'

/**
 * 线路图：把转发规则画成「入口站 → 隧道换乘站 → 目标站」的线路。
 * 线路颜色 = 协议（TLS / TCP / 直连），线宽与数据包速度随该规则流量占比变化。
 */
export interface MapRoute {
  id: number | string
  name: string
  entryKey: number | string
  entry: string
  port?: number
  via?: { key: number | string; name: string; proto?: string }
  target: string
  traffic: number
}

const props = withDefaults(defineProps<{ routes: MapRoute[]; captions?: boolean; legend?: boolean; interactive?: boolean; width?: number }>(), {
  width: 1000,
  captions: true,
  interactive: true,
  legend: true,
})
const emit = defineEmits<{ hover: [route: MapRoute | null] }>()

// 视图宽度越小，同样的容器里文字越大；三列位置按比例摆放，目标列右侧留给地址文字
const W = computed(() => props.width)
const X = computed(() => ({ entry: Math.round(W.value * 0.2), via: Math.round(W.value * 0.52), target: Math.round(W.value * 0.79) }))
const ROW = 58
const TOP = 56
const BOTTOM = 28

type Station = { key: string; label: string; x: number; y: number; proto?: string }

function place<T>(items: T[], x: number, height: number, key: (t: T) => string, label: (t: T) => string, proto?: (t: T) => string | undefined) {
  const n = items.length
  return items.map<Station>((t, i) => ({
    key: key(t),
    label: label(t),
    x,
    y: TOP + ((height - TOP - BOTTOM) * (i + 0.5)) / n,
    proto: proto?.(t),
  }))
}

function uniq<T>(arr: T[], key: (t: T) => string) {
  const seen = new Map<string, T>()
  for (const a of arr) if (!seen.has(key(a))) seen.set(key(a), a)
  return [...seen.values()]
}

const short = (s: string, n = 24) => (s.length > n ? s.slice(0, n - 1) + '…' : s)
const protoClass = (p?: string) => (p ? (p.toUpperCase() === 'TCP' ? 'tcp' : 'tls') : 'direct')

const layout = computed(() => {
  const routes = [...props.routes].sort((a, b) => b.traffic - a.traffic)
  const entries = uniq(routes, (r) => String(r.entryKey))
  const vias = uniq(routes.filter((r) => r.via), (r) => String(r.via!.key))
  const targets = uniq(routes, (r) => r.target)
  const rows = Math.max(entries.length, vias.length, targets.length, 3)
  const H = TOP + BOTTOM + rows * ROW

  const E = place(entries, X.value.entry, H, (r) => String(r.entryKey), (r) => short(r.entry, 12))
  const V = place(vias, X.value.via, H, (r) => String(r.via!.key), (r) => short(r.via!.name, 14), (r) => r.via!.proto)
  const T = place(targets, X.value.target, H, (r) => r.target, (r) => short(r.target))
  const find = (arr: Station[], k: string) => arr.find((s) => s.key === k)!

  const max = Math.max(1, ...routes.map((r) => r.traffic))
  const total = routes.reduce((s, r) => s + r.traffic, 0) || 1
  const curve = (a: Station, b: Station) => {
    const dx = (b.x - a.x) * 0.55
    return `C ${a.x + dx} ${a.y}, ${b.x - dx} ${b.y}, ${b.x} ${b.y}`
  }

  const lines = routes.map((r, i) => {
    const e = find(E, String(r.entryKey))
    const t = find(T, r.target)
    const v = r.via ? find(V, String(r.via.key)) : null
    const d = v ? `M ${e.x} ${e.y} ${curve(e, v)} ${curve(v, t)}` : `M ${e.x} ${e.y} ${curve(e, t)}`
    const share = r.traffic / max
    return {
      route: r,
      d,
      cls: protoClass(r.via?.proto),
      width: 2 + 4 * Math.sqrt(share),
      live: r.traffic > 0,
      // 流量越大，数据包跑得越快：1.6s ~ 6s 走完一个周期
      speed: `${(6 - 4.4 * Math.sqrt(r.traffic / total)).toFixed(2)}s`,
      delay: `${i * 90}ms`,
    }
  })

  return { H, E, V, T, lines, protos: [...new Set(lines.map((l) => l.cls))] }
})

const active = ref<MapRoute | null>(null)
function setActive(r: MapRoute | null) {
  active.value = r
  emit('hover', r)
}
const isOn = (r: MapRoute, key: string, col: 'entry' | 'via' | 'target') => {
  if (!active.value) return true
  if (active.value.id !== r.id) return false
  return col === 'entry' ? String(r.entryKey) === key : col === 'via' ? String(r.via?.key) === key : r.target === key
}
const stationOn = (key: string, col: 'entry' | 'via' | 'target') => !active.value || isOn(active.value, key, col)

const LEGEND: Record<string, string> = { tls: 'TLS 隧道', tcp: 'TCP 隧道', direct: '直连' }
</script>

<template>
  <div class="relay-map" :class="{ focused: !!active }">
    <svg :viewBox="`0 0 ${W} ${layout.H}`" role="img" aria-label="转发线路图" preserveAspectRatio="xMidYMid meet">
      <g v-if="captions" class="captions">
        <text :x="X.entry" y="22">入口</text>
        <text v-if="layout.V.length" :x="X.via" y="22">隧道</text>
        <text :x="X.target" y="22">目标</text>
      </g>

      <g
        v-for="l in layout.lines"
        :key="l.route.id"
        class="route"
        :class="[l.cls, { on: !active || active.id === l.route.id }]"
        :tabindex="interactive ? 0 : -1"
        :aria-label="`${l.route.name}：${l.route.entry} 到 ${l.route.target}`"
        @mouseenter="setActive(l.route)"
        @mouseleave="setActive(null)"
        @focus="setActive(l.route)"
        @blur="setActive(null)"
      >
        <path class="hit" :d="l.d" />
        <path class="rail" :d="l.d" pathLength="100" :style="{ strokeWidth: l.width, animationDelay: l.delay }" />
        <path
          v-if="l.live"
          class="packets"
          :d="l.d"
          pathLength="100"
          :style="{ strokeWidth: l.width + 2.5, animationDuration: l.speed, animationDelay: `calc(${l.delay} + 700ms)` }"
        />
      </g>

      <g v-for="s in layout.E" :key="'e' + s.key" class="stn entry" :class="{ dim: !stationOn(s.key, 'entry') }">
        <circle :cx="s.x" :cy="s.y" r="9" />
        <text :x="s.x - 20" :y="s.y + 4.5" text-anchor="end">{{ s.label }}</text>
      </g>
      <g v-for="s in layout.V" :key="'v' + s.key" class="stn via" :class="[protoClass(s.proto), { dim: !stationOn(s.key, 'via') }]">
        <rect :x="s.x - 16" :y="s.y - 9" width="32" height="18" rx="9" />
        <text :x="s.x" :y="s.y - 17" text-anchor="middle">{{ s.label }}</text>
        <text :x="s.x" :y="s.y + 3.5" text-anchor="middle" class="proto">{{ s.proto }}</text>
      </g>
      <g v-for="s in layout.T" :key="'t' + s.key" class="stn target" :class="{ dim: !stationOn(s.key, 'target') }">
        <circle :cx="s.x" :cy="s.y" r="7" />
        <text :x="s.x + 18" :y="s.y + 4">{{ s.label }}</text>
      </g>
    </svg>

    <div v-if="legend && layout.protos.length" class="legend">
      <span v-for="p in layout.protos" :key="p" :class="p">{{ LEGEND[p] }}</span>
    </div>
  </div>
</template>

<style scoped>
.relay-map { position: relative; width: 100%; }
svg { display: block; width: 100%; height: auto; overflow: visible; }
.captions text { fill: var(--text-3); font-size: 12px; text-anchor: middle; }

.route { cursor: pointer; outline: none; --c: var(--line-direct); }
.route.tls { --c: var(--line-tls); }
.route.tcp { --c: var(--line-tcp); }
.hit { fill: none; stroke: transparent; stroke-width: 18; }
.rail {
  fill: none; stroke: var(--c); stroke-linecap: round; opacity: 0.85;
  stroke-dasharray: 100; stroke-dashoffset: 100;
  animation: draw 1.1s cubic-bezier(0.65, 0, 0.35, 1) forwards;
  transition: opacity 0.25s;
}
.packets {
  fill: none; stroke: var(--signal); stroke-linecap: round;
  stroke-dasharray: 0.01 6.66; opacity: 0;
  filter: drop-shadow(0 0 3px var(--signal));
  animation: packets linear infinite, appear 0.4s ease forwards;
}
.relay-map.focused .route:not(.on) .rail { opacity: 0.12; }
.relay-map.focused .route:not(.on) .packets { opacity: 0 !important; }
.route.on:focus-visible .rail, .relay-map.focused .route.on .rail { opacity: 1; }
@keyframes draw { to { stroke-dashoffset: 0; } }
@keyframes packets { to { stroke-dashoffset: -20; } }
@keyframes appear { to { opacity: 1; } }

.stn { transition: opacity 0.25s; pointer-events: none; }
.stn.dim { opacity: 0.25; }
.stn text { fill: var(--text-1); font-size: 13px; font-weight: 600; }
.entry circle { fill: var(--signal); stroke: var(--surface); stroke-width: 4; filter: drop-shadow(0 0 8px var(--signal-soft)); }
.via { --c: var(--line-tls); }
.via.tcp { --c: var(--line-tcp); }
.via rect { fill: var(--surface); stroke: var(--c); stroke-width: 2.5; }
.via .proto { fill: var(--c); font-size: 8.5px; font-weight: 800; font-family: var(--font-display); letter-spacing: 0.02em; }
.via text:not(.proto) { font-size: 12px; fill: var(--text-2); }
.target circle { fill: var(--surface); stroke: var(--text-2); stroke-width: 2.5; }
.target text { fill: var(--text-2); font-family: var(--font-mono); font-size: 12px; font-weight: 500; }

.legend { display: flex; gap: 18px; flex-wrap: wrap; font-size: 12px; color: var(--text-3); }
.legend span { display: inline-flex; align-items: center; gap: 7px; --c: var(--line-direct); }
.legend span::before { content: ''; width: 18px; height: 3px; border-radius: 2px; background: var(--c); }
.legend .tls { --c: var(--line-tls); }
.legend .tcp { --c: var(--line-tcp); }
</style>
