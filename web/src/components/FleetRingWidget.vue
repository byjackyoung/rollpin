<script setup lang="ts">
import { computed } from 'vue'
import { formatRelativeTime } from '../utils/format'

const props = defineProps<{
  total: number
  upToDate: number
  patch: number
  minor: number
  major: number
  scannedAt?: string
}>()

const RADIUS = 56
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

const segments = computed(() => {
  const denom = Math.max(props.total, 1)
  const raw = [
    { key: 'ok', label: 'Up to date', value: props.upToDate, color: 'var(--viz-emerald)' },
    { key: 'patch', label: 'Patch updates', value: props.patch, color: 'var(--viz-sky)' },
    { key: 'minor', label: 'Minor updates', value: props.minor, color: 'var(--viz-amber)' },
    { key: 'major', label: 'Major updates', value: props.major, color: 'var(--viz-rose)' },
  ]
  const active = raw.filter((s) => s.value > 0)
  // Account for stroke-linecap="round" adding strokeWidth/2 (7px) on each end (14px total) + 8px clear gap.
  const gapPx = active.length > 1 ? 22 : 0
  let offset = gapPx / 2

  return active.map((seg) => {
    const rawLen = (seg.value / denom) * CIRCUMFERENCE
    const arcLen = Math.max(rawLen - gapPx, 4)
    const dashOffset = -offset
    offset += rawLen
    return {
      ...seg,
      dashArray: `${arcLen} ${CIRCUMFERENCE - arcLen}`,
      dashOffset,
    }
  })
})

const healthScore = computed(() => {
  if (props.total === 0) return 100
  // Weight current=1, patch=0.75, minor=0.4, major=0.15 for a clear 0-100 fleet currency score.
  const weighted = props.upToDate * 1 + props.patch * 0.75 + props.minor * 0.4 + props.major * 0.15
  return Math.round((weighted / props.total) * 100)
})

const statusLabel = computed(() => {
  if (props.major > 0) return 'Major updates pending'
  if (props.minor > 0) return 'Minor updates pending'
  if (props.patch > 0) return 'Patches available'
  return 'All pinned & current'
})
</script>

<template>
  <section class="widget-shell widget-col-ring" aria-label="Fleet health overview">
    <div class="widget-header">
      <div>
        <div class="widget-kicker">Fleet health</div>
        <h2 class="widget-title">{{ statusLabel }}</h2>
      </div>
      <span v-if="scannedAt" class="widget-chip">
        {{ formatRelativeTime(scannedAt) }}
      </span>
    </div>

    <div class="ring-wrap">
      <div class="ring-svg-box">
        <svg class="ring-svg" viewBox="0 0 148 148" aria-hidden="true">
          <circle
            cx="74"
            cy="74"
            :r="RADIUS"
            fill="none"
            stroke="var(--viz-track)"
            stroke-width="14"
          />
          <circle
            v-for="seg in segments"
            :key="seg.key"
            cx="74"
            cy="74"
            :r="RADIUS"
            fill="none"
            :stroke="seg.color"
            stroke-width="14"
            stroke-linecap="round"
            :stroke-dasharray="seg.dashArray"
            :stroke-dashoffset="seg.dashOffset"
          />
        </svg>
        <div class="ring-center">
          <span class="ring-score">{{ healthScore }}</span>
          <span class="ring-sublabel">health score</span>
        </div>
      </div>
    </div>

    <div class="inner-card">
      <div class="legend-rows">
        <div class="legend-row">
          <span class="legend-left">
            <span class="legend-swatch" style="background: var(--viz-emerald)" />
            <span>Up to date</span>
          </span>
          <span class="legend-val">{{ upToDate }}/{{ total }}</span>
        </div>
        <div class="legend-row">
          <span class="legend-left">
            <span class="legend-swatch" style="background: var(--viz-sky)" />
            <span>Patch updates</span>
          </span>
          <span class="legend-val">{{ patch }}</span>
        </div>
        <div class="legend-row">
          <span class="legend-left">
            <span class="legend-swatch" style="background: var(--viz-amber)" />
            <span>Minor updates</span>
          </span>
          <span class="legend-val">{{ minor }}</span>
        </div>
        <div class="legend-row">
          <span class="legend-left">
            <span class="legend-swatch" style="background: var(--viz-rose)" />
            <span>Major updates</span>
          </span>
          <span class="legend-val">{{ major }}</span>
        </div>
      </div>
    </div>
  </section>
</template>
