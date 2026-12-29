<script setup lang="ts">
import { computed } from 'vue'
import type { ServiceStatus } from '../types'

const props = defineProps<{
  services: ServiceStatus[]
  selectedStack: string
  activeFilter: string
  verifiedCount: number
  rollbackCount: number
}>()

const emit = defineEmits<{
  selectStack: [stack: string]
  selectFilter: [filter: 'outdated' | 'all' | 'patch' | 'minor' | 'major']
}>()

const counts = computed(() => {
  let ok = 0
  let patch = 0
  let minor = 0
  let major = 0
  for (const s of props.services) {
    if (!s.has_update) {
      ok++
    } else if (s.severity === 'major') {
      major++
    } else if (s.severity === 'minor') {
      minor++
    } else {
      patch++
    }
  }
  return { total: props.services.length, ok, patch, minor, major, outdated: patch + minor + major }
})

const RADIUS = 42
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

const segments = computed(() => {
  const denom = Math.max(counts.value.total, 1)
  const raw = [
    { key: 'ok', value: counts.value.ok, color: 'var(--viz-emerald)' },
    { key: 'patch', value: counts.value.patch, color: 'var(--viz-sky)' },
    { key: 'minor', value: counts.value.minor, color: 'var(--viz-amber)' },
    { key: 'major', value: counts.value.major, color: 'var(--viz-rose)' },
  ]
  const active = raw.filter((s) => s.value > 0)
  // stroke-width=11 adds 11px across adjacent rounded caps; 18px gives clean separation.
  const gapPx = active.length > 1 ? 18 : 0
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
  const c = counts.value
  if (c.total === 0) return 100
  const weighted = c.ok * 1 + c.patch * 0.75 + c.minor * 0.4 + c.major * 0.15
  return Math.round((weighted / c.total) * 100)
})

const headline = computed(() => {
  const c = counts.value
  if (c.major > 0) return `${c.outdated} updates pending`
  if (c.minor > 0) return `${c.outdated} updates available`
  if (c.patch > 0) return `${c.patch} patches available`
  return 'All containers up to date'
})

const stackRows = computed(() => {
  const map = new Map<
    string,
    {
      name: string
      file: string
      total: number
      ok: number
      patch: number
      minor: number
      major: number
      outdated: number
    }
  >()
  for (const svc of props.services) {
    const entry = map.get(svc.project) || {
      name: svc.project,
      file: svc.compose_file?.split('/').pop() || 'compose.yaml',
      total: 0,
      ok: 0,
      patch: 0,
      minor: 0,
      major: 0,
      outdated: 0,
    }
    entry.total++
    if (!svc.has_update) {
      entry.ok++
    } else {
      entry.outdated++
      if (svc.severity === 'major') entry.major++
      else if (svc.severity === 'minor') entry.minor++
      else entry.patch++
    }
    map.set(svc.project, entry)
  }
  return Array.from(map.values())
})

function pct(part: number, total: number): string {
  if (!total) return '0%'
  return `${Math.round((part / total) * 100)}%`
}
</script>

<template>
  <section class="widget-shell" aria-label="Fleet and stack overview">
    <div class="widget-header">
      <div>
        <div class="widget-kicker">Fleet overview</div>
        <h2 class="widget-title">{{ headline }}</h2>
      </div>
      <div class="rollout-summary-pills">
        <span class="summary-chip">{{ verifiedCount }} verified</span>
        <span v-if="rollbackCount > 0" class="summary-chip">{{ rollbackCount }} rolled back</span>
      </div>
    </div>

    <div class="overview-split">
      <!-- Left: Compact Ring + Clickable Severity Breakdown -->
      <div class="inner-card ring-panel">
        <div class="ring-svg-box">
          <svg class="ring-svg" viewBox="0 0 112 112" aria-hidden="true">
            <circle
              cx="56"
              cy="56"
              :r="RADIUS"
              fill="none"
              stroke="var(--viz-track)"
              stroke-width="11"
            />
            <circle
              v-for="seg in segments"
              :key="seg.key"
              cx="56"
              cy="56"
              :r="RADIUS"
              fill="none"
              :stroke="seg.color"
              stroke-width="11"
              stroke-linecap="round"
              :stroke-dasharray="seg.dashArray"
              :stroke-dashoffset="seg.dashOffset"
            />
          </svg>
          <div class="ring-center">
            <span class="ring-score">{{ healthScore }}</span>
            <span class="ring-sublabel">score</span>
          </div>
        </div>

        <div class="legend-rows">
          <button
            class="legend-row"
            :class="{ active: activeFilter === 'all' }"
            @click="emit('selectFilter', 'all')"
          >
            <span class="legend-left">
              <span class="legend-swatch" style="background: var(--viz-emerald)" />
              <span>Up to date</span>
            </span>
            <span class="legend-val">{{ counts.ok }}/{{ counts.total }}</span>
          </button>

          <button
            class="legend-row"
            :class="{ active: activeFilter === 'patch' }"
            @click="emit('selectFilter', activeFilter === 'patch' ? 'outdated' : 'patch')"
          >
            <span class="legend-left">
              <span class="legend-swatch" style="background: var(--viz-sky)" />
              <span>Patch</span>
            </span>
            <span class="legend-val">{{ counts.patch }}</span>
          </button>

          <button
            class="legend-row"
            :class="{ active: activeFilter === 'minor' }"
            @click="emit('selectFilter', activeFilter === 'minor' ? 'outdated' : 'minor')"
          >
            <span class="legend-left">
              <span class="legend-swatch" style="background: var(--viz-amber)" />
              <span>Minor</span>
            </span>
            <span class="legend-val">{{ counts.minor }}</span>
          </button>

          <button
            class="legend-row"
            :class="{ active: activeFilter === 'major' }"
            @click="emit('selectFilter', activeFilter === 'major' ? 'outdated' : 'major')"
          >
            <span class="legend-left">
              <span class="legend-swatch" style="background: var(--viz-rose)" />
              <span>Major</span>
            </span>
            <span class="legend-val">{{ counts.major }}</span>
          </button>
        </div>
      </div>

      <!-- Right: Clickable Per-Compose Stack Breakdown -->
      <div class="inner-card stack-bars-card">
        <button
          v-for="row in stackRows"
          :key="row.name"
          class="stack-bar-row"
          :class="{ active: selectedStack === row.name }"
          @click="emit('selectStack', selectedStack === row.name ? '' : row.name)"
        >
          <div class="stack-bar-head">
            <span class="stack-bar-name">
              <span>{{ row.name }}</span>
              <span class="stack-bar-file">{{ row.file }}</span>
            </span>
            <span class="stack-bar-meta">
              {{ row.outdated > 0 ? `${row.outdated}/${row.total} outdated` : `${row.total} current` }}
            </span>
          </div>
          <div class="bar-track" aria-hidden="true">
            <span v-if="row.ok > 0" class="bar-seg ok" :style="{ width: pct(row.ok, row.total) }" />
            <span v-if="row.patch > 0" class="bar-seg patch" :style="{ width: pct(row.patch, row.total) }" />
            <span v-if="row.minor > 0" class="bar-seg minor" :style="{ width: pct(row.minor, row.total) }" />
            <span v-if="row.major > 0" class="bar-seg major" :style="{ width: pct(row.major, row.total) }" />
          </div>
        </button>
      </div>
    </div>
  </section>
</template>
