<script setup lang="ts">
import { computed, useId } from 'vue'

/** 奶牛猫（spec 0031）：悬浮助手、侧栏标识、登录页和空状态共用；mood 决定表情，paws 画出扒边的两只爪子。 */
export type CatMood = 'idle' | 'sleep' | 'alert' | 'busy' | 'happy'
const props = withDefaults(defineProps<{ mood?: CatMood; paws?: boolean }>(), { mood: 'idle', paws: false })

const clip = useId()
const head = 'M20 58C20 32 39 20 64 20s44 12 44 38c0 22-19 34-44 34S20 80 20 58Z'
const big = computed(() => props.mood === 'alert')
// 分析中眼睛瞟向右上，像在想事情
const look = computed(() => (props.mood === 'busy' ? [2, -2] : [0, 0]))
</script>

<template>
  <svg class="cow-cat" :class="mood" :viewBox="paws ? '0 0 128 104' : '8 0 112 96'" aria-hidden="true">
    <defs><clipPath :id="clip"><path :d="head" /></clipPath></defs>
    <path class="ear" d="M24 46 21 10q1-6 8-3l25 18Z" />
    <path class="ear" d="M104 46l3-36q-1-6-8-3L74 25Z" />
    <path class="nose" d="M29 34 27 15l17 12ZM99 34l2-19-17 12Z" />
    <path class="fur" :d="head" />
    <g class="patch" :clip-path="`url(#${clip})`">
      <path d="M14 66V14h49c-4 7-4 17-6 27-2 13-8 24-20 27-10 3-18 2-23-2Z" />
      <path d="M114 62V14H66c5 8 3 19 6 29 3 12 10 21 21 23 9 2 16 0 21-4Z" />
    </g>
    <path class="outline" :d="head" />

    <path v-if="mood === 'sleep'" class="lid" d="M36 53q8 7 16 0M76 53q8 7 16 0" />
    <path v-else-if="mood === 'happy'" class="lid" d="M36 57q8-10 16 0M76 57q8-10 16 0" />
    <g v-else class="eyes">
      <template v-for="cx in [44, 84]" :key="cx">
        <ellipse class="iris" :cx="cx" cy="54" :rx="big ? 10 : 8.5" :ry="big ? 11 : 9.5" />
        <ellipse class="pupil" :cx="cx + look[0]!" :cy="54 + look[1]!" :rx="big ? 6.5 : 4.5" :ry="big ? 8 : 7" />
        <circle class="glint" :cx="cx + look[0]! + 2.5" :cy="50 + look[1]!" r="2.4" />
      </template>
    </g>

    <path class="nose" d="M59 64q5-2.5 10 0-1 5-5 6.5-4-1.5-5-6.5Z" />
    <ellipse v-if="mood === 'alert'" class="patch" cx="64" cy="77" rx="4" ry="4.5" />
    <path v-else class="mouth" d="M64 70.5v3m0 0q-4 5-9 1.5m9-1.5q4 5 9 1.5" />
    <!-- 嘴边的痣 -->
    <path class="patch" d="M75 79c3-4 11-4 12 0 1 5-6 7-10 5-3-1-3-3-2-5Z" />
    <path class="whiskers" d="M32 69 10 66m22 8-21 3m85-8 22-3m-22 8 21 3" />

    <template v-if="paws">
      <g class="paw left">
        <path class="mitt" d="M30 108V95q0-11 12-11t12 11v13Z" />
        <path class="mouth" d="M38 88v7m8-7v7" />
      </g>
      <g class="paw right">
        <path class="mitt" d="M74 108V95q0-11 12-11t12 11v13Z" />
        <path class="mouth" d="M82 88v7m8-7v7" />
      </g>
    </template>
    <g v-if="mood === 'sleep'" class="zzz">
      <text x="108" y="22" font-size="15">z</text>
      <text x="118" y="10" font-size="11">z</text>
    </g>
  </svg>
</template>

<style scoped>
.cow-cat { display: block; width: 100%; height: auto; overflow: visible; }
.ear { fill: var(--ink); stroke: var(--cat-edge); stroke-width: 3; stroke-linejoin: round; }
.nose { fill: var(--nose); }
.fur { fill: var(--milk); }
.patch { fill: var(--ink); }
.outline { fill: none; stroke: var(--cat-edge); stroke-width: 3; }
.lid { fill: none; stroke: var(--milk); stroke-width: 3.2; stroke-linecap: round; }
.iris { fill: var(--signal); }
.pupil { fill: #141318; }
.glint { fill: #fff; }
.mouth { fill: none; stroke: var(--ink); stroke-width: 2.2; stroke-linecap: round; }
.whiskers { fill: none; stroke: #a29fa8; stroke-width: 1.6; stroke-linecap: round; }
.mitt { fill: var(--milk); stroke: var(--cat-edge); stroke-width: 3; }
.zzz { fill: var(--text-3); font-family: var(--font-display); font-weight: 700; }
.idle .eyes { transform-box: fill-box; transform-origin: center; animation: blink 5s infinite; }
.busy .paw { animation: knead 0.7s ease-in-out infinite; }
.busy .paw.right { animation-delay: 0.35s; }
@keyframes blink { 0%, 93%, 100% { transform: scaleY(1); } 96% { transform: scaleY(0.1); } }
@keyframes knead { 50% { transform: translateY(-6px); } }
</style>
